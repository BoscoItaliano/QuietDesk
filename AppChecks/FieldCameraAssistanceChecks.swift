import AppKit
import CoreImage
import QuietDeskCore

@main
struct FieldCameraAssistanceChecks {
    @MainActor
    static func main() async throws {
        let session = UUID()
        var viewer = TemporaryAssistance.ViewerAdmission(session: session, extensions: CameraAssistance.capabilities)
        var host = SessionCapabilities.host(local: CameraAssistance.capabilities.union([.sessionPermissions]))
        let hello = Hello(name: "Synthetic Camera", width: 640, height: 480, settings: .init(),
                          canControl: false, capabilityNegotiationV1: true)
        let helloMessage = try Wire.json(.hello, hello)
        let (_, offer) = try viewer.acceptHello(helloMessage)
        try viewer.acceptCapabilities(host.receive(offer.payload)!)
        require(viewer.negotiated.contains(.localCamera), "camera capability not negotiated")
        var legacy = TemporaryAssistance.ViewerAdmission(session: session)
        var cameraHost = SessionCapabilities.host(local: CameraAssistance.capabilities.union([.sessionPermissions]))
        let (_, legacyOffer) = try legacy.acceptHello(helloMessage)
        _ = try cameraHost.receive(legacyOffer.payload)
        require(!cameraHost.negotiated.contains(.localCamera), "legacy viewer incorrectly negotiated camera")

        let gate = SessionPermissionGate(binding: .init(sessionID: session, actorID: "tech", targetID: "guest"),
                                         permissions: .view)
        var receiver = CollaborationReceiver(access: .init(host))
        let stage = FieldCameraViewer(talk: MacPushToTalk(useSystemDevices: false))
        var outgoing: [Message] = []
        var timedOut = false
        stage.connect(access: viewer.collaborationAccess, send: { message, _ in outgoing.append(message) },
                      timedOut: { timedOut = true; stage.stop() })

        func permissions(_ values: SessionPermission, canvas: UInt32) throws {
            gate.replace(values)
            try viewer.acceptPermissions(gate.snapshot.message(using: host)!)
            stage.update(viewer.snapshot)
            _ = receiver.configure(snapshot: gate.snapshot, local: CameraAssistance.permissions, canvas: canvas)
        }

        let context = CIContext()
        let bright = CIImage(color: CIColor(red: 0.1, green: 0.4, blue: 0.7))
            .cropped(to: .init(x: 0, y: 0, width: 1280, height: 960))
        let dark = CIImage(color: CIColor(red: 0.01, green: 0.02, blue: 0.01))
            .cropped(to: .init(x: 0, y: 0, width: 480, height: 640))
        let horizontal = UUID()
        let portrait = UUID()
        try permissions(.view, canvas: 0)
        try stage.receive(SessionCameraControl(.started, horizontal).message())
        try stage.receive(SessionCameraFrame.message(SessionCameraFrame.encode(bright, using: context)!, id: horizontal))
        require(stage.image?.width == 640 && stage.image?.height == 480, "live frame dimensions incorrect")
        let ack = try SessionCameraControl.decode(outgoing.last!)
        require(ack.id == horizontal && ack.action == .ready, "acknowledgement attached to wrong stream")
        stage.annotate(at: .init(x: 2, y: 2), size: .init(width: 10, height: 10))
        require(outgoing.last?.kind == .cameraControl, "live frame permitted annotations")

        try stage.receive(SessionCameraControl(.stopped, horizontal).message())
        try permissions([.view, .annotate, .talkToHost, .talkToViewer], canvas: 1)
        try stage.receive(SessionCameraControl(.started, portrait).message())
        try stage.receive(SessionCameraFrame.message(SessionCameraFrame.encode(bright, using: context)!, id: horizontal))
        try stage.receive(SessionCameraFrame.message(Data([0, 1, 2]), id: portrait))
        require(stage.image == nil, "stale or malformed frame displayed after switching streams")
        let portraitJPEG = SessionCameraFrame.encode(dark, using: context)!
        try stage.receive(SessionCameraFrame.message(portraitJPEG, id: portrait))
        require(stage.frozen && stage.image?.width == 480 && stage.image?.height == 640 && stage.mayTalk,
                "frozen portrait/low-light frame or negotiated voice unavailable")

        stage.voiceConsent = false
        require(!stage.mayTalk && stage.voiceOffered && stage.frozen && stage.image != nil,
                "local voice refusal changed the frozen camera view")
        stage.annotate(at: .init(x: 30, y: 10), size: .init(width: 60, height: 40))
        let annotation = outgoing.last!
        let effects = try receiver.receive(annotation, now: 100)
        guard case let .draw(points) = effects.first else { fatalError("phone rejected frozen mark") }
        require(points == [.init(id: 0, x: 5000, y: 2500)], "incorrect frozen-frame coordinates")
        let duplicate = try receiver.receive(annotation, now: 200)
        require(duplicate.isEmpty, "duplicate annotation accepted")
        stage.clearMarks()
        let clearing = try receiver.receive(outgoing.last!, now: 250)
        require(clearing.count == 1 && stage.marks.isEmpty, "clear did not reach both endpoints")

        stage.voiceConsent = true
        require(stage.mayTalk && !stage.talk.transmitting, "voice regrant started without a new press")
        try permissions(.view, canvas: 0)
        try stage.receive(SessionCameraControl(.stopped, portrait).message())
        let rejected = try receiver.receive(annotation, now: 300)
        require(stage.streamStopped && stage.image == nil && stage.marks.isEmpty && rejected.isEmpty && !stage.mayTalk,
                "revoke retained image, annotation or voice")
        try stage.receive(SessionCameraFrame.message(portraitJPEG, id: portrait))
        require(stage.image == nil, "frame survived stopped stream")
        require(CameraAssistance.scannedCode("quietdesk-assist:ABCD2345EFGH6789") == "ABCD2345EFGH6789",
                "ASCII invitation QR failed")
        require(CameraAssistance.scannedCode("quietdesk-assist:ＡBCD2345EFGH6789") == nil,
                "non-ASCII invitation QR accepted")
        try await Task.sleep(for: .milliseconds(5300))
        require(timedOut && stage.image == nil, "silent connection loss failed to stop")
        print("PASS synthetic camera JPEG, stream isolation, frozen marks, clear, revoke, timeout, voice grants and ASCII/Wire compatibility")
    }

    static func require(_ value: @autoclosure () -> Bool, _ message: String) {
        guard value() else { fatalError(message) }
    }
}
