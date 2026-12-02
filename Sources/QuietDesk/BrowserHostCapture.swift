import AppKit
import ScreenCaptureKit
import QuietDeskCore

final class BrowserHostVideoEncoder: @unchecked Sendable {
    static let settings = StreamSettings(longestEdge: 1280, framesPerSecond: 10, megabits: 2)
    private let encoder: VideoEncoder

    init(width: Int, height: Int, output: @escaping (Data) -> Void, onError: @escaping (String) -> Void) throws {
        encoder = try VideoEncoder(width: width, height: height, settings: Self.settings, h264Baseline: true)
        encoder.onOutput = { result in
            switch result {
            case .success(let packet):
                if let frame = Self.annexB(packet) { output(frame) }
            case .failure(let error):
                onError(error.localizedDescription)
            }
        }
    }

    func encode(_ buffer: CVPixelBuffer, at time: CMTime) {
        // Each frame decodes independently even when the helper pipe is busy and drops a frame.
        try? encoder.encode(buffer, time: time, sequence: 1, forceKeyFrame: true)
    }

    private static func annexB(_ packet: VideoPacket) -> Data? {
        guard packet.hasParameterSets else { return nil }
        let prefix: [UInt8] = [0, 0, 0, 1]
        var frame = Data(prefix)
        frame.append(packet.sps)
        frame.append(contentsOf: prefix)
        frame.append(packet.pps)
        var index = packet.avcc.startIndex
        while packet.avcc.distance(from: index, to: packet.avcc.endIndex) >= 4 {
            let next = index + 4
            let count = packet.avcc[index..<next].reduce(0) { ($0 << 8) | Int($1) }
            guard count > 0, count <= packet.avcc.count - next else { return nil }
            frame.append(contentsOf: prefix)
            frame.append(packet.avcc[next..<(next + count)])
            index = next + count
        }
        guard index == packet.avcc.endIndex else { return nil }
        return frame
    }
}

@MainActor
final class BrowserHostCapture {
    private final class Output: NSObject, SCStreamOutput, SCStreamDelegate, @unchecked Sendable {
        let encoder: BrowserHostVideoEncoder
        let onError: (String) -> Void

        init(encoder: BrowserHostVideoEncoder, onError: @escaping (String) -> Void) {
            self.encoder = encoder
            self.onError = onError
        }

        func stream(_ stream: SCStream, didOutputSampleBuffer sampleBuffer: CMSampleBuffer, of type: SCStreamOutputType) {
            guard let buffer = sampleBuffer.imageBuffer else { return }
            encoder.encode(buffer, at: sampleBuffer.presentationTimeStamp)
        }

        func stream(_ stream: SCStream, didStopWithError error: Error) {
            onError(error.localizedDescription)
        }
    }

    private final class AudioOutput: NSObject, SCStreamOutput, @unchecked Sendable {
        let sender: HostAudioSender

        init(sender: HostAudioSender) { self.sender = sender }

        func stream(_ stream: SCStream, didOutputSampleBuffer sampleBuffer: CMSampleBuffer, of type: SCStreamOutputType) {
            sender.enqueue(sampleBuffer)
        }
    }

    private let width: Int
    private let height: Int
    private var audio: AudioOutput?
    private let stream: SCStream
    private let output: Output
    private let lifecycle: CaptureLifecycle
    let displayID: CGDirectDisplayID

    init(content: SCShareableContent, display: SCDisplay, pipe: BrowserHostPipe,
         onError: @escaping (String) -> Void) throws {
        displayID = display.displayID
        let reduction = min(1, 640.0 / Double(max(display.width, display.height)))
        width = max(2, Int(Double(display.width) * reduction) / 2 * 2)
        height = max(2, Int(Double(display.height) * reduction) / 2 * 2)
        let ownApps = content.applications.filter { $0.processID == ProcessInfo.processInfo.processIdentifier }
        let filter = SCContentFilter(display: display, excludingApplications: ownApps, exceptingWindows: [])
        let encoder = try BrowserHostVideoEncoder(width: width, height: height, output: pipe.frame, onError: onError)
        output = Output(encoder: encoder, onError: onError)
        stream = SCStream(filter: filter, configuration: ScreenStreamer.configuration(
            width: width, height: height, settings: BrowserHostVideoEncoder.settings), delegate: output)
        lifecycle = CaptureLifecycle(stream: stream)
        try stream.addStreamOutput(output, type: .screen, sampleHandlerQueue: DispatchQueue(label: "quietdesk.browser-host.capture"))
    }

    func start() async throws { try await lifecycle.start() }
    func stop() async {
        audio?.sender.stop()
        await lifecycle.stop()
    }

    func enableAudio(pipe: BrowserHostPipe, grant: String) async throws {
        let sender = try HostAudioSender(epoch: 1) { packet in pipe.audio(packet.opusPayload, grant: grant) }
        let output = AudioOutput(sender: sender)
        try stream.addStreamOutput(output, type: .audio,
            sampleHandlerQueue: DispatchQueue(label: "quietdesk.browser-host.audio"))
        do {
            try await stream.updateConfiguration(ScreenStreamer.configuration(
                width: width, height: height, settings: BrowserHostVideoEncoder.settings, capturesAudio: true))
            try Task.checkCancellation()
            audio = output
        } catch {
            sender.stop()
            try? stream.removeStreamOutput(output, type: .audio)
            throw error
        }
    }

    func disableAudio() async throws {
        guard let previous = audio else { return }
        audio = nil
        previous.sender.stop()
        try stream.removeStreamOutput(previous, type: .audio)
        try await stream.updateConfiguration(ScreenStreamer.configuration(
            width: width, height: height, settings: BrowserHostVideoEncoder.settings))
    }
}
