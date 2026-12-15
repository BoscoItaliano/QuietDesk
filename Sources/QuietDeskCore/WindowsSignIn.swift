import Foundation

/// A short-lived listing for a personal computer. Desktop sharing can be offline.
public struct WindowsSignInTarget: Equatable, Sendable {
    public let device: UUID
    public let nid: Int
    private let member: UUID
    private let server: String
    private let viewer: UUID
    private let epoch: UInt64?
    private let machine: UUID
    private let version: Int64

    public init?(_ snapshot: AccountStateSnapshot?, device: UUID, now: Date = Date()) {
        guard let state = snapshot, state.phase == .loggedIn, let account = state.account, state.server.reachable,
              state.server.features.managedMachines == true, !state.server.url.isEmpty,
              device != state.device.uuid, !Self.isZero(device),
              let peer = state.devices.first(where: { $0.uuid == device }), !peer.isSelf, peer.nid > 0,
              peer.nid != state.device.nid, peer.platform.lowercased() == "windows",
              let entry = peer.managedMachine, !Self.isZero(entry.id), entry.windowsSignIn == true,
              let version = entry.version, version > 0, entry.onlineRole == "agent",
              let expiry = entry.onlineUntil, Self.live(expiry, now),
              !state.devices.contains(where: { other in
                  other.uuid != device && (other.nid == peer.nid || other.managedMachine?.id == entry.id)
              }), state.devices.lazy.filter({ $0.uuid == device }).count == 1 else { return nil }
        self.device = device
        self.nid = peer.nid
        self.member = account.id
        self.server = state.server.url
        self.viewer = state.device.uuid
        self.epoch = state.directoryEpoch
        self.machine = entry.id
        self.version = version
    }

    private static func isZero(_ uuid: UUID) -> Bool {
        uuid.uuidString == "00000000-0000-0000-0000-000000000000"
    }

    static func live(_ until: Int64, _ now: Date) -> Bool {
        let remaining = Double(until) - floor(now.timeIntervalSince1970)
        return remaining > 0 && remaining <= 90
    }

    private struct Request: Encodable {
        let action = "windowsSignIn"
        let id: String
        let version: Int64
        let deviceUUID: String
    }

    private struct Reply: Decodable {
        let id: UUID
        let version: Int64
        let deviceUUID: UUID
        let state: String
        let onlineRole: String
        let onlineUntil: Int64
        let windowsSignIn: Bool
        let windowsSignInAddress: String
    }

    /// Resolve again after confirmation. Both the original and fresh leases must
    /// cover the handoff and refer to the same destination on the same machine.
    public func resolve(using bridge: any AccountKernelBridge, confirming previous: WindowsSignInAddress? = nil) async throws -> WindowsSignInAddress {
        try Task.checkCancellation()
        let request = Request(id: machine.uuidString.lowercased(), version: version, deviceUUID: device.uuidString.lowercased())
        let result: Reply = try await bridge.call("account.machines.manage", params: request)
        try Task.checkCancellation()
        let now = Date()
        guard result.id == machine, result.deviceUUID == device, result.version == version, result.state == "bound",
              result.onlineRole == "agent", result.windowsSignIn, Self.live(result.onlineUntil, now),
              let address = WindowsSignInAddress(result.windowsSignInAddress, until: result.onlineUntil),
              previous.map({ $0.isCurrent(at: now) && $0.authority == address.authority }) ?? true else {
            throw DeskError.invalid("登录地址已改变或过期，请重新核对。")
        }
        return address
    }
}

public struct WindowsSignInAddress: Equatable, Sendable {
    public let host: String
    public let port: UInt16
    public var authority: String { "\(host):\(port)" }
    private let until: Int64

    public func isCurrent(at now: Date = Date()) -> Bool {
        WindowsSignInTarget.live(until, now)
    }

    init?(_ value: String, until: Int64) {
        guard value.utf8.count <= 21 else { return nil }
        let parts = value.split(separator: ":", omittingEmptySubsequences: false)
        guard parts.count == 2, let port = UInt16(parts[1]), port > 0 else { return nil }
        let fields = parts[0].split(separator: ".", omittingEmptySubsequences: false)
        let octets = fields.compactMap { UInt8($0) }
        guard fields.count == 4, octets.count == 4,
              octets[0] == 10 || (octets[0] == 172 && (16...31).contains(octets[1])) ||
              (octets[0] == 192 && octets[1] == 168) || (octets[0] == 100 && (64...127).contains(octets[1]))
        else { return nil }
        self.host = octets.map(String.init).joined(separator: ".")
        self.port = port
        self.until = until
        guard authority == value else { return nil }
    }
}
