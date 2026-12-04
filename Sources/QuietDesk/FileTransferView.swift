import AppKit
import SwiftUI
import UniformTypeIdentifiers
import QuietDeskCore

struct FileTransferView: View {
    @ObservedObject var session: FileTransferWindowSession

    var body: some View {
        VStack(spacing: 12) {
            header
            if session.localFolder != nil { mapping }
            HSplitView {
                FileBrowserPane(session: session, pane: .local)
                    .padding(.trailing, 4)
                FileBrowserPane(session: session, pane: .remote)
                    .padding(.leading, 4)
            }
            .frame(minHeight: 200)
            FileTransferQueueView(session: session)
                .frame(minHeight: 145, idealHeight: 225, maxHeight: 260)
        }
        .padding(16)
        .frame(minWidth: 860, minHeight: 560)
        .background(DeskPalette.canvasBackground)
        .foregroundStyle(DeskPalette.ink)
        .navigationTitle("文件传输 · " + session.title)
    }

    private var mapping: some View {
        HStack {
            if let path = session.mappedRemotePath {
                Button("前往映射目录") { session.navigate(.remote, to: path) }
                    .disabled(!session.connection.ready)
                    .help(path)
                Button("移除映射", action: session.clearMapping)
            }
            Spacer()
            Button("将当前远端目录保存为映射", action: session.saveMapping)
                .disabled(!session.connection.ready || session.remote.path.isEmpty || session.remote.busy || session.remote.error != nil)
        }
        .font(.callout)
    }

    private var header: some View {
        HStack(spacing: 12) {
            HStack(spacing: 8) {
                DeskPillBadge(text: "本机", symbol: "desktopcomputer", tint: DeskPalette.accent)
                Text(Host.current().localizedName ?? "本机").font(.headline).lineLimit(1)
            }
            .frame(maxWidth: .infinity, alignment: .leading)

            HStack(spacing: 7) {
                sendButton(.local)
                sendButton(.remote)
            }
            remoteStatus
                .frame(maxWidth: .infinity, alignment: .trailing)
        }
        .padding(.horizontal, 3)
    }

    private func sendButton(_ pane: FileTransferPane) -> some View {
        let target = session.browser(pane == .local ? .remote : .local)
        let help = !session.connection.ready ? "请先连接远端"
            : target.path.isEmpty ? "请先打开接收侧的文件夹"
            : session.canSend(pane) ? (pane == .local ? "发送到远端当前文件夹" : "发送到本机当前文件夹")
            : "请先选择要发送的文件或文件夹"
        return Button { session.enqueue(from: pane) } label: {
            HStack(spacing: 6) {
                if pane == .remote { Image(systemName: "arrow.left") }
                Text("发送")
                if pane == .local { Image(systemName: "arrow.right") }
            }
            .frame(minWidth: 53)
        }
        .buttonStyle(DeskButtonStyle(.primary, compact: true))
        .disabled(!session.canSend(pane))
        .help(help)
        .accessibilityLabel(pane == .local ? "发送至远端" : "发送至本机")
    }

    @ViewBuilder
    private var remoteStatus: some View {
        switch session.connection {
        case let .connected(remote, route):
            HStack(spacing: 7) {
                Text(remote.hostName).font(.headline).lineLimit(1)
                    .help(remote.platform + " · " + remote.scopeTitle)
                DeskPillBadge(text: route.components(separatedBy: " · ").first ?? route, tint: DeskPalette.accent)
                    .help(route)
                DeskPillBadge(text: "远端", symbol: "circle.fill", tint: DeskPalette.emerald)
            }
        case .connecting, .awaitingApproval:
            HStack(spacing: 7) {
                Text(session.title).lineLimit(1)
                ProgressView().controlSize(.small)
                DeskPillBadge(text: "正在连接", tint: DeskPalette.amber)
            }
        case .disconnected(let reason):
            HStack(spacing: 7) {
                Text(session.title).lineLimit(1)
                DeskPillBadge(text: "未连接", symbol: "circle.fill", tint: DeskPalette.coral)
                Button("重连", action: session.reconnect)
                    .buttonStyle(DeskButtonStyle(.secondary, compact: true))
            }
            .help(reason)
        }
    }
}

private struct FileBrowserPane: View {
    private static let rowDragType = "com.quietdesk.file-center-rows"
    private enum Prompt: String, Identifiable {
        case path, folder
        var id: String { rawValue }
    }

    @ObservedObject var session: FileTransferWindowSession
    let pane: FileTransferPane
    @State private var prompt: Prompt?
    @State private var text = ""
    @State private var dropTargeted = false
    @FocusState private var inputFocused: Bool

    private var state: FileTransferBrowserState { session.browser(pane) }
    private var available: Bool { pane == .local || session.connection.ready }
    private var canCreate: Bool { available && !state.path.isEmpty && !state.busy }

    var body: some View {
        DeskSurfaceCard(padding: 0) {
            VStack(spacing: 0) {
                navigation
                    .padding(8)
                Divider()
                columns
                Divider()
                if let error = session.finderDropErrors[pane] {
                    Text(error)
                        .font(.caption)
                        .foregroundStyle(DeskPalette.coral)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .padding(8)
                }
                fileRows
                if state.listing?.truncated == true {
                    Text("目录项目过多，当前仅显示部分内容")
                        .font(.caption)
                        .foregroundStyle(DeskPalette.amber)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .padding(8)
                }
            }
            .clipShape(RoundedRectangle(cornerRadius: 10))
        }
        .frame(minWidth: 365, maxWidth: .infinity, maxHeight: .infinity)
        .contentShape(Rectangle())
        .onDrop(of: [Self.rowDragType, UTType.fileURL.identifier], isTargeted: $dropTargeted, perform: acceptDrop)
        .overlay {
            if dropTargeted && session.canDrop(into: pane, at: state.path, finder: true) {
                RoundedRectangle(cornerRadius: 10).strokeBorder(DeskPalette.accent, lineWidth: 2)
                    .allowsHitTesting(false)
            }
        }
        .sheet(item: $prompt) { action in editor(action) }
    }

    private func acceptDrop(_ providers: [NSItemProvider]) -> Bool {
        let directory = state.path
        if let provider = providers.first(where: { $0.hasItemConformingToTypeIdentifier(Self.rowDragType) }) {
            guard session.canDrop(into: pane, at: directory, finder: false) else { return false }
            provider.loadDataRepresentation(forTypeIdentifier: Self.rowDragType) { data, _ in
                guard let data, let drag = try? JSONDecoder().decode(FileTransferRowDrag.self, from: data) else { return }
                Task { @MainActor in session.dropRows(drag, into: pane, at: directory) }
            }
            return true
        }
        let fileType = UTType.fileURL.identifier
        let files = providers.filter { $0.hasItemConformingToTypeIdentifier(fileType) }
        guard !files.isEmpty, session.canDrop(into: pane, at: directory, finder: true) else { return false }
        let loads = files.map { provider in
            AsyncStream<URL> { stream in
                provider.loadDataRepresentation(forTypeIdentifier: fileType) { data, _ in
                    if let data, let url = URL(dataRepresentation: data, relativeTo: nil) { stream.yield(url) }
                    stream.finish()
                }
            }
        }
        Task {
            var urls: [URL] = []
            for load in loads {
                for await url in load { urls.append(url) }
            }
            await session.dropFinderFiles(urls, into: pane, at: directory)
        }
        return true
    }

    private var navigation: some View {
        HStack(spacing: 3) {
            icon("chevron.left", "返回", enabled: available && state.canGoBack) { session.goBack(pane) }
            icon("arrow.up", "上一级", enabled: available && state.canGoUp) { session.goUp(pane) }
            icon("arrow.clockwise", "刷新", enabled: available && !state.busy) { session.refresh(pane) }
            icon("folder.badge.plus", "新建文件夹", enabled: canCreate) { show(.folder) }
            Menu {
                Button("此电脑") { session.navigate(pane, to: "") }
                ForEach(state.quickLocations) { entry in
                    Button { session.navigate(pane, to: entry.path) } label: {
                        Label(entry.name, systemImage: symbol(entry))
                    }
                }
                Divider()
                Button("输入路径…") { show(.path) }
            } label: {
                Label(state.path.isEmpty ? "此电脑" : state.path,
                      systemImage: state.path.isEmpty ? "desktopcomputer" : "folder")
                    .font(.system(size: 12))
                    .lineLimit(1)
                    .truncationMode(.middle)
                    .frame(maxWidth: .infinity, alignment: .leading)
            }
            .menuStyle(.borderlessButton)
            .padding(.leading, 2)
            .disabled(!available)
            .help(state.path.isEmpty ? "选择位置或输入路径" : state.path)
            if state.busy { ProgressView().controlSize(.small) }
        }
    }

    private var columns: some View {
        HStack(spacing: 7) {
            checkbox("全选", selected: !state.entries.isEmpty && state.selectedPaths.count == state.entries.count) {
                session.selectAll(pane, selected: $0)
            }
            .disabled(state.entries.isEmpty || !available)
            sortHeader(.name)
                .frame(maxWidth: .infinity, alignment: .leading)
            sortHeader(.modified).frame(width: 90, alignment: .leading)
            sortHeader(.type).frame(width: 65, alignment: .leading)
            sortHeader(.size).frame(width: 58, alignment: .trailing)
        }
        .font(.system(size: 11, weight: .semibold))
        .foregroundStyle(DeskPalette.secondary)
        .padding(.horizontal, 9)
        .frame(height: 29)
        .background(DeskPalette.insetBackground)
    }

    @ViewBuilder
    private var fileRows: some View {
        if !available && pane == .remote {
            switch session.connection {
            case .disconnected(let reason):
                paneNotice(reason, icon: "bolt.horizontal.circle")
            default:
                paneNotice("正在连接远端…", icon: "network")
            }
        } else if let error = state.error {
            VStack(alignment: .leading, spacing: 0) {
                Text(error)
                    .font(.caption)
                    .foregroundStyle(DeskPalette.coral)
                    .padding(8)
                if state.entries.isEmpty { Spacer(minLength: 0) }
                else { fileScroll }
            }
        } else if state.entries.isEmpty && !state.busy {
            paneNotice("此文件夹为空", icon: "folder")
        } else {
            fileScroll
        }
    }

    private var fileScroll: some View {
        ScrollView {
            LazyVStack(spacing: 0) {
                ForEach(state.sortedEntries) { entry in
                    selectableRow(entry)
                }
            }
            .padding(.vertical, 3)
        }
        .frame(maxHeight: .infinity)
    }

    private func paneNotice(_ title: String, icon: String) -> some View {
        VStack(spacing: 8) {
            Image(systemName: icon).font(.system(size: 21))
            Text(title).font(.system(size: 12)).multilineTextAlignment(.center)
        }
        .foregroundStyle(DeskPalette.secondary)
        .padding(14)
        .frame(maxWidth: .infinity, maxHeight: .infinity)
    }

    private func row(_ entry: FileBrowserEntry) -> some View {
        HStack(spacing: 7) {
            HStack(spacing: 6) {
                Image(systemName: symbol(entry))
                    .foregroundStyle(entry.kind == .file ? DeskPalette.secondary : DeskPalette.accent)
                    .accessibilityHidden(true)
                Text(entry.name).lineLimit(1).truncationMode(.middle)
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            Text(formatDate(entry.modifiedAt)).frame(width: 90, alignment: .leading)
            Text(entry.typeLabel).lineLimit(1).frame(width: 65, alignment: .leading)
            Text(entry.kind == .file ? fileBytes(entry.size) : "--")
                .lineLimit(1).frame(width: 58, alignment: .trailing)
        }
        .contentShape(Rectangle())
        .onTapGesture {
            let flags = NSEvent.modifierFlags
            session.select(pane, path: entry.path, extending: flags.contains(.shift), toggling: flags.contains(.command))
        }
        .simultaneousGesture(TapGesture(count: 2).onEnded {
            if entry.kind != .file, NSEvent.modifierFlags.intersection([.command, .shift]).isEmpty {
                session.navigate(pane, to: entry.path)
            }
        })
    }

    private func selectableRow(_ entry: FileBrowserEntry) -> some View {
        let selected = state.selectedPaths.contains(entry.path)
        return HStack(spacing: 7) {
            checkbox("选择 " + entry.name, selected: selected) { _ in session.toggle(pane, path: entry.path) }
            if entry.kind == .volume {
                row(entry)
            } else {
                row(entry).onDrag {
                    let provider = NSItemProvider()
                    if let drag = session.makeRowDrag(pane, entry: entry),
                       let data = try? JSONEncoder().encode(drag) {
                        provider.registerDataRepresentation(forTypeIdentifier: Self.rowDragType, visibility: .ownProcess) { completion in
                            completion(data, nil)
                            return nil
                        }
                    }
                    return provider
                }
            }
        }
        .font(.system(size: 11.5))
        .padding(.horizontal, 9)
        .frame(height: 29)
        .background(selected ? DeskPalette.selection : .clear)
        .contentShape(Rectangle())
        .contextMenu {
            Button(pane == .local ? "发送至对端" : "下载至本机") { session.enqueue(from: pane, entry: entry) }
                .disabled(!session.canSend(pane, entry: entry))
            if entry.kind != .file || pane == .local {
                Button("打开") {
                    if entry.kind != .file { session.navigate(pane, to: entry.path) }
                    else { NSWorkspace.shared.open(URL(fileURLWithPath: entry.path)) }
                }
            }
            Button("新建文件夹…") { show(.folder) }.disabled(!canCreate)
            if pane == .local {
                Button("在 Finder 中显示") { revealFile(entry.path) }
            }
        }
        .help(entry.path)
    }

    private func sortHeader(_ column: FileTransferBrowserState.Sort) -> some View {
        Button {
            session.sort(pane, by: column)
        } label: {
            HStack(spacing: 3) {
                Text(column.rawValue)
                if state.sort == column {
                    Image(systemName: state.ascending ? "chevron.up" : "chevron.down")
                        .font(.system(size: 8, weight: .semibold))
                        .accessibilityHidden(true)
                }
            }
        }
        .buttonStyle(.plain)
        .disabled(state.busy)
        .accessibilityValue(state.sort == column ? (state.ascending ? "升序" : "降序") : "")
    }

    private func checkbox(_ title: String, selected: Bool, change: @escaping (Bool) -> Void) -> some View {
        Toggle(title, isOn: Binding(get: { selected }, set: change))
            .toggleStyle(.checkbox)
            .labelsHidden()
            .controlSize(.small)
            .frame(width: 18)
            .accessibilityLabel(title)
    }

    private func symbol(_ entry: FileBrowserEntry) -> String {
        switch entry.kind {
        case .volume: "externaldrive"
        case .directory: "folder.fill"
        case .file: "doc"
        }
    }

    private func icon(_ image: String, _ title: String, enabled: Bool, action: @escaping () -> Void) -> some View {
        Button(action: action) { Image(systemName: image) }
            .buttonStyle(DeskButtonStyle(.quiet, compact: true))
            .help(title)
            .accessibilityLabel(title)
            .disabled(!enabled)
    }

    private func show(_ action: Prompt) {
        text = action == .path ? state.path : ""
        prompt = action
    }

    private func editor(_ action: Prompt) -> some View {
        VStack(alignment: .leading, spacing: 13) {
            Text(action == .path ? "输入路径" : "新建文件夹").font(.headline)
            TextField(action == .path ? "/用户/名称/目录" : "文件夹名称", text: $text)
                .textFieldStyle(.roundedBorder)
                .focused($inputFocused)
            HStack {
                Spacer()
                Button("取消") { prompt = nil }.keyboardShortcut(.cancelAction)
                Button(action == .path ? "前往" : "新建") {
                    let value = text
                    prompt = nil
                    if action == .path { session.navigate(pane, to: value) }
                    else { session.createFolder(pane, name: value) }
                }
                .keyboardShortcut(.defaultAction)
                .disabled(action == .folder && text.isEmpty)
            }
        }
        .padding(20)
        .frame(width: 385)
        .onAppear { inputFocused = true }
    }
}

struct FileTransferQueueView: View {
    @ObservedObject var session: FileTransferWindowSession

    var body: some View {
        DeskSurfaceCard(padding: 0) {
            VStack(spacing: 0) {
                HStack(spacing: 7) {
                    Text("传输列表").font(.system(size: 14, weight: .semibold))
                    Text("\(session.tasks.count) 个任务").font(.caption).foregroundStyle(DeskPalette.secondary)
                    Spacer()
                    action("全部开始", "play", enabled: session.tasks.contains { $0.state.canStart || $0.state == .queued },
                           run: session.startAll)
                    action("全部暂停", "pause", enabled: session.tasks.contains { $0.state.canPause }, run: session.pauseAll)
                    action("全部取消", "xmark.circle", enabled: session.tasks.contains { !$0.state.finished && $0.state != .interrupted && !$0.cancelling },
                           run: session.cancelAll)
                    action("清除完结任务", "trash", enabled: session.tasks.contains { $0.state.finished }, run: session.clearFinished)
                }
                .padding(.horizontal, 10)
                .padding(.vertical, 7)
                Divider()
                HStack(spacing: 9) {
                    Text("名称").frame(maxWidth: .infinity, alignment: .leading)
                    Text("状态").frame(width: 148, alignment: .leading)
                    Text("大小").frame(width: 64, alignment: .trailing)
                    Text("发送路径").frame(maxWidth: .infinity, alignment: .leading)
                    Text("接收路径").frame(maxWidth: .infinity, alignment: .leading)
                    Text("操作").frame(width: 89, alignment: .leading)
                }
                .font(.system(size: 11, weight: .semibold))
                .foregroundStyle(DeskPalette.secondary)
                .padding(.horizontal, 10)
                .frame(height: 29)
                .background(DeskPalette.insetBackground)
                Divider()
                if session.tasks.isEmpty {
                    Text(session.isDistribution ? "没有分发任务" : "勾选本机或远端文件后点击上方「发送」开始互传，无需开启远程桌面控制")
                        .font(.system(size: 12))
                        .foregroundStyle(DeskPalette.secondary)
                        .padding(8)
                        .frame(maxWidth: .infinity, maxHeight: .infinity)
                } else {
                    ScrollView {
                        LazyVStack(spacing: 0) {
                            ForEach(session.tasks) { item in
                                row(item)
                                Divider().padding(.horizontal, 10)
                            }
                        }
                    }
                    .frame(maxHeight: .infinity)
                }
            }
            .clipShape(RoundedRectangle(cornerRadius: 10))
        }
    }

    private func action(_ title: String, _ icon: String, enabled: Bool, run: @escaping () -> Void) -> some View {
        Button(action: run) { Label(title, systemImage: icon) }
            .buttonStyle(DeskButtonStyle(.secondary, compact: true))
            .disabled(!enabled)
    }

    private func row(_ item: FileTransferTaskItem) -> some View {
        HStack(spacing: 9) {
            Label(item.name, systemImage: item.isDirectory ? "folder" : (item.direction == .upload ? "arrow.up.doc" : "arrow.down.doc"))
                .lineLimit(1)
                .frame(maxWidth: .infinity, alignment: .leading)
                .help(item.name)
            status(item).frame(width: 148, alignment: .leading)
            Text(fileBytes(item.totalBytes)).lineLimit(1).monospacedDigit().frame(width: 64, alignment: .trailing)
            path(item.sourcePath)
            path(item.destinationPath)
            HStack(spacing: 1) {
                if item.state.canPause && !item.cancelling {
                    icon("pause", "暂停") { session.pause(item.id) }
                }
                if item.state.canStart && !item.cancelling {
                    icon("play", "开始或继续") { session.start(item.id) }
                }
                if item.state == .interrupted {
                    icon("play", item.cancelling ? "复核并继续清理" : "复核并继续") { session.resumeInterrupted(item.id) }
                }
                if !item.state.finished && item.state != .interrupted && !item.cancelling {
                    icon("xmark.circle", "取消") { session.cancel(item.id) }
                }
                if item.state == .completed && item.direction == .download {
                    icon("folder", "在 Finder 中显示") { revealFile(item.destinationPath) }
                }
                if item.state.finished || item.state == .interrupted {
                    icon("trash", "移除") { session.remove(item.id) }
                }
            }
            .frame(width: 89, alignment: .leading)
        }
        .font(.system(size: 11.5))
        .padding(.horizontal, 10)
        .frame(minHeight: 35)
    }

    @ViewBuilder
    private func status(_ item: FileTransferTaskItem) -> some View {
        if item.state == .transferring && !item.cancelling {
            let fraction = item.totalBytes > 0 ? min(1, Double(item.transferredBytes) / Double(item.totalBytes)) : 0
            VStack(alignment: .leading, spacing: 3) {
                ProgressView(value: fraction).controlSize(.small).tint(DeskPalette.accent)
                HStack {
                    Text(fraction.formatted(.percent.precision(.fractionLength(0))))
                    Spacer()
                    Text(fileBytes(UInt64(max(0, min(item.speedBytesPerSecond, Double(Int64.max - 4096))))) + "/s")
                }
                .font(.caption).monospacedDigit().foregroundStyle(DeskPalette.secondary)
            }
        } else {
            let waitingToCancel = item.cancelling && item.direction == .upload && !session.connection.ready
            let label = waitingToCancel ? "等待远端上线后取消" : item.cancelling ? "正在取消…" : item.state.label
            Text(label).lineLimit(1).help(label)
                .foregroundStyle(item.state == .completed ? DeskPalette.emerald : DeskPalette.secondary)
        }
    }

    private func path(_ value: String) -> some View {
        Text(value)
            .lineLimit(1)
            .truncationMode(.middle)
            .foregroundStyle(DeskPalette.secondary)
            .frame(maxWidth: .infinity, alignment: .leading)
            .help(value)
    }

    private func icon(_ image: String, _ title: String, action: @escaping () -> Void) -> some View {
        Button(action: action) { Image(systemName: image) }
            .buttonStyle(DeskButtonStyle(.quiet, compact: true))
            .help(title)
            .accessibilityLabel(title)
    }
}

private let transferDateFormatter: DateFormatter = {
    let formatter = DateFormatter()
    formatter.dateFormat = "yyyy年MM月dd日"
    return formatter
}()

private func formatDate(_ seconds: Double?) -> String {
    guard let seconds, abs(seconds) <= 253_402_300_799 else { return "--" }
    return transferDateFormatter.string(from: Date(timeIntervalSince1970: seconds))
}

private func fileBytes(_ bytes: UInt64) -> String {
    ByteCountFormatter.string(fromByteCount: Int64(clamping: bytes), countStyle: .file)
}

private func revealFile(_ path: String) {
    NSWorkspace.shared.activateFileViewerSelecting([URL(fileURLWithPath: path)])
}
