import Foundation
import CoreVideo
import CoreMedia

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
        let host = BrowserHostSession()
        host.onClick = { x, y in
            print("click \(x) \(y)")
            fflush(stdout)
        }
        var stopped = false
        host.onStop = { stopped = true }
        try host.start(settings, executable: URL(fileURLWithPath: args[1]),
                       stateDirectory: URL(fileURLWithPath: args[2]))
        while host.invitation == nil && host.running { try await Task.sleep(for: .milliseconds(20)) }
        guard let invitation = host.invitation, let pipe = host.writer else {
            throw NSError(domain: host.status, code: 1)
        }
        print("pair \(invitation.code)")
        fflush(stdout)

        let encoder = try BrowserHostVideoEncoder(width: 320, height: 180, output: pipe.frame) { _ in }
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
        let workers = Task {
            for await command in commands {
                switch command {
                case "view": host.grantView()
                case "control": host.setControl(true)
                case "revoke": host.setControl(false)
                case "stop": host.stop()
                default: break
                }
            }
            host.stop()
        }
        defer { workers.cancel() }

        var tick: Int64 = 0
        while !stopped {
            if host.viewing && (!singleFrame || tick == 0) {
                encoder.encode(pixel, at: CMTime(value: tick, timescale: 10))
                tick += 1
            }
            try await Task.sleep(for: .milliseconds(100))
        }
        print("stopped")
        fflush(stdout)
    }
}
