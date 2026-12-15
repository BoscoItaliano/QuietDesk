import AppKit
import CoreVideo
import Darwin
import Foundation
import MachO.dyld.utils
import Network
import QuietDeskCore

@MainActor
@main
enum MacAssistanceChecks {
    static func main() async throws {
        if CommandLine.arguments.count == 1 {
            // GuestSession starts its helper without arguments and sends one request per line.
            while let request = readLine() {
                let fields = try JSONSerialization.jsonObject(with: Data(request.utf8)) as? [String: Any]
                switch fields?["action"] as? String {
                case nil: emit(#"{"result":true}"#)
                case "claim", "status":
                    emit(#"{"result":{"invite":"fixture","state":"confirmation","technician":"Fixture","provider":"Synthetic Alpha","pollAfter":1}}"#)
                case "decide":
                    emit(#"{"error":{"code":"assist_scope_unavailable","message":"Synthetic organization mismatch"}}"#)
                default: throw DeskError.invalid("Unexpected helper command")
                }
            }
            return
        }
        switch CommandLine.arguments[1] {
        case "scoped-approval":
            let resources = URL(fileURLWithPath: CommandLine.arguments[2], isDirectory: true)
            let brand = try AssistBrand.load(resources: resources, trustData: Data(contentsOf: resources.appending(path: "trust.json")))
            try require(brand != nil)
            let guest = GuestSession(executable: Bundle.main.executableURL!, brand: brand,
                screenPermission: { true }, inputPermission: { false }, prepareDesktop: { throw UnexpectedCapture() },
                prepareWindow: { _, _ in throw UnexpectedCapture() }, onExit: {})
            guest.start(server: "", code: "fixture")
            let deadline = ContinuousClock.now + .seconds(6)
            while guest.running, ContinuousClock.now < deadline {
                if guest.confirming { guest.decide(view: true) }
                try await Task.sleep(for: .milliseconds(20))
            }
            try require(!guest.running && guest.lastState == "ended" && guest.status == "Synthetic organization mismatch")
            emit("Branded desktop approval ended on the kernel's organization rejection")
        case "host-sdk":
            let host = try AssistanceHost(application: Bundle.main.bundleURL)
            let timedOut = await host.status()
            try require(timedOut == .unknown)
            let recovered = await host.status()
            try require(recovered == .confirmation)
            let presented = await host.present()
            try require(presented == .unknown)
            let ended = await host.end()
            try require(ended == .ended)
            let closed = await host.status()
            try require(closed == .closed)
            emit("Host SDK kept a slow panel alive and acknowledged end after a pending reply")
        case "--host-sdk-v1":
            // Simulate a busy panel, including a reply split across the SDK deadline.
            let input = FileHandle.standardInput
            let output = FileHandle.standardOutput
            try require(try input.read(upToCount: 1) == Data("S".utf8))
            try output.write(contentsOf: Data("\"conf".utf8))
            try await Task.sleep(for: .milliseconds(4500))
            try output.write(contentsOf: Data("irmation\"\n".utf8))
            try require(try input.read(upToCount: 1) == Data("P".utf8))
            try require(try input.read(upToCount: 1) == Data("E".utf8))
            try output.write(contentsOf: Data("\"ready\"\n\"ended\"\n".utf8))
        case "viewer": try await viewer()
        case "viewer-without-permissions": try await viewer(supportsPermissions: false)
        case "approved-app":
            try await approvedApp(at: URL(fileURLWithPath: CommandLine.arguments[2], isDirectory: true),
                                  changedSliceAt: URL(fileURLWithPath: CommandLine.arguments[3], isDirectory: true),
                                  thinAt: URL(fileURLWithPath: CommandLine.arguments[4], isDirectory: true))
        default: try await guest()
        }
    }

    private static func approvedApp(at url: URL, changedSliceAt variant: URL, thinAt thin: URL) async throws {
        let original = try await ApprovedApplication(at: url)
        let application = try PropertyListDecoder().decode(ApprovedApplication.self, from: PropertyListEncoder().encode(original))
        try await expectInvalidApp { _ = try await application.launch(ifAuthorized: { false }) }
        let copy = try copyApp(at: url, into: "second-installation")
        defer { try? FileManager.default.removeItem(at: copy) }
        let registeredCopy = try await ApprovedApplication(at: copy)
        let other = try await registeredCopy.launch()
        defer { other.terminate() }

        let running = try await application.launch()
        defer { running.terminate() }
        let id = application.bundleID
        let pid = running.processIdentifier
        try require(running.bundleURL?.path == url.path)
        try require(other.bundleIdentifier == id && other.processIdentifier != pid && !other.isTerminated)
        let reopened = try await application.launch()
        try require(reopened == running)
        try require(application.matchesWindowOwner(bundleID: id, pid: pid, applicationPID: pid))
        try require(!application.matchesWindowOwner(bundleID: id, pid: pid + 1, applicationPID: pid))
        try require(!application.matchesWindowOwner(bundleID: "local.quietdesk.checks.other-app", pid: pid, applicationPID: pid))
        try require(!application.matchesWindowOwner(bundleID: nil, pid: nil, applicationPID: pid))
        try await expectInvalidApp { try await registeredCopy.validateRunning(running) }

        let malformed = try copyApp(at: url, into: "invalid-non-native-slice")
        defer { try? FileManager.default.removeItem(at: malformed) }
        let executablePath = "Contents/MacOS/ApprovedAppFixture"
        let malformedExecutable = malformed.appendingPathComponent(executablePath)
        var nonNativeOffset: Int?
        let parsed = macho_for_each_slice(malformedExecutable.path) { header, offset, _, _ in
            if Int(header.pointee.cputype) != running.executableArchitecture {
                nonNativeOffset = Int(offset)
            }
        }
        try require(parsed == 0)
        guard let nonNativeOffset else { throw DeskError.invalid("Fixture lacks a non-native slice") }
        let file = try FileHandle(forUpdating: malformedExecutable)
        let reservedField = UInt64(nonNativeOffset + MemoryLayout<mach_header_64>.size - MemoryLayout<UInt32>.size)
        try file.seek(toOffset: reservedField)
        guard let byte = try file.read(upToCount: 1)?.first else { throw DeskError.invalid("Fixture slice is truncated") }
        try file.seek(toOffset: reservedField)
        try file.write(contentsOf: Data([byte ^ 1]))
        try file.close()
        try await expectInvalidApp { _ = try await ApprovedApplication(at: malformed) }

        let current = copy.appendingPathComponent(executablePath)
        let replacement = variant.appendingPathComponent(executablePath)
        let staged = copy.deletingLastPathComponent().appendingPathComponent("replacement-executable")
        try FileManager.default.copyItem(at: replacement, to: staged)
        try require(rename(staged.path, current.path) == 0)
        _ = try await ApprovedApplication(at: copy)
        try await expectInvalidApp { try await registeredCopy.validateRegistration() }
        try require(!other.isTerminated)
        try await expectInvalidApp { try await registeredCopy.validateRunning(other) }
        try await stopFixture(other)

        let changedResource = try copyApp(at: url, into: "changed-resource")
        defer { try? FileManager.default.removeItem(at: changedResource) }
        let originallySigned = try await ApprovedApplication(at: changedResource)
        let plist = changedResource.appendingPathComponent("Contents/Info.plist")
        var contents = try Data(contentsOf: plist)
        contents.append(10)
        try contents.write(to: plist)
        try await expectInvalidApp { try await originallySigned.validateRegistration() }

        let thinApp = try await ApprovedApplication(at: thin)
        let cancelled = Task { @MainActor in
            _ = try await thinApp.launch()
        }
        cancelled.cancel()
        do {
            try await cancelled.value
            throw DeskError.invalid("Accepted a canceled launch")
        } catch is CancellationError {}
        try require(NSRunningApplication.runningApplications(withBundleIdentifier: id).allSatisfy { $0.bundleURL?.path != thin.path })

        let thinRunning = try await thinApp.launch()
        defer { thinRunning.terminate() }
        try await thinApp.validateRunning(thinRunning)
        try await stopFixture(running)
        try await expectInvalidApp { try await application.validateRunning(running) }
        emit("approved-app registered installation, Universal slices, native and thin launch, exit and cancellation passed")
    }

    private static func copyApp(at url: URL, into directory: String) throws -> URL {
        let parent = url.deletingLastPathComponent().appendingPathComponent(directory, isDirectory: true)
        try FileManager.default.createDirectory(at: parent, withIntermediateDirectories: true)
        let copy = parent.appendingPathComponent(url.lastPathComponent)
        try FileManager.default.copyItem(at: url, to: copy)
        return copy
    }

    private static func stopFixture(_ app: NSRunningApplication) async throws {
        try require(app.terminate())
        for _ in 0..<40 {
            if app.isTerminated { return }
            try await Task.sleep(for: .milliseconds(50))
        }
        throw DeskError.invalid("Fixture did not exit")
    }

    private static func expectInvalidApp(_ operation: () async throws -> Void) async throws {
        do {
            try await operation()
        } catch DeskError.invalid {
            return
        }
        throw DeskError.invalid("Accepted an invalid package or process")
    }

    private static func guest() async throws {
        let args = CommandLine.arguments
        let fixture = try JSONDecoder().decode([String: [UInt8]].self, from: Data(contentsOf: URL(fileURLWithPath: args[4])))
        let frame = try VideoPacket.decode(Data(fixture["legacyFirstFrame"]!.dropFirst(5)))
        var screen = false
        var pressed = false
        var exit = false
        var captured = false
        var selectionNumber = 0
        var selections: [Int: (result: CheckedContinuation<Void, Error>, onEnd: (String) -> Void)] = [:]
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
                selectionNumber += 1
                let number = selectionNumber
                try await withCheckedThrowingContinuation { continuation in
                    selections[number] = (continuation, onEnd)
                    emit("picking-window")
                }
                let source = number == selectionNumber ? "window" : "stale-window"
                if number == selectionNumber { endWindow = onEnd }
                return GuestSession.Desktop(hello: hello, start: { send, _ in
                    captured = true
                    emit("\(source)-capture")
                    send(frame)
                }, stop: { emit("\(source)-stopped") }, input: { _ in
                    emit("unexpected-window-input")
                }, release: {}, acknowledge: { _ in emit("barrier") })
            }, onExit: { exit = true; emit("exit") })
        session.start(server: args[2], code: args.count > 5 ? args[5] : nil)
        var postedCode = false
        var postedTechnician = false
        var postedTerminal = false
        let observe = Task {
            while !Task.isCancelled {
                if let code = session.invitationCode, !postedCode { emit(code); postedCode = true }
                if let tech = session.technician, !postedTechnician { emit(tech); postedTechnician = true }
                if !session.running && !exit && !postedTerminal && session.status != "协助已结束" {
                    emit(session.status)
                    postedTerminal = true
                }
                try await Task.sleep(for: .milliseconds(20))
            }
        }
        defer {
            observe.cancel()
            for selection in selections.values { selection.result.resume(throwing: CancellationError()) }
        }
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
                session.chooseWindow(opening: try await ApprovedApplication(at: URL(fileURLWithPath: fixture, isDirectory: true)))
            case "select-window":
                selections.removeValue(forKey: selectionNumber)?.result.resume()
            case "cancel-picker":
                selections.removeValue(forKey: selectionNumber)?.result.resume(throwing: DeskError.invalid("synthetic picker canceled"))
            case "lose-old-window":
                let old = selections[selectionNumber - 1]!
                old.onEnd("synthetic stale source ended")
                try require(session.running)
                emit("stale-source-ignored")
            case "select-old-window":
                selections.removeValue(forKey: selectionNumber - 1)!.result.resume()
            case "check-no-capture":
                try require(!captured)
                emit("no-capture")
            case "lose-window": endWindow?("synthetic selected window lost")
            case "deny": session.decide(view: false)
            case "toggle": session.toggleControl()
            case "revoke-screen":
                screen = false
                session.refreshPermissions()
            case "end": session.finish("协助已结束", exit: true)
            default:
                guard command.hasPrefix("restart ") else { throw DeskError.invalid("Unexpected fixture command") }
                try require(!session.running && !exit && !captured)
                postedCode = false
                postedTechnician = false
                postedTerminal = false
                session.start(server: args[2], code: String(command.dropFirst("restart ".count)))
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

    private struct UnexpectedCapture: Error {}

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
