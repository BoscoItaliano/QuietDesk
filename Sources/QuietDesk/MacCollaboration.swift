import AppKit
import QuietDeskCore
import SwiftUI

@MainActor
final class MacCollaboration: ObservableObject {
    @Published private(set) var annotationAvailable = false
    @Published private(set) var drawable = false
    @Published private(set) var localLayer: [[CollaborationPoint]] = []
    @Published private(set) var remoteLayer: [[CollaborationPoint]] = []
    @Published var annotationConsent = false {
        didSet {
            guard annotationConsent != oldValue else { return }
            if !annotationConsent { clear() }
            consentChanged?()
            configure()
        }
    }

    var consentChanged: (() -> Void)?
    var layersChanged: (() -> Void)?
    private var send: ((Message) -> Void)?
    private weak var extensions: AppleSessionExtensions?
    private var access: CollaborationAccess?
    private var receiver: CollaborationReceiver?
    private var snapshot: SessionPermissionSnapshot?
    private var canvas: UInt32 = 0
    private var sequence: UInt64 = 0
    private var pointCount = 0
    private var lastBatch: TimeInterval?
    private(set) var declaration: VideoStreamState?
    private var generation: UInt32 = 0
    private var lastHostStream: MediaStreamID?

    func register(in extensions: AppleSessionExtensions, send: @escaping (Message) -> Void) {
        self.extensions = extensions
        self.send = send
        if #available(macOS 14.4, *) {
            extensions.register(.annotationUpdate, requiring: .annotation, consent: {
                .init(hostAllows: true, viewerAllows: true)
            }, onEnd: { [weak self] in self?.end() }) { [weak self] in
                try self?.receive($0)
            }
        }
    }

    func negotiated() {
        guard access == nil, let capabilities = extensions?.capabilities,
              capabilities.negotiated.contains(.sessionPermissions) else { return }
        let access = CollaborationAccess(capabilities)
        self.access = access
        receiver = CollaborationReceiver(access: access)
        annotationAvailable = access.requiredPermission(for: .annotationUpdate, sending: true) != nil
        if annotationAvailable, let generation = declaration?.canvasGeneration { setCanvas(generation) }
        configure()
    }

    func updateSnapshot(_ snapshot: SessionPermissionSnapshot?) {
        self.snapshot = snapshot
        configure()
    }

    func bindHost(_ state: VideoStreamState, stream: MediaStreamID) -> VideoStreamState? {
        if lastHostStream == stream { return declaration }
        guard generation < .max else { return nil }
        lastHostStream = stream
        generation += 1
        let bound = VideoStreamState(settings: state.settings, width: state.width, height: state.height,
                                     canvasGeneration: generation, canvasBinding: .init(stream))
        declaration = bound
        if annotationAvailable { setCanvas(generation) }
        return bound
    }

    func invalidateHostBinding() {
        declaration = nil
        setCanvas(0)
    }

    func setCanvas(_ canvas: UInt32) {
        guard canvas != self.canvas else { return }
        self.canvas = canvas
        clearLocal()
        configure()
    }

    @discardableResult
    func draw(_ points: [CollaborationPoint]) -> Bool {
        guard drawable, let snapshot, !points.isEmpty, pointCount + points.count <= 4096 else { return false }
        let now = SessionClock.uptime
        guard lastBatch.map({ now - $0 >= 0.017 }) ?? true,
              sendAnnotation(.points, points, revision: snapshot.revision) else { return false }
        lastBatch = now
        pointCount += points.count
        localLayer.append(points)
        layersChanged?()
        return true
    }

    func clear() {
        if drawable, let snapshot { _ = sendAnnotation(.clear, [], revision: snapshot.revision) }
        clearLocal()
    }

    private func clearLocal() {
        guard pointCount > 0 else { return }
        pointCount = 0
        localLayer.removeAll()
        layersChanged?()
    }

    private func sendAnnotation(_ action: CollaborationUpdate.Action, _ points: [CollaborationPoint],
                                revision: UInt64) -> Bool {
        guard sequence < .max else { return false }
        sequence += 1
        let update = CollaborationUpdate(revision: revision, sequence: sequence, canvas: canvas, action: action, points: points)
        guard let message = try? CollaborationPacket.surface(.annotation, update).message() else { return false }
        send?(message)
        return send != nil
    }

    private func configure() {
        let grants: SessionPermission = annotationConsent ? [.view, .annotate] : [.view]
        let allowed = canvas != 0 && annotationAvailable && annotationConsent
            && snapshot?.permissions.contains([.view, .annotate]) == true
        if drawable != allowed { drawable = allowed }
        if !allowed { clearLocal() }
        let effects = receiver?.configure(snapshot: snapshot, local: grants, canvas: canvas) ?? []
        apply(effects)
    }

    private func receive(_ message: Message) throws {
        let effects = try receiver?.receive(message, now: UInt64(SessionClock.uptime * 1000)) ?? []
        apply(effects)
    }

    private func apply(_ effects: [CollaborationEffect]) {
        for effect in effects {
            switch effect {
            case .draw(let points): remoteLayer.append(points)
            case .clear: remoteLayer.removeAll()
            default: continue
            }
            layersChanged?()
        }
    }

    private func end() {
        updateSnapshot(nil)
        invalidateHostBinding()
        send = nil
        receiver = nil
        annotationAvailable = false
    }
}

func annotationPath(_ batches: [[CollaborationPoint]], in bounds: CGRect, flipped: Bool) -> CGPath {
    let path = CGMutablePath()
    for batch in batches {
        let points = batch.map {
            CGPoint(x: bounds.minX + bounds.width * CGFloat($0.x) / 10000,
                    y: bounds.minY + bounds.height * (flipped ? CGFloat($0.y) : CGFloat(10000 - $0.y)) / 10000)
        }
        guard let first = points.first else { continue }
        path.move(to: first)
        if points.count == 1 {
            path.addLine(to: CGPoint(x: first.x + 0.25, y: first.y))
        } else {
            for point in points.dropFirst() { path.addLine(to: point) }
        }
    }
    return path
}

struct MacAnnotationControls: View {
    @ObservedObject var collaboration: MacCollaboration
    var host = false
    var drawingChanged: ((Bool) -> Void)?
    @State private var drawing = false
    @State private var previous: CollaborationPoint?

    var body: some View {
        if collaboration.annotationAvailable {
            Toggle("同意本次会话标注", isOn: $collaboration.annotationConsent)
            if collaboration.drawable {
                if host {
                    Canvas { context, size in
                        let bounds = CGRect(origin: .zero, size: size)
                        context.stroke(Path(annotationPath(collaboration.localLayer, in: bounds, flipped: true)),
                                       with: .color(.cyan), style: StrokeStyle(lineWidth: 2, lineCap: .round))
                        context.stroke(Path(annotationPath(collaboration.remoteLayer, in: bounds, flipped: true)),
                                       with: .color(.orange), style: StrokeStyle(lineWidth: 2, lineCap: .round))
                    }
                    .background(.quaternary)
                    .aspectRatio(aspectRatio, contentMode: .fit)
                    .accessibilityLabel("本次会话的标注图层")
                    .gesture(DragGesture(minimumDistance: 0).onChanged { event in
                        guard let point = normalizedAnnotationPoint(event.location, in: CGRect(
                            origin: .zero, size: eventSize), flipped: true) else { previous = nil; return }
                        if collaboration.draw(previous.map { [$0, point] } ?? [point]) { previous = point }
                    }.onEnded { _ in previous = nil })
                    .onGeometryChange(for: CGSize.self) { $0.size } action: { eventSize = $0 }
                } else {
                    Toggle("在画面上标注", isOn: $drawing)
                        .onChange(of: drawing) { _, value in drawingChanged?(value) }
                }
                Button("清除我的标注", action: collaboration.clear)
            }
        }
    }

    @State private var eventSize: CGSize = .zero
    private var aspectRatio: CGFloat {
        guard let state = collaboration.declaration else { return 1 }
        return CGFloat(state.width) / CGFloat(state.height)
    }
}

func normalizedAnnotationPoint(_ location: CGPoint, in rect: CGRect, flipped: Bool) -> CollaborationPoint? {
    guard rect.width > 0, rect.height > 0, rect.contains(location) else { return nil }
    let x = (location.x - rect.minX) / rect.width
    let y = (location.y - rect.minY) / rect.height
    return .init(id: 0, x: UInt16((x * 10000).rounded()),
                 y: UInt16(((flipped ? y : 1 - y) * 10000).rounded()))
}
