import Foundation
import QuietDeskCore

@main
struct MacCollaborationChecks {
    @MainActor
    static func main() throws {
        guard #available(macOS 14.4, *) else { return }
        let first = try Participants()
        let second = try Participants()
        let point = CollaborationPoint(id: 0, x: 1234, y: 5678)

        first.viewer.draw([point])
        second.viewer.draw([.init(id: 0, x: 9876, y: 5432)])
        try first.toHost()
        try second.toHost()
        precondition(first.host.remoteLayer == [[point]])
        precondition(second.host.remoteLayer.first?.first?.x == 9876)
        precondition(!first.tools.gate.snapshot.permissions.contains(.input))

        first.host.draw([point])
        try first.toViewer()
        precondition(first.viewer.remoteLayer == [[point]] && first.viewer.localLayer == [[point]])
        precondition(second.viewer.remoteLayer.isEmpty)
        first.viewer.clear()
        try first.toHost()
        precondition(first.host.remoteLayer.isEmpty && first.host.localLayer == [[point]])
        precondition(second.host.remoteLayer.count == 1)

        Thread.sleep(forTimeInterval: 0.02)
        first.viewer.draw([point])
        let previousGeneration = first.host.declaration?.canvasGeneration
        first.bind(codecEpoch: 2)
        precondition(first.host.declaration?.canvasGeneration != previousGeneration)
        try first.toHost()
        precondition(first.host.remoteLayer.isEmpty && first.host.localLayer.isEmpty)

        second.host.annotationConsent = false
        try second.toViewer()
        precondition(second.host.remoteLayer.isEmpty && second.viewer.localLayer.isEmpty)
        precondition(!second.viewer.drawable)
        first.hostExtensions.end()
        first.viewerExtensions.end()
        precondition(!first.host.drawable && !first.viewer.drawable)
        print("Mac collaboration passed: independent viewers and directions, view-only drawing, clear, rebind, revoke and teardown")
    }

    @MainActor
    private final class Participants {
        let host = MacCollaboration()
        let viewer = MacCollaboration()
        let hostExtensions = AppleSessionExtensions()
        let viewerExtensions = AppleSessionExtensions()
        let tools = MacHostSessionTools(binding: .init(actorID: "synthetic viewer", targetID: "synthetic host"))
        let mirror = ViewerSessionTools()
        let stream = UUID()
        var hostMessages: [Message] = []
        var viewerMessages: [Message] = []

        init() throws {
            tools.register(in: hostExtensions) { [unowned self] in viewerMessages.append($0) }
            tools.onSnapshot = { [unowned self] in host.updateSnapshot($0) }
            host.register(in: hostExtensions) { [unowned self] in viewerMessages.append($0) }
            host.consentChanged = { [unowned self] in
                tools.setPermissions(host.annotationConsent ? [.view, .annotate] : [.view])
            }
            mirror.register(in: viewerExtensions, send: { _ in }) { [unowned self] _ in
                viewer.updateSnapshot(mirror.snapshot)
            }
            viewer.register(in: viewerExtensions) { [unowned self] in hostMessages.append($0) }
            hostExtensions.beginHost(advertised: true)
            let offer = viewerExtensions.beginViewer(hostAdvertised: true)!
            _ = try hostExtensions.receive(offer) { viewerMessages.append($0) }
            host.negotiated()
            try tools.negotiated()
            try toViewer()
            precondition(!host.drawable && !viewer.drawable)
            host.annotationConsent = true
            viewer.annotationConsent = true
            bind(codecEpoch: 1)
            try toViewer()
            precondition(host.drawable && viewer.drawable)
        }

        func bind(codecEpoch: UInt32) {
            let state = VideoStreamState(settings: .init(), width: 1920, height: 1080)
            let bound = host.bindHost(state, stream: .init(sessionID: stream, transportEpoch: 1, codecEpoch: codecEpoch))!
            viewer.setCanvas(bound.canvasGeneration!)
        }

        func toHost() throws {
            while !hostMessages.isEmpty { _ = try hostExtensions.receive(hostMessages.removeFirst()) { _ in } }
        }

        func toViewer() throws {
            while !viewerMessages.isEmpty {
                let message = viewerMessages.removeFirst()
                _ = try viewerExtensions.receive(message) { _ in }
                if message.kind == .capabilityOffer { viewer.negotiated() }
            }
        }
    }
}
