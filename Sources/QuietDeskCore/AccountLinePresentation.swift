import Foundation

public enum AccountLinePresentation {
    public static func showsPlatformRelays(_ snapshot: AccountStateSnapshot) -> Bool {
        snapshot.platformRelays?.isEmpty == false
    }

    public static func relayTitle(_ node: AccountPlatformRelayState) -> String {
        guard node.enabled else { return "已停用" }
        switch node.state {
        case "ready": return "可用"
        case "disabled": return "管理员已停用"
        default: return "暂不可用"
        }
    }

    public static func registeredPeers(_ node: String, in snapshot: AccountStateSnapshot) -> String {
        let names = snapshot.devices.filter { !$0.isSelf && $0.relayNode == node }.map { $0.name }
        return names.isEmpty ? "—" : names.joined(separator: "、")
    }

    public static func relayWarning(_ nodes: [AccountPlatformRelayState]) -> String? {
        guard !nodes.isEmpty else { return nil }
        if !nodes.contains(where: { $0.enabled }) {
            return "本机已停用全部平台中继节点，其他设备无法经平台中继连接本机，本机也无法经平台中继连接其他设备。"
        }
        if !nodes.contains(where: { $0.enabled && $0.state == "ready" }) {
            return "本机启用的平台中继节点当前均不可用，其他设备暂时无法经平台中继连接本机。"
        }
        return nil
    }

    public static func showsLines(_ snapshot: AccountStateSnapshot?) -> Bool {
        snapshot?.phase == .loggedIn || snapshot?.phase == .suspended
    }

    public static func canLogin(_ line: AccountLineState) -> Bool {
        line.enabled && line.enrollment == "interactive" && line.state == .needsLogin
    }

    public static func kindTitle(_ line: AccountLineState) -> String {
        switch line.kind {
        case "platform": "公共网络"
        case "headscale": "个人 Headscale"
        case "tailscale": "个人 Tailscale"
        default: "账号线路"
        }
    }

    public static func stateTitle(_ state: AccountLineState.Phase) -> String {
        switch state {
        case .disabled: "已停用"
        case .starting: "正在连接"
        case .needsLogin: "等待网页登录"
        case .needsApproval: "等待管理员批准"
        case .running: "运行中"
        case .unavailable: "暂不可用"
        case .error: "连接异常"
        }
    }

    public static func manualNodeHint(for line: AccountLineState, officialEnabled: Bool,
                                      customControlURL: String?) -> String? {
        guard line.enabled else { return nil }
        if line.kind == "tailscale" && officialEnabled {
            return "手动 Tailscale 节点已启用，可能在同一网络。两个节点独立运行，可在手动设置中停用其中的手动节点。"
        }
        guard let configured = customControlURL.flatMap(controlIdentity),
              let account = line.controlURL.flatMap(controlIdentity), configured == account else { return nil }
        return "手动 Headscale 节点使用相同的控制服务器。两个节点独立运行，可在手动设置中停用手动节点。"
    }

    private static func controlIdentity(_ text: String) -> URLComponents? {
        guard var url = URLComponents(string: text), let scheme = url.scheme?.lowercased(),
              let host = url.host?.lowercased(), !host.isEmpty else { return nil }
        url.scheme = scheme
        url.host = host.hasSuffix(".") ? String(host.dropLast()) : host
        if (scheme == "https" && url.port == 443) || (scheme == "http" && url.port == 80) {
            url.port = nil
        }
        while url.percentEncodedPath.hasSuffix("/") { url.percentEncodedPath.removeLast() }
        return url
    }

    public static func expiryNotices(for line: String, in snapshot: AccountStateSnapshot) -> [AccountNoticeState] {
        snapshot.notices.filter { $0.type == "lineExpiring" && $0.line == line }
    }

    public static func isPlatformLineID(_ id: String?) -> Bool {
        guard let id else { return false }
        return id == "platform" || id.hasPrefix("pf_")
    }

    public static func latencyLabel(_ ms: Int?) -> String? {
        guard let ms, ms > 0 else { return nil }
        return "\(ms) ms"
    }

    public static func publicNodes(in snapshot: AccountStateSnapshot) -> [AccountLineState] {
        snapshot.lines.filter { $0.kind == "platform" && !($0.nodeID?.isEmpty ?? true) }
    }

    public static func showsPublicNetworkMode(in snapshot: AccountStateSnapshot) -> Bool {
        snapshot.publicNetwork != nil && !publicNodes(in: snapshot).isEmpty
    }

    public static func defaultFixedNodeID(in snapshot: AccountStateSnapshot) -> String? {
        let nodes = publicNodes(in: snapshot)
        let selectable = nodes.filter { $0.state != .unavailable }
        if let fixed = snapshot.publicNetwork?.fixedNodeID, selectable.contains(where: { $0.nodeID == fixed }) {
            return fixed
        }
        if let serverFixed = snapshot.publicNetwork?.serverFixedNodeID, selectable.contains(where: { $0.nodeID == serverFixed }) {
            return serverFixed
        }
        if let fastest = selectable.filter({ $0.state == .running }).sorted(by: { lhs, rhs in
            let l = lhs.latencyMs ?? Int.max
            let r = rhs.latencyMs ?? Int.max
            return l == r ? lhs.id < rhs.id : l < r
        }).first?.nodeID {
            return fastest
        }
        return selectable.first?.nodeID
    }

    public static func publicNetworkSummary(in snapshot: AccountStateSnapshot) -> String? {
        let platforms = snapshot.lines.filter { $0.kind == "platform" }
        guard !platforms.isEmpty else { return nil }
        if platforms.count == 1, platforms[0].nodeID == nil {
            let line = platforms[0]
            if !line.message.isEmpty { return line.message }
            switch line.state {
            case .running: return "公共网络已连接"
            case .starting, .needsLogin: return "公共网络正在连接"
            case .needsApproval: return "公共网络等待批准"
            case .disabled: return "公共网络已停用"
            case .unavailable, .error: return "公共网络暂不可用"
            }
        }
        if let policy = snapshot.publicNetwork, policy.mode == "fixed", let fixedID = policy.fixedNodeID,
           let node = platforms.first(where: { $0.nodeID == fixedID }) {
            var detail = stateTitle(node.state)
            if node.state == .running, let latency = latencyLabel(node.latencyMs) {
                detail += " · \(latency)"
            }
            return "公共网络 · 固定 \(node.name)（\(detail)）"
        }
        let running = platforms.filter { $0.state == .running }
        if !running.isEmpty {
            let bestMs = running.compactMap(\.latencyMs).filter { $0 > 0 }.min()
            let latencySuffix = bestMs.map { " · 最优 \($0) ms" } ?? ""
            return "公共网络 · 自动择优（\(running.count)/\(platforms.count) 节点在线\(latencySuffix)）"
        }
        if platforms.contains(where: { $0.state == .starting || $0.state == .needsLogin }) {
            return "公共网络 · 自动择优（正在连接）"
        }
        if let firstMessage = platforms.first(where: { !$0.message.isEmpty })?.message {
            return firstMessage
        }
        return "公共网络暂不可用"
    }
}

public enum AccountLineCommands {
    private struct Acknowledgement: Decodable { let ok: Bool }
    private struct Line: Encodable { let line: String }
    private struct Enabled: Encodable { let line: String; let enabled: Bool }
    private struct PublicNetworkMode: Encodable { let mode: String; let fixedNodeID: String }

    private struct RelayEnabled: Encodable { let node: String; let enabled: Bool }

    public static func setPlatformRelayEnabled(_ node: String, enabled: Bool, through bridge: any AccountKernelBridge) async throws {
        let result: Acknowledgement = try await bridge.call("account.platformRelay.setEnabled",
                                                             params: RelayEnabled(node: node, enabled: enabled))
        guard result.ok else { throw AccountKernelError(code: "line", message: "无法更改平台中继节点状态") }
    }

    public static func setEnabled(_ line: String, enabled: Bool, through bridge: any AccountKernelBridge) async throws {
        let result: Acknowledgement = try await bridge.call("account.line.setEnabled", params: Enabled(line: line, enabled: enabled))
        guard result.ok else { throw AccountKernelError(code: "line", message: "无法更改账号线路状态") }
    }

    public static func startLogin(_ line: String, through bridge: any AccountKernelBridge) async throws {
        let result: Acknowledgement = try await bridge.call("account.line.login", params: Line(line: line))
        guard result.ok else { throw AccountKernelError(code: "line", message: "无法开始线路网页登录") }
    }

    public static func setPublicNetworkMode(_ mode: String, fixedNodeID: String? = nil,
                                            through bridge: any AccountKernelBridge) async throws -> AccountPublicNetworkState {
        try await bridge.call("account.publicNetwork.set", params: PublicNetworkMode(
            mode: mode, fixedNodeID: fixedNodeID ?? ""
        ))
    }
}

public struct AccountLineLoginHandoff: Equatable, Sendable {
    public enum State: Equatable {
        case waiting, ready(URL), finished, invalidURL
    }

    public let lineID: String
    private let accountID: UUID
    private let installationID: UUID
    private let serverURL: String
    private let controlURL: String?

    public init?(lineID: String, snapshot: AccountStateSnapshot?) {
        guard let snapshot, snapshot.phase == .loggedIn, let account = snapshot.account,
              let line = snapshot.lines.first(where: { $0.id == lineID }),
              AccountLinePresentation.canLogin(line) else { return nil }
        self.lineID = lineID
        self.accountID = account.id
        self.installationID = snapshot.device.uuid
        self.serverURL = snapshot.server.url
        self.controlURL = line.controlURL
    }

    public func state(in snapshot: AccountStateSnapshot?) -> State {
        guard let snapshot, snapshot.phase == .loggedIn, snapshot.account?.id == accountID,
              snapshot.device.uuid == installationID, snapshot.server.url == serverURL,
              let line = snapshot.lines.first(where: { $0.id == lineID }),
              line.enabled, line.enrollment == "interactive", line.controlURL == controlURL else { return .finished }
        if line.state == .starting { return .waiting }
        guard line.state == .needsLogin else { return .finished }
        if line.authURL.isEmpty { return .waiting }
        guard let url = URL(string: line.authURL, encodingInvalidCharacters: false),
              url.scheme?.lowercased() == "https", let host = url.host, !host.isEmpty,
              url.user == nil, url.password == nil else { return .invalidURL }
        return .ready(url)
    }
}
