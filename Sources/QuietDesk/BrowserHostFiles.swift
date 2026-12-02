import AppKit
import Foundation
import QuietDeskCore

@MainActor
final class BrowserHostFiles: ObservableObject {
    private static let chunkSize = 12 * 1024
    private static let sizeLimit: Int64 = 1 << 30

    private final class Transfer {
        let id: String
        let name: String
        let size: Int64
        let sending: Bool
        var offset: Int64 = 0
        var accepted = false
        var handle: FileHandle?
        var temporaryDirectory: URL?
        var destination: URL?

        init(id: String, name: String, size: Int64, sending: Bool) {
            self.id = id
            self.name = name
            self.size = size
            self.sending = sending
        }
    }

    @Published private(set) var status = ""
    @Published private(set) var busy = false
    @Published private(set) var awaitingSave = false
    private var transfer: Transfer?
    private var panel: NSSavePanel?
    var send: ((BrowserCollaboration) -> Void)?

    func chooseSource() {
        guard !busy else { return }
        let picker = NSOpenPanel()
        picker.canChooseDirectories = false
        picker.allowsMultipleSelection = false
        panel = picker
        busy = true
        picker.begin { [weak self] result in
            guard let self, self.panel === picker else { return }
            self.panel = nil
            self.busy = false
            if result == .OK, let url = picker.url { self.offer(url) }
        }
    }

    func offer(_ url: URL) {
        guard !busy, let send else { return }
        do {
            let name = url.lastPathComponent
            let invalidName = CharacterSet.controlCharacters.union(CharacterSet(charactersIn: "/\\:"))
            let values = try url.resourceValues(forKeys: [.isRegularFileKey, .fileSizeKey])
            guard values.isRegularFile == true, let size = values.fileSize,
                  size >= 0, size <= Self.sizeLimit, name.utf8.count <= 255,
                  name.rangeOfCharacter(from: invalidName) == nil else {
                throw DeskError.invalid("请选择文件名有效且不超过 1 GiB 的普通文件")
            }
            let next = Transfer(id: UUID().uuidString, name: name, size: Int64(size), sending: true)
            next.handle = try FileHandle(forReadingFrom: url)
            transfer = next
            busy = true
            status = "等待网页接收 \(next.name)"
            send(.init(feature: "files", action: "offer", grant: "", text: next.name, id: next.id, size: next.size))
        } catch {
            status = error.localizedDescription
        }
    }

    func chooseDestination() {
        guard awaitingSave, let transfer, panel == nil else { return }
        let picker = NSSavePanel()
        panel = picker
        picker.nameFieldStringValue = transfer.name
        picker.begin { [weak self] result in
            guard let self, self.panel === picker else { return }
            self.panel = nil
            if result == .OK, let url = picker.url { self.accept(url) }
            else { self.cancel() }
        }
    }

    func accept(_ destination: URL) {
        guard awaitingSave, let transfer else { return }
        do {
            let directory = try FileManager.default.url(for: .itemReplacementDirectory,
                in: .userDomainMask, appropriateFor: destination, create: true)
            transfer.temporaryDirectory = directory
            let partial = directory.appendingPathComponent("incoming")
            try Data().write(to: partial, options: .withoutOverwriting)
            transfer.handle = try FileHandle(forWritingTo: partial)
            transfer.destination = destination
            awaitingSave = false
            status = "正在接收 \(transfer.name)"
            reply("accept", transfer)
        } catch {
            fail(error)
        }
    }

    func cancel() {
        if let transfer { reply("cancel", transfer) }
        reset("文件传输已取消")
    }

    func reset(_ message: String = "") {
        let previous = transfer
        transfer = nil
        let picker = panel
        panel = nil
        picker?.cancel(nil)
        try? previous?.handle?.close()
        if let directory = previous?.temporaryDirectory {
            try? FileManager.default.removeItem(at: directory)
        }
        awaitingSave = false
        busy = false
        status = message
    }

    func receive(_ message: BrowserCollaboration) {
        guard let id = message.id else { return }
        if message.action == "offer" {
            if busy {
                send?(.init(feature: "files", action: "cancel", grant: "", id: id))
            } else if let name = message.text, let size = message.size {
                transfer = Transfer(id: id, name: name, size: size, sending: false)
                busy = true
                awaitingSave = true
                status = "网页请求发送 \(name)（\(ByteCountFormatter.string(fromByteCount: size, countStyle: .file))）"
            }
            return
        }
        guard let transfer, transfer.id == id else { return }
        do {
            switch message.action {
            case "cancel":
                reset("对方取消了文件传输")
            case "accept" where transfer.sending && !transfer.accepted:
                transfer.accepted = true
                try sendNext(transfer)
            case "ack" where transfer.sending && transfer.accepted && message.offset == transfer.offset:
                try sendNext(transfer)
            case "chunk" where !transfer.sending && message.offset == transfer.offset:
                guard let handle = transfer.handle, let data = message.bytes,
                      Int64(data.count) <= transfer.size - transfer.offset else {
                    throw DeskError.invalid("文件分块与接收状态不符")
                }
                try handle.write(contentsOf: data)
                transfer.offset += Int64(data.count)
                reply("ack", transfer, offset: transfer.offset)
            case "finish" where !transfer.sending && transfer.offset == transfer.size:
                guard let handle = transfer.handle, let directory = transfer.temporaryDirectory,
                      let destination = transfer.destination else { return }
                try handle.close()
                transfer.handle = nil
                let partial = directory.appendingPathComponent("incoming")
                guard rename(partial.path, destination.path) == 0 else {
                    throw DeskError.system("无法保存接收的文件", errno)
                }
                reply("complete", transfer)
                reset("已保存 \(transfer.name)")
            case "complete" where transfer.sending && transfer.handle == nil:
                reset("对方已保存 \(transfer.name)")
            default:
                fail(DeskError.invalid("文件传输状态已失效"))
            }
        } catch {
            fail(error)
        }
    }

    private func sendNext(_ transfer: Transfer) throws {
        guard let handle = transfer.handle else { return }
        if transfer.offset == transfer.size {
            try handle.close()
            transfer.handle = nil
            reply("finish", transfer)
            return
        }
        let count = Int(min(Int64(Self.chunkSize), transfer.size - transfer.offset))
        guard let data = try handle.read(upToCount: count), !data.isEmpty else {
            throw DeskError.invalid("读取失败，源文件可能已变化")
        }
        let offset = transfer.offset
        transfer.offset += Int64(data.count)
        reply("chunk", transfer, offset: offset, bytes: data)
    }

    private func reply(_ action: String, _ transfer: Transfer, offset: Int64? = nil, bytes: Data? = nil) {
        send?(.init(feature: "files", action: action, grant: "", id: transfer.id, offset: offset, bytes: bytes))
    }

    private func fail(_ error: Error) {
        if let transfer { reply("cancel", transfer) }
        reset(error.localizedDescription)
    }
}
