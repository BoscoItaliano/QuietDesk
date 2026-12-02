import Foundation
import QuietDeskCore

@main
struct MobileSessionToolsChecks {
    struct Failure: Error { let detail: String }

    static func check(_ passed: @autoclosure () throws -> Bool, _ detail: String) throws {
        guard try passed() else { throw Failure(detail: detail) }
    }

    @MainActor
    static func main() throws {
        let tools = MobileSessionTools()
        let viewer = AppleSessionExtensions()
        var outbound: [Message] = []
        tools.register(in: viewer, send: { outbound.append($0) }, permissionsChanged: { _ in })

        let legacy = AppleSessionExtensions()
        MobileSessionTools().register(in: legacy, send: { _ in }, permissionsChanged: { _ in })
        try check(legacy.beginViewer(hostAdvertised: false) == nil, "Legacy hosts must never receive an offer")
        let supported: Set<SessionCapability> = [.sessionPermissions, .textChat, .systemSummary, .recordingConsent]
        var host = SessionCapabilities.host(local: supported)
        guard let offer = viewer.beginViewer(hostAdvertised: true), let reply = try host.receive(offer.payload) else {
            throw Failure(detail: "Missing offer exchange")
        }
        func receive(_ message: Message) throws {
            try check(viewer.receive(message, reply: { _ in }), "A mobile extension message fell through")
        }
        try receive(reply)

        let binding = SessionPermissionBinding(actorID: "synthetic-viewer", targetID: "synthetic-host")
        let gate = SessionPermissionGate(binding: binding, permissions: [.view, .chat, .systemSummary])
        func publishPermissions() throws {
            guard let packet = try gate.snapshot.message(using: host) else { throw Failure(detail: "Missing snapshot") }
            try receive(packet)
        }
        try publishPermissions()
        try check(tools.hasChat && tools.hasSummary && tools.allows(.chat), "Snapshot did not enable granted tools")
        guard var hostChat = SessionChat(sessionID: binding.sessionID, capabilities: host) else {
            throw Failure(detail: "No host chat")
        }

        try tools.setChatConsent(true)
        try check(try hostChat.receive(outbound.removeFirst()) == .peerConsent(true), "Host did not receive consent")
        do {
            try tools.sendChat("requires both sides")
            throw Failure(detail: "Message sent with one-sided consent")
        } catch is DeskError {}
        try receive(hostChat.setConsent(true))
        try tools.sendChat("from iOS")
        try check(try hostChat.receive(outbound.removeFirst()) == .text("from iOS"), "Host did not receive iOS text")
        guard let answer = try hostChat.send("from host") else { throw Failure(detail: "Host could not send") }
        try receive(answer)
        try check(tools.transcript.map(\.text) == ["from iOS", "from host"], "Both directions must render")

        try tools.requestSummary()
        let request = try SessionSystemSummaryRequest.receive(outbound.removeFirst(), sessionID: binding.sessionID, using: host)
        try receive(request.reply(.available(.init(osVersion: "Synthetic OS", logicalProcessors: 2))))
        try check(tools.summary == .available(.init(osVersion: "Synthetic OS", logicalProcessors: 2)), "Missing real reply")
        try tools.requestSummary()
        let outstanding = try SessionSystemSummaryRequest.receive(outbound.removeFirst(), sessionID: binding.sessionID, using: host)
        gate.replace([.view])
        try publishPermissions()
        try check(try hostChat.receive(outbound.removeFirst()) == .peerConsent(false), "Revocation did not withdraw local consent")
        try receive(outstanding.reply(.available(.init(osVersion: "Stale reply"))))
        try check(tools.transcript.isEmpty && tools.summary == nil && !tools.summaryPending, "Revoked content or request survived")
        viewer.end()
        try check(tools.snapshot == nil && !tools.hasChat && !tools.hasSummary, "Disconnect retained negotiated session state")
        print("Mobile session tools: legacy, snapshot, two-way consent, text, summary, withdrawal and teardown passed")
    }
}
