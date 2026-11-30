import Foundation

public enum AccountLinePresentation {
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
}

public enum AccountLineCommands {
    private struct Acknowledgement: Decodable { let ok: Bool }
    private struct Line: Encodable { let line: String }
    private struct Enabled: Encodable { let line: String; let enabled: Bool }

    public static func setEnabled(_ line: String, enabled: Bool, through bridge: any AccountKernelBridge) async throws {
        let result: Acknowledgement = try await bridge.call("account.line.setEnabled", params: Enabled(line: line, enabled: enabled))
        guard result.ok else { throw AccountKernelError(code: "line", message: "无法更改账号线路状态") }
    }

    public static func startLogin(_ line: String, through bridge: any AccountKernelBridge) async throws {
        let result: Acknowledgement = try await bridge.call("account.line.login", params: Line(line: line))
        guard result.ok else { throw AccountKernelError(code: "line", message: "无法开始线路网页登录") }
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
