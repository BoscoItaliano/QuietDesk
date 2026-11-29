#if os(iOS)
import GameController
import QuietDeskCore
import SwiftUI
import UIKit
import UIKit.UIGestureRecognizerSubclass

/// Combined UIViewController hosting the aspect-fit hardware video layer, local instant cursor overlay,
/// zoom/pan viewport (1x..5x), dual touch gesture recognizers, CJK-aware soft keyboard proxy,
/// and iPadOS GCKeyboard / GCMouse / UIPointerLockState peripherals.
struct MobileInteractiveStageRepresentable: UIViewControllerRepresentable {
    @ObservedObject var session: MobileViewerSession
    let virtualMouseExpanded: Bool
    @Binding var keyboardPresented: Bool
    @Binding var zoomScale: CGFloat
    @Binding var landscape: Bool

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
        vc.onOrientationChanged = { isLandscape in
            DispatchQueue.main.async {
                if landscape != isLandscape {
                    landscape = isLandscape
                }
            }
        }
        return vc
    }

    func updateUIViewController(_ vc: MobileStageViewController, context: Context) {
        vc.syncSessionState(virtualMouseExpanded: virtualMouseExpanded)
        vc.setKeyboardPresented(keyboardPresented)
        if zoomScale == 1.0 && vc.currentZoomScale > 1.01 {
            vc.resetZoom()
        }
    }
}

final class MobileStageViewController: UIViewController, UITextFieldDelegate {
    private static let sentinel = "\u{200B}"

    private enum TwoFingerRoute {
        case zoom, viewportPan, remoteScroll
    }

    let session: MobileViewerSession
    var onZoomChanged: ((CGFloat) -> Void)?
    var onKeyboardVisibilityChanged: ((Bool) -> Void)?
    var onOrientationChanged: ((Bool) -> Void)?

    private let zoomContainer = UIView()
    private let videoView = MobileSampleBufferUIView()
    private let cursorImageView = UIImageView()
    private let fallbackCursorLayer = CAShapeLayer()
    private let hiddenInput = BackspaceAwareTextField()
    private let draggingLabel = UILabel()

    private(set) var currentZoomScale: CGFloat = 1.0
    private var panOffset: CGPoint = .zero
    private var pinchBaseScale: CGFloat = 1.0
    private var pinchAnchor = CGPoint.zero
    private var twoFingerRoute: TwoFingerRoute?
    private var lastPanPoint: CGPoint = .zero
    private var lastPanTimestamp: TimeInterval = 0
    private var lastTwoFingerMidpoint: CGPoint = .zero
    private var oneFingerPanMode: MobileTouchMode?
    private var longPressMode: MobileTouchMode?
    private var previousTouchMode: MobileTouchMode?
    private var previousLandscape: Bool?
    private var lastTap: (position: CGPoint, time: TimeInterval, count: Int)?
    private var virtualMouseExpanded = false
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
        view.backgroundColor = MobilePalette.sessionBackground
        view.clipsToBounds = true
        view.isMultipleTouchEnabled = true

        zoomContainer.backgroundColor = MobilePalette.sessionBackground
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
        configureDraggingLabel()
    }

    override func viewDidLayoutSubviews() {
        super.viewDidLayoutSubviews()
        layoutVideoAspectFit()
        updateCursorOverlayPosition()
        reportOrientation()
    }

    override func viewDidAppear(_ animated: Bool) {
        super.viewDidAppear(animated)
        reportOrientation()
    }

    override func viewWillDisappear(_ animated: Bool) {
        super.viewWillDisappear(animated)
        finishTwoFingerGesture(cancelled: true)
        if oneFingerPanMode == .directTouch || longPressMode != nil {
            session.setMouseDown(false, button: 0)
        }
        oneFingerPanMode = nil
        longPressMode = nil
        draggingLabel.isHidden = true
        lastTap = nil
    }

    deinit {
        for obs in gcObservers {
            NotificationCenter.default.removeObserver(obs)
        }
        videoView.detach()
    }

    func syncSessionState(virtualMouseExpanded: Bool) {
        self.virtualMouseExpanded = virtualMouseExpanded
        if previousTouchMode != session.touchMode || (!session.effectiveCanControl && twoFingerRoute == .remoteScroll) {
            finishTwoFingerGesture(cancelled: true)
        }
        if previousTouchMode != session.touchMode || !session.effectiveCanControl {
            oneFingerPanMode = nil
            longPressMode = nil
            draggingLabel.isHidden = true
            lastTap = nil
        }
        previousTouchMode = session.touchMode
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
        let content = videoView.frame
        let maxPanX = max(0, (content.width * currentZoomScale - view.bounds.width) * 0.5)
        let maxPanY = max(0, (content.height * currentZoomScale - view.bounds.height) * 0.5)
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
        let showsDirectCursor = session.cursorEnabled && (virtualMouseExpanded || GCMouse.current != nil)
        let shouldShow = session.effectiveCanControl && (session.touchMode == .trackpad || showsDirectCursor)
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

    private func normalizedPoint(for locationInView: CGPoint, clamp: Bool = false) -> (Double, Double)? {
        let localInContainer = zoomContainer.convert(locationInView, from: view)
        let rect = videoView.frame
        guard rect.width > 1, rect.height > 1 else { return nil }
        let nx = Double((localInContainer.x - rect.minX) / rect.width)
        let ny = Double((localInContainer.y - rect.minY) / rect.height)
        guard clamp || ((0...1).contains(nx) && (0...1).contains(ny)) else { return nil }
        return (min(1.0, max(0.0, nx)), min(1.0, max(0.0, ny)))
    }

    private func reportOrientation() {
        guard let orientation = view.window?.windowScene?.effectiveGeometry.interfaceOrientation,
              orientation != .unknown else { return }
        let landscape = orientation.isLandscape
        guard landscape != previousLandscape else { return }
        previousLandscape = landscape
        onOrientationChanged?(landscape)
    }

    private func configureDraggingLabel() {
        draggingLabel.text = "  拖动  "
        draggingLabel.font = .preferredFont(forTextStyle: .caption1)
        draggingLabel.textColor = .white
        draggingLabel.backgroundColor = UIColor.black.withAlphaComponent(0.75)
        draggingLabel.layer.cornerRadius = 6
        draggingLabel.clipsToBounds = true
        draggingLabel.isHidden = true
        draggingLabel.translatesAutoresizingMaskIntoConstraints = false
        view.addSubview(draggingLabel)
        NSLayoutConstraint.activate([
            draggingLabel.leadingAnchor.constraint(equalTo: view.leadingAnchor, constant: 10),
            draggingLabel.topAnchor.constraint(equalTo: view.topAnchor, constant: 10),
            draggingLabel.heightAnchor.constraint(greaterThanOrEqualToConstant: 24)
        ])
    }

    // MARK: - Multi-Touch Gestures

    private func configureGestureRecognizers() {
        let singleTap = UITapGestureRecognizer(target: self, action: #selector(handleSingleTap(_:)))
        singleTap.numberOfTouchesRequired = 1
        singleTap.numberOfTapsRequired = 1

        let twoFingerTap = UITapGestureRecognizer(target: self, action: #selector(handleTwoFingerTap(_:)))
        twoFingerTap.numberOfTouchesRequired = 2
        twoFingerTap.numberOfTapsRequired = 1

        let oneFingerPan = UIPanGestureRecognizer(target: self, action: #selector(handleOneFingerPan(_:)))
        oneFingerPan.minimumNumberOfTouches = 1
        oneFingerPan.maximumNumberOfTouches = 1

        let twoFingerMotion = MobileTwoFingerMotion(target: self, action: #selector(handleTwoFingerMotion(_:)))
        twoFingerTap.require(toFail: twoFingerMotion)

        let longPress = UILongPressGestureRecognizer(target: self, action: #selector(handleLongPress(_:)))
        longPress.minimumPressDuration = 0.36
        longPress.numberOfTouchesRequired = 1

        view.addGestureRecognizer(singleTap)
        view.addGestureRecognizer(twoFingerTap)
        view.addGestureRecognizer(oneFingerPan)
        view.addGestureRecognizer(twoFingerMotion)
        view.addGestureRecognizer(longPress)
    }

    @objc private func handleSingleTap(_ gr: UITapGestureRecognizer) {
        guard gr.state == .ended, session.effectiveCanControl else { return }
        let location = gr.location(in: view)
        if session.supportsRelativeMouse && GCMouse.current != nil && !pointerLocked {
            pointerLocked = true
            setNeedsUpdateOfPrefersPointerLocked()
        }
        switch session.touchMode {
        case .trackpad:
            session.click(button: 0, clicks: tapCount(at: location))
        case .directTouch:
            guard let (nx, ny) = normalizedPoint(for: location) else {
                lastTap = nil
                return
            }
            session.click(button: 0, clicks: tapCount(at: location), normX: nx, normY: ny)
        }
        updateCursorOverlayPosition()
    }

    private func tapCount(at location: CGPoint) -> Int {
        let now = CACurrentMediaTime()
        var count = 1
        if let lastTap, now - lastTap.time <= 0.32 {
            let distance = hypot(location.x - lastTap.position.x, location.y - lastTap.position.y)
            if session.touchMode == .trackpad || distance <= 18 {
                count = min(3, lastTap.count + 1)
            }
        }
        lastTap = (location, now, count)
        return count
    }

    @objc private func handleTwoFingerTap(_ gr: UITapGestureRecognizer) {
        guard gr.state == .ended, session.effectiveCanControl else { return }
        lastTap = nil
        switch session.touchMode {
        case .trackpad:
            session.click(button: 1, clicks: 1)
        case .directTouch:
            guard let (nx, ny) = normalizedPoint(for: gr.location(in: view)) else { return }
            session.click(button: 1, clicks: 1, normX: nx, normY: ny)
        }
        UIImpactFeedbackGenerator(style: .light).impactOccurred()
        updateCursorOverlayPosition()
    }

    @objc private func handleOneFingerPan(_ gr: UIPanGestureRecognizer) {
        let loc = gr.location(in: view)
        let now = CACurrentMediaTime()
        switch gr.state {
        case .began:
            guard session.effectiveCanControl else { return }
            lastTap = nil
            lastPanPoint = loc
            lastPanTimestamp = now
            if session.touchMode == .directTouch {
                let translation = gr.translation(in: view)
                let start = CGPoint(x: loc.x - translation.x, y: loc.y - translation.y)
                guard let (nx, ny) = normalizedPoint(for: start) else { return }
                session.setMouseDown(true, button: 0, normX: nx, normY: ny)
            }
            oneFingerPanMode = session.touchMode
        case .changed:
            guard let oneFingerPanMode else { return }
            let dt = max(0.004, now - lastPanTimestamp)
            let dx = Double(loc.x - lastPanPoint.x) / Double(currentZoomScale)
            let dy = Double(loc.y - lastPanPoint.y) / Double(currentZoomScale)
            lastPanPoint = loc
            lastPanTimestamp = now

            if oneFingerPanMode == .trackpad {
                session.moveTrackpad(dxPoints: dx, dyPoints: dy, dtSeconds: dt, dragging: false)
            } else if let (nx, ny) = normalizedPoint(for: loc, clamp: true) {
                session.moveDirectTouch(normX: nx, normY: ny, dragging: true)
            }
            updateCursorOverlayPosition()
        case .ended, .cancelled, .failed:
            if oneFingerPanMode == .directTouch {
                session.setMouseDown(false, button: 0)
            }
            oneFingerPanMode = nil
        default:
            break
        }
    }

    @objc private func handleLongPress(_ gr: UILongPressGestureRecognizer) {
        let loc = gr.location(in: view)
        switch gr.state {
        case .began:
            guard session.effectiveCanControl else { return }
            lastTap = nil
            lastPanPoint = loc
            lastPanTimestamp = CACurrentMediaTime()
            switch session.touchMode {
            case .trackpad:
                session.setMouseDown(true, button: 0)
                draggingLabel.isHidden = false
            case .directTouch:
                guard let (nx, ny) = normalizedPoint(for: loc) else { return }
                session.setMouseDown(true, button: 0, normX: nx, normY: ny)
            }
            longPressMode = session.touchMode
            UIImpactFeedbackGenerator(style: .medium).impactOccurred()
        case .changed:
            switch longPressMode {
            case .trackpad:
                let now = CACurrentMediaTime()
                let dt = max(0.004, now - lastPanTimestamp)
                let dx = Double(loc.x - lastPanPoint.x) / Double(currentZoomScale)
                let dy = Double(loc.y - lastPanPoint.y) / Double(currentZoomScale)
                lastPanPoint = loc
                lastPanTimestamp = now
                session.moveTrackpad(dxPoints: dx, dyPoints: dy, dtSeconds: dt, dragging: true)
            case .directTouch:
                guard let (nx, ny) = normalizedPoint(for: loc, clamp: true) else { return }
                session.moveDirectTouch(normX: nx, normY: ny, dragging: true)
            case nil:
                return
            }
            updateCursorOverlayPosition()
        case .ended, .cancelled, .failed:
            if longPressMode != nil {
                longPressMode = nil
                draggingLabel.isHidden = true
                session.setMouseDown(false, button: 0)
            }
        default:
            break
        }
    }

    @objc private func handleTwoFingerMotion(_ gr: MobileTwoFingerMotion) {
        switch gr.state {
        case .began:
            lastTap = nil
            lastTwoFingerMidpoint = gr.initialMidpoint
            switch gr.intent {
            case .zoom:
                twoFingerRoute = .zoom
                pinchBaseScale = currentZoomScale
                pinchAnchor = zoomContainer.convert(gr.initialMidpoint, from: view)
            case .pan:
                if currentZoomScale > 1.05 && (session.touchMode == .directTouch || !session.effectiveCanControl) {
                    twoFingerRoute = .viewportPan
                } else if session.effectiveCanControl {
                    twoFingerRoute = .remoteScroll
                    session.sendScroll(deltaX: 0, deltaY: 0, phase: .began)
                }
            case nil:
                break
            }
            updateTwoFingerMotion(gr)
        case .changed:
            updateTwoFingerMotion(gr)
        case .ended, .cancelled, .failed:
            finishTwoFingerGesture(cancelled: gr.state != .ended)
        default:
            break
        }
    }

    private func updateTwoFingerMotion(_ gr: MobileTwoFingerMotion) {
        let dx = gr.midpoint.x - lastTwoFingerMidpoint.x
        let dy = gr.midpoint.y - lastTwoFingerMidpoint.y
        lastTwoFingerMidpoint = gr.midpoint
        switch twoFingerRoute {
        case .zoom:
            let next = min(5.0, max(1.0, pinchBaseScale * gr.scale))
            currentZoomScale = next
            if next <= 1.01 {
                panOffset = .zero
            } else {
                panOffset.x = gr.midpoint.x - view.bounds.midX - (pinchAnchor.x - zoomContainer.bounds.midX) * next
                panOffset.y = gr.midpoint.y - view.bounds.midY - (pinchAnchor.y - zoomContainer.bounds.midY) * next
            }
            applyZoomTransform(animated: false)
            onZoomChanged?(currentZoomScale)
        case .viewportPan:
            panOffset.x += dx
            panOffset.y += dy
            applyZoomTransform(animated: false)
        case .remoteScroll:
            session.sendScroll(deltaX: Double(dx) * 1.6, deltaY: Double(dy) * 1.6, phase: .changed)
        case nil:
            break
        }
    }

    private func finishTwoFingerGesture(cancelled: Bool) {
        let route = twoFingerRoute
        twoFingerRoute = nil
        if route == .remoteScroll {
            session.sendScroll(deltaX: 0, deltaY: 0, phase: cancelled ? .cancelled : .ended)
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
            self?.session.tapKey(0x33)
        }
        hiddenInput.addTarget(self, action: #selector(hiddenTextDidChange), for: .editingChanged)
        view.addSubview(hiddenInput)

        let hideObs = NotificationCenter.default.addObserver(
            forName: UIResponder.keyboardWillHideNotification,
            object: nil,
            queue: .main
        ) { [weak self] _ in
            guard let self, self.hiddenInput.isFirstResponder else { return }
            self.onKeyboardVisibilityChanged?(false)
        }
        gcObservers.append(hideObs)
    }

    @objc private func hiddenTextDidChange() {
        // Wait while IME (e.g. Pinyin / Kana) is actively composing marked text.
        if hiddenInput.markedTextRange != nil {
            return
        }
        let raw = hiddenInput.text ?? ""
        if raw.isEmpty {
            // User pressed Backspace and consumed the sentinel.
            session.tapKey(0x33)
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
            session.tapKey(0x24)
        }
        return false
    }

    func textFieldDidEndEditing(_ textField: UITextField) {
        onKeyboardVisibilityChanged?(false)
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

private final class MobileTwoFingerMotion: UIGestureRecognizer {
    enum Intent { case zoom, pan }

    private var contacts: [UITouch] = []
    private var initialSpan: CGFloat = 0
    private(set) var intent: Intent?
    private(set) var initialMidpoint = CGPoint.zero
    private(set) var midpoint = CGPoint.zero
    private(set) var scale: CGFloat = 1

    override func touchesBegan(_ touches: Set<UITouch>, with event: UIEvent) {
        contacts.append(contentsOf: touches)
        switch contacts.count {
        case 2:
            let positions = fingerPositions()
            initialSpan = max(positions.span, 1)
            initialMidpoint = positions.midpoint
            midpoint = positions.midpoint
        case 3...:
            state = intent == nil ? .failed : .cancelled
        default:
            break
        }
    }

    override func touchesMoved(_ touches: Set<UITouch>, with event: UIEvent) {
        guard contacts.count == 2 else { return }
        let positions = fingerPositions()
        midpoint = positions.midpoint
        scale = positions.span / initialSpan
        if intent == nil {
            let panTravel = hypot(midpoint.x - initialMidpoint.x, midpoint.y - initialMidpoint.y)
            let zoomTravel = abs(positions.span - initialSpan) * 0.5
            guard max(panTravel, zoomTravel) >= 6 else { return }
            // Compare movement of the pair's midpoint with the per-finger change in separation.
            intent = zoomTravel >= panTravel * 0.85 ? .zoom : .pan
            state = .began
        } else {
            state = .changed
        }
    }

    override func touchesEnded(_ touches: Set<UITouch>, with event: UIEvent) {
        state = intent == nil ? .failed : .ended
    }

    override func touchesCancelled(_ touches: Set<UITouch>, with event: UIEvent) {
        state = intent == nil ? .failed : .cancelled
    }

    override func reset() {
        super.reset()
        contacts.removeAll()
        intent = nil
        scale = 1
    }

    private func fingerPositions() -> (midpoint: CGPoint, span: CGFloat) {
        let first = contacts[0].location(in: view)
        let second = contacts[1].location(in: view)
        let center = CGPoint(x: (first.x + second.x) * 0.5, y: (first.y + second.y) * 0.5)
        return (center, hypot(first.x - second.x, first.y - second.y))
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
    let onOpenPasswordSheet: () -> Void

    var body: some View {
        ScrollView(.horizontal, showsIndicators: false) {
            HStack(spacing: 5) {
                modifierPill(session.usesWindowsKeyboard ? "Win" : "⌘",
                             name: session.usesWindowsKeyboard ? "Windows" : "Command",
                             state: $session.stickyModifiers.command)
                modifierPill(session.usesWindowsKeyboard ? "Ctrl" : "⌃",
                             name: "Control", state: $session.stickyModifiers.control)
                modifierPill(session.usesWindowsKeyboard ? "Alt" : "⌥",
                             name: session.usesWindowsKeyboard ? "Alt" : "Option",
                             state: $session.stickyModifiers.option)
                modifierPill("⇧", name: "Shift", state: $session.stickyModifiers.shift)

                if session.supportsInputActions {
                    quickButton("中/英") { session.sendInputAction(.switchInputSource) }
                }

                ForEach(MobileKeyMap.primaryQuickKeys) { key in
                    quickButton(key.title) {
                        UIImpactFeedbackGenerator(style: .rigid).impactOccurred()
                        session.tapQuickKey(key)
                    }
                }

                Button(action: onOpenPasswordSheet) {
                    Image(systemName: "key.horizontal")
                        .font(.caption.weight(.semibold))
                        .frame(width: 44, height: 44)
                        .background(.white.opacity(0.12), in: RoundedRectangle(cornerRadius: 8))
                }
                .buttonStyle(.plain)
                .accessibilityLabel("模拟键入密码")
            }
            .padding(.horizontal, 5)
        }
        .padding(.vertical, 4)
        .background(MobilePalette.sessionSurface, in: RoundedRectangle(cornerRadius: 13))
        .disabled(!session.effectiveCanControl)
    }

    private func quickButton(_ title: String, action: @escaping () -> Void) -> some View {
        Button(title, action: action)
            .font(.system(.caption, design: .monospaced).weight(.semibold))
            .padding(.horizontal, 8)
            .frame(minWidth: 44, minHeight: 44)
            .background(.white.opacity(0.12), in: RoundedRectangle(cornerRadius: 8))
            .buttonStyle(.plain)
    }

    private func modifierPill(_ symbol: String, name: String, state: Binding<StickyModifierState>) -> some View {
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
            .padding(.horizontal, 5)
            .frame(minWidth: 44, minHeight: 44)
            .background(
                state.wrappedValue == .off
                    ? Color.white.opacity(0.14)
                    : (state.wrappedValue == .locked ? Color.orange : Color.blue),
                in: RoundedRectangle(cornerRadius: 7)
            )
            .foregroundStyle(.white)
        }
        .buttonStyle(.plain)
        .accessibilityLabel(Text(name))
        .accessibilityAddTraits(state.wrappedValue.isActive ? .isSelected : [])
    }
}

struct MobileComputerKeyboard: View {
    @ObservedObject var session: MobileViewerSession
    let compact: Bool
    @State private var combinationMode = false
    @State private var functionKeys = false

    private static let characterRows: [[MobileKeyMap.QuickKey]] = [
        "`-=[]\\;',./", "1234567890", "QWERTYUIOP", "ASDFGHJKL", "ZXCVBNM"
    ].map { row in
        row.compactMap { character in
            let letter = Character(String(character).lowercased())
            guard let key = MobileKeyMap.asciiKey(for: letter) else { return nil }
            let title = String(character)
            return MobileKeyMap.QuickKey(title, title, keyCode: key.keyCode)
        }
    }

    private var keyHeight: CGFloat { compact ? 27 : 37 }

    var body: some View {
        VStack(spacing: 3) {
            HStack(spacing: 4) {
                Button {
                    combinationMode.toggle()
                    if !combinationMode { session.stickyModifiers.clearAll() }
                } label: {
                    HStack(spacing: 3) {
                        Image(systemName: combinationMode ? "checkmark.square.fill" : "square")
                        Text("组合键")
                    }
                    .frame(maxWidth: .infinity, minHeight: 34)
                    .font(.caption.weight(.semibold))
                }
                .buttonStyle(.plain)
                .accessibilityAddTraits(combinationMode ? .isSelected : [])
                modifier(session.usesWindowsKeyboard ? "Ctrl" : "Control", code: 59, state: $session.stickyModifiers.control)
                modifier("Shift", code: 56, state: $session.stickyModifiers.shift)
                modifier(session.usesWindowsKeyboard ? "Alt" : "Option", code: 58, state: $session.stickyModifiers.option)
                modifier(session.usesWindowsKeyboard ? "Win" : "⌘",
                         code: session.usesWindowsKeyboard ? 54 : 55, state: $session.stickyModifiers.command)
            }
            if functionKeys {
                let keys = MobileKeyMap.primaryQuickKeys
                ForEach(0..<4) { row in
                    keyRow(Array(keys.dropFirst(row * 7).prefix(7)))
                }
            } else {
                ForEach(Self.characterRows.indices, id: \.self) { row in
                    keyRow(Self.characterRows[row])
                }
            }
            HStack(spacing: 4) {
                keyboardKey(functionKeys ? "字符" : "功能键", minWidth: 49) { functionKeys.toggle() }
                keyboardKey("⌫") { send(0x33) }
                keyboardKey("空格", minWidth: 46) { send(0x31) }
                keyboardKey("回车") { send(0x24) }
            }
        }
        .padding(.horizontal, 5)
        .padding(.bottom, 4)
        .disabled(!session.effectiveCanControl)
        .onDisappear {
            if combinationMode { session.stickyModifiers.clearAll() }
        }
    }

    private func keyRow(_ keys: [MobileKeyMap.QuickKey]) -> some View {
        HStack(spacing: 3) {
            ForEach(keys) { key in
                keyboardKey(key.title) { session.tapQuickKey(key) }
            }
        }
    }

    private func modifier(_ title: String, code: UInt16, state: Binding<StickyModifierState>) -> some View {
        keyboardKey(title, selected: state.wrappedValue.isActive) {
            if combinationMode {
                state.wrappedValue = state.wrappedValue.isActive ? .off : .oneShot
            } else {
                send(code)
            }
        }
    }

    private func keyboardKey(
        _ title: String,
        selected: Bool = false,
        minWidth: CGFloat = 0,
        action: @escaping () -> Void
    ) -> some View {
        Button(action: action) {
            Text(title)
                .lineLimit(1)
                .minimumScaleFactor(0.62)
                .font(.system(.caption, design: .monospaced).weight(.semibold))
                .frame(minWidth: minWidth, maxWidth: .infinity, minHeight: keyHeight)
                .contentShape(Rectangle())
                .background(selected ? Color.blue : .white.opacity(0.13), in: RoundedRectangle(cornerRadius: 6))
        }
        .buttonStyle(.plain)
        .accessibilityAddTraits(selected ? .isSelected : [])
    }

    private func send(_ code: UInt16) {
        session.tapKey(code)
    }
}

struct MobileMouseControls: View {
    let session: MobileViewerSession
    let collapse: (() -> Void)?

    var body: some View {
        HStack(spacing: 4) {
            VStack(spacing: 3) {
                HStack(spacing: 3) {
                    MobileMouseButton(session: session, button: 0, title: "左键", symbol: "l.circle")
                    MobileMouseButton(session: session, button: 1, title: "右键", symbol: "r.circle")
                }
                HStack(spacing: 3) {
                    MobileMouseButton(session: session, button: 2, title: "中键", symbol: "m.circle")
                    if let collapse {
                        Button(action: collapse) {
                            Image(systemName: "xmark")
                                .frame(width: 44, height: 44)
                        }
                        .buttonStyle(.plain)
                        .accessibilityLabel("收起虚拟鼠标")
                    }
                }
            }
            MobileMouseWheel(session: session)
        }
        .padding(4)
        .background(MobilePalette.sessionSurface.opacity(0.86), in: RoundedRectangle(cornerRadius: 13))
    }
}

private struct MobileMouseButton: View {
    let session: MobileViewerSession
    let button: Int
    let title: String
    let symbol: String
    @GestureState private var pressed = false
    @State private var lastTranslation: CGSize?
    @State private var lastTime: TimeInterval = 0

    var body: some View {
        Image(systemName: symbol)
            .font(.system(size: 21))
            .frame(width: 44, height: 44)
            .contentShape(Rectangle())
            .background(.white.opacity(pressed ? 0.21 : 0.09), in: RoundedRectangle(cornerRadius: 8))
            .gesture(DragGesture(minimumDistance: 0, coordinateSpace: .global)
                .updating($pressed) { _, state, _ in state = true }
                .onChanged { drag in
                    let now = drag.time.timeIntervalSinceReferenceDate
                    if let lastTranslation {
                        session.moveTrackpad(
                            dxPoints: Double(drag.translation.width - lastTranslation.width),
                            dyPoints: Double(drag.translation.height - lastTranslation.height),
                            dtSeconds: now - lastTime,
                            dragging: true
                        )
                    } else {
                        session.setMouseDown(true, button: button)
                    }
                    lastTranslation = drag.translation
                    lastTime = now
                }
                .onEnded { _ in release() }
            )
            .onChange(of: pressed) { _, value in
                if !value { release() }
            }
            .onDisappear(perform: release)
            .accessibilityLabel(title)
            .accessibilityAddTraits(.isButton)
            .accessibilityAction { session.click(button: button) }
    }

    private func release() {
        guard lastTranslation != nil else { return }
        lastTranslation = nil
        session.setMouseDown(false, button: button)
    }
}

private struct MobileMouseWheel: View {
    let session: MobileViewerSession
    @GestureState private var scrolling = false
    @State private var lastY: CGFloat?

    var body: some View {
        VStack(spacing: 0) {
            step("chevron.up", label: "向上滚动", delta: 48)
            Image(systemName: "arrow.up.and.down")
                .font(.caption2)
                .frame(width: 44, height: 22)
                .contentShape(Rectangle())
                .gesture(DragGesture(minimumDistance: 1, coordinateSpace: .global)
                    .updating($scrolling) { _, state, _ in state = true }
                    .onChanged { drag in
                        let next = drag.translation.height
                        session.sendScroll(deltaX: 0, deltaY: Double((lastY ?? 0) - next) * 2)
                        lastY = next
                    }
                    .onEnded { _ in lastY = nil }
                )
                .onChange(of: scrolling) { _, active in
                    if !active { lastY = nil }
                }
                .accessibilityHidden(true)
            step("chevron.down", label: "向下滚动", delta: -48)
        }
        .background(.white.opacity(0.09), in: RoundedRectangle(cornerRadius: 8))
    }

    private func step(_ symbol: String, label: String, delta: Double) -> some View {
        Button { session.sendScroll(deltaX: 0, deltaY: delta) } label: {
            Image(systemName: symbol)
                .font(.caption.weight(.semibold))
                .frame(width: 44, height: 30)
                .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityLabel(label)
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
