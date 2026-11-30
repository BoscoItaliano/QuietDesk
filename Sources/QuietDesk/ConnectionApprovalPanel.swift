import AppKit
import QuietDeskCore
import SwiftUI

@MainActor
final class ConnectionApprovalPanel: NSObject, NSWindowDelegate {
    typealias Decision = AccountHostApproval

    private enum Prompt {
        case manual(deviceName: String, verificationNumber: String)
        case account(deviceName: String, deviceID: AccountAddress)
        case idConnect(deviceName: String, account: String, deviceID: AccountAddress)

        var height: CGFloat {
            switch self {
            case .manual: 260
            case .account: 205
            case .idConnect: 224
            }
        }

        var requiresPhysicalConfirmation: Bool {
            if case .manual = self { return false }
            return true
        }
    }

    private let panel: NSPanel
    private var onDecision: ((Decision) -> Void)?
    private var presentedAt: TimeInterval?

    convenience init(deviceName: String, verificationNumber: String, onDecision: @escaping (Bool) -> Void) {
        self.init(prompt: .manual(deviceName: deviceName, verificationNumber: verificationNumber)) { onDecision($0 != .deny) }
    }

    convenience init(accountDeviceName: String, deviceID: AccountAddress, onDecision: @escaping (Bool) -> Void) {
        self.init(prompt: .account(deviceName: accountDeviceName, deviceID: deviceID)) { onDecision($0 != .deny) }
    }

    convenience init(idDeviceName: String, account: String, deviceID: AccountAddress,
                     onDecision: @escaping (Decision) -> Void) {
        self.init(prompt: .idConnect(deviceName: idDeviceName, account: account, deviceID: deviceID), onDecision: onDecision)
    }

    private init(prompt: Prompt, onDecision: @escaping (Decision) -> Void) {
        self.onDecision = onDecision
        panel = NSPanel(contentRect: NSRect(x: 0, y: 0, width: 460, height: prompt.height), styleMask: [.titled, .closable],
                        backing: .buffered, defer: false)
        super.init()
        panel.title = "QuietDesk · 连接请求"
        panel.isReleasedWhenClosed = false
        panel.isRestorable = false
        panel.level = .floating
        panel.hidesOnDeactivate = false
        panel.collectionBehavior = [.moveToActiveSpace, .fullScreenAuxiliary]
        panel.delegate = self
        panel.contentViewController = NSHostingController(rootView: Request(prompt: prompt) { [weak self] allowed in
            guard let self, let decision = self.onDecision else { return }
            if allowed != .deny && prompt.requiresPhysicalConfirmation && !self.isLocalConfirmation { return }
            self.dismiss()
            decision(allowed)
        })
        panel.center()
    }

    func present() {
        presentedAt = ProcessInfo.processInfo.systemUptime
        NSApp.activate()
        panel.makeKeyAndOrderFront(nil)
    }

    private var isLocalConfirmation: Bool {
        guard let presentedAt, let event = NSApp.currentEvent,
              event.timestamp >= presentedAt, let source = event.cgEvent,
              source.getIntegerValueField(.eventSourceUnixProcessID) != Int64(ProcessInfo.processInfo.processIdentifier)
        else { return false }
        return [.leftMouseDown, .leftMouseUp, .keyDown, .keyUp].contains(event.type)
    }

    func dismiss() {
        onDecision = nil
        panel.close()
    }

    func windowWillClose(_ notification: Notification) {
        let decision = onDecision
        onDecision = nil
        decision?(.deny)
    }

    private struct Request: View {
        let prompt: Prompt
        let decide: (Decision) -> Void

        var body: some View {
            VStack(alignment: .leading, spacing: 13) {
                Text("允许这台设备远程连接？")
                    .font(.title2.weight(.semibold))
                    .accessibilityAddTraits(.isHeader)
                switch prompt {
                case .manual(let name, let number):
                    Text("请求设备  \(name)")
                        .font(.headline)
                        .lineLimit(2)
                        .truncationMode(.middle)
                    Text("请确认下方数字与控制端显示的一致。")
                        .foregroundStyle(DeskPalette.secondary)
                    Text(number)
                        .font(.system(size: 27, weight: .semibold, design: .monospaced))
                        .textSelection(.enabled)
                    Text("同意后，此设备可在共享开启时直接连接。可在「本机共享」撤销信任。")
                        .foregroundStyle(DeskPalette.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                case .account(let name, let id):
                    Text("「\(name)」（\(id.displayName)）请求连接此设备。它与此设备登录了同一账号。")
                        .foregroundStyle(DeskPalette.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                case .idConnect(let name, let account, let id):
                    Text("「\(name)」（账号 \(account)，设备 ID \(id.displayName)）请求远程此设备。验证码已核对正确。")
                        .foregroundStyle(DeskPalette.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                }
                HStack(spacing: 10) {
                    Spacer()
                    Button("拒绝") { decide(.deny) }
                        .buttonStyle(DeskButtonStyle(.secondary))
                        .keyboardShortcut(.cancelAction)
                    if case .idConnect = prompt {
                        Button("同意并信任") { decide(.trust) }.buttonStyle(DeskButtonStyle(.secondary))
                        Button("同意") { decide(.allow) }.buttonStyle(DeskButtonStyle(.primary))
                    } else {
                        Button(prompt.requiresPhysicalConfirmation ? "同意连接" : "同意并信任") { decide(.allow) }
                            .buttonStyle(DeskButtonStyle(.primary))
                    }
                }
            }
            .padding(24)
            .frame(width: 460, alignment: .leading)
            .deskSurface()
        }
    }
}
