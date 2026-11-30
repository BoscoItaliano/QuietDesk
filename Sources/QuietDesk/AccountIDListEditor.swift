import QuietDeskCore
import SwiftUI

@MainActor
struct AccountIDListEditor: View {
    enum Page: String, CaseIterable {
        case blacklist = "黑名单", whitelist = "白名单", visits = "最近来访"

        var list: AccountIDList? {
            switch self {
            case .blacklist: .blacklist
            case .whitelist: .whitelist
            case .visits: nil
            }
        }
    }

    @ObservedObject var account: AccountModel
    let actions: AccountIDLocalActions
    @Environment(\.dismiss) private var dismiss
    @State private var lists: AccountIDListState?
    @State private var selection: Page = .blacklist
    @State private var showingAdd = false
    @State private var reporting: AccountIDVisit?
    @State private var failure: String?
    @State private var pending: Task<Void, Never>?

    var body: some View {
        VStack(alignment: .leading, spacing: 15) {
            DeskSettingsPageHeading(title: "访问名单与来访",
                detail: "名单用于此设备上的跨账号设备 ID 连接。")
            if let lists {
                Picker("名单模式", selection: Binding(get: { lists.mode }, set: { mode in
                    update { try await actions.setMode(mode) }
                })) {
                    ForEach(AccountIDListMode.allCases, id: \.self) { mode in Text(mode.title).tag(mode) }
                }
                .pickerStyle(.menu)
                .disabled(pending != nil)
                Picker("名单与来访", selection: $selection) {
                    ForEach(Page.allCases, id: \.self) { page in Text(page.rawValue).tag(page) }
                }
                .pickerStyle(.segmented)
                .labelsHidden()
                ScrollView {
                    AccountIDListContents(entries: selection.list.map { lists[$0] } ?? [],
                        list: selection.list, visitors: account.snapshot?.idConnect?.recentVisitors ?? [],
                        canReport: actions.canReport, busy: pending != nil,
                        addFromVisit: addFromVisit,
                        remove: { entry, list in update { try await actions.remove(entry.id, from: list) } },
                        report: { reporting = $0 })
                }
                .frame(minHeight: 205, idealHeight: 305)
            } else if failure == nil {
                ProgressView("正在读取访问名单…").frame(minHeight: 205)
            } else {
                Button("重新读取") { update { try await actions.lists() } }
                    .disabled(pending != nil)
            }
            if let failure {
                Text(failure).font(.caption).foregroundStyle(DeskPalette.amber)
                    .fixedSize(horizontal: false, vertical: true)
            }
            HStack {
                if selection.list != nil, lists != nil {
                    Button("添加条目…") { showingAdd = true }.disabled(pending != nil)
                }
                Spacer()
                Button("完成") { dismiss() }.keyboardShortcut(.cancelAction)
            }
        }
        .padding(24)
        .frame(width: 566)
        .deskSurface()
        .task { update { try await actions.lists() } }
        .onDisappear { pending?.cancel() }
        .onChange(of: actions.isCurrent) { _, current in if !current { dismiss() } }
        .sheet(isPresented: $showingAdd) {
            if let list = selection.list {
                AccountIDListEntryForm(list: list) { target, label in
                    showingAdd = false
                    update { try await actions.add(target, label: label, to: list) }
                } cancel: { showingAdd = false }
            }
        }
        .sheet(item: $reporting) { visit in
            AccountIDReportFlow(subject: visit.deviceName, cancel: { reporting = nil }) { reason in
                try await actions.report(visit: visit.id, reason: reason)
            }
            .padding(24)
            .frame(width: 390)
            .deskSurface()
        }
    }

    private func addFromVisit(_ visit: AccountIDVisit, target: AccountIDListTarget, list: AccountIDList) {
        switch target {
        case .device where list == .blacklist:
            update { try await actions.block(visit: visit.id) }
        case .device:
            update { try await actions.add(target, label: visit.deviceName, to: list) }
        case .account:
            update { try await actions.add(target, label: visit.accountName, to: list) }
        }
    }

    private func update(_ action: @escaping @MainActor () async throws -> AccountIDListState) {
        guard pending == nil else { return }
        failure = nil
        pending = Task {
            defer { pending = nil }
            do {
                let state = try await action()
                try Task.checkCancellation()
                lists = state
            } catch is CancellationError {
                return
            } catch {
                failure = accountIDActionMessage(error, fallback: "访问名单暂时无法更新")
            }
        }
    }
}

struct AccountIDListContents: View {
    let entries: [AccountIDListEntry]
    let list: AccountIDList?
    let visitors: [AccountIDVisit]
    let canReport: Bool
    let busy: Bool
    let addFromVisit: (AccountIDVisit, AccountIDListTarget, AccountIDList) -> Void
    let remove: (AccountIDListEntry, AccountIDList) -> Void
    let report: (AccountIDVisit) -> Void

    var body: some View {
        LazyVStack(alignment: .leading, spacing: 8) {
            if let list {
                if entries.isEmpty { empty("暂无\(list.title)条目") }
                ForEach(entries) { entry in
                    DeskSurfaceCard(padding: 12) {
                        HStack {
                            VStack(alignment: .leading, spacing: 5) {
                                Text(entry.label.isEmpty ? entry.id.title : entry.label).font(.headline).lineLimit(2)
                                if !entry.label.isEmpty { Text(entry.id.title).lineLimit(2) }
                                Text("加入于 \(date(entry.addedAt))")
                            }
                            .font(.caption)
                            Spacer()
                            Button("移除", role: .destructive) { remove(entry, list) }
                                .disabled(busy)
                        }
                    }
                }
            } else {
                if visitors.isEmpty { empty("暂无来访记录") }
                ForEach(visitors) { visit in
                    DeskSurfaceCard(padding: 12) {
                        VStack(alignment: .leading, spacing: 7) {
                            HStack {
                                Text(visit.deviceName).font(.headline).lineLimit(1)
                                Spacer()
                                Text(visit.resultTitle).font(.caption).foregroundStyle(DeskPalette.secondary)
                            }
                            Text("\(visit.accountName) · \(AccountIDListTarget.device(visit.deviceID).title)")
                                .font(.caption).lineLimit(2)
                            Text(date(visit.at)).font(.caption).foregroundStyle(DeskPalette.secondary)
                            HStack {
                                Button("加入黑名单") { addFromVisit(visit, .device(visit.deviceID), .blacklist) }
                                Menu("其他名单操作") {
                                    Button("将此账号加入黑名单") { addFromVisit(visit, .account(visit.accountID), .blacklist) }
                                    Button("将此设备加入白名单") { addFromVisit(visit, .device(visit.deviceID), .whitelist) }
                                    Button("将此账号加入白名单") { addFromVisit(visit, .account(visit.accountID), .whitelist) }
                                }
                                if canReport { Button("举报…") { report(visit) } }
                            }
                            .disabled(busy)
                        }
                    }
                }
            }
        }
    }

    private func date(_ seconds: Int64) -> String {
        Date(timeIntervalSince1970: Double(seconds)).formatted(date: .abbreviated, time: .shortened)
    }

    private func empty(_ title: String) -> some View {
        Text(title).foregroundStyle(DeskPalette.secondary).padding(.vertical, 18)
    }
}

private struct AccountIDListEntryForm: View {
    private enum Kind: String, CaseIterable { case device = "设备 ID", account = "账号 ID" }
    let list: AccountIDList
    let add: (AccountIDListTarget, String?) -> Void
    let cancel: () -> Void
    @State private var kind: Kind = .device
    @State private var identifier = ""
    @State private var label = ""

    private var target: AccountIDListTarget? {
        switch kind {
        case .device: return (try? AccountIDConnection.parseAddress(identifier)).map { .device($0.nid) }
        case .account: return UUID(uuidString: identifier.trimmingCharacters(in: .whitespacesAndNewlines)).map { .account($0) }
        }
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            Text("添加到\(list.title)").font(.headline)
            Picker("类型", selection: $kind) {
                ForEach(Kind.allCases, id: \.self) { value in Text(value.rawValue).tag(value) }
            }
            TextField(kind == .device ? "九位数字设备 ID" : "完整账号 UUID", text: $identifier)
            TextField("备注名（可选）", text: $label)
            HStack {
                Spacer()
                Button("取消", action: cancel).keyboardShortcut(.cancelAction)
                Button("添加") {
                    if let target {
                        let value = label.trimmingCharacters(in: .whitespacesAndNewlines)
                        add(target, value.isEmpty ? nil : value)
                    }
                }
                .disabled(target == nil)
                .keyboardShortcut(.defaultAction)
            }
        }
        .padding(24)
        .frame(width: 394)
        .deskSurface()
    }
}
