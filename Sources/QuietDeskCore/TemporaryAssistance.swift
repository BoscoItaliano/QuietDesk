import CryptoKit
import Foundation

/// Account service operations shared by native temporary-assistance clients.
public enum TemporaryAssistance {
    public struct Request: Codable, Sendable {
        public let action: String
        public let invite: String?
        public let code: String?

        public let decision: String?

        public init(_ action: String, invite: String? = nil, code: String? = nil, decision: String? = nil) {
            self.action = action
            self.invite = invite
            self.code = code
            self.decision = decision
        }
    }

    public struct Status: Decodable, Sendable {
        public let invite: String
        public let state: String
        public let reason: String?
        public let technician: String?
        public let provider: String?
        public let pollAfter: Int?
        public let lease: Int?
        public let handoff: Route?

        public var pollInterval: Duration { .seconds(min(10, max(1, pollAfter ?? 2))) }

        public func deadline(since sent: ContinuousClock.Instant) throws -> ContinuousClock.Instant {
            guard let lease, (1...10).contains(lease) else { throw DeskError.invalid("临时协助授权已过期") }
            return sent.advanced(by: .seconds(lease))
        }

        public var endingMessage: String {
            switch reason {
            case "host_denied": "求助者拒绝了邀请"
            case "helpdesk_transferred": "工单已转派。请提交新邀请并重新确认技术员。"
            case "helpdesk_closed", "helpdesk_cancelled": "工单已结束，协助授权已撤销。"
            case "participant_revoked": "邀请已撤回"
            case "participant_ended": "协助已结束"
            case "technician_unavailable": "技术员已离线"
            case "service_disabled": "临时协助服务已关闭"
            default: "协助已过期"
            }
        }
    }

    public struct Route: Decodable, Sendable {
        public let session: UUID
        private let relay: Ticket
        private let password: String

        struct Ticket: Decodable, Sendable {
            let endpoint: String
            let certSHA256: String?
            let deviceID: UUID
            let ticket: String
        }

        public func hostTransport(port: UInt16) throws -> RelayHostRegistration {
            guard relay.deviceID == session else { throw DeskError.invalid("临时协助目标不匹配") }
            let ticket = relay.ticket
            let owner = SymmetricKey(size: .bits256).withUnsafeBytes { Data($0) }
            return try RelayHostRegistration(endpoint: RelayEndpoint(address: relay.endpoint),
                credential: .ticket { ticket }, deviceID: session, ownerKey: owner, localPort: port,
                leafPin: RelayLeafPin(sha256: relay.certSHA256))
        }

        public func transportKey() throws -> PairingKey {
            try TemporaryAssistance.transportKey(session: session, password: password)
        }

        public func viewerTransport() throws -> (RelayViewerBridge, PairingKey) {
            guard relay.deviceID == session else { throw DeskError.invalid("临时协助目标不匹配") }
            let key = try transportKey()
            let ticket = relay.ticket
            let forwarder = try RelayViewerBridge(endpoint: RelayEndpoint(address: relay.endpoint),
                credential: .ticket { ticket }, deviceID: session, udpEnabled: false,
                leafPin: RelayLeafPin(sha256: relay.certSHA256))
            return (forwarder, key)
        }
    }

    public struct ViewerAdmission {
        private let session: UUID
        private let local: Set<SessionCapability>
        private var capabilities = SessionCapabilities.viewer(hostAdvertised: false)
        private var mirror = SessionPermissionMirror()
        public private(set) var receivedHello = false

        public init(session: UUID, extensions: Set<SessionCapability> = []) {
            self.session = session
            self.local = extensions.union([.sessionPermissions])
        }

        public var negotiated: Set<SessionCapability> { capabilities.negotiated }
        public var collaborationAccess: CollaborationAccess { .init(capabilities) }
        public var snapshot: SessionPermissionSnapshot? { mirror.snapshot }

        public var permissions: SessionPermission { mirror.snapshot?.permissions ?? [] }

        public mutating func acceptHello(_ message: Message) throws -> (Hello, Message) {
            guard !receivedHello else { throw DeskError.invalid("重复的临时协助握手") }
            let hello = try Wire.readJSON(Hello.self, message.payload)
            try hello.validate()
            capabilities = .viewer(hostAdvertised: hello.capabilityNegotiationV1 == true, local: local)
            guard let offer = capabilities.initialOffer() else { throw DeskError.invalid("求助端不支持临时协助授权") }
            receivedHello = true
            return (hello, offer)
        }

        public mutating func acceptCapabilities(_ message: Message) throws {
            try capabilities.receive(message.payload)
        }

        public mutating func acceptPermissions(_ message: Message) throws {
            try mirror.receive(message, using: capabilities)
            guard let snapshot = mirror.snapshot, snapshot.sessionID == session,
                  snapshot.permissions.contains(.view) else { throw DeskError.invalid("临时协助观看权限已结束") }
        }
    }

    public static func transportKey(session: UUID, password: String) throws -> PairingKey {
        let encoded = password.replacingOccurrences(of: "-", with: "+").replacingOccurrences(of: "_", with: "/")
        guard let secret = Data(base64Encoded: encoded + "="), secret.count == 32 else {
            throw DeskError.invalid("临时协助连接凭据无效")
        }
        var identifier = session.uuid
        var context = Data("QuietDesk temporary assistance v1\0".utf8)
        withUnsafeBytes(of: &identifier) { context.append(contentsOf: $0) }
        let digest = HMAC<SHA256>.authenticationCode(for: context, using: SymmetricKey(data: secret))
        return PairingKey(data: Data(digest))
    }

    public static func newInvitation(through bridge: any AccountKernelBridge) async throws -> Request {
        try await bridge.call("assist.invitation.new", params: Empty())
    }

    public static func request(_ request: Request, through bridge: any AccountKernelBridge) async throws -> Status {
        do {
            return try await bridge.call("assist.device.request", params: request)
        } catch let error as AccountKernelError where error.code == "not_found" {
            throw DeskError.invalid("协助码已失效或已被领取，请获取新码")
        }
    }

    private struct Empty: Encodable {}
}
