import AppKit
import Darwin
import ApplicationServices
import QuietDeskCore
import ScreenCaptureKit
import SwiftUI

@main
@MainActor
enum GuestApp {
    static func main() {
        signal(SIGPIPE, SIG_IGN)
        let brand: AssistBrand?
        do {
            brand = try AssistBrand.load(resources: Bundle.main.bundleURL.appending(path: "Contents/Resources"),
                trustData: AssistBrand.packagedTrust)
        } catch {
            if CommandLine.arguments.contains("--check-brand") { exit(1) }
            let alert = NSAlert()
            alert.messageText = "无法启动临时协助"
            alert.informativeText = "品牌配置无效或已过期。请向服务提供者获取新版临时协助。"
            NSApplication.shared.setActivationPolicy(.regular)
            NSApplication.shared.activate(ignoringOtherApps: true)
            alert.runModal()
            exit(1)
        }
        if CommandLine.arguments.contains("--check-brand") { return }
        let app = NSApplication.shared
        let delegate = GuestAppDelegate(brand: brand)
        app.delegate = delegate
        app.setActivationPolicy(.regular)
        app.run()
        withExtendedLifetime(delegate) {}
    }
}

@MainActor
private final class GuestAppDelegate: NSObject, NSApplicationDelegate, NSWindowDelegate {
    private let remoteEventTag = Int64.random(in: 1...Int64.max)
    private var window: NSPanel?
    private var eventMonitor: Any?
    private var session: GuestSession?
    private let brand: AssistBrand?

    init(brand: AssistBrand?) {
        self.brand = brand
    }

    func applicationDidFinishLaunching(_ notification: Notification) {
        let executable = Bundle.main.bundleURL.appending(path: "Contents/Helpers/QuietDeskAssistKernel")
        let session = GuestSession(executable: executable, brand: brand, screenPermission: CGPreflightScreenCaptureAccess,
                                   inputPermission: AXIsProcessTrusted, prepareDesktop: prepareDesktop,
                                   prepareWindow: prepareWindow) {
            NSApp.terminate(nil)
        }
        self.session = session
        let controller = NSHostingController(rootView: GuestView(session: session))
        let panel = NSPanel(contentViewController: controller)
        panel.title = "QuietDesk 临时协助"
        panel.styleMask = [.titled, .closable]
        panel.isFloatingPanel = true
        panel.level = .floating
        panel.hidesOnDeactivate = false
        panel.collectionBehavior = [.canJoinAllSpaces, .fullScreenAuxiliary]
        panel.delegate = self
        panel.center()
        panel.makeKeyAndOrderFront(nil)
        window = panel
        eventMonitor = NSEvent.addLocalMonitorForEvents(matching: .any) { [remoteEventTag] event in
            event.cgEvent?.getIntegerValueField(.eventSourceUserData) == remoteEventTag ? nil : event
        }

        let menu = NSMenu()
        let appItem = NSMenuItem()
        let appMenu = NSMenu()
        appMenu.addItem(withTitle: "结束并退出 QuietDesk 临时协助",
                        action: #selector(NSApplication.terminate(_:)), keyEquivalent: "q")
        appItem.submenu = appMenu
        menu.addItem(appItem)
        NSApp.mainMenu = menu
        NSApp.activate(ignoringOtherApps: true)
        if CommandLine.arguments == [CommandLine.arguments[0], "--host-sdk-v1"] {
            runHostSDK()
        }
    }

    private func runHostSDK() {
        Task.detached { [weak self] in
            let input = FileHandle.standardInput
            let output = FileHandle.standardOutput
            let encoder = JSONEncoder()
            defer {
                Task { @MainActor [weak self] in
                    self?.session?.finish("宿主已关闭，协助已结束", exit: true)
                }
            }
            while let byte = try? input.read(upToCount: 1), let command = byte.first {
                guard let state = await self?.handleHostCommand(command) else { return }
                var line = try encoder.encode(state)
                line.append(10)
                try output.write(contentsOf: line)
                if command == 69 { return }
            }
        }
    }

    private func handleHostCommand(_ command: UInt8) -> String? {
        guard let session else { return nil }
        switch command {
        case 80: // P
            window?.makeKeyAndOrderFront(nil)
            NSApp.activate(ignoringOtherApps: true)
        case 83: break // S
        case 69: // E
            session.finish("协助已结束", exit: true)
        default: return nil
        }
        return session.lastState == "connected" && !session.sharing ? "approved" : session.lastState
    }

    func windowShouldClose(_ sender: NSWindow) -> Bool {
        NSApp.terminate(nil)
        return false
    }

    func applicationWillTerminate(_ notification: Notification) {
        session?.finish("协助已结束")
        if let eventMonitor { NSEvent.removeMonitor(eventMonitor) }
    }

    private func prepareWindow(onEnd: @escaping (String) -> Void) async throws -> GuestSession.Desktop {
        // Earlier versions have no frame-level Presenter Overlay metadata to reject composite frames.
        guard #available(macOS 14.2, *) else {
            throw DeskError.invalid("单窗口协助需要 macOS 14.2 或更新版本")
        }
        let picker = SelectedWindowPicker()
        do {
            let filter = try await picker.select(onEnd: onEnd)
            try Task.checkCancellation()
            let settings = StreamSettings()
            let plan = try ScreenStreamer.prepareSelectedWindow(filter: filter, settings: settings)
            let streamer = ScreenStreamer()
            let hello = Self.hello(name: "QuietDesk 单窗口协助", plan: plan, settings: settings)
            return GuestSession.Desktop(hello: hello, start: { send, end in
                streamer.onFrame = send
                streamer.onError = end
                try await streamer.start(plan, includesCursor: false)
            }, stop: {
                picker.stop()
                Task { await streamer.stop() }
            }, input: { _ in }, release: {}, acknowledge: streamer.acknowledge)
        } catch {
            picker.stop()
            throw error
        }
    }

    private func prepareDesktop() async throws -> GuestSession.Desktop {
        let content = try await SCShareableContent.excludingDesktopWindows(false, onScreenWindowsOnly: true)
        let main = CGMainDisplayID()
        guard let display = content.displays.first(where: { $0.displayID == main }) else {
            throw DeskError.invalid("找不到可共享的主屏幕")
        }
        let settings = StreamSettings()
        let plan = ScreenStreamer.prepareCapture(display: display, settings: settings)
        let streamer = ScreenStreamer()
        let injector = InputInjector(bounds: CGDisplayBounds(main), postEvent: { [remoteEventTag] event in
            event.setIntegerValueField(.eventSourceUserData, value: remoteEventTag)
            event.post(tap: .cghidEventTap)
        })
        let hello = Self.hello(name: "QuietDesk 临时协助", plan: plan, settings: settings)
        return GuestSession.Desktop(hello: hello, start: { send, end in
            streamer.onFrame = send
            streamer.onError = end
            streamer.onUserStop = { end("系统已停止屏幕共享") }
            try await streamer.start(plan)
        }, stop: {
            Task { await streamer.stop() }
        }, input: { input in
            switch input.kind {
            case .move, .drag, .down, .up, .scroll, .keyDown, .keyUp, .flags:
                _ = try injector.receiveImmediate(input)
            default: break
            }
        }, release: injector.releaseAll, acknowledge: streamer.acknowledge)
    }

    private static func hello(name: String, plan: ScreenStreamer.CapturePlan, settings: StreamSettings) -> Hello {
        Hello(name: name, width: plan.width, height: plan.height, settings: settings,
              canControl: false, inputActions: false, clipboardSync: false, liveSettings: false,
              controlStatusUpdates: false, extendedVideoSettings: false, hostPlatform: "macos",
              capabilityNegotiationV1: true)
    }
}

private struct GuestView: View {
    @ObservedObject var session: GuestSession
    @State private var server = ""
    @State private var code = ""

    var body: some View {
        VStack(alignment: .leading, spacing: 16) {
            Label("临时协助", systemImage: "macwindow")
                .font(.title2.weight(.semibold))
                .accessibilityAddTraits(.isHeader)

            if let brand = session.brand {
                HStack {
                    if let logo = brand.logo {
                        Image(decorative: logo, scale: 1)
                            .resizable().scaledToFit().frame(width: 32, height: 32)
                    }
                    Text(brand.name).font(.headline)
                }
            }

            Text(session.status)
                .fixedSize(horizontal: false, vertical: true)

            if let provider = session.provider {
                LabeledContent("服务提供者", value: provider)
            }
            if let technician = session.technician {
                LabeledContent("技术员", value: technician)
            }
            if let invitation = session.invitationCode {
                Text(invitation).font(.title2.monospaced()).textSelection(.enabled)
                Text("请通过你信任的渠道把协助码发给技术员。")
                    .foregroundStyle(.secondary)
            }
            if session.confirming {
                if !session.screenAllowed {
                    permissionHelp(
                        "等待屏幕录制权限。在系统设置中允许此 App 后返回。若系统要求重新打开 App，请重新开始协助。",
                        button: "打开屏幕录制设置", pane: "Privacy_ScreenCapture"
                    )
                }
                HStack {
                    Button("拒绝邀请") { session.decide(view: false) }
                    Button("选择一个窗口…", action: session.chooseWindow)
                        .buttonStyle(.borderedProminent)
                    Button("同意观看主屏幕") { session.decide(view: true) }
                        .disabled(!session.screenAllowed)
                }
            } else if session.sharing && session.windowOnly {
                Label("单窗口 · 仅观看", systemImage: "macwindow")
                    .font(.headline)
            } else if session.sharing {
                Label(session.controlling ? "键鼠控制已开启" : "仅观看",
                      systemImage: session.controlling ? "keyboard" : "eye")
                    .font(.headline)
                if session.brand?.profile != .viewOnly && !session.inputAllowed {
                    permissionHelp("等待辅助功能权限。系统授权生效后，可在这里单独允许键鼠控制。",
                                   button: "打开辅助功能设置", pane: "Privacy_Accessibility")
                }
                if session.brand?.profile != .viewOnly {
                    Button(session.controlling ? "撤回键鼠控制" : "允许键鼠控制", action: session.toggleControl)
                        .disabled(!session.inputAllowed)
                }
            } else if !session.running && !session.exiting {
                VStack(alignment: .leading, spacing: 8) {
                    if session.brand == nil {
                        TextField("账号服务器", text: $server, prompt: Text("https://"))
                    }
                    TextField("协助码", text: $code)
                }
                .textFieldStyle(.roundedBorder)
                HStack {
                    Button("生成协助码") { start(claiming: false) }
                        .disabled(session.brand == nil && server.isEmpty)
                    Button("领取邀请") { start(claiming: true) }
                        .disabled((session.brand == nil && server.isEmpty) || code.isEmpty)
                }
            }

            if let supportURL = session.brand?.supportURL {
                Link("服务支持", destination: supportURL)
            }
            Divider()
            Button(session.running ? "结束并退出" : "退出") {
                session.finish("协助已结束", exit: true)
            }
            .buttonStyle(.borderedProminent)
            .tint(session.running ? .red : .accentColor)
            .disabled(session.exiting)
        }
        .controlSize(.large)
        .padding(24)
        .frame(width: 420)
        .onReceive(NotificationCenter.default.publisher(for: NSApplication.didBecomeActiveNotification)) { _ in
            session.refreshPermissions()
        }
    }

    private func start(claiming: Bool) {
        session.start(server: server, code: claiming ? code.trimmingCharacters(in: .whitespacesAndNewlines) : nil)
        code = ""
    }

    private func permissionHelp(_ detail: String, button: String, pane: String) -> some View {
        VStack(alignment: .leading, spacing: 8) {
            Text(detail).foregroundStyle(.secondary)
            Button(button) {
                if let url = URL(string: "x-apple.systempreferences:com.apple.preference.security?\(pane)") {
                    NSWorkspace.shared.open(url)
                }
                session.refreshPermissions()
            }
        }
    }
}
