#if os(iOS)
import SwiftUI

struct MobilePointerAids: View {
    @ObservedObject var session: MobileViewerSession
    let mapping: MobileStageMapping
    let landscape: Bool
    @Binding var expanded: Bool
    let virtualMouse: Bool

    var body: some View {
        GeometryReader { geometry in
            if session.touchMode == .directTouch && virtualMouse {
                if expanded {
                    MobileVirtualMouse(session: session, mapping: mapping, size: geometry.size) {
                        expanded = false
                    }
                } else {
                    Button { expanded = true } label: {
                        Image(systemName: "computermouse.fill").font(.system(size: 24))
                            .frame(width: 40, height: 40)
                            .background(MobilePalette.Session.launcher, in: Circle())
                            .frame(width: 48, height: 48)
                    }
                    .buttonStyle(.plain).accessibilityLabel("展开虚拟鼠标")
                    .accessibilityIdentifier("expandVirtualMouse")
                    .position(x: geometry.size.width - 26, y: geometry.size.height / 2)
                }
            } else if session.touchMode == .trackpad {
                HStack(spacing: 22) {
                    MobileMouseButton(session: session, button: 0, title: "鼠标左键")
                    MobileMouseButton(session: session, button: 1, title: "鼠标右键")
                }
                .position(x: geometry.size.width / 2, y: geometry.size.height - 46)
                MobileMouseButton(session: session, button: 2, title: "鼠标中键")
                    .position(x: geometry.size.width - 77, y: geometry.size.height * (landscape ? 0.50 : 0.62))
                MobilePointerWheel(session: session)
                    .position(x: geometry.size.width - 25, y: geometry.size.height * (landscape ? 0.50 : 0.62))
            }
        }
    }
}

struct MobilePointerGlyph: View {
    let button: Int

    var body: some View {
        Canvas { context, size in
            let body = CGRect(x: (size.width - 22) / 2, y: (size.height - 30) / 2, width: 22, height: 30)
            context.fill(Path(roundedRect: body, cornerRadius: 11), with: .color(MobilePalette.Session.pointerGlyph))
            if button == 2 {
                context.fill(Path(roundedRect: CGRect(x: body.midX - 1, y: body.minY + 3, width: 2, height: 8),
                                  cornerRadius: 1), with: .color(MobilePalette.Session.accent))
            } else {
                var active = Path()
                active.addRect(CGRect(x: button == 0 ? body.minX : body.midX, y: body.minY,
                                      width: 11, height: 9))
                context.clip(to: Path(roundedRect: body, cornerRadius: 11))
                context.fill(active, with: .color(MobilePalette.Session.accent))
            }
        }
        .frame(width: button == 2 ? 46 : 52, height: button == 2 ? 46 : 52)
        .background(MobilePalette.Session.pointerDisc, in: Circle())
    }
}

private struct MobileVirtualMouse: View {
    let session: MobileViewerSession
    let mapping: MobileStageMapping
    let size: CGSize
    let close: () -> Void
    @State private var corner = CGPoint.zero
    @State private var dragOrigin: CGPoint?
    @State private var button: Int?
    @State private var wheelTask: Task<Void, Never>?
    @GestureState private var touching = false
    private let width: CGFloat = 124
    private let height: CGFloat = 138

    var body: some View {
        ZStack(alignment: .topLeading) {
            mouse
                .frame(width: width, height: height)
                .contentShape(Rectangle())
                .gesture(drag)
                .position(x: corner.x + width / 2, y: corner.y + height / 2)
                .accessibilityLabel("虚拟鼠标")
                .accessibilityIdentifier("virtualMouse")
                .accessibilityAction(named: Text("虚拟鼠标左键")) { session.click(button: 0) }
                .accessibilityAction(named: Text("虚拟鼠标右键")) { session.click(button: 1) }
                .accessibilityAction(named: Text("虚拟鼠标中键")) { session.click(button: 2) }
                .accessibilityAction(named: Text("滚轮向上")) { session.sendScroll(deltaX: 0, deltaY: 48) }
                .accessibilityAction(named: Text("滚轮向下")) { session.sendScroll(deltaX: 0, deltaY: -48) }
            Button { release(); close() } label: {
                Image(systemName: "xmark").font(.system(size: 22, weight: .medium))
                    .frame(width: 44, height: 44)
                    .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .accessibilityLabel("收起虚拟鼠标")
            .position(x: corner.x + width - 11, y: corner.y - 11)
        }
        .coordinateSpace(name: "virtualMouseStage")
        .onAppear { resetPosition() }
        .onChange(of: size) { _, _ in resetPosition() }
        .onChange(of: touching) { _, active in if !active { release() } }
        .onDisappear { release() }
    }

    private var mouse: some View {
        Canvas { context, _ in
            let rect = CGRect(x: 1, y: 1, width: width - 2, height: height - 2)
            let shape = UnevenRoundedRectangle(topLeadingRadius: 46, bottomLeadingRadius: 54,
                                               bottomTrailingRadius: 54, topTrailingRadius: 46).path(in: rect)
            context.fill(shape, with: .color(MobilePalette.Session.mouseFill))
            context.stroke(shape, with: .color(MobilePalette.Session.mouseLine), lineWidth: 2)
            var divider = Path()
            divider.move(to: CGPoint(x: 1, y: height * 0.56))
            divider.addLine(to: CGPoint(x: width - 1, y: height * 0.56))
            divider.move(to: CGPoint(x: width / 2, y: 1))
            divider.addLine(to: CGPoint(x: width / 2, y: height * 0.56))
            context.stroke(divider, with: .color(MobilePalette.Session.mouseLine), lineWidth: 2)
            for box in [CGRect(x: width / 2 - 15, y: 6, width: 30, height: 40),
                        CGRect(x: width / 2 - 15, y: height * 0.56 - 15, width: 30, height: 30)] {
                let path = Path(roundedRect: box, cornerRadius: 8)
                context.fill(path, with: .color(MobilePalette.Session.mouseFill))
                context.stroke(path, with: .color(MobilePalette.Session.mouseLine), lineWidth: 2)
            }
            triangle(&context, y: 18, up: true)
            triangle(&context, y: 34, up: false)
            var lines = Path()
            for y in [height * 0.56 - 5, height * 0.56, height * 0.56 + 5] {
                lines.move(to: CGPoint(x: width / 2 - 6, y: y))
                lines.addLine(to: CGPoint(x: width / 2 + 6, y: y))
            }
            context.stroke(lines, with: .color(MobilePalette.Session.mouseLine), lineWidth: 2)
        }
    }

    private func triangle(_ context: inout GraphicsContext, y: CGFloat, up: Bool) {
        var path = Path()
        path.move(to: CGPoint(x: width / 2, y: y + (up ? -3 : 3)))
        path.addLine(to: CGPoint(x: width / 2 - 5, y: y + (up ? 3 : -3)))
        path.addLine(to: CGPoint(x: width / 2 + 5, y: y + (up ? 3 : -3)))
        path.closeSubpath()
        context.fill(path, with: .color(MobilePalette.Session.mouseLine))
    }

    private var drag: some Gesture {
        DragGesture(minimumDistance: 0, coordinateSpace: .named("virtualMouseStage"))
            .updating($touching) { _, active, _ in active = true }
            .onChanged { value in
                if dragOrigin == nil {
                    dragOrigin = corner
                    let x = value.startLocation.x - corner.x
                    let y = value.startLocation.y - corner.y
                    if abs(x - width / 2) < 15 && y >= 6 && y < 46 {
                        beginWheel(y < 26 ? 48 : -48)
                    } else if abs(x - width / 2) < 15 && abs(y - height * 0.56) < 15 {
                        button = 2
                        session.setMouseDown(true, button: 2)
                    } else if y < height * 0.56 {
                        button = x < width / 2 ? 0 : 1
                        session.setMouseDown(true, button: button!)
                    }
                    return
                }
                guard value.translation != .zero, wheelTask == nil, button != 2, let origin = dragOrigin else { return }
                let target = CGPoint(x: origin.x + value.translation.width, y: origin.y + value.translation.height)
                let point = mapping.move(target, dragging: button != nil)
                corner = CGPoint(x: max(0, min(size.width - 36, point.x)),
                                 y: max(0, min(size.height - 36, point.y)))
            }
            .onEnded { _ in release() }
    }

    private func beginWheel(_ delta: Double) {
        session.sendScroll(deltaX: 0, deltaY: delta)
        wheelTask = Task { @MainActor in
            while !Task.isCancelled {
                try? await Task.sleep(for: .milliseconds(90))
                if !Task.isCancelled { session.sendScroll(deltaX: 0, deltaY: delta) }
            }
        }
    }

    private func release() {
        wheelTask?.cancel()
        wheelTask = nil
        if let button { session.setMouseDown(false, button: button) }
        button = nil
        dragOrigin = nil
    }

    private func resetPosition() {
        corner = CGPoint(x: max(0, size.width - width - 8), y: max(0, (size.height - height) / 2))
        DispatchQueue.main.async {
            let point = mapping.move(corner, dragging: false)
            corner = CGPoint(x: max(0, min(size.width - 36, point.x)),
                             y: max(0, min(size.height - 36, point.y)))
        }
    }
}

private struct MobilePointerWheel: View {
    let session: MobileViewerSession
    @State private var displacement: CGFloat = 0
    @State private var task: Task<Void, Never>?
    @State private var started = false
    @GestureState private var touching = false

    var body: some View {
        ZStack {
            Capsule().fill(MobilePalette.Session.pointerDisc).frame(width: 30, height: 118)
            VStack(spacing: 0) {
                Image(systemName: "triangle.fill").font(.system(size: 9))
                Circle().frame(width: 4, height: 4)
                Image(systemName: "triangle.fill").rotationEffect(.degrees(180)).font(.system(size: 9))
            }
            .foregroundStyle(MobilePalette.Session.accent)
            .frame(width: 28, height: 40)
            .background(MobilePalette.Session.wheelThumb, in: RoundedRectangle(cornerRadius: 8))
            .offset(y: displacement)
        }
        .frame(width: 48, height: 118)
        .contentShape(Rectangle())
        .gesture(DragGesture(minimumDistance: 0).updating($touching) { _, active, _ in active = true }
            .onChanged { value in
                if !started {
                    started = true
                    if value.startLocation.y < 39 {
                        session.sendScroll(deltaX: 0, deltaY: 48)
                    } else if value.startLocation.y > 79 {
                        session.sendScroll(deltaX: 0, deltaY: -48)
                    } else {
                        task = Task { @MainActor in
                            while !Task.isCancelled {
                                if abs(displacement) > 3 {
                                    session.sendScroll(deltaX: 0, deltaY: -Double(displacement) * 2)
                                }
                                try? await Task.sleep(for: .milliseconds(90))
                            }
                        }
                    }
                }
                if task != nil { displacement = max(-39, min(39, value.translation.height)) }
            }
            .onEnded { _ in reset() })
        .onChange(of: touching) { _, value in if !value { reset() } }
        .onDisappear { reset() }
        .accessibilityLabel("鼠标滚轮")
        .accessibilityIdentifier("pointerWheel")
    }

    private func reset() {
        task?.cancel()
        task = nil
        started = false
        displacement = 0
    }
}
#endif
