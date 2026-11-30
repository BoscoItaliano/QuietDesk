import AppKit
import QuietDeskCore
import SwiftUI

struct AccountNetworkLinesView: View {
    @ObservedObject var account: AccountModel
    @ObservedObject var tailnet: EmbeddedTailnet

    var body: some View {
        if let snapshot = account.snapshot, AccountLinePresentation.showsLines(snapshot) {
            let canManage = snapshot.phase == .loggedIn
            HStack {
                DeskSettingsPageHeading(title: "账号线路")
                Spacer()
                Button("管理个人线路", action: account.openWeb)
                    .buttonStyle(DeskButtonStyle(.secondary))
                    .disabled(!canManage || account.busy)
            }
            if let error = account.actionError ?? account.transportError {
                DeskCalloutBox(message: error, symbol: "exclamationmark.circle", tone: .danger)
            }
            if snapshot.lines.isEmpty {
                Text("暂无账号线路").foregroundStyle(DeskPalette.secondary)
            }
            ForEach(snapshot.lines) { line in
                card(line, in: snapshot, canManage: canManage)
            }
        }
    }

    private func card(_ line: AccountLineState, in snapshot: AccountStateSnapshot, canManage: Bool) -> some View {
        let state = AccountLinePresentation.stateTitle(line.state)
        let notices = AccountLinePresentation.expiryNotices(for: line.id, in: snapshot)
        let waiting = account.lineLogin?.lineID == line.id
        return DeskSurfaceCard {
            VStack(alignment: .leading, spacing: 10) {
                HStack(alignment: .top) {
                    VStack(alignment: .leading, spacing: 4) {
                        Text(line.name).font(.headline).accessibilityAddTraits(.isHeader)
                        Text(AccountLinePresentation.kindTitle(line)).foregroundStyle(DeskPalette.secondary)
                    }
                    Spacer(minLength: 12)
                    Toggle("本机启用", isOn: Binding(
                        get: { line.enabled },
                        set: { account.setLineEnabled(line.id, enabled: $0) }
                    ))
                    .toggleStyle(.switch)
                    .disabled(!canManage || account.busy)
                }
                Text(state).fontWeight(.medium)
                    .foregroundStyle(line.state == .running ? DeskPalette.emerald : DeskPalette.ink)
                if !line.message.isEmpty && line.message != state {
                    Text(line.message).foregroundStyle(DeskPalette.secondary)
                }
                HStack {
                    Text("组网地址")
                    Text(line.ip.isEmpty ? "—" : line.ip)
                        .monospacedDigit().foregroundStyle(DeskPalette.secondary)
                    if !line.ip.isEmpty {
                        Button("复制地址") {
                            NSPasteboard.general.clearContents()
                            NSPasteboard.general.setString(line.ip, forType: .string)
                        }.buttonStyle(DeskButtonStyle(.secondary, compact: true))
                    }
                    Spacer()
                    Text("对端 \(line.peers) 台").foregroundStyle(DeskPalette.secondary)
                }
                if let expiry = line.credentialExpiresAt {
                    LabeledContent("共享密钥到期") {
                        Text(Date(timeIntervalSince1970: TimeInterval(expiry)).formatted(date: .abbreviated, time: .shortened))
                            .foregroundStyle(DeskPalette.secondary)
                    }
                }
                ForEach(notices) { notice in
                    HStack {
                        Label(notice.text, systemImage: "clock.badge.exclamationmark").foregroundStyle(DeskPalette.amber)
                        Spacer()
                        Button("关闭提醒") { account.dismissNotice(notice.id) }
                            .buttonStyle(DeskButtonStyle(.secondary, compact: true))
                            .disabled(account.busy)
                    }
                }
                if let hint = AccountLinePresentation.manualNodeHint(for: line, officialEnabled: tailnet.official.enabled,
                        customControlURL: tailnet.custom.enabled ? tailnet.customControlURL : nil) {
                    Text(hint).font(.system(size: 12)).foregroundStyle(DeskPalette.secondary)
                }
                if waiting {
                    HStack {
                        ProgressView().controlSize(.small)
                        Text("正在等待网页登录…")
                        Button("取消等待", action: account.cancelLineLoginWait)
                            .buttonStyle(DeskButtonStyle(.secondary, compact: true))
                    }
                } else if canManage && AccountLinePresentation.canLogin(line) {
                    Button("网页登录") { account.startLineLogin(line.id) }
                        .buttonStyle(DeskButtonStyle(.secondary))
                        .disabled(account.busy || account.lineLogin != nil)
                }
            }
        }
    }
}
