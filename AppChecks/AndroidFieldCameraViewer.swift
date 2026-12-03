import Foundation
import Network
import QuietDeskCore

@main
struct AndroidFieldCameraViewer {
    @MainActor static func main() async throws {
        let route = try JSONDecoder().decode(TemporaryAssistance.Route.self, from: Data(readLine()!.utf8))
        let (relay, key) = try route.viewerTransport()
        let stage = FieldCameraViewer()
        var admission = TemporaryAssistance.ViewerAdmission(session: route.session, extensions: CameraAssistance.capabilities)
        var peer: Peer?
        var complete = false
        var connected = false
        var frozen = false
        var resumed = false
        var wasCleared = false
        var pinnedFrame: Data?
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
                        emit(resumed ? "ended" : "ended before test completed")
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
                                precondition(!admission.negotiated.contains(.talkToHost))
                                stage.connect(access: admission.collaborationAccess,
                                              send: { frame, callback in stream.send(frame, completion: callback) },
                                              timedOut: { fatalError("camera timed out") })
                            case .sessionPermissions:
                                try admission.acceptPermissions(message)
                                stage.update(admission.snapshot)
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
        while !complete { try await Task.sleep(for: .milliseconds(50)) }
    }
}
