import Foundation

public struct MediaBufferLimits: Sendable {
    public static let legacyFrameWindow = 3
    public static let receiveFrameWindow = 6
    public static let maximumDynamicFrameWindow = 24

    public static func recommendedFrameWindow(framesPerSecond: Int, roundTripSeconds: TimeInterval? = nil) -> Int {
        let fps = max(1, min(240, framesPerSecond))
        let baseline = fps > 60 ? 8 : fps >= 60 ? Self.receiveFrameWindow : 4
        guard let rtt = roundTripSeconds, rtt.isFinite, rtt > 0 else { return baseline }
        let bdp = Int(ceil(Double(fps) * min(1.0, rtt) * 1.5)) + 3
        return min(Self.maximumDynamicFrameWindow, max(baseline, bdp))
    }

    public let maximumFrameBytes: Int
    public let maximumBufferedBytes: Int
    public let maximumFrames: Int
    public let frameTimeToLive: TimeInterval
    public let keyFrameTimeToLive: TimeInterval
    // Optional decode/confirmation budget after full receipt; nil preserves the delivery deadline.
    public let completedFrameTimeToLive: TimeInterval?
    public let reorderDelay: TimeInterval
    public let nackInterval: TimeInterval
    public let acknowledgementRepeatInterval: TimeInterval
    public let maximumRepairRounds: Int
    // A keyframe is the recovery itself. One that a full queue or a loss burst left incomplete after two
    // rounds would otherwise wait out its deadline and be sent again whole; while the deadline allows,
    // asking again for what is still missing is the cheaper way.
    public let maximumKeyFrameRepairRounds: Int
    public let repairSafetyMargin: TimeInterval
    public var maximumConcurrentDecodes: Int
    // Live UDP only. IDRs, reference refreshes and callers using custom
    // repair limits retain their existing retransmission budgets.
    package var udpPacing: VideoSendPacing?
    fileprivate static let largePredictionFragments = 2 * BlockFECPlanner.maximumBlockDataCount
    fileprivate static let maximumPacedLifetime: TimeInterval = 1.5
    fileprivate var predictionRepairGrace: TimeInterval { min(0.125, frameTimeToLive / 2) }
    // Match the outer media transaction. A slow IDR may take longer than
    // five seconds, but must never keep a dead transaction alive.
    static let transactionLifetime: TimeInterval = 8
    fileprivate var subMegabitPacketTime: TimeInterval? {
        guard let rate = udpPacing?.bytesPerSecond, rate > 0, rate < 125_000 else { return nil }
        return Double(MediaFragment.maximumDatagramBytes + 1) / rate
    }

    public init(maximumFrameBytes: Int = MediaFrame.maximumPacketBytes,
                maximumBufferedBytes: Int = 32 * 1_024 * 1024, maximumFrames: Int = Self.legacyFrameWindow,
                frameTimeToLive: TimeInterval = 0.15, keyFrameTimeToLive: TimeInterval = 2.0,
                reorderDelay: TimeInterval = 0.003,
                nackInterval: TimeInterval = 0.01, acknowledgementRepeatInterval: TimeInterval = 0.02,
                maximumRepairRounds: Int = 2, repairSafetyMargin: TimeInterval = 0.005,
                completedFrameTimeToLive: TimeInterval? = nil, maximumKeyFrameRepairRounds: Int = 6,
                maximumConcurrentDecodes: Int = 1) {
        self.maximumFrameBytes = maximumFrameBytes
        self.maximumBufferedBytes = maximumBufferedBytes
        self.maximumFrames = maximumFrames
        self.frameTimeToLive = frameTimeToLive
        self.keyFrameTimeToLive = keyFrameTimeToLive
        self.completedFrameTimeToLive = completedFrameTimeToLive
        self.reorderDelay = reorderDelay
        self.nackInterval = nackInterval
        self.acknowledgementRepeatInterval = acknowledgementRepeatInterval
        self.maximumRepairRounds = maximumRepairRounds
        self.maximumKeyFrameRepairRounds = maximumKeyFrameRepairRounds
        self.repairSafetyMargin = repairSafetyMargin
        self.maximumConcurrentDecodes = maximumConcurrentDecodes
    }

    fileprivate func validate() throws {
        guard (1...MediaFrame.maximumPacketBytes).contains(maximumFrameBytes), maximumBufferedBytes > 0,
              (1...64).contains(maximumFrames), frameTimeToLive.isFinite, frameTimeToLive > 0,
              keyFrameTimeToLive.isFinite, keyFrameTimeToLive > 0,
              completedFrameTimeToLive.map({ $0.isFinite && $0 > 0 }) ?? true,
              reorderDelay.isFinite, reorderDelay >= 0, reorderDelay < min(frameTimeToLive, keyFrameTimeToLive),
              nackInterval.isFinite, nackInterval > 0,
              acknowledgementRepeatInterval.isFinite, acknowledgementRepeatInterval > 0,
              (0...16).contains(maximumRepairRounds), (0...16).contains(maximumKeyFrameRepairRounds),
              (1...4).contains(maximumConcurrentDecodes),
              repairSafetyMargin.isFinite, repairSafetyMargin >= 0 else {
            throw DeskError.invalid("媒体缓存或时限配置无效")
        }
    }
}

public enum MediaReceiveEvent: Sendable {
    case frameReady(MediaFrame)
    case feedback(MediaFeedback)
    case recoveryRequired(MediaFrameHeader)
}

// Call on one media queue, and only after transport authentication. Epoch changes are local decisions.
// Share of UDP video fragments that missed the reorder window over the last few seconds. It describes
// the video path only: TCP retransmits inside the system and whole frames never seen are not counted.
public struct MediaLossWindow: Sendable {
    public static let span: TimeInterval = 5
    public static let minimumFragments = 20
    private var entries: [(at: TimeInterval, settled: Int, lost: Int)] = []

    public init() {}

    public mutating func add(settled: Int, lost: Int, at now: TimeInterval) {
        guard now.isFinite, settled > 0 else { return }
        entries.append((now, settled, min(max(0, lost), settled)))
    }

    public mutating func fraction(at now: TimeInterval) -> Double? {
        entries.removeAll { now - $0.at > Self.span }
        let settled = entries.reduce(0) { $0 + $1.settled }
        guard settled >= Self.minimumFragments else { return nil }
        return Double(entries.reduce(0) { $0 + $1.lost }) / Double(settled)
    }

    public mutating func reset() { entries.removeAll() }
}

public final class MediaFrameReassembler {
    public private(set) var stream: MediaStreamID
    public private(set) var requiresRecovery = false
    public private(set) var bufferedBytes = 0
    public var pendingFrameCount: Int { assemblies.count }
    package var recoveryProgress: (received: Int, total: Int)? {
        guard let first = assemblies[1], first.header.isIDR else { return nil }
        return (first.receivedCount, first.fragmentCount)
    }
    var hasIncompleteRepair: Bool {
        if let assembly = assemblies[expectedFrameID] {
            return assembly.frame == nil && assembly.lastNackAt != nil
                && (assembly.exposedCount == assembly.fragmentCount || assembly.requestedThroughTail)
        }
        return missingFrames[expectedFrameID]?.requested == true
    }
    private var limits: MediaBufferLimits
    private let clock: () -> TimeInterval
    private var lastNow: TimeInterval
    private var expectedFrameID: UInt64
    private var waitingForFirstIDR = true
    private var inFlightDecodes: [MediaFrameHeader] = []
    private var completedDecodes: Set<MediaFrameHeader> = []
    private var gapStartedAt: TimeInterval?
    private struct MissingFrame {
        let firstSeenAt: TimeInterval
        var lastNackAt: TimeInterval?
        var requested = false
    }
    private var missingFrames: [UInt64: MissingFrame] = [:]
    private var assemblies: [UInt64: Assembly] = [:]
    private var lastDecoded: MediaFrameHeader?
    private var lastAcknowledgementAt: TimeInterval?
    // Fragments of finished UDP frames, and how many of them missed the reorder window: requested
    // again or never arrived. Complete TCP envelopes are not fragments and are never counted.
    private var settledFragments = 0
    private var lateFragments = 0
    var onSettledFragments: ((_ settled: Int, _ lost: Int) -> Void)?

    // Interleaving exposes holes at block parity, often the very instant
    // they are repaired. Keep only their indices through the reorder window,
    // even if the picture has already been delivered to the decoder.
    private struct RecoveredFrame {
        let count: Int
        let late: Int
        let deadline: TimeInterval
        var originals: [Int: TimeInterval]
    }
    private var recoveredFrames: [MediaFrameHeader: RecoveredFrame] = [:]

    private final class Assembly {
        let header: MediaFrameHeader
        let totalBytes: Int
        let fragmentCount: Int
        let fragmented: Bool
        let firstReceivedAt: TimeInterval
        var lastProgressAt: TimeInterval
        var lastNackAt: TimeInterval?
        var requestedThroughTail = false
        // Completed with a retransmission, a NACK in flight or FEC rather than by plain arrival.
        var repaired = false
        private(set) var interleaved = false
        private var successorAt: TimeInterval?
        private var groupStart = 0
        private var nextGroup: (block: Int, index: Int)?
        var recoveredEarly: [Int: TimeInterval] = [:]
        var firstOriginal: (sent: UInt64, arrived: TimeInterval)?
        var lastOriginal: (sent: UInt64, arrived: TimeInterval)?
        var bytes: Data
        var received: [Bool]
        var late: [Bool]
        var receivedCount = 0
        private(set) var exposedCount = 0
        struct FECBlock {
            let blockStart: Int
            let blockDataCount: Int
            let parityCount: Int
            var parityPayloads: [Int: Data] = [:]
        }
        private var firstMissingIndex = 0
        private var missingSince: [Int: TimeInterval] = [:]
        var parityPayload: Data?
        var fecBlocks: [Int: FECBlock] = [:]
        var frame: MediaFrame?
        var completedAt: TimeInterval?
        var onConfirmed: (() -> Void)?

        init(_ fragment: MediaFragment, now: TimeInterval) {
            header = fragment.header
            totalBytes = fragment.frameBytes
            fragmentCount = Int(fragment.fragmentCount)
            fragmented = true
            firstReceivedAt = now
            lastProgressAt = now
            bytes = Data(count: totalBytes)
            received = Array(repeating: false, count: fragmentCount)
            late = Array(repeating: false, count: fragmentCount)
        }

        init(_ parity: MediaFrameParity, now: TimeInterval) {
            header = parity.header
            totalBytes = parity.frameBytes
            fragmentCount = Int(parity.fragmentCount)
            fragmented = true
            firstReceivedAt = now
            lastProgressAt = now
            bytes = Data(count: totalBytes)
            received = Array(repeating: false, count: fragmentCount)
            late = Array(repeating: false, count: fragmentCount)
            parityPayload = parity.parityPayload
            exposeFragments(upTo: fragmentCount, at: now)
        }

        init(_ shard: MediaFrameFECShard, now: TimeInterval) {
            header = shard.header
            totalBytes = shard.frameBytes
            fragmentCount = Int(shard.fragmentCount)
            fragmented = true
            firstReceivedAt = now
            lastProgressAt = now
            bytes = Data(count: totalBytes)
            received = Array(repeating: false, count: fragmentCount)
            late = Array(repeating: false, count: fragmentCount)
            let start = Int(shard.blockStart)
            let dataCount = Int(shard.blockDataCount)
            var block = FECBlock(blockStart: start, blockDataCount: dataCount, parityCount: Int(shard.parityCount))
            block.parityPayloads[Int(shard.parityIndex)] = shard.parityPayload
            fecBlocks[start] = block
            exposeFragments(upTo: start + dataCount, at: now)
        }

        init(_ frame: MediaFrame, bytes: Data, now: TimeInterval) {
            header = frame.header
            totalBytes = bytes.count
            fragmentCount = (bytes.count + MediaFragment.maximumPayloadBytes - 1) / MediaFragment.maximumPayloadBytes
            fragmented = false
            firstReceivedAt = now
            lastProgressAt = now
            self.bytes = bytes
            received = Array(repeating: true, count: fragmentCount)
            late = Array(repeating: false, count: fragmentCount)
            receivedCount = fragmentCount
            exposedCount = fragmentCount
            firstMissingIndex = fragmentCount
            self.frame = frame
            completedAt = now
        }

        // Each newly exposed gap starts its own timer.
        func exposeFragments(upTo end: Int, at now: TimeInterval) {
            guard end > exposedCount else { return }
            for index in exposedCount..<end where !received[index] { missingSince[index] = now }
            exposedCount = end
        }

        func observeInterleavedOriginal(_ index: Int, at now: TimeInterval) {
            if !interleaved {
                interleaved = true
                nextGroup = BlockFECPlanner.nextInterleavedGroup(after: 0, fragmentCount: fragmentCount)
            }
            // All parity for an earlier group has left the pacer, even if
            // none of it arrived. Start any missing timers once, without
            // exposing the current group or restarting an existing timer.
            while let next = nextGroup, index >= next.index {
                exposeBlock(start: groupStart, count: next.index - groupStart, at: now)
                groupStart = next.index
                nextGroup = BlockFECPlanner.nextInterleavedGroup(after: next.block, fragmentCount: fragmentCount)
            }
        }

        func exposeBlock(start: Int, count: Int, at now: TimeInterval) {
            guard interleaved else { exposeFragments(upTo: start + count, at: now); return }
            // A shorter block can send parity before its neighbours. Start
            // only its own timers, leaving the others time for their parity.
            for index in start..<(start + count) where !received[index] && missingSince[index] == nil {
                missingSince[index] = now
            }
            exposedCount = max(exposedCount, start + count)
        }

        func markReceived(_ index: Int, at now: TimeInterval, reorderDelay: TimeInterval, viaFEC: Bool = false) {
            let since = missingSince.removeValue(forKey: index)
            if let since, now >= since + reorderDelay { late[index] = true }
            else if viaFEC && interleaved { recoveredEarly[index] = (since ?? now) + reorderDelay }
            received[index] = true
            receivedCount += 1
            // A later column is still in the pacer. The group's parity (or
            // the normal idle-tail timeout if it was lost) exposes its holes.
            if !interleaved { exposeFragments(upTo: index + 1, at: now) }
            while firstMissingIndex < fragmentCount, received[firstMissingIndex] { firstMissingIndex += 1 }
            lastProgressAt = now
        }

        var nearlyComplete: Bool { receivedCount * 5 >= fragmentCount * 4 }

        private func waitingForColumns(_ pacing: VideoSendPacing, limits: MediaBufferLimits) -> Bool {
            guard interleaved, !header.isIDR, !nearlyComplete else { return false }
            if pacing.bytesPerSecond <= VideoSendPacing(megabits: 2).bytesPerSecond { return true }
            // A rate drop can make a large delta outlast a whole frame TTL.
            // Only wait behind an active group with another group to follow.
            // An advertised size alone cannot buy the extra idle time.
            return nextGroup != nil && receivedCount >= MediaBufferLimits.largePredictionFragments
                && Double(totalBytes) > limits.frameTimeToLive * pacing.bytesPerSecond
        }

        private func tailRepairAt(_ limits: MediaBufferLimits) -> TimeInterval {
            let idle = max(limits.reorderDelay, limits.nackInterval)
            // At 195 kbps a single packet takes 45 ms. Do not request
            // unsent originals on the 10 ms repair timer, even at the tail.
            // Holes exposed by later fragments still use reorderDelay.
            if let interval = limits.subMegabitPacketTime {
                return lastProgressAt + max(idle, min(0.25, 3 * interval))
            }
            // At low rates a lost burst can silence the pacer for longer
            // than one NACK interval. Allow one four-packet burst plus two
            // packet times for progress. Exposed holes and a short final
            // tail still use their original timers.
            guard fragmentCount - receivedCount > 4, let pacing = limits.udpPacing else {
                return lastProgressAt + idle
            }
            // At 1–2 Mbps even one lost burst on the wire can outlast
            // six nominal packet times. An interleaved tail would then
            // request the outstanding columns of every block. Use the full
            // idle allowance only while most of a column can still be in
            // flight. Preserve a repair round trip for the last fifth.
            if waitingForColumns(pacing, limits: limits) {
                var wait = 0.040
                if pacing.bytesPerSecond > VideoSendPacing(megabits: 2).bytesPerSecond, !fecBlocks.isEmpty {
                    // Charge at most one actual parity shard per distinct block.
                    // Keep half of the repair grace for feedback after the gap.
                    let bytes = MediaFrameFECShard.encodedHeaderBytes + MediaFragment.maximumPayloadBytes + 1
                    let parityTime = Double(fecBlocks.count * bytes) / pacing.bytesPerSecond
                    wait += min(parityTime, max(0, limits.predictionRepairGrace / 2 - wait))
                }
                return lastProgressAt + max(idle, wait)
            }
            let interval = Double(MediaFragment.maximumDatagramBytes + 1) / pacing.bytesPerSecond
            // A repair burst can precede the lost burst in the same pacer.
            // Before the final interleaved group, leave room for both so a
            // pause does not request whole columns still on their way.
            let packets = nextGroup != nil && lastNackAt != nil ? 10.0 : 6.0
            return lastProgressAt + max(idle, min(0.040, packets * interval))
        }

        func awaitingPacedTail(at now: TimeInterval, limits: MediaBufferLimits) -> Bool {
            guard frame == nil, interleaved, fragmentCount >= MediaBufferLimits.largePredictionFragments,
                  let pacing = limits.udpPacing else { return false }
            let lowRate = pacing.bytesPerSecond <= VideoSendPacing(megabits: 2).bytesPerSecond
            guard lowRate || waitingForColumns(pacing, limits: limits) else { return false }
            // Expiry runs before hole detection. Don't discard a frame while
            // the pacer is still allowed to deliver the next column. Once at
            // least two thirds arrived, leave room for the first tail NACK
            // and its response, measured from the last unique fragment.
            if now < tailRepairAt(limits) { return true }
            return lowRate && receivedCount * 3 >= fragmentCount * 2
                && now - lastProgressAt < limits.predictionRepairGrace
        }

        func observeSuccessor(at now: TimeInterval) {
            guard interleaved, !header.isIDR, frame == nil, successorAt == nil else { return }
            successorAt = now
        }

        // Only repairs can overtake queued originals. Once the next frame
        // starts, wait for reordering instead of another full paced gap.
        // This signal never counts as progress or extends the deadline.
        private func tailNackAt(_ limits: MediaBufferLimits) -> TimeInterval {
            let idle = tailRepairAt(limits)
            guard let successorAt else { return idle }
            return min(idle, successorAt + limits.reorderDelay)
        }

        func nextRepairAt(_ limits: MediaBufferLimits) -> TimeInterval {
            let firstDeadline = missingSince[firstMissingIndex].map { $0 + limits.reorderDelay }
                ?? tailNackAt(limits)
            return max(firstDeadline, lastNackAt.map { $0 + limits.nackInterval } ?? firstDeadline)
        }

        func missingRanges(at now: TimeInterval, limits: MediaBufferLimits) -> [MediaFragmentRange] {
            let includeTail = now >= tailNackAt(limits)
            func due(_ index: Int) -> Bool {
                !received[index] && (includeTail || missingSince[index].map { now >= $0 + limits.reorderDelay } == true)
            }
            var ranges: [MediaFragmentRange] = []
            var index = firstMissingIndex
            let end = includeTail ? fragmentCount : exposedCount
            while index < end, ranges.count < MediaFeedback.maximumMissingRanges {
                if !due(index) { index += 1; continue }
                let first = index
                repeat { index += 1 } while index < end && due(index)
                ranges.append(MediaFragmentRange(first: UInt16(first), count: UInt16(index - first)))
            }
            return ranges
        }
    }

    public init(stream: MediaStreamID, firstFrameID: UInt64 = 1, limits: MediaBufferLimits = .init(),
                clock: @escaping () -> TimeInterval = { SessionClock.now }) throws {
        try limits.validate()
        let now = clock()
        guard now.isFinite, firstFrameID < UInt64.max else { throw DeskError.invalid("媒体时钟或初始帧号无效") }
        self.stream = stream
        self.expectedFrameID = firstFrameID
        self.limits = limits
        self.clock = clock
        lastNow = now
    }

    /// Returns and clears the fragment counts since the previous call.
    public func takeFragmentCounts() -> (settled: Int, lost: Int) {
        settleRecoveries(at: currentTime())
        defer { settledFragments = 0; lateFragments = 0 }
        return (settledFragments, lateFragments)
    }

    private func settleCompleted(_ assembly: Assembly, at now: TimeInterval) {
        let lost = assembly.late.lazy.filter { $0 }.count
        guard let deadline = assembly.recoveredEarly.values.max() else {
            settleFragments(assembly.fragmentCount, lost: lost)
            return
        }
        settleRecoveries(at: now)
        // A flood of tiny frames cannot grow a second unbounded receive queue.
        if recoveredFrames.count >= MediaBufferLimits.maximumDynamicFrameWindow {
            settleFragments(assembly.fragmentCount, lost: lost)
        } else {
            recoveredFrames[assembly.header] = RecoveredFrame(count: assembly.fragmentCount, late: lost,
                                                               deadline: deadline, originals: assembly.recoveredEarly)
        }
        assembly.recoveredEarly.removeAll()
    }

    private func settleRecoveries(at now: TimeInterval, retiring: Bool = false) {
        for (header, record) in recoveredFrames where retiring || now >= record.deadline {
            recoveredFrames.removeValue(forKey: header)
            let missed = record.originals.values.lazy.filter { now >= $0 }.count
            settleFragments(record.count, lost: record.late + missed)
        }
    }

    private func settleFragments(_ count: Int, lost: Int) {
        settledFragments += count
        lateFragments += lost
        onSettledFragments?(count, lost)
    }

    /// Settles unfinished frames before this reassembler is dropped. Holes below received progress,
    /// requested fragments and a stalled tail count as lost; a tail that may still be arriving does not.
    public func abandon() {
        let now = currentTime()
        settleRecoveries(at: now, retiring: true)
        for assembly in assemblies.values where assembly.fragmented && assembly.frame == nil {
            let end = now - assembly.lastProgressAt >= limits.reorderDelay ? assembly.fragmentCount : assembly.exposedCount
            settleFragments(end, lost: (0..<end).lazy.filter { !assembly.received[$0] || assembly.late[$0] }.count)
        }
        assemblies.removeAll()
        missingFrames.removeAll()
        bufferedBytes = 0
        inFlightDecodes.removeAll()
        completedDecodes.removeAll()
        gapStartedAt = nil
    }

    public func updateLimits(_ limits: MediaBufferLimits) {
        guard (try? limits.validate()) != nil else { return }
        self.limits = limits
    }

    public func replaceStream(_ stream: MediaStreamID, firstFrameID: UInt64 = 1) {
        settleRecoveries(at: currentTime(), retiring: true)
        // A fresh epoch starts at an IDR. Keep the previous valid image outside this reassembler.
        self.stream = stream
        expectedFrameID = firstFrameID
        assemblies.removeAll()
        missingFrames.removeAll()
        bufferedBytes = 0
        inFlightDecodes.removeAll()
        completedDecodes.removeAll()
        gapStartedAt = nil
        waitingForFirstIDR = true
        requiresRecovery = firstFrameID == UInt64.max
        lastDecoded = nil
        lastAcknowledgementAt = nil
    }

    /// Only a negotiated refresh on the same authenticated stream may skip a
    /// gap. Never jump the first IDR, a decode in progress or the credit window.
    package func resumeFromReference(_ header: MediaFrameHeader) -> Bool {
        guard header.stream == stream, !waitingForFirstIDR, lastDecoded != nil, inFlightDecodes.isEmpty,
              header.frameID >= expectedFrameID, header.frameID < UInt64.max,
              header.frameID - expectedFrameID <= UInt64(limits.maximumFrames) else { return false }
        abandon()
        expectedFrameID = header.frameID
        requiresRecovery = false
        return true
    }

    public func receive(_ fragment: MediaFragment, isRepair: Bool = false, interleaved: Bool = false) throws -> [MediaReceiveEvent] {
        guard fragment.header.stream == stream, !requiresRecovery else { return [] }
        let now = currentTime()
        var events = expire(at: now)
        guard !requiresRecovery else { return events }
        let index = Int(fragment.fragmentIndex)
        if !isRepair, let deadline = recoveredFrames[fragment.header]?.originals[index], now < deadline {
            recoveredFrames[fragment.header]?.originals.removeValue(forKey: index)
        }
        if fragment.header.frameID < expectedFrameID {
            if let lastDecoded { events.append(.feedback(try MediaFeedback(kind: .decoded, header: lastDecoded))) }
            return events
        }
        let distance = fragment.header.frameID - expectedFrameID
        guard distance < UInt64(limits.maximumFrames), fragment.header.frameID < UInt64.max,
              fragment.frameBytes <= limits.maximumFrameBytes else {
            return events + invalidate(at: fragment.header)
        }
        let assembly: Assembly
        var missingGap: MissingFrame?
        if let existing = assemblies[fragment.header.frameID] {
            guard existing.header == fragment.header, existing.totalBytes == fragment.frameBytes,
                  existing.fragmentCount == Int(fragment.fragmentCount) else {
                _ = invalidate(at: fragment.header)
                throw DeskError.invalid("同一媒体帧的分片元数据冲突")
            }
            assembly = existing
        } else {
            guard assemblies.count < limits.maximumFrames,
                  fragment.frameBytes <= limits.maximumBufferedBytes - bufferedBytes else {
                return events + invalidate(at: fragment.header)
            }
            missingGap = missingFrames.removeValue(forKey: fragment.header.frameID)
            assembly = Assembly(fragment, now: now)
            if missingGap?.requested == true {
                assembly.repaired = true
                if assembly.fragmentCount == 1 { assembly.requestedThroughTail = true }
            }
            assemblies[fragment.header.frameID] = assembly
            bufferedBytes += fragment.frameBytes
        }
        let start = index * MediaFragment.maximumPayloadBytes
        let range = start..<(start + fragment.payload.count)
        if assembly.received[index] {
            guard assembly.bytes.subdata(in: range) == fragment.payload else {
                _ = invalidate(at: fragment.header)
                throw DeskError.invalid("重复媒体分片内容冲突")
            }
            if !isRepair, let deadline = assembly.recoveredEarly[index], now < deadline {
                assembly.recoveredEarly.removeValue(forKey: index)
            }
        } else {
            if !isRepair, distance > 0, assembly.receivedCount == 0, let pacing = limits.udpPacing,
               pacing.bytesPerSecond <= VideoSendPacing(megabits: 2).bytesPerSecond {
                for prior in assemblies.values where prior.header.frameID < fragment.header.frameID {
                    prior.observeSuccessor(at: now)
                }
            }
            assembly.bytes.replaceSubrange(range, with: fragment.payload)
            if interleaved && !isRepair { assembly.observeInterleavedOriginal(index, at: now) }
            assembly.markReceived(index, at: now, reorderDelay: limits.reorderDelay)
            if isRepair {
                assembly.repaired = true
            } else if fragment.packetSequence > (assembly.lastOriginal?.sent ?? 0) {
                // Ignore duplicates, reordering and parity. Neither a NACK nor a
                // late repair can extend this original-only arrival interval.
                let stamp = (fragment.packetSequence, now)
                if assembly.firstOriginal == nil { assembly.firstOriginal = stamp }
                assembly.lastOriginal = stamp
            }
            let missingHoleLate = missingGap.map { $0.requested || now - $0.firstSeenAt >= limits.reorderDelay } ?? false
            if missingHoleLate || (isRepair && assembly.requestedThroughTail) { assembly.late[index] = true }
            if assembly.receivedCount == assembly.fragmentCount {
                do {
                    assembly.frame = try MediaFrame(header: assembly.header, packetBytes: assembly.bytes)
                    assembly.completedAt = now
                    settleCompleted(assembly, at: now)
                } catch {
                    _ = invalidate(at: fragment.header)
                    throw error
                }
                events.append(.feedback(try MediaFeedback(kind: .reassembled, header: assembly.header)))
            } else {
                try tryCompleteWithParity(assembly, now: now, events: &events)
                // A data fragment can only complete the block it belongs to.
                if assembly.frame == nil, let block = assembly.fecBlocks.values.first(where: {
                    $0.blockStart <= index && index < $0.blockStart + $0.blockDataCount
                }) {
                    try tryRecoverFECBlock(assembly, start: block.blockStart, now: now, events: &events)
                }
            }
        }
        updateGap(at: now)
        events += readyFrame()
        return events
    }

    public func receive(_ parity: MediaFrameParity) throws -> [MediaReceiveEvent] {
        guard parity.header.stream == stream, !requiresRecovery else { return [] }
        let now = currentTime()
        var events = expire(at: now)
        guard !requiresRecovery else { return events }
        if parity.header.frameID < expectedFrameID {
            if let lastDecoded { events.append(.feedback(try MediaFeedback(kind: .decoded, header: lastDecoded))) }
            return events
        }
        let distance = parity.header.frameID - expectedFrameID
        guard distance < UInt64(limits.maximumFrames), parity.header.frameID < UInt64.max,
              parity.frameBytes <= limits.maximumFrameBytes else {
            return events + invalidate(at: parity.header)
        }
        let assembly: Assembly
        if let existing = assemblies[parity.header.frameID] {
            guard existing.header == parity.header, existing.totalBytes == parity.frameBytes,
                  existing.fragmentCount == Int(parity.fragmentCount) else {
                _ = invalidate(at: parity.header)
                throw DeskError.invalid("同一媒体帧的校验元数据冲突")
            }
            if let existingParity = existing.parityPayload {
                guard existingParity == parity.parityPayload else {
                    _ = invalidate(at: parity.header)
                    throw DeskError.invalid("重复媒体异或校验内容冲突")
                }
            } else {
                existing.parityPayload = parity.parityPayload
                existing.exposeFragments(upTo: existing.fragmentCount, at: now)
                existing.lastProgressAt = now
            }
            assembly = existing
        } else {
            guard assemblies.count < limits.maximumFrames,
                  parity.frameBytes <= limits.maximumBufferedBytes - bufferedBytes else {
                return events + invalidate(at: parity.header)
            }
            _ = missingFrames.removeValue(forKey: parity.header.frameID)
            assembly = Assembly(parity, now: now)
            assemblies[parity.header.frameID] = assembly
            bufferedBytes += parity.frameBytes
        }
        if assembly.frame == nil {
            try tryCompleteWithParity(assembly, now: now, events: &events)
        }
        updateGap(at: now)
        events += readyFrame()
        return events
    }

    private func tryCompleteWithParity(_ assembly: Assembly, now: TimeInterval, events: inout [MediaReceiveEvent]) throws {
        guard assembly.frame == nil,
              assembly.receivedCount == assembly.fragmentCount - 1,
              let parity = assembly.parityPayload,
              let missingIndex = assembly.received.firstIndex(of: false) else { return }
        var recovered = [UInt8](parity)
        assembly.bytes.withUnsafeBytes { rawBuffer in
            guard let base = rawBuffer.bindMemory(to: UInt8.self).baseAddress else { return }
            for index in 0..<assembly.fragmentCount where index != missingIndex {
                let start = index * MediaFragment.maximumPayloadBytes
                let length = min(MediaFragment.maximumPayloadBytes, assembly.totalBytes - start)
                for offset in 0..<length {
                    recovered[offset] ^= base[start + offset]
                }
            }
        }
        let missingStart = missingIndex * MediaFragment.maximumPayloadBytes
        let expectedLength = min(MediaFragment.maximumPayloadBytes, assembly.totalBytes - missingStart)
        if expectedLength < MediaFragment.maximumPayloadBytes,
           recovered[expectedLength..<MediaFragment.maximumPayloadBytes].contains(where: { $0 != 0 }) {
            _ = invalidate(at: assembly.header)
            throw DeskError.invalid("媒体异或校验恢复尾部非零")
        }
        assembly.bytes.replaceSubrange(missingStart..<(missingStart + expectedLength),
                                       with: recovered.prefix(expectedLength))
        assembly.markReceived(missingIndex, at: now, reorderDelay: limits.reorderDelay)
        assembly.repaired = true
        do {
            assembly.frame = try MediaFrame(header: assembly.header, packetBytes: assembly.bytes)
            assembly.completedAt = now
            settleCompleted(assembly, at: now)
        } catch {
            _ = invalidate(at: assembly.header)
            throw error
        }
        events.append(.feedback(try MediaFeedback(kind: .reassembled, header: assembly.header)))
    }

    public func receive(_ shard: MediaFrameFECShard) throws -> [MediaReceiveEvent] {
        guard shard.header.stream == stream, !requiresRecovery else { return [] }
        let now = currentTime()
        var events = expire(at: now)
        guard !requiresRecovery else { return events }
        if shard.header.frameID < expectedFrameID {
            if let lastDecoded { events.append(.feedback(try MediaFeedback(kind: .decoded, header: lastDecoded))) }
            return events
        }
        let distance = shard.header.frameID - expectedFrameID
        guard distance < UInt64(limits.maximumFrames), shard.header.frameID < UInt64.max,
              shard.frameBytes <= limits.maximumFrameBytes else {
            return events + invalidate(at: shard.header)
        }
        let blockStart = Int(shard.blockStart)
        let blockDataCount = Int(shard.blockDataCount)
        let parityCount = Int(shard.parityCount)
        let parityIndex = Int(shard.parityIndex)

        let assembly: Assembly
        if let existing = assemblies[shard.header.frameID] {
            guard existing.header == shard.header, existing.totalBytes == shard.frameBytes,
                  existing.fragmentCount == Int(shard.fragmentCount) else {
                _ = invalidate(at: shard.header)
                throw DeskError.invalid("同一媒体帧的分块纠错帧元数据冲突")
            }
            if var block = existing.fecBlocks[blockStart] {
                guard block.blockDataCount == blockDataCount, block.parityCount == parityCount else {
                    _ = invalidate(at: shard.header)
                    throw DeskError.invalid("同一媒体帧的分块纠错块参数冲突")
                }
                if let existingPayload = block.parityPayloads[parityIndex] {
                    guard existingPayload == shard.parityPayload else {
                        _ = invalidate(at: shard.header)
                        throw DeskError.invalid("重复媒体分块纠错内容冲突")
                    }
                } else {
                    block.parityPayloads[parityIndex] = shard.parityPayload
                    existing.fecBlocks[blockStart] = block
                    existing.exposeBlock(start: blockStart, count: blockDataCount, at: now)
                    existing.lastProgressAt = now
                }
            } else {
                let newRange = blockStart..<(blockStart + blockDataCount)
                for other in existing.fecBlocks.values {
                    let otherRange = other.blockStart..<(other.blockStart + other.blockDataCount)
                    if newRange.overlaps(otherRange) {
                        _ = invalidate(at: shard.header)
                        throw DeskError.invalid("同一媒体帧的分块纠错范围重叠")
                    }
                }
                guard existing.fecBlocks.count < MediaFrameFECShard.maximumProtectedFragments else {
                    _ = invalidate(at: shard.header)
                    throw DeskError.invalid("媒体分块纠错块数量超限")
                }
                var block = Assembly.FECBlock(blockStart: blockStart, blockDataCount: blockDataCount, parityCount: parityCount)
                block.parityPayloads[parityIndex] = shard.parityPayload
                existing.fecBlocks[blockStart] = block
                existing.exposeBlock(start: blockStart, count: blockDataCount, at: now)
                existing.lastProgressAt = now
            }
            assembly = existing
        } else {
            guard assemblies.count < limits.maximumFrames,
                  shard.frameBytes <= limits.maximumBufferedBytes - bufferedBytes else {
                return events + invalidate(at: shard.header)
            }
            _ = missingFrames.removeValue(forKey: shard.header.frameID)
            assembly = Assembly(shard, now: now)
            assemblies[shard.header.frameID] = assembly
            bufferedBytes += shard.frameBytes
        }

        if assembly.frame == nil {
            try tryRecoverFECBlock(assembly, start: blockStart, now: now, events: &events)
        }
        updateGap(at: now)
        events += readyFrame()
        return events
    }

    private func tryRecoverFECBlock(
        _ assembly: Assembly,
        start: Int,
        now: TimeInterval,
        events: inout [MediaReceiveEvent]
    ) throws {
        guard assembly.frame == nil, let block = assembly.fecBlocks[start], !block.parityPayloads.isEmpty else { return }
        let end = start + block.blockDataCount
        let missingCount = (start..<end).lazy.filter { !assembly.received[$0] }.count
        guard missingCount > 0, block.parityPayloads.count >= missingCount else { return }

        var dataSlices: [Data?] = []
        dataSlices.reserveCapacity(block.blockDataCount)
        for index in start..<end {
            if assembly.received[index] {
                let byteStart = index * MediaFragment.maximumPayloadBytes
                let byteLen = min(MediaFragment.maximumPayloadBytes, assembly.totalBytes - byteStart)
                dataSlices.append(assembly.bytes.subdata(in: byteStart..<(byteStart + byteLen)))
            } else {
                dataSlices.append(nil)
            }
        }

        let recoveredMap: [Int: [UInt8]]?
        do {
            recoveredMap = try ReedSolomonGF256.reconstructMissingDataShards(
                dataShards: dataSlices,
                parityShards: block.parityPayloads,
                shardLength: MediaFragment.maximumPayloadBytes,
                parityCount: block.parityCount
            )
        } catch {
            _ = invalidate(at: assembly.header)
            throw error
        }
        guard let recoveredMap, !recoveredMap.isEmpty else { return }

        for (relativeCol, fullBytes) in recoveredMap.sorted(by: { $0.key < $1.key }) {
            let fragmentIndex = start + relativeCol
            let byteStart = fragmentIndex * MediaFragment.maximumPayloadBytes
            let expectedLength = min(MediaFragment.maximumPayloadBytes, assembly.totalBytes - byteStart)
            if expectedLength < MediaFragment.maximumPayloadBytes,
               fullBytes[expectedLength..<MediaFragment.maximumPayloadBytes].contains(where: { $0 != 0 }) {
                _ = invalidate(at: assembly.header)
                throw DeskError.invalid("媒体分块纠错恢复尾部非零")
            }
            assembly.bytes.replaceSubrange(byteStart..<(byteStart + expectedLength), with: fullBytes.prefix(expectedLength))
            assembly.markReceived(fragmentIndex, at: now, reorderDelay: limits.reorderDelay, viaFEC: true)
            assembly.repaired = true
        }

        if assembly.receivedCount == assembly.fragmentCount {
            do {
                assembly.frame = try MediaFrame(header: assembly.header, packetBytes: assembly.bytes)
                assembly.completedAt = now
                settleCompleted(assembly, at: now)
            } catch {
                _ = invalidate(at: assembly.header)
                throw error
            }
            events.append(.feedback(try MediaFeedback(kind: .reassembled, header: assembly.header)))
        }
    }

    // TCP already provides a complete envelope, but reference ordering and epoch fences remain identical.
    public func receive(_ frame: MediaFrame) throws -> [MediaReceiveEvent] {
        guard frame.header.stream == stream, !requiresRecovery else { return [] }
        let now = currentTime()
        var events = expire(at: now)
        guard !requiresRecovery else { return events }
        if frame.header.frameID < expectedFrameID {
            if let lastDecoded { events.append(.feedback(try MediaFeedback(kind: .decoded, header: lastDecoded))) }
            return events
        }
        let bytes = frame.packetBytes
        guard frame.header.frameID - expectedFrameID < UInt64(limits.maximumFrames),
              frame.header.frameID < UInt64.max, bytes.count <= limits.maximumFrameBytes else {
            return events + invalidate(at: frame.header)
        }
        if let existing = assemblies[frame.header.frameID] {
            guard existing.header == frame.header, existing.totalBytes == bytes.count,
                  existing.frame != nil, existing.bytes == bytes else {
                _ = invalidate(at: frame.header)
                throw DeskError.invalid("重复完整媒体帧内容冲突")
            }
        } else {
            guard assemblies.count < limits.maximumFrames, bytes.count <= limits.maximumBufferedBytes - bufferedBytes else {
                return events + invalidate(at: frame.header)
            }
            missingFrames.removeValue(forKey: frame.header.frameID)
            assemblies[frame.header.frameID] = Assembly(frame, bytes: bytes, now: now)
            bufferedBytes += bytes.count
            events.append(.feedback(try MediaFeedback(kind: .reassembled, header: frame.header)))
        }
        updateGap(at: now)
        events += readyFrame()
        return events
    }

    /// Payload bytes of a fragmented frame that is still held.
    public func fragmentedBytes(of header: MediaFrameHeader) -> Int? {
        guard let assembly = assemblies[header.frameID], assembly.header == header, assembly.fragmented else { return nil }
        return assembly.totalBytes
    }

    /// Differences cancel clock offset. Only negotiated send timestamps are interpreted as time.
    package func originalQueueDelay(of header: MediaFrameHeader) -> TimeInterval? {
        guard let assembly = assemblies[header.frameID], assembly.header == header,
              let first = assembly.firstOriginal, let last = assembly.lastOriginal,
              last.sent > first.sent, last.sent - first.sent <= 5_000_000 else { return nil }
        let elapsed = last.arrived - first.arrived
        guard elapsed.isFinite, (0...5).contains(elapsed) else { return nil }
        return max(0, elapsed - Double(last.sent - first.sent) / 1_000_000)
    }

    // First fragment to completion, while the frame is still held. Whole frames had no fragment wait.
    public func collectionDuration(of header: MediaFrameHeader) -> TimeInterval? {
        guard let assembly = assemblies[header.frameID], assembly.header == header, assembly.fragmented,
              let completedAt = assembly.completedAt else { return nil }
        return completedAt - assembly.firstReceivedAt
    }

    /// Parity shards the sender paced with a held fragmented frame, as far as their blocks arrived.
    public func parityShardCount(of header: MediaFrameHeader) -> Int? {
        guard let assembly = assemblies[header.frameID], assembly.header == header, assembly.fragmented else { return nil }
        return assembly.fecBlocks.values.reduce(assembly.parityPayload == nil ? 0 : 1) { $0 + $1.parityCount }
    }

    /// Whether a held fragmented frame completed only through repair: a fragment that missed the reorder
    /// window, a retransmission or FEC. Its collection time then measures the repair, not path queueing.
    public func wasRepaired(_ header: MediaFrameHeader) -> Bool? {
        guard let assembly = assemblies[header.frameID], assembly.header == header, assembly.fragmented,
              assembly.completedAt != nil else { return nil }
        return assembly.repaired || assembly.late.contains(true)
    }

    /// Delay until the earliest pending NACK check for a missing frame or fragment hole, if any.
    public var nextPollDelay: TimeInterval? {
        guard !requiresRecovery else { return nil }
        let now = currentTime()
        var earliest: TimeInterval?
        func consider(_ due: TimeInterval) {
            let delay = max(0, due - now)
            earliest = earliest.map { min($0, delay) } ?? delay
        }
        for missing in missingFrames.values {
            let due = max(missing.firstSeenAt + limits.reorderDelay,
                          missing.lastNackAt.map { $0 + limits.nackInterval } ?? 0)
            consider(due)
        }
        for assembly in assemblies.values where assembly.frame == nil {
            consider(assembly.nextRepairAt(limits))
        }
        return earliest
    }

    public func poll() -> [MediaReceiveEvent] {
        let now = currentTime()
        settleRecoveries(at: now)
        var events = expire(at: now)
        guard !requiresRecovery else { return events }
        let candidateIDs = Set(assemblies.keys).union(missingFrames.keys).sorted()
        for id in candidateIDs {
            if var missing = missingFrames[id], assemblies[id] == nil {
                guard now - missing.firstSeenAt >= limits.reorderDelay,
                      missing.lastNackAt.map({ now - $0 >= limits.nackInterval }) ?? true else { continue }
                let header = MediaFrameHeader(stream: stream, frameID: id, isIDR: waitingForFirstIDR && id == expectedFrameID)
                if let feedback = try? MediaFeedback(kind: .nack, header: header,
                                                     missingRanges: [.init(first: 0, count: 1)]) {
                    missing.lastNackAt = now
                    missing.requested = true
                    missingFrames[id] = missing
                    events.append(.feedback(feedback))
                }
                continue
            }
            guard let assembly = assemblies[id], assembly.frame == nil,
                  now >= assembly.nextRepairAt(limits) else { continue }
            // Keep unseen columns out of the NACK until the pacer advances or stalls.
            let missing = assembly.missingRanges(at: now, limits: limits)
            if !missing.isEmpty, let feedback = try? MediaFeedback(kind: .nack, header: assembly.header, missingRanges: missing) {
                assembly.lastNackAt = now
                assembly.repaired = true
                // Once a NACK spans the final fragment it has requested every remaining hole in this frame.
                if let last = missing.last, Int(last.first) + Int(last.count) == assembly.fragmentCount {
                    assembly.requestedThroughTail = true
                }
                events.append(.feedback(feedback))
            }
        }
        if let lastDecoded, lastAcknowledgementAt.map({ now - $0 >= limits.acknowledgementRepeatInterval }) ?? true,
           let feedback = try? MediaFeedback(kind: .decoded, header: lastDecoded) {
            lastAcknowledgementAt = now
            events.append(.feedback(feedback))
        }
        return events
    }

    // decoded is cumulative only because frames are offered and retired in reference order.
    public func decoded(_ header: MediaFrameHeader, success: Bool) -> [MediaReceiveEvent] {
        decoded(header, success: success, onConfirmed: nil)
    }

    package func decoded(_ header: MediaFrameHeader, success: Bool, onConfirmed: (() -> Void)?) -> [MediaReceiveEvent] {
        guard header.stream == stream, !requiresRecovery, inFlightDecodes.contains(header),
              !completedDecodes.contains(header) else { return [] }
        let now = currentTime()
        guard success else { return invalidate(at: header) }
        var events = expire(at: now)
        guard !requiresRecovery else { return events }
        completedDecodes.insert(header)
        // Keep callbacks on the bounded assembly itself. Expiry, stream
        // replacement and failed predecessors discard them with the chain.
        assemblies[header.frameID]?.onConfirmed = onConfirmed
        var newestConfirmed: MediaFrameHeader?
        while let head = inFlightDecodes.first, completedDecodes.remove(head) != nil {
            inFlightDecodes.removeFirst()
            let removed = assemblies.removeValue(forKey: head.frameID)
            if let removed { bufferedBytes -= removed.totalBytes }
            waitingForFirstIDR = false
            lastDecoded = head
            newestConfirmed = head
            expectedFrameID += 1
            removed?.onConfirmed?()
        }
        if let newestConfirmed {
            lastAcknowledgementAt = now
            events.append(.feedback(try! MediaFeedback(kind: .decoded, header: newestConfirmed)))
            updateGap(at: now)
        }
        events += readyFrame()
        return events
    }

    private func currentTime() -> TimeInterval {
        let now = clock()
        if now.isFinite { lastNow = max(lastNow, now) }
        return lastNow
    }

    private func updateGap(at now: TimeInterval) {
        missingFrames = missingFrames.filter { $0.key >= expectedFrameID && assemblies[$0.key] == nil }
        if assemblies[expectedFrameID] == nil, !assemblies.isEmpty {
            if gapStartedAt == nil { gapStartedAt = now }
        } else { gapStartedAt = nil }
        if let highest = assemblies.keys.max(), highest > expectedFrameID {
            for id in expectedFrameID..<highest where assemblies[id] == nil && missingFrames[id] == nil {
                missingFrames[id] = MissingFrame(firstSeenAt: now)
            }
        }
    }

    private func readyFrame() -> [MediaReceiveEvent] {
        let limit = waitingForFirstIDR ? 1 : max(1, limits.maximumConcurrentDecodes)
        var offered: [MediaReceiveEvent] = []
        while inFlightDecodes.count < limit {
            let nextID = expectedFrameID + UInt64(inFlightDecodes.count)
            guard let frame = assemblies[nextID]?.frame else { break }
            if waitingForFirstIDR, !frame.header.isIDR { return offered + invalidate(at: frame.header) }
            inFlightDecodes.append(frame.header)
            offered.append(.frameReady(frame))
        }
        return offered
    }

    private func expire(at now: TimeInterval) -> [MediaReceiveEvent] {
        guard !requiresRecovery else { return [] }
        let gapTimeToLive = waitingForFirstIDR ? limits.keyFrameTimeToLive : limits.frameTimeToLive
        if let gapStartedAt, now - gapStartedAt >= gapTimeToLive {
            return invalidate(at: MediaFrameHeader(stream: stream, frameID: expectedFrameID, isIDR: waitingForFirstIDR))
        }
        if let oldest = assemblies.values.filter({
            if let completedAt = $0.completedAt, let timeout = limits.completedFrameTimeToLive {
                return now - completedAt >= timeout
            }
            let baseTTL = $0.header.isIDR ? limits.keyFrameTimeToLive : limits.frameTimeToLive
            // The reorder cadence can be shorter than a single repair RTT.
            // Keep earned pacing time while a nearly complete prediction is
            // awaiting repair. Neither repeated NACKs nor duplicates move the
            // last progress timestamp.
            let repairingTail = limits.udpPacing != nil && $0.frame == nil && $0.lastNackAt != nil
                && $0.fragmentCount >= MediaBufferLimits.largePredictionFragments
                && $0.nearlyComplete
            let active = now - $0.lastProgressAt < max(limits.reorderDelay, limits.nackInterval) * 2
            let age = now - $0.firstReceivedAt
            guard age >= baseTTL else { return false }
            if let interval = limits.subMegabitPacketTime, $0.frame == nil {
                // Earn delivery time only from distinct received shards.
                // Neither an advertised length nor repeats can extend it.
                let idle = min(0.5, max(limits.predictionRepairGrace, interval * 6))
                let span = Double($0.receivedCount) * interval * 1.5 + idle
                let cap = $0.header.isIDR ? MediaBufferLimits.transactionLifetime : limits.keyFrameTimeToLive
                return $0.receivedCount < 2 || now - $0.lastProgressAt >= idle || age >= min(cap, span)
            }
            guard !$0.header.isIDR, $0.receivedCount > 4,
                  active || repairingTail || $0.awaitingPacedTail(at: now, limits: limits) else { return true }
            let progress = $0.lastProgressAt - $0.firstReceivedAt
            if age < baseTTL + min(baseTTL, progress) { return false }
            // Interleaved FEC can deliver a large picture without a single
            // NACK even when its pacing span exceeds two frame lifetimes.
            // Earn time from unique shards only. Allow up to 30% parity
            // and 20% repairs at the local rate, with a finite idle limit.
            let grace = limits.predictionRepairGrace
            guard let pacing = limits.udpPacing, $0.frame == nil,
                  $0.receivedCount >= MediaBufferLimits.largePredictionFragments,
                  now - $0.lastProgressAt < grace else { return true }
            let delivered = Double($0.receivedCount * (MediaFragment.maximumDatagramBytes + 1)) / pacing.bytesPerSecond
            guard delivered > baseTTL else { return true }
            // If pacing and repair actually took longer than the estimate,
            // leave the last four missing fragments the rest of their grace.
            // Unique data earns at most half a grace period of extra time.
            var span = delivered * 1.5
            if repairingTail, $0.interleaved, $0.fragmentCount - $0.receivedCount <= 4,
               pacing.bytesPerSecond > VideoSendPacing(megabits: 2).bytesPerSecond {
                span = max(span, min(progress, span + grace / 2))
            }
            return age >= min(MediaBufferLimits.maximumPacedLifetime, limits.keyFrameTimeToLive, span + grace)
        })
            .min(by: { $0.header.frameID < $1.header.frameID }) {
            return invalidate(at: oldest.header)
        }
        return []
    }

    private func invalidate(at header: MediaFrameHeader) -> [MediaReceiveEvent] {
        guard !requiresRecovery else { return [] }
        requiresRecovery = true
        for assembly in assemblies.values where assembly.fragmented && assembly.frame == nil {
            settleFragments(assembly.fragmentCount, lost: zip(assembly.received, assembly.late).lazy.filter { !$0.0 || $0.1 }.count)
        }
        assemblies.removeAll()
        missingFrames.removeAll()
        bufferedBytes = 0
        inFlightDecodes.removeAll()
        completedDecodes.removeAll()
        gapStartedAt = nil
        return [.feedback(try! MediaFeedback(kind: .expired, header: header)), .recoveryRequired(header)]
    }
}

public enum MediaFrameTerminalReason: Sendable { case decoded, expired, superseded }

package struct MediaDecodeWindow {
    private static let progressTimeout: TimeInterval = 0.15
    private var lastDecodeAt: TimeInterval?
    private var consecutive = 0
    private var bypass = false
    package private(set) var limited = false

    package init() {}

    package static func allows(roundTrip: TimeInterval?, lastPongAt: TimeInterval, at now: TimeInterval) -> Bool {
        guard let roundTrip, (0...0.020).contains(roundTrip), lastPongAt > 0 else { return false }
        return (0..<0.5).contains(now - lastPongAt)
    }

    package mutating func observe(delay: TimeInterval, depth: Int, framesPerSecond: Int, at now: TimeInterval) {
        guard !bypass, delay.isFinite, delay >= 0, depth > 0, framesPerSecond > 0, now.isFinite else { return }
        let interval = lastDecodeAt.map { now - $0 }
        lastDecodeAt = now
        guard let interval, interval > 0, interval < Self.progressTimeout else {
            consecutive = 0
            return
        }
        let budget = 1 / Double(framesPerSecond)
        if limited {
            consecutive = delay <= 2 * budget && (depth == 1 || interval <= 1.2 * budget) ? consecutive + 1 : 0
            if consecutive >= 12 { limited = false; consecutive = 0 }
        } else {
            consecutive = depth >= 3 && delay >= max(0.060, 3 * budget) && interval >= 1.1 * budget ? consecutive + 1 : 0
            if consecutive >= 4 { limited = true; consecutive = 0 }
        }
    }

    package mutating func expire(at now: TimeInterval, outstanding: Int) -> Bool {
        guard let lastDecodeAt, now - lastDecodeAt >= Self.progressTimeout else { return false }
        let wasLimited = limited
        self = Self()
        bypass = wasLimited && outstanding >= MediaBufferLimits.legacyFrameWindow
        return wasLimited
    }
}

public enum MediaSendEvent: Sendable {
    case retransmit([MediaFragment])
    case terminal(header: MediaFrameHeader, sequence: UInt32, reason: MediaFrameTerminalReason)
    case recoveryRequired(MediaFrameHeader)
}

// Deadlines are in this sender's clock domain, normally capture time plus a bounded media budget.
public final class MediaRetransmissionCache {
    public private(set) var stream: MediaStreamID
    public private(set) var requiresRecovery = false
    public private(set) var bufferedBytes = 0
    public var pendingFrameCount: Int { frames.count }
    private var limits: MediaBufferLimits
    private let clock: () -> TimeInterval
    private var lastNow: TimeInterval
    private var nextFrameID: UInt64
    private var nextPacketSequence: UInt64 = 1
    private var awaitingIDR: MediaFrameHeader?
    private var needsFirstIDR = true
    private var frames: [UInt64: CachedFrame] = [:]
    private var highestInserted: UInt64?
    private var refreshID: UInt64?

    // A paced frame can still be leaving the sender when the first block requests
    // repair. Each fragment has its own cooldown and finite transmission allowance.
    // Allocate only on loss, bounded by the locally generated fragment count.
    private final class RepairHistory {
        struct Entry {
            var count = 0
            var sentAt: TimeInterval = 0
        }
        var entries: [Entry]
        var tailRepairs = 0
        init(count: Int) { entries = Array(repeating: Entry(), count: count) }
    }

    private struct CachedFrame {
        let header: MediaFrameHeader
        let sequence: UInt32
        let fragments: [MediaFragment]
        let bytes: Int
        let insertedAt: TimeInterval
        let extraBudget: TimeInterval
        var deadline: TimeInterval
        var reassembledAt: TimeInterval?
        var reassembled: Bool { reassembledAt != nil }
        var repairs: RepairHistory?
        // When pacing of the original fragments finished, and whether the receiver reported on the
        // frame since: reassembled, or asked for some of it.
        var submittedAt: TimeInterval?
        var slowestPacingRate: Double?
        var finalRetryLimit: TimeInterval?
        var heard = false
        var probes = 0
        var lastProbeAt: TimeInterval?
    }
    public static let maximumTailProbes = 2

    public init(stream: MediaStreamID, firstFrameID: UInt64 = 1, limits: MediaBufferLimits = .init(),
                clock: @escaping () -> TimeInterval = { SessionClock.now }) throws {
        try limits.validate()
        let now = clock()
        guard now.isFinite, firstFrameID < UInt64.max else { throw DeskError.invalid("媒体时钟或初始帧号无效") }
        self.stream = stream
        self.nextFrameID = firstFrameID
        self.limits = limits
        self.clock = clock
        lastNow = now
    }

    public func updateLimits(_ limits: MediaBufferLimits) {
        guard (try? limits.validate()) != nil else { return }
        let grew = limits.frameTimeToLive > self.limits.frameTimeToLive
        self.limits = limits
        guard grew else { return }
        for id in frames.keys {
            guard var cached = frames[id], !cached.header.isIDR, !cached.reassembled else { continue }
            let maximumDeadline = cached.insertedAt + limits.keyFrameTimeToLive
            let extended = min(maximumDeadline, cached.insertedAt + limits.frameTimeToLive + cached.extraBudget)
            if extended > cached.deadline {
                cached.deadline = extended
                frames[id] = cached
            }
        }
    }

    // On an insertion error after encoding, the caller must abandon that reference chain and replace the epoch.
    public func insert(_ frame: MediaFrame, deadline: TimeInterval) throws -> [MediaFragment] {
        try insert(frame, deadline: deadline, pacingRate: limits.udpPacing?.bytesPerSecond)
    }

    // The effective rate can already be below the configured target while
    // the low-rate sender drains. A rebound must not renew that budget.
    package func insert(_ frame: MediaFrame, deadline: TimeInterval, pacingRate: Double?) throws -> [MediaFragment] {
        let now = currentTime()
        guard !requiresRecovery, frame.header.stream == stream, frame.header.frameID == nextFrameID,
              nextFrameID < UInt64.max, awaitingIDR == nil,
              !needsFirstIDR || frame.header.isIDR, deadline.isFinite, deadline > now else {
            throw DeskError.invalid("媒体帧顺序、恢复屏障或截止时间无效")
        }
        let payloadBytes = frame.packetBytes.count
        guard payloadBytes <= limits.maximumFrameBytes else { throw DeskError.invalid("媒体帧超过缓存上限") }
        let count = (payloadBytes + MediaFragment.maximumPayloadBytes - 1) / MediaFragment.maximumPayloadBytes
        let bytes = payloadBytes + count * MediaFragment.encodedHeaderBytes
        guard frames.count < limits.maximumFrames, bytes <= limits.maximumBufferedBytes - bufferedBytes,
              nextPacketSequence < UInt64.max - UInt64(count) else {
            throw DeskError.invalid("媒体发送窗口或缓存已满")
        }
        let fragments = try MediaFragment.fragment(frame: frame, startingPacketSequence: nextPacketSequence)
        nextPacketSequence += UInt64(count)
        let extraBudget = frame.header.isIDR ? 0 : max(0, deadline - now - limits.frameTimeToLive)
        frames[frame.header.frameID] = CachedFrame(header: frame.header, sequence: frame.packet.sequence,
                                                 fragments: fragments, bytes: bytes,
                                                 insertedAt: now, extraBudget: extraBudget, deadline: deadline,
                                                 slowestPacingRate: pacingRate)
        bufferedBytes += bytes
        nextFrameID += 1
        highestInserted = frame.header.frameID
        if needsFirstIDR { awaitingIDR = frame.header }
        return fragments
    }

    /// The encoder has submitted a refresh referencing an already decoded
    /// picture. Keep both sequence spaces monotonic across the abandoned range.
    package func resumeFromReference(stream: MediaStreamID, frameID: UInt64) -> Bool {
        guard self.stream == stream, requiresRecovery, !needsFirstIDR, frames.isEmpty,
              nextFrameID == frameID, frameID < UInt64.max else { return false }
        requiresRecovery = false
        refreshID = frameID
        return true
    }

    public func frameHeader(for frameID: UInt64) -> MediaFrameHeader? {
        frames[frameID]?.header
    }

    package func decodeBacklog(for header: MediaFrameHeader) -> (delay: TimeInterval, depth: Int)? {
        guard !header.isIDR, let frame = frames[header.frameID], frame.header == header,
              let reassembledAt = frame.reassembledAt, frame.repairs == nil, frame.probes == 0,
              frames.keys.min() == header.frameID else { return nil }
        let depth = frames.values.lazy.filter { $0.reassembled && !$0.header.isIDR }.count
        return (currentTime() - reassembledAt, depth)
    }

    // A bandwidth reduction can put the last original beyond the old
    // deadline. Account only for the unsent prefix through this frame.
    // A rate oscillation cannot buy the same time twice.
    package func pacingSlowed(_ header: MediaFrameHeader, remainingBytes: Int, from oldRate: Double, to newRate: Double) {
        guard oldRate.isFinite, newRate.isFinite, newRate > 0, newRate < oldRate, remainingBytes > 0,
              !requiresRecovery, limits.udpPacing != nil, !header.isIDR, header.frameID != refreshID,
              var cached = frames[header.frameID], cached.header == header,
              !cached.reassembled, cached.submittedAt == nil, let slowest = cached.slowestPacingRate,
              slowest.isFinite, newRate < slowest, currentTime() < cached.deadline else { return }
        let extra = Double(remainingBytes) * (1 / newRate - 1 / min(slowest, oldRate))
        let latest = cached.insertedAt + min(MediaBufferLimits.maximumPacedLifetime, limits.keyFrameTimeToLive)
        cached.deadline = max(cached.deadline, min(latest, cached.deadline + extra))
        cached.slowestPacingRate = newRate
        frames[header.frameID] = cached
    }

    /// The sender finished pacing a frame's original fragments.
    public func originalsSubmitted(_ header: MediaFrameHeader) {
        originalsSubmitted(header, feedbackBudget: 0)
    }

    package func originalsSubmitted(_ header: MediaFrameHeader, feedbackBudget: TimeInterval) {
        guard header.stream == stream, var cached = frames[header.frameID], cached.header == header,
              cached.submittedAt == nil else { return }
        let now = currentTime()
        cached.submittedAt = now
        // Repairs for older frames can overtake this prediction in the pacer.
        // Restore only the missing feedback time once, on local submission.
        // A probe or duplicate cannot move the local hard limit.
        if let pacing = limits.udpPacing, !header.isIDR, header.frameID != refreshID,
           !cached.reassembled, now < cached.deadline, feedbackBudget.isFinite, feedbackBudget > 0 {
            let latest = cached.insertedAt + limits.keyFrameTimeToLive
            let cap = min(latest, now + 0.25)
            cached.deadline = max(cached.deadline, min(cap, now + feedbackBudget))
            if header.frameID == highestInserted, pacing.bytesPerSecond <= VideoSendPacing(megabits: 2).bytesPerSecond,
               cached.deadline <= cap {
                cached.finalRetryLimit = cap
            }
        }
        frames[header.frameID] = cached
    }

    /// A receiver asks for fragments only below something it received, so the newest frame is the one it
    /// cannot ask for: lost whole with nothing after it, such as the last small frame before the screen
    /// goes still, it stays unknown until the sender's deadline replaces the whole reference chain.
    /// After a quiet round trip without any word about that frame, its last fragment goes out again:
    /// that completes a single-fragment frame and shows the receiver what else to ask for.
    /// Older frames need no probe; the receiver sees their gap below the newer ones. A stream that keeps
    /// sending is therefore never probed, however late a queueing path makes its feedback.
    public func tailProbes(estimatedRoundTrip: TimeInterval) -> [MediaSendEvent] {
        guard !requiresRecovery, estimatedRoundTrip.isFinite, estimatedRoundTrip >= 0,
              let newest = highestInserted, var cached = frames[newest],
              !cached.heard, !cached.reassembled, cached.probes < Self.maximumTailProbes,
              let submittedAt = cached.submittedAt, let last = cached.fragments.last else { return [] }
        let now = currentTime()
        let quiet = max(0.03, estimatedRoundTrip * 1.5 + 0.02)
        guard now - (cached.lastProbeAt ?? submittedAt) >= quiet * Double(cached.probes + 1),
              now + estimatedRoundTrip + limits.repairSafetyMargin < cached.deadline else { return [] }
        cached.probes += 1
        cached.lastProbeAt = now
        frames[newest] = cached
        return [.retransmit([last])]
    }

    private func heard(_ id: UInt64) {
        guard var cached = frames[id], !cached.heard else { return }
        cached.heard = true
        frames[id] = cached
    }

    public func handle(_ feedback: MediaFeedback, estimatedRoundTrip: TimeInterval) -> [MediaSendEvent] {
        guard feedback.header.stream == stream, !requiresRecovery,
              let frame = frames[feedback.header.frameID] else { return [] }
        // An unknown missing frame can carry a guessed IDR flag.
        if feedback.kind != .expired && feedback.kind != .nack && frame.header != feedback.header { return [] }
        let now = currentTime()
        // Apply positive receipts while the generation is live. A callback can reach
        // this queue just after its deadline but ahead of the expiration timer.
        var events: [MediaSendEvent] = []
        switch feedback.kind {
        case .decoded:
            // Repeated cumulative decode status recovers a lost earlier ACK without retransmitting video.
            let confirmed = frames.keys.filter { $0 <= feedback.header.frameID }.sorted()
            for id in confirmed {
                if let frame = remove(id) {
                    events.append(.terminal(header: frame.header, sequence: frame.sequence, reason: .decoded))
                }
            }
            if let awaitingIDR, feedback.header.frameID >= awaitingIDR.frameID {
                self.awaitingIDR = nil
                needsFirstIDR = false
            }
        case .expired:
            return invalidate(at: frame.header)
        case .reassembled:
            heard(feedback.header.frameID)
            if var cached = frames[feedback.header.frameID] {
                if !cached.reassembled {
                    cached.reassembledAt = now
                    if let timeout = limits.completedFrameTimeToLive {
                        cached.deadline = max(cached.deadline, now + timeout)
                    }
                }
                frames[feedback.header.frameID] = cached
            }
        case .nack:
            heard(feedback.header.frameID)
            guard var cached = frames[feedback.header.frameID], !cached.reassembled,
                  estimatedRoundTrip.isFinite, estimatedRoundTrip >= 0,
                  now < cached.deadline,
                  let last = feedback.missingRanges.last,
                  Int(last.first) + Int(last.count) <= cached.fragments.count else { return events }
            // A negotiated reference refresh also repairs the whole chain. Give it
            // the keyframe allowance, still inside the shorter predictive deadline.
            let protectsChain = cached.header.isIDR || cached.header.frameID == refreshID
            let limit = protectsChain ? limits.maximumKeyFrameRepairRounds : limits.maximumRepairRounds
            guard limit > 0 else { return events }
            let interval = max(limits.nackInterval, estimatedRoundTrip)
            // A small final update may have no successor. Allow it one
            // last repair. Large predictions share at most four extra
            // repairs per frame, with at most two extras per fragment.
            let holes = feedback.missingRanges.reduce(0) { $0 + Int($1.count) }
            let newest = cached.header.frameID == highestInserted
            let sizeBudget = min(4, cached.fragments.count / MediaBufferLimits.largePredictionFragments)
            let tailBudget = newest ? max(1, sizeBudget) : sizeBudget
            let repairTail = limits.udpPacing != nil && !protectsChain && limit == 2
                && cached.submittedAt != nil && holes <= tailBudget
            // A lost reply can consume the last RTT at low rates. Only a
            // repeat repair for the newest frame may use the remaining time
            // reserved at submission. Silence keeps the ordinary deadline.
            let finish = now + estimatedRoundTrip + limits.repairSafetyMargin
            let lateRetry = finish >= cached.deadline
            if newest, repairTail, let history = cached.repairs, let cap = cached.finalRetryLimit {
                // If the second repair arrives within a NACK interval of the
                // deadline, a lost response can prevent a third attempt. Count
                // the same one-shot allowance even when the ordinary feedback
                // budget already reached the 250 ms submission cap.
                let nextRound = min(0.05, estimatedRoundTrip + limits.nackInterval)
                let sent = history.entries[Int(last.first)].count
                let lastChance = holes == 1 && history.tailRepairs + 2 <= tailBudget
                    && ((sent == limit && finish + nextRound >= cached.deadline)
                        || (sent == limit - 1 && finish + min(nextRound, limits.nackInterval) >= cached.deadline))
                if lateRetry || lastChance {
                    let due = min(cap, cached.deadline + estimatedRoundTrip + limits.nackInterval)
                    let reserve = lastChance ? min(cached.insertedAt + limits.keyFrameTimeToLive, due + nextRound) : due
                    let allowed = max(cached.deadline, reserve)
                    guard finish < allowed else { return events }
                    // Commit only when at least one fragment passes cooldown.
                    cached.deadline = allowed
                    cached.finalRetryLimit = nil
                }
            } else if lateRetry {
                return events
            }
            let history = cached.repairs ?? RepairHistory(count: cached.fragments.count)
            // A burst can take both repairs together. Close to expiry, let
            // the newest frame retry both if there is credit for the pair.
            // Keep the same per-fragment cooldown and delivery deadline.
            let retryPair = repairTail && newest && holes == 2 && history.tailRepairs + holes <= tailBudget
                && cached.deadline - now <= 3 * interval
            var fragments: [MediaFragment] = []
            // MediaFeedback validates sorted, non-overlapping, positive ranges.
            for range in feedback.missingRanges {
                let end = Int(range.first) + Int(range.count)
                for index in Int(range.first)..<end {
                    let entry = history.entries[index]
                    guard entry.count == 0 ? !lateRetry : now - entry.sentAt >= interval else { continue }
                    if entry.count >= limit {
                        guard repairTail, history.tailRepairs < tailBudget,
                              entry.count == limit || ((holes == 1 || retryPair) && entry.count == limit + 1) else { continue }
                        history.tailRepairs += 1
                    }
                    history.entries[index] = .init(count: entry.count + 1, sentAt: now)
                    fragments.append(cached.fragments[index])
                }
            }
            guard !fragments.isEmpty else { return events }
            cached.repairs = history
            frames[feedback.header.frameID] = cached
            events.append(.retransmit(fragments))
        }
        return events
    }

    public func expire() -> [MediaSendEvent] { expire(at: currentTime()) }

    public func replaceStream(_ stream: MediaStreamID, firstFrameID: UInt64 = 1) -> [MediaSendEvent] {
        var events: [MediaSendEvent] = []
        for id in frames.keys.sorted() {
            if let frame = remove(id) { events.append(.terminal(header: frame.header, sequence: frame.sequence, reason: .superseded)) }
        }
        self.stream = stream
        nextFrameID = firstFrameID
        nextPacketSequence = 1
        awaitingIDR = nil
        needsFirstIDR = true
        requiresRecovery = firstFrameID == UInt64.max
        highestInserted = nil
        refreshID = nil
        return events
    }

    private func currentTime() -> TimeInterval {
        let now = clock()
        if now.isFinite { lastNow = max(lastNow, now) }
        return lastNow
    }

    private func remove(_ id: UInt64) -> CachedFrame? {
        guard let frame = frames.removeValue(forKey: id) else { return nil }
        bufferedBytes -= frame.bytes
        return frame
    }

    private func expire(at now: TimeInterval) -> [MediaSendEvent] {
        guard !requiresRecovery, let frame = frames.values.filter({ now >= $0.deadline })
            .min(by: { $0.header.frameID < $1.header.frameID }) else { return [] }
        return invalidate(at: frame.header)
    }

    private func invalidate(at header: MediaFrameHeader) -> [MediaSendEvent] {
        guard !requiresRecovery else { return [] }
        requiresRecovery = true
        var events: [MediaSendEvent] = []
        for id in frames.keys.sorted() {
            if let frame = remove(id) { events.append(.terminal(header: frame.header, sequence: frame.sequence, reason: .expired)) }
        }
        awaitingIDR = nil
        events.append(.recoveryRequired(header))
        return events
    }
}
