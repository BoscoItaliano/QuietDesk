import SwiftUI

struct MacSerialBridgeEntry: View {
    @ObservedObject var bridge: MacSerialBridge
    let open: () -> Void

    var body: some View {
        if bridge.available || bridge.phase != .idle {
            Button(bridge.phase == .offered ? "审核串口转发请求…" : "串口转发…", action: open)
        }
    }
}

struct MacSerialBridgeRequestNotice: View {
    @ObservedObject var bridge: MacSerialBridge
    let open: () -> Void

    var body: some View {
        if bridge.phase == .offered {
            MacSerialBridgeEntry(bridge: bridge, open: open)
                .padding(8)
                .background(.regularMaterial, in: RoundedRectangle(cornerRadius: 8))
        }
    }
}

@MainActor
final class MacSerialBridgePanel: NSObject, NSWindowDelegate {
    private let panel = NSPanel(contentRect: .zero, styleMask: [.titled, .closable], backing: .buffered, defer: false)
    private weak var bridge: MacSerialBridge?

    private var openedAt: TimeInterval = 0

    init(bridge: MacSerialBridge, peerName: String, approve: @escaping (SessionSerialDevice, TimeInterval) -> Void) {
        self.bridge = bridge
        super.init()
        panel.title = "QuietDesk · 串口转发"
        panel.isReleasedWhenClosed = false
        panel.isRestorable = false
        panel.hidesOnDeactivate = false
        panel.canHide = false
        panel.collectionBehavior = [.canJoinAllSpaces, .fullScreenAuxiliary]
        panel.level = .floating
        panel.delegate = self
        panel.contentViewController = NSHostingController(rootView:
            MacSerialBridgeControls(bridge: bridge, peerName: peerName) { [weak self, weak bridge] device in
                guard let self, let bridge else { return }
                approve(device, max(self.openedAt, bridge.requestedAt))
            }
                .padding(20).frame(width: 400, alignment: .leading))
        panel.center()
    }

    func present() {
        openedAt = ProcessInfo.processInfo.systemUptime
        panel.makeKeyAndOrderFront(nil)
    }
    func dismiss() { panel.orderOut(nil) }

    func windowWillClose(_ notification: Notification) {
        if let bridge, bridge.phase != .idle { bridge.stop() }
    }
}

private struct MacSerialBridgeControls: View {
    @ObservedObject var bridge: MacSerialBridge
    let peerName: String
    let approve: (SessionSerialDevice) -> Void
    @State private var ports: [SessionSerialDevice] = []
    @State private var selected: SessionSerialDevice?

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            LabeledContent("桌面会话", value: peerName)
            Text(bridge.host ? "读取本机串口 → 控制端" : "被控端 → 写入本机串口")
            if let device = bridge.device {
                LabeledContent("已批准设备", value: device.path)
            }
            switch bridge.phase {
            case .offered:
                Text("被控端请求转发串口数据。仅批准你准备接收数据的设备。")
            case .awaitingPeer:
                Text("等待控制端批准写入串口")
            case .forwarding:
                Text("串口转发中").font(.headline)
            case .idle:
                if let status = bridge.status { Text(status) }
                if !bridge.host { Text("等待被控端发起请求") }
            }
            if bridge.available && (bridge.host ? bridge.phase == .idle : bridge.phase == .offered) {
                Picker("本机串口", selection: $selected) {
                    Text("请选择设备").tag(nil as SessionSerialDevice?)
                    ForEach(ports, id: \.self) { Text($0.path).tag(Optional($0)) }
                }
                Text("115200 波特率 · 8N1 · 最长 5 分钟 · 30 秒无进展自动结束")
                    .font(.caption)
                HStack {
                    Button("刷新设备", action: refresh)
                    Button(bridge.host ? "批准读取并发送请求" : "批准写入并开始") {
                        if let selected { approve(selected) }
                    }
                    .disabled(selected == nil)
                }
            }
            if bridge.phase != .idle {
                Button(bridge.phase == .offered ? "拒绝" : "立即停止", role: .destructive) { bridge.stop() }
            }
        }
        .onAppear(perform: refresh)
        .onChange(of: bridge.phase) { _, _ in selected = nil }
    }

    private func refresh() {
        ports = SessionSerialDevice.localPorts()
        selected = nil
    }
}
