import AppKit
import SwiftUI
import QuietDeskCore
@testable import QuietDesk

private struct OfflineBridge: AccountKernelBridge {
    func request(_ json: Data) async throws -> Data { throw DeskError.invalid("Offline viewer fixture") }
}

@main
@MainActor
private struct MacViewerLifecycleChecks {
    static func main() throws {
        let prefix = "local.quietdesk.checks.viewer-lifecycle."
        let home = Bundle.main.bundleURL.deletingLastPathComponent().appending(path: "viewer-home")
        guard let bundle = Bundle.main.bundleIdentifier, bundle.hasPrefix(prefix),
              UUID(uuidString: String(bundle.dropFirst(prefix.count))) != nil,
              AppDataLocation.folderName() == "QuietDesk-" + bundle,
              URL.applicationSupportDirectory.resolvingSymlinksInPath().path.hasPrefix(home.resolvingSymlinksInPath().path + "/") else {
            throw DeskError.invalid("Viewer checks require their isolated fixture bundle and home")
        }
        try checkInputOnlyWithdrawal()
        _ = NSApplication.shared
        try checkIndependentWindow()
        UserDefaults.standard.set(false, forKey: "mediaTCPOnly")
        UserDefaults.standard.set(true, forKey: "autoReconnect")
        UserDefaults.standard.set(true, forKey: "relayEnabled")
        let node = AccountRelayConfig(id: "rc_" + String(repeating: "A", count: 22), name: "Synthetic relay",
            address: "tls://relay.invalid:49001", accessKey: try PairingKey.generate().code.replacingOccurrences(of: "-", with: ""))
        let peer = AccountPeerState(uuid: UUID(), nid: 210_000_001, name: "Synthetic A", platform: "macos",
                                    online: true, status: .connectable)
        let snapshot = AccountStateSnapshot(rev: 1, phase: .loggedIn, server: .init(url: "https://viewer.invalid"),
            account: .init(id: UUID(), username: "fixture", displayName: "Synthetic Account"),
            device: .init(uuid: UUID(), name: "Synthetic Viewer"), devices: [peer], relayConfigs: [node])
        try seedTransferHistory(snapshot, peer: peer)
        let services = DeskServices(account: AccountModel(bridge: OfflineBridge(), remembersConfiguration: false,
                                                          snapshot: snapshot))
        let models = DeskModels(services: services)
        try checkDisplayRetry(models, peer: peer)
        try checkApplicationRetry(models, peer: peer)
        try checkTransportPreferences(models, peer: peer, endpoint: node.endpoint())
        try checkFileReview(models, peer: peer)
        try checkAccountRecordRecency(models, peer: peer)
    }

    private static func require(_ condition: Bool, _ message: String) throws {
        if !condition { throw DeskError.invalid(message) }
    }

    private static func checkIndependentWindow() throws {
        let window = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 900, height: 650),
                              styleMask: [.titled, .closable, .miniaturizable, .resizable], backing: .buffered, defer: true)
        window.isReleasedWhenClosed = false
        defer { window.close() }
        let probe = WindowReader.Probe()
        probe.sessionChrome = true
        window.contentView?.addSubview(probe)
        let buttons: [NSWindow.ButtonType] = [.closeButton, .miniaturizeButton, .zoomButton]
        for independent in [false, true, false] {
            probe.independentWindow = independent
            probe.applyWindowChrome()
            try require(window.styleMask.contains(.fullSizeContentView) && window.titlebarAppearsTransparent
                        && window.toolbar == nil && window.titleVisibility == .hidden
                        && buttons.allSatisfy { window.standardWindowButton($0)?.isHidden == independent }
                        && window.minSize.width == (independent ? 320 : 720),
                        "Switching between a desktop and an independent window left stale chrome")
        }
        for (width, fullScreen, busy) in [(320, false, false), (900, false, false), (320, true, true), (580, true, false)] {
            try checkApplicationControls(width: width, fullScreen: fullScreen, busy: busy)
        }
        print("PASS independent application controls, tab strip hit testing, window size and desktop restoration")
    }

    private static func checkApplicationControls(width: Int, fullScreen: Bool, busy: Bool) throws {
        let frame = NSRect(x: 0, y: 0, width: width, height: 230)
        let window = NSWindow(contentRect: frame, styleMask: [.titled, .closable, .resizable], backing: .buffered, defer: false)
        window.isReleasedWhenClosed = false
        defer { window.close() }
        let canvas = RemoteCanvas(frame: frame)
        var switches = 0, disconnects = 0
        let hosted = NSHostingView(rootView: VStack(spacing: 0) {
            ApplicationWindowControls(
                selection: .init(name: "Synthetic browser with a long app name", windowTitle: "Fixture", focused: true),
                fullScreen: fullScreen, busy: busy, mayControl: true, canSwitch: true,
                switchApplication: { switches += 1 }, requestDisconnect: { disconnects += 1 }
            ) {
                Menu { Button("Fixture") {} } label: { Image(systemName: "dial.medium").frame(width: 28, height: 28) }
                    .menuIndicator(.hidden).menuStyle(.borderlessButton).fixedSize()
            }
            CanvasView(canvas: canvas)
        }.frame(maxWidth: .infinity, maxHeight: .infinity).ignoresSafeArea(.all, edges: .top))
        window.contentView = hosted
        let probe = WindowReader.Probe()
        probe.sessionChrome = true
        probe.independentWindow = true
        hosted.addSubview(probe)
        window.setFrame(frame, display: true)
        window.setFrameOrigin(NSPoint(x: -20_000, y: -20_000))
        window.orderFrontRegardless()
        window.layoutIfNeeded()
        hosted.layoutSubtreeIfNeeded()
        RunLoop.current.run(until: Date(timeIntervalSinceNow: 0.15))
        try require(canvas.bounds.width == frame.width && canvas.bounds.height == frame.height - 36,
                    "The app controls overlap the video or force the minimum window wider")
        guard let root = hosted.superview else { throw DeskError.invalid("No synthetic content view") }
        for x in [12.0, frame.midX, frame.width - 12] {
            let point = canvas.convert(CGPoint(x: x, y: 4), to: root.superview)
            try require(root.hitTest(point) === canvas, "The local toolbar stole a remote tab click")
        }
        // Click both local controls in the synthetic window, including at minimum width.
        var number = 0
        for offset in [145.0, 34.0] {
            for type: NSEvent.EventType in [.leftMouseDown, .leftMouseUp] {
                number += 1
                guard let event = NSEvent.mouseEvent(with: type, location: CGPoint(x: frame.width - offset, y: frame.height - 18),
                    modifierFlags: [], timestamp: ProcessInfo.processInfo.systemUptime, windowNumber: window.windowNumber,
                    context: nil, eventNumber: number, clickCount: 1, pressure: type == .leftMouseUp ? 0 : 1)
                else { throw DeskError.invalid("No synthetic local click") }
                window.sendEvent(event)
                RunLoop.current.run(until: Date(timeIntervalSinceNow: 0.04))
            }
        }
        try require(switches == (busy ? 0 : 1) && disconnects == 1, "Switch and disconnect controls did not route independently")
    }

    private static func checkInputOnlyWithdrawal() throws {
        for awaitingPause in [false, true] {
            var state = SessionPauseTransmission()
            state.choose(paused: true, keepInput: true)
            guard let pause = state.nextViewerRequest(mayView: true) else { throw DeskError.invalid("Missing pause") }
            let result = SessionPauseResult(id: pause.id, paused: true)
            if !awaitingPause { try require(state.receive(result), "Missing input-only acknowledgement") }
            try require(!state.leaveUnavailableInputOnly(available: true), "A valid session unexpectedly resumed")
            try require(state.leaveUnavailableInputOnly(available: false) && !state.inputOnly && state.inputSuspended,
                        "Control loss left input-only mode active")
            if awaitingPause {
                try require(state.nextViewerRequest(mayView: true) == nil && state.receive(result), "Overlapping resume")
            }
            let status = state.viewerAcknowledgedPauseStatus
            let blocked = state.viewerPausePresentation(mayView: false, status: status)
            let restoring = state.viewerPausePresentation(mayView: true, status: status)
            try require(blocked.title == "等待观看权限" && blocked.detail.contains("观看权限") && !blocked.canResume
                        && restoring.detail == "正在恢复画面…" && !restoring.canResume,
                        "Late pause acknowledgement replaced view withdrawal or resume with an idle notice")
            try require(state.nextViewerRequest(mayView: false) == nil, "Resumed without view permission")
            guard let resume = state.nextViewerRequest(mayView: true), !resume.paused, resume.keepInput == nil else {
                throw DeskError.invalid("Lost resume after input withdrawal")
            }
            try require(!state.receive(result) && state.receive(.init(id: resume.id, paused: false)), "Stale pause accepted")
            guard let token = state.freshFrameToken, state.inputSuspended else { throw DeskError.invalid("Missing frame gate") }
            try require(state.viewerAcknowledgedPauseStatus == "正在等待恢复后的新画面…", "Missing fresh-frame notice")
            try require(!state.decodedFreshFrame(token: UUID()) && state.decodedFreshFrame(token: token)
                        && !state.inputSuspended && !state.inputOnly, "Resume did not wait for the matching frame")
        }
        var idle = SessionPauseTransmission(paused: true)
        try require(!idle.leaveUnavailableInputOnly(available: false) && idle.desiredPaused, "Idle pause changed")
        let notice = idle.viewerPausePresentation(mayView: true, status: idle.viewerAcknowledgedPauseStatus)
        try require(notice.title == "空闲暂停" && notice.canResume, "A true idle pause lost its resume action")
        print("PASS input-only withdrawal, late acknowledgement, permission notices, idle action and fresh-frame gate")
    }

    private static func checkApplicationRetry(_ models: DeskModels, peer: AccountPeerState) throws {
        let hub = models.viewer
        hub.viewerApplicationOnly = true
        let launch = hub.prepareAccountLaunch(peer)
        hub.viewerApplicationOnly = false
        guard let launch, launch.applicationOnly, hub.prepareAccountLaunch(peer)?.applicationOnly == false else {
            throw DeskError.invalid("Missing per-launch app-only setting")
        }
        let viewer = DeskModel(mode: .viewer, services: models.services)
        viewer.startLaunchedSession(launch)
        viewer.stop(reason: "Synthetic interruption")
        viewer.viewerApplicationOnly = false
        viewer.retryLastSessionLaunch()
        try require(viewer.usesApplicationOnly && viewer.canvas.requiresDisplayWindowBinding
                    && viewer.displayWindowLaunch == nil, "Retry downgraded to a desktop")
        viewer.stop(reason: "Synthetic cleanup")
        print("PASS app-only account launch, isolation, retry and display-window restriction")
    }

    private static func checkDisplayRetry(_ models: DeskModels, peer: AccountPeerState) throws {
        guard let launch = models.viewer.prepareAccountLaunch(peer), launch.selectedConnectionID == nil else {
            throw DeskError.invalid("Expected a fresh, isolated directory device")
        }
        let host = UUID()
        func hello(host: UUID, includeSecond: Bool) -> Hello {
            var displays = [RemoteDisplayInfo(id: 1, name: "First", width: 1920, height: 1080, isMain: true)]
            if includeSecond { displays.append(.init(id: 2, name: "Second", width: 1280, height: 720, isMain: false)) }
            return Hello(name: "Synthetic Mac", width: 1920, height: 1080, settings: StreamSettings(),
                         canControl: false, deviceID: host, displaySwitchingV1: true, displayWindowsV1: true,
                         displays: displays, selectedDisplayID: 1)
        }
        let both = hello(host: host, includeSecond: true)
        try both.validate()
        for target: UInt32? in [nil, 2] {
            let viewer = DeskModel(mode: .viewer, services: models.services)
            viewer.startLaunchedSession(launch, displayWindow: target, displayHostID: target == nil ? nil : host)
            viewer.stop(reason: "Synthetic interruption")
            viewer.retryLastSessionLaunch()
            try require(viewer.active && viewer.displayWindowTarget == target
                        && viewer.canvas.requiresDisplayWindowBinding == (target != nil), "Retry changed display binding")
            try require(viewer.displayWindowError(for: both) == nil, "A valid retry was rejected")
            try require((viewer.displayWindowError(for: hello(host: UUID(), includeSecond: true)) != nil) == (target != nil),
                        "Retry changed host binding")
            try require((viewer.displayWindowError(for: hello(host: host, includeSecond: false)) != nil) == (target != nil),
                        "An unplugged target fell back to the main screen")
            viewer.stop(reason: "Synthetic cleanup")
            viewer.configureRemoteDisplays(from: both)
            viewer.connected = true
            try require(viewer.canSelectRemoteDisplay(2) == (target == nil) && !viewer.canSelectRemoteDisplay(1)
                        && !viewer.canSelectRemoteDisplay(3), "Picker accepted an invalid choice")
            viewer.displayAvailableInWindow = { _ in false }
            try require(!viewer.canSelectRemoteDisplay(2), "Picker allowed an occupied display")
            viewer.connected = false
        }
        print("PASS primary and secondary display retry, host binding, unplugged and occupied displays")
    }

    private static func checkTransportPreferences(_ models: DeskModels, peer: AccountPeerState, endpoint: RelayEndpoint) throws {
        let hub = models.viewer
        let first = DeskModel(mode: .viewer, services: models.services)
        let second = DeskModel(mode: .viewer, services: models.services)
        guard let initial = hub.prepareAccountLaunch(peer) else { throw DeskError.invalid("Missing account launch") }
        first.startLaunchedSession(initial)
        second.mediaTCPOnly = true
        first.setAutoReconnect(false)
        guard let fresh = hub.prepareAccountLaunch(peer) else { throw DeskError.invalid("Missing fresh launch") }
        try require(!initial.mediaTCPOnly && fresh.mediaTCPOnly && first.mediaTCPOnly && !first.effectiveMediaTCPOnly
                    && !hub.autoReconnect && !second.autoReconnect, "Cross-window settings changed a running session")
        second.startLaunchedSession(initial)
        try require(!second.effectiveMediaTCPOnly && second.mediaTCPOnly && UserDefaults.standard.bool(forKey: "mediaTCPOnly"),
                    "A stale launch overwrote current transport preferences")
        second.stop(reason: "Synthetic interruption")
        second.retryLastSessionLaunch()
        try require(second.effectiveMediaTCPOnly && first.displayWindowLaunch?.mediaTCPOnly == true,
                    "Manual retry or new display ignored the latest preference")
        second.setAutoReconnect(true)
        second.reconnecting = true
        try require(first.autoReconnect && hub.autoReconnect, "Auto-reconnect opt-in was not published")
        hub.setAutoReconnect(false)
        try require(!second.active && !second.reconnecting && first.active, "Opt-out did not stop only pending retries")
        first.stop(reason: "Synthetic cleanup")
        let restarted = DeskServices(account: models.services.account)
        try require(restarted.mediaTCPOnly && !restarted.autoReconnect, "Restart changed saved preferences")
        hub.viewerCode = try PairingKey.generate().code
        let savedAddress = hub.address
        let oldStrategy = UserDefaults.standard.string(forKey: "relayStrategy")
        let oldAssist = UserDefaults.standard.string(forKey: "relayPeerAssist")
        guard let direct = hub.prepareBenchmarkCandidateLaunch(.init(kind: .directUDP, address: "direct.invalid"), record: nil),
              let relay = hub.prepareBenchmarkCandidateLaunch(.init(kind: .relayPureTCP, relayEndpoint: endpoint,
                    relayDeviceID: UUID()), record: nil) else { throw DeskError.invalid("Missing synthetic routes") }
        try require(!direct.mediaTCPOnly && relay.mediaTCPOnly && relay.benchmarkKind?.relayPeerAssist == .off
                    && relay.target?.relay?.endpoint == endpoint && hub.address == savedAddress && hub.relayNodeChoice.isEmpty
                    && UserDefaults.standard.string(forKey: "relayStrategy") == oldStrategy
                    && UserDefaults.standard.string(forKey: "relayPeerAssist") == oldAssist && hub.mediaTCPOnly,
                    "Selecting a benchmark route rewrote the form or global transport defaults")
        print("PASS shared transport settings, pending retry cancellation, session snapshots, restart and benchmark overrides")
    }

    private static func seedTransferHistory(_ snapshot: AccountStateSnapshot, peer: AccountPeerState) throws {
        guard let account = snapshot.account else { throw DeskError.invalid("Missing fixture account") }
        let folder = URL.applicationSupportDirectory.appending(path: AppDataLocation.folderName(), directoryHint: .isDirectory)
            .appending(path: "FileCenter", directoryHint: .isDirectory)
        try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
        let item = FileTransferTaskItem(direction: .download, name: "synthetic.bin", isDirectory: false,
            sourcePath: "/synthetic.bin", destinationDirectory: folder.path,
            destinationPath: folder.appending(path: "synthetic.bin").path, totalBytes: 1024, state: .interrupted)
        func entry(server: String = snapshot.server.url, accountID: UUID = account.id,
                   installation: UUID = snapshot.device.uuid, deviceID: UUID = peer.uuid) -> FileTransferHistoryEntry {
            .init(id: UUID(), target: deviceID.uuidString,
                  owner: FileTransferTarget.accountOwner(server: server, account: accountID, installation: installation),
                  title: "Synthetic", folder: folder, distribution: false, destination: nil, mapping: nil,
                  tasks: [item], checkpoints: [:])
        }
        let entries = [entry(), entry(server: "https://other.invalid"), entry(accountID: UUID()),
                       entry(installation: UUID()), entry(deviceID: UUID())]
        try JSONEncoder().encode(entries).write(to: folder.appending(path: "History.json"))
    }

    private static func checkFileReview(_ models: DeskModels, peer: AccountPeerState) throws {
        let manager = models.fileTransfers
        guard models.arrangedConnections.isEmpty, manager.history.count == 5, let entry = manager.history.first else {
            throw DeskError.invalid("Missing isolated directory-only transfer history")
        }
        for mismatch in manager.history.dropFirst() {
            try require(models.reviewFileTransfer(mismatch) == nil, "Accepted changed account, server, installation or device")
        }
        try require(manager.sessions.isEmpty && manager.history.count == 5, "Failed review consumed history")
        var stale = entry
        stale.tasks = []
        guard let reviewed = models.reviewFileTransfer(stale), reviewed == entry.id,
              let session = manager.session(reviewed), case .disconnected = session.connection else {
            throw DeskError.invalid("Directory-only review failed or opened a connection")
        }
        try require(session.target.recoveryIdentity == peer.uuid.uuidString && session.target.recoveryOwner == entry.owner
                    && session.tasks.first?.state == .interrupted && models.reviewFileTransfer(entry) == nil,
                    "Review changed the target, started a transfer or consumed the entry twice")
        print("PASS directory-only transfer review, account/server/installation/device mismatch and explicit resume gate")
    }

    private static func checkAccountRecordRecency(_ models: DeskModels, peer: AccountPeerState) throws {
        let hub = models.viewer
        let session = DeskModel(mode: .viewer, services: models.services)
        hub.address = try AccountAddress(nid: peer.nid).canonicalAddress
        let mappingID = try hub.savePortMappingDevice()
        guard let mapped = session.connections.first, mapped.id == mappingID, mapped.lastConnected == .distantPast else {
            throw DeskError.invalid("Mapping import was counted as a desktop connection")
        }
        let other = ConnectionRecord(address: "other.invalid", port: 5908, name: "Synthetic B",
                                     lastConnected: Date(timeIntervalSinceReferenceDate: 10))
        try ConnectionStore.save([mapped, other])
        models.services.notifyConnectionsChanged(excluding: nil)
        let destination = try session.accountDestination(for: peer)
        try hub.renameConnection(id: mappingID, to: "Synthetic alias")
        hub.setFavorite(mappingID, enabled: true)
        guard var expected = hub.connections.last, expected.id == mappingID,
              hub.prepareQuickConnectLaunch(expected) != nil else { throw DeskError.invalid("Missing saved account target") }
        let removed = AccountPeerState(uuid: UUID(), nid: peer.nid, name: "Removed", platform: "macos",
                                       online: true, status: .connectable)
        try require(hub.prepareAccountLaunch(removed) == nil && ConnectionStore.load() == [other, expected],
                    "Aborted launch or failed lookup changed recency")
        expected.lastConnected = Date(timeIntervalSinceReferenceDate: 20)
        let saved = try session.saveAccountRecord(destination, name: peer.name, uuid: peer.uuid, connectedAt: expected.lastConnected)
        try require(saved == expected && session.connections == [expected, other] && models.arrangedConnections == session.connections
                    && ConnectionStore.load() == session.connections, "Reconnect lost metadata or failed to refresh another window")
        models.moveDevices(from: IndexSet(integer: 0), to: 2)
        expected.lastConnected = Date(timeIntervalSinceReferenceDate: 30)
        _ = try session.saveAccountRecord(destination, name: peer.name, uuid: peer.uuid, connectedAt: expected.lastConnected)
        let repeatedID = try hub.savePortMappingDevice()
        try require(repeatedID == mappingID && models.arrangedConnections == [other, expected]
                    && ConnectionStore.load() == [expected, other], "Reconnect replaced manual order or mapping changed recency")
        print("PASS account desktop recency, alias and favorite, other windows, manual order, mapping, abort and failed lookup")
    }
}
