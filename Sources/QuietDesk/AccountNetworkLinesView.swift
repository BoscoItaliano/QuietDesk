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
            if AccountLinePresentation.showsPublicNetworkMode(in: snapshot), let policy = snapshot.publicNetwork {
                publicNetworkModeCard(policy, in: snapshot, canManage: canManage)
            }
            if snapshot.lines.isEmpty {
                Text("暂无账号线路").foregroundStyle(DeskPalette.secondary)
            }
            ForEach(snapshot.lines) { line in
                card(line, in: snapshot, canManage: canManage)
            }
            if AccountLinePresentation.showsPlatformRelays(snapshot), let nodes = snapshot.platformRelays {
                DeskSectionHeading(title: "平台中继", detail: "账号服务提供的中继节点。被控设备只登记在其中一个节点，主控经该节点连接。")
                if let warning = AccountLinePresentation.relayWarning(nodes) {
                    DeskCalloutBox(message: warning, symbol: "exclamationmark.triangle", tone: .warning)
                }
                DeskCalloutBox(message: "本机开关只影响本机：停用后本机不会在该节点登记，也不会经它连接其他设备。停用本机已登记的节点会让本机重新登记，经平台中继连入本机的现有连接都会中断。")
                ForEach(nodes) { node in
                    relayCard(node, in: snapshot, canManage: canManage)
                }
            }
        }
    }

    private func relayCard(_ node: AccountPlatformRelayState, in snapshot: AccountStateSnapshot, canManage: Bool) -> some View {
        let subtitle = ["平台中继", node.region ?? "", node.id].filter { !$0.isEmpty }.joined(separator: " · ")
        return DeskSurfaceCard {
            VStack(alignment: .leading, spacing: 10) {
                HStack(alignment: .top) {
                    VStack(alignment: .leading, spacing: 4) {
                        HStack(spacing: 8) {
                            Text(node.name).font(.headline).accessibilityAddTraits(.isHeader)
                            if node.registered == true {
                                Text("本机已登记")
                                    .font(.system(size: 11, weight: .medium))
                                    .padding(.horizontal, 6)
                                    .padding(.vertical, 2)
                                    .background(DeskPalette.accent.opacity(0.14), in: Capsule())
                                    .foregroundStyle(DeskPalette.accent)
                            }
                        }
                        Text(subtitle).foregroundStyle(DeskPalette.secondary)
                    }
                    Spacer(minLength: 12)
                    Toggle("本机启用", isOn: Binding(
                        get: { node.enabled },
                        set: { account.setPlatformRelayEnabled(node.id, enabled: $0) }
                    ))
                    .toggleStyle(.switch)
                    .disabled(!canManage || account.busy)
                }
                HStack {
                    Text(AccountLinePresentation.relayTitle(node)).fontWeight(.medium)
                        .foregroundStyle(node.enabled && node.state == "ready" ? DeskPalette.emerald : DeskPalette.ink)
                    if !node.enabled {
                        Text("本机已停用此节点").foregroundStyle(DeskPalette.secondary)
                    }
                }
                HStack(alignment: .firstTextBaseline) {
                    Text("登记设备")
                    Text(AccountLinePresentation.registeredPeers(node.id, in: snapshot)).foregroundStyle(DeskPalette.secondary)
                }
            }
        }
    }

    private func publicNetworkModeCard(_ policy: AccountPublicNetworkState, in snapshot: AccountStateSnapshot,
                                       canManage: Bool) -> some View {
        let nodes = AccountLinePresentation.publicNodes(in: snapshot)
        let defaultFixed = AccountLinePresentation.defaultFixedNodeID(in: snapshot)
        let editable = canManage && !account.busy && policy.allowClientOverride
        return DeskSurfaceCard {
            VStack(alignment: .leading, spacing: 10) {
                HStack {
                    Text("公共网络节点模式").font(.headline).accessibilityAddTraits(.isHeader)
                    Spacer()
                    if policy.override && policy.allowClientOverride {
                        Button("恢复服务默认") {
                            account.setPublicNetworkMode("", fixedNodeID: nil)
                        }
                        .buttonStyle(DeskButtonStyle(.secondary, compact: true))
                        .disabled(!canManage || account.busy)
                    }
                }
                Picker("公共网络节点模式", selection: Binding(
                    get: { policy.mode },
                    set: { next in
                        if next == "auto" {
                            account.setPublicNetworkMode("auto", fixedNodeID: nil)
                        } else if next == "fixed", let nodeID = defaultFixed {
                            account.setPublicNetworkMode("fixed", fixedNodeID: nodeID)
                        }
                    }
                )) {
                    Text("自动（双端择优）").tag("auto")
                    Text("固定节点").tag("fixed")
                }
                .pickerStyle(.segmented)
                .labelsHidden()
                .disabled(!editable || (policy.mode != "fixed" && defaultFixed == nil))

                if policy.mode == "fixed" {
                    let selectedID = policy.fixedNodeID ?? defaultFixed ?? ""
                    Picker("固定公共节点", selection: Binding(
                        get: { selectedID },
                        set: { nodeID in
                            if !nodeID.isEmpty, nodeID != policy.fixedNodeID {
                                account.setPublicNetworkMode("fixed", fixedNodeID: nodeID)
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

                Text(publicNetworkModeHint(policy))
                    .font(.system(size: 12))
                    .foregroundStyle(DeskPalette.secondary)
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

    private func publicNetworkModeHint(_ policy: AccountPublicNetworkState) -> String {
        if !policy.allowClientOverride {
            return "管理员已锁定当前公共网络模式，本机无法修改。"
        }
        if policy.mode == "fixed" {
            return "已固定使用所选公共 Headscale 节点连接，不自动切换到其他公共节点。"
        }
        return "自动模式会结合主控与被控两端的实测延迟与直连质量，自动优先选择最优公共节点。"
    }

    private func card(_ line: AccountLineState, in snapshot: AccountStateSnapshot, canManage: Bool) -> some View {
        let state = AccountLinePresentation.stateTitle(line.state)
        let notices = AccountLinePresentation.expiryNotices(for: line.id, in: snapshot)
        let waiting = account.lineLogin?.lineID == line.id
        let isPinned = snapshot.publicNetwork?.mode == "fixed"
            && line.nodeID != nil && line.nodeID == snapshot.publicNetwork?.fixedNodeID
        return DeskSurfaceCard {
            VStack(alignment: .leading, spacing: 10) {
                HStack(alignment: .top) {
                    VStack(alignment: .leading, spacing: 4) {
                        HStack(spacing: 8) {
                            Text(line.name).font(.headline).accessibilityAddTraits(.isHeader)
                            if isPinned {
                                Text("当前固定")
                                    .font(.system(size: 11, weight: .medium))
                                    .padding(.horizontal, 6)
                                    .padding(.vertical, 2)
                                    .background(DeskPalette.accent.opacity(0.14), in: Capsule())
                                    .foregroundStyle(DeskPalette.accent)
                            }
                        }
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
                    if let latency = AccountLinePresentation.latencyLabel(line.latencyMs) {
                        Text("延迟 \(latency)")
                            .monospacedDigit()
                            .foregroundStyle(DeskPalette.secondary)
                    }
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
