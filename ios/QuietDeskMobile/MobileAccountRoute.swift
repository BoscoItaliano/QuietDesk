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
    public let lineName: String
    public let reusedCredential: Bool
    let relayBridge: RelayViewerBridge?
    let udpEnabled: Bool?
    let isDirect: Bool
    let offer: MobileIDOffer?
    let membership: MobileAccountMembership
    private let lineID: String?
    private let release: @Sendable () -> Void
    private let alternate: (@MainActor () async throws -> MobileAccountRoute)?
    private let lock = NSLock()
    private var closed = false

    fileprivate init(target: AccountDeviceIdentity, credential: AccountSessionCredential, endpoint: Endpoint,
                     candidate: AccountRoutePlan.Route, lineName: String, reusedCredential: Bool,
                     relayBridge: RelayViewerBridge?, offer: MobileIDOffer?, membership: MobileAccountMembership,
                     alternate: (@MainActor () async throws -> MobileAccountRoute)?,
                     release: @escaping @Sendable () -> Void) {
        self.target = target
        self.credential = credential
        self.endpoint = endpoint
        lineID = candidate.line
        self.lineName = lineName
        self.reusedCredential = reusedCredential
        self.relayBridge = relayBridge
        udpEnabled = candidate.udp
        isDirect = candidate.kind == .lan
        self.offer = offer
        self.membership = membership
        self.alternate = alternate
        self.release = release
    }

    deinit { close() }

    public func close() { close(result: .failed) }

    func close(result: AccountIDConnection.Result) {
        if closeEndpoint() { offer?.finish(result) }
    }

    @MainActor
    func takeAlternate() -> (@MainActor () async throws -> MobileAccountRoute)? {
        guard let alternate, closeEndpoint() else { return nil }
        return alternate
    }

    private func closeEndpoint() -> Bool {
        let first = lock.withLock {
            guard !closed else { return false }
            closed = true
            return true
        }
        if first { release() }
        return first
    }

    var diagnosticControlRoute: DiagnosticRoute.Control {
        if relayBridge != nil { return .relay }
        return lineID == nil ? .direct : .tailnet
    }

    public var auditRoute: String {
        if relayBridge != nil { return "relay" }
        return lineID.map { "line:\($0)" } ?? "lan"
    }
}

struct MobileIDCodeRequired: LocalizedError {
    let previouslyAuthorized: Bool

    var errorDescription: String? {
        previouslyAuthorized ? "已信任凭据未获接受，请重新输入验证码。" : "请输入对方设备的验证码或访问密码。"
    }
}

final class MobileIDOffer: @unchecked Sendable {
    let id: String
    private let bridge: any AccountKernelBridge
    private let lock = NSLock()
    private var ended = false
    private var beganAt: TimeInterval?

    init(id: String, bridge: any AccountKernelBridge) {
        self.id = id
        self.bridge = bridge
    }

    deinit { finish(.failed) }

    func begin(route: AccountIDConnection.Route) async throws {
        try await AccountIDConnection.begin(id, role: .viewer, route: route, through: bridge)
        lock.withLock { beganAt = SessionClock.uptime }
    }

    func finish(_ result: AccountIDConnection.Result) {
        let seconds: Int64? = lock.withLock {
            guard !ended else { return nil }
            ended = true
            return beganAt.map { Int64(max(0, SessionClock.uptime - $0)) } ?? 0
        }
        guard let seconds else { return }
        let id = self.id
        let bridge = self.bridge
        Task.detached { try? await AccountIDConnection.end(id, result: result, seconds: seconds, through: bridge) }
    }
}

@MainActor
final class MobileAccountRouteExecutor {
    private struct OpenRequest: Encodable {
        let line: String
        let ip: String
        let port: UInt16
        let session: String?
    }
    private struct OpenReply: Decodable { let localPort: UInt16 }
    private struct CloseReply: Decodable { let ok: Bool }
    private struct CloseRequest: Encodable { let localPort: UInt16 }
    private enum Authentication {
        case account(AccountDeviceIdentity, reuse: Bool)
        case organization(AccountTeamDevice, AccountDeviceIdentity)
        case code(ExchangeCode)
        case persistent(MobileIDApproval)
    }

    private struct ExchangeCode {
        let nid: Int
        let secret: String
    }

    private struct CacheEntry {
        let account: UUID
        let credential: AccountSessionCredential
    }

    private weak var bridge: MobileAccountManager?
    private var cache: [UUID: CacheEntry] = [:]
    private let queue = DispatchQueue(label: "local.quietdesk.mobile.account.exchange", qos: .userInitiated)

    init(bridge: MobileAccountManager) { self.bridge = bridge }

    func invalidate(_ device: UUID) { cache.removeValue(forKey: device) }

    func reconcile(_ snapshot: AccountStateSnapshot, previouslyRevoked: [UUID: Int64]) {
        guard snapshot.phase == .loggedIn, let account = snapshot.account?.id else {
            cache.removeAll()
            return
        }
        let revoked = snapshot.revocations(newerThan: previouslyRevoked)
        let present = Set(snapshot.devices.map(\.uuid))
        let now = Date().timeIntervalSince1970
        cache = cache.filter { id, entry in
            entry.account == account && present.contains(id) && !revoked.contains(id) && Double(entry.credential.exp) > now
        }
    }

    func open(device: UUID, membership: MobileAccountMembership, reuse: Bool) async throws -> MobileAccountRoute {
        guard let bridge else { throw DeskError.invalid("账号内核尚未启动") }
        let plan: AccountRoutePlan
        do {
            plan = try await AccountIDConnection.routes(for: device, through: bridge)
        } catch let failure as AccountKernelError where failure.code == "no_route" {
            let name = bridge.snapshot?.devices.first(where: { $0.uuid == device })?.name ?? "设备"
            throw AccountKernelError(code: failure.code, message: "无法连接「\(name)」：\(failure.message)")
        }
        guard plan.mode == .account, plan.session == nil, let identity = plan.target.identity, identity.uuid == device else {
            throw DeskError.invalid("账号线路计划无效")
        }
        return try await select(from: plan.routes[...], name: plan.target.name,
                                authentication: .account(identity, reuse: reuse), membership: membership, offer: nil)
    }

    func open(team device: AccountTeamDevice, membership: MobileAccountMembership,
              onAwaitingHostResult: @escaping @Sendable () async -> Void) async throws -> MobileAccountRoute {
        guard let bridge else { throw CancellationError() }
        let plan = try await device.routes(through: bridge)
        guard AccountTeamScope(bridge.snapshot) == device.scope, plan.mode == .organization, plan.session == nil, let identity = plan.target.identity else {
            throw DeskError.invalid("团队线路计划无效")
        }
        return try await select(from: plan.routes[...], name: device.name, authentication: .organization(device, identity),
                                membership: membership, offer: nil, onAwaitingHostResult: onAwaitingHostResult)
    }

    func open(address: AccountAddress, membership: MobileAccountMembership, secret: String?,
              approval: MobileIDApproval?, onAwaitingHostResult: @escaping @Sendable () async -> Void) async throws -> MobileAccountRoute {
        guard let bridge else { throw DeskError.invalid("账号内核尚未启动") }
        let plan = try await AccountIDConnection.routes(for: address, through: bridge)
        let offer = plan.session.map { MobileIDOffer(id: $0, bridge: bridge) }
        do {
            guard MobileAccountMembership(bridge.snapshot) == membership else { throw CancellationError() }
            let authentication: Authentication
            switch plan.mode {
            case .organization:
                throw DeskError.invalid("设备 ID 线路计划无效")
            case .account:
                guard offer == nil, let identity = plan.target.identity else { throw DeskError.invalid("账号线路计划无效") }
                authentication = .account(identity, reuse: true)
            case .code:
                guard offer != nil else { throw DeskError.invalid("连接已过期，请重新发起。") }
                if let secret, !secret.isEmpty {
                    authentication = .code(ExchangeCode(nid: address.nid, secret: secret))
                } else if let approval, approval.membership == membership, approval.target.nid == address.nid {
                    if let target = plan.target.uuid, target != approval.target.uuid {
                        throw MobileIDCodeRequired(previouslyAuthorized: true)
                    }
                    authentication = .persistent(approval)
                } else {
                    throw MobileIDCodeRequired(previouslyAuthorized: false)
                }
            }
            return try await select(from: plan.routes[...], name: plan.target.name, authentication: authentication,
                                    membership: membership, offer: offer, onAwaitingHostResult: onAwaitingHostResult)
        } catch {
            offer?.finish(.failed)
            throw error
        }
    }

    private func select(from routes: ArraySlice<AccountRoutePlan.Route>, name: String, authentication: Authentication,
                        membership: MobileAccountMembership, offer: MobileIDOffer?,
                        onAwaitingHostResult: (@Sendable () async -> Void)? = nil,
                        requireProxy: Bool = false) async throws -> MobileAccountRoute {
        guard let bridge else { throw CancellationError() }
        var failure: (any Error)?
        var stages: [AccountExchangeFailure] = []
        var requiresProxy = requireProxy
        for index in routes.indices {
            try Task.checkCancellation()
            guard MobileAccountMembership(bridge.snapshot) == membership else { throw CancellationError() }
            let candidate = routes[index]
            if offer != nil && candidate.kind == .lan { continue }
            if let relay = candidate.relay {
                switch authentication {
                case .account(let identity, _) where relay.deviceID != identity.uuid:
                    continue
                case .persistent(let approval) where relay.deviceID != approval.target.uuid:
                    throw MobileIDCodeRequired(previouslyAuthorized: true)
                default: break
                }
            }

            let proxied = switch candidate.kind {
            case .lan: OutboundProxyRouting.required(.direct)
            case .relay: OutboundProxyRouting.required(.relay)
            case .line: false
            }
            if requiresProxy && !proxied { continue }
            requiresProxy = proxied

            let endpoint: MobileAccountRoute.Endpoint
            let lease: @Sendable () -> Void
            var relay: RelayViewerBridge?
            do {
                switch candidate.kind {
                case .lan:
                    guard let host = candidate.host, !host.isEmpty, candidate.port != 0 else {
                        throw DeskError.invalid("账号线路地址无效")
                    }
                    endpoint = .init(host: host, port: candidate.port)
                    lease = {}
                case .line:
                    guard let id = candidate.line, let ip = candidate.ip, !ip.isEmpty, candidate.port != 0 else {
                        throw DeskError.invalid("账号线路地址无效")
                    }
                    let request = OpenRequest(line: id, ip: ip, port: candidate.port, session: offer?.id)
                    let opened = try await Task.detached {
                        try await bridge.call("account.line.open", params: request, as: OpenReply.self)
                    }.value
                    guard opened.localPort != 0 else { throw DeskError.invalid("无法建立账号线路") }
                    endpoint = .init(host: "127.0.0.1", port: opened.localPort)
                    lease = { [weak bridge] in
                        guard let bridge else { return }
                        Task.detached {
                            let _: CloseReply? = try? await bridge.call("account.line.close", params: CloseRequest(localPort: opened.localPort))
                        }
                    }
                case .relay:
                    let opened = try await AccountIDConnection.openRelay(candidate, session: offer?.id, through: bridge)
                    endpoint = .init(host: "127.0.0.1", port: opened.port)
                    relay = opened.bridge
                    lease = { opened.bridge.stop() }
                }
            } catch is CancellationError {
                throw CancellationError()
            } catch {
                failure = error
                continue
            }

            do {
                try Task.checkCancellation()
                guard MobileAccountMembership(bridge.snapshot) == membership else { throw CancellationError() }
                var title: String
                switch candidate.kind {
                case .lan: title = "局域网直连"
                case .line: title = bridge.snapshot?.lines.first(where: { $0.id == candidate.line })?.name ?? "账号线路"
                case .relay: title = "平台中继线路"
                }

                if proxied { title += " · 出站代理 · 代理端 DNS" }

                func selected(_ target: AccountDeviceIdentity, _ credential: AccountSessionCredential, reused: Bool,
                              alternate: (@MainActor () async throws -> MobileAccountRoute)? = nil) -> MobileAccountRoute {
                    MobileAccountRoute(target: target, credential: credential, endpoint: endpoint,
                                       candidate: candidate, lineName: title, reusedCredential: reused,
                                       relayBridge: relay, offer: offer, membership: membership,
                                       alternate: alternate, release: lease)
                }

                let exchange: AccountExchangeTarget
                switch authentication {
                case .account(let identity, let reuse):
                    if reuse, let cached = cache[identity.uuid], cached.account == membership.accountID,
                       Double(cached.credential.exp) > Date().timeIntervalSince1970 {
                        return selected(identity, cached.credential, reused: true)
                    }
                    exchange = .account(identity.uuid)
                case .organization(let device, let identity):
                    exchange = device.exchangeTarget(audience: identity.uuid)
                case .code(let code):
                    guard let offer else { throw DeskError.invalid("连接已过期，请重新发起。") }
                    exchange = .code(nid: code.nid, secret: code.secret, session: offer.id)
                case .persistent(let approval):
                    let value = approval.credential
                    let credential = try AccountSessionCredential(id: value.id, key: value.key.data, scope: .desktop,
                                                                  exp: 0, persistent: true)
                    let remaining = routes[routes.index(after: index)...]
                    let next: (@MainActor () async throws -> MobileAccountRoute)?
                    if remaining.isEmpty {
                        next = nil
                    } else {
                        next = { [self] in
                            do {
                                return try await select(from: remaining, name: name, authentication: authentication,
                                                        membership: membership, offer: offer, requireProxy: proxied)
                            } catch {
                                offer?.finish(.failed)
                                throw error
                            }
                        }
                    }
                    return selected(approval.target, credential, reused: true, alternate: next)
                }

                let connection: NWConnection
                do {
                    connection = try await readyConnection(endpoint, direct: candidate.kind == .lan)
                } catch is CancellationError {
                    throw CancellationError()
                } catch {
                    lease()
                    failure = error
                    continue
                }
                let result = try await AccountExchange.request(connection: connection, bridge: bridge, target: exchange,
                                                               onAwaitingHostResult: onAwaitingHostResult)
                switch result {
                case .approved(let credential, let peer):
                    switch authentication {
                    case .account(let identity, _):
                        guard peer.uuid == identity.uuid, credential.scope == .full else {
                            throw DeskError.invalid("对端返回的账号权限无效")
                        }
                        cache[peer.uuid] = CacheEntry(account: membership.accountID, credential: credential)
                    case .organization(let device, let identity):
                        guard AccountTeamScope(bridge.snapshot) == device.scope, peer.uuid == identity.uuid, peer.nid == identity.nid,
                              credential.scope == .desktop, !credential.persistent else {
                            throw DeskError.invalid("对端返回的团队权限无效")
                        }
                    case .code(let code):
                        guard peer.nid == code.nid, credential.scope == .desktop,
                              candidate.relay.map({ $0.deviceID == peer.uuid }) ?? true else {
                            throw DeskError.invalid("对端返回的设备身份或权限无效")
                        }
                    case .persistent: break
                    }
                    try Task.checkCancellation()
                    guard MobileAccountMembership(bridge.snapshot) == membership else { throw CancellationError() }
                    return selected(peer, credential, reused: false)
                case .rejected(let rejection):
                    throw AccountKernelError(code: rejection.reason, message: AccountIDConnection.message(for: rejection))
                }
            } catch let error as AccountExchangeFailure {
                let relayFailure = relay?.setupFailure
                lease()
                if case .organization = authentication, !error.sentPrefix, error.underlyingError is AccountKernelError {
                    throw error.underlyingError
                }
                guard error.allowsAlternateRoute else { throw error.underlyingError }
                failure = relayFailure ?? error
                if relayFailure == nil { stages.append(error) }
            } catch {
                lease()
                throw error
            }
        }
        if !stages.isEmpty, stages.count == routes.count, stages.allSatisfy(\.closedAfterPrefix) {
            if case .organization = authentication { throw DeskError.invalid("对端无法建立团队桌面连接") }
            throw DeskError.invalid(offer == nil
                ? "对端版本不支持账号直连，请升级对端或改用配对码连接。"
                : "对端版本过低。")
        }
        throw DeskError.invalid("无法连接「\(name)」：\(failure?.localizedDescription ?? "没有可用线路")")
    }

    private func readyConnection(_ endpoint: MobileAccountRoute.Endpoint, direct: Bool) async throws -> NWConnection {
        guard let port = NWEndpoint.Port(rawValue: endpoint.port) else { throw DeskError.invalid("端口无效") }
        let proxy = direct ? try OutboundProxyRouting.proxy(.direct) : nil
        let parameters = NWParameters.tcp
        let destination = try proxy?.endpoint(for: endpoint.host, port: port, using: parameters)
            ?? .hostPort(host: NWEndpoint.Host(endpoint.host), port: port)
        let dial = NWConnection(to: destination, using: parameters)
        do {
            let _: Void = try await CallbackOperation.run { finish in
                dial.stateUpdateHandler = { state in
                    switch state {
                    case .ready: finish(.success(()))
                    case .failed(let error):
                        if proxy != nil { finish(.failure(OutboundProxy.Failure(transportError: error))) }
                        else { finish(.failure(error)) }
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
