import AppKit
import SwiftUI

@MainActor
final class SessionPeripheralPanel: NSObject, NSWindowDelegate {
    private let panel = NSPanel(contentRect: .zero, styleMask: [.titled, .closable],
                                backing: .buffered, defer: false)
    private var onClose: (() -> Void)?

    override init() {
        super.init()
        panel.isReleasedWhenClosed = false
        panel.isRestorable = false
        panel.hidesOnDeactivate = false
        panel.level = .floating
        panel.collectionBehavior = [.moveToActiveSpace, .fullScreenAuxiliary]
        panel.delegate = self
    }

    func show<Content: View>(_ title: String, activate: Bool = false, close: @escaping () -> Void,
                             @ViewBuilder content: () -> Content) {
        panel.title = title
        onClose = close
        panel.contentViewController = NSHostingController(rootView: content()
            .padding(16).frame(width: 355).deskSurface())
        if !panel.isVisible { panel.center() }
        if activate {
            NSApp.activate()
            panel.makeKeyAndOrderFront(nil)
        } else {
            panel.orderFrontRegardless()
        }
    }

    func dismiss() {
        onClose = nil
        panel.orderOut(nil)
    }

    func windowWillClose(_ notification: Notification) {
        let close = onClose
        onClose = nil
        close?()
    }
}
