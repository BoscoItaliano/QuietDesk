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
    @ObservedObject var manager: FileTransferManager
    @ObservedObject var viewer: DeskModel
    @Environment(\.openWindow) private var openWindow
    @State private var targetID: UUID?
    @State private var selectedSessionID: UUID?

    private var target: ConnectionRecord? {
        models.arrangedConnections.first { $0.id == targetID }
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
            }

            HSplitView {
                List(selection: $selectedSessionID) {
                    ForEach(manager.sessions) { session in
                        VStack(alignment: .leading) {
                            Text(session.title)
                            if let folder = session.localFolder {
                                Text(folder.path).lineLimit(1).truncationMode(.middle).font(.caption)
                            }
                        }
                        .tag(session.id)
                    }
                }
                .frame(minWidth: 155, idealWidth: 215)
                if let session = manager.session(selectedSessionID) {
                    VStack(alignment: .leading) {
                        Button("打开设备文件窗口") {
                            openWindow(id: "file-transfer", value: manager.focus(session))
                        }
                        FileTransferQueueView(session: session)
                    }
                    .padding(.leading, 8)
                } else {
                    ContentUnavailableView("选择文件传输会话", systemImage: "folder")
                }
            }
        }
        .padding(16)
        .frame(minWidth: 980, minHeight: 420)
    }
}
