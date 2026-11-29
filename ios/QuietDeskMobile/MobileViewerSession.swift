import Combine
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

    public let mailbox = LatestMobileFrameMailbox()
    private let store: MobileDeviceStore?

    private var target: Target?
    private var attemptGeneration: UInt64 = 0
    private var controlPeer: Peer?
    private var mediaSession: MediaSession?
    private var decoder = VideoDecoder()
    private var tuning: VideoTuningSession?
    private var backoff = RetryBackoff()
    private var reconnectTask: Task<Void, Never>?
    private var connectedAtUptime: TimeInterval?
    private var hostSupportsPause = false
    private var hostSupportsLiveSettings = false
    private var hostEndedExplicitly = false
    private var hostUpdateRestartStartedAt: TimeInterval?
    private var isBackgrounded = false
    private var deferredReconnectReason: String?

    public init(store: MobileDeviceStore? = nil) {
        self.store = store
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

    public func setSceneBackgrounded(_ backgrounded: Bool) {
        guard isBackgrounded != backgrounded else { return }
        isBackgrounded = backgrounded
        updateIdleTimer()

        if backgrounded {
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
                    videoWidth = videoTuning.applied.width
                    videoHeight = videoTuning.applied.height
                    if let followUp = videoTuning.nextRequest() {
                        peer.send(try Wire.json(.streamSettingsRequest, followUp))
                    }
                    tuning = videoTuning
                }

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
        mediaSession = nil
        controlPeer = nil
        tuning = nil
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
