import AppKit
import QuietDeskCore
import SwiftUI

/// Keep the remote tab strip clickable. Only the revealed handle and the quality
/// menu receive local clicks. The picture stays mounted while switching sources.
struct ApplicationWindowControls<Quality: View>: ViewModifier {
    let enabled: Bool
    let fullScreen: Bool
    @ViewBuilder let quality: () -> Quality
    @State private var revealed = false

    static func showsHandle(at point: CGPoint?, previouslyVisible: Bool) -> Bool {
        guard let point else { return false }
        return (0...(previouslyVisible ? 54.0 : 8.0)).contains(point.y)
    }

    func body(content: Content) -> some View {
        content
            .overlay(alignment: .top) {
                if enabled {
                    HStack(spacing: 4) {
                        if !fullScreen {
                            Image(systemName: "line.3.horizontal")
                                .font(.system(size: 12, weight: .medium))
                                .foregroundStyle(.secondary)
                                .frame(width: 28, height: 28)
                                .overlay { WindowGrip() }
                                .help(QuietDeskText.text("拖动本机窗口"))
                        }
                        quality()
                    }
                    .padding(4)
                    .background(.regularMaterial, in: Capsule())
                    .shadow(color: .black.opacity(0.18), radius: 6, y: 2)
                    .padding(.top, 6)
                    .opacity(revealed ? 1 : 0)
                    .allowsHitTesting(revealed)
                    .animation(.easeOut(duration: 0.12), value: revealed)
                }
            }
            .onContinuousHover { phase in
                guard enabled else { return }
                switch phase {
                case .active(let point):
                    let next = Self.showsHandle(at: point, previouslyVisible: revealed)
                    if revealed != next { revealed = next }
                case .ended:
                    revealed = false
                }
            }
            .onChange(of: enabled) { _, _ in revealed = false }
    }
}

private struct WindowGrip: NSViewRepresentable {
    func makeNSView(context: Context) -> Grip { Grip() }
    func updateNSView(_ nsView: Grip, context: Context) {}

    final class Grip: NSView {
        override func acceptsFirstMouse(for event: NSEvent?) -> Bool { true }
        override func resetCursorRects() { addCursorRect(bounds, cursor: .openHand) }
        override func mouseDown(with event: NSEvent) {
            if event.clickCount == 2 { window?.performZoom(nil) }
            else { window?.performDrag(with: event) }
        }
    }
}
