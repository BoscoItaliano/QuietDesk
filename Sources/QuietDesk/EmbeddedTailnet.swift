import AppKit
import Network
import QuietDeskCore

@MainActor
final class EmbeddedTailnet: ObservableObject {
    struct Exposure: Equatable {
        var port: UInt16 = 0
        var udp = false
    }

    struct NodeSnapshot: Equatable {
        var enabled: Bool
        var state = ""
        var ip: String?
        var shared = Exposure()
        var message: String?
        var peerPath: String?
        var peerRelay: String?
        var changingAccount = false

        var isRunning: Bool { enabled && state == "Running" }
    }

    struct BridgeCandidate {
        let source: TailnetSource
        let controlURL: String?
        fileprivate var previous: TailnetBridgeLease?
    }

    struct Bridge {
        let localPort: UInt16
        let source: TailnetSource
        let controlURL: String?
        let fallback: BridgeCandidate?
    }

    @Published private(set) var official: NodeSnapshot
    @Published private(set) var custom: NodeSnapshot
    @Published private(set) var customControlURL: String

    var hasAnyEnabledNode: Bool { official.enabled || custom.enabled }
    var hasAnyRunningNode: Bool { official.isRunning || custom.isRunning }
    var shared: Exposure {
        let active = [official.shared, custom.shared].filter { $0.port != 0 }
        guard let port = (active.first { $0.port == requestedShare } ?? active.first)?.port else { return Exposure() }
        return Exposure(port: port, udp: active.contains { $0.port == port && $0.udp })
    }

    private let defaults: UserDefaults
    private let officialNode: TailnetNode
    private let customNode: TailnetNode
    private var requestedShare: UInt16 = 0
    private var datagramListener: NWListener?

    init(defaults: UserDefaults = .standard, executable: URL? = nil, directory: URL? = nil) {
        let executable = executable ?? Bundle.main.bundleURL.appendingPathComponent("Contents/Helpers/QuietDeskTailnet")
        let directory = directory ?? FileManager.default.urls(for: .applicationSupportDirectory, in: .userDomainMask)[0]
            .appendingPathComponent(AppDataLocation.folderName()).appendingPathComponent("Tailscale", isDirectory: true)
        Self.migrate(defaults: defaults, directory: directory)

        let customControlURL = (try? Self.normalizedControlURL(defaults.string(forKey: "embeddedHeadscaleControlURL") ?? "")) ?? ""
        let official = NodeSnapshot(enabled: defaults.bool(forKey: "embeddedTailnetEnabled"))
        let custom = NodeSnapshot(enabled: !customControlURL.isEmpty && defaults.bool(forKey: "embeddedHeadscaleEnabled"))
        self.defaults = defaults
        self.customControlURL = customControlURL
        self.official = official
        self.custom = custom
        officialNode = TailnetNode(defaults: defaults, executable: executable, directory: directory,
                                   source: .official, enabledKey: "embeddedTailnetEnabled", controlURL: "", snapshot: official)
        customNode = TailnetNode(defaults: defaults, executable: executable, directory: directory,
                                 source: .custom, enabledKey: "embeddedHeadscaleEnabled", controlURL: customControlURL, snapshot: custom)
        officialNode.didChange = { [weak self] in self?.official = $0 }
        customNode.didChange = { [weak self] in self?.custom = $0 }
        officialNode.startPolling()
        customNode.startPolling()
    }

    private static func migrate(defaults: UserDefaults, directory: URL) {
        let migrated = "embeddedTailnetDualNodeMigratedV1"
        guard !defaults.bool(forKey: migrated) else { return }
        let raw = defaults.string(forKey: "embeddedTailnetControlURL") ?? ""
        if let controlURL = try? normalizedControlURL(raw), !controlURL.isEmpty {
            defaults.set(controlURL, forKey: "embeddedHeadscaleControlURL")
            defaults.set(defaults.bool(forKey: "embeddedTailnetEnabled"), forKey: "embeddedHeadscaleEnabled")
            let officialState = directory.appendingPathComponent("tailscaled.state")
            defaults.set(FileManager.default.fileExists(atPath: officialState.path), forKey: "embeddedTailnetEnabled")
        } else {
            defaults.set(false, forKey: "embeddedHeadscaleEnabled")
        }
        defaults.set(true, forKey: migrated)
    }

    private func node(for source: TailnetSource) -> TailnetNode { source == .official ? officialNode : customNode }

    func login(_ source: TailnetSource) { node(for: source).login() }

    func disable(_ source: TailnetSource, logout: Bool) { node(for: source).disable(logout: logout) }

    func setCustomControlURL(_ value: String) throws {
        let normalized = try Self.normalizedControlURL(value)
        guard normalized != customControlURL else { return }
        guard !custom.changingAccount else { throw DeskError.invalid("请等待自建 Tailscale 的账号操作完成") }
        customControlURL = normalized
        defaults.set(normalized, forKey: "embeddedHeadscaleControlURL")
        customNode.setControlURL(normalized)
    }

    @discardableResult
    func setSharing(port: UInt16, afterChange: (() -> Void)? = nil) -> Task<Void, Never>? {
        requestedShare = port
        return synchronizeSharing(afterChange: afterChange)
    }

    func datagramReadiness(_ listener: NWListener, ready: Bool) {
        if ready { datagramListener = listener }
        else if datagramListener === listener { datagramListener = nil }
        synchronizeSharing()
    }

    func retireDatagram(_ listener: NWListener) {
        if datagramListener === listener { datagramListener = nil }
        synchronizeSharing { listener.cancel() }
    }

    func waitForSharingChanges() async {
        let tasks = [officialNode.shareTask, customNode.shareTask]
        for task in tasks { await task?.value }
    }

    func afterSharingChanges(_ body: @escaping () -> Void) {
        completeSharing([officialNode.shareTask, customNode.shareTask], afterChange: body)
    }

    @discardableResult
    private func synchronizeSharing(afterChange: (() -> Void)? = nil) -> Task<Void, Never>? {
        let desired = Exposure(port: requestedShare, udp: requestedShare != 0 && datagramListener?.port?.rawValue == requestedShare)
        officialNode.desiredShare = desired
        customNode.desiredShare = desired
        return completeSharing([officialNode.synchronizeSharing(), customNode.synchronizeSharing()], afterChange: afterChange)
    }

    @discardableResult
    private func completeSharing(_ tasks: [Task<Void, Never>?], afterChange: (() -> Void)?) -> Task<Void, Never>? {
        let pending = tasks.compactMap { $0 }
        if pending.isEmpty { afterChange?(); return nil }
        return Task {
            for task in pending { await task.value }
            afterChange?()
        }
    }

    func bridge(host: String, port: UInt16, preferredSource: TailnetSource? = nil, preferredControlURL: String? = nil,
                ready: @escaping (Bridge) -> Void, failed: @escaping (String) -> Void,
                peerRouteChanged: ((String?, String?) -> Void)? = nil) -> () -> Void {
        openBridge(host: host, port: port, ready: ready, failed: failed, peerRouteChanged: peerRouteChanged) {
            try await self.candidates(host: host, preferredSource: preferredSource, preferredControlURL: preferredControlURL)
        }
    }

    func bridge(host: String, port: UInt16, candidate: BridgeCandidate, ready: @escaping (Bridge) -> Void,
                failed: @escaping (String) -> Void, peerRouteChanged: ((String?, String?) -> Void)? = nil) -> () -> Void {
        openBridge(host: host, port: port, ready: ready, failed: failed, peerRouteChanged: peerRouteChanged) {
            await candidate.previous?.close()?.value
            return [candidate]
        }
    }

    private func candidates(host: String, preferredSource: TailnetSource?, preferredControlURL: String?) async throws -> [BridgeCandidate] {
        let address = TailnetAddress.canonicalAddress(for: host)
        guard try TailnetAddress.host(in: address) == host else { throw DeskError.invalid("无效的 Tailscale 地址") }
        let customCandidate = BridgeCandidate(source: .custom, controlURL: customControlURL)
        let officialCandidate = BridgeCandidate(source: .official, controlURL: nil)
        async let officialLookup = officialNode.lookup(host)
        async let customLookup = customNode.lookup(host)
        let (officialReply, customReply) = await (officialLookup, customLookup)
        try Task.checkCancellation()

        let candidates = [(officialCandidate, officialReply), (customCandidate, customReply)]
            .filter { $0.1?.peerFound == true && node(for: $0.0.source).matches(controlURL: $0.0.controlURL) }
        if candidates.count == 1 { return [candidates[0].0] }
        if candidates.count == 2 {
            let prefersCustom = preferredSource == .custom &&
                (preferredControlURL == nil || (try? Self.normalizedControlURL(preferredControlURL ?? "")) == customCandidate.controlURL)
            if prefersCustom || (preferredSource != .official && customReply?.peerOnline == true && officialReply?.peerOnline != true) {
                return [customCandidate, officialCandidate]
            }
            return [officialCandidate, customCandidate]
        }
        if officialReply?.selfMatch == true || customReply?.selfMatch == true {
            throw DeskError.invalid("不能连接本机自身的 Tailscale 地址，请输入被控端地址")
        }
        let running = [(officialCandidate, officialReply), (customCandidate, customReply)].compactMap { candidate, reply -> String? in
            let node = node(for: candidate.source)
            guard node.matches(controlURL: candidate.controlURL), (reply?.state ?? node.snapshot.state) == "Running" else { return nil }
            return candidate.source.title
        }
        guard !running.isEmpty else { throw DeskError.invalid("请先在「网络与线路 → Tailscale」完成登录") }
        throw DeskError.invalid("在已连接的\(running.joined(separator: "与"))中未找到 \(host)，请检查两端登录状态与访问规则")
    }

    private func openBridge(host: String, port: UInt16, ready: @escaping (Bridge) -> Void,
                            failed: @escaping (String) -> Void, peerRouteChanged: ((String?, String?) -> Void)?,
                            resolve: @escaping () async throws -> [BridgeCandidate]) -> () -> Void {
        var lease: TailnetBridgeLease?
        let opening = Task {
            do {
                let candidates = try await resolve()
                for (index, candidate) in candidates.enumerated() {
                    try Task.checkCancellation()
                    do {
                        let node = node(for: candidate.source)
                        let opened = try await node.openBridge(host: host, port: port, controlURL: candidate.controlURL,
                                                               peerRouteChanged: peerRouteChanged)
                        lease = opened
                        if Task.isCancelled { _ = opened.close(); return }
                        let fallback = candidates.dropFirst(index + 1).first.map {
                            BridgeCandidate(source: $0.source, controlURL: $0.controlURL, previous: opened)
                        }
                        ready(Bridge(localPort: opened.localPort, source: candidate.source,
                                     controlURL: candidate.controlURL, fallback: fallback))
                        return
                    } catch where index < candidates.count - 1 {
                        continue
                    }
                }
            } catch {
                if !Task.isCancelled { failed(error.localizedDescription) }
            }
        }
        return {
            opening.cancel()
            _ = lease?.close()
        }
    }

    static func normalizedControlURL(_ value: String) throws -> String {
        let text = value.trimmingCharacters(in: .whitespacesAndNewlines)
        if text.isEmpty { return "" }
        let invalid = DeskError.invalid("Tailscale 控制服务地址需为 HTTPS，且不含账号密码、查询参数或片段。HTTP 仅允许本机测试地址")
        guard let separator = text.range(of: "://"),
              let url = URL(string: text, encodingInvalidCharacters: false),
              var parts = URLComponents(url: url, resolvingAgainstBaseURL: false),
              let scheme = parts.scheme?.lowercased(), let host = parts.host?.lowercased(), !host.isEmpty,
              scheme == "https" || (scheme == "http" && ["127.0.0.1", "localhost"].contains(host)),
              parts.user == nil, parts.password == nil, parts.query == nil, parts.fragment == nil,
              parts.rangeOfPort == nil || parts.port != nil, (1...65_535).contains(parts.port ?? 443) else { throw invalid }
        let authority = text[separator.upperBound...].prefix { $0 != "/" }
        guard !authority.hasSuffix(":"), !authority.contains("%") else { throw invalid }
        var canonicalHost = host
        if authority.hasPrefix("[") {
            guard let closing = authority.firstIndex(of: "]"),
                  closing == authority.index(before: authority.endIndex) || (parts.port != nil && authority[authority.index(after: closing)] == ":"),
                  let address = IPv6Address(String(authority[authority.index(after: authority.startIndex)..<closing])) else { throw invalid }
            canonicalHost = "[" + String(describing: address) + "]"
        } else {
            let hostname = authority.prefix { $0 != ":" }
            let domain = hostname.hasSuffix(".") ? hostname.dropLast() : hostname
            let labels = domain.split(separator: ".", omittingEmptySubsequences: false)
            let numericHost = domain.utf8.allSatisfy { (48...57).contains($0) || $0 == 46 }
            guard !domain.isEmpty, domain.utf8.count <= 253,
                  !numericHost || IPv4Address(String(domain)) != nil,
                  labels.allSatisfy({ label in
                      (1...63).contains(label.utf8.count) && !label.hasPrefix("-") && !label.hasSuffix("-") &&
                          label.utf8.allSatisfy { (48...57).contains($0) || (65...90).contains($0) || (97...122).contains($0) || $0 == 45 }
                  }) else { throw invalid }
        }
        parts.scheme = scheme
        parts.host = canonicalHost
        if parts.port == (scheme == "https" ? 443 : 80) { parts.port = nil }
        var path = parts.percentEncodedPath
        while path.hasSuffix("/") { path.removeLast() }
        parts.percentEncodedPath = path
        guard let canonical = parts.string else { throw invalid }
        return canonical
    }

    static func loginURL(_ value: String, controlURL: String? = nil) -> URL? {
        guard let url = URL(string: value, encodingInvalidCharacters: false),
              let parts = URLComponents(url: url, resolvingAgainstBaseURL: false),
              let scheme = parts.scheme?.lowercased(), let host = parts.host?.lowercased(),
              parts.user == nil, parts.password == nil, parts.rangeOfPort == nil || parts.port != nil else { return nil }
        let port = parts.port ?? (scheme == "https" ? 443 : 80)
        guard (1...65_535).contains(port) else { return nil }
        if controlURL?.isEmpty != false {
            return scheme == "https" && port == 443 && ["login.tailscale.com", "controlplane.tailscale.com"].contains(host) ? url : nil
        }
        guard let controlURL, let normalized = try? normalizedControlURL(controlURL), !normalized.isEmpty,
              let control = URLComponents(string: normalized), scheme == control.scheme, host == control.host?.lowercased(),
              port == (control.port ?? (scheme == "https" ? 443 : 80)) else { return nil }
        return url
    }
}

@MainActor
private final class TailnetBridgeLease {
    let localPort: UInt16
    private var requestClose: (() -> Task<Void, Never>?)?
    private var closing: Task<Void, Never>?

    init(localPort: UInt16, close: @escaping () -> Task<Void, Never>?) {
        self.localPort = localPort
        requestClose = close
    }

    func close() -> Task<Void, Never>? {
        if let requestClose {
            self.requestClose = nil
            closing = requestClose()
        }
        return closing
    }
}

@MainActor
private final class TailnetNode {
    typealias Exposure = EmbeddedTailnet.Exposure
    typealias NodeSnapshot = EmbeddedTailnet.NodeSnapshot

    struct Reply: Decodable {
        private enum CodingKeys: String, CodingKey {
            case id, state, ip, authURL, port, udp, error, peerPath, peerRelay, bridgeRoutes
            case peerFound, peerOnline, selfMatch
        }
        var source: Process?
        let id: Int
        let state: String?
        let ip: String?
        let authURL: String?
        let port: UInt16?
        let udp: Bool?
        let error: String?
        let peerPath: String?
        let peerRelay: String?
        let bridgeRoutes: [String: BridgeRoute]?
        let peerFound: Bool?
        let peerOnline: Bool?
        let selfMatch: Bool?
    }

    struct BridgeRoute: Decodable, Equatable {
        let path: String
        let relay: String?
    }

    private struct BridgeObservation {
        let openedWith: Int
        let onChange: (String?, String?) -> Void
        var route: BridgeRoute?
    }

    private struct Request: Encodable {
        let id: Int
        let op: String
        let host: String?
        let port: UInt16?
        let udp: Bool?
    }

    var didChange: ((NodeSnapshot) -> Void)?
    private(set) var snapshot: NodeSnapshot {
        didSet { if snapshot != oldValue { didChange?(snapshot) } }
    }
    var desiredShare = Exposure()
    private(set) var shareTask: Task<Void, Never>?
    private var controlURL: String

    private let defaults: UserDefaults
    private let source: TailnetSource
    private let enabledKey: String
    private let executable: URL
    private let directory: URL
    private var process: Process?
    private var input: FileHandle?
    private let writes = DispatchQueue(label: "quietdesk.tailnet.stdin")
    private var nextID = 0
    private var lastExposureReply = 0
    private var lastStatusReply = 0
    private var pending: [Int: CheckedContinuation<Reply, Error>] = [:]
    private var bridgeObservations: [UInt16: BridgeObservation] = [:]
    private var pollTask: Task<Void, Never>?
    private var planned: Exposure?
    private var sharingRevision = 0
    private var processExit: Task<Void, Never>?
    private var browserRequested = false
    private var stopTask: Task<Void, Never>?
    private var lastStatusError: String?

    init(defaults: UserDefaults, executable: URL, directory: URL, source: TailnetSource,
         enabledKey: String, controlURL: String, snapshot: NodeSnapshot) {
        self.defaults = defaults
        self.source = source
        self.executable = executable
        self.directory = directory
        self.enabledKey = enabledKey
        self.controlURL = controlURL
        self.snapshot = snapshot
    }

    private func launch() throws {
        guard process == nil else { return }
        try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true,
                                               attributes: [.posixPermissions: 0o700])
        let child = Process(), stdin = Pipe(), stdout = Pipe()
        child.executableURL = executable
        child.arguments = ["--state-dir", directory.path]
        if !controlURL.isEmpty { child.arguments?.append(contentsOf: ["--control-url", controlURL]) }
        child.standardInput = stdin
        child.standardOutput = stdout
        child.standardError = FileHandle.nullDevice
        let reader = stdout.fileHandleForReading
        try child.run()
        try? stdout.fileHandleForWriting.close()
        try? stdin.fileHandleForReading.close()
        process = child
        input = stdin.fileHandleForWriting
        _ = fcntl(stdin.fileHandleForWriting.fileDescriptor, F_SETNOSIGPIPE, 1)
        DispatchQueue.global(qos: .utility).async { [weak self] in
            var buffer = Data()
            while true {
                let chunk = reader.availableData
                if chunk.isEmpty { break }
                buffer.append(chunk)
                while let newline = buffer.firstIndex(of: 10) {
                    let line = buffer[..<newline]
                    guard line.count <= 65536, let reply = try? JSONDecoder().decode(Reply.self, from: line) else {
                        DispatchQueue.main.async { [weak self] in self?.disconnected(child) }
                        return
                    }
                    buffer.removeSubrange(...newline)
                    DispatchQueue.main.async { [weak self] in self?.received(reply, from: child) }
                }
                if buffer.count > 65536 { break }
            }
            DispatchQueue.main.async { [weak self] in self?.disconnected(child) }
        }
    }

    private func disconnected(_ child: Process) {
        guard process === child else { return }
        shutdown()
        if snapshot.enabled { lastStatusError = "Tailscale 组件已断开"; snapshot.message = lastStatusError }
    }

    private func shutdown() {
        let child = process
        process = nil
        try? input?.close()
        input = nil
        if let child {
            if child.isRunning { child.terminate() }
            processExit = Task {
                await Task.detached { child.waitUntilExit() }.value
                processExit = nil
            }
        }
        for reply in pending.values { reply.resume(throwing: DeskError.invalid("Tailscale 组件已断开")) }
        pending.removeAll()
        snapshot.state = ""
        snapshot.ip = nil
        snapshot.shared = Exposure()
        snapshot.peerPath = nil
        snapshot.peerRelay = nil
        let observations = bridgeObservations.values
        bridgeObservations.removeAll()
        for observation in observations where observation.route != nil { observation.onChange(nil, nil) }
    }

    private func received(_ reply: Reply, from child: Process) {
        guard process === child, let continuation = pending.removeValue(forKey: reply.id) else { return }
        var completed = reply
        completed.source = child
        continuation.resume(returning: completed)
    }

    private func request(_ op: String, host: String? = nil, port: UInt16? = nil, udp: Bool? = nil,
                         expectedControlURL: String? = nil) async throws -> Reply {
        // The replacement helper reuses the private state directory and the WireGuard port.
        if process == nil, let processExit {
            await processExit.value
            try Task.checkCancellation()
        }
        guard snapshot.enabled, stopTask == nil || op == "logout" || op == "close" else { throw DeskError.invalid("请先在「网络与线路 → Tailscale」登录") }
        if let expectedControlURL, controlURL != expectedControlURL {
            throw DeskError.invalid("Tailscale 控制服务已更改，请重试")
        }
        try launch()
        guard let child = process, let input else { throw DeskError.invalid("无法启动 Tailscale 组件") }
        nextID += 1
        let id = nextID
        var packet = try JSONEncoder().encode(Request(id: id, op: op, host: host, port: port, udp: udp))
        packet.append(10)
        let reply: Reply = try await withCheckedThrowingContinuation { continuation in
            pending[id] = continuation
            writes.async { [weak self, packet] in
                do { try input.write(contentsOf: packet) }
                catch { DispatchQueue.main.async { [weak self] in self?.disconnected(child) } }
            }
            DispatchQueue.main.asyncAfter(deadline: .now() + 35) { [weak self, weak child] in
                guard let self, let child, self.pending[id] != nil else { return }
                self.disconnected(child)
            }
        }
        if op != "share", let error = reply.error, !error.isEmpty { throw DeskError.invalid("Tailscale：\(error)") }
        return reply
    }

    private func updateExposure(_ reply: Reply) {
        guard reply.source === process, reply.id > lastExposureReply else { return }
        lastExposureReply = reply.id
        snapshot.shared = Exposure(port: reply.port ?? 0, udp: reply.udp ?? false)
    }

    private func update(_ reply: Reply) {
        guard reply.source === process, reply.id > lastStatusReply, let backendState = reply.state else { return }
        lastStatusReply = reply.id
        snapshot.state = backendState
        snapshot.ip = reply.ip
        snapshot.peerPath = reply.peerPath
        snapshot.peerRelay = reply.peerRelay
        updateBridgeRoutes(backendState == "Running" ? reply.bridgeRoutes : nil, replyID: reply.id)
        updateExposure(reply)
        if snapshot.message == lastStatusError { snapshot.message = nil }
        lastStatusError = nil
        if backendState == "Running" {
            browserRequested = false
            synchronizeSharing()
        } else if browserRequested, let address = reply.authURL, !address.isEmpty {
            browserRequested = false
            guard let url = EmbeddedTailnet.loginURL(address, controlURL: controlURL), NSWorkspace.shared.open(url) else {
                snapshot.message = "无法打开 Tailscale 登录页，请重新登录"
                return
            }
        }
    }

    private func updateBridgeRoutes(_ routes: [String: BridgeRoute]?, replyID: Int? = nil) {
        for port in Array(bridgeObservations.keys) {
            guard var observation = bridgeObservations[port] else { continue }
            // A status requested before the open cannot describe a reused loopback port.
            if let replyID, replyID <= observation.openedWith { continue }
            let reported = routes?[String(port)]
            let route = reported.flatMap { $0.path == "direct" || $0.path == "derp" ? $0 : nil }
            guard route != observation.route else { continue }
            observation.route = route
            bridgeObservations[port] = observation
            observation.onChange(route?.path, route?.path == "derp" ? route?.relay : nil)
        }
    }

    func startPolling() {
        pollTask?.cancel()
        guard snapshot.enabled else { return }
        pollTask = Task { [weak self] in
            while let self, self.snapshot.enabled, !Task.isCancelled {
                do {
                    let reply = try await self.request("status")
                    guard !Task.isCancelled else { return }
                    self.update(reply)
                } catch {
                    if !Task.isCancelled {
                        self.updateBridgeRoutes(nil)
                        self.lastStatusError = error.localizedDescription
                        self.snapshot.message = self.lastStatusError
                    }
                }
                let interval = self.bridgeObservations.isEmpty ? (self.snapshot.state == "Running" ? 10 : 2) : 1
                do { try await Task.sleep(for: .seconds(interval)) }
                catch { return }
            }
        }
    }

    func login() {
        guard !snapshot.changingAccount else { return }
        guard source == .official || !controlURL.isEmpty else {
            snapshot.message = "请先保存自建 Tailscale 控制服务地址"
            return
        }
        snapshot.enabled = true
        defaults.set(true, forKey: enabledKey)
        browserRequested = true
        snapshot.message = nil
        snapshot.changingAccount = true
        Task {
            defer { snapshot.changingAccount = false }
            do { update(try await request("login")) }
            catch { browserRequested = false; snapshot.message = error.localizedDescription }
            startPolling()
        }
    }

    func disable(logout: Bool) {
        guard snapshot.enabled && !snapshot.changingAccount else { return }
        snapshot.changingAccount = true
        browserRequested = false
        pollTask?.cancel()
        stopTask = Task {
            defer { stopTask = nil; snapshot.changingAccount = false }
            if logout {
                do { _ = try await request("logout") }
                catch { snapshot.message = error.localizedDescription; startPolling(); return }
            }
            snapshot.enabled = false
            defaults.set(false, forKey: enabledKey)
            shutdown()
            snapshot.message = nil
            await processExit?.value
        }
    }

    func setControlURL(_ value: String) {
        controlURL = value
        browserRequested = false
        pollTask?.cancel()
        if value.isEmpty {
            snapshot.enabled = false
            defaults.set(false, forKey: enabledKey)
        }
        shutdown()
        snapshot.message = nil
        startPolling()
    }

    func matches(controlURL: String?) -> Bool { snapshot.enabled && stopTask == nil && self.controlURL == (controlURL ?? "") }

    func lookup(_ host: String) async -> Reply? {
        guard snapshot.enabled && stopTask == nil else { return nil }
        do {
            if process == nil || snapshot.state.isEmpty { update(try await request("status")) }
            let reply = try await request("lookup", host: host)
            return reply.source === process ? reply : nil
        } catch {
            return nil
        }
    }

    private func needsShare(_ desired: Exposure) -> Bool {
        snapshot.enabled && stopTask == nil && process != nil && desired != snapshot.shared && (snapshot.isRunning || snapshot.shared.port != 0)
    }

    @discardableResult
    func synchronizeSharing() -> Task<Void, Never>? {
        let desired = desiredShare
        if planned == desired { return shareTask }
        let previous = shareTask
        let withdrawingWhileStopping = snapshot.shared.port == 0 ? nil : stopTask
        guard previous != nil || needsShare(desired) || processExit != nil || withdrawingWhileStopping != nil else { return nil }
        sharingRevision += 1
        let revision = sharingRevision
        planned = desired
        let task = Task {
            await previous?.value
            await withdrawingWhileStopping?.value
            defer {
                if revision == sharingRevision { planned = nil; shareTask = nil }
            }
            if let child = process, needsShare(desired) {
                do {
                    let reply = try await request("share", port: desired.port, udp: desired.udp)
                    if process === child {
                        updateExposure(reply)
                        updateSharingResult(reply.error, desired: desired)
                    }
                } catch {
                    if process === child {
                        shutdown()
                        snapshot.message = "Tailscale 共享失败：\(error.localizedDescription)"
                    }
                }
            }
            await processExit?.value
        }
        shareTask = task
        return task
    }

    private func updateSharingResult(_ error: String?, desired: Exposure) {
        if let error { snapshot.message = "Tailscale 共享失败：\(error)" }
        else if snapshot.message?.hasPrefix("Tailscale 共享") == true { snapshot.message = nil }
        // Keep the local socket bound until the node can no longer forward to it.
        if snapshot.shared.port != 0 && (snapshot.shared.port != desired.port || snapshot.shared.udp && !desired.udp) { shutdown() }
    }

    func openBridge(host: String, port: UInt16, controlURL: String?,
                    peerRouteChanged: ((String?, String?) -> Void)?) async throws -> TailnetBridgeLease {
        let reply = try await request("open", host: host, port: port, expectedControlURL: controlURL ?? "")
        guard let child = reply.source, process === child else { throw DeskError.invalid("Tailscale 组件已断开") }
        guard let localPort = reply.port, localPort != 0 else { throw DeskError.invalid("Tailscale 没有返回可用端口") }
        if !Task.isCancelled, let peerRouteChanged {
            let startsRoutePolling = bridgeObservations.isEmpty
            bridgeObservations[localPort] = BridgeObservation(openedWith: reply.id, onChange: peerRouteChanged)
            if startsRoutePolling { startPolling() }
        }
        return TailnetBridgeLease(localPort: localPort) { [weak self, weak child] in
            guard let self, let child, self.process === child else { return nil }
            if self.bridgeObservations[localPort]?.openedWith == reply.id {
                self.bridgeObservations.removeValue(forKey: localPort)
            }
            return Task {
                guard self.process === child else { return }
                _ = try? await self.request("close", port: localPort)
            }
        }
    }
}
