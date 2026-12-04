#if os(iOS)
import QuietDeskCore
import SwiftUI

struct MobileRelaySettingsSheet: View {
    private enum EditorRoute: Identifiable {
        case add
        case edit(MobileRelayNodeRecord)

        enum ID: Hashable {
            case add
            case edit(String)
        }

        var id: ID {
            switch self {
            case .add: .add
            case .edit(let node): .edit(node.id)
            }
        }

        var existingNode: MobileRelayNodeRecord? {
            switch self {
            case .add: nil
            case .edit(let node): node
            }
        }
    }

    @Environment(\.dismiss) private var dismiss
    let relayStore: MobileRelayStore
    let currentNodes: [MobileRelayNodeRecord]?
    let onChanged: () -> Void

    init(relayStore: MobileRelayStore, currentNodes: [MobileRelayNodeRecord]? = nil, onChanged: @escaping () -> Void) {
        self.relayStore = relayStore
        self.currentNodes = currentNodes
        self.onChanged = onChanged
    }

    @State private var nodes: [MobileRelayNodeRecord] = []
    @State private var editorRoute: EditorRoute?
    @State private var probeStatusByNode: [String: String] = [:]
    @State private var probingNodeID: String?

    var body: some View {
        NavigationStack {
            List {
                Section {
                    if nodes.isEmpty {
                        ContentUnavailableView(
                            "尚未添加自建中继节点",
                            systemImage: "server.rack",
                            description: Text("添加部署了 quietdesk-relay 的 Linux 节点后，即使双端均在运营商 NAT 后也可自动打洞或经中继加密连接")
                        )
                        .listRowBackground(Color.clear)
                    } else {
                        ForEach(nodes) { node in
                            VStack(alignment: .leading, spacing: 6) {
                                HStack {
                                    VStack(alignment: .leading, spacing: 3) {
                                        Text(node.displayTitle)
                                            .font(.headline)
                                        Text("打洞策略：\(node.peerAssist.title)")
                                            .font(.caption)
                                            .foregroundStyle(.secondary)
                                    }
                                    Spacer()
                                    if node.accountRelayID == nil {
                                        Button {
                                            edit(node)
                                        } label: {
                                            Label(QuietDeskText.text("编辑中继节点"), systemImage: "pencil")
                                                .labelStyle(.iconOnly)
                                        }
                                        .buttonStyle(.bordered)
                                    }
                                    Button {
                                        runInspect(node)
                                    } label: {
                                        if probingNodeID == node.id {
                                            ProgressView()
                                        } else {
                                            Text("测速验活")
                                                .font(.caption.weight(.medium))
                                        }
                                    }
                                    .buttonStyle(.bordered)
                                    .controlSize(.small)
                                }

                                if let fp = node.pinnedFingerprint {
                                    Text("已固定叶证书 SHA-256：\(fp.prefix(23))…")
                                        .font(.system(.caption2, design: .monospaced))
                                        .foregroundStyle(.secondary)
                                } else {
                                    Text("使用系统根证书校验（公网 CA 域名节点）")
                                        .font(.caption2)
                                        .foregroundStyle(.secondary)
                                }

                                if let status = probeStatusByNode[node.id] {
                                    Text(status)
                                        .font(.caption)
                                        .foregroundStyle(.blue)
                                }
                            }
                            .contentShape(Rectangle())
                            .onTapGesture { edit(node) }
                            .swipeActions(edge: .trailing) {
                                if node.accountRelayID == nil {
                                    Button(role: .destructive) {
                                        do {
                                            try relayStore.remove(node.endpoint)
                                            reloadNodes()
                                            onChanged()
                                        } catch {
                                            probeStatusByNode[node.id] = error.localizedDescription
                                        }
                                    } label: {
                                        Label("删除", systemImage: "trash")
                                    }
                                }
                            }
                        }
                    }
                } header: {
                    Text("自建中继服务器")
                } footer: {
                    Text("中继节点仅转发已配对的端到端 TLS/DTLS 密文或协助 QDP1 UDP 直连打洞，无法解密桌面画面、音频或输入。")
                }
            }
            .navigationTitle("中继节点管理")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("完成") { dismiss() }
                }
                ToolbarItem(placement: .topBarTrailing) {
                    Button {
                        editorRoute = .add
                    } label: {
                        Label("添加节点", systemImage: "plus")
                    }
                }
            }
            .onAppear {
                reloadNodes()
            }
            .onChange(of: currentNodes) { _, _ in reloadNodes() }
            .sheet(item: $editorRoute) { route in
                MobileRelayNodeEditorSheet(
                    relayStore: relayStore,
                    existing: route.existingNode
                ) {
                    reloadNodes()
                    onChanged()
                }
            }
        }
    }

    private func reloadNodes() {
        nodes = relayStore.nodes()
    }

    private func edit(_ node: MobileRelayNodeRecord) {
        guard node.accountRelayID == nil else { return }
        editorRoute = .edit(node)
    }

    private func runInspect(_ node: MobileRelayNodeRecord) {
        probingNodeID = node.id
        Task {
            do {
                let (measurement, info) = try await relayStore.inspectNode(endpoint: node.endpoint, requiring: node.accountRelayID)
                let rttText = measurement.milliseconds.map { String(format: "%.0f ms", $0) } ?? "未测出"
                let caps = RelayNodeNaming.capabilityLabel(info.capabilities)
                let ver = info.versionStatus.badgeText
                await MainActor.run {
                    if probingNodeID == node.id { probingNodeID = nil }
                    guard relayStore.node(for: node.endpoint) == node else { return }
                    probeStatusByNode[node.id] = "在线 · \(rttText) · \(ver) · \(caps)"
                }
            } catch {
                await MainActor.run {
                    if probingNodeID == node.id { probingNodeID = nil }
                    guard relayStore.node(for: node.endpoint) == node else { return }
                    probeStatusByNode[node.id] = "检测失败：\(error.localizedDescription)"
                }
            }
        }
    }
}

private struct MobileRelayNodeEditorSheet: View {
    @Environment(\.dismiss) private var dismiss
    let relayStore: MobileRelayStore
    let existing: MobileRelayNodeRecord?
    let onSaved: () -> Void

    @State private var nameText: String
    @State private var addressText: String
    @State private var accessKeyText: String
    @State private var peerAssist: RelayPeerAssistMode
    @State private var usePinnedCertificate: Bool
    @State private var pinnedCertPEMOrBase64: String
    @State private var probedCert: RelayNodeCertificate?
    @State private var isProbingCert = false
    @State private var errorMessage: String?

    init(relayStore: MobileRelayStore, existing: MobileRelayNodeRecord?, onSaved: @escaping () -> Void) {
        self.relayStore = relayStore
        self.existing = existing
        self.onSaved = onSaved
        _nameText = State(initialValue: existing?.customName ?? "")
        _addressText = State(initialValue: existing?.endpoint.address ?? "")
        _accessKeyText = State(initialValue: existing.flatMap { relayStore.loadAccessKeyHex(for: $0.endpoint) } ?? "")
        _peerAssist = State(initialValue: existing?.peerAssist ?? .automatic)
        let der = existing?.pinnedCertificateDER
        let cert = der.flatMap { try? RelayNodeCertificate(data: $0) }
        _usePinnedCertificate = State(initialValue: cert != nil)
        _probedCert = State(initialValue: cert)
        _pinnedCertPEMOrBase64 = State(initialValue: cert == nil ? "" : der?.base64EncodedString() ?? "")
    }

    var body: some View {
        NavigationStack {
            Form {
                Section("节点地址与备注") {
                    TextField("备注名称（如 香港轻量云）", text: $nameText)
                    TextField("tls://IP或域名:端口", text: $addressText)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                        .keyboardType(.URL)
                }

                Section("中继接入密钥（256-bit Hex）") {
                    SecureField("64 位十六进制中继服务密钥", text: $accessKeyText)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                }

                Section("NAT 打洞策略（QDP1）") {
                    Picker("UDP 直连打洞", selection: $peerAssist) {
                        ForEach(RelayPeerAssistMode.allCases, id: \.self) { mode in
                            Text(mode.title).tag(mode)
                        }
                    }
                }

                Section {
                    Toggle("固定自签叶证书（IP 节点必选）", isOn: $usePinnedCertificate)
                    if usePinnedCertificate {
                        Button {
                            probeServerCertificate()
                        } label: {
                            HStack {
                                Text("从目标节点探测叶证书指纹")
                                Spacer()
                                if isProbingCert {
                                    ProgressView()
                                }
                            }
                        }
                        .disabled(isProbingCert || addressText.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)

                        if let cert = resolvedCertificatePreview {
                            VStack(alignment: .leading, spacing: 4) {
                                Text("SHA-256 指纹（请与服务端日志核对）：")
                                    .font(.caption.weight(.semibold))
                                Text(cert.fingerprint)
                                    .font(.system(.caption2, design: .monospaced))
                                    .textSelection(.enabled)
                            }
                        }

                        TextField("或直接粘贴 PEM / Base64 DER 证书", text: $pinnedCertPEMOrBase64, axis: .vertical)
                            .lineLimit(3...6)
                            .textInputAutocapitalization(.never)
                            .autocorrectionDisabled()
                            .font(.system(.caption2, design: .monospaced))
                    }
                } header: {
                    Text("TLS 证书校验")
                } footer: {
                    Text("探测证书仅读取服务端握手证书并立即断开，不会在用户确认保存前发送任何中继接入密钥。")
                }

                if let errorMessage {
                    Section {
                        Text(errorMessage)
                            .foregroundStyle(.red)
                            .font(.footnote)
                    }
                }
            }
            .navigationTitle(existing == nil ? "添加中继节点" : "编辑中继节点")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("取消") { dismiss() }
                }
                ToolbarItem(placement: .confirmationAction) {
                    Button("保存") {
                        saveNode()
                    }
                    .fontWeight(.semibold)
                }
            }
        }
    }

    private var resolvedCertificatePreview: RelayNodeCertificate? {
        if let probedCert { return probedCert }
        return try? parseCertificateInput(pinnedCertPEMOrBase64)
    }

    private func parseCertificateInput(_ raw: String) throws -> RelayNodeCertificate? {
        let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return nil }
        if trimmed.contains("-----BEGIN") {
            return try RelayNodeCertificate(data: Data(trimmed.utf8))
        }
        guard let decoded = Data(base64Encoded: trimmed) else {
            throw RelayTransportError.certificate
        }
        return try RelayNodeCertificate(data: decoded)
    }

    private func probeServerCertificate() {
        errorMessage = nil
        do {
            let endpoint = try RelayEndpoint(address: addressText)
            isProbingCert = true
            Task {
                do {
                    let cert = try await MobileRelayStore.probeCertificate(endpoint: endpoint)
                    await MainActor.run {
                        isProbingCert = false
                        probedCert = cert
                        pinnedCertPEMOrBase64 = cert.der.base64EncodedString()
                    }
                } catch {
                    await MainActor.run {
                        isProbingCert = false
                        errorMessage = error.localizedDescription
                    }
                }
            }
        } catch {
            errorMessage = error.localizedDescription
        }
    }

    private func saveNode() {
        do {
            let endpoint = try RelayEndpoint(address: addressText)
            let cert: RelayNodeCertificate?
            if usePinnedCertificate {
                guard let parsed = try parseCertificateInput(pinnedCertPEMOrBase64) ?? probedCert else {
                    throw DeskError.invalid("开启证书固定时请先探测或粘贴节点叶证书")
                }
                try parsed.validate(for: endpoint)
                cert = parsed
            } else {
                cert = nil
            }
            _ = try relayStore.upsert(
                endpoint: endpoint,
                customName: nameText,
                accessKeyHex: accessKeyText,
                pinnedCertificate: cert,
                peerAssist: peerAssist
            )
            onSaved()
            dismiss()
        } catch {
            errorMessage = error.localizedDescription
        }
    }
}
#endif
