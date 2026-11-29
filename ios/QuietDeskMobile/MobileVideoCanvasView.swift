import AVFoundation
import CoreMedia
import CoreVideo
import Foundation
import QuietDeskCore
#if os(iOS)
import SwiftUI
import UIKit
#endif

/// Coalesces decoded `CVPixelBuffer` frames so UI stalls never delay media decode acknowledgements
/// and the display layer always renders the freshest picture.
public final class LatestMobileFrameMailbox: @unchecked Sendable {
    private let lock = NSLock()
    private var formatCache: (width: Int, height: Int, pixelFormat: OSType, format: CMVideoFormatDescription)?
    private var latestSample: CMSampleBuffer?
    private var latestDimensions: (width: Int, height: Int) = (0, 0)
    private var generation: UInt64 = 0

    public init() {}

    @discardableResult
    public func offer(_ pixelBuffer: CVPixelBuffer) -> Bool {
        let width = CVPixelBufferGetWidth(pixelBuffer)
        let height = CVPixelBufferGetHeight(pixelBuffer)
        let pixelFormat = CVPixelBufferGetPixelFormatType(pixelBuffer)

        return lock.withLock {
            let description: CMVideoFormatDescription
            if let cached = formatCache,
               cached.width == width, cached.height == height, cached.pixelFormat == pixelFormat {
                description = cached.format
            } else {
                var created: CMVideoFormatDescription?
                guard CMVideoFormatDescriptionCreateForImageBuffer(
                    allocator: kCFAllocatorDefault,
                    imageBuffer: pixelBuffer,
                    formatDescriptionOut: &created
                ) == noErr, let created else {
                    return false
                }
                formatCache = (width, height, pixelFormat, created)
                description = created
            }

            var timing = CMSampleTimingInfo(
                duration: .invalid,
                presentationTimeStamp: CMClockGetTime(CMClockGetHostTimeClock()),
                decodeTimeStamp: .invalid
            )
            var sample: CMSampleBuffer?
            guard CMSampleBufferCreateForImageBuffer(
                allocator: kCFAllocatorDefault,
                imageBuffer: pixelBuffer,
                dataReady: true,
                makeDataReadyCallback: nil,
                refcon: nil,
                formatDescription: description,
                sampleTiming: &timing,
                sampleBufferOut: &sample
            ) == noErr, let sample else {
                return false
            }
            if let attachments = CMSampleBufferGetSampleAttachmentsArray(sample, createIfNecessary: true),
               CFArrayGetCount(attachments) > 0 {
                let dict = unsafeBitCast(CFArrayGetValueAtIndex(attachments, 0), to: CFMutableDictionary.self)
                CFDictionarySetValue(
                    dict,
                    Unmanaged.passUnretained(kCMSampleAttachmentKey_DisplayImmediately).toOpaque(),
                    Unmanaged.passUnretained(kCFBooleanTrue).toOpaque()
                )
            }
            latestSample = sample
            latestDimensions = (width, height)
            generation &+= 1
            return true
        }
    }

    public func takeLatest() -> (sample: CMSampleBuffer, width: Int, height: Int, generation: UInt64)? {
        lock.withLock {
            guard let sample = latestSample else { return nil }
            latestSample = nil
            return (sample, latestDimensions.width, latestDimensions.height, generation)
        }
    }

    public func clear() {
        lock.withLock {
            latestSample = nil
            formatCache = nil
        }
    }
}

#if os(iOS)
final class MobileSampleBufferUIView: UIView {
    override class var layerClass: AnyClass { AVSampleBufferDisplayLayer.self }

    var sampleLayer: AVSampleBufferDisplayLayer { layer as! AVSampleBufferDisplayLayer }
    private var displayLink: CADisplayLink?
    private weak var mailbox: LatestMobileFrameMailbox?

    override init(frame: CGRect) {
        super.init(frame: frame)
        backgroundColor = .black
        sampleLayer.videoGravity = .resizeAspect
        sampleLayer.backgroundColor = UIColor.black.cgColor
    }

    required init?(coder: NSCoder) {
        fatalError("init(coder:) has not been implemented")
    }

    func attach(mailbox: LatestMobileFrameMailbox) {
        self.mailbox = mailbox
        guard displayLink == nil else { return }
        let link = CADisplayLink(target: self, selector: #selector(stepDisplayLink))
        link.preferredFrameRateRange = CAFrameRateRange(minimum: 30, maximum: 120, preferred: 120)
        link.add(to: .main, forMode: .common)
        displayLink = link
    }

    func detach() {
        displayLink?.invalidate()
        displayLink = nil
        if #available(iOS 18.0, *) {
            sampleLayer.sampleBufferRenderer.flush(removingDisplayedImage: true, completionHandler: nil)
        } else {
            sampleLayer.flushAndRemoveImage()
        }
    }

    @objc private func stepDisplayLink() {
        guard let mailbox, let item = mailbox.takeLatest() else { return }
        if #available(iOS 18.0, *) {
            let renderer = sampleLayer.sampleBufferRenderer
            if renderer.status == .failed {
                renderer.flush()
            }
            if renderer.isReadyForMoreMediaData {
                renderer.enqueue(item.sample)
            }
        } else {
            if sampleLayer.status == .failed {
                sampleLayer.flush()
            }
            if sampleLayer.isReadyForMoreMediaData {
                sampleLayer.enqueue(item.sample)
            }
        }
    }

    deinit {
        displayLink?.invalidate()
    }
}

struct MobileVideoCanvasRepresentable: UIViewRepresentable {
    let mailbox: LatestMobileFrameMailbox

    func makeUIView(context: Context) -> MobileSampleBufferUIView {
        let view = MobileSampleBufferUIView()
        view.attach(mailbox: mailbox)
        return view
    }

    func updateUIView(_ uiView: MobileSampleBufferUIView, context: Context) {
        uiView.attach(mailbox: mailbox)
    }

    static func dismantleUIView(_ uiView: MobileSampleBufferUIView, coordinator: ()) {
        uiView.detach()
    }
}
#endif
