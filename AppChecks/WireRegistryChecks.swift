import Foundation
import QuietDeskCore

struct WireSamples: Codable, Equatable {
    let legacyHello: [UInt8]
    let unknownFieldHello: [UInt8]
    let legacyFirstFrame: [UInt8]
    let legacyAcknowledgement: [UInt8]
    let offer: [UInt8]

    private static func fixtureHello(name: String = "RWP-01") -> Hello {
        Hello(name: name, width: 32, height: 32, settings: .init(longestEdge: 1920, framesPerSecond: 30, megabits: 8),
              canControl: false, inputActions: nil, clipboardSync: nil, liveSettings: nil,
              controlStatusUpdates: nil, extendedVideoSettings: nil)
    }

    static func checkHelloLimit() throws {
        let baseline = try Wire.json(.hello, fixtureHello(name: ""))
        let maximumName = String(repeating: "a", count: Wire.maximumControlBytes - baseline.payload.count)
        let announcement = try fixtureHello(name: maximumName).announceCapabilities()
        let legacy = try Wire.readJSON(Hello.self, announcement.message.payload)
        try checkWire(legacy.name == maximumName && !announcement.advertised && legacy.capabilityNegotiationV1 == nil,
                      "The capability advertisement displaced a valid legacy Hello")
    }

    static func swift(firstFrame: VideoPacket) throws -> Self {
        let hello = fixtureHello()
        let sorted = JSONEncoder()
        sorted.outputFormatting = .sortedKeys
        let payload = try sorted.encode(hello)
        guard var future = try JSONSerialization.jsonObject(with: payload) as? [String: Any] else {
            throw DeskError.invalid("Could not generate the Hello fixture")
        }
        future["futureExample"] = true
        let futurePayload = try JSONSerialization.data(withJSONObject: future, options: [.sortedKeys])
        var acknowledgement = Data()
        acknowledgement.put(firstFrame.sequence)
        return try Self(legacyHello: Array(Message(.hello, payload).framed()),
                        unknownFieldHello: Array(Message(.hello, futurePayload).framed()),
                        legacyFirstFrame: Array(Message(.video, firstFrame.encode()).framed()),
                        legacyAcknowledgement: Array(Message(.acknowledgement, acknowledgement).framed()),
                        offer: Array(SessionCapabilities.viewer(hostAdvertised: true, local: [.textChat]).initialOffer()!.framed()))
    }

    static func read(_ file: URL) throws -> Self {
        try JSONDecoder().decode(Self.self, from: Data(contentsOf: file))
    }

    func check() throws {
        for bytes in [legacyHello, unknownFieldHello] {
            let message = try Self.decode(bytes, kind: .hello)
            let hello = try Wire.readJSON(Hello.self, message.payload)
            try hello.validate()
            try checkWire(hello.name == "RWP-01" && hello.canControl == false && hello.clipboardSync == nil
                          && hello.capabilityNegotiationV1 == nil, "Legacy Hello changed")
        }
        let frame = try VideoPacket.decode(Self.decode(legacyFirstFrame, kind: .video).payload)
        try checkWire(frame.codec == .h264 && frame.hasParameterSets, "Missing legacy H.264 keyframe")
        var acknowledgement = ByteReader(try Self.decode(legacyAcknowledgement, kind: .acknowledgement).payload)
        let sequence: UInt32 = try acknowledgement.take()
        try checkWire(sequence == frame.sequence && acknowledgement.remaining == 0, "Legacy first-frame credit changed")
        try checkWire(try Self.decode(offer, kind: .capabilityOffer).payload == Data([0, 1]), "Text chat capability number changed")
    }

    private static func decode(_ bytes: [UInt8], kind: MessageKind) throws -> Message {
        var reader = ByteReader(Data(bytes))
        let size: UInt32 = try reader.take()
        try checkWire(size == reader.remaining, "Unexpected frame length")
        let message = try Wire.decodeBody(reader.bytes(Int(size)))
        try checkWire(message.kind == kind, "Unexpected frame kind")
        return message
    }
}

private func checkWire(_ condition: @autoclosure () throws -> Bool, _ reason: String) throws {
    guard try condition() else { throw DeskError.invalid(reason) }
}

struct CapabilityVector: Decodable {
    let name: String
    let enabled: Bool
    let offers: [[UInt8]]
    let error: CapabilityNegotiationError?
    let negotiated: [UInt16]
    let authorizations: [Authorization]

    struct Authorization: Decodable {
        let viewerAllows: Bool
        let hostAllows: Bool
        let permitsChat: Bool
    }

    func check() throws {
        var session = SessionCapabilities.viewer(hostAdvertised: enabled, local: [.textChat])
        var actual: CapabilityNegotiationError?
        do {
            for payload in offers { try session.receive(Data(payload)) }
        } catch let error as CapabilityNegotiationError {
            actual = error
        }
        try checkWire(actual == error, "\(name): unexpected error")
        try checkWire(session.negotiated.map(\.rawValue).sorted() == negotiated, "\(name): unexpected intersection")
        for authorization in authorizations {
            try checkWire(session.permits(.textChat, hostAllows: authorization.hostAllows, viewerAllows: authorization.viewerAllows) == authorization.permitsChat,
                          "\(name): capability influenced chat consent")
        }
    }
}
