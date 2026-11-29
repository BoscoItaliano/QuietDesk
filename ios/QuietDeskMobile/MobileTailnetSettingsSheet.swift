#if os(iOS)
import AuthenticationServices
import QuietDeskCore
import SwiftUI
import UIKit

private final class WebAuthContextProvider: NSObject, ASWebAuthenticationPresentationContextProviding {
    static let shared = WebAuthContextProvider()

    func presentationAnchor(for session: ASWebAuthenticationSession) -> ASPresentationAnchor {
        let scenes = UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }
        if let window = scenes.flatMap(\.windows).first(where: \.isKeyWindow) ?? scenes.flatMap(\.windows).first {
            return window
        }
        return ASPresentationAnchor()
    }
}

struct MobileTailnetSettingsSheet: View {
    @ObservedObject var tailnet: MobileTailnetManager
    var onSelectPeerAddress: ((String) -> Void)?
    @Environment(\.dismiss) private var dismiss

    @State private var headscaleURLDraft: String = ""
    @State private var activeAuthSession: ASWebAuthenticationSession?
    @State private var errorMessage: String?

    var body: some View {
        NavigationStack {
            Form {
                Section {
                    Toggle("启用官方 Tailscale", isOn: Binding(
                        get: { tailnet.officialSnapshot.enabled },
                        set: { tailnet.setNodeEnabled(.official, enabled: $0) }
                    ))
                    HStack {
                        Text("节点状态")
                        Spacer()
                        Text(tailnet.officialSnapshot.statusLabel)
                            .foregroundStyle(tailnet.officialSnapshot.isRunning ? .green : .secondary)
                    }
                    if tailnet.officialSnapshot.enabled {
                        HStack {
                            Button("网页授权登录") {
                                beginLogin(for: .official, controlURL: nil)
                            }
                            Spacer()
                            if tailnet.officialSnapshot.isRunning {
                                Button("退出账号", role: .destructive) {
                                    tailnet.logout(.official)
                                }
                            }
                        }
                    }
                } header: {
                    Text("官方 Tailscale（进程内用户态节点）")
                } footer: {
                    Text("无需系统 VPN（NetworkExtension）权限，不影响手机全局网络；未启用时不驻留后台内存。")
                }

                if !tailnet.officialPeers.isEmpty {
                    Section("官方 Tailscale 设备（点击创建连接）") {
                        ForEach(tailnet.officialPeers) { peer in
                            peerRow(peer: peer, prefix: TailnetAddress.prefix)
                        }
                    }
                }

                Section {
                    TextField("https://headscale.example.com", text: $headscaleURLDraft)
                        .keyboardType(.URL)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()

                    Toggle("启用自建 Headscale", isOn: Binding(
                        get: { tailnet.customSnapshot.enabled },
                        set: { enabled in
                            tailnet.setNodeEnabled(.custom, enabled: enabled, controlURL: headscaleURLDraft)
                        }
                    ))
                    HStack {
                        Text("节点状态")
                        Spacer()
                        Text(tailnet.customSnapshot.statusLabel)
                            .foregroundStyle(tailnet.customSnapshot.isRunning ? .green : .secondary)
                    }
                    if tailnet.customSnapshot.enabled {
                        HStack {
                            Button("保存并网页登录") {
                                beginLogin(for: .custom, controlURL: headscaleURLDraft)
                            }
                            Spacer()
                            if tailnet.customSnapshot.isRunning {
                                Button("退出账号", role: .destructive) {
                                    tailnet.logout(.custom)
                                }
                            }
                        }
                    }
                } header: {
                    Text("自建 Headscale（可与官方节点同时在线）")
                } footer: {
                    Text("支持官方 Tailscale 与自建 Headscale 双节点同时在线并根据设备在线状态自动选路或故障回退。")
                }

                if !tailnet.customPeers.isEmpty {
                    Section("自建 Headscale 设备（点击创建连接）") {
                        ForEach(tailnet.customPeers) { peer in
                            peerRow(peer: peer, prefix: TailnetAddress.headscalePrefix)
                        }
                    }
                }
            }
            .navigationTitle("Tailscale / Headscale")
            .toolbar {
                ToolbarItem(placement: .topBarLeading) {
                    Button("刷新") {
                        tailnet.refreshStatusAndPeers()
                    }
                }
                ToolbarItem(placement: .topBarTrailing) {
                    Button("完成") {
                        dismiss()
                    }
                }
            }
            .onAppear {
                headscaleURLDraft = tailnet.customControlURL
                tailnet.refreshStatusAndPeers()
            }
            .alert("提示", isPresented: Binding(
                get: { errorMessage != nil },
                set: { if !$0 { errorMessage = nil } }
            )) {
                Button("好", role: .cancel) { errorMessage = nil }
            } message: {
                Text(errorMessage ?? "")
            }
        }
    }

    @ViewBuilder
    private func peerRow(peer: MobileTailnetManager.PeerInfo, prefix: String) -> some View {
        Button {
            onSelectPeerAddress?(prefix + peer.ip)
            dismiss()
        } label: {
            HStack {
                VStack(alignment: .leading, spacing: 3) {
                    Text(peer.hostName)
                        .font(.subheadline.weight(.medium))
                        .foregroundStyle(.primary)
                    Text("\(prefix)\(peer.ip)")
                        .font(.caption.monospaced())
                        .foregroundStyle(.secondary)
                }
                Spacer()
                Text(peer.routeBadge)
                    .font(.caption2)
                    .padding(.horizontal, 6)
                    .padding(.vertical, 2)
                    .background((peer.online ? Color.green : Color.secondary).opacity(0.15), in: Capsule())
                    .foregroundStyle(peer.online ? .green : .secondary)
            }
        }
    }

    private func beginLogin(for source: TailnetSource, controlURL: String?) {
        tailnet.startInteractiveLogin(source, controlURL: controlURL) { result in
            Task { @MainActor in
                switch result {
                case .success(let authURLString):
                    if let authURLString, let url = URL(string: authURLString) {
                        presentWebAuth(url: url, source: source)
                    } else {
                        tailnet.refreshStatusAndPeers(source)
                    }
                case .failure(let error):
                    errorMessage = error.localizedDescription
                }
            }
        }
    }

    private func presentWebAuth(url: URL, source: TailnetSource) {
        let session = ASWebAuthenticationSession(url: url, callbackURLScheme: nil) { _, _ in
            Task { @MainActor in
                self.activeAuthSession = nil
                self.tailnet.refreshStatusAndPeers(source)
            }
        }
        session.presentationContextProvider = WebAuthContextProvider.shared
        session.prefersEphemeralWebBrowserSession = false
        if session.start() {
            activeAuthSession = session
        } else {
            UIApplication.shared.open(url)
        }
    }
}
#endif
