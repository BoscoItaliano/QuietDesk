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
                    if AccountLinePresentation.showsPublicNetworkMode(in: snapshot), let policy = snapshot.publicNetwork {
                        publicNetworkModeSection(policy, in: snapshot)
                    }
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

    private func publicNetworkModeSection(_ policy: AccountPublicNetworkState,
                                          in snapshot: AccountStateSnapshot) -> some View {
        let nodes = AccountLinePresentation.publicNodes(in: snapshot)
        let defaultFixed = AccountLinePresentation.defaultFixedNodeID(in: snapshot)
        let editable = snapshot.phase == .loggedIn && action == nil && policy.allowClientOverride
        return Section {
            Picker("选择模式", selection: Binding(
                get: { policy.mode },
                set: { next in
                    if next == "auto" {
                        run { try await account.setPublicNetworkMode("auto", fixedNodeID: nil) }
                    } else if next == "fixed", let nodeID = defaultFixed {
                        run { try await account.setPublicNetworkMode("fixed", fixedNodeID: nodeID) }
                    }
                }
            )) {
                Text("自动（双端择优）").tag("auto")
                Text("固定节点").tag("fixed")
            }
            .disabled(!editable || (policy.mode != "fixed" && defaultFixed == nil))
            if policy.mode == "fixed" {
                let selectedID = policy.fixedNodeID ?? defaultFixed ?? ""
                Picker("固定公共节点", selection: Binding(
                    get: { selectedID },
                    set: { nodeID in
                        if !nodeID.isEmpty, nodeID != policy.fixedNodeID {
                            run { try await account.setPublicNetworkMode("fixed", fixedNodeID: nodeID) }
                        }
                    }
                )) {
                    ForEach(nodes) { node in
                        if let nodeID = node.nodeID {
                            Text(publicNodeOptionTitle(node)).tag(nodeID)
                        }
                    }
                }
                .disabled(!editable)
            }
            if policy.override && policy.allowClientOverride {
                Button("恢复服务默认") {
                    run { try await account.setPublicNetworkMode("", fixedNodeID: nil) }
                }
                .disabled(snapshot.phase != .loggedIn || action != nil)
            }
        } header: {
            Text("公共网络节点模式")
        } footer: {
            if !policy.allowClientOverride {
                Text("管理员已锁定当前公共网络模式，本机无法修改。")
            } else if policy.mode == "fixed" {
                Text("已固定使用所选公共 Headscale 节点连接，不自动切换到其他公共节点。")
            } else {
                Text("自动模式会结合主控与被控两端的实测延迟与直连质量，优先选择最优公共节点。")
            }
        }
    }

    private func publicNodeOptionTitle(_ node: AccountLineState) -> String {
        var parts = [node.name]
        if let latency = AccountLinePresentation.latencyLabel(node.latencyMs) {
            parts.append(latency)
        } else if node.state == .unavailable {
            parts.append("暂不可用")
        }
        return parts.joined(separator: " · ")
    }

    private func card(_ line: AccountLineState, in snapshot: AccountStateSnapshot) -> some View {
        let title = AccountLinePresentation.stateTitle(line.state)
        let canManage = snapshot.phase == .loggedIn
        let isPinned = snapshot.publicNetwork?.mode == "fixed"
            && line.nodeID != nil && line.nodeID == snapshot.publicNetwork?.fixedNodeID
        return Section {
            LabeledContent("类型", value: AccountLinePresentation.kindTitle(line))
            if isPinned {
                LabeledContent("节点策略", value: "当前固定")
            }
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
            if let latency = AccountLinePresentation.latencyLabel(line.latencyMs) {
                LabeledContent("延迟") {
                    Text(latency).monospacedDigit()
                }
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
