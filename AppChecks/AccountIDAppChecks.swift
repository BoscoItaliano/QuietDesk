import Foundation
import Network
@testable import QuietDeskCore

private struct CheckError: LocalizedError {
    let errorDescription: String?
    init(_ message: String) { errorDescription = message }
}

private func check(_ condition: @autoclosure () -> Bool, _ message: String) throws {
    guard condition() else { throw CheckError(message) }
}

private struct Fixture: Decodable {
    struct Accounts: Decodable { let host: String; let viewer: String; let lockout: String }
    let origin: String
    let fingerprint: String
    let accounts: Accounts
}

@MainActor
private final class IDHost {
    let kernel: AccountKernelProcess
    let access = AccountHostAccess()
    let approvals: ApprovedConnectionStore
    private let owner: AccountInstallationBinding
    private let listener: NWListener
    private var relay: RelayHostRegistration?
    var choice: AccountHostApproval = .allow
    var awaitTimeout = false

    init(kernel: AccountKernelProcess, snapshot: AccountStateSnapshot, directory: URL) throws {
        self.kernel = kernel
        guard let owner = AccountInstallationBinding(snapshot: snapshot) else { throw CheckError("Missing fixture installation") }
        self.owner = owner
        access.apply(snapshot)
        approvals = ApprovedConnectionStore(directory: directory)
        let approvals = self.approvals
        let table = access.credentials
        let parameters = try ConnectionApproval.serverParameters(legacyKey: PairingKey.generate()) {
            table.key(for: $0) ?? (try? approvals.credential(for: $0))
        }
        parameters.requiredLocalEndpoint = .hostPort(host: "127.0.0.1", port: .any)
        listener = try NWListener(using: parameters)
    }

    func start(observedBy accountPeer: AccountKernelProcess) async throws {
        listener.newConnectionHandler = { [weak self] connection in
            Task { @MainActor in
                guard let self else { connection.cancel(); return }
                await self.serve(connection)
            }
        }
        let port: UInt16 = try await CallbackOperation.run { finish in
            listener.stateUpdateHandler = { [listener] state in
                switch state {
                case .ready:
                    if let port = listener.port?.rawValue { finish(.success(port)) }
                    else { finish(.failure(CheckError("Missing host port"))) }
                case .failed(let error): finish(.failure(error))
                default: break
                }
            }
            listener.start(queue: .global())
        }
        try await kernel.setHost(.init(sharing: true, port: port, udp: false, lan: []))
        let ticket = try await AccountIDConnection.hostTicket(through: kernel)
        let relay = try AccountIDConnection.hostRegistration(for: ticket, localPort: port, through: kernel)
        self.relay = relay
        let _: Void = try await CallbackOperation.run { finish in
            relay.onStatus = { status in
                switch status {
                case .online: finish(.success(()))
                case .failed(let error): finish(.failure(error))
                case .connecting: break
                }
            }
            relay.start()
        }
        try await AccountIDConnection.hostStatus(node: ticket.route.node, online: true, through: kernel)
        // hostStatus queues a presence update. A local ID code may already exist
        // while the service still has no relay route for this host.
        let deadline = ContinuousClock.now + .seconds(15)
        while ContinuousClock.now < deadline {
            let directory = try await snapshot(accountPeer)
            if directory.devices.contains(where: { $0.uuid == owner.installation && $0.status == .connectable }) {
                let plan = try await AccountIDConnection.routes(for: owner.installation, through: accountPeer, stage: .relay)
                if plan.routes.contains(where: { $0.kind == .relay && $0.relay?.node == ticket.route.node }) { return }
            }
            try await Task.sleep(for: .milliseconds(80))
        }
        throw CheckError("The service did not publish the registered host relay")
    }

    func stop() {
        relay?.stop()
        listener.cancel()
    }

    // Keep publishing udp=false. Like an idle host, bind DTLS only after the
    // viewer has obtained its route and completed the desktop handshake.
    func checkRelayDatagrams(_ lease: AccountRouteLease) async throws {
        guard let port = listener.port, let bridgePort = NWEndpoint.Port(rawValue: lease.port),
              lease.route.udp == true, lease.relay?.datagramsAvailable == true else {
            throw CheckError("Relay route disabled UDP before the host bound its media socket")
        }
        let key = try PairingKey.generate().data, id = Data(UUID().uuidString.utf8)
        let parameters = try MediaSecureTransport.dtlsParameters(sessionKey: key, identity: id)
        parameters.requiredLocalEndpoint = .hostPort(host: "127.0.0.1", port: port)
        let echo = try NWListener(using: parameters)
        let client = NWConnection(host: "127.0.0.1", port: bridgePort,
                                  using: try MediaSecureTransport.dtlsParameters(sessionKey: key, identity: id))
        defer { echo.cancel(); client.cancel() }
        let queue = DispatchQueue(label: "checks.account.dtls")
        let marker = Data(UUID().uuidString.utf8)
        let reply: Data? = try await CallbackOperation.run { finish in
            echo.newConnectionHandler = { connection in
                connection.start(queue: queue)
                connection.receiveMessage { bytes, _, _, _ in
                    guard bytes == marker else { connection.cancel(); return }
                    connection.send(content: bytes, completion: .contentProcessed { _ in connection.cancel() })
                }
            }
            echo.stateUpdateHandler = { state in
                switch state {
                case .ready:
                    client.start(queue: queue)
                    client.send(content: marker, completion: .contentProcessed { if let error = $0 { finish(.failure(error)) } })
                    client.receiveMessage { bytes, _, _, _ in finish(.success(bytes)) }
                case .failed(let error): finish(.failure(error))
                default: break
                }
            }
            echo.start(queue: queue)
            queue.asyncAfter(deadline: .now() + 6) { finish(.failure(CheckError("Ticket relay DTLS timed out"))) }
        }
        try check(reply == marker, "Ticket relay did not carry authenticated UDP in both directions")
    }

    private func serve(_ connection: NWConnection) async {
        defer { connection.cancel() }
        do {
            try await ready(connection)
            if let key = ConnectionApproval.authenticatedCredential(on: connection) {
                let role = MediaSecureTransport.negotiatedRole(on: connection)
                guard role == .control else { return }
                let entry = access.credentials.attach(connection: UUID(), credential: key.id, close: { _ in connection.cancel() })
                if let session = entry?.session {
                    try await AccountIDConnection.begin(session, role: .host, route: .relay, through: kernel)
                } else if let binding = try approvals.idViewer(for: key.id), let account = binding.peer.accountID {
                    let session = try await AccountIDConnection.claimTrusted(uuid: binding.peer.uuid, accountID: account, through: kernel)
                    try await AccountIDConnection.begin(session, role: .host, route: .relay, through: kernel)
                } else if entry?.credential.scope != .full {
                    return
                }
                try await TCPByteStream(connection).send(Data([0xda, 0x7a]))
            } else {
                let byte = try await AccountHostExchange.firstUnsecuredByte(on: connection)
                let state = try await snapshot(kernel)
                access.apply(state)
                let guardState = access.beginExchange()
                _ = try await AccountHostExchange(credentials: access.credentials, approvals: approvals, owner: owner)
                    .serve(on: connection, firstByte: byte, bridge: kernel, authorize: {
                        self.access.permits($0, for: guardState)
                    }, confirm: { _ in
                        if self.awaitTimeout {
                            try? await Task.sleep(for: .seconds(70))
                            return .deny
                        }
                        return self.choice
                    })
            }
        } catch { connection.cancel() }
    }
}

private func ready(_ connection: NWConnection) async throws {
    try await CallbackOperation.run { (finish: @escaping (Result<Void, Error>) -> Void) in
        connection.stateUpdateHandler = { state in
            switch state {
            case .ready: finish(.success(()))
            case .failed(let error): finish(.failure(error))
            case .cancelled: finish(.failure(CancellationError()))
            default: break
            }
        }
        connection.start(queue: .global())
        DispatchQueue.global().asyncAfter(deadline: .now() + 6) { finish(.failure(CheckError("TCP/TLS readiness timeout"))) }
    }
    connection.stateUpdateHandler = nil
}

private func snapshot(_ kernel: AccountKernelProcess) async throws -> AccountStateSnapshot {
    try await kernel.call("account.state", params: AccountStateParameters())
}

@MainActor
private func waitForSnapshot(_ kernel: AccountKernelProcess, _ check: (AccountStateSnapshot) -> Bool) async throws -> AccountStateSnapshot {
    let deadline = ContinuousClock.now + .seconds(15)
    while ContinuousClock.now < deadline {
        let state = try await snapshot(kernel)
        if check(state) { return state }
        try await Task.sleep(for: .milliseconds(80))
    }
    throw CheckError("Fixture state did not update")
}

@MainActor
private func makeTarget(_ state: AccountStateSnapshot, nid: Int) throws -> AccountLaunchTarget {
    guard let binding = AccountInstallationBinding(snapshot: state) else { throw CheckError("Missing viewer identity") }
    return AccountLaunchTarget(peer: state.devices.first { $0.nid == nid && !$0.isSelf }, nid: nid,
                               accountID: binding.account, installationID: binding.installation,
                               serverURL: binding.serverURL, recordID: nil, savesRecord: false, discoversByID: true)
}

@MainActor
private func control(_ route: AccountRouteRunner.Resolved, kernel: AccountKernelProcess) async throws {
    let lease = route.lease
    guard let port = NWEndpoint.Port(rawValue: lease.port) else { throw CheckError("Missing viewer port") }
    let options = try MediaSecureTransport.tlsParameters(key: route.cache.credential.pairingKey, roles: [.control])
    let connection = NWConnection(host: NWEndpoint.Host(lease.host), port: port, using: options)
    defer { connection.cancel() }
    try await ready(connection)
    if let session = route.session {
        try await AccountIDConnection.begin(session, role: .viewer, route: .relay, through: kernel)
    }
    let marker = try await TCPByteStream(connection).read(count: 2)
    try check(marker == Data([0xda, 0x7a]), "TLS control stream lacked authenticated host marker")
}

@MainActor
private func finish(_ route: AccountRouteRunner.Resolved, kernel: AccountKernelProcess, result: AccountIDConnection.Result = .ok) async throws {
    defer { route.lease.close() }
    if let session = route.session {
        try await AccountIDConnection.end(session, result: result, through: kernel)
    }
}

@MainActor
private func reject(_ reason: String, _ operation: () async throws -> AccountRouteRunner.Resolved) async throws {
    do {
        let open = try await operation()
        open.lease.close()
    } catch let error as AccountKernelError {
        try check(error.code == reason, "Expected \(reason), received \(error.code)")
        if reason == "locked" { try check(error.message.contains("分钟"), "Lock response lacked retry time") }
        return
    }
    throw CheckError("Expected a verified rejection")
}

@main
private struct AccountIDAppChecks {
    @MainActor static func main() async {
        do { try await run() }
        catch {
            print("FAIL macOS ID connection: \(error.localizedDescription)")
            exit(1)
        }
    }

    @MainActor private static func run() async throws {
        let args = CommandLine.arguments
        guard args.count == 3, let manifest = readLine(), let hostPassword = readLine(),
              let viewerPassword = readLine(), let lockoutPassword = readLine() else { throw CheckError("Missing fixture inputs") }
        let fixture = try JSONDecoder().decode(Fixture.self, from: Data(manifest.utf8))
        let root = URL(fileURLWithPath: args[2], isDirectory: true)
        let helper = URL(fileURLWithPath: args[1])
        let host = try await signIn(helper, root, fixture, "id-host", fixture.accounts.host, hostPassword, hosting: true)
        let viewer = try await signIn(helper, root, fixture, "id-viewer", fixture.accounts.viewer, viewerPassword)
        let lockout = try await signIn(helper, root, fixture, "id-lockout", fixture.accounts.lockout, lockoutPassword)
        let own = try await signIn(helper, root, fixture, "id-same-account", fixture.accounts.host, hostPassword)
        let otherHost = try await signIn(helper, root, fixture, "id-confirm-host", fixture.accounts.host, hostPassword, hosting: true)
        let hostState = try await snapshot(host)
        let endpoint = try IDHost(kernel: host, snapshot: hostState, directory: root.appendingPathComponent("trusted"))
        defer { endpoint.stop() }
        try await endpoint.start(observedBy: own)
        let current = try await waitForSnapshot(host) { $0.idConnect?.available == true && $0.idConnect?.code.isEmpty == false }
        guard let id = current.idConnect else { throw CheckError("Host did not publish ID settings") }
        let address = current.device.nid
        let viewerState = try await snapshot(viewer)
        let runner = AccountRouteRunner(bridge: viewer)
        let target = try makeTarget(viewerState, nid: address)
        let started = ContinuousClock.now
        let first = try await runner.connect(target, cached: nil, secret: id.code)
        try check(first.lease.route.kind == .relay && first.session != nil && first.cache.credential.scope == .desktop,
                  "ID connection did not choose the signed platform relay and desktop scope")
        try await control(first, kernel: viewer)
        print("TIMING AC-09 Swift viewer to Swift host route request to authenticated QDPT: \(started.duration(to: .now))")
        try await endpoint.checkRelayDatagrams(first.lease)
        print("PASS cross-account device ID relay DTLS with delayed host bind")
        for role: MediaChannelRole in [.portMapping, .fileTransfer] {
            let prohibited = try? MediaSecureTransport.tlsParameters(key: first.cache.credential.pairingKey, roles: [role])
            try check(prohibited == nil, "Desktop credentials enabled a standalone service")
        }
        try await finish(first, kernel: viewer)
        let updated = try await waitForSnapshot(host) { $0.idConnect?.code != id.code }
        guard let currentCode = updated.idConnect?.code else { throw CheckError("After-session code was missing") }
        print("PASS real macOS ID relay desktop QDPT, protected auxiliary scopes, and afterSession rotation")

        _ = try await AccountIDConnection.set(.init(permission: .confirm), through: host)
        _ = try await AccountIDConnection.set(.init(permission: .confirm), through: otherHost)
        let otherHostSnapshot = try await snapshot(otherHost)
        let otherEndpoint = try IDHost(kernel: otherHost, snapshot: otherHostSnapshot, directory: root.appendingPathComponent("trusted-other"))
        defer { otherEndpoint.stop() }
        try await otherEndpoint.start(observedBy: own)
        let otherState = try await waitForSnapshot(otherHost) { $0.idConnect?.available == true && $0.idConnect?.code.isEmpty == false }
        guard let otherCode = otherState.idConnect?.code else { throw CheckError("Secondary confirmation code missing") }
        // Use another real target for one-time consent, keeping the six-per-target limit in effect.
        let otherTarget = try makeTarget(viewerState, nid: otherState.device.nid)
        let allowed = try await runner.connect(otherTarget, cached: nil, secret: otherCode)
        try check(!allowed.cache.credential.persistent, "One-time confirmation persisted credentials")
        try await control(allowed, kernel: viewer)
        try await finish(allowed, kernel: viewer)
        _ = try await waitForSnapshot(otherHost) { $0.idConnect?.code != otherCode }
        let confirmationCode = currentCode
        endpoint.choice = .deny
        try await reject("denied") { try await runner.connect(target, cached: nil, secret: confirmationCode) }
        endpoint.awaitTimeout = true
        let waitStart = ContinuousClock.now
        try await reject("denied") { try await runner.connect(target, cached: nil, secret: confirmationCode) }
        try check(ContinuousClock.now - waitStart >= .seconds(59), "The real host confirmation closed prematurely")
        endpoint.awaitTimeout = false
        print("PASS real confirmation allow, deny and 60-second timeout")

        endpoint.choice = .trust
        let granted = try await runner.connect(target, cached: nil, secret: confirmationCode)
        try check(granted.cache.credential.persistent && granted.cache.credential.exp == 0, "Trust did not issue a persistent desktop grant")
        try await control(granted, kernel: viewer)
        try await finish(granted, kernel: viewer)
        guard let issuedSession = granted.session else { throw CheckError("The persistent grant has no original session") }
        let originalEnded = try await waitForSnapshot(host) { $0.endedSessions?.contains(issuedSession) == true }
        endpoint.access.apply(originalEnded)
        guard let binding = AccountInstallationBinding(snapshot: viewerState) else { throw CheckError("Missing viewer binding") }
        let trusted = TrustedIDHost(owner: binding, peer: granted.cache.host, credential: granted.cache.credential)
        let renewed = try await runner.connect(target, cached: nil, trusted: trusted)
        try check(renewed.reusedCredential && renewed.session != granted.session, "Trusted connection failed to acquire a fresh session")
        try await control(renewed, kernel: viewer)
        try await finish(renewed, kernel: viewer)
        try endpoint.approvals.revoke(id: granted.cache.credential.id)
        let remaining = try endpoint.approvals.devices()
        try check(remaining.isEmpty, "Revocation left the persistent approved device behind")
        let retired = try await runner.connect(target, cached: nil, trusted: trusted)
        var acceptedRetired = false
        do { try await control(retired, kernel: viewer); acceptedRetired = true }
        catch { }
        try await finish(retired, kernel: viewer, result: .failed)
        try check(!acceptedRetired, "Host accepted the revoked TLS credential")
        try await reject("id_code_required") { try await runner.connect(target, cached: nil) }
        print("PASS consent-backed trust, new service session without proof, and removal requiring a code")

        let outsider = AccountRouteRunner(bridge: lockout)
        let outsiderTarget = try makeTarget(try await snapshot(lockout), nid: address)
        for _ in 0..<5 {
            try await reject("bad_secret") { try await outsider.connect(outsiderTarget, cached: nil, secret: "synthetic-wrong-code") }
        }
        let locked = try await waitForSnapshot(host) { ($0.idConnect?.lockedUntil ?? 0) > 0 }
        guard let lockedCode = locked.idConnect?.code else { throw CheckError("Lockout state missing refreshed code") }
        try await reject("locked") { try await outsider.connect(outsiderTarget, cached: nil, secret: lockedCode) }
        print("PASS five incorrect proofs and refusal of the correct refreshed code while locked")

        let same = try await waitForSnapshot(own) { $0.devices.contains { $0.nid == address && $0.status == .connectable } }
        let ownRunner = AccountRouteRunner(bridge: own)
        var listTarget = try makeTarget(same, nid: address)
        listTarget.discoversByID = false
        let listed = try await ownRunner.connect(listTarget, cached: nil)
        try check(listed.session == nil && listed.cache.credential.scope == .full, "Directory selection did not use the account mode")
        try await control(listed, kernel: own)
        try await endpoint.checkRelayDatagrams(listed.lease)
        listed.lease.close()
        print("PASS same-account device list uses relay DTLS with delayed host bind")

        let ownRoute = try await ownRunner.connect(makeTarget(same, nid: address), cached: nil)
        defer { ownRoute.lease.close() }
        try check(ownRoute.session == nil && ownRoute.cache.credential.scope == .full, "Same-account ID did not use the account mode")
        try await control(ownRoute, kernel: own)
        try await endpoint.checkRelayDatagrams(ownRoute.lease)
        print("PASS typed same-account ID uses the full account handshake and relay DTLS with delayed host bind")

        // Simulate a pre-hint account service and an explicit TCP-only route
        // against the same authenticated, UDP-capable ticket node.
        guard var fields = try JSONSerialization.jsonObject(with: JSONEncoder().encode(ownRoute.lease.route)) as? [String: Any] else {
            throw CheckError("Expected a relay route object")
        }
        for hint: Bool? in [nil, false] {
            fields["udp"] = hint
            let route = try JSONDecoder().decode(AccountRoutePlan.Route.self, from: JSONSerialization.data(withJSONObject: fields))
            let opened = try await AccountIDConnection.openRelay(route, session: nil, through: own)
            defer { opened.bridge.stop() }
            try check(opened.bridge.datagramsAvailable == (hint == nil), "Incorrect legacy or TCP-only relay probe policy")
        }
        print("PASS authenticated legacy node discovery and explicit TCP-only relay route")
        await own.stop()
        await lockout.stop()
        await viewer.stop()
        await otherHost.stop()
        await host.stop()
    }

    @MainActor private static func signIn(_ helper: URL, _ root: URL, _ fixture: Fixture, _ device: String,
        _ username: String, _ password: String, hosting: Bool = false) async throws -> AccountKernelProcess {
        let key = try PairingKey.generate().data
        let client = AccountKernelProcess(executable: helper, stateDirectory: root.appendingPathComponent(device), testLoopback: true) {
            .init(storageKey: key, device: .init(name: device, platform: "macos", model: "Synthetic ID check", appVersion: "0.8.0",
                osVersion: "14.0", caps: hosting ? ["host", "viewer", "qdax1", "scope-full1"] : ["viewer", "qdax1"]),
                defaultServer: "", foreground: true)
        }
        struct Ack: Decodable {}
        let _: Ack = try await client.call("account.server.set", params: ["url": fixture.origin, "fingerprint": fixture.fingerprint])
        let _: Ack = try await client.call("account.login.password", params: ["username": username, "password": password])
        _ = try await waitForSnapshot(client) { $0.phase == .loggedIn }
        return client
    }
}
