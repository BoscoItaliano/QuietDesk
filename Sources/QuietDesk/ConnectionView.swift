import SwiftUI
import AppKit
import QuietDeskCore

struct ConnectionView: View {
    @ObservedObject var models: DeskModels
    @ObservedObject var model: DeskModel
    @ObservedObject private var account: AccountModel
    @ObservedObject private var benchmarkStore: RouteQualityBenchmarkStore
    @ObservedObject private var portMappings: PortMappingManager
    @Binding var showOptions: Bool
    let openCaps: () -> Void
    let openTraffic: () -> Void
    let openEffects: () -> Void
    let openBenchmark: (ConnectionRecord?) -> Void
    var openRelayWorkspace: (() -> Void)? = nil
    var openPortMappingWorkspace: ((ConnectionRecord?) -> Void)? = nil
    let selectedRecord: ConnectionRecord?
    let selectRecord: ((ConnectionRecord) -> Void)?
    @Binding var showNewConnection: Bool
    @Binding var openRecordRequest: UUID?
    @Binding var fileTransferRecordRequest: UUID?
    @State private var showRelaySettings = false
    @State private var wakeConfigurationRecord: ConnectionRecord?
    @State private var idConnectEntry: IDConnectEntry?

    private struct IDConnectEntry: Identifiable {
        let id = UUID()
        let nid: Int?
    }

    init(
        models: DeskModels,
        model: DeskModel,
        showOptions: Binding<Bool>,
        openCaps: @escaping () -> Void,
        openTraffic: @escaping () -> Void,
        openEffects: @escaping () -> Void,
        openBenchmark: @escaping (ConnectionRecord?) -> Void,
        openRelayWorkspace: (() -> Void)? = nil,
        openPortMappingWorkspace: ((ConnectionRecord?) -> Void)? = nil,
        selectedRecord: ConnectionRecord? = nil,
        selectRecord: ((ConnectionRecord) -> Void)? = nil,
        showNewConnection: Binding<Bool> = .constant(false),
        openRecordRequest: Binding<UUID?> = .constant(nil),
        fileTransferRecordRequest: Binding<UUID?> = .constant(nil)
    ) {
        self.models = models
        self.model = model
        self._account = ObservedObject(wrappedValue: models.services.account)
        self._benchmarkStore = ObservedObject(wrappedValue: model.routeBenchmarkStore)
        self._portMappings = ObservedObject(wrappedValue: model.portMappings)
        self._showOptions = showOptions
        self.openCaps = openCaps
        self.openTraffic = openTraffic
        self.openEffects = openEffects
        self.openBenchmark = openBenchmark
        self.openRelayWorkspace = openRelayWorkspace
        self.openPortMappingWorkspace = openPortMappingWorkspace
        self.selectedRecord = selectedRecord
        self.selectRecord = selectRecord
        self._showNewConnection = showNewConnection
        self._openRecordRequest = openRecordRequest
        self._fileTransferRecordRequest = fileTransferRecordRequest
    }

    private var locked: Bool { model.active || model.working || model.isRunningRouteBenchmark }

    private var pageFailure: String? {
        guard selectedRecord == nil || selectedRecord?.id == model.selectedConnectionID else { return nil }
        return model.connectionFailure
    }

    private var preFlightSummary: ConnectionPreFlightSummary {
        let capsTitle = !model.capsLockEnabled
            ? "未启用"
            : (model.capsLockRunning ? "已就绪" : "尚未就绪")
        let shortcutsTitle = model.localAccessibility && model.localInputMonitoring
            ? "已就绪"
            : "尚未就绪"
        let clipboardTitle = model.clipboardEnabled
            ? "已开启"
            : "已关闭"
        return ConnectionPreFlightSummary(
            capsLockTitle: capsTitle,
            capsLockReady: model.capsLockEnabled && model.capsLockRunning,
            shortcutsTitle: shortcutsTitle,
            shortcutsReady: model.localAccessibility && model.localInputMonitoring,
            clipboardTitle: clipboardTitle,
            clipboardReady: model.clipboardEnabled
        )
    }

    private var accountDevices: [AccountPeerState]? {
        guard let snapshot = account.snapshot, snapshot.phase == .loggedIn else { return nil }
        return snapshot.devices.filter { !$0.isSelf }
    }

    private var displayedRecords: [ConnectionRecord] {
        guard let accountDevices else { return model.connections }
        return model.connections.filter { record in
            !accountDevices.contains { peer in
                record.address == "qd:\(peer.nid)" || peer.matchesSavedDeviceID(record.deviceID) ||
                    (record.deviceID != nil && record.deviceID == models.services.nativeID(forAccountPeer: peer.uuid))
            }
        }
    }

    var body: some View {
        ConnectionEntryView(
            records: displayedRecords,
            selectedRecord: selectedRecord,
            showNewConnection: $showNewConnection,
            openRecordRequest: $openRecordRequest,
            locked: locked,
            failure: pageFailure,
            status: model.status,
            relayEnabled: model.relayEnabled,
            defaultStrategy: model.relayStrategy,
            retryDraft: { model.hubConnectionDraft },
            nodePicker: RelayNodePicker(model: model),
            showOptions: $showOptions,
            options: { columns, benchmark in
                ConnectionSettingsView(
                    model: model,
                    openCaps: { showOptions = false; openCaps() },
                    openTraffic: openTraffic,
                    openEffects: openEffects,
                    openBenchmark: { showOptions = false; benchmark() },
                    inline: true,
                    inlineColumns: columns
                )
            },
            connect: { draft in
                performAttempt(with: draft) { models.connectFromHub() != nil }
            },
            cancel: { model.stop() },
            clearFailure: model.clearConnectionError,
            quickConnect: { record in
                performAttempt { models.quickConnect(record) != nil }
            },
            remove: model.removeConnection,
            openOptions: { model.canvas.releaseControl(); showOptions = true },
            openCaps: openCaps,
            openRelay: {
                model.canvas.releaseControl()
                if let openRelayWorkspace {
                    openRelayWorkspace()
                } else {
                    showRelaySettings = true
                }
            },
            openBenchmarkDraft: { draft in
                model.hubConnectionDraft = draft
                model.clearConnectionError()
                openBenchmark(nil)
            },
            benchmarkRecord: { openBenchmark($0) },
            openPortMappingRecord: { record in
                openPortMappingWorkspace?(record)
            },
            openPortMappingDraft: openPortMappingWorkspace.map { open in
                { draft in
                    model.hubConnectionDraft = draft
                    model.clearConnectionError()
                    open(nil)
                }
            },
            qualityBadge: historicalQualityBadge(for:),
            runningMappingsCount: { record in
                portMappings.rules.filter { $0.deviceID == record.id && portMappings.isEnabled($0.id) }.count
            },
            preFlight: preFlightSummary,
            lanScanning: model.lanScanning,
            discoveredLANHosts: model.discoveredLANHosts,
            lanScanStatus: model.lanScanStatus,
            toggleLANScan: { model.toggleLANScan() },
            dismissLANScan: { model.stopLANScan(clearResults: true) },
            hasSavedCredentialForDiscovered: { model.hasSavedCredential(for: $0) },
            hasSavedCredentialForRecord: hasSavedCredential,
            selectDiscoveredHost: { discovered in
                performAttempt {
                    model.viewerCode = ""
                    model.targetRelayDeviceID = ""
                    return models.connectOrFillDiscoveredHost(discovered) != nil
                }
            },
            wakeRecord: { model.sendWakeOnLAN(for: $0) },
            configureWakeRecord: { wakeConfigurationRecord = $0 },
            wakeNotice: model.wakeStatusNotice,
            dismissWakeNotice: { model.wakeStatusNotice = nil },
            activeSessions: models.activeSessionSummaries,
            focusSession: { models.focusViewerSession(id: $0) },
            disconnectSession: { models.disconnectViewerSession(id: $0) },
            disconnectAllSessions: { models.disconnectAllViewerSessions() },
            sessionForRecord: { record in
                guard let existing = models.existingSession(for: record),
                      existing.active || existing.working || existing.reconnecting else { return nil }
                return existing.activeSessionSummary
            },
            liveSessionForRecord: { record in
                guard let existing = models.existingSession(for: record), existing.connected else { return nil }
                let badge: String
                if !existing.effectiveViewerCanControl {
                    badge = "仅观看"
                } else if existing.controlling {
                    badge = "控制中"
                } else {
                    badge = "已连接"
                }
                return LiveDeviceSessionOverview(
                    sessionID: existing.sessionID,
                    badgeTitle: badge,
                    connected: existing.connected,
                    controlling: existing.controlling,
                    viewOnlyLocked: existing.viewerViewOnlyLock,
                    effectiveCanControl: existing.effectiveViewerCanControl,
                    resolution: existing.resolution,
                    qualitySummary: existing.videoQualitySummary,
                    frameRate: existing.frameRate,
                    latency: existing.latency,
                    transportLabel: existing.mediaTransportStatus,
                    toggleViewOnly: {
                        existing.setViewerViewOnlyLock(!existing.viewerViewOnlyLock)
                    },
                    enterFullScreen: {
                        models.focusViewerSession(existing)
                        if !existing.isFullScreen {
                            existing.toggleFullScreen()
                        }
                    }
                )
            },
            selectRecord: selectRecord,
            openReceivedFiles: {
                model.canvas.releaseControl()
                model.openReceivedFiles()
            },
            viewerViewOnlyLocked: model.viewerViewOnlyLock,
            toggleViewerViewOnly: {
                model.setViewerViewOnlyLock(!model.viewerViewOnlyLock)
            },
            relayNodeNames: model.relayNodeNames,
            relayOptions: model.switchableRelayOptions(for:),
            probeRelayOptions: model.probeRelayNodes(for:),
            connectViaRelayNode: { record, node in
                performAttempt { models.connectSavedRecord(record, viaRelayNode: node) != nil }?.message
            },
            openFileTransferRecord: { models.openFileTransfer($0) },
            openFileTransferDraft: { models.openFileTransfer($0) },
            fileTransferRecordRequest: $fileTransferRecordRequest,
            hasFileTransferCredential: models.canOpenFileTransferWithoutPrompt,
            accountDevices: accountDevices,
            openAccountDevice: { peer in _ = performAttempt { models.connectAccountDevice(peer) != nil } },
            openIDConnect: { idConnectEntry = IDConnectEntry(nid: nil) },
            idConnectUnavailable: account.snapshot?.phase == .loggedIn
                ? (account.snapshot?.server.features.idConnect == true ? nil : "账号服务未开放 ID 连接") : "登录账号后可用",
            allowsStandaloneForRecord: { record in
                guard let address = try? AccountAddress.parsed(record.address) else { return true }
                return accountDevices?.contains { $0.nid == address.nid } == true
            }
        )
        .sheet(item: $idConnectEntry) { entry in
            IDConnectSheet(nid: entry.nid, account: account) { address, secret, save in
                performAttempt { models.connectByID(address, secret: secret, save: save) != nil }?.message
            }
        }
        .onChange(of: models.requestedIDCode, initial: true) { _, nid in
            guard let nid, account.isLoggedIn else { return }
            models.requestedIDCode = nil
            idConnectEntry = IDConnectEntry(nid: nid)
            NSApp.activate()
        }
        .sheet(isPresented: $showRelaySettings) {
            RelaySettingsView(
                enabled: model.relayEnabled, nodes: model.manualRelayNodes, deviceID: model.relayDeviceID,
                locked: model.relaySettingsLocked, nodeNames: model.manualRelayNodeNames, accountNodes: model.accountRelayNodes,
                measurements: model.relayNodeMeasurements, nodeInfos: model.relayNodeInfos,
                probing: model.relayProbing, measure: { model.measureRelayNodes() },
                loadTrust: model.relayCertificate,
                saveNode: model.saveRelayNode(address:name:accessCode:certificate:),
                save: model.saveRelayConfiguration(enabled:nodes:nodeNames:deviceID:)
            )
        }
        .sheet(item: $wakeConfigurationRecord) { record in
            WakeOnLANConfigurationSheet(
                record: record,
                relayNodeNames: model.relayNodeNames,
                save: { configuration in
                    try model.saveWakeOnLAN(configuration, for: record.id)
                },
                sendWakeNow: { configuration in
                    try model.saveWakeOnLAN(configuration, for: record.id)
                    if let updated = model.connections.first(where: { $0.id == record.id }) {
                        model.sendWakeOnLAN(for: updated)
                    }
                }
            )
        }
        .onReceive(NotificationCenter.default.publisher(for: SystemQuitHandler.dismissSheets)) { _ in
            showRelaySettings = false
            wakeConfigurationRecord = nil
            idConnectEntry = nil
        }
    }

    private func hasSavedCredential(_ record: ConnectionRecord) -> Bool {
        guard let address = try? AccountAddress.parsed(record.address) else {
            return (try? KeyStore.load(account: "remote." + record.id.uuidString)) != nil
        }
        if accountDevices?.contains(where: { $0.nid == address.nid }) == true { return true }
        guard let owner = AccountInstallationBinding(snapshot: account.snapshot), let trusted = try? TrustedIDHost.load(record: record.id) else {
            return false
        }
        return trusted.peer.nid == address.nid && trusted.owner == owner
    }

    private func performAttempt(with draft: ConnectionEntryDraft? = nil, _ start: () -> Bool) -> ConnectionEntryAttemptFailure? {
        let previous = model.hubConnectionDraft
        if let draft { model.hubConnectionDraft = draft }
        model.clearConnectionError()
        guard !start() else { return nil }
        // Failed inputs stay in this sheet. The hub's last accepted inputs still serve mapping and diagnostics.
        let failure = ConnectionEntryAttemptFailure(
            draft: model.hubConnectionDraft,
            message: model.connectionFailure ?? "暂时无法发起连接，请稍后重试。"
        )
        model.hubConnectionDraft = previous
        model.clearConnectionError()
        return failure
    }

    private func historicalQualityBadge(for record: ConnectionRecord) -> ConnectionRecordCardBadge? {
        let descriptor = model.buildRouteBenchmarkTargetDescriptor(for: record)
        guard descriptor.hasIdentity else { return nil }
        let runs = benchmarkStore.archive.runs(matching: descriptor)
        guard let assessment = RouteBenchmarkHistoryEvaluator.assess(runs: runs, targetOverride: descriptor) else {
            return nil
        }
        let rttSuffix: String
        if let rtt = assessment.recommendedRoute?.meanRTTMilliseconds, rtt.isFinite {
            let formatted = rtt < 10 ? String(format: "%.1f ms", rtt) : String(format: "%.0f ms", rtt)
            rttSuffix = " · \(formatted)"
        } else {
            rttSuffix = ""
        }
        let tone: ConnectionRecordCardBadge.Tone
        switch assessment.overallGrade {
        case .excellent: tone = .good
        case .good: tone = .info
        case .fair: tone = .caution
        case .poor, .unreachable: tone = .neutral
        }
        return ConnectionRecordCardBadge(
            text: "历史 \(assessment.overallScore) \(assessment.overallGrade.title)\(rttSuffix)",
            tone: tone
        )
    }
}

private struct IDConnectSheet: View {
    @ObservedObject var account: AccountModel
    @Environment(\.dismiss) private var dismiss
    @State private var address: String
    @State private var secret = ""
    @State private var save = true
    @State private var failure: String?
    private let connect: (AccountAddress, String?, Bool) -> String?

    init(nid: Int?, account: AccountModel, connect: @escaping (AccountAddress, String?, Bool) -> String?) {
        _address = State(initialValue: nid.map(String.init) ?? "")
        self.account = account
        self.connect = connect
    }

    private var target: AccountAddress? { try? AccountIDConnection.parseAddress(address) }
    private var requiresProof: Bool {
        target.map { candidate in account.snapshot?.devices.contains { $0.nid == candidate.nid && !$0.isSelf } != true } ?? true
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 14) {
            Text("通过设备 ID 连接").font(.title2.weight(.semibold))
            TextField("9 位设备 ID", text: $address)
                .accessibilityLabel("设备 ID")
                .textFieldStyle(.roundedBorder)
            if requiresProof {
                SecureField("验证码或固定密码", text: $secret)
                    .accessibilityLabel("验证码或固定密码")
                    .textFieldStyle(.roundedBorder)
            }
            Toggle("连接成功后保存设备", isOn: $save)
            if let failure { Text(failure).foregroundStyle(DeskPalette.amber).fixedSize(horizontal: false, vertical: true) }
            HStack(spacing: 10) {
                Spacer()
                Button("取消") { dismiss() }.keyboardShortcut(.cancelAction)
                Button("连接") {
                    guard let target else { return }
                    let proof = secret.isEmpty ? nil : secret
                    secret = ""
                    failure = connect(target, proof, save)
                    if failure == nil { dismiss() }
                }.buttonStyle(DeskButtonStyle(.primary))
                    .keyboardShortcut(.defaultAction)
                    .disabled(target == nil || account.snapshot?.phase != .loggedIn || (requiresProof && secret.isEmpty))
            }
        }
        .padding(24)
        .frame(width: 410)
        .deskSurface()
        .onDisappear { secret = "" }
    }
}

private struct WakeOnLANConfigurationSheet: View {
    private enum Field: Hashable { case mac, broadcast, port }
    let record: ConnectionRecord
    let relayNodeNames: [String: String]
    let save: (WakeOnLANConfiguration?) throws -> Void
    let sendWakeNow: (WakeOnLANConfiguration) throws -> Void
    @Environment(\.dismiss) private var dismiss

    @State private var macAddress: String
    @State private var broadcastAddress: String
    @State private var port: String
    @State private var errorMessage: String?
    @FocusState private var focusedField: Field?

    init(
        record: ConnectionRecord,
        relayNodeNames: [String: String],
        save: @escaping (WakeOnLANConfiguration?) throws -> Void,
        sendWakeNow: @escaping (WakeOnLANConfiguration) throws -> Void
    ) {
        self.record = record
        self.relayNodeNames = relayNodeNames
        self.save = save
        self.sendWakeNow = sendWakeNow
        _macAddress = State(initialValue: record.wakeOnLAN?.macAddress.formatted ?? "")
        _broadcastAddress = State(initialValue: record.wakeOnLAN?.broadcastAddress ?? "")
        _port = State(initialValue: String(record.wakeOnLAN?.port ?? WakeOnLANConfiguration.defaultPort))
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 15) {
            VStack(alignment: .leading, spacing: 5) {
                Text("配置网络唤醒")
                    .font(.system(size: 20, weight: .bold))
                    .accessibilityAddTraits(.isHeader)
                Text("目标设备 \(ConnectionEntryPresentation.title(record)) · \(ConnectionEntryPresentation.endpoint(record, relayNodeNames: relayNodeNames))")
                    .font(.system(size: 13))
                    .foregroundStyle(DeskPalette.secondary)
            }

            VStack(alignment: .leading, spacing: 13) {
                VStack(alignment: .leading, spacing: 6) {
                    Text("有线网卡 MAC 地址")
                        .font(.system(size: 12.5, weight: .medium))
                        .foregroundStyle(DeskPalette.secondary)
                    TextField("例如 AA:BB:CC:DD:EE:FF", text: $macAddress)
                        .font(.system(size: 13, design: .monospaced))
                        .focused($focusedField, equals: .mac)
                        .deskInputBox(focused: focusedField == .mac)
                        .accessibilityLabel("有线网卡物理 MAC 地址")
                }

                HStack(alignment: .top, spacing: 12) {
                    VStack(alignment: .leading, spacing: 6) {
                        Text("广播地址（可选）")
                            .font(.system(size: 12.5, weight: .medium))
                            .foregroundStyle(DeskPalette.secondary)
                        TextField("留空自动匹配活跃子网", text: $broadcastAddress)
                            .font(.system(size: 13, design: .monospaced))
                            .focused($focusedField, equals: .broadcast)
                            .deskInputBox(focused: focusedField == .broadcast)
                            .accessibilityLabel("广播地址，可留空")
                    }
                    VStack(alignment: .leading, spacing: 6) {
                        Text("UDP 端口")
                            .font(.system(size: 12.5, weight: .medium))
                            .foregroundStyle(DeskPalette.secondary)
                        TextField("9", text: $port)
                            .font(.system(size: 13, design: .monospaced))
                            .focused($focusedField, equals: .port)
                            .deskInputBox(focused: focusedField == .port)
                            .frame(width: 98)
                            .accessibilityLabel("网络唤醒 UDP 端口")
                    }
                }
            }

            Text("通常需要有线以太网，并在目标 Mac 开启「唤醒以供网络访问」。发送魔术包不保证实际唤醒。")
                .font(.system(size: 12.5))
                .foregroundStyle(DeskPalette.secondary)
                .fixedSize(horizontal: false, vertical: true)

            if let errorMessage {
                DeskCalloutBox(message: errorMessage, symbol: "exclamationmark.circle", tone: .danger)
            }

            HStack(spacing: 10) {
                if record.wakeOnLAN != nil {
                    Button("清除配置", role: .destructive) {
                        do {
                            try save(nil)
                            dismiss()
                        } catch {
                            errorMessage = error.localizedDescription
                        }
                    }
                    .buttonStyle(DeskButtonStyle(.danger))
                }
                Spacer()
                Button("取消") { dismiss() }
                    .buttonStyle(DeskButtonStyle(.secondary))
                    .keyboardShortcut(.cancelAction)
                Button("保存并立即唤醒") {
                    do {
                        let config = try parsedConfiguration()
                        try sendWakeNow(config)
                        dismiss()
                    } catch {
                        errorMessage = error.localizedDescription
                    }
                }
                .buttonStyle(DeskButtonStyle(.secondary))
                Button("保存") {
                    do {
                        let config = try parsedConfiguration()
                        try save(config)
                        dismiss()
                    } catch {
                        errorMessage = error.localizedDescription
                    }
                }
                .buttonStyle(DeskButtonStyle(.primary))
                .keyboardShortcut(.defaultAction)
            }
            .padding(.top, 6)
        }
        .padding(26)
        .frame(width: 520)
        .deskSurface()
        .onAppear { focusedField = .mac }
    }

    private func parsedConfiguration() throws -> WakeOnLANConfiguration {
        let mac = try MACAddress(parsing: macAddress)
        let cleanPort = port.trimmingCharacters(in: .whitespacesAndNewlines)
        guard let portNumber = UInt16(cleanPort), portNumber > 0 else {
            throw DeskError.invalid("网络唤醒 UDP 端口需为 1 到 65535 的整数")
        }
        return try WakeOnLANConfiguration(
            macAddress: mac,
            broadcastAddress: broadcastAddress,
            port: portNumber
        )
    }
}
