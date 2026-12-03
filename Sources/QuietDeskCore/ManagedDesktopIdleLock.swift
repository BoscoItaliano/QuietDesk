import Foundation

/// A separate monotonic deadline for each accepted organization desktop.
public struct ManagedDesktopIdleLock: Sendable {
    private let timeout: Duration
    private var inputEpoch: UUID?
    private var deadline: ContinuousClock.Instant
    public private(set) var challenge: UUID?

    public init(seconds: Int, now: ContinuousClock.Instant) {
        timeout = .seconds(seconds)
        deadline = now + timeout
    }

    @discardableResult
    public mutating func evaluate(at now: ContinuousClock.Instant) -> Bool {
        if challenge == nil, now >= deadline { challenge = UUID() }
        return challenge == nil
    }

    @discardableResult
    public mutating func recordInput(at now: ContinuousClock.Instant, epoch: UUID? = nil) -> Bool {
        guard evaluate(at: now), inputEpoch == epoch else { return false }
        deadline = now + timeout
        return true
    }

    @discardableResult
    public mutating func resume(challenge verified: UUID, at now: ContinuousClock.Instant) -> Bool {
        guard challenge == verified else { return false }
        challenge = nil
        inputEpoch = verified
        deadline = now + timeout
        return true
    }
}
