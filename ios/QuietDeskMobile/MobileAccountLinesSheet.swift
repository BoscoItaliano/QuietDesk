#if os(iOS)
import QuietDeskCore
import SwiftUI
import UIKit

struct MobileAccountLinesSheet: View {
    @ObservedObject var account: MobileAccountManager
    @ObservedObject var tailnet: MobileTailnetManager
    @Environment(\.dismiss) private var dismiss
    @Environment(\.openURL) private var openURL
    @State private var action: Task<Void, Never>?
    @State private var actionError: String?
    @State private var lineLogin: AccountLineLoginHandoff?

    var body: some View {
        NavigationStack {
            Form {
                if let error = actionError ?? account.runtimeError {
                    Text(error).foregroundStyle(MobilePalette.danger)
                }
                if let snapshot = account.snapshot, AccountLinePresentation.showsLines(snapshot) {
                    if snapshot.lines.isEmpty {
                        Text("暂无账号线路").foregroundStyle(MobilePalette.muted)
                    }
                    ForEach(snapshot.lines) { line in
                        card(line, in: snapshot)
                    }
                } else {
                    Text("请先登录账号").foregroundStyle(MobilePalette.muted)
                }
            }
            .navigationTitle("账号线路")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { Button("关闭") { dismiss() } }
            }
        }
        .onChange(of: account.snapshot) { _, snapshot in deliverLogin(in: snapshot) }
        .onDisappear {
            action?.cancel()
            lineLogin = nil
        }
    }

    private func card(_ line: AccountLineState, in snapshot: AccountStateSnapshot) -> some View {
        let title = AccountLinePresentation.stateTitle(line.state)
        let canManage = snapshot.phase == .loggedIn
        return Section {
            LabeledContent("类型", value: AccountLinePresentation.kindTitle(line))
            LabeledContent("状态") {
                Text(title).foregroundStyle(line.state == .running ? MobilePalette.success : MobilePalette.muted)
            }
            if !line.message.isEmpty && line.message != title {
                Text(line.message).font(.footnote).foregroundStyle(MobilePalette.muted)
            }
            LabeledContent("组网地址") {
                Text(line.ip.isEmpty ? "—" : line.ip).monospacedDigit()
            }
            if !line.ip.isEmpty {
                Button("复制组网地址") { UIPasteboard.general.string = line.ip }
            }
            LabeledContent("对端数", value: String(line.peers))
            Toggle("本机启用", isOn: Binding(
                get: { line.enabled },
                set: { enabled in run { try await account.setLineEnabled(line.id, enabled: enabled) } }
            ))
            .disabled(!canManage || action != nil)
            if let expiry = line.credentialExpiresAt {
                LabeledContent("共享密钥到期") {
                    Text(Date(timeIntervalSince1970: TimeInterval(expiry)).formatted(date: .abbreviated, time: .shortened))
                }
            }
            ForEach(AccountLinePresentation.expiryNotices(for: line.id, in: snapshot)) { notice in
                Label(notice.text, systemImage: "clock.badge.exclamationmark")
                Button("关闭提醒") { run { try await account.dismissNotice(notice.id) } }
                    .disabled(action != nil)
            }
            if let hint = AccountLinePresentation.manualNodeHint(for: line, officialEnabled: tailnet.officialSnapshot.enabled,
                    customControlURL: tailnet.customSnapshot.enabled ? tailnet.customControlURL : nil) {
                Text(hint).font(.footnote).foregroundStyle(MobilePalette.muted)
            }
            if lineLogin?.lineID == line.id {
                ProgressView("正在等待网页登录…")
                Button("取消等待") { lineLogin = nil }
            } else if canManage && AccountLinePresentation.canLogin(line) {
                Button("网页登录") { startLogin(line.id) }
                    .disabled(action != nil || lineLogin != nil)
            }
        } header: {
            Text(line.name)
        }
    }

    private func startLogin(_ id: String) {
        guard let handoff = AccountLineLoginHandoff(lineID: id, snapshot: account.snapshot) else { return }
        run {
            try await account.startLineLogin(id)
            try Task.checkCancellation()
            lineLogin = handoff
            deliverLogin(in: account.snapshot)
        }
    }

    private func deliverLogin(in snapshot: AccountStateSnapshot?) {
        guard let lineLogin else { return }
        switch lineLogin.state(in: snapshot) {
        case .waiting:
            break
        case .ready(let url):
            self.lineLogin = nil
            openURL(url) { opened in
                if !opened { Task { @MainActor in actionError = "无法打开线路网页登录" } }
            }
        case .finished:
            self.lineLogin = nil
        case .invalidURL:
            self.lineLogin = nil
            actionError = "账号内核返回的线路登录地址无效"
        }
    }

    private func run(_ operation: @escaping @MainActor () async throws -> Void) {
        guard action == nil else { return }
        actionError = nil
        action = Task { @MainActor in
            defer { action = nil }
            do {
                try await operation()
            } catch is CancellationError {
            } catch {
                actionError = error.localizedDescription
            }
        }
    }
}
#endif
