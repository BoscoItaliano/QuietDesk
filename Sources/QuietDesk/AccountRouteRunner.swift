import Foundation
import Network
import QuietDeskCore

struct AccountLaunchTarget: Sendable {
    let peer: AccountPeerState
    let accountID: UUID
    let installationID: UUID
    let serverURL: String
    let recordID: UUID?
    let savesRecord: Bool

    var address: String { "qd:\(peer.nid)" }

    func matches(_ snapshot: AccountStateSnapshot?) -> Bool {
        guard let snapshot else { return false }
        return snapshot.phase == .loggedIn && snapshot.account?.id == accountID
            && snapshot.device.uuid == installationID && snapshot.server.url == serverURL
    }
}

@MainActor
final class AccountRouteLease {
    let host: String
    let port: UInt16
    let route: AccountRoutePlan.Route
    private let bridge: any AccountKernelBridge
    private var localPort: UInt16?

    init(host: String, port: UInt16, route: AccountRoutePlan.Route, bridge: any AccountKernelBridge, localPort: UInt16? = nil) {
        self.host = host
        self.port = port
        self.route = route
        self.bridge = bridge
        self.localPort = localPort
    }

    func close() {
        guard let localPort else { return }
        self.localPort = nil
        let bridge = bridge
        Task { await AccountRouteRunner.close(localPort, through: bridge) }
    }

    var forwardPort: UInt16? { localPort }
}

@MainActor
struct AccountRouteRunner {
    struct Cache: Sendable {
        let route: AccountRoutePlan.Route
        let credential: AccountSessionCredential
        let host: AccountDeviceIdentity

        var valid: Bool { credential.exp > Int64(Date().timeIntervalSince1970) }
    }

    struct Resolved {
        let lease: AccountRouteLease
        let cache: Cache
        let reusedCredential: Bool
    }

    private struct Peer: Encodable { let uuid: String }
    private struct Open: Encodable { let line: String; let ip: String; let port: UInt16 }
    private struct Opened: Decodable { let localPort: UInt16 }
    private struct Port: Encodable { let localPort: UInt16 }
    private struct OK: Decodable { let ok: Bool }
    private struct Path: Decodable { let path: String? }
    private struct Report: Encodable {
        let peer: String
        let role = "viewer"
        let mode = "account"
        let route: String
        let startedAt: Int64
        let endedAt: Int64
        let result: String
        let reason: String
    }

    let bridge: any AccountKernelBridge

    func connect(_ target: AccountLaunchTarget, cached: Cache?) async throws -> Resolved {
        if let cached, cached.valid, cached.host.uuid == target.peer.uuid {
            do {
                let lease = try await open(cached.route)
                return Resolved(lease: lease, cache: cached, reusedCredential: true)
            } catch is CancellationError { throw CancellationError() }
            catch { try Task.checkCancellation() }
        }
        let plan: AccountRoutePlan = try await bridge.call("account.routes", params: Peer(uuid: target.peer.uuid.uuidString.lowercased()))
        guard plan.mode == .account, plan.target.uuid == target.peer.uuid else {
            throw AccountKernelError(code: "handshake", message: "账号线路的目标与所选设备不一致")
        }
        var lastFailure: Error?
        var closedAfterPrefix = 0
        for route in plan.routes {
            try Task.checkCancellation()
            let lease: AccountRouteLease
            do { lease = try await open(route) }
            catch { lastFailure = error; continue }
            do {
                let socket = try await readyConnection(host: lease.host, port: lease.port,
                    timeout: route.kind == .lan ? .milliseconds(1500) : .seconds(5))
                let outcome = try await AccountExchange.request(connection: socket, bridge: bridge, target: .account(target.peer.uuid))
                switch outcome {
                case .approved(let credential, let host):
                    guard credential.scope == .full, host.uuid == target.peer.uuid else {
                        throw AccountKernelError(code: "handshake", message: "对方返回的账号凭据不适用于此设备")
                    }
                    try Task.checkCancellation()
                    return Resolved(lease: lease, cache: Cache(route: route, credential: credential, host: host), reusedCredential: false)
                case .rejected(let rejection):
                    throw AccountKernelError(code: rejection.reason,
                        message: rejection.message ?? "对方拒绝了账号连接")
                }
            } catch let failure as AccountExchangeFailure {
                lease.close()
                if !failure.allowsAlternateRoute { throw failure }
                lastFailure = failure
                if failure.closedAfterPrefix { closedAfterPrefix += 1 }
            } catch let refusal as AccountKernelError where refusal.code != "no_route" {
                lease.close()
                throw refusal
            } catch {
                lease.close()
                try Task.checkCancellation()
                lastFailure = error
            }
        }
        try Task.checkCancellation()
        if closedAfterPrefix > 0, closedAfterPrefix == plan.routes.count {
            throw AccountKernelError(code: "unsupported", message: "对端版本不支持账号直连，请升级对端或改用配对码连接。")
        }
        throw AccountKernelError(code: "no_route", message: lastFailure?.localizedDescription ?? "没有可达线路")
    }

    func open(_ route: AccountRoutePlan.Route) async throws -> AccountRouteLease {
        guard route.port > 0 else { throw invalidRoute }
        switch route.kind {
        case .lan:
            guard let host = route.host, !host.isEmpty else { throw invalidRoute }
            return AccountRouteLease(host: host, port: route.port, route: route, bridge: bridge)
        case .line:
            guard let id = route.line, let ip = route.ip, !id.isEmpty, !ip.isEmpty else { throw invalidRoute }
            let bridge = bridge
            let request = Open(line: id, ip: ip, port: route.port)
            // Await ownership even if the UI has canceled, so a late allocated bridge can be closed.
            let opening = Task.detached {
                try await bridge.call("account.line.open", params: request, as: Opened.self)
            }
            let opened = try await opening.value
            guard opened.localPort > 0 else { throw invalidRoute }
            if Task.isCancelled {
                await Self.close(opened.localPort, through: bridge)
                throw CancellationError()
            }
            return AccountRouteLease(host: "127.0.0.1", port: opened.localPort, route: route,
                                     bridge: bridge, localPort: opened.localPort)
        case .relay:
            throw invalidRoute
        }
    }

    func actualPath(for lease: AccountRouteLease) async -> String? {
        guard let localPort = lease.forwardPort else { return nil }
        let path: Path? = try? await bridge.call("account.line.path", params: Port(localPort: localPort))
        return path?.path
    }

    static func label(_ route: AccountRoutePlan.Route, path: String? = nil) -> String {
        if route.kind == .lan { return "局域网直连" }
        let title = route.line == "platform" ? "公共网络" : "个人线路"
        if path == "p2p" { return title + " · P2P" }
        if path == "derp" { return title + " · DERP" }
        return title
    }

    func report(target: AccountLaunchTarget, route: AccountRoutePlan.Route, startedAt: Date, success: Bool) {
        let end = Int64(Date().timeIntervalSince1970)
        let start = min(end, Int64(startedAt.timeIntervalSince1970))
        let report = Report(peer: target.peer.uuid.uuidString.lowercased(),
            route: route.kind == .lan ? "lan" : "line:\(route.line ?? "platform")",
            startedAt: start, endedAt: end, result: success ? "ok" : "failed", reason: "")
        let bridge = bridge
        Task { let _: OK? = try? await bridge.call("account.session.report", params: report) }
    }

    static func close(_ port: UInt16, through bridge: any AccountKernelBridge) async {
        let _: OK? = try? await bridge.call("account.line.close", params: Port(localPort: port))
    }

    private var invalidRoute: AccountKernelError {
        AccountKernelError(code: "no_route", message: "账号服务返回的线路不可用")
    }

    private func readyConnection(host: String, port: UInt16, timeout: Duration) async throws -> NWConnection {
        let socket = NWConnection(host: NWEndpoint.Host(host), port: NWEndpoint.Port(rawValue: port)!, using: .tcp)
        do {
            let _: Void = try await withTaskCancellationHandler {
                try await CallbackOperation.run { finish in
                    socket.stateUpdateHandler = { state in
                        switch state {
                        case .ready: finish(.success(()))
                        case .failed(let error): finish(.failure(error))
                        case .cancelled: finish(.failure(CancellationError()))
                        default: break
                        }
                    }
                    socket.start(queue: DispatchQueue.global(qos: .userInitiated))
                    Task {
                        try? await Task.sleep(for: timeout)
                        finish(.failure(AccountKernelError(code: "no_route", message: "线路连接超时")))
                    }
                }
            } onCancel: { socket.cancel() }
            socket.stateUpdateHandler = nil
            return socket
        } catch {
            socket.cancel()
            throw error
        }
    }
}
