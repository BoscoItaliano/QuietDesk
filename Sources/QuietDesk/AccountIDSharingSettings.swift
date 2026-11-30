import AppKit
import QuietDeskCore
import SwiftUI

struct AccountIDSharingSettings: View {
    @ObservedObject var account: AccountModel
    @State private var codeVisible = false
    @State private var password = ""
    @State private var showingPassword = false
    @State private var listEditor: AccountIDLocalActions?

    var body: some View {
        if let snapshot = account.snapshot, snapshot.phase == .loggedIn, let state = snapshot.idConnect,
           let device = try? AccountAddress(nid: snapshot.device.nid) {
            DeskSettingsGroup(title: "设备 ID 与验证码") {
                DeskSettingsRow(title: "设备 ID") {
                    Text(device.displayName).font(.system(.body, design: .monospaced))
                    Button("复制") { copy(String(device.nid)) }
                        .accessibilityLabel("复制设备 ID")
                }
                TimelineView(.periodic(from: .now, by: 1)) { context in
                    if state.lockedUntil > Int64(context.date.timeIntervalSince1970) {
                        Text("多次验证失败，已锁定至 \(Date(timeIntervalSince1970: Double(state.lockedUntil)).formatted(date: .omitted, time: .shortened))")
                            .foregroundStyle(DeskPalette.secondary)
                            .padding(.vertical, 8)
                    } else if state.available, !state.code.isEmpty, state.verify != .fixed {
                        DeskSettingsRow(title: "临时验证码") {
                            Text(codeVisible ? state.code : String(repeating: "•", count: state.code.count))
                                .font(.system(.body, design: .monospaced))
                            Button(codeVisible ? "隐藏" : "显示") { codeVisible.toggle() }
                            Button("复制") { copy(state.code) }.accessibilityLabel("复制临时验证码")
                            Button("刷新") { account.refreshIDConnectCode() }.disabled(account.busy)
                        }
                    }
                }
                if !state.available, !state.reason.isEmpty {
                    Text(state.reason).foregroundStyle(DeskPalette.secondary).padding(.vertical, 8)
                }
                Divider()
                Picker("谁可以连接本机", selection: Binding(get: { state.permission },
                    set: { account.updateIDConnect(.init(permission: $0)) })) {
                    Text("同账号直连，其他人凭 ID + 验证码").tag(AccountIDConnectState.Permission.all)
                    Text("其他人验证后还需本机点同意").tag(AccountIDConnectState.Permission.confirm)
                    Text("仅同账号").tag(AccountIDConnectState.Permission.accountOnly)
                    Text("全部禁止").tag(AccountIDConnectState.Permission.none)
                }.padding(.vertical, 4)
                AccountIDPolicyPicker(title: "验证方式", selected: state.verify, state: state, field: .verify,
                    values: AccountIDConnectState.Verify.allCases, label: { $0.title }) {
                    account.updateIDConnect(.init(verify: $0))
                }
                AccountIDPolicyPicker(title: "验证码形态", selected: state.codeStyle, state: state, field: .codeStyle,
                    values: AccountIDConnectState.CodeStyle.allCases, label: { $0.title }) {
                    account.updateIDConnect(.init(codeStyle: $0))
                }
                AccountIDPolicyPicker(title: "验证码更新", selected: state.rotate, state: state, field: .rotate,
                    values: AccountIDConnectState.Rotate.allCases, label: { $0.title }) {
                    account.updateIDConnect(.init(rotate: $0))
                }
                DeskSettingsRow(title: "固定密码", detail: state.hasPassword ? "已设置" : "未设置") {
                    Button(state.hasPassword ? "更改" : "设置") { showingPassword = true }
                        .disabled(state.allowsFixedPassword == false)
                    if state.hasPassword {
                        Button("清除", role: .destructive) { account.saveIDConnectPassword("") }
                    }
                }
                if state.allowsFixedPassword == false, let restriction = state.restriction(.verify, "fixed") {
                    Text(restriction.reason).font(.caption).foregroundStyle(DeskPalette.secondary)
                }
                if SystemScreenLock().unavailableReason == nil {
                    Toggle("非同账号会话结束后自动锁屏", isOn: Binding(get: { state.lockAfterSession },
                        set: { account.updateIDConnect(.init(lockAfterSession: $0)) }))
                        .padding(.vertical, 4)
                }
                if let mode = state.listMode, let actions = AccountIDLocalActions(account: account) {
                    DeskSettingsRow(title: "访问名单", detail: mode.title) {
                        Button("管理名单与来访") { listEditor = actions }
                    }
                }
                if let error = account.actionError {
                    Text(error).font(.caption).foregroundStyle(DeskPalette.amber).padding(.vertical, 6)
                }
            }
            .disabled(account.busy)
            .onChange(of: state.codeIssuedAt) { _, _ in codeVisible = false }
            .onChange(of: state.allowsFixedPassword) { _, allowed in if allowed == false { showingPassword = false } }
            .onDisappear { codeVisible = false; showingPassword = false; password = ""; listEditor = nil }
            .sheet(item: $listEditor) { actions in
                AccountIDListEditor(account: account, actions: actions)
            }
            .sheet(isPresented: $showingPassword, onDismiss: { password = "" }) {
                let minimum = state.minFixedPassword ?? 8
                VStack(alignment: .leading, spacing: 14) {
                    Text("设置固定密码").font(.headline)
                    SecureField("至少 \(minimum) 个字符", text: $password)
                        .textContentType(.newPassword)
                    HStack {
                        Spacer()
                        Button("取消") { showingPassword = false }.keyboardShortcut(.cancelAction)
                        Button("保存") {
                            let newPassword = password
                            showingPassword = false
                            password = ""
                            account.saveIDConnectPassword(newPassword)
                        }.disabled(!Self.meetsMinimum(password, state: state))
                            .keyboardShortcut(.defaultAction)
                    }
                }
                .padding(24)
                .frame(width: 360)
            }
        }
    }

    static func meetsMinimum(_ password: String, state: AccountIDConnectState) -> Bool {
        password.trimmingCharacters(in: .whitespacesAndNewlines).unicodeScalars.count >= (state.minFixedPassword ?? 8)
    }

    private func copy(_ text: String) {
        NSPasteboard.general.clearContents()
        NSPasteboard.general.setString(text, forType: .string)
    }
}
