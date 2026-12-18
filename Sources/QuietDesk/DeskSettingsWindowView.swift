import AppKit
import QuietDeskCore
import SwiftUI

enum DeskSettingsTab: String, CaseIterable, Identifiable {
    case general
    case security
    case keyboard
    case network

    var id: String { rawValue }

    var title: String {
        switch self {
        case .general: return "常规"
        case .security: return "安全"
        case .keyboard: return "键盘"
        case .network: return "网络"
        }
    }

    var symbol: String {
        switch self {
        case .general: return "gearshape"
        case .security: return "lock"
        case .keyboard: return "a.square"
        case .network: return "globe"
        }
    }
}

struct DeskSettingsWindowView: View {
    @ObservedObject var models: DeskModels
    @ObservedObject var viewer: DeskModel
    @ObservedObject var host: DeskModel
    @ObservedObject var updates: UpdateController
    @State var selectedTab: DeskSettingsTab = .general
    @State private var showShortcutEditor = false
    @State private var launchAtLogin = LaunchSettings.status.enabled
    @State private var launchError: String?
    @AppStorage("sessionFloatingStatusHUD") private var showFloatingStatusHUD = true

    var body: some View {
        VStack(spacing: 0) {
            tabBar
            Rectangle()
                .fill(DeskPalette.hairline)
                .frame(height: 1)

            ScrollView {
                VStack(alignment: .leading, spacing: 14) {
                    switch selectedTab {
                    case .general:
                        generalTab
                    case .security:
                        securityTab
                    case .keyboard:
                        keyboardTab
                    case .network:
                        networkTab
                    }
                }
                .padding(.horizontal, 20)
                .padding(.vertical, 16)
                .frame(maxWidth: .infinity, alignment: .leading)
            }
            .id(selectedTab)
        }
        .frame(width: 520)
        .frame(minHeight: 460, idealHeight: 540, maxHeight: 680)
        .background(DeskPalette.canvasBackground)
        .foregroundStyle(DeskPalette.ink)
        .tint(DeskPalette.accent)
        .sheet(isPresented: $showShortcutEditor) {
            ShortcutConfigurationSheet(model: viewer, done: { showShortcutEditor = false })
        }
    }

    private var tabBar: some View {
        HStack(spacing: 8) {
            ForEach(DeskSettingsTab.allCases) { tab in
                let selected = selectedTab == tab
                Button {
                    selectedTab = tab
                } label: {
                    VStack(spacing: 4) {
                        Image(systemName: tab.symbol)
                            .font(.system(size: 18, weight: selected ? .semibold : .regular))
                            .frame(height: 22)
                        Text(QuietDeskText.text(tab.title))
                            .font(.system(size: 11, weight: selected ? .semibold : .medium))
                    }
                    .foregroundStyle(selected ? DeskPalette.accent : DeskPalette.secondary)
                    .frame(width: 64, height: 52)
                    .background(
                        selected ? DeskPalette.insetBackground : Color.clear,
                        in: RoundedRectangle(cornerRadius: 8, style: .continuous)
                    )
                    .overlay {
                        if selected {
                            RoundedRectangle(cornerRadius: 8, style: .continuous)
                                .strokeBorder(DeskPalette.hairline, lineWidth: 0.75)
                        }
                    }
                    .contentShape(RoundedRectangle(cornerRadius: 8, style: .continuous))
                }
                .buttonStyle(.plain)
                .accessibilityAddTraits(selected ? .isSelected : [])
            }
        }
        .padding(.vertical, 10)
        .frame(maxWidth: .infinity)
        .background(DeskPalette.canvasBackground)
    }

    private var generalTab: some View {
        VStack(alignment: .leading, spacing: 14) {
            DeskSettingsGroup(title: "") {
                DeskSettingsRow(title: "开机自启动", detail: "登录 macOS 时自动启动 QuietDesk") {
                    Toggle("", isOn: Binding(
                        get: { launchAtLogin },
                        set: { enabled in
                            do {
                                try LaunchSettings.setEnabled(enabled)
                                launchAtLogin = LaunchSettings.status.enabled
                                launchError = nil
                            } catch {
                                launchError = error.localizedDescription
                                launchAtLogin = LaunchSettings.status.enabled
                            }
                        }
                    ))
                    .labelsHidden()
                    .toggleStyle(.switch)
                    .controlSize(.small)
                }
                Divider()
                DeskSettingsRow(title: "右下角悬浮展示网络状态", detail: "远程会话期间在画布右下角显示透明迷你状态 HUD") {
                    Toggle("", isOn: $showFloatingStatusHUD)
                        .labelsHidden()
                        .toggleStyle(.switch)
                        .controlSize(.small)
                }
                Divider()
                DeskSettingsRow(title: "剪贴板同步", detail: "自动在主控端与被控端之间同步文本与文件剪贴板") {
                    Toggle("", isOn: Binding(
                        get: { viewer.clipboardEnabled },
                        set: { viewer.setClipboardEnabled($0) }
                    ))
                    .labelsHidden()
                    .toggleStyle(.switch)
                    .controlSize(.small)
                }
            }

            if let launchError {
                DeskCalloutBox(message: launchError, symbol: "exclamationmark.triangle", tone: .warning)
            }

            DeskSettingsGroup(title: "文件与更新") {
                DeskSettingsRow(title: "接收文件目录", detail: "在访达中查看通过剪贴板或文件传输保存的文件") {
                    Button("打开文件夹") {
                        viewer.openReceivedFiles()
                    }
                    .buttonStyle(DeskButtonStyle(.secondary, compact: true))
                }
                if updates.enabled {
                    Divider()
                    DeskSettingsRow(title: "非远程控制时自动更新", detail: "当前版本 \(updates.currentVersion) (\(updates.currentBuild))") {
                        HStack(spacing: 8) {
                            Toggle("", isOn: Binding(
                                get: { updates.autoInstallPreference },
                                set: { updates.setAutomaticInstall($0) }
                            ))
                            .labelsHidden()
                            .toggleStyle(.switch)
                            .controlSize(.small)
                            Button("检查更新") { updates.check() }
                                .buttonStyle(DeskButtonStyle(.secondary, compact: true))
                        }
                    }
                }
            }
        }
    }

    private var securityTab: some View {
        VStack(alignment: .leading, spacing: 14) {
            DeskSettingsGroup(title: "") {
                DeskSettingsRow(title: "自动开启本机共享", detail: "启动 QuietDesk 后自动准备接受远程连接") {
                    Toggle("", isOn: $host.autoStartSharing)
                        .labelsHidden()
                        .toggleStyle(.switch)
                        .controlSize(.small)
                }
                Divider()
                DeskSettingsRow(title: "新会话默认仅观看", detail: "锁定键鼠输入发送，防止远程查看时误操作") {
                    Toggle("", isOn: Binding(
                        get: { viewer.viewerViewOnlyLock },
                        set: { viewer.setViewerViewOnlyLock($0) }
                    ))
                    .labelsHidden()
                    .toggleStyle(.switch)
                    .controlSize(.small)
                }
                Divider()
                DeskSettingsRow(title: "防窥模式与断开自动锁屏", detail: "按连接记录记住隐私遮罩、被控静音与结束锁屏策略") {
                    Button("配置策略…") {
                        models.workspaceSection = .preferences
                    }
                    .buttonStyle(DeskButtonStyle(.secondary, compact: true))
                }
            }

            SessionEffectsView(model: viewer, done: {}, embedded: true)
        }
    }

    private var keyboardTab: some View {
        VStack(alignment: .leading, spacing: 14) {
            DeskSettingsGroup(title: "") {
                ForEach(Array(LocalControlShortcut.allCases.enumerated()), id: \.element) { index, action in
                    if index > 0 { Divider() }
                    let combo = viewer.shortcutPreferences.combo(for: action)
                    HStack(spacing: 10) {
                        Text(action.title)
                            .font(.system(size: 13))
                            .foregroundStyle(DeskPalette.ink)
                        Spacer(minLength: 8)
                        if let combo {
                            DeskKeycapTokens(tokens: combo.keycapTokens)
                        }
                        Button("编辑") {
                            showShortcutEditor = true
                        }
                        .buttonStyle(DeskButtonStyle(.secondary, compact: true))
                    }
                    .padding(.vertical, 8)
                }
                Divider()
                HStack {
                    Spacer()
                    Button("还原默认按键") {
                        viewer.resetShortcutPreferences()
                    }
                    .buttonStyle(DeskButtonStyle(.secondary, compact: true))
                }
                .padding(.vertical, 8)
            }

            DeskSettingsGroup(title: "键盘与输入转发") {
                DeskSettingsRow(title: "转发系统快捷键", detail: "远程控制期间将 ⌘Tab、⌘Space 等系统组合键发往远端") {
                    Toggle("", isOn: $viewer.sendSystemShortcutsToRemote)
                        .labelsHidden()
                        .toggleStyle(.switch)
                        .controlSize(.small)
                }
                Divider()
                DeskSettingsRow(title: "Caps Lock 同步", detail: viewer.capsLockEnabled ? (viewer.capsLockRunning ? "已就绪" : "待生效") : "已关闭") {
                    Toggle("", isOn: Binding(
                        get: { viewer.capsLockEnabled },
                        set: { viewer.setCapsLockEnabled($0) }
                    ))
                    .labelsHidden()
                    .toggleStyle(.switch)
                    .controlSize(.small)
                }
            }
        }
    }

    private var networkTab: some View {
        VStack(alignment: .leading, spacing: 14) {
            DeskSettingsGroup(title: "") {
                DeskSettingsRow(title: "自托管中继状态", detail: "无法直连或 P2P 打洞时自动通过中继转发") {
                    DeskPillBadge(
                        text: viewer.relayEnabled ? "已启用" : "未启用",
                        symbol: "circle.fill",
                        tint: viewer.relayEnabled ? DeskPalette.emerald : DeskPalette.secondary
                    )
                }
                Divider()
                DeskSettingsRow(title: "默认连接策略", detail: "控制新建连接的直连、P2P 与中继优先级") {
                    Picker("默认策略", selection: $viewer.relayStrategy) {
                        ForEach(RelayConnectionStrategy.allCases, id: \.self) { strategy in
                            Text(strategy.title).tag(strategy)
                        }
                    }
                    .labelsHidden()
                    .pickerStyle(.menu)
                    .frame(width: 150)
                }
                Divider()
                DeskSettingsRow(title: "端口映射与线路管理", detail: "在主窗口「网络与线路」管理自托管中继、Tailscale 与 TCP 映射") {
                    Button("打开网络与线路") {
                        models.workspaceSection = .network
                        models.mainWindow?.makeKeyAndOrderFront(nil)
                    }
                    .buttonStyle(DeskButtonStyle(.secondary, compact: true))
                }
            }
        }
    }
}
