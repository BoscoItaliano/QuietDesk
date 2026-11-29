#if os(iOS)
import QuietDeskCore
import SwiftUI
import UIKit

struct MobileSessionContainerView: View {
    private enum Sheet: String, Identifiable {
        case details, tools, password

        var id: Self { self }
    }

    private enum KeyboardMode: String, CaseIterable {
        case inputMethod = "输入法"
        case computer = "电脑键盘"
    }

    @ObservedObject var session: MobileViewerSession
    let onClose: () -> Void
    @Environment(\.scenePhase) private var scenePhase
    @State private var immersive = false
    @State private var shortcutsVisible = false
    @State private var keyboardPresented = false
    @State private var keyboardMode: KeyboardMode?
    @State private var landscape = false
    @State private var zoomScale: CGFloat = 1
    @State private var showVirtualMouse = true
    @State private var virtualMouseExpanded = false
    @State private var showPointerButtons = true
    @State private var orientationMessage: String?
    @State private var sheet: Sheet?
    @State private var passwordQueued = false
    @State private var disconnectConfirmation = false

    private var connected: Bool { session.phase == .connected }
    private var controlsHidden: Bool { connected && immersive }
    private var title: String { session.hostName.isEmpty ? "远程桌面" : session.hostName }

    var body: some View {
        VStack(spacing: 0) {
            if !controlsHidden {
                header
            }

            let dockOnSide = landscape && connected && !controlsHidden
            let layout = dockOnSide ? AnyLayout(HStackLayout(spacing: 0)) : AnyLayout(VStackLayout(spacing: 0))
            layout {
                stageWithKeyboard
                if connected {
                    if controlsHidden {
                        showControlsButton
                    } else if dockOnSide {
                        landscapeControls
                    } else if keyboardMode == nil {
                        portraitControls
                    }
                }
            }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .background(MobilePalette.session.ignoresSafeArea())
        .foregroundStyle(.white)
        .preferredColorScheme(.dark)
        .statusBarHidden(controlsHidden)
        .tint(MobilePalette.brand)
        .sheet(item: $sheet, onDismiss: showQueuedPassword) { item in
            switch item {
            case .details:
                detailsSheet
            case .tools:
                MobileSessionToolsSheet(
                    session: session,
                    showVirtualMouse: $showVirtualMouse,
                    showPointerButtons: $showPointerButtons,
                    onRotate: rotateSession,
                    onHideControls: {
                        setKeyboardMode(nil)
                        immersive = true
                    },
                    onToggleShortcuts: { shortcutsVisible.toggle() },
                    onOpenPassword: { passwordQueued = true }
                )
            case .password:
                MobileSecurePasswordSheet(session: session)
            }
        }
        .confirmationDialog("结束远控会话？", isPresented: $disconnectConfirmation, titleVisibility: .visible) {
            Button("断开连接", role: .destructive, action: onClose)
            Button("取消", role: .cancel) {}
        } message: {
            Text("将结束与「\(title)」的连接。")
        }
        .alert("旋转屏幕", isPresented: Binding(
            get: { orientationMessage != nil },
            set: { if !$0 { orientationMessage = nil } }
        )) {
            Button("好", role: .cancel) { orientationMessage = nil }
        } message: {
            Text(orientationMessage ?? "")
        }
        .alert(
            "接收远端文件请求",
            isPresented: Binding(
                get: { session.pendingFileOffer != nil },
                set: { if !$0 { session.respondToFileOffer(accept: false) } }
            ),
            presenting: session.pendingFileOffer
        ) { _ in
            Button("接收并保存") { session.respondToFileOffer(accept: true) }
            Button("拒绝", role: .cancel) { session.respondToFileOffer(accept: false) }
        } message: { offer in
            let names = offer.names.prefix(3).joined(separator: "、")
            let size = ByteCountFormatter.string(fromByteCount: Int64(offer.bytes), countStyle: .file)
            Text("远端请求发送 \(offer.count) 项（共 \(size)）：\(names)")
        }
        .onChange(of: scenePhase) { _, newPhase in
            if newPhase != .active { setKeyboardMode(nil) }
            session.setSceneBackgrounded(newPhase != .active)
        }
        .onChange(of: session.effectiveCanControl) { _, canControl in
            if !canControl { setKeyboardMode(nil) }
        }
        .onChange(of: keyboardPresented) { _, presented in
            if !presented && keyboardMode == .inputMethod { setKeyboardMode(nil) }
        }
        .onChange(of: session.touchMode) { _, _ in
            virtualMouseExpanded = false
        }
    }

    private var stageWithKeyboard: some View {
        VStack(spacing: 0) {
            ZStack {
                MobileInteractiveStageRepresentable(
                    session: session,
                    virtualMouseExpanded: virtualMouseExpanded && showVirtualMouse && !controlsHidden && keyboardMode == nil,
                    keyboardPresented: $keyboardPresented,
                    zoomScale: $zoomScale,
                    landscape: $landscape
                )
                connectionStatus
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity)
            .overlay(alignment: .topTrailing) { stageStatus }
            .overlay(alignment: .trailing) {
                if session.effectiveCanControl && !controlsHidden && keyboardMode == nil {
                    mouseControls
                        .padding(.trailing, 8)
                }
            }

            if let keyboardMode {
                keyboardPanel(keyboardMode)
            } else if shortcutsVisible && connected && !controlsHidden {
                MobileKeyboardAccessoryBar(session: session) { sheet = .password }
                    .padding(.horizontal, 10)
            }
        }
    }

    @ViewBuilder
    private var stageStatus: some View {
        if connected && !controlsHidden && (session.viewOnly || !session.canControl || session.isPaused || zoomScale > 1.02) {
            HStack(spacing: 8) {
                if session.viewOnly || !session.canControl || session.isPaused {
                    Label(
                        session.isPaused ? "画面已暂停" : "仅观看",
                        systemImage: session.isPaused ? "pause.circle" : "eye"
                    )
                    .font(.caption)
                    .foregroundStyle(MobilePalette.sessionMuted)
                    .padding(.horizontal, 6)
                    .padding(.vertical, 5)
                }
                if zoomScale > 1.02 {
                    Button(String(format: "%.1f× 重置", zoomScale)) { zoomScale = 1 }
                        .font(.caption.weight(.semibold))
                        .frame(minHeight: 44)
                        .padding(.horizontal, 6)
                }
            }
            .background(MobilePalette.sessionSurface, in: RoundedRectangle(cornerRadius: 9))
            .padding(8)
        }
    }

    @ViewBuilder
    private var mouseControls: some View {
        if session.touchMode == .trackpad && showPointerButtons {
            MobileMouseControls(session: session, collapse: nil)
        } else if session.touchMode == .directTouch && showVirtualMouse {
            if virtualMouseExpanded {
                MobileMouseControls(session: session) { virtualMouseExpanded = false }
            } else {
                Button { virtualMouseExpanded = true } label: {
                    Image(systemName: "computermouse")
                        .font(.system(size: 20, weight: .medium))
                        .frame(width: 48, height: 48)
                        .background(MobilePalette.sessionSurface.opacity(0.88), in: Circle())
                }
                .buttonStyle(.plain)
                .accessibilityLabel("展开虚拟鼠标")
            }
        }
    }

    private func keyboardPanel(_ mode: KeyboardMode) -> some View {
        VStack(spacing: 1) {
            HStack(spacing: 5) {
                ForEach(KeyboardMode.allCases, id: \.self) { item in
                    Button { setKeyboardMode(item) } label: {
                        Text(item.rawValue)
                            .font(.subheadline.weight(.semibold))
                            .frame(maxWidth: .infinity, minHeight: 42)
                            .background(item == mode ? .white.opacity(0.14) : .clear, in: RoundedRectangle(cornerRadius: 9))
                    }
                    .buttonStyle(.plain)
                    .accessibilityAddTraits(item == mode ? .isSelected : [])
                }

                Button { setKeyboardMode(nil) } label: {
                    Image(systemName: "xmark.circle.fill")
                        .font(.title3)
                        .frame(width: 44, height: 44)
                }
                .buttonStyle(.plain)
                .accessibilityLabel("收起键盘")
            }
            .padding(.horizontal, 8)
            if mode == .computer {
                MobileComputerKeyboard(session: session, compact: landscape)
            } else if shortcutsVisible {
                MobileKeyboardAccessoryBar(session: session) { sheet = .password }
                    .padding(.horizontal, 8)
            }
        }
        .background(MobilePalette.sessionSurface)
    }

    private func setKeyboardMode(_ mode: KeyboardMode?) {
        keyboardMode = mode
        keyboardPresented = mode == .inputMethod
    }

    private func rotateSession() {
        guard let scene = UIApplication.shared.connectedScenes
            .compactMap({ $0 as? UIWindowScene })
            .first(where: { $0.activationState == .foregroundActive }) else { return }
        let target: UIInterfaceOrientationMask = scene.effectiveGeometry.interfaceOrientation.isLandscape ? .portrait : .landscape
        scene.requestGeometryUpdate(.iOS(interfaceOrientations: target)) { _ in
            Task { @MainActor in
                orientationMessage = "当前窗口无法切换方向。"
            }
        }
    }

    private var statusText: String {
        switch session.phase {
        case .idle: return "等待连接"
        case .connecting: return "正在建立连接"
        case .reconnecting: return "正在自动重连"
        case .ended: return "连接已结束"
        case .connected:
            guard let rtt = session.roundTripMilliseconds else { return session.mediaPathLabel }
            return "\(session.mediaPathLabel) · \(String(format: "%.0f ms", rtt))"
        }
    }

    private var header: some View {
        HStack(spacing: 10) {
            Button { sheet = .details } label: {
                HStack(spacing: 9) {
                    Image(systemName: "desktopcomputer")
                        .font(.system(size: 17, weight: .medium))
                        .frame(width: 38, height: 38)
                        .background(MobilePalette.sessionSurface, in: RoundedRectangle(cornerRadius: 10))
                        .accessibilityHidden(true)
                    VStack(alignment: .leading, spacing: 3) {
                        Text(title)
                            .font(.subheadline.weight(.semibold))
                            .lineLimit(1)
                        Text(statusText)
                            .font(.caption)
                            .foregroundStyle(MobilePalette.sessionMuted)
                            .lineLimit(1)
                    }
                    Spacer(minLength: 2)
                    Image(systemName: "chevron.down")
                        .font(.caption.weight(.medium))
                        .foregroundStyle(MobilePalette.sessionMuted)
                        .accessibilityHidden(true)
                }
                .frame(minHeight: 44)
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .accessibilityLabel("连接详情")
            .accessibilityValue(Text("\(title)，\(statusText)"))

            Button(role: .destructive) {
                if connected { disconnectConfirmation = true }
                else { onClose() }
            } label: {
                Text(connected ? "断开" : "退出")
                    .font(.footnote.weight(.semibold))
                    .foregroundStyle(MobilePalette.danger)
                    .padding(.horizontal, 11)
                    .frame(minWidth: 44, minHeight: 44)
                    .background(MobilePalette.danger.opacity(0.10), in: RoundedRectangle(cornerRadius: 11))
                    .overlay { RoundedRectangle(cornerRadius: 11).strokeBorder(MobilePalette.danger.opacity(0.35)) }
                    .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
        }
        .padding(.horizontal, 13)
        .padding(.vertical, 4)
        .frame(maxWidth: .infinity)
        .background(MobilePalette.session)
        .overlay(alignment: .bottom) {
            Rectangle().fill(.white.opacity(0.10)).frame(height: 1).allowsHitTesting(false)
        }
    }

    private var portraitControls: some View {
        HStack(spacing: 3) {
            windowOverviewButton
            desktopButton
            keyboardButton
            operationButton
        }
        .padding(4)
        .background(MobilePalette.sessionSurface, in: RoundedRectangle(cornerRadius: 17))
        .overlay { RoundedRectangle(cornerRadius: 17).strokeBorder(.white.opacity(0.14)).allowsHitTesting(false) }
        .frame(maxWidth: 430)
        .padding(.horizontal, 12)
        .padding(.vertical, 4)
        .frame(maxWidth: .infinity)
        .background(MobilePalette.session)
    }

    private var landscapeControls: some View {
        ScrollView {
            VStack(spacing: 3) {
                operationButton
                keyboardButton
                desktopButton
                windowOverviewButton
            }
            .padding(5)
        }
        .scrollBounceBehavior(.basedOnSize)
        .scrollIndicators(.hidden)
        .frame(width: 80)
        .background(MobilePalette.sessionSurface)
    }

    @ViewBuilder
    private var windowOverviewButton: some View {
        if session.supportsDesktopActions {
            dockButton("展示所有窗口", symbol: "rectangle.3.group") {
                session.sendDesktopAction(.missionControl)
            }
            .disabled(!session.effectiveCanControl)
        }
    }

    @ViewBuilder
    private var desktopButton: some View {
        if session.supportsShowDesktop {
            dockButton("显示桌面", symbol: "macwindow") {
                session.sendDesktopAction(.showDesktop)
            }
            .disabled(!session.effectiveCanControl)
        }
    }

    private var keyboardButton: some View {
        dockButton("键盘", symbol: "keyboard", selected: keyboardMode != nil) {
            setKeyboardMode(keyboardMode == nil ? .inputMethod : nil)
        }
        .disabled(!session.effectiveCanControl)
    }

    private var operationButton: some View {
        dockButton("操作", symbol: "slider.horizontal.3") {
            setKeyboardMode(nil)
            sheet = .tools
        }
    }

    private func dockButton(
        _ title: LocalizedStringKey,
        symbol: String,
        selected: Bool = false,
        action: @escaping () -> Void
    ) -> some View {
        Button(action: action) {
            VStack(spacing: 3) {
                Image(systemName: symbol)
                    .font(.system(size: 17, weight: .medium))
                    .accessibilityHidden(true)
                Text(title)
                    .font(.caption2.weight(.semibold))
                    .multilineTextAlignment(.center)
            }
            .frame(maxWidth: .infinity, minHeight: 44)
            .contentShape(Rectangle())
            .background(selected ? .white.opacity(0.14) : Color.clear, in: RoundedRectangle(cornerRadius: 11))
        }
        .buttonStyle(.plain)
        .modifier(SessionDockAvailability())
        .accessibilityAddTraits(selected ? .isSelected : [])
    }

    private var showControlsButton: some View {
        Button { immersive = false } label: {
            Label("显示工具栏", systemImage: "rectangle.bottomthird.inset.filled")
                .font(.caption.weight(.semibold))
                .padding(.horizontal, 12)
                .frame(minHeight: 44)
                .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .foregroundStyle(MobilePalette.sessionMuted)
        .frame(maxWidth: .infinity, alignment: .trailing)
        .padding(.horizontal, 8)
    }

    @ViewBuilder
    private var connectionStatus: some View {
        switch session.phase {
        case .idle, .connected:
            EmptyView()
        case .connecting(let attempt):
            statusCard(
                session.requestingConnectionApproval
                    ? (session.comparisonCode != nil && !session.comparisonConfirmed ? "确认本次连接" : "等待对方同意连接")
                    : (attempt <= 1 ? "正在建立加密连接" : "正在尝试第 \(attempt) 次连接"),
                message: session.comparisonCode.map { "校验号 \($0)\n请与被控端核对。号码一致时，双方分别确认。" }
                    ?? (session.requestingConnectionApproval ? "正在向被控设备发起授权请求。" : "正在等待远端设备响应。"),
                progress: true
            ) {
                if session.comparisonCode != nil && !session.comparisonConfirmed {
                    Button("校验号一致", action: session.confirmConnectionComparisonCode)
                        .buttonStyle(MobileActionStyle(prominent: true))
                }
                Button("取消连接", role: .cancel, action: onClose)
                    .buttonStyle(MobileActionStyle())
            }
        case .reconnecting(let attempt, let secondsRemaining, let reason):
            statusCard(
                "连接中断，正在重连",
                message: "\(secondsRemaining) 秒后自动尝试第 \(attempt) 次重连。\n\(reason)",
                progress: true
            ) {
                statusActions(retry: "立即重连", exit: "退出会话")
            }
        case .ended(let reason):
            statusCard("连接已结束", message: reason, progress: false) {
                statusActions(retry: "重新连接", exit: "返回列表")
            }
        }
    }

    private func statusCard<Actions: View>(
        _ title: String,
        message: String,
        progress: Bool,
        @ViewBuilder actions: () -> Actions
    ) -> some View {
        ViewThatFits(in: .vertical) {
            statusCardBody(title: title, message: message, progress: progress, actions: actions)
            ScrollView {
                statusCardBody(title: title, message: message, progress: progress, actions: actions)
            }
        }
        .frame(maxWidth: 338)
        .padding(.horizontal, 18)
    }

    private func statusCardBody<Actions: View>(
        title: String,
        message: String,
        progress: Bool,
        @ViewBuilder actions: () -> Actions
    ) -> some View {
        VStack(spacing: 10) {
            Group {
                if progress {
                    ProgressView().tint(.white)
                } else {
                    Image(systemName: "exclamationmark.circle").font(.title2).foregroundStyle(MobilePalette.danger)
                }
            }
            .accessibilityHidden(true)
            Text(title)
                .font(.headline)
                .accessibilityAddTraits(.isHeader)
            Text(message)
                .font(.footnote)
                .foregroundStyle(MobilePalette.sessionMuted)
            actions()
        }
        .multilineTextAlignment(.center)
        .padding(16)
        .frame(maxWidth: .infinity)
        .background(MobilePalette.sessionSurface, in: RoundedRectangle(cornerRadius: 19))
        .overlay { RoundedRectangle(cornerRadius: 19).strokeBorder(.white.opacity(0.14)).allowsHitTesting(false) }
    }

    private func statusActions(retry: LocalizedStringKey, exit: LocalizedStringKey) -> some View {
        HStack(spacing: 8) {
            Button(exit, role: .cancel, action: onClose)
                .buttonStyle(MobileActionStyle())
            Button(retry) { session.retryNow() }
                .buttonStyle(MobileActionStyle(prominent: true))
        }
    }

    private var detailsSheet: some View {
        NavigationStack {
            Form {
                LabeledContent("设备", value: title)
                LabeledContent("状态", value: connected ? (session.isPaused ? "已暂停" : "已连接") : statusText)
                if connected {
                    LabeledContent("线路", value: session.mediaPathLabel)
                    if let rtt = session.roundTripMilliseconds {
                        LabeledContent("往返延迟", value: String(format: "%.0f ms", rtt))
                    }
                    if session.decodedFrameCount > 0 {
                        LabeledContent("视频", value: "\(session.videoWidth) × \(session.videoHeight) · \(session.appliedCodec == .hevc ? "HEVC" : "H.264")")
                    }
                }
            }
            .scrollContentBackground(.hidden)
            .background(MobilePalette.session)
            .navigationTitle("连接详情")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .confirmationAction) { Button("完成") { sheet = nil } }
            }
        }
        .presentationDetents([.medium, .large])
    }

    private func showQueuedPassword() {
        if passwordQueued {
            passwordQueued = false
            sheet = .password
        }
    }
}

private struct SessionDockAvailability: ViewModifier {
    @Environment(\.isEnabled) private var isEnabled

    func body(content: Content) -> some View {
        content.opacity(isEnabled ? 1 : 0.46)
    }
}
#endif
