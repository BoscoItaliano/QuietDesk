import Foundation
import QuietDeskCore

@main
struct SessionToolsProtocolChecks {
    static let sessionID = UUID(uuidString: "01020304-0506-4708-890a-0b0c0d0e0f10")!

    static func negotiate(_ local: Set<SessionCapability>) throws -> (SessionCapabilities, SessionCapabilities) {
        var host = SessionCapabilities.host(local: local)
        var viewer = SessionCapabilities.viewer(hostAdvertised: true, local: local)
        let reply = try host.receive(viewer.initialOffer()!.payload)!
        try viewer.receive(reply.payload)
        return (host, viewer)
    }

    static func golden(_ name: String, _ outbound: Message) throws -> Message {
        let root = URL(fileURLWithPath: "protocol/fixtures/rwp-18")
        let swift = root.appendingPathComponent("swift/" + name + ".bin")
        let frame = try outbound.framed()
        if ProcessInfo.processInfo.environment["QUIETDESK_UPDATE_RWP18"] == "1" {
            try frame.write(to: swift)
        }
        let swiftGolden = try MessageFrame.read(swift)
        let rustGolden = try MessageFrame.read(root.appendingPathComponent("rust/" + name + ".bin"))
        precondition(swiftGolden.kind == outbound.kind && rustGolden.kind == outbound.kind)
        let payload = try JSONSerialization.jsonObject(with: outbound.payload) as! NSDictionary
        let fixture = try JSONSerialization.jsonObject(with: swiftGolden.payload) as! NSDictionary
        precondition(payload.isEqual(to: fixture as! [AnyHashable: Any]), name)
        return rustGolden
    }

    static func main() throws {
        let (host, viewer) = try negotiate([.sessionPermissions])
        let owner = SessionPermissionBinding(sessionID: sessionID, actorID: "owner", targetID: "host")
        let guest = SessionPermissionBinding(actorID: "guest", targetID: "host")
        let first = SessionPermissionGate(binding: owner, permissions: [.view, .input, .filesToViewer])
        let second = SessionPermissionGate(binding: guest, permissions: [.view])
        let stale = first.authorize(.input, for: owner)!
        precondition(second.authorize(.view, for: owner) == nil)
        precondition(second.authorize(.input, for: guest) == nil)
        precondition(second.authorize(.view, for: guest) != nil)
        let snapshot = try golden("sessionPermissions", first.snapshot.message(using: host)!)
        var mirror = SessionPermissionMirror()
        try mirror.receive(snapshot, using: viewer)
        precondition(mirror.snapshot == first.snapshot)
        let legacy = try first.snapshot.message(using: .viewer(hostAdvertised: false))
        precondition(legacy == nil)
        let published = DispatchSemaphore(value: 0)
        DispatchQueue.global().async {
            first.replace([.view])
            published.signal()
        }
        published.wait()
        let ran = first.perform(stale, requiring: .input) { preconditionFailure("stale input executed") }
        precondition(!ran)
        let removed = try mirror.receive(first.snapshot.message(using: host)!, using: viewer)
        precondition(removed == [.input, .filesToViewer])
        do {
            try mirror.receive(snapshot, using: viewer)
            preconditionFailure("old snapshot accepted")
        } catch SessionPermissionError.stale {}
        first.replace([.view, .input])
        precondition(!first.perform(stale, requiring: .input) {})
        let current = first.authorize(.input, for: owner)!
        precondition(first.perform(current, requiring: .input) {})
        precondition(!first.perform(current, requiring: .filesToViewer) {})
        first.end()
        precondition(second.authorize(.view, for: guest) != nil && !first.perform(current, requiring: .input) {})
        let expired = SessionPermissionGate(binding: guest, permissions: [.view], deadline: .now - .seconds(1))
        precondition(expired.authorize(.view, for: guest) == nil)
        try checkChat()
        print("Swift isolated session tools passed")
    }
    static func checkChat() throws {
        let (hostCaps, viewerCaps) = try negotiate([.sessionPermissions, .textChat])
        var host = SessionChat(sessionID: sessionID, capabilities: hostCaps)!
        var viewer = SessionChat(sessionID: sessionID, capabilities: viewerCaps)!
        let now = ContinuousClock.now
        let viewerConsent = try viewer.setConsent(true)
        let beforeConsent = try viewer.send("premature", now: now)
        precondition(beforeConsent == nil)
        let hostConsent = try host.setConsent(true)
        _ = try host.receive(viewerConsent, now: now)
        _ = try viewer.receive(hostConsent, now: now)
        do {
            _ = try viewer.send(String(repeating: "雪", count: 342), now: now)
            preconditionFailure("oversized chat accepted")
        } catch DeskError.invalid {}
        let first = try viewer.send("SYNTHETIC 双向", now: now)!
        let foreign = try golden("textChat", first)
        let delivered = try host.receive(foreign, now: now)
        precondition(delivered == .text("SYNTHETIC 双向"))
        let throttled = try viewer.send("rate", now: now)
        precondition(throttled == nil)
        let late = try viewer.send("late", now: now + .seconds(1))!
        let withdrawn = try host.setConsent(false)
        _ = try viewer.receive(withdrawn, now: now)
        _ = try host.setConsent(true)
        let lateDelivery = try host.receive(late, now: now + .seconds(1))
        precondition(lateDelivery == nil)
        viewer.resetConsent()
        host.resetConsent()
        _ = try host.receive(viewer.setConsent(true), now: now)
        _ = try viewer.receive(host.setConsent(true), now: now)
        let duplicate = try host.receive(first, now: now + .seconds(2))
        precondition(duplicate == nil)
        let oversizedPacket = Message(.sessionChat, Data(repeating: 0x20, count: Wire.maximumControlBytes + 1))
        do {
            _ = try host.receive(oversizedPacket)
            preconditionFailure("oversized wire frame accepted")
        } catch DeskError.invalid {}
    }

}

private enum MessageFrame {
    static func read(_ url: URL) throws -> Message {
        let frame = try Data(contentsOf: url)
        var reader = ByteReader(frame)
        let length: UInt32 = try reader.take()
        precondition(reader.remaining == length)
        return try Wire.decodeBody(Data(frame.dropFirst(4)))
    }
}
