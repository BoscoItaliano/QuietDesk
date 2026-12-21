#if SWIFT_PACKAGE || QUIETDESK_LINKED_CORE
import QuietDeskCore
#endif
import SwiftUI

struct SessionControlPresentation: Equatable {
    enum State { case pausedReconnect, suspended, reconnecting, viewing, localViewOnly, controlling, released }
    let state: State

    init(reconnecting: Bool, sessionPaused: Bool, inputSuspended: Bool, canControl: Bool, controlling: Bool, localViewOnly: Bool = false) {
        if sessionPaused && reconnecting { state = .pausedReconnect }
        else if inputSuspended { state = .suspended }
        else if reconnecting { state = .reconnecting }
        else if !canControl { state = .viewing }
        else if localViewOnly { state = .localViewOnly }
        else { state = controlling ? .controlling : .released }
    }

    var title: String {
        switch state {
        case .pausedReconnect: return QuietDeskText.text("空闲暂停 · 返回窗口后继续连接")
        case .suspended: return QuietDeskText.text("画面暂停或恢复中 · 暂不发送键盘鼠标")
        case .reconnecting: return QuietDeskText.text("自动重连中 · 键盘鼠标暂不发送")
        case .viewing: return QuietDeskText.text("仅观看 · 共享端未允许控制或辅助功能未生效")
        case .localViewOnly: return QuietDeskText.text("仅观看 · 本机已开启键鼠防误触锁定")
        case .controlling: return QuietDeskText.text("正在控制远端 · ⌃⌥Esc 释放键盘鼠标")
        case .released: return QuietDeskText.text("已释放 · 点按画面开始控制")
        }
    }

    var symbol: String {
        switch state {
        case .pausedReconnect, .suspended: return "pause.circle"
        case .reconnecting: return "arrow.triangle.2.circlepath"
        case .viewing: return "eye"
        case .localViewOnly: return "hand.raised"
        case .controlling: return "cursorarrow.rays"
        case .released: return "cursorarrow"
        }
    }
}

enum SessionToolAction: CaseIterable {
    case releaseControl, fullScreen, sendText, receiveText, captureFrame, keyboard, portMapping, fileTransfer, privacy, traffic, endSession

    func title(fullScreen: Bool = false, hasSession: Bool = true) -> String {
        switch self {
        case .releaseControl: return QuietDeskText.text("释放控制")
        case .fullScreen: return fullScreen ? QuietDeskText.text("退出全屏") : QuietDeskText.text("进入全屏")
        case .sendText: return QuietDeskText.text("发送文字")
        case .receiveText: return QuietDeskText.text("获取文字")
        case .captureFrame: return QuietDeskText.text("截取远端画面")
        case .keyboard: return QuietDeskText.text("键盘与快捷键")
        case .portMapping: return QuietDeskText.text("TCP 端口映射")
        case .fileTransfer: return QuietDeskText.text("文件传输")
        case .privacy: return QuietDeskText.text("被控端隐私与安全")
        case .traffic: return QuietDeskText.text("设备历史流量")
        case .endSession: return hasSession ? QuietDeskText.text("断开") : QuietDeskText.text("返回连接")
        }
    }

    func symbol(fullScreen: Bool = false) -> String {
        switch self {
        case .releaseControl: return "cursorarrow"
        case .fullScreen: return fullScreen ? "arrow.down.right.and.arrow.up.left" : "arrow.up.left.and.arrow.down.right"
        case .sendText: return "doc.badge.arrow.up"
        case .receiveText: return "arrow.down.doc"
        case .captureFrame: return "camera.viewfinder"
        case .keyboard: return "keyboard"
        case .portMapping: return "point.3.connected.trianglepath.dotted"
        case .fileTransfer: return "arrow.left.arrow.right.square"
        case .privacy: return "lock.shield"
        case .traffic: return "chart.bar.xaxis"
        case .endSession: return "stop.circle"
        }
    }

    var shortcut: String? {
        switch self {
        case .releaseControl: return "⌃⌥Esc"
        case .fullScreen: return "⌃⌘F"
        case .captureFrame: return "⌃⌘S"
        default: return nil
        }
    }

    var help: String {
        switch self {
        case .releaseControl: return QuietDeskText.text("在本机释放键盘鼠标（⌃⌥Esc）；点按远程画面后才重新控制")
        case .fullScreen: return QuietDeskText.text("切换窗口与全屏（⌃⌘F），不结束连接")
        case .sendText: return QuietDeskText.text("发送本机剪贴板文字")
        case .receiveText: return QuietDeskText.text("获取远端剪贴板文字")
        case .captureFrame: return QuietDeskText.text("经对方授权后将当前远端画面保存为 PNG（⌃⌘S）")
        case .keyboard: return QuietDeskText.text("系统快捷键、Caps Lock 转发与本机权限的实际生效状态")
        case .portMapping: return QuietDeskText.text("在本机访问被控 Mac 允许的 TCP 服务")
        case .fileTransfer: return QuietDeskText.text("打开独立窗口，在本机与远端之间传送文件")
        case .privacy: return QuietDeskText.text("被控端防窥、静音、亮度与断开锁屏设置")
        case .traffic: return QuietDeskText.text("查看本机保存的设备历史流量")
        case .endSession: return QuietDeskText.text("结束本次远程连接，沿用原有停止与取消重连行为")
        }
    }
}

struct SessionToolsPresentation {
    let connected: Bool
    let reconnecting: Bool
    let hasSession: Bool
    let fullScreen: Bool
    let remoteName: String
    let latency: String
    let control: SessionControlPresentation
    let keyboardSummary: String
    var fileTransferAvailable = true
    var standaloneServicesAvailable = true
    var readOnlyPresentation = false

    var optionSections: [SessionOptionSection] {
        readOnlyPresentation ? [] : SessionOptionSection.allCases
    }

    var connectionSummary: String {
        if connected { return latency.isEmpty ? QuietDeskText.text("已连接") : QuietDeskText.format("已连接 · %@", latency) }
        return reconnecting ? QuietDeskText.text("正在重连") : QuietDeskText.text("未连接")
    }

    func isEnabled(_ action: SessionToolAction) -> Bool {
        switch action {
        case .sendText, .receiveText, .captureFrame: return connected
        case .fileTransfer: return standaloneServicesAvailable && fileTransferAvailable
        case .portMapping: return standaloneServicesAvailable
        case .endSession: return hasSession || fullScreen
        default: return true
        }
    }

    func perform(_ action: SessionToolAction, releaseControl: () -> Void, operation: () -> Void) {
        guard isEnabled(action) else { return }
        releaseControl()
        operation()
    }
}

enum SessionOptionSection: String, CaseIterable {
    case display = "画面与声音"
    case input = "输入与剪贴板"
    case connection = "连接与传输"

    var symbol: String {
        switch self {
        case .display: return "display"
        case .input: return "computermouse"
        case .connection: return "network"
        }
    }
}

struct SessionToolsView<Settings: View, Tools: View, Keyboard: View, Desktop: View>: View {
    let presentation: SessionToolsPresentation
    @ViewBuilder let settings: (SessionOptionSection) -> Settings
    let tools: Tools
    let keyboard: Keyboard
    let desktop: Desktop
    let perform: (SessionToolAction) -> Void
    let close: () -> Void
    @State private var page = Page.main

    private enum Page: Hashable { case main, options(SessionOptionSection), keyboard }

    private var title: String {
        switch page {
        case .main: return QuietDeskText.text("控制中心")
        case .options(let section): return QuietDeskText.text(section.rawValue)
        case .keyboard: return SessionToolAction.keyboard.title()
        }
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 11) {
            HStack(spacing: 6) {
                if page != .main {
                    Button {
                        if page == .keyboard { perform(.releaseControl) }
                        page = .main
                    } label: {
                        Image(systemName: "chevron.left")
                    }
                    .buttonStyle(DeskButtonStyle(.quiet))
                    .help(QuietDeskText.text("返回会话设置"))
                    .accessibilityLabel(QuietDeskText.text("返回会话设置"))
                }
                Text(title)
                    .font(.system(size: 14, weight: .semibold))
                    .accessibilityAddTraits(.isHeader)
                Spacer(minLength: 5)
                Button(action: close) {
                    Image(systemName: "xmark")
                        .font(.system(size: 11.5, weight: .semibold))
                }
                .buttonStyle(DeskButtonStyle(.quiet))
                .accessibilityLabel(QuietDeskText.text("收起会话设置"))
                .help(QuietDeskText.text("收起会话设置"))
            }
            .padding(.horizontal, 15)

            HStack(spacing: 6) {
                Image(systemName: presentation.control.symbol)
                    .accessibilityHidden(true)
                Text(presentation.control.title)
                    .fixedSize(horizontal: false, vertical: true)
                Spacer(minLength: 6)
                Text(presentation.connectionSummary)
                    .monospacedDigit()
                    .foregroundStyle(DeskPalette.muted)
            }
            .font(.system(size: 11, weight: .medium))
            .foregroundStyle(presentation.control.state == .controlling ? DeskPalette.emerald : DeskPalette.secondary)
            .padding(.horizontal, 15)

            Divider()
            ScrollView {
                VStack(alignment: .leading, spacing: 11) {
                    switch page {
                    case .keyboard:
                        keyboard
                    case .options(let section):
                        if !presentation.readOnlyPresentation { settings(section) }
                    case .main:
                        if presentation.readOnlyPresentation { tools }
                        VStack(spacing: 1) {
                            ForEach(presentation.optionSections, id: \.self) { section in
                                menuRow(QuietDeskText.text(section.rawValue), symbol: section.symbol) {
                                    page = .options(section)
                                }
                            }
                            navigationRow(.keyboard, detail: presentation.keyboardSummary)
                            navigationRow(.privacy)
                            Divider().padding(.vertical, 4)
                            if presentation.standaloneServicesAvailable {
                                navigationRow(.fileTransfer)
                                navigationRow(.portMapping)
                            }
                            navigationRow(.traffic)
                        }

                        Divider()
                        VStack(alignment: .leading, spacing: 6) {
                            Text(QuietDeskText.text("远端空间与快捷操作"))
                                .font(.system(size: 11.5, weight: .medium))
                                .foregroundStyle(DeskPalette.secondary)

                            HStack(spacing: 6) {
                                quickAction(.releaseControl)
                                quickAction(.fullScreen)
                                quickAction(.captureFrame, shortLabel: QuietDeskText.text("截图"))
                            }
                            HStack(spacing: 6) {
                                quickAction(.sendText)
                                quickAction(.receiveText)
                            }
                            desktop
                        }

                        if !presentation.readOnlyPresentation { tools }
                    }
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding(.horizontal, 15)
                .padding(.vertical, 2)
            }
            .id(page)
            .scrollBounceBehavior(.basedOnSize)
            .frame(minHeight: 0)

            if page == .main {
                Divider()
                HStack {
                    if !presentation.remoteName.isEmpty {
                        Text(presentation.remoteName)
                            .font(.system(size: 12, weight: .medium))
                            .foregroundStyle(DeskPalette.secondary)
                            .lineLimit(1)
                            .truncationMode(.middle)
                    }
                    Spacer(minLength: 6)
                    Button(presentation.hasSession ? QuietDeskText.text("断开连接") : QuietDeskText.text("返回连接")) { activate(.endSession) }
                        .buttonStyle(DeskButtonStyle(presentation.hasSession ? .danger : .secondary))
                        .disabled(!presentation.isEnabled(.endSession))
                        .help(SessionToolAction.endSession.help)
                }
                .padding(.horizontal, 15)
            }
        }
        .font(.system(size: 12.5))
        .padding(.vertical, 15)
        .frame(width: 396)
        .frame(idealHeight: 648, maxHeight: 720)
        .foregroundStyle(DeskPalette.ink)
        .background(DeskPalette.canvasBackground)
        .tint(DeskPalette.accent)
        .onChange(of: presentation.readOnlyPresentation) { _, _ in page = .main }
        .onExitCommand(perform: close)
    }

    private func activate(_ action: SessionToolAction) {
        guard presentation.isEnabled(action) else { return }
        perform(action)
        if action == .keyboard { page = .keyboard }
    }

    private func quickAction(_ action: SessionToolAction, shortLabel: String? = nil) -> some View {
        Button { activate(action) } label: {
            Label(shortLabel ?? action.title(fullScreen: presentation.fullScreen),
                  systemImage: action.symbol(fullScreen: presentation.fullScreen))
                .fixedSize(horizontal: false, vertical: true)
                .frame(maxWidth: .infinity)
        }
        .buttonStyle(DeskButtonStyle(.secondary, compact: true))
        .help(action.shortcut.map { action.help + " · " + $0 } ?? action.help)
        .disabled(!presentation.isEnabled(action))
    }

    private func navigationRow(_ action: SessionToolAction, detail: String? = nil) -> some View {
        menuRow(action.title(), symbol: action.symbol(), detail: detail) { activate(action) }
            .help(action.help)
            .disabled(!presentation.isEnabled(action))
    }

    private func menuRow(_ title: String, symbol: String, detail: String? = nil,
                         action: @escaping () -> Void) -> some View {
        Button(action: action) {
            HStack(spacing: 8) {
                Image(systemName: symbol)
                    .font(.system(size: 12))
                    .frame(width: 16)
                Text(title)
                    .font(.system(size: 12.5, weight: .medium))
                Spacer(minLength: 0)
                if let detail {
                    Text(detail)
                        .font(.system(size: 11))
                        .opacity(0.8)
                }
                Image(systemName: "chevron.right")
                    .font(.system(size: 10, weight: .semibold))
                    .opacity(0.75)
            }
            .padding(.horizontal, 10)
            .frame(minHeight: 31)
            .contentShape(Rectangle())
        }
        .buttonStyle(SessionMenuRowStyle())
    }
}

private struct SessionMenuRowStyle: ButtonStyle {
    @Environment(\.isEnabled) private var enabled
    @State private var hovering = false

    func makeBody(configuration: Configuration) -> some View {
        let highlighted = enabled && (hovering || configuration.isPressed)
        configuration.label
            .foregroundStyle(highlighted ? .white : DeskPalette.ink)
            .background(highlighted ? DeskPalette.actionFill : .clear, in: RoundedRectangle(cornerRadius: 6))
            .opacity(enabled ? 1 : 0.5)
            .onHover { hovering = $0 }
    }
}

/// A shared layout for the title bar and the connection status button. Only show measured fields.
struct SessionMetricsPanel<Controls: View>: View {
    @Environment(\.dismiss) private var dismiss
    let connectedSince: Date?
    let latency, frameRate, traffic, sessionTraffic: String
    let route, transport, loss: String
    let highLoss: Bool
    let resolution, quality, qualityHelp: String
    var showFloatingHUD: Binding<Bool>? = nil
    var openDetails: (() -> Void)? = nil
    @ViewBuilder let controls: Controls

    private var statusHeadline: String {
        highLoss ? "网络存在波动" : "当前网络流畅"
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            HStack(spacing: 8) {
                Image(systemName: "cellularbars")
                    .font(.system(size: 13, weight: .semibold))
                    .foregroundStyle(highLoss ? DeskPalette.coral : DeskPalette.statusLight)
                Text(QuietDeskText.text(statusHeadline))
                    .font(.system(size: 13.5, weight: .semibold))
                    .foregroundStyle(DeskPalette.ink)
                Spacer(minLength: 6)
                if !route.isEmpty {
                    Text(route)
                        .font(.system(size: 10.5, weight: .medium))
                        .foregroundStyle(DeskPalette.secondary)
                        .padding(.horizontal, 7)
                        .padding(.vertical, 3)
                        .background(DeskPalette.insetBackground, in: Capsule())
                        .lineLimit(1)
                }
            }
            .accessibilityElement(children: .combine)
            .accessibilityAddTraits(.isHeader)

            let columns = [GridItem(.flexible(), spacing: 8), GridItem(.flexible(), spacing: 8)]
            LazyVGrid(columns: columns, spacing: 8) {
                metricCell(title: "延迟", value: latency.isEmpty ? "—" : latency, tint: highLoss ? DeskPalette.coral : DeskPalette.ink)
                metricCell(title: "帧率", value: frameRate.isEmpty ? "—" : frameRate)
                metricCell(title: "实时速率", value: traffic.isEmpty ? "—" : traffic)
                metricCell(title: "丢包率", value: loss.isEmpty ? "—" : loss.replacingOccurrences(of: "丢包 ", with: ""), tint: highLoss ? DeskPalette.coral : DeskPalette.ink)
            }

            if !resolution.isEmpty || !quality.isEmpty || !transport.isEmpty {
                HStack(spacing: 8) {
                    if !transport.isEmpty {
                        Text(transport)
                    }
                    if !resolution.isEmpty {
                        Text("·")
                        Text(resolution.replacingOccurrences(of: " × ", with: "×"))
                    }
                    if !quality.isEmpty {
                        Text("·")
                        Text(quality)
                    }
                    Spacer(minLength: 0)
                }
                .font(.system(size: 11))
                .foregroundStyle(DeskPalette.secondary)
                .lineLimit(1)
                .help(qualityHelp)
            }

            Divider()

            controls

            if let showFloatingHUD {
                Toggle(isOn: showFloatingHUD) {
                    Text(QuietDeskText.text("右下角悬浮展示状态信息"))
                        .font(.system(size: 12))
                        .foregroundStyle(DeskPalette.ink)
                        .frame(maxWidth: .infinity, alignment: .leading)
                }
                .toggleStyle(.switch)
                .controlSize(.small)
            }

            if let openDetails {
                Button {
                    dismiss()
                    openDetails()
                } label: {
                    HStack {
                        Text(QuietDeskText.text("查看详细数据"))
                        Spacer(minLength: 0)
                        Image(systemName: "chevron.right")
                            .font(.system(size: 10, weight: .semibold))
                            .foregroundStyle(DeskPalette.muted)
                    }
                    .font(.system(size: 12, weight: .medium))
                    .foregroundStyle(DeskPalette.accent)
                    .padding(.vertical, 2)
                    .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
            }
        }
        .monospacedDigit()
        .padding(14)
        .frame(width: 288, alignment: .leading)
        .foregroundStyle(DeskPalette.ink)
        .background(DeskPalette.cardBackground)
    }

    private func metricCell(title: String, value: String, tint: Color = DeskPalette.ink) -> some View {
        VStack(alignment: .leading, spacing: 3) {
            Text(QuietDeskText.text(title))
                .font(.system(size: 10.5))
                .foregroundStyle(DeskPalette.secondary)
            Text(value)
                .font(.system(size: 13.5, weight: .semibold))
                .foregroundStyle(tint)
                .lineLimit(1)
                .minimumScaleFactor(0.8)
        }
        .padding(.horizontal, 10)
        .padding(.vertical, 8)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(DeskPalette.insetBackground, in: RoundedRectangle(cornerRadius: 7, style: .continuous))
        .overlay {
            RoundedRectangle(cornerRadius: 7, style: .continuous)
                .strokeBorder(DeskPalette.hairline, lineWidth: 0.75)
        }
    }
}

#if SWIFT_PACKAGE || QUIETDESK_LINKED_CORE
/// The session owns a switch in progress, even if the user closes and reopens the popover.
struct SessionRelayControls: View {
    let current: String
    let pending: String?
    @Binding var automatic: Bool
    let load: () async throws -> [AccountIDConnection.RelayNode]
    let select: (String) -> Void
    let cancel: () -> Void
    @State private var nodes: [AccountIDConnection.RelayNode]?
    @State private var failure: String?
    @State private var refresh = 0

    private var hasAlternative: Bool { nodes?.contains { $0.id != current } == true }

    private func label(_ id: String) -> String {
        guard let name = nodes?.first(where: { $0.id == id })?.name, !name.isEmpty,
              nodes?.filter({ $0.name == name }).count == 1 else { return id }
        return name
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack(spacing: 6) {
                if let pending {
                    ProgressView().controlSize(.small)
                    Text(QuietDeskText.format("正在准备 %@", label(pending)))
                        .lineLimit(1).truncationMode(.middle)
                        .help(nodes?.first { $0.id == pending }?.title ?? pending)
                    Spacer(minLength: 0)
                    Button(QuietDeskText.text("取消"), action: cancel)
                } else {
                    Text(QuietDeskText.text("切换线路"))
                        .fontWeight(.medium)
                        .fixedSize()
                    Spacer(minLength: 0)
                    if let nodes, hasAlternative {
                        Menu {
                            ForEach(nodes) { node in
                                Button { select(node.id) } label: {
                                    if node.id == current { Label(node.title, systemImage: "checkmark") }
                                    else { Text(verbatim: node.title) }
                                }
                                .disabled(node.id == current)
                            }
                        } label: {
                            Text(verbatim: label(current)).lineLimit(1).truncationMode(.middle)
                        }
                        .menuStyle(.borderlessButton)
                        .accessibilityLabel(QuietDeskText.text("切换线路"))
                        .accessibilityValue(label(current))
                        .help(nodes.first { $0.id == current }?.title ?? current)
                    } else {
                        Text(verbatim: label(current)).lineLimit(1).truncationMode(.middle)
                            .foregroundStyle(DeskPalette.secondary).help(current)
                    }
                    if nodes == nil && failure == nil {
                        ProgressView().controlSize(.small)
                            .accessibilityLabel(QuietDeskText.text("正在获取节点…"))
                    } else {
                        Button { refresh += 1 } label: { Image(systemName: "arrow.clockwise") }
                            .buttonStyle(.borderless)
                            .help(QuietDeskText.text("刷新平台中继节点"))
                            .accessibilityLabel(QuietDeskText.text("刷新平台中继节点"))
                    }
                }
            }
            if let failure, pending == nil {
                Text(verbatim: failure).lineLimit(2).help(failure)
                    .font(.caption).foregroundStyle(DeskPalette.secondary)
            } else if nodes != nil || pending != nil {
                Text(QuietDeskText.text(hasAlternative || pending != nil
                    ? "仅本次会话生效，切换时画面会短暂中断。" : "暂无其他可用节点"))
                    .font(.caption).foregroundStyle(DeskPalette.secondary)
                    .fixedSize(horizontal: false, vertical: true)
            }
            Toggle(isOn: $automatic) {
                Text(QuietDeskText.text("卡顿时自动切换节点"))
                    .frame(maxWidth: .infinity, alignment: .leading)
            }
            .toggleStyle(.switch)
            .help(QuietDeskText.text("当前节点延迟持续偏高时，自动换到其他可用节点；各节点都慢时保持不动"))
        }
        .font(.system(size: 12))
        .controlSize(.small)
        .task(id: refresh) {
            failure = nil
            nodes = nil
            do {
                let options = try await load()
                if !Task.isCancelled { nodes = options }
            } catch {
                if !Task.isCancelled { failure = error.localizedDescription }
            }
        }
    }
}
#endif

struct SessionFloatingStatusHUD: View {
    let connectedSince: Date?
    let transport: String
    let frameRate: String
    let traffic: String
    let latency: String
    let resolution: String
    let loss: String
    let highLoss: Bool
    let sessionTraffic: String

    var body: some View {
        VStack(alignment: .leading, spacing: 1.5) {
            if let connectedSince {
                Text(connectedSince, style: .timer)
            }
            Text(shortTransport)
            if !frameRate.isEmpty { Text(frameRate) }
            if !traffic.isEmpty { Text(traffic) }
            if !latency.isEmpty { Text(latency) }
            if !resolution.isEmpty { Text(resolution.replacingOccurrences(of: " × ", with: "×")) }
            Text(loss.isEmpty ? "0.0% loss" : loss)
                .foregroundStyle(highLoss ? Color(red: 1, green: 0.45, blue: 0.42) : .white.opacity(0.92))
            if !sessionTraffic.isEmpty { Text(sessionTraffic) }
        }
        .font(.system(size: 10.5, weight: .medium, design: .monospaced))
        .monospacedDigit()
        .foregroundStyle(.white.opacity(0.92))
        .padding(.horizontal, 9)
        .padding(.vertical, 7)
        .background(.black.opacity(0.56), in: RoundedRectangle(cornerRadius: 6, style: .continuous))
        .overlay {
            RoundedRectangle(cornerRadius: 6, style: .continuous)
                .strokeBorder(.white.opacity(0.14), lineWidth: 0.6)
        }
        .allowsHitTesting(false)
        .accessibilityHidden(true)
    }

    private var shortTransport: String {
        switch transport {
        case "UDP 视频": return "UDP LAN"
        case "TCP 视频": return "TCP LAN"
        case "TCP 兼容模式": return "TCP"
        case "中继 UDP 视频": return "UDP Relay"
        case "中继 TCP 视频": return "TCP Relay"
        case "P2P UDP 视频": return "UDP P2P"
        default: return transport.isEmpty ? "UDP" : transport
        }
    }
}

#if SWIFT_PACKAGE
struct SessionSecurityPopover: View {
    @ObservedObject var model: DeskModel
    let openDetails: () -> Void

    private var switchesDisabled: Bool { !model.connected || !model.supportsSessionEffects || model.sessionEffectsWorking }
    private var protectedCount: Int {
        (model.sessionEffects.privacy ? 1 : 0)
            + (model.sessionEffects.muted ? 1 : 0)
            + (model.sessionEffects.lockOnDisconnect ? 1 : 0)
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            HStack {
                Text(QuietDeskText.text("安全状态"))
                    .font(.system(size: 13.5, weight: .semibold))
                    .foregroundStyle(DeskPalette.ink)
                Spacer()
                DeskPillBadge(
                    text: protectedCount > 0 ? "已防护" : "需关注",
                    symbol: protectedCount > 0 ? "checkmark.shield" : "exclamationmark.shield",
                    tint: protectedCount > 0 ? DeskPalette.emerald : DeskPalette.amber
                )
            }
            Divider()
            toggleRow(
                symbol: "eye.slash",
                title: "防窥模式",
                subtitle: model.sessionEffects.privacy ? "被控端屏幕已黑屏遮罩" : "被控端屏幕未防护，旁人可见",
                isOn: Binding(get: { model.connected && model.sessionEffects.privacy }, set: model.setRemotePrivacy)
            )
            Divider()
            toggleRow(
                symbol: "speaker.slash",
                title: "被控静音",
                subtitle: model.sessionEffects.muted ? "被控端扬声器已静音" : "已外放",
                isOn: Binding(get: { model.connected && model.sessionEffects.muted }, set: model.setRemoteMuted)
            )
            Divider()
            toggleRow(
                symbol: "lock",
                title: "自动锁屏",
                subtitle: model.sessionEffects.lockOnDisconnect ? "结束远控后自动锁屏" : "未开启",
                isOn: Binding(get: { model.connected && model.sessionEffects.lockOnDisconnect }, set: model.setRemoteLockOnDisconnect)
            )
            Divider()
            Button(action: openDetails) {
                HStack {
                    Text(QuietDeskText.text("更多隐私与安全策略…"))
                    Spacer()
                    Image(systemName: "chevron.right")
                        .font(.system(size: 10, weight: .semibold))
                        .foregroundStyle(DeskPalette.muted)
                }
                .font(.system(size: 12, weight: .medium))
                .foregroundStyle(DeskPalette.accent)
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
        }
        .padding(14)
        .frame(width: 268, alignment: .leading)
        .background(DeskPalette.cardBackground)
    }

    private func toggleRow(symbol: String, title: String, subtitle: String, isOn: Binding<Bool>) -> some View {
        HStack(alignment: .center, spacing: 10) {
            Image(systemName: symbol)
                .font(.system(size: 13))
                .foregroundStyle(DeskPalette.secondary)
                .frame(width: 18)
            VStack(alignment: .leading, spacing: 2) {
                Text(QuietDeskText.text(title))
                    .font(.system(size: 12.5, weight: .medium))
                    .foregroundStyle(DeskPalette.ink)
                Text(QuietDeskText.text(subtitle))
                    .font(.system(size: 11))
                    .foregroundStyle(DeskPalette.secondary)
                    .fixedSize(horizontal: false, vertical: true)
            }
            Spacer(minLength: 6)
            Toggle("", isOn: isOn)
                .labelsHidden()
                .toggleStyle(.switch)
                .controlSize(.small)
                .disabled(switchesDisabled)
        }
    }
}
#endif
