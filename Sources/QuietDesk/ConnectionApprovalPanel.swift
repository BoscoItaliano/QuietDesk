import AppKit
import SwiftUI

@MainActor
final class ConnectionApprovalPanel: NSObject, NSWindowDelegate {
    private let panel: NSPanel
    private var onDecision: ((Bool) -> Void)?

    init(deviceName: String, verificationNumber: String, onDecision: @escaping (Bool) -> Void) {
        self.onDecision = onDecision
        panel = NSPanel(contentRect: NSRect(x: 0, y: 0, width: 460, height: 260), styleMask: [.titled, .closable],
                        backing: .buffered, defer: false)
        super.init()
        panel.title = "QuietDesk · 连接请求"
        panel.isReleasedWhenClosed = false
        panel.isRestorable = false
        panel.level = .floating
        panel.hidesOnDeactivate = false
        panel.collectionBehavior = [.moveToActiveSpace, .fullScreenAuxiliary]
        panel.delegate = self
        panel.contentViewController = NSHostingController(rootView:
            ConnectionApprovalRequest(deviceName: deviceName, verificationNumber: verificationNumber) { [weak self] allowed in
                guard let self, let decision = self.onDecision else { return }
                self.dismiss()
                decision(allowed)
            }
        )
        panel.center()
    }

    func present() {
        NSApp.activate()
        panel.makeKeyAndOrderFront(nil)
    }

    func dismiss() {
        onDecision = nil
        panel.close()
    }

    func windowWillClose(_ notification: Notification) {
        let decision = onDecision
        onDecision = nil
        decision?(false)
    }
}

private struct ConnectionApprovalRequest: View {
    let deviceName: String
    let verificationNumber: String
    let decide: (Bool) -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: 13) {
            Text("允许这台设备远程连接？")
                .font(.title2.weight(.semibold))
                .accessibilityAddTraits(.isHeader)
            Text("请求设备  \(deviceName)")
                .font(.headline)
                .lineLimit(2)
                .truncationMode(.middle)
            Text("请确认下方数字与控制端显示的一致。")
                .foregroundStyle(DeskPalette.secondary)
            Text(verificationNumber)
                .font(.system(size: 27, weight: .semibold, design: .monospaced))
                .textSelection(.enabled)
            Text("同意后，此设备可在共享开启时直接连接。可在「本机共享」撤销信任。")
                .foregroundStyle(DeskPalette.secondary)
                .fixedSize(horizontal: false, vertical: true)
            HStack(spacing: 10) {
                Spacer()
                Button("拒绝") { decide(false) }
                    .buttonStyle(DeskButtonStyle(.secondary))
                    .keyboardShortcut(.cancelAction)
                Button("同意并信任") { decide(true) }
                    .buttonStyle(DeskButtonStyle(.primary))
            }
        }
        .padding(24)
        .frame(width: 460, alignment: .leading)
        .deskSurface()
    }
}
