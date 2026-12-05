import AppKit
import SwiftUI
import QuietDeskCore

/// The full-screen controls button on the trailing edge. A click toggles the session panel; a press that
/// moves drags the button along the edge, out of the way of remote content such as a scroll bar.
struct FullScreenControlsButton: View {
    static let height: CGFloat = 66
    let expanded: Bool
    /// The remote picture is being controlled: the button fades until the pointer is over it.
    let dimmed: Bool
    @Binding var position: Double?
    let containerHeight: CGFloat
    let toggle: () -> Void
    @FocusState private var keyboardFocused: Bool
    @State private var hovering = false
    @State private var dragOffset: CGFloat?

    private var restingOffset: CGFloat {
        FullScreenControlsPlacement.offset(for: position, containerHeight: containerHeight, controlHeight: Self.height)
    }

    var body: some View {
        Button(action: toggle) {
            Image(systemName: expanded ? "chevron.right" : "slider.horizontal.3")
                .font(.system(size: 13.5, weight: .semibold))
                .frame(width: 26, height: Self.height)
                .foregroundStyle(expanded ? Color.white : DeskPalette.ink)
                .background {
                    if expanded {
                        Capsule().fill(DeskPalette.actionFill)
                    } else {
                        Capsule().fill(DeskPalette.cardBackground)
                    }
                }
                .overlay(Capsule().strokeBorder(DeskPalette.hairline, lineWidth: 1))
                .contentShape(Capsule())
        }
        .buttonStyle(.plain)
        .focused($keyboardFocused)
        .overlay { Capsule().strokeBorder(keyboardFocused ? DeskPalette.accent : .clear, lineWidth: 2).allowsHitTesting(false) }
        .opacity(dimmed && !hovering && !keyboardFocused && !expanded ? 0.45 : 1.0)
        .onHover { hovering = $0 }
        .animation(.easeOut(duration: 0.16), value: hovering)
        .help(expanded ? QuietDeskText.text("收起控制与设置") : QuietDeskText.text("展开控制与设置；上下拖动可移开被遮挡的远端内容"))
        .accessibilityLabel(expanded ? QuietDeskText.text("收起控制与设置") : QuietDeskText.text("展开控制与设置"))
        .offset(y: dragOffset ?? restingOffset)
        .highPriorityGesture(DragGesture(minimumDistance: 4, coordinateSpace: .global)
            .onChanged { value in
                let position = FullScreenControlsPlacement.position(
                    forOffset: restingOffset + value.translation.height, containerHeight: containerHeight, controlHeight: Self.height)
                dragOffset = FullScreenControlsPlacement.offset(for: position, containerHeight: containerHeight, controlHeight: Self.height)
            }
            .onEnded { _ in
                if let dragOffset {
                    position = FullScreenControlsPlacement.position(
                        forOffset: dragOffset, containerHeight: containerHeight, controlHeight: Self.height)
                }
                dragOffset = nil
            })
        .contextMenu {
            Button(QuietDeskText.text("恢复居中位置")) { position = nil }
                .disabled(position == nil)
        }
    }
}

struct FullScreenToolbar<Content: View>: View {
    let reduceTransparency: Bool
    var pinned = false
    @ViewBuilder let content: Content

    var body: some View {
        let shape = UnevenRoundedRectangle(topLeadingRadius: pinned ? 0 : 11, bottomLeadingRadius: 11,
                                           bottomTrailingRadius: 11, topTrailingRadius: pinned ? 0 : 11)
        HStack(spacing: 2) { content }
            .padding(.horizontal, 6)
            .frame(height: FullScreenToolbarReveal.toolbarHeight)
            .background {
                shape
                    .fill(DeskPalette.cardBackground)
                    .shadow(color: reduceTransparency ? .clear : .black.opacity(0.28), radius: 14, y: 5)
                    .contentShape(shape)
                    .onTapGesture {}
            }
            .overlay {
                shape.strokeBorder(DeskPalette.hairline, lineWidth: 1)
                    .allowsHitTesting(false)
            }
            .fixedSize()
            .accessibilityElement(children: .contain)
            .accessibilityLabel(QuietDeskText.text("全屏工具条"))
    }
}

struct FullScreenToolbarDock<Content: View>: View {
    let pinned: Bool
    let reduceTransparency: Bool
    @Binding var position: Double
    var measured: ((CGRect) -> Void)? = nil
    @ViewBuilder let content: Content
    @State private var barWidth: CGFloat = 0
    @GestureState private var translation: CGFloat = 0

    var body: some View {
        GeometryReader { geometry in
            let travel = max(0, geometry.size.width - barWidth)
            let start = CGFloat(position.isFinite ? min(1, max(0, position)) : 0.5) * travel
            FullScreenToolbar(reduceTransparency: reduceTransparency, pinned: pinned) {
                if pinned { handle(travel: travel, start: start) }
                content
            }
            .onGeometryChange(for: CGFloat.self, of: { $0.size.width }) { barWidth = $0 }
            .onGeometryChange(for: CGRect.self, of: { $0.frame(in: .global) }) { measured?($0) }
            .padding(.leading, pinned ? min(travel, max(0, start + translation)) : 0)
            .padding(.top, pinned ? 0 : FullScreenToolbarReveal.toolbarTop)
            .frame(maxWidth: .infinity, alignment: pinned ? .topLeading : .top)
        }
    }

    private func handle(travel: CGFloat, start: CGFloat) -> some View {
        let title = QuietDeskText.text("左右拖动全屏工具条")
        return Image(systemName: "line.3.horizontal")
            .font(.system(size: 12, weight: .semibold))
            .foregroundStyle(DeskPalette.secondary)
            .frame(width: 24, height: FullScreenToolbarReveal.toolbarHeight)
            .contentShape(Rectangle())
            .highPriorityGesture(DragGesture(minimumDistance: 4, coordinateSpace: .global)
                .updating($translation) { value, translation, _ in translation = value.translation.width }
                .onEnded { value in
                    guard travel > 0 else { return }
                    position = Double(min(1, max(0, (start + value.translation.width) / travel)))
                })
            .help(title)
            .accessibilityLabel(title)
            .accessibilityAdjustableAction { direction in
                let step = direction == .increment ? 0.1 : -0.1
                position = min(1, max(0, (position.isFinite ? position : 0.5) + step))
            }
            .contextMenu {
                Button(QuietDeskText.text("恢复居中位置")) { position = 0.5 }
                    .disabled(position == 0.5)
            }
    }
}

struct WindowedSessionToolbarGroup<Content: View>: View {
    @ViewBuilder let content: Content

    var body: some View {
        HStack(spacing: 2) { content }
            .padding(4)
            .background(DeskPalette.cardBackground, in: RoundedRectangle(cornerRadius: 11))
            .overlay {
                RoundedRectangle(cornerRadius: 11)
                    .strokeBorder(DeskPalette.hairline)
                    .allowsHitTesting(false)
            }
    }
}

/// A button styled for the session toolbars.
struct FullScreenToolbarButton: View {
    let title: String
    let symbol: String
    var destructive = false
    var selected = false
    var iconOnly = false
    var help: String? = nil
    let action: () -> Void
    @Environment(\.isEnabled) private var isEnabled
    @FocusState private var keyboardFocused: Bool
    @State private var hovering = false

    var body: some View {
        Button(action: action) {
            Group {
                if iconOnly {
                    Image(systemName: symbol)
                } else {
                    Label(title, systemImage: symbol).labelStyle(.titleAndIcon)
                }
            }
                .font(.system(size: 12.5, weight: .medium))
                .foregroundStyle(destructive ? DeskPalette.coral : selected ? DeskPalette.accent : DeskPalette.ink)
                .padding(.horizontal, 9)
                .frame(height: 28)
                .background(selected ? DeskPalette.selection : hovering && isEnabled ? DeskPalette.insetBackground : Color.clear,
                            in: RoundedRectangle(cornerRadius: 7, style: .continuous))
                .contentShape(Rectangle())
                .opacity(isEnabled ? 1 : 0.46)
        }
        .buttonStyle(.plain)
        .focused($keyboardFocused)
        .overlay {
            RoundedRectangle(cornerRadius: 7).strokeBorder(keyboardFocused ? DeskPalette.accent : .clear, lineWidth: 2)
                .allowsHitTesting(false)
        }
        .onHover { hovering = $0 }
        .accessibilityLabel(title)
        .help(help ?? title)
    }
}

struct FullScreenToolbarDivider: View {
    var body: some View {
        Rectangle()
            .fill(DeskPalette.hairline)
            .frame(width: 1, height: 16)
            .padding(.horizontal, 4)
            .accessibilityHidden(true)
    }
}

struct FullScreenToolbarPinButton: View {
    @Binding var pinned: Bool

    var body: some View {
        FullScreenToolbarButton(
            title: pinned ? QuietDeskText.text("自动隐藏全屏工具条") : QuietDeskText.text("置顶全屏工具条"),
            symbol: pinned ? "pin.fill" : "pin", selected: pinned, iconOnly: true
        ) { pinned.toggle() }
    }
}

extension View {
    /// Styles a `Menu` as an item of the full-screen toolbar.
    func fullScreenToolbarMenu() -> some View {
        menuStyle(.borderlessButton)
            .fixedSize()
            .padding(.horizontal, 7)
            .frame(height: 28)
    }
}

/// Samples the pointer while a session is in full screen and publishes whether its toolbar shows.
@MainActor
final class FullScreenToolbarController: ObservableObject {
    @Published private(set) var revealed = false
    private var reveal = FullScreenToolbarReveal()
    private var timer: Timer?
    private weak var canvas: RemoteCanvas?
    var toolbarWidth: CGFloat = 0

    func isVisible(pinned: Bool) -> Bool { pinned || revealed }

    /// Samples against the picture `canvas` fills. The timer runs in the default run loop mode only, so the
    /// toolbar stays as it is while one of its menus is open.
    func start(canvas: RemoteCanvas) {
        self.canvas = canvas
        guard timer == nil else { return }
        let timer = Timer(timeInterval: 0.1, repeats: true) { [weak self] timer in
            MainActor.assumeIsolated {
                if let self { self.samplePointer() } else { timer.invalidate() }
            }
        }
        timer.tolerance = 0.02
        RunLoop.main.add(timer, forMode: .default)
        self.timer = timer
    }

    func stop() {
        timer?.invalidate()
        timer = nil
        if reveal.hide() { revealed = false }
    }

    private func samplePointer() {
        var zone = FullScreenToolbarReveal.Zone.elsewhere
        // A captured pointer does not move, and an inactive window is not where the pointer is being used.
        if let canvas, let window = canvas.window, NSApp.isActive, window.isKeyWindow, !canvas.isRelativeMouseCaptured {
            // The canvas is flipped: y grows downwards from its top edge.
            let point = canvas.convert(window.mouseLocationOutsideOfEventStream, from: nil)
            zone = FullScreenToolbarReveal.zone(x: point.x, fromTop: point.y, containerWidth: canvas.bounds.width, toolbarWidth: toolbarWidth)
        }
        sample(zone, buttonPressed: NSEvent.pressedMouseButtons != 0, now: SessionClock.uptime)
    }

    func sample(_ zone: FullScreenToolbarReveal.Zone, buttonPressed: Bool, now: TimeInterval) {
        if reveal.sample(zone, buttonPressed: buttonPressed, now: now) { revealed = reveal.revealed }
    }
}
