#if os(iOS)
import PhotosUI
import QuietDeskCore
import SwiftUI
import UIKit
import UniformTypeIdentifiers

struct MobileSessionClipboardPage: View {
    @ObservedObject var session: MobileViewerSession
    @State private var outgoingText = ""
    @State private var showingFileImporter = false
    @State private var exportingFiles = false
    @State private var exportStatus: String?
    @State private var selectedPhotoItem: PhotosPickerItem?

    var body: some View {
        VStack(alignment: .leading, spacing: 14) {
            Text(QuietDeskText.text("按需剪贴板与文件传输（零后台读取）"))
                .font(.subheadline).foregroundStyle(MobilePalette.Session.secondary)
            SessionCard {
                TextField(QuietDeskText.text("输入要发送到远端的文字"), text: $outgoingText)
                    .padding(.horizontal, 20).frame(minHeight: 56)
                SessionDivider()
                SessionRow(title: "发送上方文字") {
                    guard !outgoingText.isEmpty else { return }
                    session.pushClipboardText(outgoingText)
                    outgoingText = ""
                }.disabled(outgoingText.isEmpty || !session.permitsSessionOperation(.clipboardToHost))
                SessionDivider()
                SessionRow(title: "发送本机剪贴板") {
                    if let image = UIPasteboard.general.image, let png = image.pngData() {
                        session.pushClipboardPNG(png)
                    } else if let text = UIPasteboard.general.string, !text.isEmpty {
                        session.pushClipboardText(text)
                    }
                }.disabled(!session.permitsSessionOperation(.clipboardToHost))
                SessionDivider()
                SessionRow(title: "拉取远端剪贴板",
                           value: session.remoteClipboardManifest.map { $0.kind == .png ? "远端已复制图片" : "远端已复制文字" }) {
                    session.pullRemoteClipboard()
                }.disabled(!session.permitsSessionOperation(.clipboardToViewer))
                if let text = session.lastReceivedClipboardText {
                    SessionDivider()
                    Text(text).font(.caption).lineLimit(4).padding()
                    SessionRow(title: "写入本机剪贴板") { UIPasteboard.general.string = text }
                }
                if let png = session.lastReceivedClipboardPNG, let image = UIImage(data: png) {
                    SessionDivider()
                    Image(uiImage: image).resizable().scaledToFit().frame(maxHeight: 120)
                    SessionRow(title: "保存图片到本机剪贴板") { UIPasteboard.general.image = image }
                }
            }
            SessionCard {
                SessionRow(title: "选择文件发送到远端…", symbol: "paperplane") { showingFileImporter = true }
                SessionDivider()
                PhotosPicker(selection: $selectedPhotoItem, matching: .images) {
                    SessionRow(title: "从相册选择图片作为文件发送…", symbol: "photo")
                }
                .buttonStyle(.plain)
            }
            .disabled(!session.permitsSessionOperation(.filesToHost))
            if let status = exportStatus ?? session.clipboardStatusMessage {
                Text(QuietDeskText.text(status)).font(.caption).foregroundStyle(MobilePalette.Session.secondary)
            }
            if !session.savedFileURLs.isEmpty {
                SessionCard {
                    SessionRow(title: "导出已接收文件…", symbol: "square.and.arrow.up",
                               value: QuietDeskText.count(session.savedFileURLs.count, key: "%lld 项")) { exportingFiles = true }
                }
            }
        }
        .sheet(isPresented: $exportingFiles) {
            MobileSessionDocumentExport(urls: session.savedFileURLs) { saved in
                exportingFiles = false
                exportStatus = saved ? "已导出文件" : "已取消导出"
            }
        }
        .onChange(of: selectedPhotoItem) { _, item in
            guard let item else { return }
            Task {
                if let data = try? await item.loadTransferable(type: Data.self),
                   let image = UIImage(data: data), let png = image.pngData() {
                    session.pushClipboardPNG(png)
                }
            }
        }
        .fileImporter(isPresented: $showingFileImporter, allowedContentTypes: [.item],
                      allowsMultipleSelection: true) { result in
            guard case .success(let urls) = result, !urls.isEmpty else { return }
            let temporary = FileManager.default.temporaryDirectory
                .appendingPathComponent("quietdesk-outgoing-\(UUID().uuidString)", isDirectory: true)
            try? FileManager.default.createDirectory(at: temporary, withIntermediateDirectories: true)
            var copied: [URL] = []
            for url in urls {
                let accessed = url.startAccessingSecurityScopedResource()
                defer { if accessed { url.stopAccessingSecurityScopedResource() } }
                let destination = temporary.appendingPathComponent(url.lastPathComponent)
                if (try? FileManager.default.copyItem(at: url, to: destination)) != nil {
                    copied.append(destination)
                }
            }
            if !copied.isEmpty { session.sendFiles(copied) }
        }
    }
}
#endif
