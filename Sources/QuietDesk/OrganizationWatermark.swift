import Foundation
import CoreGraphics
import CoreText
import CoreVideo
import QuietDeskCore

/// Used on the capture queue before the only video encoder submission.
final class OrganizationWatermark {
    private struct Stamp {
        let pixels: [UInt8]
        let width: Int
        let height: Int
        let left: Int
        let top: Int

        init(frameWidth: Int, frameHeight: Int) throws {
            let label = "ORGANIZATION SESSION"
            let fontSize = min(48, min(CGFloat(frameWidth) / 16, CGFloat(frameHeight) / 14))
            guard fontSize >= 9 else { throw OrganizationWatermark.failure }
            let font = CTFontCreateWithName("Helvetica-Bold" as CFString, fontSize, nil)
            let text = NSAttributedString(string: label, attributes: [
                NSAttributedString.Key(kCTFontAttributeName as String): font,
                NSAttributedString.Key(kCTForegroundColorAttributeName as String): CGColor(gray: 1, alpha: 1)
            ])
            let line = CTLineCreateWithAttributedString(text)
            var ascent: CGFloat = 0
            var descent: CGFloat = 0
            let advance = CTLineGetTypographicBounds(line, &ascent, &descent, nil)
            let pad = max(4, Int(fontSize / 3))
            width = (Int(ceil(advance)) + pad * 2 + 1) & ~1
            height = (Int(ceil(ascent + descent)) + pad * 2 + 1) & ~1
            left = max(2, frameWidth / 32) & ~1
            top = max(2, frameHeight / 32) & ~1
            let stampWidth = width, stampHeight = height
            guard left + width <= frameWidth, top + height <= frameHeight else {
                throw OrganizationWatermark.failure
            }
            var bitmap = [UInt8](repeating: 0, count: width * height)
            let drawn = bitmap.withUnsafeMutableBytes { bytes -> Bool in
                guard let context = CGContext(data: bytes.baseAddress, width: stampWidth, height: stampHeight,
                                              bitsPerComponent: 8, bytesPerRow: stampWidth,
                                              space: CGColorSpaceCreateDeviceGray(), bitmapInfo: CGImageAlphaInfo.none.rawValue)
                else { return false }
                context.textPosition = CGPoint(x: CGFloat(pad), y: descent + CGFloat(pad))
                CTLineDraw(line, context)
                return true
            }
            guard drawn else { throw OrganizationWatermark.failure }
            pixels = bitmap
        }
    }

    private static var failure: DeskError { .invalid("无法为组织会话合成强制水印") }
    private var pool: CVPixelBufferPool?
    private var stamp: Stamp?
    private var format: (Int, Int, OSType)?

    func apply(to original: CVPixelBuffer) throws -> CVPixelBuffer {
        let width = CVPixelBufferGetWidth(original), height = CVPixelBufferGetHeight(original)
        let type = CVPixelBufferGetPixelFormatType(original)
        let planar = type == kCVPixelFormatType_420YpCbCr8BiPlanarVideoRange
        guard planar || type == kCVPixelFormatType_32BGRA else { throw Self.failure }
        if format.map({ $0 != (width, height, type) }) ?? true {
            let nextStamp = try Stamp(frameWidth: width, frameHeight: height)
            var nextPool: CVPixelBufferPool?
            let attributes: [String: Any] = [
                kCVPixelBufferWidthKey as String: width,
                kCVPixelBufferHeightKey as String: height,
                kCVPixelBufferPixelFormatTypeKey as String: type,
                kCVPixelBufferIOSurfacePropertiesKey as String: [:] as [String: Any]
            ]
            guard CVPixelBufferPoolCreate(nil, nil, attributes as CFDictionary, &nextPool) == kCVReturnSuccess else {
                throw Self.failure
            }
            pool = nextPool
            stamp = nextStamp
            format = (width, height, type)
        }
        var result: CVPixelBuffer?
        guard let pool, let stamp,
              CVPixelBufferPoolCreatePixelBuffer(nil, pool, &result) == kCVReturnSuccess,
              let output = result,
              CVPixelBufferLockBaseAddress(original, .readOnly) == kCVReturnSuccess else { throw Self.failure }
        defer { CVPixelBufferUnlockBaseAddress(original, .readOnly) }
        guard CVPixelBufferLockBaseAddress(output, []) == kCVReturnSuccess else { throw Self.failure }
        defer { CVPixelBufferUnlockBaseAddress(output, []) }

        if planar {
            for plane in 0..<2 {
                guard let src = CVPixelBufferGetBaseAddressOfPlane(original, plane),
                      let dst = CVPixelBufferGetBaseAddressOfPlane(output, plane) else { throw Self.failure }
                let srcStride = CVPixelBufferGetBytesPerRowOfPlane(original, plane)
                let dstStride = CVPixelBufferGetBytesPerRowOfPlane(output, plane)
                let bytesPerPixel = plane == 0 ? 1 : 2
                let rowBytes = CVPixelBufferGetWidthOfPlane(original, plane) * bytesPerPixel
                let rows = CVPixelBufferGetHeightOfPlane(original, plane)
                copyRows(src, srcStride, dst, dstStride, rowBytes: rowBytes, rows: rows)
                if plane == 0 {
                    draw(stamp, on: dst, stride: dstStride, planar: true)
                } else {
                    for y in stamp.top / 2..<(stamp.top + stamp.height) / 2 {
                        memset(dst + y * dstStride + stamp.left, 128, stamp.width)
                    }
                }
            }
        } else {
            guard let src = CVPixelBufferGetBaseAddress(original), let dst = CVPixelBufferGetBaseAddress(output) else {
                throw Self.failure
            }
            let stride = CVPixelBufferGetBytesPerRow(output)
            copyRows(src, CVPixelBufferGetBytesPerRow(original), dst, stride, rowBytes: width * 4, rows: height)
            draw(stamp, on: dst, stride: stride, planar: false)
        }
        CVBufferPropagateAttachments(original, output)
        return output
    }

    private func copyRows(_ source: UnsafeRawPointer, _ sourceStride: Int, _ destination: UnsafeMutableRawPointer,
                          _ destinationStride: Int, rowBytes: Int, rows: Int) {
        for row in 0..<rows {
            memcpy(destination + row * destinationStride, source + row * sourceStride, rowBytes)
        }
    }

    private func draw(_ stamp: Stamp, on base: UnsafeMutableRawPointer, stride: Int, planar: Bool) {
        let pixels = base.assumingMemoryBound(to: UInt8.self)
        for y in 0..<stamp.height {
            let row = pixels + (stamp.top + y) * stride
            for x in 0..<stamp.width {
                let value = stamp.pixels[y * stamp.width + x]
                if planar {
                    row[stamp.left + x] = UInt8(16 + Int(value) * 219 / 255)
                } else {
                    let offset = (stamp.left + x) * 4
                    row[offset] = value
                    row[offset + 1] = value
                    row[offset + 2] = value
                    row[offset + 3] = 255
                }
            }
        }
    }
}
