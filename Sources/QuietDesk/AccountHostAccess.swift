import Foundation
import Network
import QuietDeskCore

@MainActor
final class AccountHostAccess {
    struct Exchange {
        fileprivate let accountGeneration: UUID
        fileprivate let observedChange: UInt64
    }

    struct Change {
        let invalidatesEveryone: Bool
        let removedDevices: Set<UUID>
    }

    let credentials = AccountCredentialTable()
    private var allowedAccount: UUID?
    private var generation = UUID()
    private var change: UInt64 = 0
    private var previousRevocations: Set<UUID> = []
    private var previousDevices: Set<UUID> = []
    private var invalidatedAt: [UUID: UInt64] = [:]

    func beginExchange() -> Exchange {
        Exchange(accountGeneration: generation, observedChange: change)
    }

    func permits(_ peer: UUID, for exchange: Exchange) -> Bool {
        allowedAccount != nil && exchange.accountGeneration == generation
            && (invalidatedAt[peer] ?? 0) <= exchange.observedChange
    }

    @discardableResult
    func apply(_ state: AccountStateSnapshot?) -> Change {
        let account = state?.phase == .loggedIn && state?.settings.accountDirect == true ? state?.account?.id : nil
        let invalidatesEveryone = account != allowedAccount
        if invalidatesEveryone {
            allowedAccount = account
            generation = UUID()
            credentials.removeAll(reason: "账号直连状态已变更")
            invalidatedAt.removeAll()
            previousDevices.removeAll()
            previousRevocations.removeAll()
        }
        guard let state, account != nil else {
            return Change(invalidatesEveryone: invalidatesEveryone, removedDevices: [])
        }

        let revoked = Set(state.revoked)
        let devices = Set(state.devices.map(\.uuid))
        let removed = revoked.subtracting(previousRevocations).union(previousDevices.subtracting(devices))
        previousRevocations = revoked
        previousDevices = devices
        if !removed.isEmpty {
            change &+= 1
            for device in removed { invalidatedAt[device] = change }
            credentials.removeDevices(removed, reason: "对端设备已从账号中移除")
        }
        return Change(invalidatesEveryone: invalidatesEveryone, removedDevices: removed)
    }

    func stopSharing() {
        generation = UUID()
        credentials.removeAll(reason: "账号共享已停止")
    }
}

enum AccountHostChannelIdentity {
    case manual
    case trusted
    case account(AccountCredentialTable.Entry)

    var account: AccountCredentialTable.Entry? {
        if case .account(let entry) = self { return entry }
        return nil
    }

    var permitsStandalone: Bool {
        switch self {
        case .manual: true
        case .trusted: false
        case .account(let entry): entry.credential.scope == .full
        }
    }

    static func authenticate(_ connection: NWConnection, peer: Peer, connectionID: UUID,
                             credentials: AccountCredentialTable) -> Self? {
        guard let source = ConnectionApproval.authenticatedCredential(on: connection) else { return .manual }
        guard source.scope == .full else { return .trusted }
        guard let entry = credentials.attach(connection: connectionID, credential: source.id, close: { [weak peer] reason in
            peer?.close(reason, retryable: false)
        }) else { return nil }
        peer.onTransportClosed = { credentials.detach(connection: connectionID, credential: source.id) }
        return .account(entry)
    }
}

final class AccountHostHandshakeReservation: @unchecked Sendable {
    private let gate: PendingHandshakeGate
    private let id: UUID
    private let lock = NSLock()
    private var raw = false

    init(gate: PendingHandshakeGate, id: UUID) {
        self.gate = gate
        self.id = id
    }

    func takeRaw() { lock.withLock { raw = true } }

    func transportClosed() {
        if !lock.withLock({ raw }) { gate.release(id) }
    }

    func finishRaw(approved: Bool) {
        if approved { gate.authenticated(id) }
        else { gate.release(id) }
    }
}

struct AccountHostSession {
    enum Route: String, Encodable {
        case lan, line, relay
    }

    private struct Audit: Encodable {
        let peer: String
        let role = "host"
        let mode = "account"
        let route: Route
        let startedAt: Int64
        let endedAt: Int64
        let result: String
        let reason = ""
    }

    private struct Acknowledgement: Decodable {}

    let credentialID: UUID
    let peer: AccountExchangeDecision.Peer
    let route: Route
    let startedAt: Date

    func report(using bridge: any AccountKernelBridge, success: Bool) {
        let start = Int64(startedAt.timeIntervalSince1970)
        let report = Audit(peer: peer.uuid.uuidString.lowercased(), route: route, startedAt: start,
                           endedAt: max(start, Int64(Date().timeIntervalSince1970)), result: success ? "ok" : "failed")
        Task { _ = try? await bridge.call("account.session.report", params: report, as: Acknowledgement.self) }
    }
}
