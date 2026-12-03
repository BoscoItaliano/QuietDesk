import AppKit
import SwiftUI
import QuietDeskCore

@MainActor
func chooseFileTransferFolder() async -> URL? {
    let panel = NSOpenPanel()
    panel.canChooseFiles = false
    panel.canChooseDirectories = true
    panel.resolvesAliases = false
    panel.prompt = "选择文件夹"
    guard await panel.begin() == .OK else { return nil }
    return panel.url?.standardizedFileURL
}

struct FileCenterView: View {
    @ObservedObject var models: DeskModels
    @ObservedObject var account: AccountModel
    @ObservedObject var manager: FileTransferManager
    @ObservedObject var viewer: DeskModel
    @ObservedObject var host: DeskModel
    @Environment(\.openWindow) private var openWindow
    @State private var targetID: UUID?
    @State private var selectedSessionID: UUID?
    @State private var showingDistribution = false
    @State private var historyMessage: String?

    private var target: ConnectionRecord? {
        models.arrangedConnections.first { $0.id == targetID }
    }

    private var history: [FileTransferHistoryEntry] {
        manager.history.filter { $0.owner == nil || $0.owner == account.fileTransferHistoryOwner }
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 14) {
            HStack {
                Picker("设备", selection: $targetID) {
                    Text("选择已保存设备").tag(UUID?.none)
                    ForEach(models.arrangedConnections) { record in
                        Text(ConnectionEntryPresentation.title(record)).tag(Optional(record.id))
                    }
                }
                Button("打开文件传输") {
                    if let target { models.openFileTransfer(target) }
                }
                .disabled(target == nil)
                Button("选择本机文件夹…") {
                    guard let target else { return }
                    Task { @MainActor in
                        if let folder = await chooseFileTransferFolder() { models.openScopedFileTransfer(target, folder: folder) }
                    }
                }
                .disabled(target.map { !viewer.hasFileTransferPairing(for: $0) } ?? true)
                Spacer()
                Button("批量分发…") { showingDistribution = true }
            }

            if !host.distributionApprovals.isEmpty {
                FileDistributionApprovalsView(host: host)
            }

            if let error = historyMessage ?? manager.historyError {
                Text(error).foregroundStyle(DeskPalette.coral)
            }

            HSplitView {
                List(selection: $selectedSessionID) {
                    ForEach(manager.sessions.filter { $0.target.recoveryOwner == nil || $0.target.recoveryOwner == account.fileTransferHistoryOwner }) { session in
                        VStack(alignment: .leading) {
                            Text(session.title)
                            if session.isDistribution {
                                Text("分发 · " + session.connectionLabel).font(.caption).lineLimit(1)
                            }
                            if let folder = session.localFolder {
                                Text(folder.path).lineLimit(1).truncationMode(.middle).font(.caption)
                            }
                        }
                        .tag(session.id)
                    }
                    ForEach(history) { entry in
                        VStack(alignment: .leading) {
                            Text(entry.title)
                            Text(entry.tasks.contains { !$0.state.finished } ? "已中断 · 待复核" : (entry.tasks.isEmpty ? "目录映射" : "传输历史"))
                                .font(.caption)
                        }
                        .tag(entry.id)
                    }
                }
                .frame(minWidth: 155, idealWidth: 215)
                if let session = manager.session(selectedSessionID),
                   session.target.recoveryOwner == nil || session.target.recoveryOwner == account.fileTransferHistoryOwner {
                    VStack(alignment: .leading) {
                        if session.isDistribution {
                            HStack {
                                Text(session.connectionLabel).lineLimit(2)
                                Spacer()
                                if case .disconnected = session.connection,
                                   session.tasks.contains(where: { !$0.state.finished && $0.state != .interrupted }) {
                                    Button(session.tasks.contains(where: \.cancelling) ? "重试清理" : "重试此设备") {
                                        session.startAll()
                                    }
                                }
                            }
                        } else {
                            Button("打开设备文件窗口") {
                                openWindow(id: "file-transfer", value: manager.focus(session))
                            }
                        }
                        if let error = session.recoveryError { Text(error).foregroundStyle(DeskPalette.coral) }
                        FileTransferQueueView(session: session)
                    }
                    .padding(.leading, 8)
                } else if let entry = history.first(where: { $0.id == selectedSessionID }) {
                    VStack(alignment: .leading) {
                        HStack {
                            Button("复核并打开任务") {
                                if let id = models.reviewFileTransfer(entry) {
                                    selectedSessionID = id
                                    historyMessage = nil
                                } else { historyMessage = "当前账号或连接记录无法核对此设备" }
                            }
                            Button("移除记录") { manager.removeHistory(entry.id) }
                        }
                        if let folder = entry.folder { Text(folder.path).lineLimit(1) }
                        if let mapping = entry.mapping { Text(mapping).lineLimit(1) }
                        List(entry.tasks) { item in
                            HStack { Text(item.name); Spacer(); Text(item.state.label) }
                        }
                    }
                    .padding(.leading, 8)
                } else {
                    ContentUnavailableView("选择文件传输会话", systemImage: "folder")
                }
            }
        }
        .padding(16)
        .frame(minWidth: 980, minHeight: 420)
        .sheet(isPresented: $showingDistribution) {
            FileDistributionSheet(models: models, manager: manager, viewer: viewer) { id in
                selectedSessionID = id
                showingDistribution = false
            }
        }
    }
}

struct FileDistributionApprovalsView: View {
    @ObservedObject var host: DeskModel
    @State private var choosingDestination = false

    var body: some View {
        VStack(alignment: .leading, spacing: 7) {
            Text("接收批量分发").font(.headline)
            ScrollView {
                ForEach(host.distributionApprovals) { approval in
                    HStack {
                        VStack(alignment: .leading) {
                            Text(approval.request.clientName.isEmpty ? "已配对设备" : approval.request.clientName)
                            Text(approval.approvedPath ?? approval.request.destination ?? "选择接收文件夹")
                                .font(.caption)
                                .lineLimit(1)
                                .truncationMode(.middle)
                        }
                        Spacer()
                        if approval.respond != nil {
                            Text("对方申报 \(approval.request.itemCount) 项")
                            Button("拒绝") { host.respondToDistribution(approval.id, path: nil) }
                            if let path = approval.request.destination {
                                Button("批准到此文件夹") { host.respondToDistribution(approval.id, path: path) }
                            } else {
                                Button("选择目录并批准…") {
                                    choosingDestination = true
                                    Task { @MainActor in
                                        defer { choosingDestination = false }
                                        if let folder = await chooseFileTransferFolder() {
                                            host.respondToDistribution(approval.id, path: folder.path)
                                        }
                                    }
                                }
                                .disabled(choosingDestination)
                            }
                        } else {
                            if approval.approvedPath == nil { ProgressView().controlSize(.small) }
                            Button(approval.approvedPath == nil ? "撤回" : "撤销批准") {
                                host.revokeDistribution(approval.id)
                            }
                        }
                    }
                    .padding(.vertical, 3)
                }
            }
            .frame(maxHeight: 136)
        }
    }
}

private struct FileDistributionSheet: View {
    @ObservedObject var models: DeskModels
    @ObservedObject var manager: FileTransferManager
    @ObservedObject var viewer: DeskModel
    let done: (UUID?) -> Void
    @State private var folder: URL?
    @State private var sources: [URL] = []
    @State private var selected: Set<UUID> = []
    @State private var error: String?
    @State private var choosing = false

    private var records: [ConnectionRecord] { models.arrangedConnections }

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            Text("批量分发").font(.headline)
            HStack {
                Button("选择本机范围…") {
                    choosing = true
                    Task { @MainActor in
                        defer { choosing = false }
                        guard let next = await chooseFileTransferFolder() else { return }
                        folder = next
                        sources = []
                        error = nil
                    }
                }
                Text(folder?.path ?? "请选择本机文件夹").lineLimit(1).truncationMode(.middle)
            }
            HStack {
                Button("选择要发送的项目…", action: chooseSources).disabled(folder == nil)
                Text(sources.isEmpty ? "请选择文件或文件夹" : "\(sources.count) 项")
                    .help(sources.map(\.lastPathComponent).joined(separator: "\n"))
            }
            List {
                ForEach(records) { record in
                    Toggle(isOn: Binding(get: { selected.contains(record.id) }, set: {
                        if $0 { selected.insert(record.id) }
                        else { selected.remove(record.id) }
                    })) {
                        VStack(alignment: .leading) {
                            Text(ConnectionEntryPresentation.title(record))
                            Text(destinationLabel(record)).font(.caption).lineLimit(1).truncationMode(.middle)
                        }
                    }
                    .toggleStyle(.checkbox)
                    .disabled(!viewer.hasFileTransferPairing(for: record))
                }
            }
            if let error { Text(error).foregroundStyle(DeskPalette.coral) }
            HStack {
                Spacer()
                Button("取消") { done(nil) }.keyboardShortcut(.cancelAction)
                Button("排队并请求批准") {
                    guard let folder else { return }
                    let ids = models.distributeFiles(sources, folder: folder, records: records.filter { selected.contains($0.id) })
                    done(ids.first)
                }
                .keyboardShortcut(.defaultAction)
                .disabled(sources.isEmpty || !records.contains(where: { selected.contains($0.id) }) || choosing)
            }
        }
        .padding(18)
        .frame(width: 580, height: 430)
    }

    private func destinationLabel(_ record: ConnectionRecord) -> String {
        guard viewer.hasFileTransferPairing(for: record) else { return "需要已配对的设备" }
        if let folder, let target = try? viewer.fileTransferTarget(for: record),
           let path = manager.mapping(for: target, folder: folder) { return path }
        return "由接收端选择文件夹"
    }

    private func chooseSources() {
        guard let folder else { return }
        choosing = true
        Task { @MainActor in
            defer { choosing = false }
            let panel = NSOpenPanel()
            panel.directoryURL = folder
            panel.canChooseDirectories = true
            panel.allowsMultipleSelection = true
            panel.resolvesAliases = false
            guard await panel.begin() == .OK else { return }
            let paths = panel.urls.map(\.standardizedFileURL)
            let prefix = folder.path.hasSuffix("/") ? folder.path : folder.path + "/"
            guard paths.count <= 1_000, paths.allSatisfy({ $0.path.hasPrefix(prefix) && $0.path != folder.path }) else {
                error = "请选择授权文件夹内的项目，每次最多 1000 项"
                return
            }
            sources = paths
            error = nil
        }
    }
}
