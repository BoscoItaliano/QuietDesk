import AppKit
import Combine
import QuietDeskCore

struct FileTransferTarget {
    let identities: Set<String>
    let title: String
    let routes: @MainActor () throws -> [PortMappingManager.RouteCandidate]
}

enum FileTransferPane: CaseIterable { case local, remote }

struct FileTransferBrowserState {
    enum Sort: String, CaseIterable {
        case name = "名称", modified = "修改日期", type = "类型", size = "大小"
    }

    var listing: FileDirectoryListing?
    var quickLocations: [FileBrowserEntry] = []
    var history: [String] = []
    var selectedPaths: Set<String> = []
    var sort = Sort.name
    var ascending = true
    var busy = false
    var error: String?
    private(set) var sortedEntries: [FileBrowserEntry] = []

    var path: String { listing?.path ?? "" }
    var entries: [FileBrowserEntry] { listing?.entries ?? [] }
    var canGoUp: Bool { listing?.parentPath != nil }
    var canGoBack: Bool { !history.isEmpty }

    mutating func sortEntries() {
        sortedEntries = entries.sorted { lhs, rhs in
            if (lhs.kind == .file) != (rhs.kind == .file) { return lhs.kind != .file }
            let order: ComparisonResult
            switch sort {
            case .name: order = lhs.name.localizedStandardCompare(rhs.name)
            case .modified: order = Self.compare(lhs.modifiedAt ?? -.infinity, rhs.modifiedAt ?? -.infinity)
            case .type: order = lhs.typeLabel.localizedStandardCompare(rhs.typeLabel)
            case .size: order = Self.compare(lhs.size, rhs.size)
            }
            if order == .orderedSame { return lhs.path < rhs.path }
            return ascending ? order == .orderedAscending : order == .orderedDescending
        }
    }

    private static func compare<T: Comparable>(_ lhs: T, _ rhs: T) -> ComparisonResult {
        if lhs == rhs { return .orderedSame }
        return lhs < rhs ? .orderedAscending : .orderedDescending
    }
}

struct FileTransferTaskItem: Identifiable {
    enum Direction { case upload, download }
    enum State: Equatable {
        case queued, preparing, transferring, paused, completed, failed(String), cancelled

        var finished: Bool { self == .completed || self == .cancelled }
        var canStart: Bool {
            if case .failed = self { return true }
            return self == .paused
        }
        var canPause: Bool { self == .queued || self == .preparing || self == .transferring }

        var label: String {
            switch self {
            case .queued: "排队中"
            case .preparing: "准备中"
            case .transferring: "传送中"
            case .paused: "已暂停"
            case .completed: "已完成"
            case .failed(let error): "失败 · " + error
            case .cancelled: "已取消"
            }
        }
    }

    let id = UUID()
    let direction: Direction
    let name: String
    let isDirectory: Bool
    let sourcePath: String
    var destinationDirectory: String
    var destinationPath: String
    var totalBytes: UInt64
    var transferredBytes: UInt64 = 0
    var speedBytesPerSecond: Double = 0
    var state = State.queued
    var cancelling = false
}

@MainActor
final class FileTransferManager: ObservableObject {
    @Published private(set) var sessions: [FileTransferWindowSession] = []
    private var observations: [UUID: AnyCancellable] = [:]

    var hasWindowsOrTasks: Bool { sessions.contains { $0.windowVisible || $0.hasTasks } }

    func open(_ target: FileTransferTarget, deviceID: UUID?, traffic: PortMappingTraffic,
              folder: URL? = nil) -> UUID {
        if let existing = session(for: target.identities, folder: folder) {
            existing.reopen(target)
            return existing.id
        }
        let session = FileTransferWindowSession(target: target, deviceID: deviceID, traffic: traffic,
                                                localScope: folder.map(FileTransferAccessScope.directoryOnly) ?? .userAndVolumes,
                                                initialLocalPath: folder?.path)
        observe(session)
        session.open()
        return session.id
    }

    func distribute(_ sources: [URL], in folder: URL, to targets: [FileTransferTarget], deviceID: UUID?,
                    traffic: PortMappingTraffic) -> [UUID] {
        targets.map { target in
            let destination = session(for: target.identities, folder: folder)?.mappedRemotePath
            let session = FileTransferWindowSession(target: target, deviceID: deviceID, traffic: traffic,
                                                    localScope: .directoryOnly(folder),
                                                    distribution: .init(destination: destination))
            observe(session)
            session.enqueueDistribution(sources)
            return session.id
        }
    }

    private func observe(_ session: FileTransferWindowSession) {
        observations[session.id] = session.objectWillChange.sink { [weak self] _ in self?.objectWillChange.send() }
        sessions.append(session)
    }

    func session(_ id: UUID?) -> FileTransferWindowSession? { sessions.first { $0.id == id } }

    func session(for identities: Set<String>, folder: URL? = nil) -> FileTransferWindowSession? {
        sessions.first { !$0.isDistribution && $0.localFolder == folder && !$0.identities.isDisjoint(with: identities) }
    }

    func focus(_ session: FileTransferWindowSession) -> UUID {
        session.showWindow()
        return session.id
    }

    func dismiss(_ id: UUID) {
        guard let session = session(id) else { return }
        session.windowClosed()
        if session.tasks.isEmpty && session.mappedRemotePath == nil {
            sessions.removeAll { $0.id == id }
            observations[id] = nil
        }
    }

    func shutdown() {
        for session in sessions { session.shutdown() }
        sessions.removeAll()
        observations.removeAll()
    }
}

@MainActor
final class FileTransferWindowSession: ObservableObject, Identifiable {
    enum Connection: Equatable {
        case connecting, awaitingApproval, connected(FileTransferRemote, route: String), disconnected(String)
        var ready: Bool {
            if case .connected = self { return true }
            return false
        }
    }

    struct Distribution {
        var destination: String?
    }

    private enum Navigation { case push, back, refresh }
    private enum Intent { case pause, cancel }
    private final class Work {
        let manifest: FileTreeManifest
        var cursor = 0
        var committed: UInt64 = 0
        var stepID: UUID?
        var relativePath: String?
        var lastProgress: (time: TimeInterval, bytes: UInt64)?

        init(_ manifest: FileTreeManifest) { self.manifest = manifest }
    }
    private final class Attempt {
        let candidate: PortMappingManager.RouteCandidate
        var closeRoute: (() -> Void)?
        var tailnet: PortMappingManager.TailnetRoute?
        var client: FileTransferClient?
        var opened = false

        init(_ candidate: PortMappingManager.RouteCandidate) { self.candidate = candidate }
    }

    let id = UUID()
    private(set) var identities: Set<String>
    private(set) var target: FileTransferTarget
    private let deviceID: UUID?
    private let traffic: PortMappingTraffic
    private let files: FileTransferFileSystem
    private let localScope: FileTransferAccessScope
    private let initialLocalPath: String
    private var distribution: Distribution?
    var isDistribution: Bool { distribution != nil }
    private var attempt: Attempt?
    private var remainingRoutes: [PortMappingManager.RouteCandidate] = []
    private var retry: Task<Void, Never>?
    private var reconnectNumber = 0
    private var worker: Task<Void, Never>?
    private var runningID: UUID?
    private var work: [UUID: Work] = [:]
    private var intents: [UUID: Intent] = [:]
    private var navigationIDs: [FileTransferPane: UUID] = [:]

    @Published private(set) var windowVisible = true
    @Published private(set) var connection = Connection.connecting
    @Published private(set) var local = FileTransferBrowserState()
    @Published private(set) var remote = FileTransferBrowserState()
    @Published private(set) var tasks: [FileTransferTaskItem] = []
    @Published private(set) var mappedRemotePath: String?

    var localFolder: URL? {
        if case .directoryOnly(let folder) = localScope { return folder }
        return nil
    }

    func saveMapping() {
        guard localFolder != nil, connection.ready, !remote.busy, remote.error == nil, !remote.path.isEmpty else { return }
        mappedRemotePath = remote.path
    }

    func clearMapping() { mappedRemotePath = nil }

    var title: String { target.title }
    var connectionLabel: String {
        switch connection {
        case .connecting: "正在连接"
        case .awaitingApproval: "等待接收端批准"
        case .connected(_, let route): route
        case .disconnected(let reason):
            isDistribution && !hasTasks ? "分发已结束" : reason
        }
    }
    var hasTasks: Bool { tasks.contains { !$0.state.finished } }
    var connectedClient: FileTransferClient? { connection.ready ? attempt?.client : nil }

    init(target: FileTransferTarget, deviceID: UUID?, traffic: PortMappingTraffic,
         localScope: FileTransferAccessScope = .userAndVolumes, initialLocalPath: String? = nil,
         distribution: Distribution? = nil) {
        self.target = target
        identities = target.identities
        self.deviceID = deviceID
        self.traffic = traffic
        self.localScope = localScope
        files = FileTransferFileSystem(scope: localScope)
        self.distribution = distribution
        windowVisible = distribution == nil
        self.initialLocalPath = initialLocalPath ?? FileManager.default.homeDirectoryForCurrentUser
            .appendingPathComponent("Documents", isDirectory: true).path
    }

    func open() {
        let files = files
        let path = initialLocalPath
        Task {
            let root = try? await Task.detached(priority: .utility) { try files.listDirectory("") }.value
            local.quickLocations = root?.entries ?? []
            let fallback: String
            switch localScope {
            case .userAndVolumes: fallback = NSHomeDirectory()
            case .directoryOnly: fallback = local.quickLocations.first?.path ?? ""
            }
            if !(await navigate(.local, to: path, mode: .refresh)) {
                _ = await navigate(.local, to: fallback, mode: .refresh)
            }
        }
        reconnect()
    }

    func enqueueDistribution(_ urls: [URL]) {
        guard isDistribution else { return }
        tasks = urls.map { url in
            let folder = distribution?.destination ?? ""
            return .init(direction: .upload, name: url.lastPathComponent, isDirectory: url.hasDirectoryPath,
                         sourcePath: url.path, destinationDirectory: folder,
                         destinationPath: (try? FileTransferPath.appending(folder, relativePath: url.lastPathComponent)) ?? folder,
                         totalBytes: 0)
        }
        reconnect()
    }

    func reopen(_ target: FileTransferTarget) {
        identities.formUnion(target.identities)
        self.target = target
        showWindow()
    }

    func showWindow() {
        windowVisible = true
        if case .disconnected = connection { reconnect() }
    }

    func windowClosed() {
        windowVisible = false
        if !hasTasks { shutdown() }
    }

    func shutdown() {
        retry?.cancel()
        retry = nil
        clearAttempt()
        connection = .disconnected("文件传输已断开")
    }

    func reconnect() {
        reconnectNumber = 0
        beginConnection()
    }

    private func beginConnection() {
        guard !isDistribution || hasTasks else { return }
        retry?.cancel()
        retry = nil
        clearAttempt()
        connection = .connecting
        do {
            remainingRoutes = try target.routes()
            tryNextRoute(after: "没有可用的文件传输线路")
        } catch { markDisconnected(error.localizedDescription) }
    }

    private func tryNextRoute(after failure: String) {
        guard !remainingRoutes.isEmpty else {
            markDisconnected(failure)
            if (1..<3).contains(reconnectNumber), windowVisible || hasTasks {
                reconnectNumber += 1
                scheduleReconnect()
            }
            return
        }
        let candidate = remainingRoutes.removeFirst()
        let current = Attempt(candidate)
        attempt = current
        do {
            let close = try candidate.open({ [weak self, weak current] host, port, key, tailnet, direct in
                guard let self, let current, self.attempt === current, current.client == nil else { return }
                self.openClient(host: host, port: port, key: key, tailnet: tailnet, direct: direct, in: current)
            }, { [weak self, weak current] failure in
                guard let self, let current, self.attempt === current else { return }
                if current.opened {
                    if !failure.mayTryAlternateRoute {
                        self.connectionLost(.disconnected(failure.localizedDescription, mayTryAlternateRoute: false))
                    }
                } else { self.routeFailed(current, failure: failure) }
            })
            if attempt === current { current.closeRoute = close }
            else { close() }
        } catch {
            routeFailed(current, failure: (error as? PortMappingManager.RouteOpenFailure) ?? .terminal(error.localizedDescription))
        }
    }

    private func openClient(host: String, port: UInt16, key: PairingKey,
                            tailnet: PortMappingManager.TailnetRoute?, direct: Bool, in current: Attempt) {
        current.tailnet = tailnet
        let client: FileTransferClient
        do {
            client = try FileTransferClient(host: host, port: port, key: key, clientName: Host.current().localizedName ?? "QuietDesk Mac",
                                            deviceID: deviceID, localScope: localScope, distribution: isDistribution, traffic: traffic,
                                            outboundProxy: direct ? try OutboundProxyRouting.proxy(.direct) : nil) { [weak self, weak current] error in
                Task { @MainActor in
                    guard let self, let current, self.attempt === current, current.opened else { return }
                    self.connectionLost(error)
                }
            }
        } catch { routeFailed(current, failure: .terminal(error.localizedDescription)); return }
        current.client = client
        Task { [weak self, weak current] in
            do {
                let remote = try await client.connect()
                guard let self, let current, attempt === current else { await client.close(); return }
                current.opened = true
                current.tailnet?.confirmed()
                if let distribution {
                    connection = .awaitingApproval
                    let destination = try await client.requestDistribution(destination: distribution.destination,
                        itemCount: tasks.filter { !$0.state.finished }.count)
                    guard attempt === current else { return }
                    let paths = try tasks.map {
                        try FileTransferPath.appending(destination, relativePath: $0.name)
                    }
                    self.distribution?.destination = destination
                    for (index, path) in paths.enumerated() where tasks[index].destinationDirectory.isEmpty {
                        tasks[index].destinationDirectory = destination
                        tasks[index].destinationPath = path
                    }
                    connection = .connected(remote, route: current.tailnet?.label ?? current.candidate.label)
                    beginWork()
                    return
                }
                connection = .connected(remote, route: current.tailnet?.label ?? current.candidate.label)
                reconnectNumber = 0
                beginWork()
                let locations: FileDirectoryListing?
                do { locations = try await client.listDirectory("") }
                catch let error as FileTransferClientError {
                    if attempt === current { connectionLost(error) }
                    return
                } catch { locations = nil }
                guard attempt === current else { return }
                self.remote.quickLocations = locations?.entries ?? []
                let path = self.mappedRemotePath ?? self.remote.path
                let opened = await navigate(.remote, to: path, mode: .refresh)
                if !opened, !path.isEmpty, attempt === current {
                    _ = await navigate(.remote, to: "", mode: .refresh)
                }
            } catch {
                guard let self, let current, attempt === current else { return }
                if current.opened {
                    clearAttempt()
                    markDisconnected(error.localizedDescription)
                } else if case FileTransferClientError.disconnected(let reason, true) = error {
                    routeFailed(current, failure: current.candidate.viewerNetworkFailure(reason))
                } else { routeFailed(current, failure: .terminal(error.localizedDescription)) }
            }
        }
    }

    private func routeFailed(_ current: Attempt, failure: PortMappingManager.RouteOpenFailure) {
        guard attempt === current else { return }
        clearAttempt()
        if failure.mayTryAlternateRoute {
            if let fallback = current.tailnet?.fallback { remainingRoutes.insert(fallback, at: 0) }
            tryNextRoute(after: failure.localizedDescription)
        } else { markDisconnected(failure.localizedDescription) }
    }

    private func clearAttempt() {
        let previous = attempt
        attempt = nil
        if let client = previous?.client { Task { await client.close() } }
        previous?.closeRoute?()
    }

    private func connectionLost(_ error: FileTransferClientError) {
        clearAttempt()
        if isDistribution {
            markDisconnected(error.localizedDescription)
            return
        }
        connection = .disconnected(error.localizedDescription)
        guard case .disconnected(_, true) = error, (windowVisible || hasTasks), reconnectNumber < 3 else { return }
        reconnectNumber += 1
        scheduleReconnect()
    }

    private func markDisconnected(_ reason: String) {
        connection = .disconnected(reason)
        if isDistribution {
            for index in tasks.indices where tasks[index].state == .queued || tasks[index].cancelling {
                tasks[index].state = .failed(tasks[index].cancelling ? "取消待清理 · " + reason : reason)
            }
        }
    }

    private func scheduleReconnect() {
        let delay = 1 << max(0, reconnectNumber - 1)
        retry = Task { [weak self] in
            do { try await Task.sleep(for: .seconds(delay)) }
            catch { return }
            self?.beginConnection()
        }
    }

    func browser(_ pane: FileTransferPane) -> FileTransferBrowserState { pane == .local ? local : remote }

    private func mutateBrowser(_ pane: FileTransferPane, _ body: (inout FileTransferBrowserState) -> Void) {
        if pane == .local { body(&local) } else { body(&remote) }
    }

    func navigate(_ pane: FileTransferPane, to path: String) { Task { _ = await navigate(pane, to: path, mode: .push) } }
    func goBack(_ pane: FileTransferPane) {
        guard let path = browser(pane).history.last else { return }
        Task { _ = await navigate(pane, to: path, mode: .back) }
    }

    func goUp(_ pane: FileTransferPane) {
        if let path = browser(pane).listing?.parentPath { navigate(pane, to: path) }
    }

    func refresh(_ pane: FileTransferPane) {
        let path = browser(pane).path
        Task { _ = await navigate(pane, to: path, mode: .refresh) }
    }

    private func navigate(_ pane: FileTransferPane, to path: String, mode: Navigation) async -> Bool {
        let request = UUID()
        navigationIDs[pane] = request
        mutateBrowser(pane) { $0.busy = true; $0.error = nil }
        do {
            let listing: FileDirectoryListing
            if pane == .local {
                let files = files
                listing = try await Task.detached(priority: .utility) { try files.listDirectory(path) }.value
            } else {
                guard let client = connectedClient else { throw DeskError.invalid("请先连接远端") }
                listing = try await client.listDirectory(path)
            }
            guard navigationIDs[pane] == request else { return false }
            mutateBrowser(pane) { state in
                if mode == .push, state.path != listing.path { state.history.append(state.path) }
                if mode == .back, !state.history.isEmpty { state.history.removeLast() }
                if state.path == listing.path {
                    state.selectedPaths.formIntersection(listing.entries.map(\.path))
                } else { state.selectedPaths.removeAll() }
                state.listing = listing
                state.sortEntries()
                state.busy = false
            }
            return true
        } catch {
            guard navigationIDs[pane] == request else { return false }
            mutateBrowser(pane) { $0.busy = false; $0.error = error.localizedDescription }
            return false
        }
    }

    func createFolder(_ pane: FileTransferPane, name: String) {
        let parent = browser(pane).path
        guard !parent.isEmpty else { return }
        let files = files
        Task {
            do {
                if pane == .local {
                    _ = try await Task.detached(priority: .utility) { try files.createDirectory(parentPath: parent, name: name) }.value
                } else {
                    guard let client = connectedClient else { throw DeskError.invalid("请先连接远端") }
                    _ = try await client.createDirectory(parentPath: parent, name: name)
                }
                if browser(pane).path == parent { refresh(pane) }
            } catch { mutateBrowser(pane) { $0.error = error.localizedDescription } }
        }
    }

    func toggle(_ pane: FileTransferPane, path: String) {
        mutateBrowser(pane) {
            if !$0.selectedPaths.insert(path).inserted { $0.selectedPaths.remove(path) }
        }
    }

    func selectAll(_ pane: FileTransferPane, selected: Bool) {
        mutateBrowser(pane) { $0.selectedPaths = selected ? Set($0.entries.map(\.path)) : [] }
    }

    func sort(_ pane: FileTransferPane, by column: FileTransferBrowserState.Sort) {
        mutateBrowser(pane) {
            if $0.sort == column { $0.ascending.toggle() }
            else { $0.sort = column; $0.ascending = true }
            $0.sortEntries()
        }
    }

    func canSend(_ pane: FileTransferPane, entry: FileBrowserEntry? = nil) -> Bool {
        let other = browser(pane == .local ? .remote : .local)
        guard connection.ready, !other.busy, !other.path.isEmpty else { return false }
        if let entry { return entry.kind != .volume }
        let state = browser(pane)
        return state.entries.contains { $0.kind != .volume && state.selectedPaths.contains($0.path) }
    }

    func enqueue(from pane: FileTransferPane, entry: FileBrowserEntry? = nil) {
        guard canSend(pane, entry: entry) else { return }
        let state = browser(pane)
        let chosen = entry.map { [$0] } ?? state.sortedEntries.filter { state.selectedPaths.contains($0.path) }
        let destination = browser(pane == .local ? .remote : .local).path
        for entry in chosen where entry.kind != .volume {
            let name = state.path.isEmpty ? (entry.path as NSString).lastPathComponent : entry.name
            guard let path = try? FileTransferPath.appending(destination, relativePath: name) else { continue }
            tasks.append(.init(direction: pane == .local ? .upload : .download, name: name,
                               isDirectory: entry.kind == .directory, sourcePath: entry.path,
                               destinationDirectory: destination, destinationPath: path, totalBytes: entry.size))
        }
        beginWork()
    }

    func startAll() {
        for item in tasks where item.state.canStart && !item.cancelling { edit(item.id) { $0.state = .queued } }
        if case .disconnected = connection { reconnect() }
        beginWork()
    }

    func pauseAll() {
        for item in tasks where item.state.canPause { pause(item.id) }
    }

    func cancelAll() {
        for item in tasks where !item.state.finished { cancel(item.id) }
    }

    func clearFinished() { tasks.removeAll { $0.state.finished } }
    func remove(_ id: UUID) { tasks.removeAll { $0.id == id && $0.state.finished } }

    func start(_ id: UUID) {
        guard let item = item(id), item.state.canStart, !item.cancelling else { return }
        edit(id) { $0.state = .queued }
        if case .disconnected = connection { reconnect() }
        beginWork()
    }

    func pause(_ id: UUID) {
        guard let item = item(id), item.state.canPause, !item.cancelling else { return }
        if runningID != id { edit(id) { $0.state = .paused }; return }
        intents[id] = .pause
        signalStop(id, deleting: false)
    }

    func cancel(_ id: UUID) {
        guard let item = item(id), !item.state.finished, !item.cancelling else { return }
        if runningID != id, work[id]?.stepID == nil {
            endCancellation(id)
            if isDistribution, !hasTasks { shutdown() }
            return
        }
        intents[id] = .cancel
        edit(id) { $0.cancelling = true; $0.speedBytesPerSecond = 0 }
        if runningID == id { signalStop(id, deleting: true) }
        if isDistribution, case .disconnected = connection { reconnect() }
        beginWork()
    }

    private func signalStop(_ id: UUID, deleting: Bool) {
        guard let step = work[id]?.stepID, let client = connectedClient else { return }
        Task { try? await client.stopTransfer(id: step, deletePartial: deleting) }
    }

    private func beginWork() {
        guard worker == nil else { return }
        let canClean = tasks.contains { $0.cancelling && ($0.direction == .download || connectedClient != nil) }
        guard canClean || (connectedClient != nil && tasks.contains { $0.state == .queued && !$0.cancelling }) else { return }
        worker = Task { [weak self] in await self?.processQueue() }
    }

    private func processQueue() async {
        defer {
            worker = nil
            if !windowVisible, !hasTasks { shutdown() }
        }
        while !Task.isCancelled {
            if let item = tasks.first(where: { $0.cancelling && ($0.direction == .download || connectedClient != nil) }) {
                if !(await cleanup(item)) { return }
            } else if let client = connectedClient, let item = tasks.first(where: { $0.state == .queued && !$0.cancelling }) {
                await run(item, client: client)
            } else { return }
        }
    }

    private func cleanup(_ item: FileTransferTaskItem) async -> Bool {
        do {
            if let step = work[item.id], let id = step.stepID, let path = step.relativePath {
                if item.direction == .upload {
                    guard let client = connectedClient else { return false }
                    try await client.discardUpload(id: id, directory: item.destinationDirectory, relativePath: path)
                } else {
                    let files = files
                    try await Task.detached(priority: .utility) {
                        try files.discardPartial(id: id, directory: item.destinationDirectory, relativePath: path)
                    }.value
                }
            }
            endCancellation(item.id)
            return true
        } catch {
            if case FileTransferClientError.disconnected = error { return false }
            intents[item.id] = nil
            edit(item.id) { $0.cancelling = false; $0.state = .failed(error.localizedDescription) }
            return true
        }
    }

    private func endCancellation(_ id: UUID) {
        work[id] = nil
        intents[id] = nil
        edit(id) { $0.state = .cancelled; $0.cancelling = false; $0.speedBytesPerSecond = 0 }
    }

    private func run(_ item: FileTransferTaskItem, client: FileTransferClient) async {
        let id = item.id
        runningID = id
        defer { runningID = nil }
        do {
            let plan: Work
            if let existing = work[id] { plan = existing }
            else {
                edit(id) { $0.state = .preparing }
                let manifest: FileTreeManifest
                if item.direction == .upload {
                    let files = files
                    manifest = try await Task.detached(priority: .utility) { try files.statTree(item.sourcePath) }.value
                } else { manifest = try await client.statTree(item.sourcePath) }
                plan = Work(manifest)
                work[id] = plan
                edit(id) { $0.totalBytes = manifest.entries.reduce(0) { $0 + $1.size } }
            }
            edit(id) { $0.state = .transferring }
            while plan.cursor < plan.manifest.entries.count {
                guard intents[id] == nil else { break }
                let entry = plan.manifest.entries[plan.cursor]
                let resolved = try await runStep(entry, plan: plan, item: item, client: client)
                plan.cursor += 1
                plan.committed += entry.size
                plan.stepID = nil
                plan.relativePath = nil
                edit(id) {
                    $0.transferredBytes = plan.committed
                    if entry.relativePath.isEmpty { $0.destinationPath = resolved }
                }
            }
            if intents[id] == .cancel { return }
            if plan.cursor == plan.manifest.entries.count {
                work[id] = nil
                complete(item)
            } else { edit(id) { $0.state = .paused; $0.speedBytesPerSecond = 0 } }
        } catch {
            if case let error as FileTransferClientError = error,
               case .disconnected = error, connectedClient === client { connectionLost(error) }
            if intents[id] == .cancel { return }
            edit(id) {
                $0.speedBytesPerSecond = 0
                if intents[id] == .pause { $0.state = .paused }
                else if !isDistribution, case FileTransferClientError.disconnected(_, true) = error { $0.state = .queued }
                else { $0.state = .failed(error.localizedDescription) }
            }
        }
        intents[id] = nil
    }

    private func runStep(_ entry: FileTreeManifestEntry, plan: Work, item: FileTransferTaskItem,
                         client: FileTransferClient) async throws -> String {
        let relative = entry.relativePath.isEmpty ? item.name : item.name + "/" + entry.relativePath
        let destination = try FileTransferPath.appending(item.destinationDirectory, relativePath: relative)
        if entry.isDirectory {
            let parent = (destination as NSString).deletingLastPathComponent
            let name = (destination as NSString).lastPathComponent
            if item.direction == .upload { try await client.ensureDirectory(parentPath: parent, name: name) }
            else {
                let files = files
                try await Task.detached(priority: .utility) { try files.ensureDirectory(parentPath: parent, name: name) }.value
            }
            return destination
        }
        let source = entry.relativePath.isEmpty ? item.sourcePath
            : try FileTransferPath.appending(item.sourcePath, relativePath: entry.relativePath)
        let step = plan.stepID ?? (entry.relativePath.isEmpty ? item.id : UUID())
        plan.stepID = step
        plan.relativePath = relative
        plan.lastProgress = nil
        let progress: @Sendable (FileTransferProgress) -> Void = { [weak self] progress in
            Task { @MainActor in self?.recordProgress(progress, id: item.id, step: step) }
        }
        let result: FileTransferResult
        if item.direction == .upload {
            result = try await client.upload(id: step, sourcePath: source, destinationDirectory: item.destinationDirectory,
                relativePath: relative, expectedSize: entry.size, expectedModifiedAt: entry.modifiedAt, progress: progress)
        } else {
            result = try await client.download(id: step, sourcePath: source, destinationDirectory: item.destinationDirectory,
                relativePath: relative, expectedSize: entry.size, expectedModifiedAt: entry.modifiedAt, progress: progress)
        }
        return result.finalPath
    }

    private func recordProgress(_ progress: FileTransferProgress, id: UUID, step: UUID) {
        guard let plan = work[id], plan.stepID == step, runningID == id, intents[id] == nil else { return }
        let now = SessionClock.uptime
        let offset = progress.receivedBytes
        if let last = plan.lastProgress {
            guard offset >= last.bytes, plan.committed + offset >= (item(id)?.transferredBytes ?? 0) else { return }
            if now - last.time >= 0.3 {
                plan.lastProgress = (now, offset)
                edit(id) {
                    $0.speedBytesPerSecond = Double(offset - last.bytes) / (now - last.time)
                }
            }
        } else {
            plan.lastProgress = (now, progress.resumeOffset)
            edit(id) { $0.speedBytesPerSecond = 0 }
        }
        edit(id) { $0.transferredBytes = plan.committed + offset }
    }

    private func complete(_ item: FileTransferTaskItem) {
        edit(item.id) { $0.state = .completed; $0.speedBytesPerSecond = 0 }
        guard !isDistribution else { return }
        let pane: FileTransferPane = item.direction == .upload ? .remote : .local
        if browser(pane).path == item.destinationDirectory { refresh(pane) }
    }

    private func item(_ id: UUID) -> FileTransferTaskItem? { tasks.first { $0.id == id } }

    private func edit(_ id: UUID, _ body: (inout FileTransferTaskItem) -> Void) {
        if let index = tasks.firstIndex(where: { $0.id == id }) { body(&tasks[index]) }
    }
}
