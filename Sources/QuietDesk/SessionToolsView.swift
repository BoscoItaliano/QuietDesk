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
struct SessionMetricsPanel: View {
    let connectedSince: Date?
    let latency, frameRate, traffic, sessionTraffic: String
    let route, transport, loss: String
    let highLoss: Bool
    let resolution, quality, qualityHelp: String

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            HStack(spacing: 8) {
                Image(systemName: "cellularbars")
                    .foregroundStyle(highLoss ? DeskPalette.coral : DeskPalette.emerald)
                Text(QuietDeskText.text("往返延迟"))
                Text(latency.isEmpty ? "—" : latency)
            }
            .font(.system(size: 13, weight: .semibold))
            .accessibilityElement(children: .combine)
            .accessibilityAddTraits(.isHeader)
            .help(QuietDeskText.text("控制通道往返延迟（RTT），约每 5 秒更新；不代表画面上屏延迟"))
            Divider()
            Grid(alignment: .leadingFirstTextBaseline, horizontalSpacing: 16, verticalSpacing: 7) {
                row("解码帧率", value: frameRate)
                    .help(QuietDeskText.text("解码完成 FPS；静止画面细化完成后，0 fps 正常"))
                row("实时速率", value: traffic).help(QuietDeskText.text("视频、控制和剪贴板的收发流量"))
                if !loss.isEmpty {
                    row("UDP 视频", value: loss)
                        .foregroundStyle(highLoss ? DeskPalette.coral : DeskPalette.ink)
                        .help(QuietDeskText.text("约 5 秒内 UDP 视频分片未按时到达（需补传或最终缺失）的比例；TCP 视频由系统重传，不显示"))
                }
                if !sessionTraffic.isEmpty { row("本次流量", value: sessionTraffic) }
                if let connectedSince {
                    GridRow {
                        Text(QuietDeskText.text("连接时长")).foregroundStyle(DeskPalette.secondary)
                        Text(connectedSince, style: .timer)
                    }
                    .help(QuietDeskText.text("本次连接已持续的时间；断线自动重连后重新计时"))
                }
                Divider().gridCellUnsizedAxes(.horizontal)
                row("连接线路", value: route)
                row("视频传输", value: transport)
                if !resolution.isEmpty || !quality.isEmpty {
                    Divider().gridCellUnsizedAxes(.horizontal)
                    if !resolution.isEmpty { row("分辨率", value: resolution) }
                    if !quality.isEmpty { row("画质", value: quality).help(qualityHelp) }
                }
            }
        }
        .font(.system(size: 12))
        .monospacedDigit()
        .textSelection(.enabled)
        .padding(16)
        .frame(width: 314, alignment: .leading)
        .foregroundStyle(DeskPalette.ink)
        .background(DeskPalette.canvasBackground)
    }

    private func row(_ title: String, value: String) -> some View {
        GridRow {
            Text(QuietDeskText.text(title))
                .foregroundStyle(DeskPalette.secondary)
                .fixedSize()
            Text(value.isEmpty ? "—" : value)
                .fixedSize(horizontal: false, vertical: true)
                .frame(maxWidth: .infinity, alignment: .leading)
        }
        .accessibilityElement(children: .combine)
    }
}
