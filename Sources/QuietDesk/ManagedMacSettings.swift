import ServiceManagement
import SwiftUI
import QuietDeskCore

@MainActor
struct ManagedMacSettings: View {
    @ObservedObject var model: DeskModel
    @ObservedObject var lifecycle: ManagedMacLifecycle
    @ObservedObject var account: AccountModel
    @State private var reservation = ""
    @State private var machineID = ""
    @State private var result: MachineStatus?
    @State private var failure: String?
    @State private var busy = false
    @State private var confirmingRevocation = false

    var body: some View {
        DeskSettingsGroup(title: "受管 Mac") {
            DeskSettingsRow(title: "机器心跳服务", detail: serviceDescription) {
                HStack {
                    if lifecycle.serviceStatus == .requiresApproval {
                        Button("打开系统设置") { LaunchSettings.openSettings() }
                    }
                    if lifecycle.serviceStatus == .enabled || lifecycle.serviceStatus == .requiresApproval {
                        Button("移除服务") { lifecycle.setServiceEnabled(false) }
                    } else {
                        Button("登记服务") { lifecycle.setServiceEnabled(true) }
                    }
                }
            }
            if let error = lifecycle.error { Text(error).foregroundStyle(DeskPalette.amber) }
            Divider()
            DeskSettingsRow(title: "受管登录恢复", detail: "在此用户会话中等待现场解锁和有效的录屏权限。重启后需启用上方的登录启动和自动共享。") {
                Toggle("受管登录恢复", isOn: Binding(get: { lifecycle.recoveryEnabled },
                                                        set: { lifecycle.setRecoveryEnabled($0) }))
                    .labelsHidden()
            }
            if model.managedMacRecovery.waiting {
                DeskSettingsRow(title: "恢复共享", detail: "等待现场解锁或录屏权限实际生效。") {
                    Button("取消恢复") { model.cancelManagedMacRecovery() }
                }
            }
            if let desktop = lifecycle.desktop {
                DeskSettingsRow(title: "图形会话", detail: desktopDescription(desktop)) {
                    Text(model.managedMacSharingReady && desktop.permitsSharing ? "共享已就绪" : "共享未就绪")
                }
                DeskSettingsRow(title: "实际系统权限") {
                    Text("录屏 \(desktop.screenRecording ? "已生效" : "待批准") · 辅助功能 \(desktop.accessibility ? "已生效" : "待批准")")
                }
                DeskSettingsRow(title: "远程控制") {
                    Text(desktop.permitsControl && model.managedMacSharingReady && model.hostAllowsRemoteControl
                        ? "按连接授权" : "未就绪")
                }
            }
            if account.snapshot?.phase == .loggedIn {
                Divider()
                DisclosureGroup("账号机器绑定") {
                    Text("本机管理员生成公开登记请求。所有者提交请求，管理员完成证明后，所有者核对并确认。")
                    if let id = account.snapshot?.device.uuid {
                        Text("本机设备 UUID \(id.uuidString.lowercased())").textSelection(.enabled)
                    }
                    TextField("公开登记请求 JSON", text: $reservation)
                    Button("提交登记") { reserve() }.disabled(busy || reservation.isEmpty)
                    TextField("机器 UUID", text: $machineID)
                        .onChange(of: machineID) { _, newID in
                            if result?.id.uuidString.lowercased() != newID.lowercased() { result = nil }
                        }
                    HStack {
                        Button("查询") { send("inspect") }
                            .disabled(busy || UUID(uuidString: machineID) == nil)
                        Button("确认绑定") { send("confirm") }.disabled(busy || result?.state != "proved")
                        Button("撤销绑定", role: .destructive) { confirmingRevocation = true }
                            .disabled(busy || result == nil || result?.state == "revoked")
                    }
                    if let result {
                        Text("登记状态 \(result.state) · 版本 \(result.version)")
                        if let target = result.deviceUUID { Text("目标设备 \(target.uuidString.lowercased())").textSelection(.enabled) }
                        Text(result.onlineRole == nil ? "查询时未收到机器心跳 · 等待机器上线、现场解锁或批准" : "查询时已收到机器心跳 · 图形会话请以被控端为准")
                    }
                    if let failure { Text(failure).foregroundStyle(DeskPalette.amber) }
                }
                .confirmationDialog("永久撤销此机器凭据？", isPresented: $confirmingRevocation) {
                    Button("撤销绑定", role: .destructive) { send("revoke") }
                }
                .onChange(of: account.snapshot?.account?.id) { _, _ in
                    result = nil
                    failure = nil
                    machineID = ""
                    reservation = ""
                }
            }
        }
    }

    private var serviceDescription: String {
        switch lifecycle.serviceStatus {
        case .enabled: return "系统已允许启动。可在机器绑定中查询实际心跳。"
        case .requiresApproval: return "等待现场管理员在登录项与扩展中批准。"
        case .notRegistered: return "未登记。"
        default: return "服务不可用。"
        }
    }

    private func desktopDescription(_ desktop: ManagedMacDesktop) -> String {
        switch desktop.session {
        case .switchedOut: return "已切换到其他用户"
        case .waitingForUnlock: return "等待现场登录或解锁"
        case .foreground: return "当前用户会话"
        }
    }

    private func reserve() {
        do {
            let request = try JSONDecoder().decode(OwnerRequest.self, from: Data(reservation.utf8))
            let target = request.deviceUUID
            guard target == account.snapshot?.device.uuid, let target, let key = request.signPub else {
                throw DeskError.invalid("请选择发给此账号设备的公开登记请求")
            }
            perform(OwnerRequest(action: "reserve", id: request.id, deviceUUID: target, signPub: key))
        } catch { failure = error.localizedDescription }
    }

    private func send(_ action: String) {
        guard let id = UUID(uuidString: machineID) else { return }
        perform(OwnerRequest(action: action, id: id, version: action == "inspect" ? nil : result?.version))
    }

    private func perform(_ request: OwnerRequest) {
        busy = true
        failure = nil
        let accountID = account.snapshot?.account?.id
        Task {
            defer { busy = false }
            do {
                let reply: MachineStatus = try await account.bridge.call("account.machines.manage", params: request)
                guard account.snapshot?.account?.id == accountID else { return }
                if request.action == "reserve" { reservation = "" }
                machineID = reply.id.uuidString.lowercased()
                result = reply
            } catch {
                if account.snapshot?.account?.id == accountID { failure = error.localizedDescription }
            }
        }
    }

    private struct OwnerRequest: Codable {
        let action: String
        let id: UUID
        var version: Int64?
        var deviceUUID: UUID?
        var signPub: String?

        func encode(to encoder: Encoder) throws {
            var container = encoder.container(keyedBy: CodingKeys.self)
            try container.encode(action, forKey: .action)
            try container.encode(id.uuidString.lowercased(), forKey: .id)
            try container.encodeIfPresent(version, forKey: .version)
            try container.encodeIfPresent(deviceUUID?.uuidString.lowercased(), forKey: .deviceUUID)
            try container.encodeIfPresent(signPub, forKey: .signPub)
        }
    }

    private struct MachineStatus: Decodable {
        let id: UUID
        let version: Int64
        let state: String
        let deviceUUID: UUID?
        let onlineRole: String?
    }
}
