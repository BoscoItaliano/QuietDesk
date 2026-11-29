import Combine
import Foundation
import QuietDeskCore

public struct MobilePortMappingRule: Codable, Equatable, Identifiable, Sendable {
    public var id: UUID
    public var title: String
    public var deviceRecordID: UUID
    public var targetHost: String
    public var targetPort: UInt16
    public var localPort: UInt16

    public init(
        id: UUID = UUID(),
        title: String = "",
        deviceRecordID: UUID,
        targetHost: String,
        targetPort: UInt16,
        localPort: UInt16
    ) {
        self.id = id
        self.title = title.trimmingCharacters(in: .whitespacesAndNewlines)
        self.deviceRecordID = deviceRecordID
        self.targetHost = targetHost.trimmingCharacters(in: .whitespacesAndNewlines)
        self.targetPort = targetPort
        self.localPort = localPort
    }

    public var displayTitle: String {
        title.isEmpty ? "\(targetHost):\(targetPort)" : title
    }
}

/// Manages local `127.0.0.1:<port>` TCP port mappings on iOS/iPadOS over Direct LAN,
/// Self-Hosted Relay, or Embedded Tailscale / Headscale routes.
@MainActor
public final class MobilePortMappingManager: ObservableObject {
    private struct Envelope: Codable {
        var rules: [MobilePortMappingRule]
    }

    private final class ActiveEntry {
        let viewer: PortMappingViewer
        var relayBridge: RelayViewerBridge?
        var tailnetBridge: MobileTailnetManager.OpenedBridge?

        init(
            viewer: PortMappingViewer,
            relayBridge: RelayViewerBridge? = nil,
            tailnetBridge: MobileTailnetManager.OpenedBridge? = nil
        ) {
            self.viewer = viewer
            self.relayBridge = relayBridge
            self.tailnetBridge = tailnetBridge
        }
    }

    @Published public private(set) var rules: [MobilePortMappingRule] = []
    @Published public private(set) var states: [UUID: PortMappingState] = [:]

    public let traffic = PortMappingTraffic()
    private let fileURL: URL
    private let deviceStore: MobileDeviceStore
    private let relayStore: MobileRelayStore?
    private let tailnet: MobileTailnetManager?
    private var active: [UUID: ActiveEntry] = [:]

    public init(
        directory: URL? = nil,
        deviceStore: MobileDeviceStore,
        relayStore: MobileRelayStore? = nil,
        tailnet: MobileTailnetManager? = nil
    ) {
        let baseDir = directory ?? FileManager.default.urls(for: .applicationSupportDirectory, in: .userDomainMask)[0]
            .appendingPathComponent("QuietDeskMobile", isDirectory: true)
        try? FileManager.default.createDirectory(at: baseDir, withIntermediateDirectories: true)
        self.fileURL = baseDir.appendingPathComponent("port_mappings.json")
        self.deviceStore = deviceStore
        self.relayStore = relayStore
        self.tailnet = tailnet
        if let raw = try? Data(contentsOf: fileURL),
           let decoded = try? JSONDecoder().decode(Envelope.self, from: raw) {
            self.rules = decoded.rules
        }
    }

    @discardableResult
    public func upsertRule(
        existingID: UUID? = nil,
        title: String = "",
        deviceRecordID: UUID,
        targetHost: String,
        targetPort: UInt16,
        localPort: UInt16
    ) throws -> MobilePortMappingRule {
        let target = try PortMappingTarget(host: targetHost, port: targetPort)
        let rule = MobilePortMappingRule(
            id: existingID ?? UUID(),
            title: title,
            deviceRecordID: deviceRecordID,
            targetHost: target.host,
            targetPort: target.port,
            localPort: localPort
        )
        if let idx = rules.firstIndex(where: { $0.id == rule.id }) {
            stopRule(rule.id)
            rules[idx] = rule
        } else {
            rules.append(rule)
        }
        persist()
        return rule
    }

    public func deleteRule(_ id: UUID) {
        stopRule(id)
        rules.removeAll { $0.id == id }
        states.removeValue(forKey: id)
        persist()
    }

    public func startRule(_ id: UUID) {
        guard active[id] == nil,
              let rule = rules.first(where: { $0.id == id }) else { return }
        guard let record = deviceStore.records().first(where: { $0.id == rule.deviceRecordID }) else {
            states[id] = .failed("未找到关联的远端设备记录")
            return
        }
        guard let code = deviceStore.secrets.loadPairingCode(for: record.id),
              let key = try? PairingKey(code: code) else {
            states[id] = .failed("缺少该设备的配对码，请先在设备列表中填写配对码")
            return
        }

        let target: PortMappingTarget
        do {
            target = try PortMappingTarget(host: rule.targetHost, port: rule.targetPort)
        } catch {
            states[id] = .failed(error.localizedDescription)
            return
        }

        states[id] = .authorizing
        let localDeviceID = deviceStore.localIdentity.id

        Task { @MainActor [weak self] in
            guard let self else { return }
            do {
                var dialHost = record.address
                var dialPort = record.port
                var relayBridge: RelayViewerBridge?
                var tailnetBridge: MobileTailnetManager.OpenedBridge?

                if TailnetAddress.hasPrefix(record.address) {
                    guard let tailnet = self.tailnet else {
                        throw DeskError.invalid("内置 Tailscale 管理器未初始化")
                    }
                    let opened = try await tailnet.openBridge(
                        address: record.address,
                        remotePort: record.port,
                        preferredSource: record.tailnetSource
                    )
                    tailnetBridge = opened
                    dialHost = "127.0.0.1"
                    dialPort = opened.localPort
                } else if let relay = record.relay, (relay.strategy == .relay || record.address.isEmpty) {
                    guard let relayStore = self.relayStore,
                          let accessKey = relayStore.loadAccessKeyData(for: relay.endpoint) else {
                        throw DeskError.invalid("未配置中继节点 \(relay.endpoint.address) 的接入密钥")
                    }
                    let pinned = try relayStore.loadCertificate(for: relay.endpoint)
                    let rb = try RelayViewerBridge(
                        endpoint: relay.endpoint,
                        accessKey: accessKey,
                        deviceID: relay.deviceID,
                        udpEnabled: false,
                        trustedCertificate: pinned,
                        peerAssist: .off
                    )
                    final class OnceBox: @unchecked Sendable {
                        let lock = NSLock()
                        var resumed = false
                        func claim() -> Bool {
                            lock.withLock {
                                guard !resumed else { return false }
                                resumed = true
                                return true
                            }
                        }
                    }
                    let once = OnceBox()
                    let readyPort: UInt16 = try await withCheckedThrowingContinuation { cont in
                        rb.onReady = { port in
                            if once.claim() { cont.resume(returning: port) }
                        }
                        rb.onClose = { err in
                            if once.claim() { cont.resume(throwing: err) }
                        }
                        rb.start()
                    }
                    relayBridge = rb
                    dialHost = "127.0.0.1"
                    dialPort = readyPort
                }

                let viewer = try PortMappingViewer(
                    host: dialHost,
                    port: dialPort,
                    key: key,
                    target: target,
                    localPort: rule.localPort,
                    traffic: self.traffic,
                    deviceID: localDeviceID
                )
                viewer.onState = { [weak self] st in
                    Task { @MainActor [weak self] in
                        guard let self else { return }
                        self.states[id] = st
                        switch st {
                        case .failed, .stopped:
                            if let removed = self.active.removeValue(forKey: id) {
                                removed.relayBridge?.stop()
                                if let tb = removed.tailnetBridge {
                                    self.tailnet?.closeBridge(tb)
                                }
                            }
                        default:
                            break
                        }
                    }
                }
                self.active[id] = ActiveEntry(
                    viewer: viewer,
                    relayBridge: relayBridge,
                    tailnetBridge: tailnetBridge
                )
                viewer.start()
            } catch {
                self.states[id] = .failed(error.localizedDescription)
            }
        }
    }

    public func stopRule(_ id: UUID) {
        guard let entry = active.removeValue(forKey: id) else {
            states[id] = .stopped
            return
        }
        entry.viewer.stop()
        entry.relayBridge?.stop()
        if let tb = entry.tailnetBridge {
            tailnet?.closeBridge(tb)
        }
        states[id] = .stopped
    }

    public func stopAll() {
        for id in Array(active.keys) {
            stopRule(id)
        }
    }

    public func isActive(_ id: UUID) -> Bool {
        active[id] != nil
    }

    private func persist() {
        guard let encoded = try? JSONEncoder().encode(Envelope(rules: rules)) else { return }
        #if os(iOS)
        try? encoded.write(to: fileURL, options: [.atomic, .completeFileProtectionUntilFirstUserAuthentication])
        #else
        try? encoded.write(to: fileURL, options: [.atomic])
        #endif
    }
}
