import AppKit
import VideoToolbox

/// A decoded remote frame handed to a background queue for PNG encoding; the buffer is never written again.
struct RemoteFrameSnapshot: @unchecked Sendable {
    let frame: CVPixelBuffer
    var width: Int { CVPixelBufferGetWidth(frame) }
    var height: Int { CVPixelBufferGetHeight(frame) }

    func image() -> CGImage? {
        var image: CGImage?
        guard VTCreateCGImageFromCVPixelBuffer(frame, options: nil, imageOut: &image) == noErr, let image else { return nil }
        return image
    }

    func previewImage(maxEdge: Int = 640) -> CGImage? {
        guard let image = image() else { return nil }
        let scale = min(1, CGFloat(maxEdge) / CGFloat(max(width, height)))
        if scale == 1 { return image }
        let w = max(1, Int(CGFloat(width) * scale)), h = max(1, Int(CGFloat(height) * scale))
        guard let context = CGContext(data: nil, width: w, height: h, bitsPerComponent: 8, bytesPerRow: 0,
                                      space: CGColorSpace(name: CGColorSpace.sRGB) ?? CGColorSpaceCreateDeviceRGB(),
                                      bitmapInfo: CGImageAlphaInfo.noneSkipLast.rawValue) else { return nil }
        context.interpolationQuality = .medium
        context.draw(image, in: CGRect(x: 0, y: 0, width: w, height: h))
        return context.makeImage()
    }

    func pngData() -> Data? {
        guard let image = image() else { return nil }
        return NSBitmapImageRep(cgImage: image).representation(using: .png, properties: [:])
    }
}
