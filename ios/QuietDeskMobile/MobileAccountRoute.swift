import Foundation
import Network
import QuietDeskCore

public final class MobileAccountRoute: @unchecked Sendable {
    public struct Endpoint: Equatable, Sendable {
        public let host: String
        public let port: UInt16
    }

    public let target: AccountDeviceIdentity
    public let credential: AccountSessionCredential
    public let endpoint: Endpoint
    public let lineID: String?
    public let lineName: String
    public let reusedCredential: Bool
    private let release: @Sendable () -> Void

    fileprivate init(target: AccountDeviceIdentity, credential: AccountSessionCredential, endpoint: Endpoint,
                     lineID: String?, lineName: String, reusedCredential: Bool,
                     release: @escaping @Sendable () -> Void) {
        self.target = target
        self.credential = credential
        self.endpoint = endpoint
        self.lineID = lineID
        self.lineName = lineName
        self.reusedCredential = reusedCredential
        self.release = release
    }

    private let lock = NSLock()
    private var closed = false

    deinit { close() }

    public func close() {
        let first = lock.withLock {
            guard !closed else { return false }
            closed = true
            return true
        }
        if first { release() }
    }

    public var auditRoute: String { lineID.map { "line:\($0)" } ?? "lan" }
}

@MainActor
final class MobileAccountRouteExecutor {
    private struct OpenRequest: Encodable { let line: String; let ip: String; let port: UInt16 }
    private struct OpenReply: Decodable { let localPort: UInt16 }
    private struct CloseReply: Decodable { let ok: Bool }
    private struct CloseRequest: Encodable { let localPort: UInt16 }
    private struct Target: Encodable { let uuid: String }

    private struct CacheEntry {
        let account: UUID
        let credential: AccountSessionCredential
    }

    private weak var bridge: MobileAccountManager?
    private var cache: [UUID: CacheEntry] = [:]
    private let queue = DispatchQueue(label: "local.quietdesk.mobile.account.exchange", qos: .userInitiated)

    init(bridge: MobileAccountManager) { self.bridge = bridge }

    func invalidate(_ device: UUID) { cache.removeValue(forKey: device) }

    func reconcile(_ snapshot: AccountStateSnapshot, previouslyRevoked: Set<UUID>) {
        guard snapshot.phase == .loggedIn, let account = snapshot.account?.id else {
            cache.removeAll()
            return
        }
        let revoked = Set(snapshot.revoked).subtracting(previouslyRevoked)
        let present = Set(snapshot.devices.map(\.uuid))
        let now = Date().timeIntervalSince1970
        cache = cache.filter { id, entry in
            entry.account == account && present.contains(id) && !revoked.contains(id) && Double(entry.credential.exp) > now
        }
    }

    func open(device: UUID, account: UUID, reuse: Bool) async throws -> MobileAccountRoute {
        guard let bridge else { throw DeskError.invalid("账号内核尚未启动") }
        let plan: AccountRoutePlan
        do {
            plan = try await bridge.call("account.routes", params: Target(uuid: device.uuidString.lowercased()))
        } catch let failure as AccountKernelError where failure.code == "no_route" {
            let name = bridge.snapshot?.devices.first(where: { $0.uuid == device })?.name ?? "设备"
            throw AccountKernelError(code: failure.code, message: "无法连接「\(name)」：\(failure.message)")
        }
        guard plan.mode == .account, plan.target.uuid == device, !plan.routes.isEmpty else {
            throw DeskError.invalid("账号线路计划无效")
        }

        var failure: (any Error)?
        var stages: [AccountExchangeFailure] = []
        for route in plan.routes {
            try Task.checkCancellation()
            var release: @Sendable () -> Void = {}
            do {
                let endpoint: MobileAccountRoute.Endpoint
                switch route.kind {
                case .lan:
                    guard let host = route.host, !host.isEmpty, route.port != 0 else {
                        throw DeskError.invalid("账号线路地址无效")
                    }
                    endpoint = .init(host: host, port: route.port)
                case .line:
                    guard let id = route.line, let ip = route.ip, !ip.isEmpty, route.port != 0 else {
                        throw DeskError.invalid("账号线路地址无效")
                    }
                    let opened: OpenReply = try await bridge.call("account.line.open", params: OpenRequest(line: id, ip: ip, port: route.port))
                    let port = opened.localPort
                    release = { [weak bridge] in
                        guard let bridge else { return }
                        Task {
                            let _: CloseReply? = try? await bridge.call("account.line.close", params: CloseRequest(localPort: port))
                        }
                    }
                    guard port != 0 else { throw DeskError.invalid("无法建立账号线路") }
                    endpoint = .init(host: "127.0.0.1", port: port)
                }
                try Task.checkCancellation()
                let title = route.line.flatMap { id in bridge.snapshot?.lines.first(where: { $0.id == id })?.name }
                    ?? (route.kind == .lan ? "局域网直连" : "账号线路")
                if reuse, let saved = cache[device], saved.account == account,
                   Double(saved.credential.exp) > Date().timeIntervalSince1970 {
                    return MobileAccountRoute(target: plan.target, credential: saved.credential, endpoint: endpoint,
                                              lineID: route.line, lineName: title, reusedCredential: true, release: release)
                }
                let connection = try await readyConnection(endpoint)
                switch try await AccountExchange.request(connection: connection, bridge: bridge, target: .account(device)) {
                case .approved(let credential, let peer):
                    guard peer.uuid == device, credential.scope == .full else {
                        throw DeskError.invalid("对端返回的账号权限无效")
                    }
                    cache[device] = CacheEntry(account: account, credential: credential)
                    return MobileAccountRoute(target: peer, credential: credential, endpoint: endpoint,
                                              lineID: route.line, lineName: title, reusedCredential: false, release: release)
                case .rejected(let rejection):
                    throw AccountKernelError(code: rejection.reason, message: rejection.message ?? "对方拒绝了连接")
                }
            } catch let error as AccountExchangeFailure {
                release()
                guard error.allowsAlternateRoute else { throw error.underlyingError }
                failure = error
                stages.append(error)
            } catch let error as AccountKernelError {
                release()
                // A kernel line-open error can move on to the next planned route.
                guard error.code == "line" || error.code == "not_found" || error.code == "no_route" else { throw error }
                failure = error
            } catch is CancellationError {
                release()
                throw CancellationError()
            } catch {
                release()
                failure = error
            }
        }
        if stages.count == plan.routes.count, stages.allSatisfy(closedBeforeHostReply) {
            throw DeskError.invalid("对端版本不支持账号直连，请升级对端或改用配对码连接。")
        }
        throw DeskError.invalid("无法连接「\(plan.target.name)」：\(failure?.localizedDescription ?? "没有可用线路")")
    }

    private func closedBeforeHostReply(_ failure: AccountExchangeFailure) -> Bool {
        guard failure.stage == .beforeHostReply && failure.sentPrefix else { return false }
        if case .invalid("账号握手连接已中断") = failure.underlyingError as? DeskError { return true }
        if case .posix(.ECONNRESET) = failure.underlyingError as? NWError { return true }
        return false
    }

    private func readyConnection(_ endpoint: MobileAccountRoute.Endpoint) async throws -> NWConnection {
        guard let port = NWEndpoint.Port(rawValue: endpoint.port) else { throw DeskError.invalid("端口无效") }
        let dial = NWConnection(host: NWEndpoint.Host(endpoint.host), port: port, using: .tcp)
        do {
            let _: Void = try await CallbackOperation.run { finish in
                dial.stateUpdateHandler = { state in
                    switch state {
                    case .ready: finish(.success(()))
                    case .failed(let error): finish(.failure(error))
                    case .cancelled: finish(.failure(DeskError.invalid("连接已关闭")))
                    default: break
                    }
                }
                dial.start(queue: queue)
                queue.asyncAfter(deadline: .now() + 1.5) {
                    finish(.failure(DeskError.invalid("线路连接超时")))
                }
            }
            dial.stateUpdateHandler = nil
            return dial
        } catch {
            dial.stateUpdateHandler = nil
            dial.cancel()
            throw error
        }
    }
}
