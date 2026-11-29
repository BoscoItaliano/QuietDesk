#if os(iOS)
import GameController
import QuietDeskCore
import SwiftUI
import UIKit

/// Combined UIViewController hosting the aspect-fit hardware video layer, local instant cursor overlay,
/// zoom/pan viewport (1x..5x), dual touch gesture recognizers, CJK-aware soft keyboard proxy,
/// and iPadOS GCKeyboard / GCMouse / UIPointerLockState peripherals.
struct MobileInteractiveStageRepresentable: UIViewControllerRepresentable {
    @ObservedObject var session: MobileViewerSession
    @Binding var keyboardPresented: Bool
    @Binding var zoomScale: CGFloat

    func makeUIViewController(context: Context) -> MobileStageViewController {
        let vc = MobileStageViewController(session: session)
        vc.onZoomChanged = { scale in
            if abs(zoomScale - scale) > 0.01 {
                zoomScale = scale
            }
        }
        vc.onKeyboardVisibilityChanged = { visible in
            if keyboardPresented != visible {
                keyboardPresented = visible
            }
        }
        return vc
    }

    func updateUIViewController(_ vc: MobileStageViewController, context: Context) {
        vc.syncSessionState()
        vc.setKeyboardPresented(keyboardPresented)
        if zoomScale == 1.0 && vc.currentZoomScale > 1.01 {
            vc.resetZoom()
        }
    }
}

final class MobileStageViewController: UIViewController, UIGestureRecognizerDelegate, UITextFieldDelegate {
    private static let sentinel = "\u{200B}"

    let session: MobileViewerSession
    var onZoomChanged: ((CGFloat) -> Void)?
    var onKeyboardVisibilityChanged: ((Bool) -> Void)?

    private let zoomContainer = UIView()
    private let videoView = MobileSampleBufferUIView()
    private let cursorImageView = UIImageView()
    private let fallbackCursorLayer = CAShapeLayer()
    private let hiddenInput = BackspaceAwareTextField()

    private(set) var currentZoomScale: CGFloat = 1.0
    private var panOffset: CGPoint = .zero
    private var pinchBaseScale: CGFloat = 1.0
    private var lastPanPoint: CGPoint = .zero
    private var lastPanTimestamp: TimeInterval = 0
    private var lastScrollTranslation: CGPoint = .zero
    private var isLongPressDragging = false
    private var lastCursorPngCount: Int = -1
    private var pointerLocked = false
    private var gcObservers: [NSObjectProtocol] = []

    init(session: MobileViewerSession) {
        self.session = session
        super.init(nibName: nil, bundle: nil)
    }

    required init?(coder: NSCoder) {
        fatalError("init(coder:) has not been implemented")
    }

    override var prefersPointerLocked: Bool {
        pointerLocked && session.effectiveCanControl && session.supportsRelativeMouse
    }

    override func viewDidLoad() {
        super.viewDidLoad()
        view.backgroundColor = .black
        view.clipsToBounds = true

        zoomContainer.backgroundColor = .black
        view.addSubview(zoomContainer)

        videoView.attach(mailbox: session.mailbox)
        zoomContainer.addSubview(videoView)

        setupFallbackCursor()
        cursorImageView.contentMode = .scaleToFill
        cursorImageView.isUserInteractionEnabled = false
        zoomContainer.addSubview(cursorImageView)

        configureHiddenKeyboardField()
        configureGestureRecognizers()
        configureHardwarePeripherals()
    }

    override func viewDidLayoutSubviews() {
        super.viewDidLayoutSubviews()
        layoutVideoAspectFit()
        updateCursorOverlayPosition()
    }

    deinit {
        for obs in gcObservers {
            NotificationCenter.default.removeObserver(obs)
        }
        videoView.detach()
    }

    func syncSessionState() {
        layoutVideoAspectFit()
        updateCursorOverlayImage()
        updateCursorOverlayPosition()
        setNeedsUpdateOfPrefersPointerLocked()
    }

    func setKeyboardPresented(_ wantVisible: Bool) {
        if wantVisible && !hiddenInput.isFirstResponder {
            hiddenInput.becomeFirstResponder()
        } else if !wantVisible && hiddenInput.isFirstResponder {
            hiddenInput.resignFirstResponder()
        }
    }

    func resetZoom() {
        currentZoomScale = 1.0
        panOffset = .zero
        applyZoomTransform(animated: true)
        onZoomChanged?(1.0)
    }

    // MARK: - Aspect-Fit Video + Local Cursor Overlay

    private func videoContentRect() -> CGRect {
        let bounds = view.bounds
        guard bounds.width > 1, bounds.height > 1 else { return bounds }
        let vw = CGFloat(max(2, session.videoWidth))
        let vh = CGFloat(max(2, session.videoHeight))
        let scale = min(bounds.width / vw, bounds.height / vh)
        let targetW = vw * scale
        let targetH = vh * scale
        return CGRect(
            x: (bounds.width - targetW) * 0.5,
            y: (bounds.height - targetH) * 0.5,
            width: targetW,
            height: targetH
        )
    }

    private func layoutVideoAspectFit() {
        zoomContainer.bounds = view.bounds
        zoomContainer.center = CGPoint(x: view.bounds.midX, y: view.bounds.midY)
        videoView.frame = videoContentRect()
        applyZoomTransform(animated: false)
    }

    private func applyZoomTransform(animated: Bool) {
        let maxPanX = max(0, (view.bounds.width * (currentZoomScale - 1)) * 0.5)
        let maxPanY = max(0, (view.bounds.height * (currentZoomScale - 1)) * 0.5)
        panOffset.x = min(maxPanX, max(-maxPanX, panOffset.x))
        panOffset.y = min(maxPanY, max(-maxPanY, panOffset.y))

        let transform = CGAffineTransform(translationX: panOffset.x, y: panOffset.y)
            .scaledBy(x: currentZoomScale, y: currentZoomScale)
        if animated {
            UIView.animate(withDuration: 0.18) {
                self.zoomContainer.transform = transform
            }
        } else {
            zoomContainer.transform = transform
        }
    }

    private func setupFallbackCursor() {
        let path = UIBezierPath()
        path.move(to: CGPoint(x: 0, y: 0))
        path.addLine(to: CGPoint(x: 0, y: 18))
        path.addLine(to: CGPoint(x: 4.8, y: 14.2))
        path.addLine(to: CGPoint(x: 8.2, y: 21.0))
        path.addLine(to: CGPoint(x: 10.6, y: 19.8))
        path.addLine(to: CGPoint(x: 7.2, y: 13.0))
        path.addLine(to: CGPoint(x: 13.0, y: 13.0))
        path.close()
        fallbackCursorLayer.path = path.cgPath
        fallbackCursorLayer.fillColor = UIColor.white.cgColor
        fallbackCursorLayer.strokeColor = UIColor.black.cgColor
        fallbackCursorLayer.lineWidth = 1.2
        cursorImageView.layer.addSublayer(fallbackCursorLayer)
    }

    private func updateCursorOverlayImage() {
        if let img = session.cursorImage {
            if img.png.count != lastCursorPngCount {
                lastCursorPngCount = img.png.count
                cursorImageView.image = UIImage(data: img.png)
            }
            fallbackCursorLayer.isHidden = cursorImageView.image != nil
        } else {
            lastCursorPngCount = -1
            cursorImageView.image = nil
            fallbackCursorLayer.isHidden = false
        }
    }

    private func updateCursorOverlayPosition() {
        let shouldShow = session.effectiveCanControl && (session.touchMode == .trackpad || session.cursorEnabled)
        cursorImageView.isHidden = !shouldShow
        guard shouldShow else { return }

        let rect = videoView.frame
        guard rect.width > 1, rect.height > 1 else { return }
        let remoteScaleX = rect.width / CGFloat(max(320, session.videoWidth))
        let remoteScaleY = rect.height / CGFloat(max(240, session.videoHeight))
        let cursorScale = max(0.65, min(2.0, min(remoteScaleX, remoteScaleY)))

        let px = rect.minX + CGFloat(session.localCursorX) * rect.width
        let py = rect.minY + CGFloat(session.localCursorY) * rect.height

        if let img = session.cursorImage, cursorImageView.image != nil {
            let w = CGFloat(img.logicalWidth) * cursorScale
            let h = CGFloat(img.logicalHeight) * cursorScale
            let hx = CGFloat(img.hotSpotX) * cursorScale
            let hy = CGFloat(img.hotSpotY) * cursorScale
            cursorImageView.frame = CGRect(x: px - hx, y: py - hy, width: w, height: h)
        } else {
            cursorImageView.frame = CGRect(x: px, y: py, width: 16, height: 24)
        }
    }

    private func normalizedPoint(for locationInView: CGPoint) -> (Double, Double) {
        let localInContainer = zoomContainer.convert(locationInView, from: view)
        let rect = videoView.frame
        guard rect.width > 1, rect.height > 1 else { return (0.5, 0.5) }
        let nx = Double((localInContainer.x - rect.minX) / rect.width)
        let ny = Double((localInContainer.y - rect.minY) / rect.height)
        return (min(1.0, max(0.0, nx)), min(1.0, max(0.0, ny)))
    }

    // MARK: - Multi-Touch Gestures

    private func configureGestureRecognizers() {
        let singleTap = UITapGestureRecognizer(target: self, action: #selector(handleSingleTap(_:)))
        singleTap.numberOfTouchesRequired = 1
        singleTap.numberOfTapsRequired = 1

        let doubleTap = UITapGestureRecognizer(target: self, action: #selector(handleDoubleTap(_:)))
        doubleTap.numberOfTouchesRequired = 1
        doubleTap.numberOfTapsRequired = 2

        let twoFingerTap = UITapGestureRecognizer(target: self, action: #selector(handleTwoFingerTap(_:)))
        twoFingerTap.numberOfTouchesRequired = 2
        twoFingerTap.numberOfTapsRequired = 1

        let oneFingerPan = UIPanGestureRecognizer(target: self, action: #selector(handleOneFingerPan(_:)))
        oneFingerPan.minimumNumberOfTouches = 1
        oneFingerPan.maximumNumberOfTouches = 1

        let twoFingerPan = UIPanGestureRecognizer(target: self, action: #selector(handleTwoFingerPan(_:)))
        twoFingerPan.minimumNumberOfTouches = 2
        twoFingerPan.maximumNumberOfTouches = 2
        twoFingerPan.delegate = self

        let pinch = UIPinchGestureRecognizer(target: self, action: #selector(handlePinch(_:)))
        pinch.delegate = self

        let longPress = UILongPressGestureRecognizer(target: self, action: #selector(handleLongPress(_:)))
        longPress.minimumPressDuration = 0.36

        view.addGestureRecognizer(singleTap)
        view.addGestureRecognizer(doubleTap)
        view.addGestureRecognizer(twoFingerTap)
        view.addGestureRecognizer(oneFingerPan)
        view.addGestureRecognizer(twoFingerPan)
        view.addGestureRecognizer(pinch)
        view.addGestureRecognizer(longPress)
    }

    func gestureRecognizer(
        _ gestureRecognizer: UIGestureRecognizer,
        shouldRecognizeSimultaneouslyWith otherGestureRecognizer: UIGestureRecognizer
    ) -> Bool {
        if (gestureRecognizer is UIPinchGestureRecognizer && otherGestureRecognizer is UIPanGestureRecognizer)
            || (gestureRecognizer is UIPanGestureRecognizer && otherGestureRecognizer is UIPinchGestureRecognizer) {
            return true
        }
        return false
    }

    @objc private func handleSingleTap(_ gr: UITapGestureRecognizer) {
        guard gr.state == .ended else { return }
        if session.supportsRelativeMouse && GCMouse.current != nil && !pointerLocked {
            pointerLocked = true
            setNeedsUpdateOfPrefersPointerLocked()
        }
        switch session.touchMode {
        case .trackpad:
            session.click(button: 0, clicks: 1)
        case .directTouch:
            let (nx, ny) = normalizedPoint(for: gr.location(in: view))
            session.click(button: 0, clicks: 1, normX: nx, normY: ny)
        }
        updateCursorOverlayPosition()
    }

    @objc private func handleDoubleTap(_ gr: UITapGestureRecognizer) {
        guard gr.state == .ended else { return }
        switch session.touchMode {
        case .trackpad:
            session.click(button: 0, clicks: 2)
        case .directTouch:
            let (nx, ny) = normalizedPoint(for: gr.location(in: view))
            session.click(button: 0, clicks: 2, normX: nx, normY: ny)
        }
        updateCursorOverlayPosition()
    }

    @objc private func handleTwoFingerTap(_ gr: UITapGestureRecognizer) {
        guard gr.state == .ended else { return }
        UIImpactFeedbackGenerator(style: .light).impactOccurred()
        switch session.touchMode {
        case .trackpad:
            session.click(button: 1, clicks: 1)
        case .directTouch:
            let (nx, ny) = normalizedPoint(for: gr.location(in: view))
            session.click(button: 1, clicks: 1, normX: nx, normY: ny)
        }
        updateCursorOverlayPosition()
    }

    @objc private func handleOneFingerPan(_ gr: UIPanGestureRecognizer) {
        let loc = gr.location(in: view)
        let now = CACurrentMediaTime()
        switch gr.state {
        case .began:
            lastPanPoint = loc
            lastPanTimestamp = now
            if session.touchMode == .directTouch {
                let (nx, ny) = normalizedPoint(for: loc)
                session.setMouseDown(true, button: 0, normX: nx, normY: ny)
            }
        case .changed:
            let dt = max(0.004, now - lastPanTimestamp)
            let dx = Double(loc.x - lastPanPoint.x) / Double(currentZoomScale)
            let dy = Double(loc.y - lastPanPoint.y) / Double(currentZoomScale)
            lastPanPoint = loc
            lastPanTimestamp = now

            if session.touchMode == .trackpad {
                session.moveTrackpad(dxPoints: dx, dyPoints: dy, dtSeconds: dt, dragging: isLongPressDragging)
            } else {
                let (nx, ny) = normalizedPoint(for: loc)
                session.moveDirectTouch(normX: nx, normY: ny, dragging: true)
            }
            updateCursorOverlayPosition()
        case .ended, .cancelled, .failed:
            if session.touchMode == .directTouch {
                let (nx, ny) = normalizedPoint(for: loc)
                session.setMouseDown(false, button: 0, normX: nx, normY: ny)
            }
        default:
            break
        }
    }

    @objc private func handleLongPress(_ gr: UILongPressGestureRecognizer) {
        let loc = gr.location(in: view)
        switch gr.state {
        case .began:
            UIImpactFeedbackGenerator(style: .medium).impactOccurred()
            lastPanPoint = loc
            lastPanTimestamp = CACurrentMediaTime()
            if session.touchMode == .trackpad {
                isLongPressDragging = true
                session.setMouseDown(true, button: 0)
            } else {
                let (nx, ny) = normalizedPoint(for: loc)
                session.click(button: 1, clicks: 1, normX: nx, normY: ny)
            }
        case .changed:
            guard session.touchMode == .trackpad && isLongPressDragging else { return }
            let now = CACurrentMediaTime()
            let dt = max(0.004, now - lastPanTimestamp)
            let dx = Double(loc.x - lastPanPoint.x) / Double(currentZoomScale)
            let dy = Double(loc.y - lastPanPoint.y) / Double(currentZoomScale)
            lastPanPoint = loc
            lastPanTimestamp = now
            session.moveTrackpad(dxPoints: dx, dyPoints: dy, dtSeconds: dt, dragging: true)
            updateCursorOverlayPosition()
        case .ended, .cancelled, .failed:
            if isLongPressDragging {
                isLongPressDragging = false
                session.setMouseDown(false, button: 0)
            }
        default:
            break
        }
    }

    @objc private func handleTwoFingerPan(_ gr: UIPanGestureRecognizer) {
        let translation = gr.translation(in: view)
        if currentZoomScale > 1.05 && session.touchMode == .directTouch {
            // Pan local zoomed canvas when zoomed in Direct Touch mode.
            if gr.state == .began {
                lastScrollTranslation = translation
            } else if gr.state == .changed {
                panOffset.x += translation.x - lastScrollTranslation.x
                panOffset.y += translation.y - lastScrollTranslation.y
                lastScrollTranslation = translation
                applyZoomTransform(animated: false)
            }
            return
        }

        // Phased remote two-finger trackpad scroll.
        switch gr.state {
        case .began:
            lastScrollTranslation = translation
            session.sendScroll(deltaX: 0, deltaY: 0, phase: .began)
        case .changed:
            let dx = Double(translation.x - lastScrollTranslation.x) * 1.6
            let dy = Double(translation.y - lastScrollTranslation.y) * 1.6
            lastScrollTranslation = translation
            session.sendScroll(deltaX: dx, deltaY: dy, phase: .changed)
        case .ended:
            session.sendScroll(deltaX: 0, deltaY: 0, phase: .ended)
        case .cancelled, .failed:
            session.sendScroll(deltaX: 0, deltaY: 0, phase: .cancelled)
        default:
            break
        }
    }

    @objc private func handlePinch(_ gr: UIPinchGestureRecognizer) {
        switch gr.state {
        case .began:
            pinchBaseScale = currentZoomScale
        case .changed:
            let next = min(5.0, max(1.0, pinchBaseScale * gr.scale))
            currentZoomScale = next
            if next <= 1.01 {
                panOffset = .zero
            }
            applyZoomTransform(animated: false)
            onZoomChanged?(currentZoomScale)
        default:
            break
        }
    }

    // MARK: - Hidden Soft Keyboard Input (CJK Marked-Text Safe)

    private func configureHiddenKeyboardField() {
        hiddenInput.frame = CGRect(x: -200, y: -200, width: 40, height: 30)
        hiddenInput.autocorrectionType = .no
        hiddenInput.autocapitalizationType = .none
        hiddenInput.spellCheckingType = .no
        hiddenInput.smartQuotesType = .no
        hiddenInput.smartDashesType = .no
        hiddenInput.returnKeyType = .default
        hiddenInput.text = Self.sentinel
        hiddenInput.delegate = self
        hiddenInput.onDeleteBackwardWhenEmpty = { [weak self] in
            self?.session.sendPhysicalKey(keyCode: 0x33, down: true)
            self?.session.sendPhysicalKey(keyCode: 0x33, down: false)
        }
        hiddenInput.addTarget(self, action: #selector(hiddenTextDidChange), for: .editingChanged)
        view.addSubview(hiddenInput)

        let showObs = NotificationCenter.default.addObserver(
            forName: UIResponder.keyboardWillShowNotification,
            object: nil,
            queue: .main
        ) { [weak self] _ in
            self?.onKeyboardVisibilityChanged?(true)
        }
        let hideObs = NotificationCenter.default.addObserver(
            forName: UIResponder.keyboardWillHideNotification,
            object: nil,
            queue: .main
        ) { [weak self] _ in
            self?.onKeyboardVisibilityChanged?(false)
        }
        gcObservers.append(contentsOf: [showObs, hideObs])
    }

    @objc private func hiddenTextDidChange() {
        // Wait while IME (e.g. Pinyin / Kana) is actively composing marked text.
        if hiddenInput.markedTextRange != nil {
            return
        }
        let raw = hiddenInput.text ?? ""
        if raw.isEmpty {
            // User pressed Backspace and consumed the sentinel.
            session.sendPhysicalKey(keyCode: 0x33, down: true)
            session.sendPhysicalKey(keyCode: 0x33, down: false)
            hiddenInput.text = Self.sentinel
            return
        }
        let committed = raw.replacingOccurrences(of: Self.sentinel, with: "")
        guard !committed.isEmpty else { return }
        hiddenInput.text = Self.sentinel
        session.sendCommittedText(committed)
    }

    func textFieldShouldReturn(_ textField: UITextField) -> Bool {
        if textField.markedTextRange == nil {
            session.sendPhysicalKey(keyCode: 0x24, down: true)
            session.sendPhysicalKey(keyCode: 0x24, down: false)
        }
        return false
    }

    // MARK: - iPadOS Hardware Keyboard & Mouse (GCKeyboard + GCMouse)

    private func configureHardwarePeripherals() {
        if let keyboard = GCKeyboard.coalesced {
            bindHardwareKeyboard(keyboard)
        }
        for mouse in GCMouse.mice() {
            bindHardwareMouse(mouse)
        }

        let kbObs = NotificationCenter.default.addObserver(
            forName: .GCKeyboardDidConnect,
            object: nil,
            queue: .main
        ) { [weak self] note in
            if let kb = note.object as? GCKeyboard {
                self?.bindHardwareKeyboard(kb)
            }
        }
        let mouseObs = NotificationCenter.default.addObserver(
            forName: .GCMouseDidConnect,
            object: nil,
            queue: .main
        ) { [weak self] note in
            if let mouse = note.object as? GCMouse {
                self?.bindHardwareMouse(mouse)
            }
        }
        gcObservers.append(contentsOf: [kbObs, mouseObs])
    }

    private func bindHardwareKeyboard(_ keyboard: GCKeyboard) {
        keyboard.keyboardInput?.keyChangedHandler = { [weak self] _, _, keyCode, pressed in
            guard let macCode = MobileKeyMap.macKeyCode(for: keyCode) else { return }
            Task { @MainActor [weak self] in
                guard let self else { return }
                if keyCode == .escape && pressed && self.pointerLocked {
                    self.pointerLocked = false
                    self.setNeedsUpdateOfPrefersPointerLocked()
                }
                self.session.sendPhysicalKey(keyCode: macCode, down: pressed)
            }
        }
    }

    private func bindHardwareMouse(_ mouse: GCMouse) {
        guard let input = mouse.mouseInput else { return }
        var primaryDown = false
        input.mouseMovedHandler = { [weak self] _, dx, dy in
            Task { @MainActor [weak self] in
                guard let self else { return }
                // GCMouse Y-axis is positive upward; remote screen Y is positive downward.
                self.session.sendRelativeMouseDelta(dx: Double(dx), dy: Double(-dy), dragging: primaryDown)
                self.updateCursorOverlayPosition()
            }
        }
        input.leftButton.pressedChangedHandler = { [weak self] _, _, pressed in
            primaryDown = pressed
            Task { @MainActor [weak self] in
                self?.session.setMouseDown(pressed, button: 0)
            }
        }
        input.rightButton?.pressedChangedHandler = { [weak self] _, _, pressed in
            Task { @MainActor [weak self] in
                self?.session.setMouseDown(pressed, button: 1)
            }
        }
        input.middleButton?.pressedChangedHandler = { [weak self] _, _, pressed in
            Task { @MainActor [weak self] in
                self?.session.setMouseDown(pressed, button: 2)
            }
        }
        input.scroll.valueChangedHandler = { [weak self] _, scrollX, scrollY in
            Task { @MainActor [weak self] in
                self?.session.sendScroll(deltaX: Double(scrollX * 18), deltaY: Double(scrollY * 18))
            }
        }
    }
}

private final class BackspaceAwareTextField: UITextField {
    var onDeleteBackwardWhenEmpty: (() -> Void)?

    override func deleteBackward() {
        let current = text ?? ""
        if markedTextRange == nil && current.isEmpty {
            onDeleteBackwardWhenEmpty?()
        }
        super.deleteBackward()
    }
}

/// Floating sticky-modifier & special-key accessory bar for mobile touch sessions.
struct MobileKeyboardAccessoryBar: View {
    @ObservedObject var session: MobileViewerSession
    @Binding var keyboardPresented: Bool
    @Binding var zoomScale: CGFloat
    let onOpenPasswordSheet: () -> Void

    var body: some View {
        VStack(spacing: 6) {
            HStack(spacing: 8) {
                Button {
                    session.touchMode = session.touchMode == .trackpad ? .directTouch : .trackpad
                } label: {
                    Label(session.touchMode.label, systemImage: session.touchMode == .trackpad ? "rectangle.and.hand.point.up.left" : "hand.tap")
                        .font(.caption.weight(.semibold))
                }
                .buttonStyle(.bordered)
                .tint(.white)

                if zoomScale > 1.02 {
                    Button(String(format: "%.1f× 重置", zoomScale)) {
                        zoomScale = 1.0
                    }
                    .font(.caption.weight(.semibold))
                    .buttonStyle(.bordered)
                    .tint(.yellow)
                }

                Button {
                    session.viewOnly.toggle()
                } label: {
                    Image(systemName: session.viewOnly ? "lock.fill" : "hand.point.up.left.fill")
                        .font(.caption)
                }
                .buttonStyle(.bordered)
                .tint(session.viewOnly ? .orange : .white)

                if session.supportsInputActions {
                    Button("中/英") {
                        session.sendInputAction(.switchInputSource)
                    }
                    .font(.caption.weight(.medium))
                    .buttonStyle(.bordered)
                    .tint(.white)
                }

                Button {
                    onOpenPasswordSheet()
                } label: {
                    Image(systemName: "key.horizontal.fill")
                        .font(.caption)
                }
                .buttonStyle(.bordered)
                .tint(.white)

                Spacer(minLength: 4)

                Button {
                    keyboardPresented.toggle()
                } label: {
                    Image(systemName: keyboardPresented ? "keyboard.chevron.compact.down" : "keyboard")
                        .font(.subheadline.weight(.semibold))
                }
                .buttonStyle(.borderedProminent)
                .tint(.blue)
            }

            ScrollView(.horizontal, showsIndicators: false) {
                HStack(spacing: 6) {
                    modifierPill("⌘", state: $session.stickyModifiers.command)
                    modifierPill("⌃", state: $session.stickyModifiers.control)
                    modifierPill("⌥", state: $session.stickyModifiers.option)
                    modifierPill("⇧", state: $session.stickyModifiers.shift)

                    Divider()
                        .frame(height: 20)
                        .overlay(.white.opacity(0.25))

                    ForEach(MobileKeyMap.primaryQuickKeys) { key in
                        Button(key.title) {
                            UIImpactFeedbackGenerator(style: .rigid).impactOccurred()
                            session.tapQuickKey(key)
                        }
                        .font(.system(.caption, design: .monospaced).weight(.semibold))
                        .padding(.horizontal, 9)
                        .padding(.vertical, 6)
                        .background(.white.opacity(0.14), in: RoundedRectangle(cornerRadius: 7))
                        .foregroundStyle(.white)
                    }
                }
            }
        }
        .padding(.horizontal, 10)
        .padding(.vertical, 8)
        .background(.ultraThinMaterial, in: RoundedRectangle(cornerRadius: 16, style: .continuous))
    }

    private func modifierPill(_ symbol: String, state: Binding<StickyModifierState>) -> some View {
        Button {
            UIImpactFeedbackGenerator(style: .light).impactOccurred()
            state.wrappedValue.cycle()
        } label: {
            HStack(spacing: 2) {
                Text(symbol)
                if state.wrappedValue == .locked {
                    Image(systemName: "pin.fill")
                        .font(.system(size: 8))
                }
            }
            .font(.system(.caption, design: .monospaced).weight(.bold))
            .padding(.horizontal, 10)
            .padding(.vertical, 6)
            .background(
                state.wrappedValue == .off
                    ? Color.white.opacity(0.14)
                    : (state.wrappedValue == .locked ? Color.orange : Color.blue),
                in: RoundedRectangle(cornerRadius: 7)
            )
            .foregroundStyle(.white)
        }
        .buttonStyle(.plain)
    }
}

/// Types a password directly as simulated keystrokes on the remote host without touching either clipboard.
struct MobileSecurePasswordSheet: View {
    @ObservedObject var session: MobileViewerSession
    @Environment(\.dismiss) private var dismiss
    @State private var password = ""
    @State private var submitReturn = true
    @State private var errorMessage: String?

    var body: some View {
        NavigationStack {
            Form {
                Section("模拟键入密码（不写入剪贴板）") {
                    SecureField("输入要发送到远端焦点输入框的内容", text: $password)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                    Toggle("输入完成后自动按下回车（Return）", isOn: $submitReturn)
                }
                if let errorMessage {
                    Section {
                        Text(errorMessage)
                            .foregroundStyle(.red)
                            .font(.footnote)
                    }
                }
            }
            .navigationTitle("安全键入")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("取消") { dismiss() }
                }
                ToolbarItem(placement: .confirmationAction) {
                    Button("立即键入") {
                        do {
                            try session.sendSecurePassword(password, submitReturn: submitReturn)
                            password = ""
                            dismiss()
                        } catch {
                            errorMessage = error.localizedDescription
                        }
                    }
                    .disabled(password.isEmpty)
                }
            }
        }
        .presentationDetents([.medium])
    }
}
#endif
