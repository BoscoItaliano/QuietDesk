import AppKit
import SwiftUI

struct InboundSessionRow: Identifiable {
    let id: UUID
    let name: String
    let selected: Bool
    let controlling: Bool
    let canSelect: Bool
    let controlRequested: Bool
    let screenWall: Bool
    let presenting: Bool
    let handRaised: Bool

    var status: String {
        if presenting { return handRaised ? "已举手 · 仅观看" : "演示 · 仅观看" }
        if screenWall { return "屏幕墙共享 · 仅观看" }
        if controlling { return "持有控制权" }
        if controlRequested { return "已申请键鼠控制 · 仅观看" }
        return selected ? "已指定 · 输入权限未生效" : "仅观看"
    }
}

@MainActor
final class InboundSessionsPanel {
    private let panel = NSPanel(contentRect: .zero, styleMask: [.titled, .nonactivatingPanel],
                                backing: .buffered, defer: false)

    init() {
        panel.title = "QuietDesk · 本机共享"
        panel.isReleasedWhenClosed = false
        panel.isRestorable = false
        panel.hidesOnDeactivate = false
        panel.level = .floating
        panel.collectionBehavior = [.moveToActiveSpace, .fullScreenAuxiliary]
    }

    func show(_ rows: [InboundSessionRow], handoffPending: Bool, select: @escaping (UUID?) -> Void,
              disconnect: @escaping (UUID) -> Void) {
        let visible = panel.isVisible
        panel.contentViewController = NSHostingController(rootView:
            VStack(alignment: .leading, spacing: 10) {
                ForEach(rows) { row in
                    HStack {
                        VStack(alignment: .leading, spacing: 3) {
                            Text(row.name).lineLimit(1).truncationMode(.middle)
                            Text(row.status).font(.caption).foregroundStyle(.secondary)
                        }
                        Spacer()
                        if row.selected {
                            Button("撤销控制") { select(nil) }.disabled(handoffPending)
                        } else if row.canSelect {
                            Button(row.controlRequested ? "批准控制交接" : "授予控制") { select(row.id) }.disabled(handoffPending)
                        }
                        Button(row.presenting ? "移出演示" : "断开", role: .destructive) { disconnect(row.id) }
                            .accessibilityLabel(row.presenting ? "移出演示：\(row.name)" : "断开 \(row.name)")
                    }
                }
            }
            .padding(16)
            .frame(width: 370)
            .deskSurface()
        )
        if !visible {
            panel.center()
            panel.orderFrontRegardless()
        }
    }

    func dismiss() { panel.orderOut(nil) }
}
