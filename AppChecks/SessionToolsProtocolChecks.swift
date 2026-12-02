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
        print("Swift isolated session tools passed")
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
