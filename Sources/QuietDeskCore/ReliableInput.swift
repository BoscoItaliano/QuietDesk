import Foundation

// Keys, clicks and scrolls over the media datagram path: each input carries a sequence, the host
// acknowledges the highest one it applied in order, and the viewer repeats what is unacknowledged.
// The same sequenced inputs travel on the control connection whenever the datagram path is unfit.

public enum ReliableInputDatagram {
    /// Each input is a big-endian length followed by its JSON.
    public static func encode(_ inputs: [Data]) -> Data {
        var data = Data()
        for input in inputs { data.put(UInt16(input.count)); data.append(input) }
        return data
    }

    public static func decode(_ data: Data) throws -> [RemoteInput] {
        var reader = ByteReader(data), inputs: [RemoteInput] = []
        while reader.remaining > 0 {
            let length: UInt16 = try reader.take()
            let input = try Wire.readJSON(RemoteInput.self, Data(try reader.bytes(Int(length))))
            try input.validate()
            guard input.reliableSequence != nil, input.kind != .switchInputSource else {
                throw DeskError.invalid("可靠输入数据报无效")
            }
            inputs.append(input)
        }
        guard !inputs.isEmpty else { throw DeskError.invalid("可靠输入数据报无效") }
        return inputs
    }

    public static func encodeAcknowledgement(_ sequence: UInt64) -> Data {
        var data = Data(); data.put(sequence); return data
    }

    public static func decodeAcknowledgement(_ data: Data) throws -> UInt64 {
        guard data.count == 8 else { throw DeskError.invalid("可靠输入确认无效") }
        var reader = ByteReader(data)
        return try reader.take()
    }
}

/// Viewer side. Not thread-safe; the media session drives it on its queue.
public struct ReliableInputSender {
    public enum Output: Equatable {
        case datagram(Data)
        /// An encoded `RemoteInput` for the control connection.
        case control(Data)
    }

    private struct Entry {
        let sequence: UInt64
        let data: Data
        let firstSent: TimeInterval
        var lastSent: TimeInterval
        var repeated = false
    }

    public static let initialCooldown: TimeInterval = 5
    public static let maximumCooldown: TimeInterval = 60
    private static let maximumUnacknowledged = 128
    private static let maximumDatagramsPerSend = 3

    private let maximumDatagramBytes: Int
    private var nextSequence: UInt64 = 1
    private var unacknowledged: [Entry] = []
    private var controlUntil: TimeInterval?
    private var cooldown = ReliableInputSender.initialCooldown
    private var healthySince: TimeInterval?
    // True for an input that was acknowledged only after being repeated.
    private var samples: [Bool] = []
    /// Whether the next input leaves on the datagram path.
    public private(set) var usesDatagrams = false

    public init(maximumDatagramBytes: Int) { self.maximumDatagramBytes = maximumDatagramBytes }

    public var pendingCount: Int { unacknowledged.count }

    public mutating func send(_ input: RemoteInput, now: TimeInterval, datagramsAvailable: Bool) throws -> [Output] {
        var input = input
        input.reliableSequence = nextSequence
        let data = try JSONEncoder().encode(input)
        nextSequence += 1
        refresh(now: now, datagramsAvailable: datagramsAvailable)
        // An input too large for one datagram follows everything before it on the control connection.
        guard usesDatagrams, data.count + 2 <= maximumDatagramBytes else { return handOff() + [.control(data)] }
        unacknowledged.append(Entry(sequence: input.reliableSequence!, data: data, firstSent: now, lastSent: now))
        if unacknowledged.count > Self.maximumUnacknowledged { return fallBack(now: now) }
        return datagrams(now: now)
    }

    public mutating func acknowledge(_ sequence: UInt64, now: TimeInterval) -> [Output] {
        guard sequence < nextSequence else { return [] }
        let settled = unacknowledged.prefix { $0.sequence <= sequence }
        guard !settled.isEmpty else { return [] }
        samples.append(contentsOf: settled.map(\.repeated))
        if samples.count > 30 { samples.removeFirst(samples.count - 30) }
        unacknowledged.removeFirst(settled.count)
        if samples.count >= 10, Double(samples.filter { $0 }.count) / Double(samples.count) >= 0.3 { return fallBack(now: now) }
        if let since = healthySince, now - since >= 30 { cooldown = Self.initialCooldown }
        return []
    }

    public mutating func tick(now: TimeInterval, datagramsAvailable: Bool, roundTrip: TimeInterval) -> [Output] {
        refresh(now: now, datagramsAvailable: datagramsAvailable)
        guard let oldest = unacknowledged.first else { return [] }
        // The path went away without being lossy: move over without a penalty.
        guard datagramsAvailable else { return handOff() }
        if now - oldest.firstSent >= max(0.3, roundTrip * 6) { return fallBack(now: now) }
        let timeout = min(0.2, max(0.02, roundTrip * 1.5 + 0.01))
        guard now - oldest.lastSent >= timeout else { return [] }
        for index in unacknowledged.indices where now - unacknowledged[index].lastSent >= timeout {
            unacknowledged[index].repeated = true
        }
        return datagrams(now: now)
    }

    /// Moves everything unacknowledged to the control connection, ahead of a message that must follow it there.
    public mutating func handOff() -> [Output] {
        let outputs = unacknowledged.map { Output.control($0.data) }
        unacknowledged.removeAll()
        return outputs
    }

    private mutating func refresh(now: TimeInterval, datagramsAvailable: Bool) {
        if let until = controlUntil, now >= until { controlUntil = nil }
        let next = datagramsAvailable && controlUntil == nil
        if next, !usesDatagrams { healthySince = now }
        if !next { healthySince = nil }
        usesDatagrams = next
    }

    private mutating func fallBack(now: TimeInterval) -> [Output] {
        controlUntil = now + cooldown
        cooldown = min(Self.maximumCooldown, cooldown * 2)
        samples.removeAll(); healthySince = nil; usesDatagrams = false
        return handOff()
    }

    // Every send repeats what is still unacknowledged, so one lost datagram rarely costs a timeout.
    private mutating func datagrams(now: TimeInterval) -> [Output] {
        var outputs: [Output] = [], batch: [Data] = [], bytes = 0
        for index in unacknowledged.indices {
            let size = unacknowledged[index].data.count + 2
            if bytes + size > maximumDatagramBytes {
                outputs.append(.datagram(ReliableInputDatagram.encode(batch)))
                batch.removeAll(); bytes = 0
                if outputs.count == Self.maximumDatagramsPerSend { return outputs }
            }
            batch.append(unacknowledged[index].data); bytes += size
            unacknowledged[index].lastSent = now
        }
        if !batch.isEmpty { outputs.append(.datagram(ReliableInputDatagram.encode(batch))) }
        return outputs
    }
}

/// Host side: applies sequenced inputs once and in order, whichever connection brought them.
public final class ReliableInputReceiver: @unchecked Sendable {
    private static let window: UInt64 = 256
    private let lock = NSLock()
    private var applied: UInt64 = 0
    private var waiting: [UInt64: RemoteInput] = [:]

    public init() {}

    /// The highest sequence applied without a gap.
    public var acknowledged: UInt64 { lock.withLock { applied } }

    /// `deliver` runs under the receiver's lock so two connections cannot interleave their inputs.
    public func accept(_ input: RemoteInput, deliver: (RemoteInput) -> Void) {
        guard let sequence = input.reliableSequence else { return }
        lock.withLock {
            guard sequence > applied, sequence - applied <= Self.window else { return }
            waiting[sequence] = input
            while let next = waiting.removeValue(forKey: applied + 1) {
                applied += 1
                deliver(next)
            }
        }
    }
}
