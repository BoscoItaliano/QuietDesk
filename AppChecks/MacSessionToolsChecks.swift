import Foundation
import QuietDeskCore

@main
struct MacSessionToolsChecks {
    struct Failure: Error { let detail: String }

    @MainActor
    static func main() throws {
        let hostExtensions = AppleSessionExtensions()
        let viewerExtensions = AppleSessionExtensions()
        let binding = SessionPermissionBinding(actorID: "fixture-viewer", targetID: "fixture-host")
        var reads = 0
        let summary = SessionSystemSummary(osVersion: "Fixture OS", memoryMiB: 8192)
        let host = MacHostSessionTools(binding: binding) { reads += 1; return summary }
        let viewer = ViewerSessionTools()
        var toHost: [Message] = []
        var toViewer: [Message] = []
        host.register(in: hostExtensions) { toViewer.append($0) }
        viewer.register(in: viewerExtensions, send: { toHost.append($0) }, permissionsChanged: { _ in })
        host.setPermissions([.view, .chat, .systemSummary])
        hostExtensions.beginHost(advertised: true)
        guard let offer = viewerExtensions.beginViewer(hostAdvertised: true) else {
            throw Failure(detail: "Missing viewer capability offer")
        }
        func deliverToViewer() throws {
            while !toViewer.isEmpty { _ = try viewerExtensions.receive(toViewer.removeFirst(), reply: { _ in }) }
        }
        func deliverToHost() throws {
            while !toHost.isEmpty { _ = try hostExtensions.receive(toHost.removeFirst(), reply: { _ in }) }
        }

        _ = try hostExtensions.receive(offer, reply: { toViewer.append($0) })
        try host.negotiated()
        try deliverToViewer()
        try check(viewer.snapshot?.sessionID == binding.sessionID && reads == 0, "Snapshot binding or eager summary")
        try viewer.setChatConsent(true)
        try deliverToHost()
        do {
            try host.sendChat("one-sided")
            throw Failure(detail: "One-sided consent allowed chat")
        } catch is DeskError {}
        try host.setChatConsent(true)
        try deliverToViewer()
        try viewer.sendChat("viewer message")
        try host.sendChat("host message")
        try deliverToViewer()
        try deliverToHost()
        try check(viewer.transcript.last?.text == "host message" && host.transcript.last?.text == "viewer message",
                  "Native Apple models did not deliver chat in both directions")
        try viewer.requestSummary()
        try deliverToHost()
        try deliverToViewer()
        try check(viewer.summary == .available(summary) && reads == 1, "Explicit summary request failed")
        host.setPermissions([.view])
        try deliverToViewer()
        try deliverToHost()
        try check(viewer.transcript.isEmpty && host.transcript.isEmpty && viewer.summary == nil,
                  "Revoked tools retained session content")
        viewerExtensions.end()
        hostExtensions.end()
        try check(viewer.snapshot == nil && host.gate.snapshot.permissions.isEmpty, "Teardown retained authorization")

        let legacyExtensions = AppleSessionExtensions()
        let legacyHost = MacHostSessionTools(binding: binding)
        var legacyMessages: [Message] = []
        legacyHost.register(in: legacyExtensions) { legacyMessages.append($0) }
        legacyHost.setPermissions([.view, .chat])
        legacyExtensions.beginHost(advertised: true)
        try check(legacyMessages.isEmpty && !legacyHost.hasChat, "Old viewer received unsolicited tools")
        legacyExtensions.end()
        print("Mac host and shared Apple viewer tools: legacy, session binding, bilateral chat, requested summary, withdrawal and teardown")
    }

    static func check(_ condition: Bool, _ detail: String) throws {
        guard condition else { throw Failure(detail: detail) }
    }
}
