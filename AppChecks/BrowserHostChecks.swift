import Combine
import Foundation
import CoreGraphics
import CoreVideo
import CoreMedia
import QuietDeskCore

@main
struct BrowserHostChecks {
    @MainActor static func main() async throws {
        let args = CommandLine.arguments
        var settings = BrowserHostConfiguration()
        settings.origin = args[3]
        settings.port = Int(args[4]) ?? 0
        settings.signal = args[5]
        settings.turn = args[6]
        if !settings.turn.isEmpty {
            settings.user = "fixture"
            settings.pass = ProcessInfo.processInfo.environment["RWP59_TURN_PASSWORD"] ?? ""
        }

        let singleFrame = args[7] == "session"
        var rendezvous: BrowserHostRendezvous?
        let executable = URL(fileURLWithPath: args[1])
        let stateDirectory = URL(fileURLWithPath: args[2])
        var accountProcess: AccountKernelProcess?
        if let username = ProcessInfo.processInfo.environment["RWP60_ACCOUNT_USER"],
           let password = ProcessInfo.processInfo.environment["RWP60_ACCOUNT_PASSWORD"] {
            struct ServerReply: Decodable { let needsPin: Bool }
            struct Acceptance: Decodable { let accepted: Bool }
            let server = settings.signal
            let bridge = AccountKernelProcess(executable: executable,
                stateDirectory: stateDirectory.appendingPathComponent("account"), testLoopback: true) {
                .init(storageKey: Data(repeating: 7, count: 32),
                    device: .init(name: "Browser test Mac", platform: "macos", model: "Fixture",
                        appVersion: "0.8.0", osVersion: "14.0", caps: ["host"]), defaultServer: "", foreground: true)
            }
            accountProcess = bridge
            let initial: AccountStateSnapshot = try await bridge.call("account.state", params: AccountStateParameters())
            if initial.phase == .loggedOut {
                var serverParams = ["url": server]
                serverParams["fingerprint"] = ProcessInfo.processInfo.environment["RWP61_ACCOUNT_CERT"]
                let configured: ServerReply = try await bridge.call("account.server.set", params: serverParams)
                guard !configured.needsPin else { throw NSError(domain: "Unexpected fixture TLS fingerprint", code: 1) }
                let _: Acceptance = try await bridge.call("account.login.password", params: ["username": username, "password": password])
            }
            for _ in 0..<120 {
                let snapshot: AccountStateSnapshot = try await bridge.call("account.state", params: AccountStateParameters())
                if snapshot.phase == .loggedIn {
                    let account = BrowserHostAccount(bridge: bridge, snapshot: snapshot)
                    account.configure(&settings)
                    rendezvous = { request in try await account.exchange(request) }
                    break
                }
                try await Task.sleep(for: .milliseconds(100))
            }
            guard rendezvous != nil else { throw NSError(domain: "Synthetic account failed to log in", code: 1) }
        }
        defer {
            if let accountProcess { Task { await accountProcess.stop() } }
        }
        let host = BrowserHostSession()
        host.onClick = { x, y in
            print("click \(x) \(y)")
            fflush(stdout)
        }
        let injector = InputInjector(bounds: CGRect(x: 0, y: 0, width: 321, height: 181), isTrusted: { true },
            postEvent: { event in
                print("event \(event.type.rawValue) \(event.getIntegerValueField(.keyboardEventKeycode)) \(event.location.x) \(event.location.y) \(event.getIntegerValueField(.mouseEventClickState))")
                fflush(stdout)
            }, capsLockState: { false }, pointerLocation: { nil })
        host.onInput = { input in
            do {
                _ = try injector.receiveImmediate(input, validated: true)
            } catch {
                host.stop(error.localizedDescription)
            }
        }
        host.onRelease = {
            injector.releaseAll()
            print("released")
            fflush(stdout)
        }
        var stopped = false
        host.onStop = { stopped = true }
        try host.start(settings, executable: executable, stateDirectory: stateDirectory, rendezvous: rendezvous)
        while host.invitation == nil && host.running { try await Task.sleep(for: .milliseconds(20)) }
        guard let invitation = host.invitation, let pipe = host.writer else {
            throw NSError(domain: host.status, code: 1)
        }
        print("pair \(invitation.code)")
        fflush(stdout)

        let encoder = try BrowserHostVideoEncoder(width: 320, height: 180, output: pipe.frame) { error in
            FileHandle.standardError.write(Data((error + "\n").utf8))
        }
        var pixel: CVPixelBuffer?
        let status = CVPixelBufferCreate(nil, 320, 180, kCVPixelFormatType_32BGRA,
                                         [kCVPixelBufferIOSurfacePropertiesKey: [:]] as CFDictionary, &pixel)
        guard status == kCVReturnSuccess, let pixel else { throw NSError(domain: "pixel buffer", code: Int(status)) }
        CVPixelBufferLockBaseAddress(pixel, [])
        let stride = CVPixelBufferGetBytesPerRow(pixel) / 4
        if let base = CVPixelBufferGetBaseAddress(pixel)?.assumingMemoryBound(to: UInt32.self) {
            for y in 0..<180 {
                for x in 0..<320 { base[y * stride + x] = 0xffff0000 }
            }
        }
        CVPixelBufferUnlockBaseAddress(pixel, [])

        let commands = AsyncStream<String> { continuation in
            DispatchQueue.global(qos: .utility).async {
                while let line = readLine() { continuation.yield(line) }
                continuation.finish()
            }
        }
        func publishFixtureDisplays(selected: String) {
            host.sendDisplayOptions("""
            {"selected":"\(selected)","displays":[{"id":"100","name":"Fixture display 1"},{"id":"200","name":"Fixture display 2"}]}
            """)
        }
        host.onSelectDisplay = { id in
            print("display-selected \(id)")
            fflush(stdout)
            publishFixtureDisplays(selected: id)
        }
        let receivePath = stateDirectory.appendingPathComponent("fixture-received.bin")
        let sendPath = stateDirectory.appendingPathComponent("fixture-offer.bin")
        var fixtureAudioGrant: String?
        let workers = Task {
            for await command in commands {
                switch command {
                case "view":
                    while host.running && !host.connected && !Task.isCancelled {
                        try? await Task.sleep(for: .milliseconds(20))
                    }
                    host.grantView()
                case "control": host.setControl(true)
                case "continuous":
                    if host.controlRequest != nil { host.grantContinuousControl() }
                    print(host.continuous ? "control-approved" : "control-unavailable")
                    fflush(stdout)
                case "revoke": host.setControl(false)
                case "approve-text":
                    while host.running && !host.collaborationReady && !Task.isCancelled {
                        try? await Task.sleep(for: .milliseconds(20))
                    }
                    host.setCollaboration("clipboard", enabled: true)
                    host.setCollaboration("chat", enabled: true)
                    host.sendText("Fixture host chat", feature: "chat")
                case "approve-displays":
                    host.setCollaboration("displays", enabled: true)
                    publishFixtureDisplays(selected: "100")
                case "revoke-displays":
                    host.setCollaboration("displays", enabled: false)
                case "approve-files":
                    host.setCollaboration("files", enabled: true)
                    print("files-browser-save \(host.browserReceivesFiles)")
                    fflush(stdout)
                case "accept-file":
                    host.files.accept(receivePath)
                case "offer-file":
                    try? Data(repeating: 0x6a, count: 40_000).write(to: sendPath)
                    host.files.offer(sendPath)
                case "inspect-file":
                    let bytes = (try? Data(contentsOf: receivePath)) ?? Data()
                    print("file-contents \(FileManager.default.fileExists(atPath: receivePath.path)) \(bytes.count) \(bytes.allSatisfy { $0 == 0x52 })")
                    fflush(stdout)
                case "approve-audio":
                    if host.collaborationFeatures.contains("audio") {
                        let grant = UUID().uuidString
                        fixtureAudioGrant = grant
                        host.setCollaboration("audio", enabled: true, grant: grant)
                    }
                case "revoke-audio":
                    host.setCollaboration("audio", enabled: false)
                case "revoke-text":
                    host.setCollaboration("clipboard", enabled: false)
                    host.setCollaboration("chat", enabled: false)
                case "stop": host.stop()
                default: break
                }
            }
            host.stop()
        }
        defer { workers.cancel() }

        let audioEncoder = try? OpusAudioEncoder()
        let silence = Array(repeating: Float(0), count: RemoteAudioControl.framesPerPacket * RemoteAudioControl.channels * 5)
        var tick: Int64 = 0
        var lastControlRequest: String?
        let fileStatus = host.files.$status.sink { status in
            print("file-status \(status)")
            fflush(stdout)
        }
        defer { fileStatus.cancel() }
        var lastText: [String: String] = [:]
        while !stopped {
            for (feature, value) in host.receivedText where lastText[feature] != value {
                print("text \(feature) \(value)")
                fflush(stdout)
            }
            lastText = host.receivedText
            if host.controlRequest != lastControlRequest {
                lastControlRequest = host.controlRequest
                print(lastControlRequest == nil ? "control-request-cleared" : "control-requested")
                fflush(stdout)
            }
            if host.viewing && (!singleFrame || tick == 0) {
                encoder.encode(pixel, at: CMTime(value: tick, timescale: 10))
                tick += 1
            }
            if let grant = fixtureAudioGrant, let packets = try audioEncoder?.encode(interleavedStereoSamples: silence) {
                for packet in packets { pipe.audio(packet, grant: grant) }
            }
            try await Task.sleep(for: .milliseconds(100))
        }
        print("stopped")
        fflush(stdout)
    }
}
