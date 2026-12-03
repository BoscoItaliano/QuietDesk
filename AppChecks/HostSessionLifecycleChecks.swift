import CoreGraphics
import Foundation
import Network
import QuietDeskCore
@testable import QuietDesk

private struct CheckFailure: Error, CustomStringConvertible {
    let description: String
    init(_ description: String) { self.description = description }
}

private final class EventLog: @unchecked Sendable {
    private let lock = NSLock()
    private var events: [CGEventType] = []
    func post(_ event: CGEvent) { lock.withLock { events.append(event.type) } }
    func snapshot() -> [CGEventType] { lock.withLock { events } }
}

@main
private struct HostSessionLifecycleChecks {
    @MainActor
    static func main() async throws {
        try require(Bundle.main.bundleIdentifier == "local.quietdesk.checks.host-session", "Isolated check bundle is missing")
        try checkInputAndIdentity()
        try await checkRapidStopAndRetry()
        try await checkDisplayWindowTeardown()
    }

    private static func require(_ condition: Bool, _ message: String) throws {
        if !condition { throw CheckFailure(message) }
    }

    @MainActor
    private static func makeSession(key: PairingKey) -> HostSession {
        let connection = NWConnection(host: "127.0.0.1", port: 5908, using: .tcp)
        return HostSession(peer: Peer(connection: connection), key: key)
    }

    @MainActor
    private static func checkInputAndIdentity() throws {
        let key = try PairingKey.generate()
        let credentialKey = try AccountSessionCredential(id: UUID(), key: key.data, scope: .desktop,
                                                         exp: 0, persistent: true).pairingKey
        let host = makeSession(key: credentialKey)
        let tools = MacHostSessionTools(binding: .init(actorID: "fixture-viewer", targetID: "fixture-host"))
        host.tools = tools
        tools.register(in: host.extensions) { _ in }
        let pending = HostInputGate()
        let events = EventLog()
        host.injector = InputInjector(concurrentBounds: CGRect(x: 0, y: 0, width: 100, height: 100),
                                      isTrusted: { true }, postEvent: { events.post($0) },
                                      capsLockState: { false }, pointerLocation: { nil })
        func keyDown() -> HostImmediateInputQueue.Item {
            let input = RemoteInput(kind: .keyDown)
            return .init(input: input, fromDatagram: false,
                         permission: host.inputGate.authorizeInput(epoch: input.managedInputEpoch))
        }
        host.updateControl(accessibilityGranted: false, locallyAllowed: true)
        host.syncInput(ready: true, approvalBlocksInput: false)
        _ = try host.inputGate.receiveImmediate(keyDown())
        try require(events.snapshot().isEmpty, "Local consent alone enabled input")

        let wrongKey = try PairingKey.generate()
        try require(host.acceptsAuxiliary(key: credentialKey) && !host.acceptsAuxiliary(key: key)
                    && !host.acceptsAuxiliary(key: wrongKey) && host.authenticatedCredentialID == credentialKey.approvedConnectionID,
                    "Auxiliary session accepted a different authenticated key")
        host.controlStatusSubscribed = true
        tools.setPermissions([.view, .input])
        host.updateControl(accessibilityGranted: true, locallyAllowed: true)
        host.syncInput(ready: true, approvalBlocksInput: false)
        _ = try pending.receiveImmediate(keyDown())
        try require(events.snapshot().isEmpty, "A candidate reached the current controller's injector")
        _ = try host.inputGate.receiveImmediate(keyDown())

        let queued = keyDown()
        tools.setPermissions([.view])
        host.updateControl(accessibilityGranted: false, locallyAllowed: true)
        host.syncInput(ready: true, approvalBlocksInput: false)
        host.suspendInput()
        _ = try host.inputGate.receiveImmediate(keyDown())
        try require(events.snapshot() == [.keyDown, .keyUp] && host.controlStatusSubscribed,
                    "Permission withdrawal failed to release input or retain the subscription")
        tools.setPermissions([.view, .input])
        host.updateControl(accessibilityGranted: true, locallyAllowed: true)
        host.syncInput(ready: true, approvalBlocksInput: false)
        _ = try host.inputGate.receiveImmediate(queued)
        try require(events.snapshot() == [.keyDown, .keyUp], "Input queued before revoke survived regrant")
        host.end(lockAfterSession: false)
        host.syncInput(ready: true, approvalBlocksInput: false)
        try require(host.inputGate.snapshot().closed && !host.acceptsAuxiliary(key: credentialKey),
                    "A late callback reopened a closed session")
        print("PASS candidate isolation, authenticated auxiliary binding, permission withdrawal and input release")
    }

    @MainActor
    private static func checkRapidStopAndRetry() async throws {
        let key = try PairingKey.generate()
        var oldCleanup: Task<Void, Never>?
        for _ in 0..<2 {
            let old = makeSession(key: key)
            let streamer = ScreenStreamer()
            old.streamer = streamer
            old.prepareCapture(after: nil, and: oldCleanup) { session in
                _ = await session.awaitInitialSettings(grace: .seconds(30))
            }
            if oldCleanup == nil {
                let deadline = ContinuousClock.now + .seconds(2)
                while !old.isAwaitingInitialSettings, ContinuousClock.now < deadline { await Task.yield() }
                try require(old.isAwaitingInitialSettings, "Capture startup never reached the wait")
            }
            old.end(lockAfterSession: false)
            let cleanup = old.captureCleanup
            old.end(lockAfterSession: false)
            old.resolveInitialSettings(nil)
            try require(cleanup != nil && old.peer == nil && old.inputGate.snapshot().closed,
                        "Stopping startup did not detach capture cleanup and close input")
            oldCleanup = cleanup
        }

        let completed = makeSession(key: key)
        completed.prepareCapture(after: nil, and: oldCleanup) { _ in }
        await completed.captureTask?.value
        try require(completed.captureTask == nil, "A finished capture attempt retained its startup task")
        completed.end(lockAfterSession: false)

        let next = makeSession(key: key)
        var reachedStartup = false
        next.prepareCapture(after: nil, and: oldCleanup) { _ in reachedStartup = true }
        await next.captureTask?.value
        try require(reachedStartup && next.acceptsAuxiliary(key: key) && !next.controlStatusSubscribed,
                    "A retry inherited the previous attempt's state")
        next.end(lockAfterSession: false)
        print("PASS rapid capture stop, startup task cleanup and retry")
    }
    @MainActor
    private static func checkDisplayWindowTeardown() async throws {
        let key = try PairingKey.generate()
        let closing = makeSession(key: key)
        let staying = makeSession(key: key)
        let first = DisplaySnapshot(id: 1, pixelWidth: 100, pixelHeight: 100, bounds: CGRect(x: 0, y: 0, width: 100, height: 100))
        let second = DisplaySnapshot(id: 2, pixelWidth: 200, pixelHeight: 100, bounds: CGRect(x: 100, y: 0, width: 200, height: 100))
        for (host, captured) in [(closing, first), (staying, second)] {
            let tools = MacHostSessionTools(binding: .init(actorID: "fixture-\(captured.id)", targetID: "fixture-host"))
            tools.setPermissions([.view, .input])
            host.tools = tools
            host.capturedDisplay = captured
            host.keepsDisplay = true
            host.updateControl(accessibilityGranted: true, locallyAllowed: true)
            host.syncInput(ready: true, approvalBlocksInput: false)
        }
        try require(DisplaySelection.requiresRestart(captured: first, available: [second])
                    && !DisplaySelection.requiresRestart(captured: second, available: [second]),
                    "The synthetic display removal affected both windows")

        let (updates, send) = AsyncStream<DisplaySnapshot>.makeStream()
        var oldUpdateApplied = false
        let (started, signalStart) = AsyncStream<Void>.makeStream()
        let update = Task {
            signalStart.yield()
            signalStart.finish()
            for await _ in updates {
                guard !Task.isCancelled else { return }
                oldUpdateApplied = true
            }
        }
        closing.displayTask = update
        for await _ in started { break }
        let revoked = closing.inputGate.authorizeInput(epoch: nil)
        closing.tools?.setPermissions([.view])
        closing.updateControl(accessibilityGranted: false, locallyAllowed: true)
        closing.syncInput(ready: true, approvalBlocksInput: false)
        closing.end(lockAfterSession: false)
        send.yield(second)
        send.finish()
        await update.value

        try require(update.isCancelled && !oldUpdateApplied && closing.inputGate.snapshot().closed
                    && revoked != nil && closing.inputGate.authorizeInput(epoch: nil) == nil,
                    "Closing the first window left its display work or revoked input active")
        try require(staying.peer != nil && staying.capturedDisplay == second && staying.inputGate.authorizeInput(epoch: nil) != nil,
                    "Closing or revoking one window changed the other session")
        staying.end(lockAfterSession: false)
        print("PASS synthetic display removal, per-window cancellation and permission isolation")
    }

}
