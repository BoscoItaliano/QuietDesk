import AppKit
import CoreVideo
import Foundation
import Network
import QuietDeskCore

@MainActor
@main
enum MacAssistanceChecks {
    static func main() async throws {
        switch CommandLine.arguments[1] {
        case "viewer": try await viewer()
        case "viewer-without-permissions": try await viewer(supportsPermissions: false)
        case "approved-app":
            try await approvedApp(at: URL(fileURLWithPath: CommandLine.arguments[2], isDirectory: true))
        default: try await guest()
        }
    }

    private static func approvedApp(at url: URL) async throws {
        let application = try ApprovedApplication(at: url)
        let running = try await application.launch()
        defer { running.terminate() }
        let id = application.bundleID
        let pid = running.processIdentifier
        try require(application.matchesWindowOwner(bundleID: id, pid: pid, applicationPID: pid))
        try require(!application.matchesWindowOwner(bundleID: id, pid: pid + 1, applicationPID: pid))
        try require(!application.matchesWindowOwner(bundleID: "local.quietdesk.checks.other-app", pid: pid, applicationPID: pid))
        try require(!application.matchesWindowOwner(bundleID: nil, pid: nil, applicationPID: pid))

        let changed = url.deletingLastPathComponent().appendingPathComponent("changed", isDirectory: true)
        try FileManager.default.createDirectory(at: changed, withIntermediateDirectories: true)
        let copy = changed.appendingPathComponent(url.lastPathComponent)
        try FileManager.default.copyItem(at: url, to: copy)
        defer { try? FileManager.default.removeItem(at: copy) }
        let registeredCopy = try ApprovedApplication(at: copy)
        do {
            try registeredCopy.validateRunning(running)
            fatalError("Accepted an instance at a different URL with the same name and bundle ID")
        } catch is DeskError {}
        let plist = copy.appendingPathComponent("Contents/Info.plist")
        var contents = try Data(contentsOf: plist)
        contents.append(10)
        try contents.write(to: plist)
        do {
            try registeredCopy.validateRegistration()
            fatalError("Accepted changed signed content")
        } catch is DeskError {}
        try require(running.terminate())
        for _ in 0..<40 {
            if running.isTerminated { break }
            try await Task.sleep(for: .milliseconds(50))
        }
        try require(running.isTerminated)
        do {
            try application.validateRunning(running)
            fatalError("Accepted a terminated process")
        } catch is DeskError {}
        emit("approved-app identity, native launch and exit passed")
    }

    private static func guest() async throws {
        let args = CommandLine.arguments
        let fixture = try JSONDecoder().decode([String: [UInt8]].self, from: Data(contentsOf: URL(fileURLWithPath: args[4])))
        let frame = try VideoPacket.decode(Data(fixture["legacyFirstFrame"]!.dropFirst(5)))
        var screen = false
        var pressed = false
        var exit = false
        var captured = false
        var selection: CheckedContinuation<Void, Error>?
        var endWindow: ((String) -> Void)?
        let hello = Hello(name: "Synthetic Mac guest", width: 32, height: 32, settings: StreamSettings(),
                          canControl: false, capabilityNegotiationV1: true)
        let session = GuestSession(executable: URL(fileURLWithPath: args[3]), screenPermission: { screen },
            inputPermission: { true }, prepareDesktop: {
                if endWindow != nil { emit("unexpected-desktop") }
                return GuestSession.Desktop(hello: hello, start: { send, _ in
                    captured = true
                    emit("capture")
                    send(frame)
                }, stop: { emit("stopped") }, input: { input in
                    try input.validate()
                    if input.kind == .keyDown {
                        pressed = true
                        emit("input-\(input.keyCode)")
                    }
                }, release: {
                    if pressed { emit("released"); pressed = false }
                }, acknowledge: { _ in emit("barrier") })
            }, prepareWindow: { app, onEnd in
                if app != nil { emit("synthetic-app-launched") }
                try await withCheckedThrowingContinuation { continuation in
                    selection = continuation
                    emit("picking-window")
                }
                endWindow = onEnd
                return GuestSession.Desktop(hello: hello, start: { send, _ in
                    captured = true
                    emit("window-capture")
                    send(frame)
                }, stop: { emit("window-stopped") }, input: { _ in
                    emit("unexpected-window-input")
                }, release: {}, acknowledge: { _ in emit("barrier") })
            }, onExit: { exit = true; emit("exit") })
        session.start(server: args[2], code: args.count > 5 ? args[5] : nil)
        var postedCode = false
        var postedTechnician = false
        let observe = Task {
            while !Task.isCancelled {
                if let code = session.invitationCode, !postedCode { emit(code); postedCode = true }
                if let tech = session.technician, !postedTechnician { emit(tech); postedTechnician = true }
                if !session.running && !exit && session.status != "协助已结束" {
                    emit(session.status)
                    return
                }
                try await Task.sleep(for: .milliseconds(20))
            }
        }
        defer { observe.cancel() }
        for await command in lines() {
            switch command {
            case "blocked":
                session.decide(view: true)
                try require(session.confirming && !session.screenAllowed)
                emit("blocked")
            case "view":
                screen = true
                session.decide(view: true)
            case "choose-window": session.chooseWindow()
            case "open-approved-app":
                let fixture = ProcessInfo.processInfo.environment["QUIETDESK_ASSIST_TEST_APPROVED_APP"]!
                session.chooseWindow(opening: try ApprovedApplication(at: URL(fileURLWithPath: fixture, isDirectory: true)))
            case "select-window":
                selection?.resume()
                selection = nil
            case "cancel-picker":
                selection?.resume(throwing: DeskError.invalid("synthetic picker canceled"))
                selection = nil
            case "lose-window": endWindow?("synthetic selected window lost")
            case "deny": session.decide(view: false)
            case "toggle": session.toggleControl()
            case "revoke-screen":
                screen = false
                session.refreshPermissions()
            case "end": session.finish("协助已结束", exit: true)
            default: throw DeskError.invalid("Unexpected fixture command")
            }
            if ["end", "revoke-screen", "cancel-picker", "lose-window"].contains(command) { break }
        }
        while session.running || !exit && (captured || session.status == "协助已结束") {
            try await Task.sleep(for: .milliseconds(20))
        }
        if !exit { try await Task.sleep(for: .milliseconds(100)) }
    }

    private static func viewer(supportsPermissions: Bool = true) async throws {
        let commands = lines()
        var iterator = commands.makeAsyncIterator()
        let route = try JSONDecoder().decode(TemporaryAssistance.Route.self, from: Data((await iterator.next())!.utf8))
        let (relay, key) = try route.viewerTransport()
        // The technician can obtain handoff before the guest has registered its local listener.
        let port: UInt16 = try await CallbackOperation.run { finish in
            relay.onReady = { finish(.success($0)) }
            relay.onClose = { finish(.failure($0)) }
            relay.start()
        }
        defer { relay.stop() }
        let peer = Peer(connection: NWConnection(host: "127.0.0.1", port: NWEndpoint.Port(rawValue: port)!,
                                                  using: SecureTransport.parameters(key: key)))
        let receiver = ViewerFixture(session: route.session)
        peer.onMessage = { message in
            if !supportsPermissions, message.kind == .hello {
                peer.send(Message(.capabilityOffer, Data()))
                emit("legacy-hello")
                return
            }
            do { try receiver.receive(message, peer: peer) }
            catch { peer.close("fixture receive failed: \(error.localizedDescription)") }
        }
        peer.onClose = { _ in emit("disconnected") }
        peer.start()
        while let command = await iterator.next() {
            if command == "stop" { break }
            if command == "barrier" {
                var payload = Data()
                payload.put(UInt32(1))
                peer.send(Message(.acknowledgement, payload))
            } else {
                var input = RemoteInput(kind: .keyDown)
                input.keyCode = UInt16(command)!
                peer.send(try Wire.json(.input, input))
            }
        }
        peer.close()
    }

    private static func require(_ condition: Bool) throws {
        if !condition { throw DeskError.invalid("Fixture assertion failed") }
    }

    private static func lines() -> AsyncStream<String> {
        AsyncStream { continuation in
            DispatchQueue.global().async {
                while let line = readLine() { continuation.yield(line) }
                continuation.finish()
            }
        }
    }

    fileprivate nonisolated static func emit(_ value: String) {
        FileHandle.standardOutput.write(Data((value + "\n").utf8))
    }
}

private final class ViewerFixture {
    var admission: TemporaryAssistance.ViewerAdmission
    let decoder = VideoDecoder()

    init(session: UUID) { admission = .init(session: session) }

    func receive(_ message: Message, peer: Peer) throws {
        switch message.kind {
        case .hello:
            let (_, offer) = try admission.acceptHello(message)
            peer.send(offer)
        case .capabilityOffer:
            try admission.acceptCapabilities(message)
        case .sessionPermissions:
            try admission.acceptPermissions(message)
            switch admission.permissions {
            case .view: MacAssistanceChecks.emit("view")
            case [.view, .input]: MacAssistanceChecks.emit("control")
            default: throw DeskError.invalid("Unexpected permission")
            }
        case .video:
            guard admission.permissions.contains(.view) else { throw DeskError.invalid("Video before consent") }
            let packet = try VideoPacket.decode(message.payload)
            decoder.decode(packet) { result in
                if case .success(let pixels) = result, CVPixelBufferGetWidth(pixels) == 32 {
                    MacAssistanceChecks.emit("first-frame")
                } else { peer.close("Invalid synthetic frame") }
            }
        default: break
        }
    }
}
