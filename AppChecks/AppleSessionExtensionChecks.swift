import Foundation
import QuietDeskCore

@main
struct AppleSessionExtensionChecks {
    private final class CallbackLifetime {}

    private struct Failure: Error {
        let message: String
    }

    private static func check(_ passed: @autoclosure () throws -> Bool, _ message: String) throws {
        guard try passed() else { throw Failure(message: message) }
    }

    @MainActor
    static func main() throws {
        // Reuse a framed message in this fixture. Production registers the legacy control subscription.
        let sample = Message(.controlStatus, Data())
        var allowed = AppleSessionExtensions.Consent(hostAllows: true, viewerAllows: true)
        var firstCalls = 0
        var secondCalls = 0
        var endCalls = 0
        let first = AppleSessionExtensions()
        let second = AppleSessionExtensions()
        weak var lifetime: CallbackLifetime?
        do {
            let ownedByHandler = CallbackLifetime()
            lifetime = ownedByHandler
            first.register(.controlStatus, requiring: .textChat, consent: { allowed }, onEnd: { endCalls += 1 }) { _ in
                withExtendedLifetime(ownedByHandler) { firstCalls += 1 }
            }
        }
        try check(lifetime != nil, "Registration did not retain its callback")
        second.register(.controlStatus, requiring: .textChat, consent: {
            .init(hostAllows: true, viewerAllows: true)
        }) { _ in secondCalls += 1 }
        let viewer = AppleSessionExtensions()
        viewer.register(.controlStatus, requiring: .textChat, consent: {
            .init(hostAllows: true, viewerAllows: true)
        }) { _ in }
        guard let offer = viewer.beginViewer(hostAdvertised: true) else {
            throw Failure(message: "Viewer did not offer its registered capability")
        }

        first.beginHost(advertised: true)
        second.beginHost(advertised: true)
        func negotiate(_ connection: AppleSessionExtensions) throws -> Message {
            var reply: Message?
            try check(connection.receive(offer, reply: { reply = $0 }), "Offer did not reach connection")
            guard let reply else { throw Failure(message: "Host did not reply") }
            return reply
        }
        func deliver(_ connection: AppleSessionExtensions) throws {
            try check(connection.receive(sample, reply: { _ in }), "Registered packet fell through")
        }

        try deliver(first)
        try check(firstCalls == 0, "Handler ran before agreement")
        let reply = try negotiate(first)
        try check(viewer.receive(reply, reply: { _ in }), "Viewer did not accept host agreement")
        try deliver(first)
        try deliver(second)
        try check(firstCalls == 1 && secondCalls == 0, "Agreement crossed connections")

        _ = try negotiate(second)
        allowed.hostAllows = false
        try deliver(first)
        try deliver(second)
        try check(firstCalls == 1 && secondCalls == 1, "Host withdrawal failed or affected the other connection")
        allowed.hostAllows = true
        allowed.viewerAllows = false
        try deliver(first)
        try check(firstCalls == 1, "Viewer withdrawal did not take effect")
        allowed.viewerAllows = true

        first.end()
        first.end()
        try check(lifetime == nil, "Ended connection retained its callback")
        try deliver(first)
        try deliver(second)
        try check(endCalls == 1 && firstCalls == 1 && secondCalls == 2, "End ran twice or a stale callback ran")

        let reconnected = AppleSessionExtensions()
        reconnected.register(.controlStatus, requiring: .textChat, consent: { allowed }) { _ in firstCalls += 1 }
        reconnected.beginHost(advertised: true)
        try deliver(reconnected)
        try check(firstCalls == 1, "Reconnect reused old agreement")
        _ = try negotiate(reconnected)
        try deliver(reconnected)
        try check(firstCalls == 2, "New agreement did not enable the handler")

        let legacy = AppleSessionExtensions()
        var legacyCalls = 0
        legacy.registerLegacy(.controlStatus) { _ in legacyCalls += 1 }
        try check(legacy.beginViewer(hostAdvertised: false) == nil, "Old host received an offer")
        try deliver(legacy)
        try check(legacyCalls == 1, "Legacy control status depended on the new negotiation")
        try check(!legacy.receive(Message(.clipboard, Data()), reply: { _ in }), "Legacy clipboard lost fallback")
        try checkPermissionSnapshotDispatch()
        print("Apple session extensions passed: agreement, two connections, live withdrawal, teardown, reconnect, legacy, permission snapshots")
    }

    @MainActor
    private static func checkPermissionSnapshotDispatch() throws {
        let host = AppleSessionExtensions()
        let viewer = AppleSessionExtensions()
        let consent = AppleSessionExtensions.Consent(hostAllows: true, viewerAllows: true)
        let gate = SessionPermissionGate(binding: .init(actorID: "fixture-viewer", targetID: "fixture-host"),
                                         permissions: [.view, .input])
        var mirror = SessionPermissionMirror()
        host.register(.sessionPermissions, requiring: .sessionPermissions, consent: { consent }) { _ in }
        viewer.register(.sessionPermissions, requiring: .sessionPermissions, consent: { consent }) { [weak viewer] message in
            guard let negotiated = viewer?.capabilities else { throw Failure(message: "Missing viewer agreement") }
            try mirror.receive(message, using: negotiated)
        }
        host.beginHost(advertised: true)
        guard let offer = viewer.beginViewer(hostAdvertised: true) else { throw Failure(message: "Missing offer") }
        var reply: Message?
        try check(host.receive(offer) { reply = $0 }, "Offer was not dispatched")
        guard let reply else { throw Failure(message: "Missing host agreement") }
        try check(viewer.receive(reply) { _ in }, "Reply was not dispatched")
        guard let negotiated = host.capabilities else { throw Failure(message: "Missing host agreement") }
        func publishPermissions() throws {
            guard let update = try gate.snapshot.message(using: negotiated) else { throw Failure(message: "Missing snapshot") }
            try check(viewer.receive(update) { _ in }, "Snapshot was not dispatched")
        }
        try publishPermissions()
        try check(mirror.snapshot?.permissions == [.view, .input], "Initial permissions did not reach the viewer")
        gate.replace(.view)
        try publishPermissions()
        try check(mirror.snapshot?.permissions == .view, "Viewer missed input withdrawal")
        viewer.end()
        try check(viewer.capabilities == nil, "Teardown retained the last agreement")
    }
}
