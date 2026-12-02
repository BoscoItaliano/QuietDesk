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
                    if session.viewing { Text("批准点击后，请在本机切换到要操作的应用。").font(.footnote) }
                    HStack {
                        if session.connected && !session.viewing {
                            Button("批准观看", action: startCapture).disabled(captureTask != nil)
                        }
                        if session.viewing {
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
        .onReceive(NSWorkspace.shared.notificationCenter.publisher(for: NSWorkspace.sessionDidResignActiveNotification)) { _ in
            if session.running { session.stop() }
        }
    }

    private func start() {
        session.onStop = {
            captureTask?.cancel()
            captureTask = nil
            injector?.releaseAll()
            injector = nil
            if let previous = capture {
                capture = nil
                Task { await previous.stop() }
            }
        }
        session.onClick = { x, y in
            guard let injector, let capture, !NSApp.isActive else { return }
            guard CGDisplayIsActive(capture.displayID) != 0 else {
                session.stop("共享显示器已断开")
                return
            }
            injector.updateBounds(CGDisplayBounds(capture.displayID))
            do {
                for kind in [RemoteInput.Kind.down, .up] {
                    var input = RemoteInput(kind: kind)
                    input.x = x
                    input.y = y
                    _ = try injector.receiveImmediate(input, validated: true)
                }
            } catch {
                session.stop(error.localizedDescription)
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
