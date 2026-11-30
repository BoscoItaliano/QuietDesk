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

    func key(_ id: UUID) -> PairingKey? { lock.withLock { keys[id] } }
    func remove(_ id: UUID) { lock.withLock { keys[id] = nil } }
    func deny(_ value: Bool) { lock.withLock { denying = value } }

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
                        connection.receive(minimumIncompleteLength: 1, maximumLength: 1) { data, _, _, error in
                            guard error == nil, let data else { connection.cancel(); return }
                            connection.send(content: data, completion: .contentProcessed { _ in connection.cancel() })
                        }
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
        let target = AccountLaunchTarget(peer: peer, accountID: profile.id, installationID: clientState.device.uuid,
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
        let unreachable = "192.0.2.1"
        let _: OK = try await host.call("account.host.set", params: Host(port: port, lan: [unreachable]))
        let waitDeadline = ContinuousClock.now + .seconds(16)
        var ready = false
        while ContinuousClock.now < waitDeadline {
            if let plan: AccountRoutePlan = try? await viewer.call("account.routes", params: PeerID(uuid: peer.uuid.uuidString.lowercased())),
               plan.routes.first?.host == unreachable && plan.routes.contains(where: { $0.kind == .line }) { ready = true; break }
            try await Task.sleep(for: .milliseconds(100))
        }
        try require(ready, "real service did not deliver both ordered routes")
        let fallback = try await runner.connect(target, cached: nil)
        try require(fallback.lease.route.kind == .line, "unreachable LAN did not fall back to real Headscale")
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
        print("PASS real denial stops fallback, unavailable LAN falls back to Headscale, and the forward is released")
        await host.stop()
        await viewer.stop()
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
        let connection = NWConnection(host: NWEndpoint.Host(route.lease.host), port: NWEndpoint.Port(rawValue: route.lease.port)!,
            using: try MediaSecureTransport.tlsParameters(key: route.cache.credential.pairingKey, roles: [role]))
        defer { connection.cancel() }
        try await start(connection, queue: queue, timeout: .seconds(4))
        try require(MediaSecureTransport.negotiatedRole(on: connection) == role, "incorrect full-scope TLS role")
        let wire = TCPByteStream(connection)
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
