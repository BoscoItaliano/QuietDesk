import Foundation
import QuietDeskCore
import Security
#if canImport(UIKit)
import UIKit
#endif

/// Pluggable pairing-code secret backend. Production iOS uses the default app Keychain
/// (`kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly`, zero paid Keychain Sharing entitlements);
/// automated checks use `InMemoryMobileSecretStore` so host Keychain is never touched.
public protocol MobileSecretStoring: Sendable {
    func savePairingCode(_ code: String, for recordID: UUID) throws
    func loadPairingCode(for recordID: UUID) -> String?
    func deletePairingCode(for recordID: UUID)
}

public final class KeychainMobileSecretStore: MobileSecretStoring, @unchecked Sendable {
    private let service: String

    public init(service: String = "local.quietdesk.mobile.pairing") {
        self.service = service
    }

    public func savePairingCode(_ code: String, for recordID: UUID) throws {
        let key = try PairingKey(code: code)
        let data = Data(key.code.utf8)
        let account = recordID.uuidString.lowercased()
        let baseQuery: [CFString: Any] = [
            kSecClass: kSecClassGenericPassword,
            kSecAttrService: service,
            kSecAttrAccount: account
        ]
        SecItemDelete(baseQuery as CFDictionary)

        var insert = baseQuery
        insert[kSecValueData] = data
        insert[kSecAttrAccessible] = kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly
        let status = SecItemAdd(insert as CFDictionary, nil)
        guard status == errSecSuccess else {
            throw DeskError.system("无法保存配对码到系统安全存储", status)
        }
    }

    public func loadPairingCode(for recordID: UUID) -> String? {
        let query: [CFString: Any] = [
            kSecClass: kSecClassGenericPassword,
            kSecAttrService: service,
            kSecAttrAccount: recordID.uuidString.lowercased(),
            kSecReturnData: true,
            kSecMatchLimit: kSecMatchLimitOne
        ]
        var item: CFTypeRef?
        guard SecItemCopyMatching(query as CFDictionary, &item) == errSecSuccess,
              let data = item as? Data,
              let text = String(data: data, encoding: .utf8),
              let valid = try? PairingKey(code: text) else {
            return nil
        }
        return valid.code
    }

    public func deletePairingCode(for recordID: UUID) {
        let query: [CFString: Any] = [
            kSecClass: kSecClassGenericPassword,
            kSecAttrService: service,
            kSecAttrAccount: recordID.uuidString.lowercased()
        ]
        SecItemDelete(query as CFDictionary)
    }
}

public final class InMemoryMobileSecretStore: MobileSecretStoring, @unchecked Sendable {
    private let lock = NSLock()
    private var map: [UUID: String] = [:]

    public init() {}

    public func savePairingCode(_ code: String, for recordID: UUID) throws {
        let key = try PairingKey(code: code)
        lock.withLock { map[recordID] = key.code }
    }

    public func loadPairingCode(for recordID: UUID) -> String? {
        lock.withLock { map[recordID] }
    }

    public func deletePairingCode(for recordID: UUID) {
        lock.withLock { _ = map.removeValue(forKey: recordID) }
    }
}

/// Persists non-secret `ConnectionRecord` entries and the viewer's stable `DeviceIdentity`.
public final class MobileDeviceStore: @unchecked Sendable {
    private struct StoredEnvelope: Codable {
        var viewerDeviceID: UUID
        var records: [ConnectionRecord]
        var tcpOnlyRecordIDs: Set<UUID>
    }

    private let fileURL: URL
    public let secrets: MobileSecretStoring
    private let lock = NSLock()
    private var state: StoredEnvelope

    public init(directory: URL? = nil, secrets: MobileSecretStoring = KeychainMobileSecretStore()) {
        let baseDir = directory ?? FileManager.default.urls(for: .applicationSupportDirectory, in: .userDomainMask)[0]
            .appendingPathComponent("QuietDeskMobile", isDirectory: true)
        try? FileManager.default.createDirectory(at: baseDir, withIntermediateDirectories: true)
        self.fileURL = baseDir.appendingPathComponent("devices.json")
        self.secrets = secrets
        if let raw = try? Data(contentsOf: fileURL),
           let decoded = try? JSONDecoder().decode(StoredEnvelope.self, from: raw) {
            self.state = decoded
        } else {
            self.state = StoredEnvelope(viewerDeviceID: UUID(), records: [], tcpOnlyRecordIDs: [])
            persistLocked()
        }
    }

    public var localIdentity: DeviceIdentity {
        let id = lock.withLock { state.viewerDeviceID }
        #if canImport(UIKit)
        let rawName = UIDevice.current.name
        #else
        let rawName = Host.current().localizedName ?? "QuietDesk Mobile"
        #endif
        return DeviceIdentity(id: id, name: rawName)
    }

    public func records() -> [ConnectionRecord] {
        lock.withLock {
            state.records.sorted { $0.lastConnected > $1.lastConnected }
        }
    }

    public func isTCPOnly(_ id: UUID) -> Bool {
        lock.withLock { state.tcpOnlyRecordIDs.contains(id) }
    }

    @discardableResult
    public func upsert(
        id: UUID? = nil,
        address: String,
        port: UInt16,
        name: String,
        code: String,
        tcpOnly: Bool = false,
        videoSettings: StreamSettings? = nil,
        relay: RelayConnectionInfo? = nil,
        deviceID: UUID? = nil,
        wakeOnLAN: WakeOnLANConfiguration? = nil
    ) throws -> ConnectionRecord {
        let normalizedAddress = address.trimmingCharacters(in: .whitespacesAndNewlines)
        let relayOnly = relay?.strategy == .relay
        guard (!normalizedAddress.isEmpty && port > 0) || relayOnly else {
            throw DeskError.invalid("请填写有效的直连地址与端口，或选择通过中继节点连接")
        }
        let effectivePort: UInt16 = port > 0 ? port : 5908
        let key = try PairingKey(code: code)

        let saved: ConnectionRecord = lock.withLock {
            if let existingIndex = state.records.firstIndex(where: { rec in
                if let id, rec.id == id { return true }
                if let deviceID, rec.deviceID == deviceID { return true }
                if let r = relay, rec.relay?.deviceID == r.deviceID { return true }
                return !normalizedAddress.isEmpty
                    && rec.address.caseInsensitiveCompare(normalizedAddress) == .orderedSame
                    && rec.port == effectivePort
            }) {
                var updated = state.records[existingIndex]
                updated.address = normalizedAddress
                updated.port = effectivePort
                if !name.isEmpty { updated.name = name }
                updated.lastConnected = Date()
                if let videoSettings { updated.videoSettings = videoSettings }
                updated.relay = relay
                if let deviceID { updated.deviceID = deviceID }
                if let wakeOnLAN { updated.wakeOnLAN = wakeOnLAN }
                state.records[existingIndex] = updated
                if tcpOnly { state.tcpOnlyRecordIDs.insert(updated.id) }
                else { state.tcpOnlyRecordIDs.remove(updated.id) }
                persistLocked()
                return updated
            } else {
                let fallbackTitle = normalizedAddress.isEmpty
                    ? (relay.map { "中继设备 \($0.deviceID.uuidString.prefix(8))" } ?? "远程桌面")
                    : normalizedAddress
                let record = ConnectionRecord(
                    id: id ?? UUID(),
                    address: normalizedAddress,
                    port: effectivePort,
                    name: name.isEmpty ? fallbackTitle : name,
                    lastConnected: Date(),
                    videoSettings: videoSettings,
                    relay: relay,
                    deviceID: deviceID,
                    wakeOnLAN: wakeOnLAN
                )
                state.records.insert(record, at: 0)
                if tcpOnly { state.tcpOnlyRecordIDs.insert(record.id) }
                persistLocked()
                return record
            }
        }
        try secrets.savePairingCode(key.code, for: saved.id)
        return saved
    }

    public func updateConfirmedHost(
        recordID: UUID,
        remoteName: String,
        remoteDeviceID: UUID?,
        remoteRelayDeviceID: UUID? = nil,
        remoteRelayNodeDigests: [String]? = nil
    ) {
        lock.withLock {
            guard let idx = state.records.firstIndex(where: { $0.id == recordID }) else { return }
            if !remoteName.isEmpty { state.records[idx].name = remoteName }
            if let remoteDeviceID { state.records[idx].deviceID = remoteDeviceID }
            if let remoteRelayDeviceID { state.records[idx].knownRelayDeviceID = remoteRelayDeviceID }
            if let remoteRelayNodeDigests { state.records[idx].hostRelayNodeDigests = remoteRelayNodeDigests }
            state.records[idx].lastConnected = Date()
            persistLocked()
        }
    }

    public func remove(_ id: UUID) {
        lock.withLock {
            state.records.removeAll { $0.id == id }
            state.tcpOnlyRecordIDs.remove(id)
            persistLocked()
        }
        secrets.deletePairingCode(for: id)
    }

    private func persistLocked() {
        guard let encoded = try? JSONEncoder().encode(state) else { return }
        #if os(iOS)
        try? encoded.write(to: fileURL, options: [.atomic, .completeFileProtectionUntilFirstUserAuthentication])
        #else
        try? encoded.write(to: fileURL, options: [.atomic])
        #endif
    }
}
