import AppKit
import AVFoundation
import VideoToolbox
@testable import QuietDeskCore

@main
private struct OrganizationWatermarkChecks {
    private static let width = 640
    private static let height = 360

    private static func require(_ value: @autoclosure () -> Bool, _ message: String) throws {
        guard value() else { throw DeskError.invalid(message) }
    }

    private static func buffer(_ format: OSType) throws -> CVPixelBuffer {
        let attributes = [kCVPixelBufferIOSurfacePropertiesKey: [:]] as CFDictionary
        var target: CVPixelBuffer?
        guard CVPixelBufferCreate(nil, width, height, format, attributes, &target) == kCVReturnSuccess,
              let target else { throw DeskError.invalid("Cannot create synthetic frame") }
        CVPixelBufferLockBaseAddress(target, [])
        if CVPixelBufferIsPlanar(target) {
            for plane in 0..<2 {
                memset(CVPixelBufferGetBaseAddressOfPlane(target, plane), plane == 0 ? 82 : 128,
                       CVPixelBufferGetBytesPerRowOfPlane(target, plane) * CVPixelBufferGetHeightOfPlane(target, plane))
            }
        } else {
            memset(CVPixelBufferGetBaseAddress(target), 82, CVPixelBufferGetBytesPerRow(target) * height)
        }
        CVPixelBufferUnlockBaseAddress(target, [])
        return target
    }

    private static func image(_ frame: CVPixelBuffer) throws -> CGImage {
        var image: CGImage?
        guard VTCreateCGImageFromCVPixelBuffer(frame, options: nil, imageOut: &image) == noErr,
              let image else { throw DeskError.invalid("Cannot render synthetic frame") }
        return image
    }

    private static func hasWatermark(_ image: CGImage) -> Bool {
        let bitmap = NSBitmapImageRep(cgImage: image)
        // Search for the white text and dark background near the upper-left edge.
        // CoreVideo-to-CGImage row origin can differ across pixel formats.
        return [10..<85, (height - 85)..<(height - 10)].contains { rows in
            var light = 0, dark = 0
            for y in rows {
                for x in 20..<min(580, bitmap.pixelsWide) {
                    guard let color = bitmap.colorAt(x: x, y: y)?.usingColorSpace(.deviceRGB) else { continue }
                    if color.redComponent > 0.85 { light += 1 }
                    if color.redComponent < 0.12 { dark += 1 }
                }
            }
            return light > 200 && dark > 200
        }
    }

    @MainActor
    static func main() async throws {
        let compositor = OrganizationWatermark()
        let bgra = try buffer(kCVPixelFormatType_32BGRA)
        let bgraFrame = try compositor.apply(to: bgra)
        let bgraImage = try image(bgraFrame)
        try require(hasWatermark(bgraImage), "BGRA frame is missing the watermark")
        let plain = try buffer(kCVPixelFormatType_420YpCbCr8BiPlanarVideoRange)
        let marked = try compositor.apply(to: plain)
        let originalImage = try image(plain)
        try require(!hasWatermark(originalImage), "Unmarked capture was modified")

        let encoder = try VideoEncoder(width: width, height: height, settings: .init(framesPerSecond: 15), codec: .h264)
        defer { encoder.stop() }
        let packet: VideoPacket = try await CallbackOperation.run { complete in
            encoder.onOutput = complete
            encoder.onDropped = { _ in complete(.failure(DeskError.invalid("Synthetic frame was dropped"))) }
            do {
                try encoder.encode(marked, time: CMTime(value: 1, timescale: 15), sequence: 1, forceKeyFrame: true)
            } catch { complete(.failure(error)) }
        }
        let wirePacket = try VideoPacket.decode(packet.encode())
        let decoder = VideoDecoder()
        defer { decoder.stop() }
        let decoded: CVPixelBuffer = try await CallbackOperation.run { decoder.decode(wirePacket, completion: $0) }
        let displayed = try image(decoded)
        try require(hasWatermark(displayed), "Decoded viewer frame is missing the watermark")
        guard let png = RemoteFrameSnapshot(frame: decoded).pngData(),
              let screenshot = NSBitmapImageRep(data: png)?.cgImage else { throw DeskError.invalid("Cannot read screenshot PNG") }
        try require(hasWatermark(screenshot), "Screenshot PNG lost the watermark")

        let directory = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString, isDirectory: true)
        defer { try? FileManager.default.removeItem(at: directory) }
        let movie = try SessionMovie(directory: directory, packet: wirePacket, at: 0)
        let appended = try movie.append(wirePacket, frameID: 1, at: 0)
        try require(appended == .written, "Synthetic packet was skipped by the movie writer")
        guard let file = try await movie.finish() else { throw DeskError.invalid("Movie was not written") }
        let asset = AVURLAsset(url: file)
        let reader = try AVAssetReader(asset: asset)
        guard let track = try await asset.loadTracks(withMediaType: .video).first else {
            throw DeskError.invalid("Movie contains no video track")
        }
        let output = AVAssetReaderTrackOutput(track: track, outputSettings: [
            kCVPixelBufferPixelFormatTypeKey as String: kCVPixelFormatType_32BGRA
        ])
        reader.add(output)
        guard reader.startReading(), let sample = output.copyNextSampleBuffer(),
              let frame = CMSampleBufferGetImageBuffer(sample) else { throw DeskError.invalid("Cannot read recorded frame") }
        let recorded = try image(frame)
        try require(hasWatermark(recorded), "Recorded movie lost the watermark")
        print("PASS synthetic BGRA, decoded H.264, screenshot PNG and recorded MOV contain the organization watermark")
    }
}
