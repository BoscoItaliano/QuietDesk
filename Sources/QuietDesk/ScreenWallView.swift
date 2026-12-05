import AppKit
import Combine
import QuietDeskCore
import SwiftUI

@MainActor
final class ScreenWallModel: ObservableObject {
    @Published private(set) var tiles: [ScreenWallTile] = []
    @Published private(set) var error: String?

    func add(_ peer: AccountPeerState, models: DeskModels) {
        add(title: peer.name, machineID: peer.managedMachine?.id ?? peer.uuid, models: models,
            prepare: { models.viewer.prepareAccountLaunch(peer) },
            control: { [weak models] in _ = models?.connectAccountDevice(peer) })
    }

    func add(_ device: AccountTeamDevice, models: DeskModels) {
        add(title: device.name, machineID: device.machineId, models: models,
            prepare: { models.viewer.prepareTeamLaunch(device) },
            control: { [weak models] in _ = models?.connectTeamDevice(device) })
    }

    private func add(title: String, machineID: UUID, models: DeskModels,
                     prepare: () -> DeskModel.SessionLaunch?, control: @escaping () -> Void) {
        guard tiles.count < ScreenWallStream.maximumDevices else { return }
        guard !tiles.contains(where: { $0.machineID == machineID }) else {
            error = "已添加此设备"
            return
        }
        guard let launch = prepare() else {
            error = models.viewer.connectionError
            return
        }
        error = nil
        let session = DeskModel(mode: .viewer, services: models.services, screenWallViewer: true)
        let tile = ScreenWallTile(title: title, machineID: machineID, session: session,
                                  launchWall: { [weak session] in session?.startLaunchedSession(launch) },
                                  launchControl: control)
        tiles.append(tile)
        tile.start()
    }

    func remove(_ tile: ScreenWallTile) {
        tile.end("已移除")
        tiles.removeAll { $0 === tile }
    }

    func pause() {
        for tile in tiles where tile.session.active || tile.session.working || tile.session.connected {
            tile.end("已暂停 · 重新发起需对方同意")
        }
    }

    func close() {
        pause()
        tiles.removeAll()
        error = nil
    }
}

struct ScreenWallView: View {
    let models: DeskModels
    @ObservedObject private var wall: ScreenWallModel
    @ObservedObject private var account: AccountModel
    @Environment(\.dismiss) private var dismiss
    @State private var showsDirectory = true

    init(models: DeskModels) {
        self.models = models
        _wall = ObservedObject(wrappedValue: models.screenWall)
        _account = ObservedObject(wrappedValue: models.services.account)
    }

    private var full: Bool { wall.tiles.count >= ScreenWallStream.maximumDevices }

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            HStack {
                HStack(spacing: 10) {
                    DeskWorkspaceGlyph(symbol: "rectangle.grid.2x2", size: 40)
                    DeskSettingsPageHeading(
                        title: QuietDeskText.text("屏幕墙"),
                        detail: "\(wall.tiles.count)/\(ScreenWallStream.maximumDevices) 台 · 每台 480 px / 2 fps · 合计 \(wall.tiles.count) Mbps / \(wall.tiles.count * ScreenWallStream.settings.framesPerSecond) fps"
                    )
                }
                Spacer()
                Button(showsDirectory ? "隐藏设备" : "添加设备", systemImage: "plus") { showsDirectory.toggle() }
                    .buttonStyle(DeskButtonStyle(.secondary))
                Button("关闭") { dismiss() }
                    .buttonStyle(DeskButtonStyle(.quiet))
                    .keyboardShortcut(.cancelAction)
            }
            Divider()
            HStack(alignment: .top, spacing: 14) {
                if showsDirectory {
                    ScrollView {
                        VStack(alignment: .leading, spacing: 12) {
                            Text("个人设备").font(.headline).accessibilityAddTraits(.isHeader)
                            ForEach(account.addressBook.ordered((account.snapshot?.devices ?? []).filter { !$0.isSelf })) { peer in
                                HStack {
                                    VStack(alignment: .leading) {
                                        Text(peer.name).lineLimit(2)
                                        Text("\(QuietDeskText.text(peer.online ? "在线" : "离线")) · \(peer.nid)")
                                            .font(.caption).foregroundStyle(.secondary)
                                    }
                                    Spacer()
                                    Button("添加") { wall.add(peer, models: models) }
                                        .accessibilityLabel("添加 \(peer.name)")
                                        .disabled(full || !peer.online || peer.platform.lowercased() != "macos")
                                }
                            }
                            if let scope = AccountTeamScope(account.snapshot) {
                                Divider()
                                AccountTeamDirectory(bridge: account.bridge, scope: scope, disabled: full,
                                    connectTitle: "添加到屏幕墙", currentScope: { AccountTeamScope(account.snapshot) }) {
                                    wall.add($0, models: models)
                                }
                            }
                        }
                        .padding(.trailing, 5)
                    }
                    .frame(width: 215)
                    Divider()
                }
                if wall.tiles.isEmpty {
                    ContentUnavailableView("请添加要观看的 Mac", systemImage: "rectangle.grid.2x2",
                        description: Text("每台设备都需要现场同意。"))
                } else {
                    ScrollView {
                        LazyVGrid(columns: [GridItem(.adaptive(minimum: 195), spacing: 12)], spacing: 12) {
                            ForEach(wall.tiles) { tile in
                                ScreenWallCard(tile: tile, session: tile.session, remove: { wall.remove(tile) })
                            }
                        }
                    }
                }
            }
            if let error = wall.error { Text(error).font(.callout).foregroundStyle(.secondary) }
        }
        .padding(18)
        .frame(minWidth: 760, idealWidth: 980, minHeight: 490, idealHeight: 630)
        .deskSurface()
        .background(ScreenWallWindowFocus { wall.pause() })
        .onDisappear { wall.close() }
        .onReceive(NotificationCenter.default.publisher(for: NSApplication.didResignActiveNotification)) { _ in wall.pause() }
        .onReceive(NSWorkspace.shared.notificationCenter.publisher(for: NSWorkspace.willSleepNotification)) { _ in wall.pause() }
        .onChange(of: account.snapshot?.phase) { _, phase in
            if phase != .loggedIn { wall.close(); dismiss() }
        }
    }
}

private struct ScreenWallCard: View {
    @ObservedObject var tile: ScreenWallTile
    @ObservedObject var session: DeskModel
    let remove: () -> Void

    private func status(at date: Date) -> String {
        if let end = tile.endStatus { return end }
        if let error = session.connectionError { return error }
        if tile.image != nil {
            return tile.isFrameStale(at: date) ? QuietDeskText.text("连接在线 · 画面未更新") : "在线 · 仅观看"
        }
        if session.connected { return "已同意 · 等待画面" }
        return session.status
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 7) {
            ZStack {
                Color.black
                if let image = tile.image {
                    Image(decorative: image, scale: 1).resizable().scaledToFit()
                } else {
                    Image(systemName: "display").foregroundStyle(.white.opacity(0.7)).accessibilityHidden(true)
                }
            }
            .aspectRatio(16 / 9.0, contentMode: .fit)
            .clipShape(.rect(cornerRadius: 6))
            .accessibilityLabel(tile.image == nil ? "无画面" : "远端缩略画面")
            Text(tile.hostName ?? tile.title).font(.headline).lineLimit(1)
            TimelineView(.periodic(from: .now, by: 1)) { context in
                Text(status(at: context.date)).font(.caption).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
            }
            if let lastFrame = tile.lastFrame {
                Text("最后更新 \(lastFrame.formatted(date: .abbreviated, time: .standard))")
                    .font(.caption).foregroundStyle(.secondary)
            }
            HStack {
                if !session.active && !session.working && !session.connected {
                    Button("重新请求", action: tile.start)
                }
                Button("打开控制") {
                    tile.end("已结束观看")
                    tile.launchControl()
                }
                Spacer(minLength: 0)
                Button("移除", systemImage: "xmark", action: remove)
                    .labelStyle(.iconOnly)
                    .accessibilityLabel("移除 \(tile.title)")
            }
        }
        .padding(8)
        .background(DeskPalette.cardBackground, in: .rect(cornerRadius: 9))
        .overlay { RoundedRectangle(cornerRadius: 9).strokeBorder(DeskPalette.hairline).allowsHitTesting(false) }
    }
}

private struct ScreenWallWindowFocus: NSViewRepresentable {
    let onResign: () -> Void

    func makeNSView(context: Context) -> FocusView { FocusView() }
    func updateNSView(_ view: FocusView, context: Context) { view.onResign = onResign }

    final class FocusView: NSView {
        var onResign: (() -> Void)?
        private var observation: AnyCancellable?

        override func viewDidMoveToWindow() {
            super.viewDidMoveToWindow()
            observation = window.map { window in
                NotificationCenter.default.publisher(for: NSWindow.didResignKeyNotification, object: window)
                    .sink { [weak self] _ in self?.onResign?() }
            }
        }
    }
}
