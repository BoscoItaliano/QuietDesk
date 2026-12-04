import Foundation
import QuietDeskCore
import Security
#if canImport(UIKit)
import UIKit
#endif

struct MobileAccountMembership: Codable, Equatable, Sendable {
    let server: String
    let accountID: UUID
    let installationID: UUID

    init?(_ snapshot: AccountStateSnapshot?) {
        guard let snapshot, snapshot.phase == .loggedIn, let accountID = snapshot.account?.id else { return nil }
        server = snapshot.server.url
        self.accountID = accountID
        installationID = snapshot.device.uuid
    }
}

public struct MobileIDApproval: Sendable {
    let membership: MobileAccountMembership
    let target: AccountDeviceIdentity
    let credential: ApprovedConnectionCredential
}

/// Pluggable pairing-code secret backend. Production iOS uses the default app Keychain
/// (`kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly`, zero paid Keychain Sharing entitlements);
/// automated checks use `InMemoryMobileSecretStore` so host Keychain is never touched.
public protocol MobileSecretStoring: Sendable {
    func savePairingCode(_ code: String, for recordID: UUID) throws
    func loadPairingCode(for recordID: UUID) -> String?
    func deletePairingCode(for recordID: UUID)
    func saveApprovedConnection(_ credential: ApprovedConnectionCredential, for recordID: UUID) throws
    func loadApprovedConnection(for recordID: UUID) -> ApprovedConnectionCredential?
    func deleteApprovedConnection(for recordID: UUID)
    func saveIDApproval(_ approval: MobileIDApproval, for recordID: UUID) throws
    func loadIDApproval(for recordID: UUID) -> MobileIDApproval?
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
        let update = [kSecValueData: data] as CFDictionary
        var status = SecItemUpdate(baseQuery as CFDictionary, update)
        if status == errSecItemNotFound {
            var insert = baseQuery
            insert[kSecValueData] = data
            insert[kSecAttrAccessible] = kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly
            status = SecItemAdd(insert as CFDictionary, nil)
            if status == errSecDuplicateItem { status = SecItemUpdate(baseQuery as CFDictionary, update) }
        }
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

    private struct IDBinding: Codable {
        let membership: MobileAccountMembership
        let target: AccountDeviceIdentity
    }

    private struct StoredApproval: Codable {
        let id: UUID
        let code: String
        var binding: IDBinding?
    }

    private func approvalQuery(_ recordID: UUID) -> [CFString: Any] {
        [
            kSecClass: kSecClassGenericPassword,
            kSecAttrService: "\(service).approved-connections",
            kSecAttrAccount: recordID.uuidString.lowercased()
        ]
    }

    public func saveApprovedConnection(_ credential: ApprovedConnectionCredential, for recordID: UUID) throws {
        try saveApproval(StoredApproval(id: credential.id, code: credential.key.code), for: recordID)
    }

    public func saveIDApproval(_ approval: MobileIDApproval, for recordID: UUID) throws {
        try saveApproval(StoredApproval(id: approval.credential.id, code: approval.credential.key.code,
                                        binding: IDBinding(membership: approval.membership, target: approval.target)), for: recordID)
    }

    private func saveApproval(_ approval: StoredApproval, for recordID: UUID) throws {
        let data = try JSONEncoder().encode(approval)
        let query = approvalQuery(recordID)
        var status = SecItemUpdate(query as CFDictionary, [kSecValueData: data] as CFDictionary)
        if status == errSecItemNotFound {
            var insert = query
            insert[kSecValueData] = data
            insert[kSecAttrAccessible] = kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly
            status = SecItemAdd(insert as CFDictionary, nil)
        }
        guard status == errSecSuccess else {
            throw DeskError.system("无法保存已获准设备的凭据", status)
        }
    }

    public func loadApprovedConnection(for recordID: UUID) -> ApprovedConnectionCredential? {
        guard let stored = loadApproval(for: recordID), stored.binding == nil,
              let key = try? PairingKey(code: stored.code) else { return nil }
        return ApprovedConnectionCredential(id: stored.id, key: key)
    }

    public func loadIDApproval(for recordID: UUID) -> MobileIDApproval? {
        guard let stored = loadApproval(for: recordID), let binding = stored.binding,
              let key = try? PairingKey(code: stored.code) else { return nil }
        return MobileIDApproval(membership: binding.membership, target: binding.target,
                                credential: .init(id: stored.id, key: key))
    }

    private func loadApproval(for recordID: UUID) -> StoredApproval? {
        var query = approvalQuery(recordID)
        query[kSecReturnData] = true
        query[kSecMatchLimit] = kSecMatchLimitOne
        var item: CFTypeRef?
        guard SecItemCopyMatching(query as CFDictionary, &item) == errSecSuccess,
              let data = item as? Data else { return nil }
        return try? JSONDecoder().decode(StoredApproval.self, from: data)
    }

    public func deleteApprovedConnection(for recordID: UUID) {
        SecItemDelete(approvalQuery(recordID) as CFDictionary)
    }
}

public final class InMemoryMobileSecretStore: MobileSecretStoring, @unchecked Sendable {
    private let lock = NSLock()
    private var map: [UUID: String] = [:]
    private var approvals: [UUID: ApprovedConnectionCredential] = [:]
    private var idApprovals: [UUID: MobileIDApproval] = [:]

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

    public func saveApprovedConnection(_ credential: ApprovedConnectionCredential, for recordID: UUID) throws {
        lock.withLock {
            idApprovals.removeValue(forKey: recordID)
            approvals[recordID] = credential
        }
    }

    public func loadApprovedConnection(for recordID: UUID) -> ApprovedConnectionCredential? {
        lock.withLock { approvals[recordID] }
    }

    public func deleteApprovedConnection(for recordID: UUID) {
        lock.withLock {
            approvals.removeValue(forKey: recordID)
            idApprovals.removeValue(forKey: recordID)
        }
    }

    public func saveIDApproval(_ approval: MobileIDApproval, for recordID: UUID) throws {
        lock.withLock {
            approvals.removeValue(forKey: recordID)
            idApprovals[recordID] = approval
        }
    }

    public func loadIDApproval(for recordID: UUID) -> MobileIDApproval? {
        lock.withLock { idApprovals[recordID] }
    }
}

enum MobileAccountStorageKey {
    static func loadOrCreate() throws -> Data {
        let query: [CFString: Any] = [
            kSecClass: kSecClassGenericPassword,
            kSecAttrService: "local.quietdesk.mobile.account",
            kSecAttrAccount: "kernel.storage"
        ]
        var fetch = query
        fetch[kSecReturnData] = true
        fetch[kSecMatchLimit] = kSecMatchLimitOne
        var value: CFTypeRef?
        let status = SecItemCopyMatching(fetch as CFDictionary, &value)
        if status == errSecSuccess, let data = value as? Data, data.count == 32 {
            return data
        }
        if status == errSecInteractionNotAllowed || status == errSecNotAvailable {
            throw DeskError.system("请先解锁设备以读取账号存储密钥", status)
        }
        var key = Data(count: 32)
        let random = key.withUnsafeMutableBytes { SecRandomCopyBytes(kSecRandomDefault, $0.count, $0.baseAddress!) }
        guard random == errSecSuccess else {
            throw DeskError.system("无法生成账号存储密钥", random)
        }
        var saved = SecItemUpdate(query as CFDictionary, [kSecValueData: key] as CFDictionary)
        if saved == errSecItemNotFound {
            var entry = query
            entry[kSecValueData] = key
            entry[kSecAttrAccessible] = kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly
            saved = SecItemAdd(entry as CFDictionary, nil)
        }
        guard saved == errSecSuccess else {
            throw DeskError.system("无法保存账号存储密钥", saved)
        }
        return key
    }
}

/// Persists non-secret `ConnectionRecord` entries and the viewer's stable `DeviceIdentity`.
public final class MobileDeviceStore: @unchecked Sendable {
    private struct StoredEnvelope: Codable {
        var viewerDeviceID: UUID
        var records: [ConnectionRecord]
        var tcpOnlyRecordIDs: Set<UUID>
        var approvalRecordIDs: Set<UUID>?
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

    public func usesConnectionApproval(_ id: UUID) -> Bool {
        lock.withLock { state.approvalRecordIDs?.contains(id) == true }
    }

    public func saveApprovedConnection(_ credential: ApprovedConnectionCredential, for recordID: UUID) throws {
        try lock.withLock {
            guard state.approvalRecordIDs?.contains(recordID) == true else {
                throw DeskError.invalid("连接记录已更改，请重新发起连接")
            }
            try secrets.saveApprovedConnection(credential, for: recordID)
        }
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
        wakeOnLAN: WakeOnLANConfiguration? = nil,
        resetApproval: Bool = false,
        accountRelayID: String? = nil
    ) throws -> ConnectionRecord {
        let trimmedAddress = address.trimmingCharacters(in: .whitespacesAndNewlines)
        let accountAddress = try AccountAddress.parsed(trimmedAddress)
        let normalizedAddress = accountAddress?.canonicalAddress ?? trimmedAddress
        let relayOnly = relay?.strategy == .relay
        guard (!normalizedAddress.isEmpty && port > 0) || relayOnly else {
            throw DeskError.invalid("请填写有效的直连地址与端口，或选择通过中继节点连接")
        }
        let effectivePort: UInt16 = accountAddress != nil ? 5908 : (port > 0 ? port : 5908)
        let normalizedCode = code.trimmingCharacters(in: .whitespacesAndNewlines)
        let key = accountAddress != nil || normalizedCode.isEmpty ? nil : try PairingKey(code: normalizedCode)

        return try lock.withLock {
            let existingIndex = state.records.firstIndex { rec in
                if let id { return rec.id == id }
                if accountAddress == nil, let deviceID, rec.deviceID == deviceID { return true }
                if let r = relay, rec.relay?.deviceID == r.deviceID { return true }
                return !normalizedAddress.isEmpty
                    && rec.address.caseInsensitiveCompare(normalizedAddress) == .orderedSame
                    && rec.port == effectivePort
            }
            let recordID = existingIndex.map { state.records[$0].id } ?? id ?? UUID()
            if accountAddress != nil {
                state.approvalRecordIDs?.remove(recordID)
            } else if let key {
                try secrets.savePairingCode(key.code, for: recordID)
                secrets.deleteApprovedConnection(for: recordID)
                state.approvalRecordIDs?.remove(recordID)
            } else {
                secrets.deletePairingCode(for: recordID)
                let destinationChanged = existingIndex.map { index in
                    let current = state.records[index]
                    return current.address.caseInsensitiveCompare(normalizedAddress) != .orderedSame
                        || current.port != effectivePort
                        || current.relay?.endpoint != relay?.endpoint
                        || current.relay?.deviceID != relay?.deviceID
                } ?? false
                if resetApproval || destinationChanged {
                    secrets.deleteApprovedConnection(for: recordID)
                }
                if state.approvalRecordIDs == nil { state.approvalRecordIDs = [] }
                state.approvalRecordIDs?.insert(recordID)
            }
            if let existingIndex {
                var updated = state.records[existingIndex]
                updated.address = normalizedAddress
                updated.port = effectivePort
                if !name.isEmpty { updated.name = name }
                updated.lastConnected = Date()
                if let videoSettings { updated.videoSettings = videoSettings }
                let existingScope = relay != nil && updated.relay?.endpoint == relay?.endpoint ? updated.accountRelayID : nil
                updated.relay = relay
                updated.accountRelayID = existingScope ?? accountRelayID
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
                    id: recordID,
                    address: normalizedAddress,
                    port: effectivePort,
                    name: name.isEmpty ? fallbackTitle : name,
                    lastConnected: Date(),
                    videoSettings: videoSettings,
                    relay: relay,
                    deviceID: deviceID,
                    wakeOnLAN: wakeOnLAN,
                    accountRelayID: accountRelayID
                )
                state.records.insert(record, at: 0)
                if tcpOnly { state.tcpOnlyRecordIDs.insert(record.id) }
                persistLocked()
                return record
            }
        }
    }

    public func updateDiscoveredEndpoint(recordID: UUID, deviceID: UUID, address: String, port: UInt16) -> ConnectionRecord? {
        lock.withLock {
            guard !address.isEmpty, port > 0,
                  let index = state.records.firstIndex(where: { $0.id == recordID && $0.deviceID == deviceID }) else { return nil }
            state.records[index].address = address
            state.records[index].port = port
            persistLocked()
            return state.records[index]
        }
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
            state.approvalRecordIDs?.remove(id)
            persistLocked()
        }
        secrets.deletePairingCode(for: id)
        secrets.deleteApprovedConnection(for: id)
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
