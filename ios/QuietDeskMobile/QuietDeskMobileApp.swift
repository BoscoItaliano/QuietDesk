#if os(iOS)
import QuietDeskCore
import SwiftUI
import UIKit

@main
struct QuietDeskMobileApp: App {
    @StateObject private var viewModel = MobileHomeViewModel()

    var body: some Scene {
        WindowGroup {
            MobileRootView(viewModel: viewModel)
        }
    }
}

@MainActor
final class MobileHomeViewModel: ObservableObject {
    @Published var savedRecords: [ConnectionRecord] = []
    @Published var discoveredHosts: [DiscoveredLANHost] = []
    @Published var searchText: String = ""
    @Published var alertMessage: String?
    @Published var activeSession: MobileViewerSession?

    let store: MobileDeviceStore
    private let scanner: BonjourLANScanner

    init(store: MobileDeviceStore = MobileDeviceStore()) {
        self.store = store
        self.scanner = BonjourLANScanner(excludedDeviceID: store.localIdentity.id)
        self.savedRecords = store.records()

        scanner.onUpdate = { [weak self] hosts in
            Task { @MainActor [weak self] in
                self?.discoveredHosts = hosts
            }
        }
        scanner.start()
    }

    deinit {
        scanner.stop()
    }

    var filteredRecords: [ConnectionRecord] {
        let query = searchText.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !query.isEmpty else { return savedRecords }
        return savedRecords.filter { rec in
            rec.displayName.localizedCaseInsensitiveContains(query)
                || rec.address.localizedCaseInsensitiveContains(query)
        }
    }

    func reload() {
        savedRecords = store.records()
    }

    func connectSaved(_ record: ConnectionRecord) {
        guard let code = store.secrets.loadPairingCode(for: record.id),
              let key = try? PairingKey(code: code) else {
            alertMessage = "未找到该设备的配对码，请编辑连接并重新填入配对码或扫码导入"
            return
        }
        let session = MobileViewerSession(store: store)
        activeSession = session
        session.start(MobileViewerSession.Target(
            recordID: record.id,
            displayTitle: record.displayName,
            host: record.address,
            port: record.port,
            key: key,
            preferredSettings: record.videoSettings,
            preferredChroma: record.chromaSubsampling,
            udpEnabled: !store.isTCPOnly(record.id),
            autoReconnect: true
        ))
    }

    func saveAndConnect(
        editingID: UUID?,
        name: String,
        address: String,
        portText: String,
        code: String,
        tcpOnly: Bool,
        wolMAC: String,
        deviceID: UUID?
    ) throws {
        guard let port = UInt16(portText.trimmingCharacters(in: .whitespacesAndNewlines)), port > 0 else {
            throw DeskError.invalid("端口需为 1–65535 的整数")
        }
        let wolConfig: WakeOnLANConfiguration?
        let trimmedMAC = wolMAC.trimmingCharacters(in: .whitespacesAndNewlines)
        if !trimmedMAC.isEmpty {
            wolConfig = try WakeOnLANConfiguration(macAddress: try MACAddress(parsing: trimmedMAC))
        } else {
            wolConfig = nil
        }
        let saved = try store.upsert(
            id: editingID,
            address: address,
            port: port,
            name: name,
            code: code,
            tcpOnly: tcpOnly,
            deviceID: deviceID,
            wakeOnLAN: wolConfig
        )
        reload()
        connectSaved(saved)
    }

    func deleteRecord(_ record: ConnectionRecord) {
        store.remove(record.id)
        reload()
    }

    func sendWakeOnLAN(_ record: ConnectionRecord) {
        guard let wol = record.wakeOnLAN else {
            alertMessage = "该设备尚未配置物理网卡 MAC 地址，可在编辑连接中填写"
            return
        }
        do {
            let endpoints = try WakeOnLANSender.send(wol, directHost: record.address)
            let labels = endpoints.map(\.label).joined(separator: "、")
            alertMessage = "已向 \(labels) 发送网络唤醒魔术包"
        } catch {
            alertMessage = error.localizedDescription
        }
    }
}

struct MobileRootView: View {
    @ObservedObject var viewModel: MobileHomeViewModel
    @State private var showingEditor = false
    @State private var showingScanner = false
    @State private var editorDraft = ConnectionEditorDraft()

    var body: some View {
        NavigationStack {
            List {
                if !viewModel.discoveredHosts.isEmpty {
                    Section("局域网在线设备") {
                        ForEach(viewModel.discoveredHosts) { host in
                            let matched = BonjourDiscovery.matchingRecord(for: host, in: viewModel.savedRecords)
                            Button {
                                if var existing = matched {
                                    if existing.address != host.host || existing.port != host.port {
                                        if let code = viewModel.store.secrets.loadPairingCode(for: existing.id),
                                           let updated = try? viewModel.store.upsert(
                                               id: existing.id,
                                               address: host.host,
                                               port: host.port,
                                               name: existing.name,
                                               code: code,
                                               tcpOnly: viewModel.store.isTCPOnly(existing.id),
                                               videoSettings: existing.videoSettings,
                                               deviceID: host.deviceID ?? existing.deviceID,
                                               wakeOnLAN: existing.wakeOnLAN
                                           ) {
                                            existing = updated
                                            viewModel.reload()
                                        }
                                    }
                                    viewModel.connectSaved(existing)
                                } else {
                                    editorDraft = ConnectionEditorDraft(
                                        name: host.serviceName,
                                        address: host.host,
                                        port: String(host.port),
                                        deviceID: host.deviceID
                                    )
                                    showingEditor = true
                                }
                            } label: {
                                HStack {
                                    Image(systemName: "desktopcomputer")
                                        .foregroundStyle(.blue)
                                    VStack(alignment: .leading, spacing: 3) {
                                        Text(host.serviceName)
                                            .font(.headline)
                                            .foregroundStyle(.primary)
                                        Text(host.endpointLabel)
                                            .font(.caption)
                                            .foregroundStyle(.secondary)
                                    }
                                    Spacer()
                                    Text(matched != nil ? "直连" : "配对")
                                        .font(.subheadline.weight(.medium))
                                        .foregroundStyle(.blue)
                                }
                            }
                        }
                    }
                }

                Section("已保存的设备") {
                    if viewModel.filteredRecords.isEmpty {
                        ContentUnavailableView(
                            "暂无远程设备",
                            systemImage: "ipad.and.iphone",
                            description: Text("点击右上角扫码或新建连接，即可加密直连 Mac 或 Windows 电脑")
                        )
                        .listRowBackground(Color.clear)
                    } else {
                        ForEach(viewModel.filteredRecords) { record in
                            Button {
                                viewModel.connectSaved(record)
                            } label: {
                                HStack {
                                    VStack(alignment: .leading, spacing: 4) {
                                        Text(record.displayName)
                                            .font(.headline)
                                            .foregroundStyle(.primary)
                                        Text("\(record.address):\(record.port)")
                                            .font(.caption)
                                            .foregroundStyle(.secondary)
                                    }
                                    Spacer()
                                    if viewModel.store.isTCPOnly(record.id) {
                                        Text("仅 TCP")
                                            .font(.caption2)
                                            .padding(.horizontal, 6)
                                            .padding(.vertical, 2)
                                            .background(.quaternary, in: Capsule())
                                    }
                                    Image(systemName: "chevron.right")
                                        .font(.caption)
                                        .foregroundStyle(.tertiary)
                                }
                            }
                            .swipeActions(edge: .trailing, allowsFullSwipe: false) {
                                Button(role: .destructive) {
                                    viewModel.deleteRecord(record)
                                } label: {
                                    Label("删除", systemImage: "trash")
                                }
                                Button {
                                    editorDraft = ConnectionEditorDraft(
                                        editingID: record.id,
                                        name: record.displayName,
                                        address: record.address,
                                        port: String(record.port),
                                        code: viewModel.store.secrets.loadPairingCode(for: record.id) ?? "",
                                        tcpOnly: viewModel.store.isTCPOnly(record.id),
                                        wolMAC: record.wakeOnLAN?.macAddress.formatted ?? "",
                                        deviceID: record.deviceID
                                    )
                                    showingEditor = true
                                } label: {
                                    Label("编辑", systemImage: "pencil")
                                }
                                .tint(.indigo)
                            }
                            .swipeActions(edge: .leading, allowsFullSwipe: false) {
                                if record.wakeOnLAN != nil {
                                    Button {
                                        viewModel.sendWakeOnLAN(record)
                                    } label: {
                                        Label("唤醒", systemImage: "power")
                                    }
                                    .tint(.orange)
                                }
                            }
                        }
                    }
                }
            }
            .navigationTitle("QuietDesk")
            .searchable(text: $viewModel.searchText, prompt: "搜索设备名称或地址")
            .toolbar {
                ToolbarItemGroup(placement: .topBarTrailing) {
                    Button {
                        showingScanner = true
                    } label: {
                        Label("扫码连接", systemImage: "qrcode.viewfinder")
                    }
                    Button {
                        editorDraft = ConnectionEditorDraft()
                        showingEditor = true
                    } label: {
                        Label("新建连接", systemImage: "plus")
                    }
                }
            }
            .sheet(isPresented: $showingScanner) {
                MobileQRScannerSheet { invitation in
                    editorDraft = ConnectionEditorDraft(
                        name: invitation.address,
                        address: invitation.address,
                        port: String(invitation.port),
                        code: invitation.code
                    )
                    showingEditor = true
                }
            }
            .sheet(isPresented: $showingEditor) {
                ConnectionEditorSheet(draft: editorDraft) { submitted in
                    try viewModel.saveAndConnect(
                        editingID: submitted.editingID,
                        name: submitted.name,
                        address: submitted.address,
                        portText: submitted.port,
                        code: submitted.code,
                        tcpOnly: submitted.tcpOnly,
                        wolMAC: submitted.wolMAC,
                        deviceID: submitted.deviceID
                    )
                }
            }
            .fullScreenCover(
                isPresented: Binding(
                    get: { viewModel.activeSession != nil },
                    set: { if !$0 { viewModel.activeSession?.disconnect(); viewModel.activeSession = nil; viewModel.reload() } }
                )
            ) {
                if let session = viewModel.activeSession {
                    MobileSessionContainerView(session: session) {
                        session.disconnect()
                        viewModel.activeSession = nil
                        viewModel.reload()
                    }
                }
            }
            .alert(
                "提示",
                isPresented: Binding(
                    get: { viewModel.alertMessage != nil },
                    set: { if !$0 { viewModel.alertMessage = nil } }
                )
            ) {
                Button("确定", role: .cancel) { viewModel.alertMessage = nil }
            } message: {
                Text(viewModel.alertMessage ?? "")
            }
        }
    }
}

private struct ConnectionEditorDraft {
    var editingID: UUID?
    var name: String = ""
    var address: String = ""
    var port: String = "5908"
    var code: String = ""
    var tcpOnly: Bool = false
    var wolMAC: String = ""
    var deviceID: UUID?
}

private struct ConnectionEditorSheet: View {
    @Environment(\.dismiss) private var dismiss
    @State var draft: ConnectionEditorDraft
    @State private var invitePasteText = ""
    @State private var revealCode = false
    @State private var errorMessage: String?
    let onSaveAndConnect: (ConnectionEditorDraft) throws -> Void

    var body: some View {
        NavigationStack {
            Form {
                Section("一键识别连接串") {
                    TextField("粘贴 quietdesk:// 邀请串自动填入", text: $invitePasteText)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                        .onChange(of: invitePasteText) { _, newValue in
                            if let inv = ConnectionInvitation(text: newValue) {
                                draft.address = inv.address
                                draft.port = String(inv.port)
                                draft.code = inv.code
                                if draft.name.isEmpty {
                                    draft.name = inv.address
                                }
                                errorMessage = nil
                            }
                        }
                }

                Section("目标主机") {
                    TextField("备注名称（选填）", text: $draft.name)
                    TextField("IP / 域名 / tailscale:IP", text: $draft.address)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                        .keyboardType(.URL)
                    TextField("端口（默认 5908）", text: $draft.port)
                        .keyboardType(.numberPad)
                }

                Section("安全配对码（TLS-PSK）") {
                    HStack {
                        if revealCode {
                            TextField("64 位十六进制配对码", text: $draft.code)
                                .textInputAutocapitalization(.never)
                                .autocorrectionDisabled()
                                .font(.system(.footnote, design: .monospaced))
                        } else {
                            SecureField("64 位十六进制配对码", text: $draft.code)
                                .textInputAutocapitalization(.never)
                                .autocorrectionDisabled()
                        }
                        Button {
                            revealCode.toggle()
                        } label: {
                            Image(systemName: revealCode ? "eye.slash" : "eye")
                                .foregroundStyle(.secondary)
                        }
                        .buttonStyle(.plain)
                    }
                    Toggle("仅使用 TCP（禁用 UDP 低延迟媒体通道）", isOn: $draft.tcpOnly)
                }

                Section("局域网唤醒（选填）") {
                    TextField("网卡物理 MAC 地址（如 AA:BB:CC:DD:EE:FF）", text: $draft.wolMAC)
                        .textInputAutocapitalization(.characters)
                        .autocorrectionDisabled()
                }

                if let errorMessage {
                    Section {
                        Text(errorMessage)
                            .foregroundStyle(.red)
                            .font(.footnote)
                    }
                }
            }
            .navigationTitle(draft.editingID == nil ? "新建连接" : "编辑连接")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("取消") { dismiss() }
                }
                ToolbarItem(placement: .confirmationAction) {
                    Button("保存并连接") {
                        do {
                            try onSaveAndConnect(draft)
                            dismiss()
                        } catch {
                            errorMessage = error.localizedDescription
                        }
                    }
                    .fontWeight(.semibold)
                }
            }
        }
    }
}

private struct MobileSessionContainerView: View {
    @ObservedObject var session: MobileViewerSession
    let onClose: () -> Void
    @Environment(\.scenePhase) private var scenePhase
    @State private var hudExpanded = true
    @State private var keyboardPresented = false
    @State private var zoomScale: CGFloat = 1.0
    @State private var showingPasswordSheet = false
    @State private var showingToolsSheet = false

    var body: some View {
        ZStack {
            Color.black.ignoresSafeArea()

            MobileInteractiveStageRepresentable(
                session: session,
                keyboardPresented: $keyboardPresented,
                zoomScale: $zoomScale
            )
            .ignoresSafeArea()

            VStack(spacing: 0) {
                topHUD
                    .padding(.top, 6)
                    .padding(.horizontal, 12)

                Spacer()

                if session.phase == .connected {
                    MobileKeyboardAccessoryBar(
                        session: session,
                        keyboardPresented: $keyboardPresented,
                        zoomScale: $zoomScale,
                        onOpenPasswordSheet: { showingPasswordSheet = true }
                    )
                    .padding(.horizontal, 10)
                    .padding(.bottom, 6)
                }
            }

            centerOverlay
        }
        .statusBarHidden(!hudExpanded)
        .sheet(isPresented: $showingPasswordSheet) {
            MobileSecurePasswordSheet(session: session)
        }
        .sheet(isPresented: $showingToolsSheet) {
            MobileSessionToolsSheet(session: session)
        }
        .alert(
            "接收远端文件请求",
            isPresented: Binding(
                get: { session.pendingFileOffer != nil },
                set: { if !$0 { session.respondToFileOffer(accept: false) } }
            ),
            presenting: session.pendingFileOffer
        ) { _ in
            Button("接收并保存") {
                session.respondToFileOffer(accept: true)
            }
            Button("拒绝", role: .cancel) {
                session.respondToFileOffer(accept: false)
            }
        } message: { offer in
            let names = offer.names.prefix(3).joined(separator: "、")
            let sizeStr = ByteCountFormatter.string(fromByteCount: Int64(offer.bytes), countStyle: .file)
            Text("远端请求发送 \(offer.count) 项（共 \(sizeStr)）：\(names)")
        }
        .onChange(of: scenePhase) { _, newPhase in
            if newPhase != .active {
                keyboardPresented = false
            }
            session.setSceneBackgrounded(newPhase != .active)
        }
    }

    @ViewBuilder
    private var topHUD: some View {
        HStack(spacing: 10) {
            Button {
                withAnimation(.easeInOut(duration: 0.18)) {
                    hudExpanded.toggle()
                }
            } label: {
                Image(systemName: hudExpanded ? "chevron.up.circle.fill" : "info.circle.fill")
                    .font(.title3)
                    .foregroundStyle(.white.opacity(0.9))
            }

            if hudExpanded {
                VStack(alignment: .leading, spacing: 2) {
                    Text(session.hostName.isEmpty ? "远程桌面" : session.hostName)
                        .font(.subheadline.weight(.semibold))
                        .foregroundStyle(.white)
                        .lineLimit(1)
                    HStack(spacing: 6) {
                        Text("\(session.videoWidth)×\(session.videoHeight)")
                        Text(session.appliedCodec == .hevc ? "HEVC" : "H.264")
                        Text(session.mediaPathLabel)
                            .lineLimit(1)
                        if let rtt = session.roundTripMilliseconds {
                            Text(String(format: "%.0f ms", rtt))
                        }
                    }
                    .font(.caption2)
                    .foregroundStyle(.white.opacity(0.78))
                }
                Spacer(minLength: 4)
                if session.phase == .connected {
                    if session.supportsRemoteAudio {
                        Button {
                            session.setRemoteAudioEnabled(!session.remoteAudioEnabled)
                        } label: {
                            Image(systemName: session.remoteAudioEnabled ? "speaker.wave.2.fill" : "speaker.slash")
                                .font(.subheadline)
                                .foregroundStyle(.white)
                        }
                    }
                    Button {
                        showingToolsSheet = true
                    } label: {
                        Image(systemName: "slider.horizontal.3")
                            .font(.subheadline)
                            .foregroundStyle(.white)
                    }
                }
                Button("断开", role: .destructive) {
                    onClose()
                }
                .buttonStyle(.borderedProminent)
                .tint(.red.opacity(0.85))
                .controlSize(.small)
            } else {
                Spacer()
            }
        }
        .padding(.horizontal, 12)
        .padding(.vertical, 8)
        .background(.ultraThinMaterial, in: Capsule())
    }

    @ViewBuilder
    private var centerOverlay: some View {
        switch session.phase {
        case .idle, .connected:
            EmptyView()
        case .connecting(let attempt):
            VStack(spacing: 12) {
                ProgressView()
                    .tint(.white)
                Text(attempt <= 1 ? "正在建立加密连接…" : "正在尝试第 \(attempt) 次连接…")
                    .font(.subheadline)
                    .foregroundStyle(.white)
            }
            .padding(20)
            .background(.black.opacity(0.75), in: RoundedRectangle(cornerRadius: 16))
            .frame(maxHeight: .infinity)

        case .reconnecting(let attempt, let secondsRemaining, let reason):
            VStack(spacing: 10) {
                ProgressView()
                    .tint(.white)
                Text("连接已中断，\(secondsRemaining) 秒后自动重连（第 \(attempt) 次）")
                    .font(.subheadline.weight(.semibold))
                    .foregroundStyle(.white)
                Text(reason)
                    .font(.caption)
                    .foregroundStyle(.white.opacity(0.78))
                    .multilineTextAlignment(.center)
                HStack(spacing: 12) {
                    Button("立即重连") {
                        session.retryNow()
                    }
                    .buttonStyle(.borderedProminent)
                    Button("退出会话", role: .cancel) {
                        onClose()
                    }
                    .buttonStyle(.bordered)
                    .tint(.white)
                }
                .padding(.top, 4)
            }
            .padding(20)
            .background(.black.opacity(0.82), in: RoundedRectangle(cornerRadius: 16))
            .padding(.horizontal, 28)
            .frame(maxHeight: .infinity)

        case .ended(let reason):
            VStack(spacing: 12) {
                Image(systemName: "bolt.slash.fill")
                    .font(.title2)
                    .foregroundStyle(.orange)
                Text("连接已结束")
                    .font(.headline)
                    .foregroundStyle(.white)
                Text(reason)
                    .font(.footnote)
                    .foregroundStyle(.white.opacity(0.82))
                    .multilineTextAlignment(.center)
                HStack(spacing: 12) {
                    Button("重新连接") {
                        session.retryNow()
                    }
                    .buttonStyle(.borderedProminent)
                    Button("返回列表") {
                        onClose()
                    }
                    .buttonStyle(.bordered)
                    .tint(.white)
                }
            }
            .padding(22)
            .background(.black.opacity(0.85), in: RoundedRectangle(cornerRadius: 18))
            .padding(.horizontal, 28)
            .frame(maxHeight: .infinity)
        }
    }
}
#endif
