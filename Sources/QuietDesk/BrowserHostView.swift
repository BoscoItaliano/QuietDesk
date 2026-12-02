import AppKit
import CoreImage.CIFilterBuiltins
import ScreenCaptureKit
import SwiftUI
import QuietDeskCore

struct BrowserHostView: View {
    let blocked: Bool
    @ObservedObject var account: AccountModel
    @State private var accountSignaling = false
    @StateObject private var session = BrowserHostSession()
    @State private var configuration = BrowserHostConfiguration()
    @State private var upstreamPort = ""
    @State private var capture: BrowserHostCapture?
    @State private var captureTask: Task<Void, Never>?
    @State private var injector: InputInjector?

    @State private var drafts: [String: String] = [:]

    var body: some View {
        DeskSurfaceCard(padding: 14) {
            VStack(alignment: .leading, spacing: 10) {
                Text("浏览器接入").font(.headline)
                if session.running {
                    if let invite = session.invitation {
                        Text("先确认浏览器页面来自可信来源，再扫描本机二维码或核对完整指纹。邀请五分钟后失效。")
                        if let qr = qrImage(invite) {
                            Image(nsImage: qr).interpolation(.none).resizable()
                                .frame(width: 240, height: 240)
                                .accessibilityLabel("网页配对二维码")
                        }
                        if invite.target != nil {
                            Button("打开账户浏览器目录") { account.openPublicPage("/me/browser") }
                        }
                        Text(invite.fingerprint).font(.system(.footnote, design: .monospaced)).textSelection(.enabled)
                        DisclosureGroup("手动配对码") {
                            Text(invite.code).font(.system(.footnote, design: .monospaced)).textSelection(.enabled)
                        }
                    }
                    if session.continuous {
                        Text("网页可持续操作键盘与鼠标。切换到目标应用开始操作，可随时撤销。").font(.footnote)
                    } else if session.controlRequest != nil {
                        Text("网页请求在本次会话中持续操作键盘与鼠标。").font(.footnote)
                    } else if session.viewing {
                        Text("批准一次点击后，请切换到目标应用。").font(.footnote)
                    }
                    HStack {
                        if session.connected && !session.viewing {
                            Button("批准观看", action: startCapture).disabled(captureTask != nil)
                        }
                        if session.continuous {
                            Button("撤销键鼠控制") { session.setControl(false) }
                        } else if session.controlRequest != nil {
                            Button("允许本次会话持续控制") {
                                if AXIsProcessTrusted() { session.grantContinuousControl() }
                                else { session.setControl(false) }
                            }
                            .disabled(captureTask != nil)
                            Button("仅观看") { session.setControl(false) }
                        } else if session.viewing {
                            Button(session.control ? "撤销本次点击" : "批准一次点击") {
                                if session.control {
                                    session.setControl(false)
                                } else if AXIsProcessTrusted() {
                                    session.setControl(true)
                                } else {
                                    session.stop("辅助功能权限未生效，已结束网页共享")
                                }
                            }
                            .disabled(captureTask != nil)
                        }
                        Button("结束网页会话", role: .destructive) { session.stop() }
                    }
                    if session.collaborationReady {
                        if session.collaborationFeatures.contains("chat") {
                            collaborationRow("chat", title: "聊天")
                        }
                        if session.collaborationFeatures.contains("clipboard") {
                            collaborationRow("clipboard", title: "共享剪贴板文本")
                        }
                        if session.collaborationFeatures.contains("files") {
                            let filesAllowed = session.collaborationGrants["files"] != nil
                            Button(filesAllowed ? "撤销文件传输" : "允许本次会话传输文件") {
                                session.setCollaboration("files", enabled: !filesAllowed)
                            }
                            if filesAllowed {
                                BrowserHostFilesView(files: session.files, canSend: session.browserReceivesFiles)
                            }
                        }
                    }
                } else {
                    DisclosureGroup("配置并创建一次性邀请") {
                        VStack(alignment: .leading, spacing: 8) {
                            TextField("可信网页来源（HTTPS）", text: $configuration.origin)
                            Toggle("通过账户服务转发信令", isOn: $accountSignaling)
                            if accountSignaling {
                                if account.snapshot?.phase != .loggedIn {
                                    Text("请先在 QuietDesk 登录账户。")
                                } else if account.snapshot?.server.features.browserHost != true {
                                    Text("当前账户服务未提供浏览器接入。")
                                }
                            } else {
                                TextField("信令代理地址（可选）", text: $configuration.signal)
                                TextField("本机信令端口（代理部署时填写）", text: $upstreamPort)
                            }
                            TextField("TURN 地址（可选）", text: $configuration.turn)
                            if !configuration.turn.isEmpty {
                                TextField("TURN 用户名", text: $configuration.user)
                                SecureField("TURN 密码", text: $configuration.pass)
                            }
                            Button("创建邀请", action: start).disabled(blocked || configuration.origin.isEmpty ||
                                (accountSignaling && (account.snapshot?.phase != .loggedIn ||
                                    account.snapshot?.server.features.browserHost != true)))
                        }
                        .textFieldStyle(.roundedBorder)
                    }
                }
                if !session.status.isEmpty { Text(session.status).foregroundStyle(.secondary) }
            }
        }
        .onChange(of: blocked) { _, blocked in
            if blocked && session.running { session.stop() }
        }
        .onDisappear { if session.running { session.stop() } }
        .onReceive(NotificationCenter.default.publisher(for: SystemQuitHandler.dismissSheets)) { _ in
            if session.running { session.stop() }
        }
        .onReceive(NotificationCenter.default.publisher(for: NSApplication.didBecomeActiveNotification)) { _ in
            injector?.releaseAll()
        }
        .onReceive(NSWorkspace.shared.notificationCenter.publisher(for: NSWorkspace.sessionDidResignActiveNotification)) { _ in
            if session.running { session.stop() }
        }
    }

    private func collaborationRow(_ feature: String, title: String) -> some View {
        let allowed = session.collaborationGrants[feature] != nil
        let draft = Binding(get: { drafts[feature, default: ""] }, set: { drafts[feature] = $0 })
        return VStack(alignment: .leading, spacing: 6) {
            Button(allowed ? "撤销" + title : "允许本次会话" + title) {
                session.setCollaboration(feature, enabled: !allowed)
                drafts[feature] = nil
            }
            if allowed {
                if feature == "chat", !session.chatTranscript.isEmpty {
                    ScrollView {
                        Text(session.chatTranscript.joined(separator: "\n")).textSelection(.enabled)
                            .frame(maxWidth: .infinity, alignment: .leading)
                    }
                    .frame(maxHeight: 100)
                } else if let text = session.receivedText[feature] {
                    Text(text).textSelection(.enabled)
                    if feature == "clipboard" {
                        Button("复制收到的文本") {
                            NSPasteboard.general.clearContents()
                            NSPasteboard.general.setString(text, forType: .string)
                        }
                    }
                }
                if feature == "clipboard" {
                    Button("读取剪贴板到草稿") {
                        if let text = NSPasteboard.general.string(forType: .string), text.utf8.count <= 4096 {
                            draft.wrappedValue = text
                        }
                    }
                }
                TextField(title, text: draft)
                Button("发送") {
                    session.sendText(draft.wrappedValue, feature: feature)
                    draft.wrappedValue = ""
                }
                .disabled(draft.wrappedValue.isEmpty || draft.wrappedValue.utf8.count > (feature == "chat" ? 1024 : 4096))
            }
        }
    }

    private func start() {
        session.onStop = {
            drafts.removeAll()
            captureTask?.cancel()
            captureTask = nil
            injector = nil
            if let previous = capture {
                capture = nil
                Task { await previous.stop() }
            }
        }
        session.onRelease = { injector?.releaseAll() }
        session.onInput = inject
        session.onClick = { x, y in
            for kind in [RemoteInput.Kind.down, .up] {
                var input = RemoteInput(kind: kind)
                input.x = x
                input.y = y
                inject(input)
            }
        }
        var cfg = configuration
        cfg.port = upstreamPort.isEmpty ? 0 : (Int(upstreamPort) ?? -1)
        var rendezvous: BrowserHostRendezvous?
        if accountSignaling, let snapshot = account.snapshot {
            let connection = BrowserHostAccount(bridge: account.bridge, snapshot: snapshot)
            connection.configure(&cfg)
            rendezvous = { request in try await connection.exchange(request) }
        }
        let dir = URL.applicationSupportDirectory
            .appendingPathComponent(AppDataLocation.folderName(), isDirectory: true)
            .appendingPathComponent("BrowserHost", isDirectory: true)
        do {
            try session.start(cfg, stateDirectory: dir, rendezvous: rendezvous)
        } catch {
            session.stop(error.localizedDescription)
        }
        configuration.pass = ""
    }

    private func inject(_ input: RemoteInput) {
        guard let injector, let capture, !NSApp.isActive else { return }
        guard CGDisplayIsActive(capture.displayID) != 0 else {
            session.stop("共享显示器已断开")
            return
        }
        injector.updateBounds(CGDisplayBounds(capture.displayID))
        do {
            _ = try injector.receiveImmediate(input, validated: true)
        } catch {
            session.stop(error.localizedDescription)
        }
    }

    private func startCapture() {
        guard CGPreflightScreenCaptureAccess(), let pipe = session.writer else {
            session.stop("屏幕录制权限未生效，已结束网页会话")
            return
        }
        captureTask = Task {
            do {
                let content = try await SCShareableContent.excludingDesktopWindows(false, onScreenWindowsOnly: false)
                try Task.checkCancellation()
                guard let display = content.displays.first(where: { $0.displayID == CGMainDisplayID() }) else {
                    throw DeskError.invalid("找不到主显示器")
                }
                let stream = try BrowserHostCapture(content: content, display: display, pipe: pipe) { error in
                    Task { @MainActor in
                        if session.writer === pipe { session.stop(error) }
                    }
                }
                capture = stream
                // ScreenCaptureKit may emit only an initial frame while the screen is static.
                session.grantView()
                try await stream.start()
                try Task.checkCancellation()
                injector = InputInjector(displayID: stream.displayID)
                captureTask = nil
            } catch is CancellationError {
                return
            } catch {
                if session.writer === pipe { session.stop(error.localizedDescription) }
            }
        }
    }

    private func qrImage(_ invitation: BrowserHostInvitation) -> NSImage? {
        let filter = CIFilter.qrCodeGenerator()
        filter.message = Data((invitation.origin + "/#pair=" + invitation.code).utf8)
        filter.correctionLevel = "M"
        guard let image = filter.outputImage else { return nil }
        let expanded = image.extent.insetBy(dx: -4, dy: -4)
        let padded = image.composited(over: CIImage(color: .white)).cropped(to: expanded)
            .transformed(by: CGAffineTransform(scaleX: 6, y: 6))
        guard let cg = CIContext().createCGImage(padded, from: padded.extent) else { return nil }
        return NSImage(cgImage: cg, size: .zero)
    }
}

private struct BrowserHostFilesView: View {
    @ObservedObject var files: BrowserHostFiles
    let canSend: Bool

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            if !files.status.isEmpty { Text(files.status).font(.footnote) }
            HStack {
                if canSend { Button("选择要发送的文件", action: files.chooseSource).disabled(files.busy) }
                if files.awaitingSave { Button("选择保存位置", action: files.chooseDestination) }
                if files.busy { Button("取消传输", action: files.cancel) }
            }
        }
    }
}
