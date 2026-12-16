import AppKit
import QuietDeskCore
import SwiftUI

/// The local controls take their own row, leaving the entire remote tab strip interactive.
struct ApplicationWindowControls<Quality: View>: View {
    let selection: RemoteApplicationSelection
    let fullScreen: Bool
    let busy: Bool
    let mayControl: Bool
    let canSwitch: Bool
    let switchApplication: () -> Void
    let requestDisconnect: () -> Void
    @ViewBuilder let quality: () -> Quality
    @State private var pausedEpoch: UUID?

    private var unfocusedEpoch: UUID? {
        !busy && mayControl && !selection.focused ? selection.epoch : nil
    }

    var body: some View {
        HStack(spacing: 4) {
            HStack(spacing: 6) {
                if !fullScreen {
                    Image(systemName: "line.3.horizontal")
                        .foregroundStyle(DeskPalette.secondary)
                        .accessibilityHidden(true)
                }
                if busy {
                    ProgressView().controlSize(.small)
                        .accessibilityLabel(QuietDeskText.text("正在切换画面…"))
                }
                if let unfocusedEpoch, pausedEpoch == unfocusedEpoch {
                    ViewThatFits(in: .horizontal) {
                        Label(QuietDeskText.text("等待应用回到前台"), systemImage: "pause.circle")
                        Image(systemName: "pause.circle").accessibilityLabel(QuietDeskText.text("等待应用回到前台"))
                    }
                    .foregroundStyle(DeskPalette.amber)
                } else {
                    ViewThatFits(in: .horizontal) {
                        Text(verbatim: selection.name).truncationMode(.middle).frame(idealWidth: 48, alignment: .leading)
                        Color.clear.frame(width: 0, height: 0)
                    }
                    if !mayControl, !busy {
                        Image(systemName: "eye")
                            .foregroundStyle(DeskPalette.secondary)
                            .accessibilityLabel(QuietDeskText.text("仅观看"))
                    }
                }
            }
            .lineLimit(1)
            .font(.system(size: 12, weight: .medium))
            .foregroundStyle(DeskPalette.ink)
            .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .leading)
            .overlay { if !fullScreen { WindowGrip().help(QuietDeskText.text("拖动本机窗口")) } }

            quality()
            FullScreenToolbarButton(
                title: QuietDeskText.text("切换应用"), symbol: "square.grid.2x2", selected: true,
                help: QuietDeskText.text("切换远程应用或窗口…"), action: switchApplication
            )
            .accessibilityIdentifier("application.switch")
            .disabled(!canSwitch || busy)
            .fixedSize()
            FullScreenToolbarDivider()
            FullScreenToolbarButton(
                title: QuietDeskText.text("断开"), symbol: SessionToolAction.endSession.symbol(),
                destructive: true, help: QuietDeskText.text("断开连接"), action: requestDisconnect
            )
            .accessibilityIdentifier("application.disconnect")
            .fixedSize()
        }
        .padding(.leading, 12)
        .padding(.trailing, 6)
        .frame(height: 36)
        .background(DeskPalette.sidebarBackground)
        .overlay(alignment: .bottom) { DeskPalette.hairline.frame(height: 1).allowsHitTesting(false) }
        .task(id: unfocusedEpoch) {
            // Input has already stopped. Avoid flashing a warning for transient focus panels.
            pausedEpoch = nil
            guard let unfocusedEpoch else { return }
            do { try await Task.sleep(for: .milliseconds(600)) } catch { return }
            pausedEpoch = unfocusedEpoch
        }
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
