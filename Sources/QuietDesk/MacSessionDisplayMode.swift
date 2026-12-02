import AppKit
import QuietDeskCore

@MainActor
final class MacSessionDisplayMode {
    struct Output: Equatable {
        let id: CGDirectDisplayID
        let vendor: UInt32
        let model: UInt32
        let serial: UInt32
        let origin: CGPoint
        let rotation: Double
        let active: Bool
        let mirrored: Bool
        var mode: SessionDisplayMode?
    }

    struct Proposal {
        let original: [Output]
        let target: [Output]
        let display: CGDirectDisplayID
        let mode: SessionDisplayMode

        var label: String {
            let refresh = mode.refreshMilliHz.map { " · " + (Double($0) / 1000).formatted() + " Hz" } ?? " · 刷新率未知"
            let dpi = mode.isHiDPI ? " · HiDPI（\(mode.width)×\(mode.height) 点）" : ""
            return "\(mode.pixelWidth)×\(mode.pixelHeight) 像素" + dpi + refresh
        }
    }

    static let duration: TimeInterval = 30 * 60
    private var lease = SessionDisplayLease<[Output]>()
    private var display: CGDirectDisplayID?
    var owner: UUID? { lease.owner }
    var deadline: TimeInterval? { lease.deadline }

    static func current() -> [Output]? {
        var count: UInt32 = 0
        guard CGGetOnlineDisplayList(0, nil, &count) == .success else { return nil }
        if count == 0 { return [] }
        var ids = [CGDirectDisplayID](repeating: 0, count: Int(count))
        guard CGGetOnlineDisplayList(count, &ids, &count) == .success else { return nil }
        return ids.prefix(Int(count)).sorted().map { id in
            Output(id: id, vendor: CGDisplayVendorNumber(id), model: CGDisplayModelNumber(id),
                   serial: CGDisplaySerialNumber(id), origin: CGDisplayBounds(id).origin,
                   rotation: CGDisplayRotation(id), active: CGDisplayIsActive(id) != 0,
                   mirrored: CGDisplayIsInMirrorSet(id) != 0, mode: CGDisplayCopyDisplayMode(id).map(describe))
        }
    }

    static func propose(display: CGDirectDisplayID, width: Int, height: Int, fps: Int) -> Proposal? {
        guard let original = current(), let index = original.firstIndex(where: { $0.id == display }),
              original[index].active, !original[index].mirrored, let mode = original[index].mode else { return nil }
        let supported = available(display).map(describe)
        guard let match = SessionDisplayMode.match(supported, current: mode, edge: max(width, height), fps: fps,
                                                   fixedLayout: original.count > 1) else { return nil }
        var target = original
        target[index].mode = match
        return Proposal(original: original, target: target, display: display, mode: match)
    }

    func apply(_ proposal: Proposal, owner: UUID, now: TimeInterval) -> SessionDisplayLease<[Output]>.Outcome {
        let result = lease.apply(owner: owner, original: proposal.original, target: proposal.target,
                                 deadline: now + Self.duration, read: Self.current) {
            Self.write($0, display: proposal.display)
        }
        if lease.owner == owner { display = proposal.display }
        return result
    }

    func observe() {
        lease.observe(Self.current())
        if owner == nil { display = nil }
    }

    func release(_ owner: UUID) -> SessionDisplayLease<[Output]>.Outcome {
        guard let display else { return .unchanged }
        let result = lease.release(owner: owner, read: Self.current) { Self.write($0, display: display) }
        if lease.owner == nil { self.display = nil }
        return result
    }

    private static func available(_ id: CGDirectDisplayID) -> [CGDisplayMode] {
        let options = [kCGDisplayShowDuplicateLowResolutionModes as String: true] as CFDictionary
        return (CGDisplayCopyAllDisplayModes(id, options) as? [CGDisplayMode] ?? [])
            .filter { $0.isUsableForDesktopGUI() && $0.width > 0 && $0.height > 0 }
    }

    private static func describe(_ mode: CGDisplayMode) -> SessionDisplayMode {
        SessionDisplayMode(id: mode.ioDisplayModeID, width: mode.width, height: mode.height,
                           pixelWidth: mode.pixelWidth, pixelHeight: mode.pixelHeight,
                           refreshMilliHz: mode.refreshRate > 0 ? Int(exactly: (mode.refreshRate * 1000).rounded()) : nil)
    }

    private static func write(_ state: [Output], display: CGDirectDisplayID) -> Bool {
        guard let target = state.first(where: { $0.id == display })?.mode,
              let mode = available(display).first(where: { describe($0) == target }) else { return false }
        var config: CGDisplayConfigRef?
        guard CGBeginDisplayConfiguration(&config) == .success, let config else { return false }
        guard CGConfigureDisplayWithDisplayMode(config, display, mode, nil) == .success else {
            CGCancelDisplayConfiguration(config)
            return false
        }
        return CGCompleteDisplayConfiguration(config, .forAppOnly) == .success
    }
}
