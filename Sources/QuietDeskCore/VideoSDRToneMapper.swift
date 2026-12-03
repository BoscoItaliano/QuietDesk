import CoreImage
import CoreImage.CIFilterBuiltins
import CoreMedia
import CoreVideo

/// Maps decoded PQ frames for a display whose current headroom is limited to SDR.
public final class VideoSDRToneMapper {
    private lazy var context = CIContext(options: [.cacheIntermediates: false])
    private let colorSpace = CGColorSpace(name: CGColorSpace.sRGB)!
    private var pool: CVPixelBufferPool?
    private var size: CGSize = .zero

    public init() {}

    func image(for source: CVPixelBuffer) -> CVPixelBuffer? {
        let width = CVPixelBufferGetWidth(source)
        let height = CVPixelBufferGetHeight(source)
        let dimensions = CGSize(width: width, height: height)
        if pool == nil || size != dimensions {
            pool = nil
            guard CVPixelBufferPoolCreate(nil, nil, [
                kCVPixelBufferWidthKey: width, kCVPixelBufferHeightKey: height,
                kCVPixelBufferPixelFormatTypeKey: kCVPixelFormatType_32BGRA,
                kCVPixelBufferIOSurfacePropertiesKey: [:]
            ] as CFDictionary, &pool) == kCVReturnSuccess else { return nil }
            size = dimensions
        }
        var buffer: CVPixelBuffer?
        guard let pool, CVPixelBufferPoolCreatePixelBuffer(nil, pool, &buffer) == kCVReturnSuccess,
              let buffer else { return nil }
        let image: CIImage
        if #available(macOS 15, iOS 18, *) {
            let toneMap = CIFilter.toneMapHeadroom()
            toneMap.inputImage = CIImage(cvPixelBuffer: source)
            // PQ can describe up to 10,000 nits. Reserve a shoulder for the full encoded range.
            toneMap.sourceHeadroom = 100
            toneMap.targetHeadroom = 1
            guard let mapped = toneMap.outputImage else { return nil }
            image = mapped
        } else {
            image = CIImage(cvPixelBuffer: source, options: [.toneMapHDRtoSDR: true])
        }
        context.render(image, to: buffer, bounds: image.extent, colorSpace: colorSpace)
        CVBufferSetAttachment(buffer, kCVImageBufferCGColorSpaceKey, colorSpace, .shouldPropagate)
        CVBufferSetAttachment(buffer, kCVImageBufferColorPrimariesKey, kCVImageBufferColorPrimaries_ITU_R_709_2, .shouldPropagate)
        CVBufferSetAttachment(buffer, kCVImageBufferTransferFunctionKey, kCVImageBufferTransferFunction_sRGB, .shouldPropagate)
        return buffer
    }

    public func sample(for source: CMSampleBuffer) -> CMSampleBuffer? {
        guard let input = CMSampleBufferGetImageBuffer(source), let output = image(for: input) else { return nil }
        var description: CMVideoFormatDescription?
        guard CMVideoFormatDescriptionCreateForImageBuffer(allocator: nil, imageBuffer: output,
            formatDescriptionOut: &description) == noErr, let description else { return nil }
        var timing = CMSampleTimingInfo(duration: CMSampleBufferGetDuration(source),
            presentationTimeStamp: CMSampleBufferGetPresentationTimeStamp(source),
            decodeTimeStamp: .invalid)
        var sample: CMSampleBuffer?
        guard CMSampleBufferCreateReadyWithImageBuffer(allocator: nil, imageBuffer: output,
            formatDescription: description, sampleTiming: &timing, sampleBufferOut: &sample) == noErr,
            let sample, let attachments = CMSampleBufferGetSampleAttachmentsArray(sample, createIfNecessary: true)
        else { return nil }
        let dictionary = unsafeBitCast(CFArrayGetValueAtIndex(attachments, 0), to: CFMutableDictionary.self)
        CFDictionarySetValue(dictionary,
            Unmanaged.passUnretained(kCMSampleAttachmentKey_DisplayImmediately).toOpaque(),
            Unmanaged.passUnretained(kCFBooleanTrue).toOpaque())
        return sample
    }
}
