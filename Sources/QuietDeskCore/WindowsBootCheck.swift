import SwiftUI

/// One check of the bound Windows service. No desktop session is created and
/// the receipt is never persisted or reused to authorize a connection.
public struct WindowsBootCheck: Identifiable, Sendable, Equatable {
    public let id: UUID
    let device: UUID
    let machine: UUID
    let version: Int64
    let scope: AccountTeamScope

    public init?(snapshot: AccountStateSnapshot?, peer: AccountPeerState, now: Date = Date()) {
        guard let snapshot, let scope = AccountTeamScope(snapshot),
              snapshot.server.features.windowsBootCheck == true, snapshot.device.uuid != peer.uuid,
              let current = snapshot.devices.first(where: { $0.uuid == peer.uuid }),
              let machine = current.managedMachine, machine.id == peer.managedMachine?.id,
              let version = machine.version, version > 0, version == peer.managedMachine?.version,
              current.windowsServiceExpiry(at: now) != nil else { return nil }
        self.id = UUID()
        self.device = current.uuid
        self.machine = machine.id
        self.version = version
        self.scope = scope
    }

    func current(_ snapshot: AccountStateSnapshot?, now: Date = Date()) -> Bool {
        guard let snapshot, snapshot.server.features.windowsBootCheck == true, AccountTeamScope(snapshot) == scope,
              let peer = snapshot.devices.first(where: { $0.uuid == device }) else { return false }
        return peer.managedMachine?.id == machine && peer.managedMachine?.version == version && peer.windowsServiceExpiry(at: now) != nil
    }

    private struct Request: Encodable {
        let action, id, deviceUUID, checkID: String
        let version: Int64
    }

    private struct Reply: Decodable {
        struct Check: Decodable {
            let id: UUID
            let expiresAt: Int64
            let respondedAt: Int64?
        }
        let id, deviceUUID: UUID
        let state, onlineRole: String
        let version, lastSeen, onlineUntil: Int64
        let bootCheck: Check
    }

    func poll(start: Bool, through bridge: any AccountKernelBridge, now: @Sendable () -> Date = { Date() }) async throws -> Bool {
        let request = Request(action: start ? "checkBoot" : "readBootCheck", id: machine.uuidString.lowercased(),
                              deviceUUID: device.uuidString.lowercased(), checkID: id.uuidString.lowercased(), version: version)
        let reply: Reply = try await bridge.call("account.machines.manage", params: request)
        let check = reply.bootCheck
        let time = now().timeIntervalSince1970
        guard reply.id == machine, reply.deviceUUID == device, reply.version == version, check.id == id,
              reply.state == "bound", reply.onlineRole == "agent", reply.lastSeen > 0,
              Double(reply.lastSeen) <= time, Double(reply.onlineUntil) > time, reply.onlineUntil - reply.lastSeen <= 90,
              Double(check.expiresAt) > time, Double(check.expiresAt) <= time + 50 else {
            throw DeskError.invalid("开机服务检查已失效")
        }
        guard let at = check.respondedAt else { return false }
        guard at > 0, at <= reply.lastSeen, at < check.expiresAt, check.expiresAt - at <= 45 else {
            throw DeskError.invalid("开机服务检查已失效")
        }
        return true
    }
}

@MainActor
public struct WindowsBootCheckView: View {
    private let check: WindowsBootCheck
    private let bridge: any AccountKernelBridge
    private let snapshot: @MainActor () -> AccountStateSnapshot?
    @Environment(\.dismiss) private var dismiss
    @State private var responded: Bool?

    public init(_ check: WindowsBootCheck, through bridge: any AccountKernelBridge,
                snapshot: @escaping @MainActor () -> AccountStateSnapshot?) {
        self.check = check
        self.bridge = bridge
        self.snapshot = snapshot
    }

    public var body: some View {
        VStack(alignment: .leading, spacing: 16) {
            if let responded {
                Label(QuietDeskText.text(responded ? "开机服务已响应" : "未确认开机服务响应"),
                      systemImage: responded ? "checkmark.circle" : "exclamationmark.triangle")
                    .font(.headline)
                Text(QuietDeskText.text(responded
                    ? "机器身份已验证。进入桌面仍需可用的屏幕共享和单独授权。"
                    : "请检查 Windows 受管版、账号连接和服务状态。旧版本可能无法回应。"))
            } else {
                HStack {
                    ProgressView().controlSize(.small)
                    Text(QuietDeskText.text("正在检查开机服务…")).font(.headline)
                }
                Text(QuietDeskText.text("正在等待 Windows 服务签名回应，最多 45 秒。此检查不会开启共享。"))
            }
            HStack {
                Spacer()
                Button(QuietDeskText.text(responded == nil ? "取消等待" : "完成")) { dismiss() }
                    .keyboardShortcut(.cancelAction)
            }
        }
        .fixedSize(horizontal: false, vertical: true)
        .padding(24)
        #if os(macOS)
        .frame(width: 390)
        #else
        .presentationDetents([.medium])
        #endif
        .task(id: check.id) {
            let deadline = ContinuousClock.now.advanced(by: .seconds(45))
            var start = true
            do {
                while !Task.isCancelled, ContinuousClock.now < deadline, check.current(snapshot()) {
                    let received = try await check.poll(start: start, through: bridge)
                    try Task.checkCancellation()
                    guard check.current(snapshot()), ContinuousClock.now < deadline else { break }
                    if received {
                        responded = true
                        return
                    }
                    start = false
                    try await Task.sleep(for: .seconds(3))
                }
            } catch { }
            if !Task.isCancelled { responded = false }
        }
    }
}
