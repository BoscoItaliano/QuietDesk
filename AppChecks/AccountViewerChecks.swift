import Foundation
import Network
@testable import QuietDeskCore

private struct FixtureFailure: LocalizedError {
    let text: String
    var errorDescription: String? { text }
}

private final class HostKeys: @unchecked Sendable {
    private let lock = NSLock()
    private var keys: [UUID: PairingKey] = [:]
    private var denying = false
    private var dropNextExchange = false

    func key(_ id: UUID) -> PairingKey? { lock.withLock { keys[id] } }
    func remove(_ id: UUID) { lock.withLock { keys[id] = nil } }
    func deny(_ value: Bool) { lock.withLock { denying = value } }
    func dropOneExchange() { lock.withLock { dropNextExchange = true } }

    func shouldDropExchange() -> Bool {
        lock.withLock {
            defer { dropNextExchange = false }
            return dropNextExchange
        }
    }

    func decide(_ decision: AccountExchangeDecision) -> AccountExchangeAuthorization {
        lock.withLock {
            guard !denying, let random = try? PairingKey.generate(),
                  let credential = try? AccountSessionCredential(id: UUID(), key: random.data, scope: .full,
                                                                  exp: decision.exp, persistent: false) else { return .deny }
            keys[credential.id] = credential.pairingKey
            return .allow(credential)
        }
    }
}

private actor CountingBridge: AccountKernelBridge {
    let inner: any AccountKernelBridge
    private(set) var opens = 0
    private(set) var handshakes = 0
    init(_ inner: any AccountKernelBridge) { self.inner = inner }

    func request(_ json: Data) async throws -> Data {
        struct Operation: Decodable { let op: String }
        let op = try JSONDecoder().decode(Operation.self, from: json).op
        if op == "account.line.open" { opens += 1 }
        if op == "qdax.viewer.start" { handshakes += 1 }
        return try await inner.request(json)
    }
}

@main
struct AccountViewerChecks {
    struct Empty: Encodable {}
    struct OK: Decodable { let ok: Bool }
    struct Credentials: Encodable { let username: String; let password: String }
    struct Accepted: Decodable { let accepted: Bool }
    struct Host: Encodable { let sharing = true; let port: UInt16; let udp = false; let lan: [String] }
    struct PeerID: Encodable { let uuid: String }
    struct Port: Encodable { let localPort: UInt16 }
    struct Path: Decodable { let path: String? }
    struct LineState: Encodable { let line: String; let enabled: Bool }

    @MainActor
    static func main() async {
        do { try await run() }
        catch { print("FAIL macOS account viewer: \(error.localizedDescription)"); exit(1) }
    }

    @MainActor
    private static func run() async throws {
        let args = CommandLine.arguments
        guard args.count == 5, let password = readLine() else { throw FixtureFailure(text: "missing local fixture inputs") }
        let executable = URL(fileURLWithPath: args[1])
        let root = URL(fileURLWithPath: args[2], isDirectory: true)
        let server = args[3], localAddress = args[4]
        func helper(_ name: String, key: UInt8) -> AccountKernelProcess {
            AccountKernelProcess(executable: executable, stateDirectory: root.appendingPathComponent(name), testLoopback: true) {
                AccountKernelStart(storageKey: Data(repeating: key, count: 32),
                    device: .init(name: name, platform: "macos", model: "Fixture", appVersion: "0.7.3", osVersion: "14.0",
                                  caps: ["host", "viewer", "qdax1", "scope-full1"]),
                    defaultServer: server, foreground: true)
            }
        }
        let host = helper("mac-viewer-host", key: 82)
        let viewer = helper("mac-viewer-client", key: 83)
        let counting = CountingBridge(viewer)
        let keys = HostKeys()
        let parameters = try ConnectionApproval.serverParameters(legacyKey: PairingKey.generate(), lookup: { keys.key($0) })
        let listener = try NWListener(using: parameters, on: .any)
        let queue = DispatchQueue(label: "checks.mac.account.viewer")
        listener.newConnectionHandler = { connection in
            Task {
                do {
                    try await start(connection, queue: queue)
                    if MediaSecureTransport.negotiatedRole(on: connection) != nil {
                        try await serveEcho(on: connection)
                    } else if keys.shouldDropExchange() {
                        connection.cancel()
                    } else {
                        _ = try await AccountExchange.serve(connection: connection, bridge: host) { keys.decide($0) }
                    }
                } catch { connection.cancel() }
            }
        }
        let port: UInt16 = try await CallbackOperation.run { finish in
            listener.stateUpdateHandler = { state in
                switch state {
                case .ready:
                    if let port = listener.port?.rawValue { finish(.success(port)) }
                case .failed(let error): finish(.failure(error))
                default: break
                }
            }
            listener.start(queue: queue)
        }
        defer { listener.cancel() }
        let _: OK = try await host.call("account.host.set", params: Host(port: port, lan: [localAddress]))
        let credentials = Credentials(username: "mac-viewer-fixture", password: password)
        let _: Accepted = try await host.call("account.login.password", params: credentials)
        let _: Accepted = try await viewer.call("account.login.password", params: credentials)
        let hostState = try await waitState(host) { $0.phase == .loggedIn && $0.lines.contains { $0.state == .running } }
        let clientState = try await waitState(viewer) { state in
            state.phase == .loggedIn && state.lines.contains { $0.state == .running }
                && state.devices.contains { $0.uuid == hostState.device.uuid && $0.status == .connectable }
        }
        guard let peer = clientState.devices.first(where: { $0.uuid == hostState.device.uuid }), let profile = clientState.account else {
            throw FixtureFailure(text: "real fixture host missing from directory")
        }
        let target = AccountLaunchTarget(peer: peer, nid: peer.nid, accountID: profile.id, installationID: clientState.device.uuid,
                                         serverURL: server, recordID: nil, savesRecord: false)
        let runner = AccountRouteRunner(bridge: counting)
        let first = try await runner.connect(target, cached: nil)
        try require(first.lease.route.kind == .lan, "direct real LAN was not selected")
        for role: MediaChannelRole in [.control, .fileTransfer, .portMapping] { try await echo(first, role: role, queue: queue) }
        first.lease.close()
        print("PASS macOS account route takes real LAN and opens full file and mapping TLS channels")
        let handshakes = await counting.handshakes
        let again = try await runner.connect(target, cached: first.cache)
        let countAfterCache = await counting.handshakes
        try require(again.reusedCredential && countAfterCache == handshakes, "reconnect did not reuse its cached credential")
        try await echo(again, role: .control, queue: queue)
        keys.remove(again.cache.credential.id)
        var oldRejected = false
        do { try await echo(again, role: .control, queue: queue) } catch { oldRejected = true }
        try require(oldRejected, "retired credential still opened a TLS channel")
        again.lease.close()
        let renewed = try await runner.connect(target, cached: nil)
        try require(renewed.cache.credential.id != again.cache.credential.id, "fresh QDAX did not replace the retired credential")
        try await echo(renewed, role: .control, queue: queue)
        renewed.lease.close()
        print("PASS account reconnect reuses a valid credential and replaces a rejected one via real QDAX")

        keys.deny(true)
        let initialOpens = await counting.opens
        do {
            let unexpected = try await runner.connect(target, cached: nil)
            unexpected.lease.close()
            throw FixtureFailure(text: "a denied peer was granted credentials")
        } catch let refusal as AccountKernelError {
            try require(refusal.code == "denied", "wrong handshake denial")
        }
        let afterRefusal = await counting.opens
        try require(afterRefusal == initialOpens, "a decisive denial retried a different route")
        keys.deny(false)
        let deadline = ContinuousClock.now + .seconds(16)
        let peerID = PeerID(uuid: peer.uuid.uuidString.lowercased())
        while true {
            if let plan: AccountRoutePlan = try? await viewer.call("account.routes", params: peerID),
               plan.routes.contains(where: { $0.kind == .line }) { break }
            guard ContinuousClock.now < deadline else { throw FixtureFailure(text: "no shared Headscale line for the fallback check") }
            try await Task.sleep(for: .milliseconds(100))
        }
        // Simulate the LAN peer disappearing after selection, using the isolated listener.
        keys.dropOneExchange()
        let fallback = try await runner.connect(target, cached: nil)
        try require(fallback.lease.route.kind == .line, "interrupted LAN handshake did not fall back to real Headscale")
        try await echo(fallback, role: .control, queue: queue)
        guard let forward = fallback.lease.forwardPort else { throw FixtureFailure(text: "line has no owned forward") }
        fallback.lease.close()
        let closeDeadline = ContinuousClock.now + .seconds(4)
        var closed = false
        while ContinuousClock.now < closeDeadline {
            do { let _: Path = try await viewer.call("account.line.path", params: Port(localPort: forward)) }
            catch let error as AccountKernelError where error.code == "not_found" { closed = true; break }
            try await Task.sleep(for: .milliseconds(50))
        }
        try require(closed, "closing the viewer lease left the real Headscale forward open")
        let restored = try await runner.connect(target, cached: fallback.cache)
        defer { restored.lease.close() }
        try require(restored.lease.route.kind == .lan, "a cached Headscale route overrode the reachable LAN")
        try await echo(restored, role: .control, queue: queue)
        print("PASS real denial stops fallback, unavailable LAN falls back to Headscale, and the forward is released")
        if ProcessInfo.processInfo.environment["QUIETDESK_ACCOUNT_INTEROP"] == "1" {
            try await checkLegacyAndOutage(host: host, viewer: viewer, runner: runner, target: target,
                                           port: port, hostAddress: localAddress, root: root, queue: queue)
        }
        await host.stop()
        await viewer.stop()
    }

    @MainActor
    private static func checkLegacyAndOutage(host: AccountKernelProcess, viewer: AccountKernelProcess,
                                             runner: AccountRouteRunner, target: AccountLaunchTarget,
                                             port: UInt16, hostAddress: String, root: URL, queue: DispatchQueue) async throws {
        let legacyKey = try PairingKey.generate()
        let legacy = try NWListener(using: MediaSecureTransport.tlsParameters(key: legacyKey, roles: [.control]), on: .any)
        defer { legacy.cancel() }
        legacy.newConnectionHandler = { connection in
            Task {
                defer { connection.cancel() }
                try await start(connection, queue: queue)
                try await serveEcho(on: connection)
            }
        }
        let legacyPort: UInt16 = try await CallbackOperation.run { finish in
            legacy.stateUpdateHandler = {
                switch $0 {
                case .ready:
                    if let port = legacy.port?.rawValue { finish(.success(port)) }
                case .failed(let error): finish(.failure(error))
                default: break
                }
            }
            legacy.start(queue: queue)
        }
        let _: OK = try await viewer.call("account.line.setEnabled", params: LineState(line: "platform", enabled: false))
        try await advertise(host: host, viewer: viewer, target: target, address: hostAddress, port: legacyPort)
        do {
            let unexpected = try await runner.connect(target, cached: nil)
            unexpected.lease.close()
            throw FixtureFailure(text: "a TLS-only host was accepted as QDAX")
        } catch let error as AccountKernelError {
            try require(error.code == "unsupported" && error.message.contains("配对码"),
                        "a TLS-only host did not offer the legacy pairing path")
        }
        let manual = try await openEcho(host: hostAddress, port: legacyPort, key: legacyKey, role: .control, queue: queue)
        manual.cancel()
        print("PASS TLS-only host closes the QDPX attempt, offers pairing-code guidance, and still supports a paired control connection")

        try await advertise(host: host, viewer: viewer, target: target, address: hostAddress, port: port)
        let live = try await runner.connect(target, cached: nil)
        defer { live.lease.close() }
        let stream = try await openEcho(host: live.lease.host, port: live.lease.port, key: live.cache.credential.pairingKey,
                                        role: .control, queue: queue)
        defer { stream.cancel() }
        guard let rawNID = ProcessInfo.processInfo.environment["QUIETDESK_OUTAGE_OTHER_NID"],
              let nid = Int(rawNID) else { throw FixtureFailure(text: "missing real cross-account fixture identity") }
        let other = try AccountAddress(nid: nid)
        let online = try await AccountIDConnection.routes(for: other, through: viewer)
        guard online.mode == .code, let session = online.session, online.routes.contains(where: { $0.kind == .relay }) else {
            throw FixtureFailure(text: "the enrolled cross-account target did not receive a real relay offer before outage")
        }
        try await AccountIDConnection.end(session, result: .failed, through: viewer)
        try Data().write(to: root.appendingPathComponent("request-outage"), options: .atomic)
        _ = try await waitState(viewer) { !$0.server.reachable && $0.phase == .loggedIn }
        _ = try await waitState(host) { !$0.server.reachable && $0.phase == .loggedIn }
        try await exchangeEcho(stream)
        let offline = try await runner.connect(target, cached: nil)
        defer { offline.lease.close() }
        try require(offline.lease.route.kind == .lan, "offline account connection did not use its cached LAN")
        try await echo(offline, role: .control, queue: queue)
        do {
            _ = try await AccountIDConnection.routes(for: other, through: viewer)
            throw FixtureFailure(text: "offline service issued a new cross-account ID offer")
        } catch let error as AccountKernelError {
            try require(error.code == "network", "offline cross-account ID did not surface the account service outage")
        }
        print("PASS fresh same-account LAN QDAX works offline while an enrolled cross-account ID reports network failure")
        let manualOffline = try await openEcho(host: hostAddress, port: legacyPort, key: legacyKey, role: .control, queue: queue)
        manualOffline.cancel()
        print("PASS established account control survives service shutdown; fresh offline QDAX and manual pairing still work")
    }

    private static func advertise(host: AccountKernelProcess, viewer: AccountKernelProcess, target: AccountLaunchTarget,
                                  address: String, port: UInt16) async throws {
        guard let peer = target.peer else { throw FixtureFailure(text: "compatibility target is missing its directory identity") }
        let _: OK = try await host.call("account.host.set", params: Host(port: port, lan: [address]))
        let deadline = ContinuousClock.now + .seconds(16)
        let id = PeerID(uuid: peer.uuid.uuidString.lowercased())
        while ContinuousClock.now < deadline {
            if let plan: AccountRoutePlan = try? await viewer.call("account.routes", params: id),
               plan.routes.count == 1, plan.routes.first?.kind == .lan, plan.routes.first?.port == port { return }
            try await Task.sleep(for: .milliseconds(100))
        }
        throw FixtureFailure(text: "the real directory did not publish the changed LAN port")
    }

    private static func start(_ connection: NWConnection, queue: DispatchQueue, timeout: Duration = .seconds(5)) async throws {
        let _: Void = try await CallbackOperation.run { finish in
            connection.stateUpdateHandler = { state in
                switch state {
                case .ready: finish(.success(()))
                case .failed(let error): finish(.failure(error))
                case .cancelled: finish(.failure(CancellationError()))
                default: break
                }
            }
            connection.start(queue: queue)
            Task {
                try? await Task.sleep(for: timeout)
                finish(.failure(FixtureFailure(text: "local TLS connect timed out")))
            }
        }
        connection.stateUpdateHandler = nil
    }

    @MainActor
    private static func echo(_ route: AccountRouteRunner.Resolved, role: MediaChannelRole, queue: DispatchQueue) async throws {
        let connection = try await openEcho(host: route.lease.host, port: route.lease.port, key: route.cache.credential.pairingKey,
                                            role: role, queue: queue)
        connection.cancel()
    }

    private static func openEcho(host: String, port: UInt16, key: PairingKey, role: MediaChannelRole,
                                 queue: DispatchQueue) async throws -> NWConnection {
        let connection = NWConnection(host: NWEndpoint.Host(host), port: NWEndpoint.Port(rawValue: port)!,
                                      using: try MediaSecureTransport.tlsParameters(key: key, roles: [role]))
        do {
            try await start(connection, queue: queue, timeout: .seconds(4))
            try require(MediaSecureTransport.negotiatedRole(on: connection) == role, "incorrect full-scope TLS role")
            try await exchangeEcho(connection)
            return connection
        } catch {
            connection.cancel()
            throw error
        }
    }

    private static func serveEcho(on connection: NWConnection) async throws {
        defer { connection.cancel() }
        let wire = TCPByteStream(connection)
        while !Task.isCancelled { try await wire.send(try await wire.read(count: 1)) }
    }

    private static func exchangeEcho(_ connection: NWConnection) async throws {
        let wire = TCPByteStream(connection)
        let deadline = wire.cancelAfter(seconds: 4)
        defer { deadline.cancel() }
        try await wire.send(Data([0x51]))
        let received = try await wire.read(count: 1)
        try require(received == Data([0x51]), "full-scope fixture didn't echo bytes")
    }

    private static func waitState(_ helper: AccountKernelProcess, condition: (AccountStateSnapshot) -> Bool) async throws -> AccountStateSnapshot {
        let deadline = ContinuousClock.now + .seconds(55)
        while ContinuousClock.now < deadline {
            let update: AccountStateUpdate = try await helper.call("account.state", params: Empty())
            if case .changed(let snapshot) = update, condition(snapshot) { return snapshot }
            try await Task.sleep(for: .milliseconds(100))
        }
        throw FixtureFailure(text: "real account fixture did not become ready")
    }

    private static func require(_ ok: Bool, _ text: String) throws {
        if !ok { throw FixtureFailure(text: text) }
    }
}
