import Combine
import CoreGraphics
import CoreVideo
import Foundation
import Network
import QuietDeskCore
#if os(iOS)
import UIKit
#endif

/// Full viewer session state machine shared by the iOS/iPadOS SwiftUI app and macOS interop checks.
@MainActor
public final class MobileViewerSession: ObservableObject {
    public enum Phase: Equatable, Sendable {
        case idle
        case connecting(attempt: Int)
        case connected
        case reconnecting(attempt: Int, secondsRemaining: Int, reason: String)
        case ended(reason: String)
    }

    public struct Target: Sendable {
        public let recordID: UUID?
        public let displayTitle: String
        public let host: String
        public let port: UInt16
        public let key: PairingKey
        public let preferredSettings: StreamSettings?
        public let preferredChroma: VideoChromaSubsampling?
        public let udpEnabled: Bool
        public let autoReconnect: Bool
        public let handshakeTimeout: TimeInterval

        public init(
            recordID: UUID? = nil,
            displayTitle: String,
            host: String,
            port: UInt16,
            key: PairingKey,
            preferredSettings: StreamSettings? = nil,
            preferredChroma: VideoChromaSubsampling? = nil,
            udpEnabled: Bool = true,
            autoReconnect: Bool = true,
            handshakeTimeout: TimeInterval = 12
        ) {
            self.recordID = recordID
            self.displayTitle = displayTitle
            self.host = host
            self.port = port
            self.key = key
            self.preferredSettings = preferredSettings
            self.preferredChroma = preferredChroma
            self.udpEnabled = udpEnabled
            self.autoReconnect = autoReconnect
            self.handshakeTimeout = handshakeTimeout
        }
    }

    @Published public private(set) var phase: Phase = .idle
    @Published public private(set) var hostName: String = ""
    @Published public private(set) var canControl: Bool = false
    @Published public private(set) var videoWidth: Int = 1920
    @Published public private(set) var videoHeight: Int = 1080
    @Published public private(set) var appliedSettings: StreamSettings = .automaticLocalDefault
    @Published public private(set) var appliedCodec: VideoCodec = .h264
    @Published public private(set) var mediaPathLabel: String = "直连协商中"
    @Published public private(set) var roundTripMilliseconds: Double?
    @Published public private(set) var decodedFrameCount: Int = 0
    @Published public private(set) var isPaused: Bool = false

    // M-WP3 interactive input, cursor & peripheral state
    @Published public var touchMode: MobileTouchMode = .trackpad
    @Published public var viewOnly: Bool = false {
        didSet {
            if viewOnly {
                releaseAllInputs()
            }
        }
    }
    @Published public var stickyModifiers = MobileStickyModifiers()
    @Published public private(set) var cursorEnabled: Bool = false
    @Published public private(set) var cursorImage: CursorImage?
    @Published public private(set) var localCursorX: Double = 0.5
    @Published public private(set) var localCursorY: Double = 0.5
    @Published public private(set) var supportsTypeText: Bool = false
    @Published public private(set) var supportsRelativeMouse: Bool = false
    @Published public private(set) var supportsTrackpadGestures: Bool = false
    @Published public private(set) var supportsInputActions: Bool = false
    @Published public private(set) var lastInputFeedback: String?
    @Published public private(set) var lastTypeTextResult: TypeTextResult?

    // M-WP4 audio, displays, quality, effects, unlock, desktop actions & on-demand clipboard/files
    @Published public private(set) var supportsRemoteAudio: Bool = false
    @Published public private(set) var remoteAudioEnabled: Bool = false
    @Published public private(set) var remoteAudioPending: Bool = false
    @Published public private(set) var remoteAudioError: String?
    @Published public private(set) var supportsDisplaySwitching: Bool = false
    @Published public private(set) var displays: [RemoteDisplayInfo] = []
    @Published public private(set) var selectedDisplayID: UInt32?
    @Published public private(set) var supportsHEVC: Bool = false
    @Published public private(set) var supportsHEVC444: Bool = false
    @Published public private(set) var appliedChroma: VideoChromaSubsampling = .yuv420
    @Published public private(set) var supportsSessionEffects: Bool = false
    @Published public private(set) var supportsSessionLock: Bool = false
    @Published public private(set) var supportsDisplayDimming: Bool = false
    @Published public private(set) var builtInDisplayDimmable: Bool = false
    @Published public private(set) var sessionEffects = SessionEffectsState()
    @Published public private(set) var supportsSessionUnlock: Bool = false
    @Published public private(set) var remoteScreenLocked: Bool = false
    @Published public private(set) var lastUnlockResult: SessionUnlockResult?
    @Published public private(set) var supportsDesktopActions: Bool = false
    @Published public private(set) var supportsClipboardSync: Bool = false
    @Published public private(set) var remoteClipboardManifest: ClipboardManifest?
    @Published public private(set) var lastReceivedClipboardText: String?
    @Published public private(set) var lastReceivedClipboardPNG: Data?
    @Published public private(set) var pendingFileOffer: ClipboardFileOffer?
    @Published public private(set) var savedFileURLs: [URL] = []
    @Published public private(set) var clipboardStatusMessage: String?

    public let mailbox = LatestMobileFrameMailbox()
    private let store: MobileDeviceStore?
    private let audioPlayer: MobileAudioPlayer
    private let clipboardBaseDirectory: URL?
    private var clipboardCoordinator: MobileClipboardCoordinator?
    private var effectsMemory = SessionEffectsMemory()
    private var pendingAudioRequestID: UUID?
    private var pendingDisplayRequestID: UUID?

    private var target: Target?
    private var attemptGeneration: UInt64 = 0
    private var controlPeer: Peer?
    private var mediaSession: MediaSession?
    private var decoder = VideoDecoder()
    private var tuning: VideoTuningSession?
    private var cursorState = CursorPresentationState()
    private var pendingCursorRequestID: UUID?
    private var cursorRequested = false
    private var hostSupportsIndependentCursor = false
    private var pointerSequence: UInt64 = 0
    private var physicalModifierFlags: UInt64 = 0
    private var isDraggingButton: Int?

    private var backoff = RetryBackoff()
    private var reconnectTask: Task<Void, Never>?
    private var connectedAtUptime: TimeInterval?
    private var hostSupportsPause = false
    private var hostSupportsLiveSettings = false
    private var hostEndedExplicitly = false
    private var hostUpdateRestartStartedAt: TimeInterval?
    private var isBackgrounded = false
    private var deferredReconnectReason: String?

    public init(
        store: MobileDeviceStore? = nil,
        enableHardwareAudioOutput: Bool = true,
        clipboardBaseDirectory: URL? = nil
    ) {
        self.store = store
        self.audioPlayer = MobileAudioPlayer(enableHardwareOutput: enableHardwareAudioOutput)
        self.clipboardBaseDirectory = clipboardBaseDirectory
    }

    public var decodedAudioChunks: Int {
        audioPlayer.decodedChunks
    }

    public var effectiveCanControl: Bool {
        phase == .connected && canControl && !viewOnly && !isPaused
    }

    public func start(_ target: Target) {
        stopInternal(reason: nil, resetTarget: true)
        self.target = target
        self.hostName = target.displayTitle
        self.backoff.reset()
        self.decodedFrameCount = 0
        self.isPaused = false
        self.hostEndedExplicitly = false
        self.hostUpdateRestartStartedAt = nil
        self.deferredReconnectReason = nil
        dialAttempt(attemptNumber: 1)
    }

    public func retryNow() {
        guard target != nil else { return }
        reconnectTask?.cancel()
        reconnectTask = nil
        deferredReconnectReason = nil
        dialAttempt(attemptNumber: max(1, backoff.attempt))
    }

    public func disconnect() {
        stopInternal(reason: "已断开连接", resetTarget: true)
    }

    public func releaseAllInputs() {
        stickyModifiers.clearAll()
        physicalModifierFlags = 0
        isDraggingButton = nil
        controlPeer?.send(Message(.releaseInput))
    }

    // MARK: - Pointer & Gesture Input (M-WP3)

    public func moveTrackpad(dxPoints: Double, dyPoints: Double, dtSeconds: Double, dragging: Bool) {
        guard effectiveCanControl else { return }
        let delta = MobileInputMapDelta(dxPoints: dxPoints, dyPoints: dyPoints, dtSeconds: dtSeconds)
        localCursorX = min(1.0, max(0.0, localCursorX + delta.normDX))
        localCursorY = min(1.0, max(0.0, localCursorY + delta.normDY))

        var input = RemoteInput(kind: dragging ? .drag : .move)
        input.x = localCursorX
        input.y = localCursorY
        input.button = isDraggingButton ?? 0
        input.flags = activeModifierFlags()
        input.pointerDeltaX = min(RemoteInput.maximumPointerDelta, max(-RemoteInput.maximumPointerDelta, delta.pixelDX))
        input.pointerDeltaY = min(RemoteInput.maximumPointerDelta, max(-RemoteInput.maximumPointerDelta, delta.pixelDY))
        dispatchPointer(input, flush: false)
    }

    public func moveDirectTouch(normX: Double, normY: Double, dragging: Bool) {
        guard effectiveCanControl else { return }
        localCursorX = min(1.0, max(0.0, normX))
        localCursorY = min(1.0, max(0.0, normY))
        var input = RemoteInput(kind: dragging ? .drag : .move)
        input.x = localCursorX
        input.y = localCursorY
        input.button = isDraggingButton ?? 0
        input.flags = activeModifierFlags()
        dispatchPointer(input, flush: false)
    }

    public func sendRelativeMouseDelta(dx: Double, dy: Double, dragging: Bool) {
        guard effectiveCanControl else { return }
        let w = Double(max(320, videoWidth))
        let h = Double(max(240, videoHeight))
        localCursorX = min(1.0, max(0.0, localCursorX + dx / w))
        localCursorY = min(1.0, max(0.0, localCursorY + dy / h))

        var input = RemoteInput(kind: dragging ? .drag : .move)
        input.x = localCursorX
        input.y = localCursorY
        input.button = isDraggingButton ?? 0
        input.flags = activeModifierFlags()
        input.pointerDeltaX = min(RemoteInput.maximumPointerDelta, max(-RemoteInput.maximumPointerDelta, dx))
        input.pointerDeltaY = min(RemoteInput.maximumPointerDelta, max(-RemoteInput.maximumPointerDelta, dy))
        if supportsRelativeMouse {
            input.relativeMouse = true
        }
        dispatchPointer(input, flush: false)
    }

    public func setMouseDown(_ down: Bool, button: Int = 0, normX: Double? = nil, normY: Double? = nil, clicks: Int = 1) {
        guard effectiveCanControl else { return }
        if let normX, let normY {
            localCursorX = min(1.0, max(0.0, normX))
            localCursorY = min(1.0, max(0.0, normY))
        }
        isDraggingButton = down ? button : nil
        var input = RemoteInput(kind: down ? .down : .up)
        input.x = localCursorX
        input.y = localCursorY
        input.button = min(RemoteInput.maximumButtonNumber, max(0, button))
        input.clicks = min(3, max(1, clicks))
        input.flags = activeModifierFlags()
        dispatchPointer(input, flush: true)
        if !down {
            stickyModifiers.consumeOneShot()
        }
    }

    public func click(button: Int = 0, clicks: Int = 1, normX: Double? = nil, normY: Double? = nil) {
        guard effectiveCanControl else { return }
        if let normX, let normY {
            moveDirectTouch(normX: normX, normY: normY, dragging: false)
        }
        setMouseDown(true, button: button, clicks: clicks)
        setMouseDown(false, button: button, clicks: clicks)
    }

    public func sendScroll(
        deltaX: Double,
        deltaY: Double,
        phase: RemoteInput.ScrollPhase? = nil,
        momentum: RemoteInput.MomentumPhase? = nil
    ) {
        guard effectiveCanControl else { return }
        var input = RemoteInput(kind: .scroll)
        input.x = localCursorX
        input.y = localCursorY
        input.deltaX = min(3000, max(-3000, deltaX))
        input.deltaY = min(3000, max(-3000, deltaY))
        input.flags = activeModifierFlags()
        input.scrollPhase = phase
        input.momentumPhase = momentum
        let isBoundary = phase == .began || phase == .ended || phase == .cancelled || momentum == .ended
        dispatchPointer(input, flush: isBoundary)
    }

    public func sendMagnify(magnification: Double, phase: RemoteInput.ScrollPhase) {
        guard effectiveCanControl, supportsTrackpadGestures else { return }
        var input = RemoteInput(kind: .magnify)
        input.x = localCursorX
        input.y = localCursorY
        input.magnification = min(RemoteInput.maximumMagnification, max(-RemoteInput.maximumMagnification, magnification))
        input.gesturePhase = phase
        dispatchPointer(input, flush: phase != .changed)
    }

    // MARK: - Keyboard & Text Typing (M-WP3)

    public func sendPhysicalKey(keyCode: UInt16, down: Bool, isRepeat: Bool = false, extraFlags: UInt64 = 0) {
        guard effectiveCanControl, let peer = controlPeer else { return }
        if keyCode == 57 { // Caps Lock
            if down && supportsInputActions {
                sendInputAction(.toggleCapsLock)
            }
            return
        }
        if let modBits = MobileKeyMap.modifierBits(for: keyCode) {
            if down {
                physicalModifierFlags |= modBits
            } else {
                physicalModifierFlags &= ~modBits
            }
            var input = RemoteInput(kind: .flags)
            input.keyCode = keyCode
            input.flags = activeModifierFlags() | extraFlags
            if let msg = try? Wire.json(.input, input) {
                peer.send(msg)
            }
            return
        }
        var input = RemoteInput(kind: down ? .keyDown : .keyUp)
        input.keyCode = keyCode
        input.isRepeat = down && isRepeat
        input.flags = activeModifierFlags() | extraFlags | MobileKeyMap.intrinsicFlags(for: keyCode)
        if (try? input.validate()) != nil, let msg = try? Wire.json(.input, input) {
            peer.send(msg)
        }
        if !down {
            stickyModifiers.consumeOneShot()
        }
    }

    public func tapQuickKey(_ quickKey: MobileKeyMap.QuickKey) {
        sendPhysicalKey(keyCode: quickKey.keyCode, down: true, extraFlags: quickKey.extraFlags)
        sendPhysicalKey(keyCode: quickKey.keyCode, down: false, extraFlags: quickKey.extraFlags)
    }

    public func sendInputAction(_ kind: RemoteInput.Kind) {
        guard effectiveCanControl, supportsInputActions, let peer = controlPeer else { return }
        guard kind == .switchInputSource || kind == .toggleCapsLock else { return }
        var input = RemoteInput(kind: kind)
        input.independentCapsLock = true
        if let msg = try? Wire.json(.input, input) {
            peer.send(msg)
        }
    }

    /// Routes soft-keyboard text commits: single ASCII with active modifiers uses keystrokes;
    /// multi-character or non-ASCII (e.g. Chinese IME) uses `typeTextV1` when negotiated.
    public func sendCommittedText(_ text: String, submitReturn: Bool = false) {
        guard effectiveCanControl, !text.isEmpty, let peer = controlPeer else { return }

        if text.count == 1, let onlyChar = text.first, let (code, needsShift) = MobileKeyMap.asciiKey(for: onlyChar) {
            if stickyModifiers.hasNonShiftActive || !supportsTypeText {
                let shiftFlag = needsShift ? MobileKeyMap.flagShift : 0
                sendPhysicalKey(keyCode: code, down: true, extraFlags: shiftFlag)
                sendPhysicalKey(keyCode: code, down: false, extraFlags: shiftFlag)
                if submitReturn {
                    sendPhysicalKey(keyCode: 0x24, down: true)
                    sendPhysicalKey(keyCode: 0x24, down: false)
                }
                return
            }
        }

        if supportsTypeText, let req = try? TypeTextRequest(text: text, submitReturn: submitReturn),
           let msg = try? Wire.json(.typeTextRequest, req) {
            peer.send(msg)
            stickyModifiers.consumeOneShot()
            return
        }

        // Fallback for legacy hosts without typeTextV1: send representable ASCII characters.
        for ch in text {
            guard let (code, needsShift) = MobileKeyMap.asciiKey(for: ch) else { continue }
            let shiftFlag = needsShift ? MobileKeyMap.flagShift : 0
            sendPhysicalKey(keyCode: code, down: true, extraFlags: shiftFlag)
            sendPhysicalKey(keyCode: code, down: false, extraFlags: shiftFlag)
        }
        if submitReturn {
            sendPhysicalKey(keyCode: 0x24, down: true)
            sendPhysicalKey(keyCode: 0x24, down: false)
        }
    }

    public func sendSecurePassword(_ password: String, submitReturn: Bool) throws {
        guard effectiveCanControl, let peer = controlPeer else {
            throw DeskError.invalid("当前会话尚未就绪或处于仅观看模式")
        }
        if supportsTypeText {
            let req = try TypeTextRequest(text: password, submitReturn: submitReturn)
            peer.send(try Wire.json(.typeTextRequest, req))
            return
        }
        for ch in password {
            guard let (code, needsShift) = MobileKeyMap.asciiKey(for: ch) else {
                throw DeskError.invalid("远端旧版本不支持直接键入非 ASCII 字符密码")
            }
            let shiftFlag = needsShift ? MobileKeyMap.flagShift : 0
            sendPhysicalKey(keyCode: code, down: true, extraFlags: shiftFlag)
            sendPhysicalKey(keyCode: code, down: false, extraFlags: shiftFlag)
        }
        if submitReturn {
            sendPhysicalKey(keyCode: 0x24, down: true)
            sendPhysicalKey(keyCode: 0x24, down: false)
        }
    }

    // MARK: - Audio, Displays, Quality, Effects, Unlock & Clipboard (M-WP4)

    public func setRemoteAudioEnabled(_ enabled: Bool) {
        guard phase == .connected, supportsRemoteAudio, let peer = controlPeer else { return }
        let reqID = UUID()
        pendingAudioRequestID = reqID
        remoteAudioPending = true
        remoteAudioError = nil
        if !enabled {
            audioPlayer.stop()
            remoteAudioEnabled = false
        }
        if let msg = try? RemoteAudioControl.request(id: reqID, enabled: enabled, redundantOpus: enabled ? true : nil).message() {
            peer.send(msg)
        }
    }

    public func selectDisplay(_ displayID: UInt32) {
        guard phase == .connected, supportsDisplaySwitching, selectedDisplayID != displayID, let peer = controlPeer else { return }
        releaseAllInputs()
        let reqID = UUID()
        pendingDisplayRequestID = reqID
        if let msg = try? DisplayControl.select(id: reqID, displayID: displayID).message() {
            peer.send(msg)
        }
    }

    public func chooseQuality(
        settings: StreamSettings,
        codec: VideoCodec? = nil,
        chroma: VideoChromaSubsampling? = nil
    ) throws {
        guard hostSupportsLiveSettings, let peer = controlPeer, var videoTuning = tuning else { return }
        try videoTuning.choose(settings)
        if let codec {
            if codec == .hevc && supportsHEVC && VideoDecoder.hardwareHEVCAvailable {
                videoTuning.chooseCodec(.hevc)
            } else {
                videoTuning.chooseCodec(.h264)
            }
        }
        if let chroma {
            if chroma == .yuv444 && supportsHEVC444 && VideoDecoder.hardwareHEVC444Available {
                videoTuning.chooseChromaSubsampling(.yuv444)
            } else {
                videoTuning.chooseChromaSubsampling(.yuv420)
            }
        }
        if let req = videoTuning.nextRequest() {
            peer.send(try Wire.json(.streamSettingsRequest, req))
        }
        tuning = videoTuning
    }

    public func setSessionEffects(_ next: SessionEffectsState) {
        guard phase == .connected, supportsSessionEffects, let peer = controlPeer else { return }
        let sanitized = SessionEffectsState(
            muted: next.muted,
            privacy: next.privacy,
            lockOnDisconnect: supportsSessionLock ? next.lockOnDisconnect : false,
            dimBuiltInDisplay: (supportsDisplayDimming && builtInDisplayDimmable) ? next.dimBuiltInDisplay : false
        )
        let req = SessionEffectsRequest(state: sanitized)
        effectsMemory.requested(req, from: sessionEffects)
        if let msg = try? Wire.json(.sessionEffectsRequest, req) {
            peer.send(msg)
        }
    }

    public func unlockRemoteScreen(password: String) throws {
        guard phase == .connected, supportsSessionUnlock, canControl, let peer = controlPeer else {
            throw DeskError.invalid("当前连接不支持远端锁屏解锁或尚未开放控制权限")
        }
        let req = try SessionUnlockRequest(password: password)
        peer.send(try Wire.json(.sessionUnlockRequest, req))
    }

    public func sendDesktopAction(_ action: RemoteDesktopAction) {
        guard effectiveCanControl, supportsDesktopActions, let peer = controlPeer else { return }
        let req = DesktopActionRequest(action: action)
        if let msg = try? Wire.json(.desktopActionRequest, req) {
            peer.send(msg)
        }
    }

    public func pushClipboardText(_ text: String) {
        clipboardCoordinator?.pushText(text)
    }

    public func pushClipboardPNG(_ pngData: Data) {
        clipboardCoordinator?.pushPNG(pngData)
    }

    public func pullRemoteClipboard() {
        clipboardCoordinator?.pullRemoteClipboard()
    }

    public func sendFiles(_ urls: [URL]) {
        clipboardCoordinator?.sendFiles(urls)
    }

    public func respondToFileOffer(accept: Bool) {
        guard let offer = pendingFileOffer else { return }
        pendingFileOffer = nil
        clipboardCoordinator?.respondToFileOffer(id: offer.id, accept: accept)
    }

    private func activeModifierFlags() -> UInt64 {
        physicalModifierFlags | stickyModifiers.macFlags
    }

    private func MobileInputMapDelta(dxPoints: Double, dyPoints: Double, dtSeconds: Double) -> (normDX: Double, normDY: Double, pixelDX: Double, pixelDY: Double) {
        MobileKeyMap.trackpadDelta(
            dxPoints: dxPoints,
            dyPoints: dyPoints,
            dtSeconds: dtSeconds,
            remoteWidth: videoWidth,
            remoteHeight: videoHeight
        )
    }

    private func dispatchPointer(_ base: RemoteInput, flush: Bool) {
        guard let peer = controlPeer else { return }
        pointerSequence &+= 1
        var input = base
        input.pointerSequence = pointerSequence
        guard (try? input.validate()) != nil else { return }

        if !flush,
           (input.kind == .move || input.kind == .drag || input.kind == .scroll),
           mediaSession?.sendInteractiveInput(input) == true {
            return
        }
        if let msg = try? Wire.json(.input, input) {
            peer.send(msg)
        }
    }

    // MARK: - Scene Lifecycle & Transport

    public func setSceneBackgrounded(_ backgrounded: Bool) {
        guard isBackgrounded != backgrounded else { return }
        isBackgrounded = backgrounded
        updateIdleTimer()

        if backgrounded {
            stickyModifiers.clearAll()
            physicalModifierFlags = 0
            isDraggingButton = nil
            if let peer = controlPeer {
                peer.send(Message(.releaseInput))
                if hostSupportsPause {
                    let req = SessionPauseRequest(id: UUID(), paused: true)
                    if let msg = try? Wire.json(.sessionPauseRequest, req) {
                        peer.send(msg)
                    }
                }
            }
            if case .reconnecting(_, _, let reason) = phase {
                reconnectTask?.cancel()
                reconnectTask = nil
                deferredReconnectReason = reason
            }
        } else {
            if let peer = controlPeer, hostSupportsPause {
                let req = SessionPauseRequest(id: UUID(), paused: false)
                if let msg = try? Wire.json(.sessionPauseRequest, req) {
                    peer.send(msg)
                }
            } else if deferredReconnectReason != nil, target != nil {
                deferredReconnectReason = nil
                dialAttempt(attemptNumber: max(1, backoff.attempt))
            }
        }
    }

    private func dialAttempt(attemptNumber: Int) {
        guard let target else { return }
        teardownActiveTransport()
        attemptGeneration &+= 1
        let generation = attemptGeneration
        phase = .connecting(attempt: attemptNumber)
        mediaPathLabel = target.udpEnabled ? "TLS 控制 + DTLS 协商中" : "TLS 仅 TCP 模式"
        roundTripMilliseconds = nil
        connectedAtUptime = nil
        hostEndedExplicitly = false
        cursorState = CursorPresentationState()
        pendingCursorRequestID = nil
        cursorRequested = false
        cursorEnabled = false
        cursorImage = nil
        pointerSequence = 0
        physicalModifierFlags = 0
        isDraggingButton = nil
        decoder = VideoDecoder()

        do {
            guard let nwPort = NWEndpoint.Port(rawValue: target.port) else {
                throw DeskError.invalid("目标端口无效")
            }
            let tlsParams = try MediaSecureTransport.tlsParameters(key: target.key, roles: [.control])
            let connection = NWConnection(host: NWEndpoint.Host(target.host), port: nwPort, using: tlsParams)
            let peer = Peer(connection: connection, handshakeTimeout: target.handshakeTimeout)
            self.controlPeer = peer

            peer.onRoundTripMilliseconds = { [weak self] ms in
                Task { @MainActor [weak self] in
                    guard let self, self.attemptGeneration == generation else { return }
                    self.roundTripMilliseconds = ms
                }
            }

            peer.onClose = { [weak self, weak peer] reason in
                let retryable = peer?.closeIsRetryable ?? false
                Task { @MainActor [weak self] in
                    guard let self, self.attemptGeneration == generation else { return }
                    self.handlePeerClosed(reason: reason, peerRetryable: retryable)
                }
            }

            peer.onMessage = { [weak self, weak peer] message in
                guard let self, let peer else { return }
                Task { @MainActor [weak self, weak peer] in
                    guard let self, let peer, self.attemptGeneration == generation else { return }
                    self.handleControlMessage(message, peer: peer, target: target, generation: generation)
                }
            }

            peer.start()
        } catch {
            phase = .ended(reason: error.localizedDescription)
            updateIdleTimer()
        }
    }

    private func handleControlMessage(_ message: Message, peer: Peer, target: Target, generation: UInt64) {
        if mediaSession?.receive(message) == true { return }
        if clipboardCoordinator?.receive(message) == true { return }
        do {
            switch message.kind {
            case .hello:
                let hello = try Wire.readJSON(Hello.self, message.payload)
                try hello.validate()
                connectedAtUptime = SessionClock.uptime
                hostUpdateRestartStartedAt = nil
                hostName = hello.name
                canControl = hello.canControl
                videoWidth = hello.width
                videoHeight = hello.height
                appliedSettings = hello.settings
                hostSupportsPause = hello.sessionPause == true
                hostSupportsLiveSettings = hello.liveSettings == true
                hostSupportsIndependentCursor = hello.independentCursorV1 == true && hello.mediaTransportV1 == true
                supportsTypeText = hello.typeTextV1 == true
                supportsRelativeMouse = hello.relativeMouseV1 == true
                supportsTrackpadGestures = hello.trackpadGesturesV1 == true
                supportsInputActions = hello.inputActions == true
                supportsRemoteAudio = hello.remoteAudioV1 == true
                supportsDisplaySwitching = hello.displaySwitchingV1 == true
                displays = hello.displays ?? []
                selectedDisplayID = hello.selectedDisplayID ?? hello.displays?.first?.id
                supportsHEVC = hello.hevcVideoV1 == true
                supportsHEVC444 = hello.hevc444VideoV1 == true
                supportsSessionEffects = hello.sessionEffects == true
                supportsSessionLock = hello.sessionLockV1 == true
                supportsDisplayDimming = hello.displayDimmingV1 == true
                builtInDisplayDimmable = hello.builtInDisplayDimmable == true
                supportsSessionUnlock = hello.sessionUnlockV1 == true
                remoteScreenLocked = hello.screenLocked == true
                supportsDesktopActions = hello.desktopActionsV1 == true
                supportsClipboardSync = hello.clipboardSync == true
                phase = .connected
                updateIdleTimer()

                if let recordID = target.recordID {
                    store?.updateConfirmedHost(recordID: recordID, remoteName: hello.name, remoteDeviceID: hello.deviceID)
                }
                if hello.deviceIdentityExchange == true, let identity = store?.localIdentity {
                    peer.send(try Wire.json(.deviceIdentity, identity))
                }
                if hello.sessionTerminationV1 == true {
                    let sub = SessionTermination(
                        .subscribe,
                        supportsUpdateRestart: hello.hostUpdateRestartV1 == true ? true : nil
                    )
                    peer.send(try sub.message())
                }
                if hello.controlStatusUpdates == true {
                    peer.send(Message(.controlStatus))
                }
                if hello.displaySwitchingV1 == true {
                    peer.send(try DisplayControl.subscribe().message())
                }
                if hello.sessionEffects == true, let remembered = effectsMemory.connectionState {
                    peer.send(try Wire.json(.sessionEffectsRequest, SessionEffectsRequest(state: remembered)))
                }

                if hello.clipboardSync == true {
                    let clip = MobileClipboardCoordinator(baseDirectory: clipboardBaseDirectory) { [weak peer] msg in
                        peer?.send(msg)
                    }
                    clip.onStatus = { [weak self] status in
                        Task { @MainActor [weak self] in
                            guard let self, self.attemptGeneration == generation else { return }
                            self.clipboardStatusMessage = status
                        }
                    }
                    clip.onRemoteManifest = { [weak self] manifest in
                        Task { @MainActor [weak self] in
                            guard let self, self.attemptGeneration == generation else { return }
                            self.remoteClipboardManifest = manifest
                        }
                    }
                    clip.onReceivedText = { [weak self] text in
                        Task { @MainActor [weak self] in
                            guard let self, self.attemptGeneration == generation else { return }
                            self.lastReceivedClipboardText = text
                        }
                    }
                    clip.onReceivedPNG = { [weak self] png in
                        Task { @MainActor [weak self] in
                            guard let self, self.attemptGeneration == generation else { return }
                            self.lastReceivedClipboardPNG = png
                        }
                    }
                    clip.onFileOffer = { [weak self] offer in
                        Task { @MainActor [weak self] in
                            guard let self, self.attemptGeneration == generation else { return }
                            self.pendingFileOffer = offer
                        }
                    }
                    clip.onFilesSaved = { [weak self] urls in
                        Task { @MainActor [weak self] in
                            guard let self, self.attemptGeneration == generation else { return }
                            self.savedFileURLs.append(contentsOf: urls)
                        }
                    }
                    self.clipboardCoordinator = clip
                    clip.greetPeer()
                }

                let initialDesired: StreamSettings = {
                    if let saved = target.preferredSettings {
                        return saved
                    }
                    if hello.automaticDefaultQualityV1 == true && peer.isLocalNetwork {
                        return .automaticLocalDefault
                    }
                    return hello.preferredHighRefreshSettings ?? hello.preferredSettings ?? hello.settings
                }()

                let appliedState = VideoStreamState(settings: hello.settings, width: hello.width, height: hello.height)
                var videoTuning = try VideoTuningSession(
                    applied: appliedState,
                    preferred: initialDesired,
                    supportsInPlaceBitrate: hello.adaptiveVideoV1 == true
                )
                if hello.hevcVideoV1 == true && VideoDecoder.hardwareHEVCAvailable {
                    videoTuning.chooseCodec(.hevc)
                    if target.preferredChroma == .yuv444
                        && hello.hevc444VideoV1 == true
                        && VideoDecoder.hardwareHEVC444Available {
                        videoTuning.chooseChromaSubsampling(.yuv444)
                    }
                }
                if hostSupportsIndependentCursor && hello.initialCursorNegotiationV1 == true && hello.liveSettings == true {
                    let cursorReqID = UUID()
                    videoTuning.chooseInitialCursor(requestID: cursorReqID, enabled: true)
                    pendingCursorRequestID = cursorReqID
                    cursorRequested = true
                }
                if hello.liveSettings == true {
                    let req = hello.initialStreamNegotiationV1 == true
                        ? videoTuning.initialConfirmationRequest()
                        : videoTuning.nextRequest()
                    if let req {
                        peer.send(try Wire.json(.streamSettingsRequest, req))
                    }
                }
                self.tuning = videoTuning

                if hello.mediaTransportV1 == true {
                    let media = try MediaSession.viewer(
                        control: peer,
                        key: target.key,
                        host: target.host,
                        port: target.port,
                        settings: initialDesired,
                        udpEnabled: target.udpEnabled
                    )
                    let activeDecoder = self.decoder
                    let frameMailbox = self.mailbox
                    media.onState = { [weak self] state in
                        Task { @MainActor [weak self] in
                            guard let self, self.attemptGeneration == generation else { return }
                            self.mediaPathLabel = state
                        }
                    }
                    media.onCommitStream = { [weak self] streamID, _ in
                        Task { @MainActor [weak self] in
                            guard let self, self.attemptGeneration == generation else { return }
                            if self.cursorState.commit(streamID) {
                                self.syncPublishedCursorState(fromRemoteMove: false)
                            }
                            self.requestIndependentCursorIfNeeded()
                        }
                    }
                    media.onCursorPosition = { [weak self] pos in
                        Task { @MainActor [weak self] in
                            guard let self, self.attemptGeneration == generation else { return }
                            if self.cursorState.update(pos) {
                                self.syncPublishedCursorState(fromRemoteMove: true)
                            }
                        }
                    }
                    media.onReliableData = { [weak self] bulkMsg in
                        Task { @MainActor [weak self] in
                            guard let self, self.attemptGeneration == generation else { return }
                            _ = self.clipboardCoordinator?.receive(bulkMsg)
                        }
                    }
                    media.onAudioPacket = { [audioPlayer = self.audioPlayer] packet in
                        audioPlayer.push(packet)
                    }
                    media.onVideo = { [weak self] frame, ack in
                        activeDecoder.decode(frame.packet) { result in
                            switch result {
                            case .success(let pixelBuffer):
                                let w = CVPixelBufferGetWidth(pixelBuffer)
                                let h = CVPixelBufferGetHeight(pixelBuffer)
                                _ = frameMailbox.offer(pixelBuffer)
                                ack(true)
                                Task { @MainActor [weak self] in
                                    guard let self, self.attemptGeneration == generation else { return }
                                    self.videoWidth = w
                                    self.videoHeight = h
                                    self.decodedFrameCount += 1
                                }
                            case .failure:
                                ack(false)
                            }
                        }
                    }
                    self.mediaSession = media
                    self.clipboardCoordinator?.bindMediaSession(media)
                    media.start()
                } else {
                    mediaPathLabel = "TLS 控制通道兼容流"
                }

                if isBackgrounded && hostSupportsPause {
                    let req = SessionPauseRequest(id: UUID(), paused: true)
                    peer.send(try Wire.json(.sessionPauseRequest, req))
                }

            case .streamSettingsResult:
                let res = try Wire.readJSON(StreamSettingsResult.self, message.payload)
                let maxFPS = StreamSettings.frameRates.last!
                if var videoTuning = tuning, try videoTuning.receive(res, maximumFrameRate: maxFPS) {
                    appliedSettings = videoTuning.applied.settings
                    appliedCodec = videoTuning.appliedCodec
                    appliedChroma = videoTuning.appliedChroma
                    videoWidth = videoTuning.applied.width
                    videoHeight = videoTuning.applied.height
                    if let followUp = videoTuning.nextRequest() {
                        peer.send(try Wire.json(.streamSettingsRequest, followUp))
                    }
                    tuning = videoTuning
                    requestIndependentCursorIfNeeded()
                }

            case .displayControl:
                guard supportsDisplaySwitching else { return }
                let ctrl = try DisplayControl.read(message.payload)
                switch ctrl.operation {
                case .state:
                    if let list = ctrl.displays { displays = list }
                    if let sel = ctrl.selectedDisplayID { selectedDisplayID = sel }
                    if let vs = ctrl.videoState {
                        videoWidth = vs.width
                        videoHeight = vs.height
                        appliedSettings = vs.settings
                        var vt = tuning
                        try? vt?.synchronizeHostState(vs)
                        tuning = vt
                    }
                case .result:
                    guard ctrl.id == pendingDisplayRequestID else { return }
                    pendingDisplayRequestID = nil
                    if let list = ctrl.displays { displays = list }
                    if let sel = ctrl.selectedDisplayID { selectedDisplayID = sel }
                    if ctrl.error == nil, let vs = ctrl.videoState {
                        videoWidth = vs.width
                        videoHeight = vs.height
                        appliedSettings = vs.settings
                        var vt = tuning
                        try? vt?.synchronizeHostState(vs)
                        tuning = vt
                    }
                default:
                    break
                }

            case .audioControl:
                guard supportsRemoteAudio else { return }
                let ctrl = try RemoteAudioControl.read(message.payload)
                guard ctrl.operation == .status else { return }
                if let reqID = ctrl.requestID, reqID != pendingAudioRequestID { return }
                pendingAudioRequestID = nil
                remoteAudioPending = false
                if ctrl.enabled, let epoch = ctrl.epoch {
                    do {
                        try audioPlayer.start(epoch: epoch, magicCookie: ctrl.magicCookie)
                        remoteAudioEnabled = true
                        remoteAudioError = nil
                    } catch {
                        remoteAudioEnabled = false
                        remoteAudioError = error.localizedDescription
                    }
                } else {
                    audioPlayer.stop()
                    remoteAudioEnabled = false
                    remoteAudioError = ctrl.error
                }

            case .audioFrame:
                guard supportsRemoteAudio, remoteAudioEnabled, !isPaused else { return }
                let pkt = try RemoteAudioPacket.decode(message.payload)
                audioPlayer.push(pkt)

            case .sessionEffectsResult:
                guard supportsSessionEffects else { return }
                let res = try Wire.readJSON(SessionEffectsResult.self, message.payload)
                effectsMemory.confirmed(res)
                sessionEffects = res.state

            case .sessionUnlockResult:
                guard supportsSessionUnlock else { return }
                let res = try Wire.readJSON(SessionUnlockResult.self, message.payload)
                lastUnlockResult = res
                if res.outcome == .unlocked || res.outcome == .notLocked {
                    remoteScreenLocked = false
                }

            case .desktopActionResult:
                guard supportsDesktopActions else { return }
                _ = try Wire.readJSON(DesktopActionResult.self, message.payload)

            case .cursorControl:
                guard hostSupportsIndependentCursor else { return }
                let ctrl = try CursorControl.read(message.payload)
                switch ctrl.operation {
                case .status:
                    guard ctrl.requestID == pendingCursorRequestID else { return }
                    pendingCursorRequestID = nil
                    if cursorState.status(ctrl) {
                        syncPublishedCursorState(fromRemoteMove: false)
                    }
                case .binding:
                    if cursorState.bind(ctrl) {
                        syncPublishedCursorState(fromRemoteMove: false)
                    }
                case .request:
                    throw DeskError.invalid("光标控制消息方向无效")
                }

            case .cursorShape:
                guard hostSupportsIndependentCursor else { return }
                let shape = try CursorShape.decode(message.payload)
                if cursorState.update(shape) {
                    syncPublishedCursorState(fromRemoteMove: false)
                }

            case .cursorPosition:
                guard hostSupportsIndependentCursor else { return }
                let pos = try CursorPosition.decode(message.payload)
                if cursorState.update(pos) {
                    syncPublishedCursorState(fromRemoteMove: true)
                }

            case .inputStatus:
                let feedback = try Wire.readJSON(InputFeedback.self, message.payload)
                lastInputFeedback = feedback.message

            case .typeTextResult:
                guard supportsTypeText else { return }
                lastTypeTextResult = try Wire.readJSON(TypeTextResult.self, message.payload)

            case .controlStatus:
                let status = try Wire.readJSON(ControlStatus.self, message.payload)
                canControl = status.canControl

            case .sessionPauseResult:
                let res = try Wire.readJSON(SessionPauseResult.self, message.payload)
                if res.error == nil {
                    isPaused = res.paused
                }

            case .sessionTermination:
                let term = try SessionTermination.read(message.payload)
                if term.operation == .ended {
                    hostEndedExplicitly = true
                }

            case .hostUpdateRestart:
                _ = try HostUpdateRestartNotice.read(message.payload)
                hostUpdateRestartStartedAt = SessionClock.uptime

            case .video:
                let packet = try VideoPacket.decode(message.payload)
                let activeDecoder = self.decoder
                let frameMailbox = self.mailbox
                activeDecoder.decode(packet) { [weak self, weak peer] result in
                    if case .success(let pixelBuffer) = result {
                        let w = CVPixelBufferGetWidth(pixelBuffer)
                        let h = CVPixelBufferGetHeight(pixelBuffer)
                        _ = frameMailbox.offer(pixelBuffer)
                        if let peer {
                            var ack = Data()
                            ack.put(packet.sequence)
                            peer.send(Message(.acknowledgement, ack))
                        }
                        Task { @MainActor [weak self] in
                            guard let self, self.attemptGeneration == generation else { return }
                            self.videoWidth = w
                            self.videoHeight = h
                            self.decodedFrameCount += 1
                        }
                    }
                }

            default:
                break
            }
        } catch {
            peer.close(error.localizedDescription)
        }
    }

    private func requestIndependentCursorIfNeeded() {
        guard hostSupportsIndependentCursor,
              !cursorRequested,
              tuning?.pending == nil,
              let peer = controlPeer else {
            return
        }
        let reqID = UUID()
        if let msg = try? CursorControl(.request, requestID: reqID, enabled: true).message() {
            cursorRequested = true
            pendingCursorRequestID = reqID
            peer.send(msg)
        }
    }

    private func syncPublishedCursorState(fromRemoteMove: Bool) {
        cursorEnabled = cursorState.enabled
        cursorImage = cursorState.image
        if fromRemoteMove, touchMode == .directTouch, let pos = cursorState.position, pos.insideDisplay {
            localCursorX = pos.x
            localCursorY = pos.y
        }
    }

    private func handlePeerClosed(reason: String, peerRetryable: Bool) {
        if let connectedSince = connectedAtUptime, SessionClock.uptime - connectedSince >= 30 {
            backoff.reset()
        }
        let hadEstablishedSession = connectedAtUptime != nil
        teardownActiveTransport()
        updateIdleTimer()

        guard let target else {
            phase = .idle
            return
        }
        if hostEndedExplicitly {
            phase = .ended(reason: SessionTermination.hostEndedReason)
            return
        }
        let shouldRetry = target.autoReconnect && (peerRetryable || hadEstablishedSession || hostUpdateRestartStartedAt != nil)
        guard shouldRetry else {
            phase = .ended(reason: reason)
            return
        }

        let delaySeconds: TimeInterval
        if let restartStart = hostUpdateRestartStartedAt,
           let fastDelay = HostUpdateRestartNotice.reconnectDelay(startedAt: restartStart, now: SessionClock.uptime) {
            delaySeconds = fastDelay
        } else {
            delaySeconds = backoff.next()
        }
        let attempt = max(1, backoff.attempt)
        let rounded = max(1, Int(ceil(delaySeconds)))

        if isBackgrounded {
            deferredReconnectReason = reason
            phase = .reconnecting(attempt: attempt, secondsRemaining: rounded, reason: reason)
            return
        }

        phase = .reconnecting(attempt: attempt, secondsRemaining: rounded, reason: reason)
        reconnectTask?.cancel()
        reconnectTask = Task { @MainActor [weak self] in
            var remaining = rounded
            while remaining > 0 {
                try? await Task.sleep(nanoseconds: 1_000_000_000)
                if Task.isCancelled { return }
                remaining -= 1
                if remaining > 0 {
                    self?.phase = .reconnecting(attempt: attempt, secondsRemaining: remaining, reason: reason)
                }
            }
            guard !Task.isCancelled else { return }
            self?.dialAttempt(attemptNumber: attempt + 1)
        }
    }

    private func teardownActiveTransport() {
        let media = mediaSession
        let peer = controlPeer
        let clip = clipboardCoordinator
        mediaSession = nil
        controlPeer = nil
        clipboardCoordinator = nil
        tuning = nil
        pendingAudioRequestID = nil
        pendingDisplayRequestID = nil
        effectsMemory.cancel()
        audioPlayer.stop()
        remoteAudioEnabled = false
        remoteAudioPending = false
        pendingFileOffer = nil
        clip?.stop()
        media?.stop()
        peer?.close("会话结束")
        decoder.stop()
    }

    private func stopInternal(reason: String?, resetTarget: Bool) {
        attemptGeneration &+= 1
        reconnectTask?.cancel()
        reconnectTask = nil
        deferredReconnectReason = nil
        if resetTarget {
            target = nil
        }
        stickyModifiers.clearAll()
        physicalModifierFlags = 0
        isDraggingButton = nil
        teardownActiveTransport()
        mailbox.clear()
        isPaused = false
        phase = reason.map { .ended(reason: $0) } ?? .idle
        updateIdleTimer()
    }

    private func updateIdleTimer() {
        #if os(iOS)
        let keepAwake = !isBackgrounded && phase == .connected
        if UIApplication.shared.isIdleTimerDisabled != keepAwake {
            UIApplication.shared.isIdleTimerDisabled = keepAwake
        }
        #endif
    }
}
