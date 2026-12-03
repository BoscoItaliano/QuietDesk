import SwiftUI
import QuietDeskCore

struct SessionNotesScope: Hashable {
    let server: String
    let account: UUID
    let device: UUID

    init?(_ snapshot: AccountStateSnapshot?) {
        guard snapshot?.server.features.sessionNotes == true,
              let owner = AccountInstallationBinding(snapshot: snapshot) else { return nil }
        server = owner.serverURL
        account = owner.account
        device = owner.installation
    }

    struct Request: Encodable {
        let action: String
        let session: String?
        let body: String?
    }

    struct Note: Decodable, Identifiable {
        let session: String
        let deviceName: String
        let deviceNid: Int
        let direction: String
        let state: String
        let body: String?
        var id: String { session }
        var incoming: Bool { direction == "incoming" }
    }

    private struct Parameters: Encodable {
        let server: String
        let account: String
        let device: String
        let request: Request
    }

    private struct Response: Decodable {
        let notes: [Note]?
    }

    @MainActor
    func call(_ model: AccountModel, action: String, session: String? = nil, body: String? = nil) async throws -> [Note] {
        guard Self(model.snapshot) == self, !model.busy else { throw CancellationError() }
        let params = Parameters(server: server, account: account.uuidString.lowercased(),
                                device: device.uuidString.lowercased(), request: Request(action: action, session: session, body: body))
        let response = try await model.bridge.call("account.sessionNotes", params: params, as: Response.self)
        guard Self(model.snapshot) == self, !Task.isCancelled, !model.busy else { throw CancellationError() }
        return response.notes ?? []
    }
}

struct SessionNoteConsent: View {
    @ObservedObject var model: AccountModel
    let session: String
    @State private var busy = false
    @State private var status: String?

    var body: some View {
        if let scope = SessionNotesScope(model.snapshot) {
            Button("允许本次会话结束后接收一条留言") {
                busy = true
                Task {
                    defer { busy = false }
                    do {
                        _ = try await scope.call(model, action: "allow", session: session)
                        status = "已开启，可在账号的会后留言中撤销。"
                    } catch is CancellationError { }
                    catch { status = error.localizedDescription }
                }
            }.disabled(busy || model.busy)
            if let status { Text(status).foregroundStyle(.secondary) }
        }
    }
}

struct SessionNotesView: View {
    @ObservedObject var model: AccountModel
    let scope: SessionNotesScope
    @State private var notes: [SessionNotesScope.Note] = []
    @State private var draft = ""
    @State private var selected: String?
    @State private var busy = false
    @State private var status: String?

    var body: some View {
        DisclosureGroup("会后留言") {
            VStack(alignment: .leading, spacing: 8) {
                Text("仅限已授权的设备 ID 会话。留言保存在账号服务，授权与留言最多保留 7 天。")
                    .font(.footnote).foregroundStyle(.secondary)
                Button("刷新留言") { perform("list") }.disabled(busy)
                if notes.isEmpty && !busy { Text("暂无会后留言").foregroundStyle(.secondary) }
                ForEach(notes) { note in
                    VStack(alignment: .leading) {
                        let title = note.incoming ? "来自" : "发往"
                        Text(verbatim: "\(title) \(note.deviceName) · \(note.deviceNid)").fontWeight(.medium)
                        if let body = note.body { Text(verbatim: body).textSelection(.enabled) }
                        HStack {
                            switch note.state {
                            case "allowed":
                                if !note.incoming {
                                    Button("写留言") { draft = ""; selected = note.id }
                                }
                                Button("撤销授权", role: .destructive) { perform("cancel", note.id) }
                            case "pending":
                                if note.incoming { Button("接收留言") { perform("open", note.id) } }
                                else { Text("等待对方接收") }
                                Button("取消留言", role: .destructive) { perform("cancel", note.id) }
                            case "delivered":
                                Text("已接收").foregroundStyle(.secondary)
                                Button("删除双方服务器记录", role: .destructive) { perform("delete", note.id) }
                            default: EmptyView()
                            }
                        }.disabled(busy)
                        if selected == note.id, note.state == "allowed" {
                            TextField("留言内容", text: $draft, axis: .vertical).lineLimit(2...5)
                            HStack {
                                Button("投递至此设备") { perform("send", note.id, draft) }
                                    .disabled(busy || draft.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty || draft.utf8.count > 2048)
                                Button("放弃草稿") { selected = nil; draft = "" }
                            }
                        }
                    }
                }
                if let status { Text(status).foregroundStyle(.secondary) }
            }
            .padding(.vertical, 6)
            .task { await run("list", nil, nil) }
        }.disabled(model.busy)
    }

    private func perform(_ action: String, _ session: String? = nil, _ body: String? = nil) {
        Task { await run(action, session, body) }
    }

    @MainActor
    private func run(_ action: String, _ session: String?, _ body: String?) async {
        guard !busy else { return }
        busy = true
        defer { busy = false }
        do {
            let result = try await scope.call(model, action: action, session: session, body: body)
            if action == "send" { selected = nil; draft = "" }
            if action == "list" {
                notes = result
            } else if action == "open", let opened = result.first {
                if let index = notes.firstIndex(where: { $0.id == opened.id }) { notes[index] = opened }
            } else {
                notes = try await scope.call(model, action: "list")
            }
            if let selected, !notes.contains(where: { $0.id == selected && $0.state == "allowed" }) {
                self.selected = nil
                draft = ""
            }
            status = nil
        } catch is CancellationError { }
        catch { status = error.localizedDescription }
    }
}
