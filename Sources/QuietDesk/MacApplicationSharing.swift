import AppKit
import QuietDeskCore
import SwiftUI
import UniformTypeIdentifiers

@MainActor
final class MacApplicationSharing: ObservableObject {
    enum Mode: String { case off, openWindows, registered }
    struct Scope: Equatable {
        let mode: Mode
        let unattended: Bool

        var openWindows: Bool { unattended || mode == .openWindows }
        var registered: Bool { mode == .registered }
        var available: Bool { openWindows || registered }
    }

    func scope(unattended: Bool) -> Scope { Scope(mode: mode, unattended: unattended) }

    private static let applicationOnlyKey = "remoteApplicationOnly"
    private static let modeKey = "remoteApplicationSharingMode"
    private static let packagesKey = "remoteApplicationRegistrations"
    private let defaults: UserDefaults
    @Published private(set) var forceApplicationOnly: Bool
    @Published private(set) var mode: Mode
    @Published private(set) var registrations: [ApprovedApplication]
    @Published private(set) var notice: String?
    @Published private(set) var checking = false
    @Published private(set) var pending: ApprovedApplication?
    private(set) var revision = UUID()
    var onChange: (() -> Void)?

    init(defaults: UserDefaults = .standard) {
        self.defaults = defaults
        forceApplicationOnly = defaults.bool(forKey: Self.applicationOnlyKey)
        mode = Mode(rawValue: defaults.string(forKey: Self.modeKey) ?? "") ?? .off
        registrations = defaults.data(forKey: Self.packagesKey).flatMap {
            try? PropertyListDecoder().decode([ApprovedApplication].self, from: $0)
        } ?? []
    }

    private func changed() {
        revision = UUID()
        pending = nil
        notice = nil
        onChange?()
    }

    private func locallyConfirmed() -> Bool {
        guard let event = NSApp.currentEvent, let source = event.cgEvent,
              [.leftMouseUp, .leftMouseDown, .keyDown, .keyUp].contains(event.type),
              source.getIntegerValueField(.eventSourceUnixProcessID) != Int64(getpid()) else {
            notice = "请在这台 Mac 上确认远程应用设置"
            return false
        }
        return true
    }

    func setApplicationOnly(_ value: Bool) {
        guard value != forceApplicationOnly, locallyConfirmed() else { return }
        forceApplicationOnly = value
        defaults.set(value, forKey: Self.applicationOnlyKey)
        changed()
    }

    /// Decide once per authenticated connection. A restricted connection can never upgrade in place.
    func requiresApplicationSelection(requested: Bool, personal: Bool, eligible: Bool,
                                      unattended: Bool, unlocked: Bool) throws -> Bool {
        guard requested || (personal && forceApplicationOnly) else { return false }
        guard #available(macOS 14.2, *), personal, eligible, unlocked,
              scope(unattended: unattended).available else {
            throw DeskError.invalid("当前连接不支持仅应用模式，请确认 Mac 已解锁并允许远程应用")
        }
        return true
    }

    func setMode(_ value: Mode) {
        guard value != mode, value == .off || locallyConfirmed() else { return }
        mode = value
        defaults.set(value.rawValue, forKey: Self.modeKey)
        changed()
    }

    func remove(_ app: ApprovedApplication) {
        registrations.removeAll { $0.bundleID == app.bundleID }
        persist()
    }

    private func persist() {
        defaults.set(try? PropertyListEncoder().encode(registrations), forKey: Self.packagesKey)
        changed()
    }

    func finishRegistration(_ allow: Bool) {
        guard allow else { pending = nil; return }
        guard let app = pending, mode == .registered, locallyConfirmed() else { return }
        registrations.removeAll { $0.bundleID == app.bundleID }
        registrations.append(app)
        persist()
    }

    func register() {
        guard !checking, locallyConfirmed() else { return }
        let panel = NSOpenPanel()
        panel.allowedContentTypes = [.application]
        panel.directoryURL = URL(fileURLWithPath: "/Applications")
        panel.prompt = QuietDeskText.text("登记应用")
        panel.allowsMultipleSelection = false
        guard panel.runModal() == .OK, let url = panel.url else { return }
        checking = true
        let token = revision
        Task {
            defer { checking = false }
            do {
                let app = try await ApprovedApplication(at: url)
                guard revision == token, mode == .registered else { return }
                pending = app
            } catch { notice = error.localizedDescription }
        }
    }
}

struct ApplicationSharingSettings: View {
    @ObservedObject var sharing: MacApplicationSharing

    var body: some View {
        DeskSurfaceCard(padding: 16, cornerRadius: 14) {
            VStack(alignment: .leading, spacing: 10) {
                DeskWorkspaceCardTitle(title: QuietDeskText.text("远程应用"), symbol: "macwindow.on.rectangle")
                if #available(macOS 14.2, *) {
                    Text(QuietDeskText.text("通过无人值守验证的同账号设备可以直接选择已打开的窗口，无需登记。下方范围适用于其他个人连接。"))
                        .font(.callout).foregroundStyle(.secondary)
                    Picker(QuietDeskText.text("可列出的应用"), selection: Binding(
                        get: { sharing.mode }, set: sharing.setMode
                    )) {
                        Text(QuietDeskText.text("关闭")).tag(MacApplicationSharing.Mode.off)
                        Text(QuietDeskText.text("已打开的应用")).tag(MacApplicationSharing.Mode.openWindows)
                        Text(QuietDeskText.text("仅已登记")).tag(MacApplicationSharing.Mode.registered)
                    }
                    .pickerStyle(.segmented)
                    .labelsHidden()
                    Text(QuietDeskText.text("允许连接的设备查看窗口标题和预览，并选择单个应用或窗口。"))
                        .font(.callout).foregroundStyle(.secondary)
                    Divider()
                    Toggle(QuietDeskText.text("仅允许应用连接"), isOn: Binding(
                        get: { sharing.forceApplicationOnly }, set: sharing.setApplicationOnly
                    ))
                    Text(QuietDeskText.text("开启后将断开现有个人连接。新连接只能选择应用或窗口，不能查看完整桌面。没有可用共享范围的设备将无法连接。"))
                        .font(.callout).foregroundStyle(.secondary)
                    if sharing.mode == .registered {
                        Divider()
                        Text(QuietDeskText.text("有控制权限的设备还可以打开已登记的应用。应用更新或移动后需要重新登记。"))
                            .font(.callout).foregroundStyle(.secondary)
                        ForEach(sharing.registrations, id: \.bundleID) { app in
                            HStack(spacing: 8) {
                                Image(nsImage: NSWorkspace.shared.icon(forFile: app.url.path))
                                    .resizable().frame(width: 22, height: 22)
                                Text(app.url.deletingPathExtension().lastPathComponent).lineLimit(1)
                                Spacer()
                                Button(QuietDeskText.text("移除")) { sharing.remove(app) }
                                    .buttonStyle(DeskButtonStyle(.secondary))
                            }
                        }
                        if let app = sharing.pending {
                            Text(app.url.path).font(.callout).textSelection(.enabled)
                            HStack {
                                Button(QuietDeskText.text("取消")) { sharing.finishRegistration(false) }
                                Button(QuietDeskText.text("确认登记并允许启动")) { sharing.finishRegistration(true) }
                                    .buttonStyle(DeskButtonStyle(.primary))
                            }
                        } else {
                            Button {
                                sharing.register()
                            } label: {
                                Label(QuietDeskText.text(sharing.checking ? "正在验证签名…" : "登记应用"), systemImage: "plus")
                            }
                            .buttonStyle(DeskButtonStyle(.secondary))
                            .disabled(sharing.checking || sharing.registrations.count >= RemoteApplicationResponse.maximumApplications)
                        }
                    }
                    if let notice = sharing.notice {
                        Text(QuietDeskText.text(notice)).font(.caption).foregroundStyle(DeskPalette.coral)
                    }
                } else {
                    Text(QuietDeskText.text("远程应用需要 macOS 14.2 或更新版本")).foregroundStyle(.secondary)
                }
            }
        }
    }
}
