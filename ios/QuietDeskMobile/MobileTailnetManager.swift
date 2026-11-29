import Combine
import Darwin
import Foundation
import QuietDeskCore
#if os(iOS)
import QuietDeskTailnet
#endif

/// Manages concurrent in-process userspace Official Tailscale and Self-Hosted Headscale nodes
/// (`tailnet/mobile`), lazy-loaded only when enabled so idle sessions incur zero Go runtime overhead.
public final class MobileTailnetManager: ObservableObject, @unchecked Sendable {
    public struct PeerInfo: Codable, Equatable, Identifiable, Sendable {
        public var id: String { ip }
        public let ip: String
        public let hostName: String
        public let online: Bool
        public let path: String?
        public let relay: String?

        public var routeBadge: String {
            guard online else { return "离线" }
            switch path {
            case "direct": return "P2P 直连"
            case "derp": return relay.map { "DERP (\($0))" } ?? "DERP 中继"
            default: return "在线"
            }
        }
    }

    public struct NodeSnapshot: Equatable, Sendable {
        public var enabled: Bool
        public var state: String
        public var ip: String
        public var authURL: String
        public var peerPath: String
        public var peerRelay: String
        public var errorMessage: String?

        public init(
            enabled: Bool = false,
            state: String = "Stopped",
            ip: String = "",
            authURL: String = "",
            peerPath: String = "",
            peerRelay: String = "",
            errorMessage: String? = nil
        ) {
            self.enabled = enabled
            self.state = state
            self.ip = ip
            self.authURL = authURL
            self.peerPath = peerPath
            self.peerRelay = peerRelay
            self.errorMessage = errorMessage
        }

        public var isRunning: Bool {
            enabled && state == "Running" && !ip.isEmpty
        }

        public var statusLabel: String {
            if !enabled { return "未开启" }
            if let err = errorMessage, !err.isEmpty { return err }
            switch state {
            case "Running":
                return ip.isEmpty ? "已连接" : "在线 · \(ip)"
            case "NeedsLogin":
                return "需要网页登录授权"
            case "NeedsMachineAuth":
                return "等待管理员审批设备"
            case "Starting":
                return "正在启动节点…"
            default:
                return "未连接（\(state)）"
            }
        }
    }

    public struct OpenedBridge: Equatable, Sendable {
        public let source: TailnetSource
        public let peerIP: String
        public let remotePort: UInt16
        public let localPort: UInt16
        public let peerPath: String?
        public let peerRelay: String?

        public var routeLabel: String {
            let prefix = source.title
            switch peerPath {
            case "direct": return "\(prefix) · P2P 直连"
            case "derp":
                if let peerRelay, !peerRelay.isEmpty {
                    return "\(prefix) · DERP (\(peerRelay))"
                }
                return "\(prefix) · DERP 中继"
            default:
                return prefix
            }
        }
    }

    private struct PersistedSettings: Codable {
        var officialEnabled: Bool = false
        var customEnabled: Bool = false
        var customControlURL: String = ""
    }

    private final class CAbiLoader: @unchecked Sendable {
        let fnStart: @convention(c) (UnsafePointer<CChar>?) -> UnsafeMutablePointer<CChar>?
        let fnRequest: @convention(c) (UInt64, UnsafePointer<CChar>?) -> UnsafeMutablePointer<CChar>?
        let fnStop: @convention(c) (UInt64) -> Void
        let fnFree: @convention(c) (UnsafeMutablePointer<CChar>?) -> Void
        private let dlHandle: UnsafeMutableRawPointer?

        #if os(iOS)
        init() {
            self.dlHandle = nil
            self.fnStart = qd_tailnet_start
            self.fnRequest = qd_tailnet_request
            self.fnStop = qd_tailnet_stop
            self.fnFree = qd_tailnet_free_string
        }
        #else
        init(dylibPath: String) throws {
            guard let lib = dlopen(dylibPath, RTLD_NOW | RTLD_LOCAL) else {
                let err = dlerror().map { String(cString: $0) } ?? "dlopen failed"
                throw DeskError.invalid("无法加载 libquietdesk_tailnet: \(err)")
            }
            func sym<T>(_ name: String) throws -> T {
                guard let p = dlsym(lib, name) else {
                    throw DeskError.invalid("缺少符号 \(name)")
                }
                return unsafeBitCast(p, to: T.self)
            }
            self.dlHandle = lib
            self.fnStart = try sym("qd_tailnet_start")
            self.fnRequest = try sym("qd_tailnet_request")
            self.fnStop = try sym("qd_tailnet_stop")
            self.fnFree = try sym("qd_tailnet_free_string")
        }
        #endif

        deinit {
            if let dlHandle {
                dlclose(dlHandle)
            }
        }

        private func take(_ ptr: UnsafeMutablePointer<CChar>?) -> String {
            guard let ptr else { return "" }
            defer { fnFree(ptr) }
            return String(cString: ptr)
        }

        func start(_ config: [String: Any]) throws -> [String: Any] {
            let data = try JSONSerialization.data(withJSONObject: config)
            let str = String(decoding: data, as: UTF8.self)
            let out = str.withCString { cstr in take(fnStart(cstr)) }
            guard let parsed = try JSONSerialization.jsonObject(with: Data(out.utf8)) as? [String: Any] else {
                throw DeskError.invalid("Tailscale 启动返回格式无效")
            }
            return parsed
        }

        func request(handle: UInt64, payload: [String: Any]) throws -> [String: Any] {
            let data = try JSONSerialization.data(withJSONObject: payload)
            let str = String(decoding: data, as: UTF8.self)
            let out = str.withCString { cstr in take(fnRequest(handle, cstr)) }
            guard let parsed = try JSONSerialization.jsonObject(with: Data(out.utf8)) as? [String: Any] else {
                throw DeskError.invalid("Tailscale 请求返回格式无效")
            }
            return parsed
        }

        func stop(handle: UInt64) {
            fnStop(handle)
        }
    }

    @Published public private(set) var officialSnapshot = NodeSnapshot()
    @Published public private(set) var customSnapshot = NodeSnapshot()
    @Published public private(set) var officialPeers: [PeerInfo] = []
    @Published public private(set) var customPeers: [PeerInfo] = []
    @Published public private(set) var customControlURL: String = ""

    private let baseDirectory: URL
    private let settingsURL: URL
    private let hostname: String
    private let allowTestEnv: Bool
    private let lock = NSLock()
    private var cAbi: CAbiLoader?
    private var officialHandle: UInt64 = 0
    private var customHandle: UInt64 = 0
    private var requestCounter: Int = 1
    private var settings: PersistedSettings
    private let workerQueue = DispatchQueue(label: "quietdesk.mobile.tailnet", qos: .userInitiated)

    public init(
        directory: URL? = nil,
        hostname: String = "quietdesk-mobile",
        dylibPath: String? = nil,
        allowTestEnv: Bool = false
    ) {
        let dir = directory ?? FileManager.default.urls(for: .applicationSupportDirectory, in: .userDomainMask)[0]
            .appendingPathComponent("QuietDeskMobile", isDirectory: true)
        try? FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
        self.baseDirectory = dir
        self.settingsURL = dir.appendingPathComponent("tailnet_settings.json")
        self.hostname = hostname
        self.allowTestEnv = allowTestEnv
        if let raw = try? Data(contentsOf: settingsURL),
           let decoded = try? JSONDecoder().decode(PersistedSettings.self, from: raw) {
            self.settings = decoded
        } else {
            self.settings = PersistedSettings()
        }
        self.customControlURL = self.settings.customControlURL
        self.officialSnapshot.enabled = self.settings.officialEnabled
        self.customSnapshot.enabled = self.settings.customEnabled

        #if os(iOS)
        self.cAbi = CAbiLoader()
        #else
        if let dylibPath {
            self.cAbi = try? CAbiLoader(dylibPath: dylibPath)
        }
        #endif

        if self.settings.officialEnabled {
            setNodeEnabled(.official, enabled: true)
        }
        if self.settings.customEnabled && !self.settings.customControlURL.isEmpty {
            setNodeEnabled(.custom, enabled: true, controlURL: self.settings.customControlURL)
        }
    }

    deinit {
        stopAll()
    }

    public func stopAll() {
        let (off, cus, loader) = lock.withLock { () -> (UInt64, UInt64, CAbiLoader?) in
            let o = officialHandle; let c = customHandle
            officialHandle = 0; customHandle = 0
            return (o, c, cAbi)
        }
        if off != 0 { loader?.stop(handle: off) }
        if cus != 0 { loader?.stop(handle: cus) }
    }

    public var isAnyNodeRunning: Bool {
        officialSnapshot.isRunning || customSnapshot.isRunning
    }

    public func setNodeEnabled(_ source: TailnetSource, enabled: Bool, controlURL: String? = nil) {
        workerQueue.async { [weak self] in
            guard let self else { return }
            self.configureNodeSync(source: source, enabled: enabled, controlURL: controlURL)
        }
    }

    public func startInteractiveLogin(_ source: TailnetSource, controlURL: String? = nil, completion: (@Sendable (Result<String?, Error>) -> Void)? = nil) {
        workerQueue.async { [weak self] in
            guard let self else { return }
            do {
                self.configureNodeSync(source: source, enabled: true, controlURL: controlURL)
                let handle = try self.ensureHandleSync(for: source)
                let res = try self.sendNodeRequestSync(handle: handle, op: "login")
                self.applyStatusResponse(source: source, enabled: true, response: res)
                if let err = res["error"] as? String, !err.isEmpty {
                    completion?(.failure(DeskError.invalid(err)))
                } else {
                    let url = (res["authURL"] as? String).flatMap { $0.isEmpty ? nil : $0 }
                    completion?(.success(url))
                }
            } catch {
                completion?(.failure(error))
            }
        }
    }

    public func logout(_ source: TailnetSource) {
        workerQueue.async { [weak self] in
            guard let self else { return }
            guard let handle = self.currentHandle(for: source) else { return }
            if let res = try? self.sendNodeRequestSync(handle: handle, op: "logout") {
                self.applyStatusResponse(source: source, enabled: true, response: res)
            }
        }
    }

    public func refreshStatusAndPeers(_ source: TailnetSource? = nil) {
        workerQueue.async { [weak self] in
            guard let self else { return }
            let sources: [TailnetSource] = source.map { [$0] } ?? [.official, .custom]
            for s in sources {
                guard let handle = self.currentHandle(for: s) else { continue }
                if let statusRes = try? self.sendNodeRequestSync(handle: handle, op: "status") {
                    self.applyStatusResponse(source: s, enabled: true, response: statusRes)
                }
                if let peersRes = try? self.sendNodeRequestSync(handle: handle, op: "peers") {
                    self.applyPeersResponse(source: s, response: peersRes)
                }
            }
        }
    }

    /// Synchronously shares a local loopback TCP (+ optional UDP) port on the specified node (primarily for tests / host mode).
    public func shareLocalPort(source: TailnetSource, port: UInt16, udp: Bool) throws {
        let handle = try ensureHandleSync(for: source)
        let res = try sendNodeRequestSync(handle: handle, op: "share", port: port, udp: udp)
        if let err = res["error"] as? String, !err.isEmpty {
            throw DeskError.invalid(err)
        }
    }

    /// Resolves `tailscale:100.x.y.z` or `headscale:100.x.y.z`, automatically selecting and falling back across
    /// active Official Tailscale and Self-Hosted Headscale nodes, and opens a local `127.0.0.1` TCP+UDP bridge.
    public func openBridge(
        address: String,
        remotePort: UInt16,
        preferredSource: TailnetSource? = nil
    ) async throws -> OpenedBridge {
        guard let parsed = try TailnetAddress.parsed(address) else {
            throw DeskError.invalid("不是有效的 Tailscale / Headscale 地址")
        }
        let targetIP = parsed.host
        let explicit = parsed.explicitSource ?? preferredSource

        return try await withCheckedThrowingContinuation { continuation in
            workerQueue.async { [weak self] in
                guard let self else {
                    continuation.resume(throwing: DeskError.invalid("Tailscale 管理器已释放"))
                    return
                }
                do {
                    let opened = try self.openBridgeSync(
                        targetIP: targetIP,
                        remotePort: remotePort,
                        explicitSource: explicit
                    )
                    continuation.resume(returning: opened)
                } catch {
                    continuation.resume(throwing: error)
                }
            }
        }
    }

    public func closeBridge(_ bridge: OpenedBridge) {
        workerQueue.async { [weak self] in
            guard let self, let handle = self.currentHandle(for: bridge.source) else { return }
            _ = try? self.sendNodeRequestSync(handle: handle, op: "close", port: bridge.localPort)
        }
    }

    // MARK: - Internal Worker Operations

    private func currentHandle(for source: TailnetSource) -> UInt64? {
        lock.withLock {
            let h = source == .official ? officialHandle : customHandle
            return h == 0 ? nil : h
        }
    }

    private func configureNodeSync(source: TailnetSource, enabled: Bool, controlURL: String?) {
        var normalizedURL = ""
        lock.withLock {
            switch source {
            case .official:
                settings.officialEnabled = enabled
            case .custom:
                if let controlURL {
                    settings.customControlURL = controlURL.trimmingCharacters(in: .whitespacesAndNewlines)
                }
                settings.customEnabled = enabled
                normalizedURL = settings.customControlURL
            }
            persistSettingsLocked()
        }

        if !enabled {
            let oldHandle = lock.withLock { () -> UInt64 in
                if source == .official {
                    let h = officialHandle; officialHandle = 0; return h
                } else {
                    let h = customHandle; customHandle = 0; return h
                }
            }
            if oldHandle != 0 {
                cAbi?.stop(handle: oldHandle)
            }
            DispatchQueue.main.async { [weak self] in
                guard let self else { return }
                if source == .official {
                    self.officialSnapshot = NodeSnapshot(enabled: false)
                    self.officialPeers = []
                } else {
                    if controlURL != nil { self.customControlURL = normalizedURL }
                    self.customSnapshot = NodeSnapshot(enabled: false)
                    self.customPeers = []
                }
            }
            return
        }

        do {
            if source == .custom, controlURL != nil {
                // Restart custom handle if control URL was updated.
                let old = lock.withLock { () -> UInt64 in
                    let h = customHandle; customHandle = 0; return h
                }
                if old != 0 { cAbi?.stop(handle: old) }
            }
            let handle = try ensureHandleSync(for: source)
            let statusRes = try sendNodeRequestSync(handle: handle, op: "status")
            applyStatusResponse(source: source, enabled: true, response: statusRes)
            if let peersRes = try? sendNodeRequestSync(handle: handle, op: "peers") {
                applyPeersResponse(source: source, response: peersRes)
            }
        } catch {
            DispatchQueue.main.async { [weak self] in
                guard let self else { return }
                let snap = NodeSnapshot(enabled: true, state: "Error", errorMessage: error.localizedDescription)
                if source == .official {
                    self.officialSnapshot = snap
                } else {
                    self.customSnapshot = snap
                }
            }
        }
    }

    private func ensureHandleSync(for source: TailnetSource) throws -> UInt64 {
        if let existing = currentHandle(for: source) {
            return existing
        }
        guard let loader = cAbi else {
            throw DeskError.invalid("内置 Tailscale 组件未加载")
        }
        let stateSubdir = baseDirectory.appendingPathComponent("tailnet-state", isDirectory: true)
        let ctrlURL = lock.withLock { source == .custom ? settings.customControlURL : "" }
        if source == .custom && ctrlURL.isEmpty {
            throw DeskError.invalid("请先配置自建 Headscale 控制服务器 HTTPS 地址")
        }
        var cfg: [String: Any] = [
            "stateDir": stateSubdir.path,
            "controlURL": ctrlURL,
            "hostname": source == .official ? hostname : "\(hostname)-hs"
        ]
        if allowTestEnv {
            cfg["allowTestEnv"] = true
        }
        let started = try loader.start(cfg)
        guard started["ok"] as? Bool == true,
              let num = started["handle"] as? NSNumber,
              num.uint64Value > 0 else {
            let err = (started["error"] as? String) ?? "启动内置 Tailscale 节点失败"
            throw DeskError.invalid(err)
        }
        let h = num.uint64Value
        let canonicalControl = (started["controlURL"] as? String) ?? ctrlURL
        lock.withLock {
            if source == .official {
                officialHandle = h
                settings.officialEnabled = true
            } else {
                customHandle = h
                settings.customEnabled = true
                settings.customControlURL = canonicalControl
            }
            persistSettingsLocked()
        }
        if source == .custom {
            DispatchQueue.main.async { [weak self] in
                self?.customControlURL = canonicalControl
            }
        }
        return h
    }

    private func sendNodeRequestSync(
        handle: UInt64,
        op: String,
        host: String = "",
        port: UInt16 = 0,
        udp: Bool = false
    ) throws -> [String: Any] {
        guard let loader = cAbi else {
            throw DeskError.invalid("内置 Tailscale 组件未加载")
        }
        let reqID = lock.withLock { () -> Int in
            let current = requestCounter
            requestCounter += 1
            return current
        }
        return try loader.request(handle: handle, payload: [
            "id": reqID,
            "op": op,
            "host": host,
            "port": Int(port),
            "udp": udp
        ])
    }

    private func openBridgeSync(
        targetIP: String,
        remotePort: UInt16,
        explicitSource: TailnetSource?
    ) throws -> OpenedBridge {
        let offHandle = currentHandle(for: .official)
        let cusHandle = currentHandle(for: .custom)
        guard offHandle != nil || cusHandle != nil else {
            throw DeskError.invalid("内置 Tailscale / Headscale 尚未启用，请先在网络设置中开启并登录")
        }

        struct CandidateLookup {
            let handle: UInt64
            let online: Bool
            let path: String?
            let relay: String?
        }

        func query(_ h: UInt64?) -> CandidateLookup? {
            guard let h,
                  let res = try? sendNodeRequestSync(handle: h, op: "lookup", host: targetIP) else {
                return nil
            }
            guard res["peerFound"] as? Bool == true else { return nil }
            return CandidateLookup(
                handle: h,
                online: (res["peerOnline"] as? Bool) ?? false,
                path: res["peerPath"] as? String,
                relay: res["peerRelay"] as? String
            )
        }

        let offFound = query(offHandle)
        let cusFound = query(cusHandle)

        var ordered: [(TailnetSource, UInt64, String?, String?)] = []
        switch (offFound, cusFound) {
        case (let .some(o), let .some(c)):
            let primary: TailnetSource
            if let explicitSource {
                primary = explicitSource
            } else if c.online && !o.online {
                primary = .custom
            } else {
                primary = .official
            }
            if primary == .official {
                ordered = [(.official, o.handle, o.path, o.relay), (.custom, c.handle, c.path, c.relay)]
            } else {
                ordered = [(.custom, c.handle, c.path, c.relay), (.official, o.handle, o.path, o.relay)]
            }
        case (let .some(o), .none):
            ordered = [(.official, o.handle, o.path, o.relay)]
        case (.none, let .some(c)):
            ordered = [(.custom, c.handle, c.path, c.relay)]
        case (.none, .none):
            // Fall back to trying active handles in preferred order so clear error messages surface.
            if explicitSource == .custom {
                if let cusHandle { ordered.append((.custom, cusHandle, nil, nil)) }
                if let offHandle { ordered.append((.official, offHandle, nil, nil)) }
            } else {
                if let offHandle { ordered.append((.official, offHandle, nil, nil)) }
                if let cusHandle { ordered.append((.custom, cusHandle, nil, nil)) }
            }
        }

        var lastError = "当前 Tailscale / Headscale 网络中未找到目标设备 \(targetIP)"
        for (source, handle, peerPath, peerRelay) in ordered {
            let res = try sendNodeRequestSync(handle: handle, op: "open", host: targetIP, port: remotePort)
            if let portNum = res["port"] as? NSNumber, portNum.uint16Value > 0,
               (res["error"] as? String ?? "").isEmpty {
                return OpenedBridge(
                    source: source,
                    peerIP: targetIP,
                    remotePort: remotePort,
                    localPort: portNum.uint16Value,
                    peerPath: peerPath,
                    peerRelay: peerRelay
                )
            }
            if let err = res["error"] as? String, !err.isEmpty {
                lastError = err
            }
        }
        throw DeskError.invalid(lastError)
    }

    private func applyStatusResponse(source: TailnetSource, enabled: Bool, response: [String: Any]) {
        let state = (response["state"] as? String) ?? "Stopped"
        let ip = (response["ip"] as? String) ?? ""
        let authURL = (response["authURL"] as? String) ?? ""
        let peerPath = (response["peerPath"] as? String) ?? ""
        let peerRelay = (response["peerRelay"] as? String) ?? ""
        let err = (response["error"] as? String).flatMap { $0.isEmpty ? nil : $0 }
        let snap = NodeSnapshot(
            enabled: enabled,
            state: state,
            ip: ip,
            authURL: authURL,
            peerPath: peerPath,
            peerRelay: peerRelay,
            errorMessage: err
        )
        DispatchQueue.main.async { [weak self] in
            guard let self else { return }
            if source == .official {
                self.officialSnapshot = snap
            } else {
                self.customSnapshot = snap
            }
        }
    }

    private func applyPeersResponse(source: TailnetSource, response: [String: Any]) {
        let rawPeers = (response["peers"] as? [[String: Any]]) ?? []
        let parsed: [PeerInfo] = rawPeers.compactMap { item in
            guard let ip = item["ip"] as? String, !ip.isEmpty else { return nil }
            let name = (item["hostName"] as? String) ?? ip
            let online = (item["online"] as? Bool) ?? false
            let path = item["path"] as? String
            let relay = item["relay"] as? String
            return PeerInfo(ip: ip, hostName: name, online: online, path: path, relay: relay)
        }
        DispatchQueue.main.async { [weak self] in
            guard let self else { return }
            if source == .official {
                self.officialPeers = parsed
            } else {
                self.customPeers = parsed
            }
        }
    }

    private func persistSettingsLocked() {
        guard let data = try? JSONEncoder().encode(settings) else { return }
        #if os(iOS)
        try? data.write(to: settingsURL, options: [.atomic, .completeFileProtectionUntilFirstUserAuthentication])
        #else
        try? data.write(to: settingsURL, options: [.atomic])
        #endif
    }
}
