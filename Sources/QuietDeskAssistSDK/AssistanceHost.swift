#if os(macOS)
import Darwin
import Foundation

/// Presents the separately installed QuietDesk Assist app and observes one local assistance instance.
public actor AssistanceHost {
    public static let contractVersion = 1

    public enum State: String, Sendable {
        case ready, starting, waiting, confirmation, approved, connected
        case denied, revoked, expired, ended, closed, unknown
    }

    public enum LaunchError: Error {
        case missingApplication
        case incompatibleApplication
    }

    private let input: FileHandle
    private let output: FileHandle
    private let process: Process
    private var closed = false

    public init(application: URL) throws {
        guard let bundle = Bundle(url: application), let executable = bundle.executableURL else {
            throw LaunchError.missingApplication
        }
        // A legacy application must not be launched in an unrecognized host mode.
        guard bundle.object(forInfoDictionaryKey: "QuietDeskHostSDKVersion") as? Int == Self.contractVersion else {
            throw LaunchError.incompatibleApplication
        }

        let stdin = Pipe()
        let stdout = Pipe()
        let process = Process()
        process.executableURL = executable
        process.arguments = ["--host-sdk-v1"]
        process.standardInput = stdin
        process.standardOutput = stdout
        try process.run()
        input = stdin.fileHandleForWriting
        output = stdout.fileHandleForReading
        self.process = process
    }

    deinit {
        try? input.close()
        try? output.close()
    }

    /// Brings the user-visible start or approval panel to the foreground.
    @discardableResult
    public func present() -> State { exchange(80) }

    /// Reads the current invitation state without returning invitation or session credentials.
    public func status() -> State { exchange(83) }

    /// Stops local sharing before returning. A disconnected app reports closed.
    @discardableResult
    public func end() -> State {
        let state = exchange(69)
        closePipes()
        return state
    }

    private func exchange(_ command: UInt8) -> State {
        guard !closed, process.isRunning else { return .closed }
        do {
            // Avoid SIGPIPE if the standalone panel closes between the liveness check and write.
            guard fcntl(input.fileDescriptor, F_SETNOSIGPIPE, 1) != -1 else {
                closePipes()
                return .closed
            }
            try input.write(contentsOf: Data([command]))
            var reply = Data()
            let clock = ContinuousClock()
            let deadline = clock.now + .seconds(4)
            while reply.count < 64, clock.now < deadline {
                var ready = pollfd(fd: output.fileDescriptor, events: Int16(POLLIN), revents: 0)
                if poll(&ready, 1, 100) == 0 { continue }
                guard ready.revents & Int16(POLLIN) != 0,
                      let byte = try output.read(upToCount: 1)?.first else { break }
                if byte == 10 {
                    let value = try JSONDecoder().decode(String.self, from: reply)
                    return State(rawValue: value) ?? .unknown
                }
                reply.append(byte)
            }
        } catch {}
        closePipes()
        return .closed
    }

    private func closePipes() {
        closed = true
        try? input.close()
        try? output.close()
    }
}
#endif
