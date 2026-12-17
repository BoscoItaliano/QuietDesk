import QuietDeskCore
import SwiftUI

struct DeskAccountIdentity: View {
    let peer: AccountPeerState
    @ObservedObject var book: AccountAddressBook

    var body: some View {
        DeskDeviceIdentity(name: book.title(peer), status: QuietDeskText.text(peer.status.title),
                           active: peer.status == .connectable, pending: peer.online)
    }
}

struct AccountDeviceSection: View {
    let devices: [AccountPeerState]
    @ObservedObject var book: AccountAddressBook
    @State private var editor: AccountDeviceReference?
    @State private var wakeDevice: AccountPeerState?
    @State private var bootCheck: WindowsBootCheck?
    let locked: Bool
    let openAccountDevice: (AccountPeerState) -> Void
    let openFileTransfer: (AccountPeerState) -> Void
    let openReceivedFiles: () -> Void
    let openPortMapping: ((AccountPeerState) -> Void)?
    var teamDirectory: AccountTeamDirectory?
    var allPeers: [AccountPeerState] = []
    var wakeControls: WakeControls?
    var account: AccountModel?
    var selectedPeer: AccountPeerState?
    var previewImage: CGImage?
    var applicationOnly = false

    struct WakeControls {
        let wake: AccountWake
        let bridge: any AccountKernelBridge
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            if let selectedPeer {
                deviceHero(selectedPeer)
            } else {
                directory
            }
        }
        .sheet(item: $editor) { ref in
            NavigationStack { AccountBookEditor(book: book, ref: ref, title: "地址簿资料") }
        }
        .sheet(item: $wakeDevice) { peer in
            if let wakeControls {
                NavigationStack {
                    AccountWakeView(wake: wakeControls.wake, peer: peer, peers: allPeers, bridge: wakeControls.bridge)
                }
            }
        }
        .sheet(item: $bootCheck) { check in
            if let account {
                WindowsBootCheckView(check, through: account.bridge) { account.snapshot }
            }
        }
        .onChange(of: book.generation) { _, _ in editor = nil }
        .onChange(of: AccountTeamScope(account?.snapshot)) { _, _ in bootCheck = nil }
    }

    private var directory: some View {
        Group {
            Text(QuietDeskText.text("我的设备 · 个人空间")).font(.system(size: 17, weight: .semibold)).accessibilityAddTraits(.isHeader)
            if devices.isEmpty {
                Text("此账号下暂无其他设备").font(.system(size: 13)).foregroundStyle(DeskPalette.secondary)
            }
            AccountBookActions(book: book, peers: allPeers)
            if wakeControls != nil, let local = allPeers.first(where: { $0.isSelf && $0.managedMachine != nil }) {
                Button("本机站点设置") { wakeDevice = local }.buttonStyle(DeskButtonStyle(.quiet))
            }
            ForEach(book.ordered(devices)) { peer in
                HStack(spacing: 12) {
                    Button { openAccountDevice(peer) } label: {
                        HStack(spacing: 12) {
                            Image(systemName: Self.deviceSymbol(peer.platform)).frame(width: 24)
                            VStack(alignment: .leading, spacing: 3) {
                                Text(book.title(peer)).font(.system(size: 13, weight: .semibold))
                                    .lineLimit(1).truncationMode(.middle)
                                    .help("\(book.title(peer)) · \(peer.nid)")
                                AccountDesktopStatus(peer: peer, fallback: accountDeviceStatus(peer)) { Text($0) }
                                    .font(.system(size: 12)).foregroundStyle(DeskPalette.secondary)
                                if let details = book.details(peer) {
                                    Text(details).font(.footnote).foregroundStyle(DeskPalette.secondary)
                                }
                            }
                            Spacer()
                            if peer.status == .connectable { Image(systemName: "chevron.right").foregroundStyle(DeskPalette.accent) }
                        }
                        .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                    .disabled(locked || peer.status != .connectable)
                    if peer.status == .offline, wakeControls != nil {
                        Button("唤醒") { wakeDevice = peer }
                            .buttonStyle(DeskButtonStyle(.secondary))
                            .accessibilityLabel("\(peer.name)的唤醒与站点")
                    }
                    Menu {
                        Button("文件传输") { openFileTransfer(peer) }
                            .disabled(locked || peer.status != .connectable)
                        checkBootAction(peer)
                        if wakeControls != nil, peer.status != .offline {
                            Button("站点") { wakeDevice = peer }
                        }
                        if let openPortMapping {
                            Button("配置 TCP 端口映射…") { openPortMapping(peer) }
                                .disabled(locked || peer.status != .connectable)
                        }
                        Button(QuietDeskText.text("打开接收文件目录"), action: openReceivedFiles)
                            .disabled(locked)
                        if book.available {
                            Divider()
                            Button("编辑设备资料") { editor = peer.bookReference }
                            if let machine = peer.managedMachine {
                                Button("编辑受管机器资料") { editor = .init(.machine, machine.id) }
                            }
                        }
                    } label: {
                        Image(systemName: "ellipsis.circle")
                    }
                    .fixedSize()
                    .accessibilityLabel(QuietDeskText.text("设备工具"))
                }
                .padding(11)
                .background(DeskPalette.cardBackground, in: RoundedRectangle(cornerRadius: 8))
                .overlay { RoundedRectangle(cornerRadius: 8).strokeBorder(DeskPalette.hairline) }
            }
            teamDirectory
        }
    }

    private func deviceHero(_ peer: AccountPeerState) -> some View {
        let available = !locked && peer.status == .connectable
        let title = peer.status == .offline ? "离线" : applicationOnly ? "打开应用" : "进入桌面"
        return VStack(alignment: .leading, spacing: 22) {
            DeskDeviceCard(image: previewImage, title: QuietDeskText.text(title), enabled: available,
                           offline: peer.status == .offline) {
                openAccountDevice(peer)
            } actions: {
                DeskDeviceAction(title: QuietDeskText.text("文件传输"), symbol: "folder") { openFileTransfer(peer) }
                    .disabled(!available)
                if wakeControls != nil {
                    DeskDeviceSeparator()
                    DeskDeviceAction(title: QuietDeskText.text(peer.status == .offline ? "唤醒" : "站点"),
                                     symbol: "power") { wakeDevice = peer }
                }
                if let openPortMapping {
                    DeskDeviceSeparator()
                    DeskDeviceAction(title: QuietDeskText.text("端口映射"), symbol: "point.3.connected.trianglepath.dotted") {
                        openPortMapping(peer)
                    }
                    .disabled(!available)
                }
                DeskDeviceSeparator()
                Menu {
                    checkBootAction(peer)
                    Button(QuietDeskText.text("打开接收文件目录"), action: openReceivedFiles)
                } label: {
                    Image(systemName: "square.grid.2x2").font(.system(size: 15)).frame(width: 42, height: 42)
                }
                .menuStyle(.borderlessButton)
                .menuIndicator(.hidden)
                .frame(width: 48, height: 48)
                .disabled(locked)
                .help(QuietDeskText.text("更多工具"))
                .accessibilityLabel(QuietDeskText.text("更多工具"))
            }
            DeskQuickLaunchSection(
                enabled: available,
                subtitle: applicationOnly ? QuietDeskText.text("当前为独立应用模式") : nil
            ) {
                openAccountDevice(peer)
            }
            VStack(alignment: .leading, spacing: 10) {
                HStack {
                    Text(QuietDeskText.text("我的设备 · 个人空间"))
                        .font(.system(size: 15, weight: .semibold))
                        .accessibilityAddTraits(.isHeader)
                    Spacer()
                    if book.available { AccountBookDeviceMenu(peer: peer) { editor = $0 } }
                }
                HStack(spacing: 12) {
                    DeskSidebarDeviceIcon(symbol: Self.deviceSymbol(peer.platform), active: peer.online || peer.status == .connectable)
                    VStack(alignment: .leading, spacing: 4) {
                        AccountDesktopStatus(peer: peer, fallback: accountDeviceStatus(peer)) { Text($0) }
                        if let details = book.details(peer) {
                            Text(details).font(.footnote).foregroundStyle(DeskPalette.secondary)
                        }
                    }
                    Spacer(minLength: 0)
                    Text(String(peer.nid)).monospacedDigit().textSelection(.enabled)
                        .foregroundStyle(DeskPalette.secondary)
                        .accessibilityLabel(QuietDeskText.text("设备 ID"))
                        .accessibilityValue(String(peer.nid))
                }
                .font(.system(size: 13))
                .padding(14)
                .background(DeskPalette.insetBackground, in: RoundedRectangle(cornerRadius: 7))
                .overlay { RoundedRectangle(cornerRadius: 7).strokeBorder(DeskPalette.hairline).allowsHitTesting(false) }
            }
        }
    }

    nonisolated static func deviceSymbol(_ platform: String) -> String {
        switch platform.lowercased() {
        case "ios": return "ipad"
        case "android": return "iphone"
        case "windows": return "desktopcomputer"
        case "linux": return "terminal"
        default: return "laptopcomputer"
        }
    }

    @ViewBuilder
    private func checkBootAction(_ peer: AccountPeerState) -> some View {
        if WindowsBootCheck(snapshot: account?.snapshot, peer: peer) != nil {
            Button(QuietDeskText.text("检查开机服务")) {
                bootCheck = WindowsBootCheck(snapshot: account?.snapshot, peer: peer)
            }.disabled(locked)
        }
    }

    private func accountDeviceStatus(_ peer: AccountPeerState) -> String {
        guard peer.status == .offline, peer.lastSeen > 0 else { return QuietDeskText.text(peer.status.title) }
        let last = Date(timeIntervalSince1970: Double(peer.lastSeen))
        return QuietDeskText.format("离线 · 最后在线 %@", last.formatted(date: .abbreviated, time: .shortened))
    }

}
