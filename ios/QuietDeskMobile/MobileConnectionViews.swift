#if os(iOS)
import QuietDeskCore
import SwiftUI
import UIKit
import UniformTypeIdentifiers

struct MobileApplicationOnlyToggle: View {
    @Binding var enabled: Bool
    var compact = false

    var body: some View {
        Toggle(isOn: $enabled) {
            VStack(alignment: .leading, spacing: 4) {
                Text(QuietDeskText.text(compact ? "仅应用" : "仅应用模式"))
                    .font(.subheadline.weight(.medium))
                if !compact {
                    Text(QuietDeskText.text("个人连接将直接选择远端 Mac 的应用或窗口，不能切换到完整桌面。"))
                        .font(.caption).foregroundStyle(.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                }
            }
        }
        .tint(MobilePalette.brand)
        .accessibilityIdentifier("mobile.applicationOnly")
    }
}

struct MobileRootView: View {
    private enum Tab: String, CaseIterable {
        case connect, devices, settings

        var title: String {
            switch self {
            case .connect: QuietDeskText.text("连接")
            case .devices: QuietDeskText.text("设备")
            case .settings: QuietDeskText.text("设置")
            }
        }

        var symbol: String {
            switch self {
            case .connect: "link"
            case .devices: "desktopcomputer"
            case .settings: "gearshape"
            }
        }
    }

    private enum DeviceFilter: CaseIterable {
        case saved, nearby, account

        var title: String {
            switch self {
            case .saved: QuietDeskText.text("已保存")
            case .nearby: QuietDeskText.text("附近设备")
            case .account: QuietDeskText.text("账号设备")
            }
        }
    }

    private enum Sheet: Hashable, Identifiable {
        case editor, invite, scanner, help, relay, outboundProxy, tailnet, portMapping, update, diagnostics
        case account(MobileEnrollmentLink?)
        case accountLines
        case idConnection(AccountAddress?, recordID: UUID?)

        var id: Self { self }
    }

    @ObservedObject var viewModel: MobileHomeViewModel
    @ObservedObject private var account: MobileAccountManager
    @Environment(\.scenePhase) private var scenePhase
    @Environment(\.dynamicTypeSize) private var dynamicTypeSize
    @State private var tab: Tab = .connect
    @State private var filter: DeviceFilter = .saved
    @State private var sheet: Sheet?
    @State private var queuedSheet: Sheet?
    @State private var sheetInFlight = false
    @State private var showingSession = false
    @State private var codeSheetAfterSession: Sheet?
    @State private var editorDraft = ConnectionEditorDraft()
    @State private var deleteCandidate: ConnectionRecord?

    init(viewModel: MobileHomeViewModel) {
        self.viewModel = viewModel
        self.account = viewModel.account
    }

    var body: some View {
        NavigationStack {
            VStack(spacing: 0) {
                header
                switch tab {
                case .connect: connectionPage
                case .devices: devicesPage
                case .settings: settingsPage
                }
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity)
            .background(MobilePalette.page.ignoresSafeArea())
            .safeAreaInset(edge: .bottom, spacing: 0) { tabBar }
            .toolbar(.hidden, for: .navigationBar)
            .navigationDestination(for: MobileDeviceRoute.self) { route in
                MobileDeviceDetails(account: account, book: account.addressBook, route: route,
                                    applicationOnly: $viewModel.applicationOnly) { peer, viewOnly in
                    viewModel.connectAccount(peer, viewOnly: viewOnly)
                }
            }
        }
        .tint(MobilePalette.brand)
        .sheet(item: $sheet, onDismiss: sheetDismissed) { item in
            sheetContent(item)
                .tint(MobilePalette.brand)
        }
        .fullScreenCover(isPresented: $showingSession, onDismiss: sessionDismissed) {
            if let session = viewModel.activeSession {
                MobileSessionContainerView(session: session, onClose: closeSession) {
                    guard let address = session.idAddress else { return }
                    let recordID = session.existingIDRecord
                    if session.requiresApplicationOnly { viewModel.applicationOnly = true }
                    codeSheetAfterSession = .idConnection(address, recordID: recordID)
                    closeSession()
                }
            }
        }
        .onAppear {
            account.setForeground(scenePhase != .background)
            account.resumeIfConfigured()
            viewModel.updater.maybePerformAutomaticCheck(isSessionActive: viewModel.activeSession != nil)
        }
        .onChange(of: scenePhase) { _, phase in
            if phase != .inactive { account.setForeground(phase == .active) }
        }
        .onChange(of: viewModel.activeSession != nil) { _, hasSession in
            if hasSession && !sheetInFlight {
                showingSession = true
            }
        }
        .confirmationDialog(
            "删除已保存的设备？",
            isPresented: Binding(
                get: { deleteCandidate != nil },
                set: { if !$0 { deleteCandidate = nil } }
            ),
            titleVisibility: .visible,
            presenting: deleteCandidate
        ) { record in
            Button("删除设备", role: .destructive) { viewModel.deleteRecord(record) }
        } message: { record in
            Text("将从此设备删除「\(record.displayName)」的连接记录和配对码。")
        }
        .alert(
            "提示",
            isPresented: Binding(
                get: { viewModel.alertMessage != nil && !sheetInFlight && !showingSession },
                set: { if !$0 { viewModel.alertMessage = nil } }
            )
        ) {
            Button(QuietDeskText.text("确定"), role: .cancel) { viewModel.alertMessage = nil }
        } message: {
            Text(QuietDeskText.text(viewModel.alertMessage ?? ""))
        }
    }

    private var header: some View {
        HStack(spacing: 10) {
            Image("QuietDeskBrand")
                .resizable()
                .scaledToFit()
                .frame(width: 30, height: 30)
                .accessibilityHidden(true)
            Text("QuietDesk")
                .font(.title3.weight(.bold))
                .tracking(-0.45)
                .lineLimit(1)
                .minimumScaleFactor(0.65)
                .foregroundStyle(MobilePalette.ink)
            Spacer(minLength: 0)
            if tab != .settings {
                MobileApplicationOnlyToggle(enabled: $viewModel.applicationOnly, compact: true)
                    .fixedSize(horizontal: true, vertical: false)
            }
            switch tab {
            case .connect:
                headerButton(QuietDeskText.text("连接帮助"), symbol: "questionmark.circle") { show(.help) }
            case .devices:
                headerButton(QuietDeskText.text("新建连接"), symbol: "plus") { openEditor() }
            case .settings:
                Color.clear.frame(width: 44, height: 44).accessibilityHidden(true)
            }
        }
        .frame(minHeight: 56)
        .padding(.leading, 20)
        .padding(.trailing, 12)
        .frame(maxWidth: 610)
        .frame(maxWidth: .infinity)
    }

    private func headerButton(
        _ title: String,
        symbol: String,
        action: @escaping () -> Void
    ) -> some View {
        Button(action: action) {
            Image(systemName: symbol)
                .font(.system(size: 20, weight: .medium))
                .frame(width: 44, height: 44)
                .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .foregroundStyle(MobilePalette.brand)
        .accessibilityLabel(Text(title))
    }

    private var tabBar: some View {
        HStack(spacing: 0) {
            ForEach(Tab.allCases, id: \.self) { item in
                Button {
                    tab = item
                } label: {
                    VStack(spacing: 3) {
                        Image(systemName: item.symbol)
                            .font(.system(size: 18, weight: tab == item ? .semibold : .medium))
                            .accessibilityHidden(true)
                        Text(item.title).font(.caption2.weight(.semibold))
                            .lineLimit(1)
                            .minimumScaleFactor(0.65)
                    }
                    .foregroundStyle(tab == item ? MobilePalette.brand : MobilePalette.muted)
                    .frame(maxWidth: .infinity, minHeight: 53)
                    .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .accessibilityAddTraits(tab == item ? .isSelected : [])
            }
        }
        .frame(maxWidth: 610)
        .frame(maxWidth: .infinity)
        .padding(.top, 3)
        .background(alignment: .top) {
            MobilePalette.surface.ignoresSafeArea(edges: .bottom)
        }
        .overlay(alignment: .top) {
            Rectangle().fill(MobilePalette.line).frame(height: 1).allowsHitTesting(false)
        }
    }

    private var connectionPage: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 12) {
                MobilePageTitle(title: LocalizedStringKey(QuietDeskText.text("连接设备")))
                VStack(spacing: 9) {
                    Button { show(.scanner) } label: { scanCard }
                        .buttonStyle(.plain)
                        .accessibilityElement(children: .combine)
                    let layout = dynamicTypeSize.isAccessibilitySize
                        ? AnyLayout(VStackLayout(spacing: 9)) : AnyLayout(HStackLayout(spacing: 9))
                    layout {
                        Button { show(.invite) } label: {
                            Label(QuietDeskText.text("粘贴邀请"), systemImage: "clipboard")
                        }
                        Button { openEditor() } label: {
                            Label(QuietDeskText.text("手动输入"), systemImage: "square.and.pencil")
                        }
                    }
                    .buttonStyle(MobileActionStyle())
                }
                Button { show(.idConnection(nil, recordID: nil)) } label: {
                    MobileEntryRow(title: QuietDeskText.text("通过设备 ID 连接"),
                                   subtitle: account.snapshot?.phase == .loggedIn ? nil : QuietDeskText.text("请先登录账号"),
                                   symbol: "number", available: account.snapshot?.phase == .loggedIn,
                                   accessory: account.snapshot?.phase == .loggedIn ? "chevron.right" : "")
                        .mobileCard(radius: 14)
                }
                .buttonStyle(.plain)
                .disabled(account.snapshot?.phase != .loggedIn)
                .accessibilityIdentifier("mobile.idConnection")
                MobileAccountDevicesSection(account: account, onTeamConnect: viewModel.connectTeamDevice) { viewModel.connectAccount($0) }

                VStack(alignment: .leading, spacing: 8) {
                    HStack(spacing: 8) {
                        Text(QuietDeskText.text("常用设备"))
                            .font(.headline)
                            .foregroundStyle(MobilePalette.ink)
                            .accessibilityAddTraits(.isHeader)
                        Spacer(minLength: 4)
                        if !viewModel.savedRecords.isEmpty {
                            Button {
                                viewModel.searchText = ""
                                filter = .saved
                                tab = .devices
                            } label: {
                                HStack(spacing: 5) {
                                    Text(QuietDeskText.text("全部设备"))
                                    Image(systemName: "chevron.right").accessibilityHidden(true)
                                }
                                .font(.footnote.weight(.semibold))
                                .frame(minHeight: 44)
                                .contentShape(Rectangle())
                            }
                            .buttonStyle(.plain)
                            .foregroundStyle(MobilePalette.brand)
                        }
                    }

                    if viewModel.savedRecords.isEmpty {
                        MobileEmptyState(
                            title: LocalizedStringKey(QuietDeskText.text("还没有保存的设备")),
                            message: LocalizedStringKey(QuietDeskText.text("从上方扫码、粘贴邀请或手动输入。")),
                            symbol: "desktopcomputer"
                        )
                    } else if !homeRecords.isEmpty {
                        VStack(spacing: 0) {
                            let recent = Array(homeRecords.prefix(2))
                            ForEach(recent) { record in
                                if record.id != recent.first?.id {
                                    Rectangle().fill(MobilePalette.line).frame(height: 1)
                                }
                                Button { viewModel.connectSaved(record) } label: {
                                    savedEntry(record, compact: true, accessory: "arrow.up.right")
                                }
                                .buttonStyle(.plain)
                            }
                        }
                        .mobileCard()
                    }
                }
            }
            .padding(.horizontal, 20)
            .padding(.top, 10)
            .padding(.bottom, 22)
            .frame(maxWidth: 610)
            .frame(maxWidth: .infinity)
        }
        .scrollIndicators(.hidden)
    }

    private var homeRecords: [ConnectionRecord] {
        guard let state = account.snapshot, state.phase == .loggedIn || state.phase == .suspended else {
            return viewModel.savedRecords
        }
        return viewModel.savedRecords.filter { record in
            !state.devices.contains { !$0.isSelf && viewModel.matches(record, to: $0) }
        }
    }

    private var scanCard: some View {
        HStack(spacing: 12) {
            VStack(alignment: .leading, spacing: 5) {
                Text(QuietDeskText.text("扫码连接")).font(.title2.weight(.bold))
                Text(QuietDeskText.text("在电脑端打开连接二维码")).font(.footnote)
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            if !dynamicTypeSize.isAccessibilitySize { ScanCardMark().accessibilityHidden(true) }
        }
        .foregroundStyle(.white)
        .padding(.horizontal, 16)
        .padding(.vertical, 18)
        .frame(
            minHeight: 116,
            alignment: .leading
        )
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(alignment: .trailing) {
            LinearGradient(
                colors: [Color(red: 0.14, green: 0.29, blue: 0.62), Color(red: 0.21, green: 0.40, blue: 0.74)],
                startPoint: .leading,
                endPoint: .trailing
            )
        }
        .clipShape(RoundedRectangle(cornerRadius: 20, style: .continuous))
        .contentShape(RoundedRectangle(cornerRadius: 20, style: .continuous))
    }

    private var devicesPage: some View {
        List {
            Section {
                VStack(alignment: .leading, spacing: 13) {
                    MobilePageTitle(title: LocalizedStringKey(QuietDeskText.text("我的设备")))
                    HStack(spacing: 8) {
                        Image(systemName: "magnifyingglass")
                            .foregroundStyle(MobilePalette.muted)
                            .accessibilityHidden(true)
                        TextField(QuietDeskText.text("搜索设备名称或地址"), text: $viewModel.searchText)
                            .font(.body)
                            .foregroundStyle(MobilePalette.ink)
                            .textInputAutocapitalization(.never)
                            .autocorrectionDisabled()
                            .accessibilityLabel(QuietDeskText.text("搜索设备名称或地址"))
                        if !viewModel.searchText.isEmpty {
                            Button { viewModel.searchText = "" } label: {
                                Image(systemName: "xmark.circle.fill")
                                    .font(.subheadline)
                                    .foregroundStyle(MobilePalette.muted)
                                    .frame(width: 44, height: 44)
                            }
                            .buttonStyle(.borderless)
                            .accessibilityLabel(QuietDeskText.text("清除搜索"))
                        }
                    }
                    .padding(.horizontal, 11)
                    .frame(minHeight: 49)
                    .mobileCard(radius: 13)

                    if dynamicTypeSize.isAccessibilitySize {
                        deviceSourcePicker.pickerStyle(.menu)
                    } else {
                        deviceSourcePicker.pickerStyle(.segmented)
                    }
                }
            }
            .listRowInsets(EdgeInsets(top: 10, leading: 0, bottom: 0, trailing: 0))
            .listRowBackground(Color.clear)

            Section {
                switch filter {
                case .saved: savedDeviceRows
                case .nearby: nearbyDeviceRows
                case .account:
                    if AccountDirectoryMembership(account.snapshot) != nil {
                        MobileAccountDevicesSection(account: account, query: viewModel.searchText, onTeamConnect: viewModel.connectTeamDevice) { viewModel.connectAccount($0) }
                    } else {
                        MobileEmptyState(title: "账号设备", message: "登录账号后可查看和同步设备。", symbol: "person.crop.circle")
                    }
                }
            }
        }
        .listStyle(.insetGrouped)
        .listSectionSpacing(12)
        .scrollContentBackground(.hidden)
        .scrollDismissesKeyboard(.interactively)
        .frame(maxWidth: 610)
        .frame(maxWidth: .infinity)
    }

    private var deviceSourcePicker: some View {
        Picker(QuietDeskText.text("设备来源"), selection: $filter) {
            ForEach(DeviceFilter.allCases, id: \.self) { item in
                Text(item.title).tag(item)
            }
        }
    }

    @ViewBuilder
    private var savedDeviceRows: some View {
        if viewModel.filteredRecords.isEmpty {
            if viewModel.searchText.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                MobileEmptyState(title: "暂无保存设备", message: "从连接页扫码、粘贴邀请或手动添加。", symbol: "desktopcomputer")
                    .listRowInsets(EdgeInsets())
                    .listRowBackground(Color.clear)
            } else {
                emptySearchRow
            }
        } else {
            ForEach(viewModel.filteredRecords) { record in
                HStack(spacing: 0) {
                    Button { viewModel.connectSaved(record) } label: {
                        savedEntry(record, compact: false, accessory: "")
                    }
                    .buttonStyle(.plain)
                    Menu {
                        Button { edit(record) } label: { Label(QuietDeskText.text("编辑连接"), systemImage: "pencil") }
                        if record.wakeOnLAN != nil {
                            Button { viewModel.sendWakeOnLAN(record) } label: { Label("唤醒设备", systemImage: "power") }
                        }
                        Button(role: .destructive) { deleteCandidate = record } label: {
                            Label("删除设备", systemImage: "trash")
                        }
                    } label: {
                        Image(systemName: "ellipsis")
                            .font(.system(size: 17, weight: .semibold))
                            .foregroundStyle(MobilePalette.brand)
                            .frame(width: 44, height: 44)
                            .contentShape(Rectangle())
                    }
                    .buttonStyle(.borderless)
                    .accessibilityLabel("\(record.displayName)的更多操作")
                }
                .listRowInsets(EdgeInsets())
                .listRowBackground(MobilePalette.surface)
                .swipeActions(edge: .trailing, allowsFullSwipe: false) {
                    Button(role: .destructive) { deleteCandidate = record } label: {
                        Label("删除", systemImage: "trash")
                    }
                    Button { edit(record) } label: { Label("编辑", systemImage: "pencil") }
                        .tint(MobilePalette.action)
                }
                .swipeActions(edge: .leading, allowsFullSwipe: false) {
                    if record.wakeOnLAN != nil {
                        Button { viewModel.sendWakeOnLAN(record) } label: { Label("唤醒", systemImage: "power") }
                            .tint(.orange)
                    }
                }
            }
        }
    }

    @ViewBuilder
    private var nearbyDeviceRows: some View {
        let query = viewModel.searchText.trimmingCharacters(in: .whitespacesAndNewlines)
        let hosts = viewModel.discoveredHosts.filter { host in
            query.isEmpty || host.serviceName.localizedCaseInsensitiveContains(query)
                || host.endpointLabel.localizedCaseInsensitiveContains(query)
        }
        if hosts.isEmpty {
            if query.isEmpty {
                MobileEmptyState(
                    title: "暂未发现局域网设备",
                    message: "检查手机和远端设备是否在同一网络，并确认对方已开启共享。",
                    symbol: "wifi"
                )
                .listRowInsets(EdgeInsets())
                .listRowBackground(Color.clear)
            } else {
                emptySearchRow
            }
        } else {
            ForEach(hosts) { host in
                let existing = BonjourDiscovery.matchingRecord(for: host, in: viewModel.savedRecords)
                Button { connectDiscovered(host, existing: existing) } label: {
                    MobileEntryRow(
                        title: host.serviceName,
                        subtitle: "\(host.endpointLabel) · \(existing == nil ? "配对" : "已保存")",
                        symbol: "desktopcomputer",
                        available: true
                    )
                }
                .buttonStyle(.plain)
                .listRowInsets(EdgeInsets())
                .listRowBackground(MobilePalette.surface)
            }
        }
    }

    private var emptySearchRow: some View {
        MobileEmptyState(title: "未找到设备", message: "试试其他设备名称或地址。", symbol: "magnifyingglass")
            .listRowInsets(EdgeInsets())
            .listRowBackground(Color.clear)
    }

    private var settingsPage: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 19) {
                MobilePageTitle(title: LocalizedStringKey(QuietDeskText.text("设置")))
                VStack(alignment: .leading, spacing: 8) {
                    sectionTitle(LocalizedStringKey(QuietDeskText.text("网络")))
                        .padding(.leading, 4)
                    VStack(spacing: 0) {
                        if AccountLinePresentation.showsLines(account.snapshot) {
                            settingsRow("账号线路", symbol: "point.3.connected.trianglepath.dotted", item: .accountLines)
                            Rectangle().fill(MobilePalette.line).frame(height: 1)
                        }
                        settingsRow(
                            "Tailscale / Headscale",
                            subtitle: "组网登录与连接状态",
                            symbol: "network",
                            item: .tailnet
                        )
                        Rectangle().fill(MobilePalette.line).frame(height: 1)
                        settingsRow(
                            "自建中继节点",
                            subtitle: "节点、证书与线路策略",
                            symbol: "server.rack",
                            item: .relay
                        )
                        Rectangle().fill(MobilePalette.line).frame(height: 1)
                        settingsRow(
                            "出站代理",
                            subtitle: "账号、中继与设备直连",
                            symbol: "network.badge.shield.half.filled",
                            item: .outboundProxy
                        )
                        Rectangle().fill(MobilePalette.line).frame(height: 1)
                        settingsRow(
                            "TCP 端口映射",
                            subtitle: "管理本地到远端的映射",
                            symbol: "arrow.left.arrow.right.square",
                            item: .portMapping
                        )
                    }
                    .mobileCard()
                }
                VStack(alignment: .leading, spacing: 8) {
                    sectionTitle(LocalizedStringKey(QuietDeskText.text("应用")))
                        .padding(.leading, 4)
                    VStack(spacing: 0) {
                        settingsRow("账号", symbol: "person.crop.circle", item: .account(nil))
                        Rectangle().fill(MobilePalette.line).frame(height: 1)
                        settingsRow("检查更新", symbol: "arrow.up.circle", item: .update)
                        Rectangle().fill(MobilePalette.line).frame(height: 1)
                        settingsRow("匿名诊断报告", symbol: "doc.text.magnifyingglass", item: .diagnostics)
                    }
                    .mobileCard()
                }
            }
            .padding(.horizontal, 20)
            .padding(.top, 10)
            .padding(.bottom, 22)
            .frame(maxWidth: 610)
            .frame(maxWidth: .infinity)
        }
        .scrollIndicators(.hidden)
    }

    private func sectionTitle(_ title: LocalizedStringKey) -> some View {
        Text(title).font(.headline).foregroundStyle(MobilePalette.ink).accessibilityAddTraits(.isHeader)
    }

    private func settingsRow(_ title: String, subtitle: String? = nil, symbol: String, item: Sheet) -> some View {
        Button { show(item) } label: {
            MobileEntryRow(title: QuietDeskText.text(title), subtitle: subtitle.map { QuietDeskText.text($0) }, symbol: symbol)
        }
        .buttonStyle(.plain)
    }

    private func savedEntry(_ record: ConnectionRecord, compact: Bool, accessory: String) -> some View {
        let nearby = viewModel.discoveredHosts.contains { host in
            BonjourDiscovery.matchingRecord(for: host, in: viewModel.savedRecords)?.id == record.id
        }
        var details = [String]()
        if !compact {
            if !record.address.isEmpty {
                let rawAddress = record.address
                if let accountAddress = try? AccountAddress.parsed(rawAddress) {
                    details.append(accountAddress.displayName)
                } else {
                    let needsBrackets = rawAddress.contains(":") && !TailnetAddress.hasPrefix(rawAddress)
                    let address = needsBrackets ? "[\(rawAddress)]" : rawAddress
                    details.append("\(address):\(record.port)")
                }
            } else if let relay = record.relay {
                details.append(relay.endpoint.address)
            }
        }
        if nearby || details.isEmpty { details.append(QuietDeskText.text(nearby ? "局域网已发现" : "已保存")) }
        if let relay = record.relay { details.append(relay.strategy.title) }
        if viewModel.store.isTCPOnly(record.id) { details.append("仅 TCP") }
        return MobileEntryRow(
            title: record.displayName,
            subtitle: details.joined(separator: " · "),
            symbol: "desktopcomputer",
            available: nearby,
            accessory: accessory
        )
    }

    @ViewBuilder
    private func sheetContent(_ item: Sheet) -> some View {
        switch item {
        case .editor:
            ConnectionEditorSheet(draft: editorDraft, applicationOnly: $viewModel.applicationOnly,
                                  relayNodes: viewModel.relayNodes, onAccountLink: openEnrollment) { draft in
                try viewModel.saveAndConnect(
                    editingID: draft.editingID,
                    name: draft.name,
                    customName: draft.customName,
                    address: draft.address,
                    portText: draft.port,
                    code: draft.code,
                    tcpOnly: draft.tcpOnly,
                    wolMAC: draft.wolMAC,
                    deviceID: draft.deviceID,
                    relayStrategy: draft.relayStrategy,
                    relayEndpointAddress: draft.relayEndpointAddress,
                    relayDeviceIDText: draft.relayDeviceIDText,
                    resetApproval: draft.resetApproval
                )
            }
        case .invite:
            ConnectionInviteSheet { handleScan($0, source: "邀请") }
        case .scanner:
            MobileQRScannerSheet(
                onDetected: { handleScan($0, source: "二维码") },
                onManualEntry: { openEditor() }
            )
        case .help:
            ConnectionHelpSheet()
        case .relay:
            MobileRelaySettingsSheet(relayStore: viewModel.relayStore, currentNodes: viewModel.relayNodes) { viewModel.reload() }
        case .outboundProxy:
            MobileOutboundProxySettings()
        case .tailnet:
            MobileTailnetSettingsSheet(tailnet: viewModel.tailnet) { peerAddress in
                openEditor(ConnectionEditorDraft(name: peerAddress, address: peerAddress))
            }
        case .portMapping:
            MobilePortMappingSheet(manager: viewModel.portMappings, savedRecords: viewModel.savedRecords, account: account)
        case .diagnostics:
            MobileDiagnosticExportSheet()
        case .update:
            MobileUpdateSheet(updater: viewModel.updater)
        case .account(let link):
            MobileAccountSheet(account: account, initialLink: link)
        case .accountLines:
            MobileAccountLinesSheet(account: account, tailnet: viewModel.tailnet)
        case .idConnection(let address, let recordID):
            MobileIDConnectionSheet(address: address, loggedIn: account.snapshot?.phase == .loggedIn,
                                    applicationOnly: $viewModel.applicationOnly) { address, secret in
                let record = recordID.flatMap { id in viewModel.savedRecords.first { $0.id == id } }
                viewModel.connectID(address, secret: secret, record: record)
            }
        }
    }

    private func show(_ item: Sheet) {
        if sheetInFlight {
            queuedSheet = item
            sheet = nil
        } else {
            sheetInFlight = true
            sheet = item
        }
    }

    private func sheetDismissed() {
        sheetInFlight = false
        if let next = queuedSheet {
            queuedSheet = nil
            show(next)
            return
        }
        editorDraft = ConnectionEditorDraft()
        if viewModel.activeSession != nil {
            showingSession = true
        }
    }

    private func sessionDismissed() {
        closeSession()
        if let item = codeSheetAfterSession {
            codeSheetAfterSession = nil
            show(item)
        }
    }

    private func closeSession() {
        let session = viewModel.activeSession
        viewModel.activeSession = nil
        showingSession = false
        viewModel.reload()
        session?.disconnectReportingLock { [viewModel] report in
            if let report { viewModel.alertMessage = report }
        }
    }

    private func openEditor(_ draft: ConnectionEditorDraft = ConnectionEditorDraft()) {
        editorDraft = draft
        if editorDraft.relayEndpointAddress.isEmpty {
            editorDraft.relayEndpointAddress = viewModel.relayNodes.first?.endpoint.address ?? ""
        }
        show(.editor)
    }

    private func openEnrollment(_ link: MobileEnrollmentLink) {
        show(.account(link))
    }

    private func handleScan(_ result: MobileScannedCode, source: String) {
        switch result {
        case .invitation(let invitation): openImported(invitation, from: source)
        case .enrollment(let link): openEnrollment(link)
        }
    }

    private func openImported(_ invitation: ConnectionInvitation, from source: String) {
        var draft = ConnectionEditorDraft()
        draft.apply(invitation, source: source)
        openEditor(draft)
    }

    private func edit(_ record: ConnectionRecord) {
        openEditor(ConnectionEditorDraft(
            editingID: record.id,
            name: record.name,
            customName: record.customName,
            address: record.address,
            port: String(record.port),
            code: viewModel.store.loadPairingCode(for: record.id) ?? "",
            tcpOnly: viewModel.store.isTCPOnly(record.id),
            wolMAC: record.wakeOnLAN?.macAddress.formatted ?? "",
            deviceID: record.deviceID,
            relayStrategy: record.relay?.strategy ?? .direct,
            relayEndpointAddress: record.relay?.endpoint.address ?? "",
            relayDeviceIDText: (record.relay?.deviceID ?? record.knownRelayDeviceID ?? record.deviceID)?.uuidString ?? "",
            hasApprovedConnection: viewModel.store.loadApprovedConnection(for: record.id) != nil
        ))
    }

    private func connectDiscovered(_ host: DiscoveredLANHost, existing: ConnectionRecord?) {
        guard var existing else {
            openEditor(ConnectionEditorDraft(
                name: host.serviceName,
                address: host.host,
                port: String(host.port),
                deviceID: host.deviceID
            ))
            return
        }
        if existing.address != host.host || existing.port != host.port, let deviceID = host.deviceID {
            do {
                if let updated = try viewModel.store.updateDiscoveredEndpoint(
                    recordID: existing.id, deviceID: deviceID, address: host.host, port: host.port
                ) {
                    existing = updated
                    viewModel.reload()
                }
            } catch {
                viewModel.alertMessage = error.localizedDescription
                return
            }
        }
        viewModel.connectSaved(existing)
    }
}

private struct ScanCardMark: View {
    var body: some View {
        Image(systemName: "qrcode.viewfinder")
            .font(.system(size: 33, weight: .medium))
            .frame(width: 64, height: 64)
            .background(.white.opacity(0.13), in: RoundedRectangle(cornerRadius: 20))
            .overlay { RoundedRectangle(cornerRadius: 20).strokeBorder(.white.opacity(0.40), lineWidth: 1) }
    }
}

private struct ConnectionEditorDraft {
    var editingID: UUID?
    var name = ""
    var customName: String?
    var address = ""
    var port = "5908"
    var code = ""
    var tcpOnly = false
    var wolMAC = ""
    var deviceID: UUID?
    var relayStrategy: RelayConnectionStrategy = .direct
    var relayEndpointAddress = ""
    var relayDeviceIDText = ""
    var importSource: String?
    var hasApprovedConnection = false
    var resetApproval = false

    mutating func apply(_ invitation: ConnectionInvitation, source: String) {
        address = invitation.address
        port = String(invitation.port)
        code = invitation.code
        if name.isEmpty { name = invitation.address }
        importSource = source
    }
}

private struct MobileIDConnectionSheet: View {
    @Environment(\.dismiss) private var dismiss
    @State private var deviceID: String
    @State private var secret = ""
    @State private var validationMessage: String?
    let loggedIn: Bool
    let onConnect: (AccountAddress, String?) -> Void

    @Binding var applicationOnly: Bool

    init(address: AccountAddress?, loggedIn: Bool, applicationOnly: Binding<Bool>, onConnect: @escaping (AccountAddress, String?) -> Void) {
        _applicationOnly = applicationOnly
        _deviceID = State(initialValue: address?.displayName ?? "")
        self.loggedIn = loggedIn
        self.onConnect = onConnect
    }

    var body: some View {
        NavigationStack {
            Form {
                Section {
                    TextField("9 位设备 ID", text: $deviceID)
                        .keyboardType(.numberPad)
                        .textFieldStyle(.plain)
                        .accessibilityIdentifier("mobile.deviceID")
                    SecureField("验证码或访问密码", text: $secret)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                        .accessibilityIdentifier("mobile.idSecret")
                } footer: {
                    Text(loggedIn ? "连接本账号的设备无需验证码。" : QuietDeskText.text("请先登录账号"))
                }
                if let validationMessage {
                    Text(validationMessage).foregroundStyle(.red)
                }
                MobileApplicationOnlyToggle(enabled: $applicationOnly)
                Button(QuietDeskText.text("连接")) { connect() }
                    .disabled(!loggedIn || deviceID.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
            }
            .navigationTitle(QuietDeskText.text("通过设备 ID 连接"))
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button(QuietDeskText.text("取消"), role: .cancel) { dismiss() }
                }
            }
        }
    }

    private func connect() {
        do {
            let address = try AccountIDConnection.parseAddress(deviceID)
            let value = secret.isEmpty ? nil : secret
            secret = ""
            onConnect(address, value)
            dismiss()
        } catch {
            validationMessage = "请输入 9 位设备 ID"
        }
    }
}

private struct ConnectionEditorSheet: View {
    @Environment(\.dismiss) private var dismiss
    @Environment(\.dynamicTypeSize) private var dynamicTypeSize
    @State var draft: ConnectionEditorDraft
    @Binding var applicationOnly: Bool
    let relayNodes: [MobileRelayNodeRecord]
    let onAccountLink: (MobileEnrollmentLink) -> Void
    let onSaveAndConnect: (ConnectionEditorDraft) throws -> Void
    @State private var advanced = false
    @State private var inviteExpanded = false
    @State private var inviteText = ""
    @State private var revealCode = false
    @State private var errorMessage: String?

    private var isAccountAddress: Bool {
        AccountAddress.hasPrefix(draft.address.trimmingCharacters(in: .whitespacesAndNewlines))
    }

    private var title: LocalizedStringKey {
        if draft.editingID != nil { return LocalizedStringKey(QuietDeskText.text("编辑连接")) }
        return LocalizedStringKey(QuietDeskText.text(draft.importSource == nil ? "新建连接" : "确认连接信息"))
    }

    var body: some View {
        NavigationStack {
            ScrollView {
                VStack(alignment: .leading, spacing: 14) {
                    MobilePageTitle(title: title)
                    MobileApplicationOnlyToggle(enabled: $applicationOnly)
                    if let source = draft.importSource {
                        Label(QuietDeskText.format("已填入%@中的连接信息", QuietDeskText.text(source)), systemImage: "checkmark.circle")
                            .font(.footnote)
                            .foregroundStyle(MobilePalette.success)
                    }

                    MobileField(label: LocalizedStringKey(QuietDeskText.text("设备名称（选填）"))) {
                        TextField(draft.name.isEmpty ? QuietDeskText.text("例如：办公室电脑") : draft.name,
                                  text: Binding(get: { draft.customName ?? "" }, set: { draft.customName = $0 }))
                            .accessibilityLabel(QuietDeskText.text("设备名称（选填）"))
                    }
                    if draft.relayStrategy != .relay {
                        let addressLayout = dynamicTypeSize.isAccessibilitySize
                            ? AnyLayout(VStackLayout(spacing: 10)) : AnyLayout(HStackLayout(alignment: .top, spacing: 8))
                        addressLayout {
                            MobileField(label: LocalizedStringKey(QuietDeskText.text("主机地址"))) {
                                TextField(QuietDeskText.text("IP 或域名"), text: $draft.address)
                                    .keyboardType(.URL)
                                    .textInputAutocapitalization(.never)
                                    .autocorrectionDisabled()
                                    .accessibilityLabel(QuietDeskText.text("主机地址"))
                            }
                            if !isAccountAddress {
                                MobileField(label: LocalizedStringKey(QuietDeskText.text("端口"))) {
                                    TextField("5908", text: $draft.port)
                                        .keyboardType(.numberPad)
                                        .accessibilityLabel(QuietDeskText.text("端口"))
                                }
                                .frame(maxWidth: dynamicTypeSize.isAccessibilitySize ? .infinity : 88)
                            }
                        }
                    }

                    if !isAccountAddress {
                        VStack(alignment: .leading, spacing: 5) {
                            MobileField(label: LocalizedStringKey(QuietDeskText.text("配对码（可选）"))) {
                                HStack(spacing: 0) {
                                    Group {
                                        if revealCode {
                                            TextField(QuietDeskText.text("64 位十六进制"), text: $draft.code)
                                        } else {
                                            SecureField(QuietDeskText.text("64 位十六进制"), text: $draft.code)
                                        }
                                    }
                                    .textInputAutocapitalization(.never)
                                    .autocorrectionDisabled()
                                    .font(.system(.body, design: .monospaced))
                                    .accessibilityLabel(QuietDeskText.text("配对码"))
                                    Button { revealCode.toggle() } label: {
                                        Image(systemName: revealCode ? "eye.slash" : "eye")
                                            .frame(width: 44, height: 44)
                                            .contentShape(Rectangle())
                                    }
                                    .buttonStyle(.plain)
                                    .foregroundStyle(MobilePalette.brand)
                                    .accessibilityLabel(revealCode ? QuietDeskText.text("隐藏配对码") : QuietDeskText.text("显示配对码"))
                                }
                            }
                            Text(QuietDeskText.text("留空时由对方在被控设备上确认。对方同意后，此设备可直接连接。"))
                                .font(.caption)
                                .foregroundStyle(MobilePalette.muted)
                            if draft.hasApprovedConnection && draft.code.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                                Toggle(QuietDeskText.text("保存并连接时重新申请授权"), isOn: $draft.resetApproval)
                                    .font(.footnote)
                            }
                        }
                        advancedOptions
                    }

                    DisclosureGroup(QuietDeskText.text("从邀请填入"), isExpanded: $inviteExpanded) {
                        InvitationInput(text: $inviteText)
                            .padding(.top, 6)
                            .onChange(of: inviteText) { _, value in
                                switch MobileScannedCode.parse(value) {
                                case .invitation(let invitation):
                                    draft.apply(invitation, source: "邀请")
                                    errorMessage = nil
                                case .enrollment(let link):
                                    onAccountLink(link)
                                case nil:
                                    break
                                }
                            }
                    }
                    .font(.footnote.weight(.semibold))
                    .tint(MobilePalette.brand)
                    .padding(.horizontal, 4)

                    if let errorMessage {
                        Label(QuietDeskText.text(errorMessage), systemImage: "exclamationmark.circle")
                            .font(.footnote)
                            .foregroundStyle(MobilePalette.danger)
                            .accessibilityIdentifier("connectionEditorError")
                    }
                }
                .padding(.horizontal, 20)
                .padding(.vertical, 10)
                .frame(maxWidth: 610)
                .frame(maxWidth: .infinity)
            }
            .scrollDismissesKeyboard(.interactively)
            .background(MobilePalette.page.ignoresSafeArea())
            .safeAreaInset(edge: .bottom, spacing: 0) {
                Button {
                    do {
                        try onSaveAndConnect(draft)
                        dismiss()
                    } catch {
                        errorMessage = error.localizedDescription
                        UIAccessibility.post(notification: .announcement, argument: QuietDeskText.text(error.localizedDescription))
                    }
                } label: {
                    Label(QuietDeskText.text("保存并连接"), systemImage: "arrow.right")
                }
                .buttonStyle(MobileActionStyle(prominent: true))
                .frame(maxWidth: 570)
                .padding(.horizontal, 20)
                .padding(.vertical, 10)
                .frame(maxWidth: .infinity)
                .background(MobilePalette.page.ignoresSafeArea(edges: .bottom))
            }
            .navigationBarTitleDisplayMode(.inline)
            .toolbarBackground(MobilePalette.page, for: .navigationBar)
            .toolbarBackground(.visible, for: .navigationBar)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button(QuietDeskText.text("取消")) { dismiss() }
                        .frame(minWidth: 44, minHeight: 44)
                }
            }
        }
        .onAppear { advanced = draft.relayStrategy != .direct }
    }

    private var advancedOptions: some View {
        DisclosureGroup(isExpanded: $advanced) {
            VStack(alignment: .leading, spacing: 12) {
                Picker("连接策略", selection: $draft.relayStrategy) {
                    ForEach(RelayConnectionStrategy.allCases, id: \.self) { strategy in
                        Text(strategy.title).tag(strategy)
                    }
                }
                .font(.subheadline)

                if draft.relayStrategy != .direct {
                    if relayNodes.isEmpty {
                        Text("尚未添加中继节点。可从「设置 → 自建中继节点」添加。")
                            .font(.footnote)
                            .foregroundStyle(MobilePalette.danger)
                    } else {
                        Picker("中继节点", selection: $draft.relayEndpointAddress) {
                            if !draft.relayEndpointAddress.isEmpty,
                               !relayNodes.contains(where: { $0.endpoint.address == draft.relayEndpointAddress }) {
                                Text(draft.relayEndpointAddress).tag(draft.relayEndpointAddress)
                            }
                            ForEach(relayNodes) { node in
                                Text(node.displayTitle).tag(node.endpoint.address)
                            }
                        }
                        .font(.subheadline)
                    }
                    MobileField(label: "远端中继设备 ID") {
                        TextField("设备 UUID", text: $draft.relayDeviceIDText)
                            .textInputAutocapitalization(.never)
                            .autocorrectionDisabled()
                            .accessibilityLabel("远端中继设备 ID")
                    }
                }

                Toggle("仅使用 TCP", isOn: $draft.tcpOnly)
                    .font(.subheadline)
                    .frame(minHeight: 44)
                MobileField(label: "唤醒地址（选填）") {
                    TextField("网卡 MAC 地址", text: $draft.wolMAC)
                        .textInputAutocapitalization(.characters)
                        .autocorrectionDisabled()
                        .accessibilityLabel("唤醒地址（选填）")
                }
            }
            .padding(.top, 9)
        } label: {
            VStack(alignment: .leading, spacing: 3) {
                Text("高级连接选项").font(.subheadline.weight(.semibold)).foregroundStyle(MobilePalette.ink)
                Text("中继 · 仅 TCP · 局域网唤醒").font(.caption).foregroundStyle(MobilePalette.muted)
            }
            .frame(minHeight: 44)
        }
        .padding(.horizontal, 12)
        .padding(.vertical, 7)
        .mobileCard()
    }
}

private struct InvitationInput: View {
    @Binding var text: String

    var body: some View {
        MobileField(label: "连接邀请") {
            SecureField("quietdesk://…", text: $text)
                .font(.system(.body, design: .monospaced))
                .textInputAutocapitalization(.never)
                .autocorrectionDisabled()
                .accessibilityLabel(QuietDeskText.text("连接邀请"))
        }
    }
}

private struct ConnectionInviteSheet: View {
    let onImport: (MobileScannedCode) -> Void
    @Environment(\.dismiss) private var dismiss
    @State private var inviteText = ""
    @State private var invalid = false

    var body: some View {
        NavigationStack {
            ScrollView {
                VStack(alignment: .leading, spacing: 14) {
                    MobilePageTitle(title: LocalizedStringKey(QuietDeskText.text("粘贴连接邀请")))
                    Text("在远端设备的共享页面复制连接信息，然后粘贴到这里。")
                        .font(.footnote)
                        .foregroundStyle(MobilePalette.muted)
                    InvitationInput(text: $inviteText)
                        .onChange(of: inviteText) { _, _ in invalid = false }
                    if invalid {
                        Text("无法识别连接邀请，请核对完整的 quietdesk:// 邀请。")
                            .font(.footnote)
                            .foregroundStyle(MobilePalette.danger)
                    }
                    Button("导入") {
                        guard let invitation = MobileScannedCode.parse(inviteText) else {
                            invalid = true
                            return
                        }
                        onImport(invitation)
                    }
                    .buttonStyle(MobileActionStyle(prominent: true))
                }
                .frame(maxWidth: 570)
                .padding(20)
                .frame(maxWidth: .infinity)
            }
            .background(MobilePalette.page.ignoresSafeArea())
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { Button(QuietDeskText.text("取消")) { dismiss() } }
            }
        }
        .presentationDetents([.medium, .large])
    }
}

private struct ConnectionHelpSheet: View {
    @Environment(\.dismiss) private var dismiss

    var body: some View {
        NavigationStack {
            ScrollView {
                VStack(alignment: .leading, spacing: 14) {
                    MobilePageTitle(title: LocalizedStringKey(QuietDeskText.text("如何连接")))
                    Text("在 Mac、Windows 或支持屏幕共享的 Android 设备打开 QuietDesk 的共享页。扫码或复制连接邀请后，在手机上确认设备信息并连接。")
                    Text("也可以手动输入远端地址和端口，配对码可留空。")
                }
                .foregroundStyle(MobilePalette.muted)
                .frame(maxWidth: 570, alignment: .leading)
                .padding(20)
                .frame(maxWidth: .infinity)
            }
            .background(MobilePalette.page.ignoresSafeArea())
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .confirmationAction) { Button(QuietDeskText.text("完成")) { dismiss() } }
            }
        }
        .presentationDetents([.medium, .large])
    }
}
private struct MobileDiagnosticExportSheet: View {
    @Environment(\.dismiss) private var dismiss
    @State private var document: ReportDocument?
    @State private var exporting = false
    @State private var notice: String?

    var body: some View {
        NavigationStack {
            ScrollView {
                VStack(alignment: .leading, spacing: 12) {
                    Text("最近一次主控连接。未采集的字段留空，GPU 使用率为未知。要删除已保存的报告，请在「文件」中长按该报告并选取「删除」。")
                    if let document {
                        Text(String(decoding: document.data, as: UTF8.self))
                            .font(.system(.footnote, design: .monospaced))
                    }
                    if let notice { Text(notice) }
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding()
            }
            .navigationTitle("匿名诊断报告")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { Button(QuietDeskText.text("关闭")) { dismiss() } }
                ToolbarItem(placement: .confirmationAction) {
                    Button("保存…") { exporting = true }
                        .disabled(document == nil)
                }
            }
        }
        .task {
            guard document == nil else { return }
            do {
                let report = DiagnosticExportRecorder.snapshot(platform: .iOS, environment: MobileViewerSession.diagnosticEnvironment)
                document = ReportDocument(data: try report.json())
            } catch { notice = "无法生成诊断报告。" }
        }
        .fileExporter(isPresented: $exporting, document: document, contentType: .json, defaultFilename: "QuietDesk-Diagnostics.json") { result in
            switch result {
            case .success: notice = "报告已保存。"
            case .failure: notice = "报告未保存，请检查位置与可用空间。"
            }
        }
    }

    private struct ReportDocument: FileDocument {
        static let readableContentTypes: [UTType] = [.json]
        let data: Data
        init(data: Data) { self.data = data }
        init(configuration: ReadConfiguration) throws {
            guard let data = configuration.file.regularFileContents else { throw CocoaError(.fileReadCorruptFile) }
            self.data = data
        }
        func fileWrapper(configuration: WriteConfiguration) throws -> FileWrapper {
            FileWrapper(regularFileWithContents: data)
        }
    }
}

#endif
