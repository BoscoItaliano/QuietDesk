import AppKit
import SwiftUI
import QuietDeskCore

struct TailnetSettingsView: View {
    @ObservedObject var tailnet: EmbeddedTailnet
    @State private var controlURLDraft = ""
    @State private var controlURLFailure: String?
    @FocusState private var controlURLFocused: Bool

    var body: some View {
        DeskSettingsPageHeading(
            title: "Tailscale",
            detail: "两端的 QuietDesk 登录同一网络后，即可跨网使用地址和配对码连接。"
        )

        DeskSettingsGroup(title: "共享总览") {
            DeskSettingsRow(title: "本机共享") {
                if tailnet.shared.port == 0 {
                    Text("未通过 Tailscale 共享")
                } else {
                    let transport = tailnet.shared.udp ? "TCP / UDP" : "TCP"
                    Text(verbatim: "\(transport) \(tailnet.shared.port)")
                        .monospaced()
                }
            }
            Divider()
            DeskSettingsRow(title: "在线网络") {
                let online = [tailnet.official, tailnet.custom].filter(\.isRunning).count
                Text("\(online) / 2")
                    .monospacedDigit()
            }
        }

        nodeCard(.official, snapshot: tailnet.official,
                 detail: "登录官方账号后，可以连接同一官方网络内已共享的设备。")
        nodeCard(.custom, snapshot: tailnet.custom,
                 detail: "启用自建 Headscale 不会影响官方 Tailscale。两个网络可以同时在线，QuietDesk 会自动识别连接。")
        .onAppear { controlURLDraft = tailnet.customControlURL }
        .onChange(of: tailnet.customControlURL) { _, value in controlURLDraft = value }
    }

    private func nodeCard(_ source: TailnetSource, snapshot: EmbeddedTailnet.NodeSnapshot, detail: String) -> some View {
        DeskSurfaceCard(padding: 14) {
            VStack(alignment: .leading, spacing: 12) {
                HStack(spacing: 8) {
                    Text(source == .official ? source.title : source.title + "（Headscale）")
                        .font(.system(size: 13.5, weight: .semibold))
                        .accessibilityAddTraits(.isHeader)
                    DeskPillBadge(text: status(snapshot), symbol: "circle.fill", tint: statusTint(snapshot))
                    if snapshot.isRunning { peerPath(snapshot) }
                }
                Text(detail)
                    .font(.system(size: 12))
                    .foregroundStyle(DeskPalette.secondary)
                    .fixedSize(horizontal: false, vertical: true)

                if source == .custom { controlService.disabled(snapshot.changingAccount) }
                if let message = snapshot.message, !message.isEmpty {
                    Text(message)
                        .font(.system(size: 12))
                        .foregroundStyle(DeskPalette.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                        .textSelection(.enabled)
                }
                if snapshot.isRunning, let ip = snapshot.ip {
                    Divider()
                    addressRow(TailnetAddress.canonicalAddress(for: ip))
                }
                accountActions(source, snapshot: snapshot)
            }
            .frame(maxWidth: .infinity, alignment: .leading)
        }
    }

    private func status(_ snapshot: EmbeddedTailnet.NodeSnapshot) -> String {
        guard snapshot.enabled else { return "未启用" }
        switch snapshot.state {
        case "Running": return "已连接"
        case "NeedsLogin": return "需要登录"
        case "NeedsMachineAuth": return "等待管理员批准设备"
        case "Starting": return "正在连接"
        case "Stopped": return "已停止"
        case "": return "等待组件响应"
        default: return snapshot.state
        }
    }

    private func statusTint(_ snapshot: EmbeddedTailnet.NodeSnapshot) -> Color {
        guard snapshot.enabled else { return DeskPalette.secondary }
        switch snapshot.state {
        case "Running": return DeskPalette.emerald
        case "NeedsLogin", "NeedsMachineAuth", "Starting": return DeskPalette.amber
        default: return DeskPalette.secondary
        }
    }

    @ViewBuilder
    private func peerPath(_ snapshot: EmbeddedTailnet.NodeSnapshot) -> some View {
        switch snapshot.peerPath {
        case "direct":
            DeskPillBadge(text: "P2P 直连", tint: DeskPalette.emerald)
        case "derp":
            let relay = snapshot.peerRelay ?? ""
            DeskPillBadge(text: relay.isEmpty ? "DERP 中继" : "DERP 中继 (\(relay))", tint: DeskPalette.amber)
        default:
            EmptyView()
        }
    }

    private func addressRow(_ address: String) -> some View {
        HStack(spacing: 8) {
            Text(address)
                .font(.system(size: 15, weight: .semibold, design: .monospaced))
                .textSelection(.enabled)
            Spacer(minLength: 0)
            Button("复制地址") {
                NSPasteboard.general.clearContents()
                NSPasteboard.general.setString(address, forType: .string)
            }
            .buttonStyle(DeskButtonStyle(.secondary))
        }
    }

    private func accountActions(_ source: TailnetSource, snapshot: EmbeddedTailnet.NodeSnapshot) -> some View {
        HStack(spacing: 8) {
            if !snapshot.isRunning {
                Button(source == .official ? "登录官方 Tailscale…" : "登录自建网络…") { tailnet.login(source) }
                    .buttonStyle(DeskButtonStyle(.primary))
                    .disabled(source == .custom && tailnet.customControlURL.isEmpty)
            }
            if snapshot.enabled {
                Button("停用") { tailnet.disable(source, logout: false) }
                    .buttonStyle(DeskButtonStyle(.secondary))
                Button("退出账号", role: .destructive) { tailnet.disable(source, logout: true) }
                    .buttonStyle(DeskButtonStyle(.danger))
            }
        }
        .disabled(snapshot.changingAccount)
    }

    private var controlService: some View {
        VStack(alignment: .leading, spacing: 8) {
            Text("控制服务器地址（HTTPS）")
                .font(.system(size: 12))
                .foregroundStyle(DeskPalette.secondary)
            HStack(spacing: 8) {
                TextField("https://headscale.example.com", text: $controlURLDraft)
                    .font(.system(size: 13, design: .monospaced))
                    .focused($controlURLFocused)
                    .deskInputBox(focused: controlURLFocused)
                    .accessibilityLabel("Headscale 控制服务器地址")
                    .onSubmit { saveControlURL(controlURLDraft) }
                Button("保存") { saveControlURL(controlURLDraft) }
                    .buttonStyle(DeskButtonStyle(.secondary))
                    .disabled(controlURLDraft == tailnet.customControlURL)
                Button("清空") { saveControlURL("") }
                    .buttonStyle(DeskButtonStyle(.secondary))
                    .disabled(tailnet.customControlURL.isEmpty && controlURLDraft.isEmpty)
            }
            if let controlURLFailure {
                DeskCalloutBox(message: controlURLFailure, symbol: "exclamationmark.triangle", tone: .danger)
            }
        }
    }

    private func saveControlURL(_ value: String) {
        do {
            try tailnet.setCustomControlURL(value)
            controlURLDraft = tailnet.customControlURL
            controlURLFailure = nil
        } catch {
            controlURLFailure = error.localizedDescription
        }
    }
}
