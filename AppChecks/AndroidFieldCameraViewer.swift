import AVFoundation
import Foundation
import Network
import QuietDeskCore

@main
struct AndroidFieldCameraViewer {
    @MainActor static func main() async throws {
        let route = try JSONDecoder().decode(TemporaryAssistance.Route.self, from: Data(readLine()!.utf8))
        let (relay, key) = try route.viewerTransport()
        let mode = CommandLine.arguments.dropFirst().first ?? "legacy"
        let voiceTest = mode == "voice"
        let reconnecting = mode == "reconnect"
        let legacy = !voiceTest && mode != "voice-denial" && !reconnecting
        var extensions = CameraAssistance.capabilities
        if legacy { extensions.subtract([.talkToHost, .talkToViewer]) }
        let sink = TestPlayout()
        let talk = MacPushToTalk(makePlaybackBackend: { _ in sink }, recordPermission: { .granted },
            startCapture: { _, deliver in
                let microphone = try TestMicrophone()
                let timer = Timer(timeInterval: 0.020, repeats: true) { _ in
                    MainActor.assumeIsolated { microphone.read(deliver) }
                }
                RunLoop.main.add(timer, forMode: .common)
                return { timer.invalidate() }
            }, useSystemDevices: false)
        let stage = FieldCameraViewer(talk: talk)
        var admission = TemporaryAssistance.ViewerAdmission(session: route.session, extensions: extensions)
        var peer: Peer?
        var complete = false
        var connected = false
        var frozen = false
        var resumed = false
        var wasCleared = false
        var pinnedFrame: Data?
        var grants = 0
        var revokes = 0
        var received = 0
        var trackActive = false
        var macFrames = 0
        func emit(_ event: String) {
            print(String(decoding: try! JSONEncoder().encode(event), as: UTF8.self))
            fflush(stdout)
        }
        relay.onReady = { port in
            DispatchQueue.main.async {
                let stream = Peer(connection: NWConnection(host: "127.0.0.1", port: NWEndpoint.Port(rawValue: port)!,
                    using: SecureTransport.parameters(key: key)), handshakeTimeout: 12)
                peer = stream
                stream.onClose = { _ in
                    DispatchQueue.main.async {
                        stage.stop()
                        precondition(stage.image == nil && stage.marks.isEmpty)
                        emit((resumed || (reconnecting && connected)) ? "ended" : "ended before test completed")
                        complete = true
                    }
                }
                stream.onMessageHandled = { message, done in
                    DispatchQueue.main.async {
                        defer { done() }
                        do {
                            switch message.kind {
                            case .hello:
                                let (_, offer) = try admission.acceptHello(message)
                                stream.send(offer)
                            case .capabilityOffer:
                                try admission.acceptCapabilities(message)
                                precondition(admission.negotiated.contains(.localCamera))
                                precondition(admission.negotiated.contains(.talkToHost) == !legacy)
                                stage.connect(access: admission.collaborationAccess,
                                              send: { frame, callback in stream.send(frame, completion: callback) },
                                              sendRealtime: { frame, fresh, callback in
                                                  macFrames += 1
                                                  let trace = macFrames <= 3
                                                  stream.sendRealtime(frame, fresh: fresh) { sent in
                                                      if trace { fputs("Mac Opus frame enqueued: \(sent)\n", stderr) }
                                                      callback(sent)
                                                  }
                                              },
                                              timedOut: { fatalError("camera timed out") })
                            case .sessionPermissions:
                                try admission.acceptPermissions(message)
                                let offered = stage.voiceOffered
                                stage.update(admission.snapshot)
                                if reconnecting { precondition(!stage.voiceOffered) }
                                if !offered && stage.voiceOffered {
                                    grants += 1
                                    precondition(!talk.transmitting && !talk.receiving)
                                    emit("voice-armed-\(grants)")
                                    if voiceTest && grants == 1 {
                                        talk.hold()
                                        precondition(talk.transmitting, talk.error ?? "synthetic microphone failed to start")
                                        Task { @MainActor in
                                            try await Task.sleep(for: .seconds(3))
                                            if grants == 1 && revokes == 0 { talk.release() }
                                        }
                                    }
                                } else if offered && !stage.voiceOffered {
                                    revokes += 1
                                    precondition(!talk.transmitting && !talk.receiving)
                                    emit("voice-revoked-\(revokes)")
                                }
                            case .cameraControl:
                                let control = try SessionCameraControl.decode(message)
                                try stage.receive(message)
                                if control.action == .started { pinnedFrame = nil }
                                if control.action == .stopped {
                                    precondition(stage.image == nil && stage.marks.isEmpty)
                                    if frozen { wasCleared = true }
                                }
                            case .cameraJPEG:
                                try stage.receive(message)
                                guard let image = stage.image else { fatalError("Mac failed to decode Camera2 JPEG") }
                                precondition(image.width <= 640 && image.height <= 640)
                                if stage.frozen {
                                    if let pinnedFrame {
                                        precondition(message.payload == pinnedFrame, "frozen stream changed its JPEG")
                                    } else {
                                        pinnedFrame = message.payload
                                    }
                                }
                                if !connected {
                                    connected = true
                                    emit("decoded")
                                } else if stage.frozen && !frozen {
                                    frozen = true
                                    stage.annotate(at: .init(x: 10, y: 15), size: .init(width: 20, height: 30))
                                    emit("marked")
                                } else if !stage.frozen && frozen && !resumed {
                                    precondition(wasCleared && stage.marks.isEmpty)
                                    resumed = true
                                    emit("resumed")
                                }
                            case .talkControl, .talkFrame:
                                try stage.receive(message)
                            default: break
                            }
                        } catch { fatalError("\(error)") }
                    }
                }
                stream.start()
            }
        }
        relay.onClose = { error in
            DispatchQueue.main.async {
                if peer == nil { fatalError("relay: \(error)") }
            }
        }
        relay.start()
        defer { peer?.close(); relay.stop() }
        while !complete {
            if voiceTest, talk.receiving, !trackActive, sink.played > received {
                trackActive = true
                emit("android-opus-decoded-\(grants)")
            } else if trackActive && !talk.receiving {
                trackActive = false
                received = sink.played
                emit("android-released-\(grants)")
            }
            try await Task.sleep(for: .milliseconds(25))
        }
    }

    @MainActor
    final class TestMicrophone {
        private let encoder: OpusAudioEncoder
        private let pcm = [Float](repeating: 0, count: 1920)

        init() throws { encoder = try OpusAudioEncoder(bitRate: 48_000) }

        func read(_ deliver: MacPushToTalk.CapturedPacket) {
            deliver(try! encoder.encode(interleavedStereoSamples: pcm), SessionClock.uptime, {})
        }
    }

    final class TestPlayout: AudioPlayoutBackend {
        private let lock = NSLock()
        private var count = 0
        var played: Int { lock.withLock { count } }

        func scheduleInterleavedStereo48k(_ samples: [Float], onConsumed: @escaping @Sendable () -> Void) throws {
            precondition(samples.count == 1920)
            lock.withLock { count += 1 }
            onConsumed()
        }

        func resetPlayout() {}
        func stop() {}
    }
}
