import QuietDeskCore
import SwiftUI

struct DeskAccountIdentity: View {
    let peer: AccountPeerState
    @ObservedObject var book: AccountAddressBook

    var body: some View {
        let isOnline = peer.status == .connectable || peer.online
        DeskDeviceIdentity(
            name: book.title(peer),
            status: QuietDeskText.text(peer.windowsUnattended == true && peer.status == .connectable ? "开机无人值守" : isOnline ? "在线" : "离线"),
            active: peer.status == .connectable,
            pending: peer.online && peer.status != .connectable
        )
    }
}

struct AccountDeviceSection: View {
    let devices: [AccountPeerState]
    @ObservedObject var book: AccountAddressBook
    @State private var editor: AccountDeviceReference?
    @State private var wakeDevice: AccountPeerState?
    @State private var bootCheck: WindowsBootCheck?
    @State private var moreToolsPeer: AccountPeerState?
    let locked: Bool
    let openAccountDevice: (AccountPeerState) -> Void
    let openFileTransfer: (AccountPeerState) -> Void
    let openReceivedFiles: () -> Void
    let openPortMapping: ((AccountPeerState) -> Void)?
    var openViewOnly: ((AccountPeerState) -> Void)? = nil
    var openTerminal: ((AccountPeerState) -> Void)? = nil
    var openScreenWall: (() -> Void)? = nil
    var openDiscovery: (() -> Void)? = nil
    var openIDConnect: (() -> Void)? = nil
    var openNewConnection: (() -> Void)? = nil
    var openOptions: (() -> Void)? = nil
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
        .sheet(item: $moreToolsPeer) { peer in
            accountMoreToolsSheet(peer)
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
                DeskDeviceSeparator()
                DeskDeviceAction(title: QuietDeskText.text("观看模式"), symbol: "play.rectangle") {
                    if let openViewOnly { openViewOnly(peer) }
                    else { openAccountDevice(peer) }
                }
                .disabled(!available)
                DeskDeviceSeparator()
                DeskDeviceAction(title: QuietDeskText.text("终端"), symbol: "terminal") {
                    if let openTerminal { openTerminal(peer) }
                    else { openAccountDevice(peer) }
                }
                .disabled(!available)
                DeskDeviceSeparator()
                DeskDeviceAction(title: QuietDeskText.text("端口映射"), symbol: "point.3.connected.trianglepath.dotted") {
                    openPortMapping?(peer)
                }
                .disabled(!available || openPortMapping == nil)
                DeskDeviceSeparator()
                Button {
                    moreToolsPeer = peer
                } label: {
                    Image(systemName: "square.grid.2x2")
                        .font(.system(size: 15))
                        .frame(width: 48, height: 48)
                        .contentShape(Rectangle())
                }
                .frame(width: 52, height: 48)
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
        }
    }

    private func accountMoreToolsSheet(_ peer: AccountPeerState) -> some View {
        let columns = [GridItem(.flexible(), spacing: 10), GridItem(.flexible(), spacing: 10)]
        return VStack(alignment: .leading, spacing: 14) {
            HStack(alignment: .top) {
                VStack(alignment: .leading, spacing: 3) {
                    Text(QuietDeskText.text("更多工具"))
                        .font(.system(size: 16, weight: .semibold))
                        .foregroundStyle(DeskPalette.ink)
                    HStack(spacing: 6) {
                        Text(book.title(peer))
                        Text("·")
                        Text(String(peer.nid)).monospacedDigit()
                    }
                    .font(.system(size: 12))
                    .foregroundStyle(DeskPalette.secondary)
                }
                Spacer(minLength: 8)
            }

            LazyVGrid(columns: columns, spacing: 10) {
                if let service = allPeers.first(where: {
                    $0.representedBy == peer.id && $0.windowsUnattended == true && !$0.isSelf && $0.status == .connectable
                }) {
                    accountToolCard("开机无人值守", detail: "输入无人值守安全密码", symbol: "lock.shield") {
                        moreToolsPeer = nil
                        openAccountDevice(service)
                    }
                    .disabled(locked)
                }
                if let openScreenWall {
                    accountToolCard("屏幕墙", detail: "同时监看多台设备", symbol: "rectangle.grid.2x2") {
                        moreToolsPeer = nil
                        openScreenWall()
                    }
                }
                if let openDiscovery {
                    accountToolCard("局域网扫描", detail: "发现同一网络内的设备", symbol: "dot.radiowaves.left.and.right") {
                        moreToolsPeer = nil
                        openDiscovery()
                    }
                    .disabled(locked)
                }
                if let openIDConnect {
                    accountToolCard("设备 ID 连接", detail: "输入设备 ID 快速远控", symbol: "person.text.rectangle") {
                        moreToolsPeer = nil
                        openIDConnect()
                    }
                    .disabled(locked)
                }
                if wakeControls != nil {
                    accountToolCard(
                        peer.status == .offline ? "远程唤醒 / 站点" : "站点与唤醒",
                        detail: "管理站点电源与远端唤醒",
                        symbol: "power"
                    ) {
                        moreToolsPeer = nil
                        wakeDevice = peer
                    }
                }
                if let openNewConnection {
                    accountToolCard("新建连接", detail: "通过地址或邀请添加", symbol: "plus.circle") {
                        moreToolsPeer = nil
                        openNewConnection()
                    }
                    .disabled(locked)
                }
                if let openOptions {
                    accountToolCard("连接选项", detail: "画质、编码与默认策略", symbol: "slider.horizontal.3") {
                        moreToolsPeer = nil
                        openOptions()
                    }
                    .disabled(locked)
                }
                accountToolCard("接收文件目录", detail: "在访达中打开已接收文件", symbol: "folder") {
                    moreToolsPeer = nil
                    openReceivedFiles()
                }
                .disabled(locked)
                if book.available {
                    accountToolCard("设备资料与备注", detail: "编辑设备名称与分组信息", symbol: "pencil") {
                        moreToolsPeer = nil
                        editor = peer.bookReference
                    }
                }
                if WindowsBootCheck(snapshot: account?.snapshot, peer: peer) != nil {
                    accountToolCard("检查开机服务", detail: "核验 Windows 无人值守服务", symbol: "checkmark.shield") {
                        moreToolsPeer = nil
                        bootCheck = WindowsBootCheck(snapshot: account?.snapshot, peer: peer)
                    }
                    .disabled(locked)
                }
            }

            Divider()
            HStack {
                Spacer()
                Button(QuietDeskText.text("关闭")) {
                    moreToolsPeer = nil
                }
                .buttonStyle(DeskButtonStyle(.secondary))
                .keyboardShortcut(.cancelAction)
            }
        }
        .padding(20)
        .frame(width: 520)
        .background(DeskPalette.cardBackground)
    }

    private func accountToolCard(_ title: String, detail: String, symbol: String, action: @escaping () -> Void) -> some View {
        Button(action: action) {
            HStack(spacing: 10) {
                Image(systemName: symbol)
                    .font(.system(size: 15, weight: .medium))
                    .foregroundStyle(DeskPalette.accent)
                    .frame(width: 30, height: 30)
                    .background(DeskPalette.selection, in: RoundedRectangle(cornerRadius: 7, style: .continuous))
                VStack(alignment: .leading, spacing: 2) {
                    Text(QuietDeskText.text(title))
                        .font(.system(size: 13, weight: .medium))
                        .foregroundStyle(DeskPalette.ink)
                        .lineLimit(1)
                    Text(QuietDeskText.text(detail))
                        .font(.system(size: 11))
                        .foregroundStyle(DeskPalette.secondary)
                        .lineLimit(1)
                }
                Spacer(minLength: 0)
            }
            .padding(.horizontal, 12)
            .padding(.vertical, 10)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(DeskPalette.insetBackground, in: RoundedRectangle(cornerRadius: 9, style: .continuous))
            .overlay {
                RoundedRectangle(cornerRadius: 9, style: .continuous)
                    .strokeBorder(DeskPalette.hairline, lineWidth: 1)
            }
            .contentShape(RoundedRectangle(cornerRadius: 9, style: .continuous))
        }
        .buttonStyle(.plain)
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
