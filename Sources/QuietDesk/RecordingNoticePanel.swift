import AppKit
import SwiftUI
import QuietDeskCore

@MainActor
final class RecordingNoticePanel: NSObject, NSWindowDelegate {
    private let panel = NSPanel(contentRect: .zero, styleMask: [.titled, .closable, .nonactivatingPanel],
                                backing: .buffered, defer: false)
    private var onClose: (() -> Void)?
    private var presentedAt: TimeInterval = 0

    override init() {
        super.init()
        panel.title = "QuietDesk · 会话录制"
        panel.isReleasedWhenClosed = false
        panel.isRestorable = false
        panel.hidesOnDeactivate = false
        panel.level = .floating
        panel.collectionBehavior = [.moveToActiveSpace, .fullScreenAuxiliary]
        panel.delegate = self
    }

    func show(_ notice: MacHostSessionTools.RecordingNotice, sessionName: String, decide: @escaping (RecordingTicket, Bool) -> Void,
              stop: @escaping () -> Void) {
        let wasVisible = panel.isVisible
        switch notice {
        case .requested(let ticket):
            presentedAt = SessionClock.uptime
            onClose = { decide(ticket, false) }
            install(title: "允许录制本次共享画面？", detail: "\(sessionName) 将把共享画面保存在其设备上。此次请求只录制视频。你可以随时停止授权。") {
                Button("拒绝") { decide(ticket, false) }.keyboardShortcut(.cancelAction)
                Button("允许录制") { [weak self] in
                    guard self?.isLocalConfirmation == true else { return }
                    decide(ticket, true)
                }
            }
            NSApp.activate()
            panel.makeKeyAndOrderFront(nil)
        case .authorized:
            onClose = stop
            install(title: "已允许录制本次共享画面", detail: "\(sessionName) 可在其设备上保存共享视频。") {
                Button("撤回录制许可", role: .destructive, action: stop)
            }
            if !wasVisible { panel.orderFrontRegardless() }
        }
    }

    private func install<Actions: View>(title: String, detail: String, @ViewBuilder actions: () -> Actions) {
        panel.contentViewController = NSHostingController(rootView:
            VStack(alignment: .leading, spacing: 10) {
                Text(title).font(.headline).accessibilityAddTraits(.isHeader)
                Text(detail).foregroundStyle(DeskPalette.secondary).fixedSize(horizontal: false, vertical: true)
                HStack { Spacer(); actions() }
            }
            .padding(18)
            .frame(width: 370, alignment: .leading)
            .deskSurface()
        )
        if !panel.isVisible { panel.center() }
    }

    private var isLocalConfirmation: Bool {
        guard !ScreenLockState.isLockedOnConsole, let event = NSApp.currentEvent, let source = event.cgEvent else {
            return false
        }
        return PortMappingManager.acceptsApproval(type: event.type,
            sourcePID: source.getIntegerValueField(.eventSourceUnixProcessID),
            timestamp: event.timestamp, requestedAt: presentedAt)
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
