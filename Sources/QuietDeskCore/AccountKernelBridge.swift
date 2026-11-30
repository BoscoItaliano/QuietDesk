import Foundation

/// Sends one complete kernel JSON request and receives the response with the same identifier.
public protocol AccountKernelBridge: Sendable {
    func request(_ json: Data) async throws -> Data
}

public struct AccountKernelError: Codable, Equatable, LocalizedError, Sendable {
    public let code: String
    public let message: String

    public init(code: String, message: String) {
        self.code = code
        self.message = message
    }

    public var errorDescription: String? { message }
}

extension AccountKernelBridge {
    public func call<Parameters: Encodable, Response: Decodable>(
        _ operation: String, params: Parameters, as responseType: Response.Type = Response.self
    ) async throws -> Response {
        let id = AccountRequestIDs.shared.next()
        let request = AccountKernelRequest(id: id, op: operation, params: params)
        let json = try await self.request(JSONEncoder().encode(request))
        let response = try JSONDecoder().decode(AccountKernelResponse<Response>.self, from: json)
        guard response.id == id else { throw DeskError.invalid("账号内核响应编号不匹配") }
        if let error = response.error, response.result == nil { throw error }
        guard let result = response.result, response.error == nil else {
            throw DeskError.invalid("账号内核响应无效")
        }
        return result
    }
}

private struct AccountKernelRequest<Parameters: Encodable>: Encodable {
    let id: UInt64
    let op: String
    let params: Parameters
}

private struct AccountKernelResponse<Response: Decodable>: Decodable {
    let id: UInt64
    let result: Response?
    let error: AccountKernelError?
}

private final class AccountRequestIDs: @unchecked Sendable {
    static let shared = AccountRequestIDs()
    private let lock = NSLock()
    private var value: UInt64 = 0

    func next() -> UInt64 {
        lock.withLock {
            value = value % UInt64(Int64.max) + 1
            return value
        }
    }
}

public enum AccountExchangeMode: String, Codable, Sendable {
    case account, code
}

public struct AccountDeviceIdentity: Codable, Equatable, Sendable {
    public let uuid: UUID
    public let nid: Int
    public let name: String
    public let platform: String
}

public struct AccountRoutePlan: Codable, Equatable, Sendable {
    public let mode: AccountExchangeMode
    public let target: AccountDeviceIdentity
    public let routes: [Route]

    public struct Route: Codable, Equatable, Sendable {
        public enum Kind: String, Codable, Sendable { case lan, line }
        public let kind: Kind
        public let host: String?
        public let line: String?
        public let ip: String?
        public let port: UInt16
    }
}

public struct AccountSessionCredential: Codable, Equatable, Sendable {
    public let id: UUID
    public let key: Data
    public let scope: ConnectionCredentialScope
    public let exp: Int64
    public let persistent: Bool

    public var pairingKey: PairingKey {
        PairingKey(data: key, approvedConnectionID: id, scope: scope)
    }

    public init(id: UUID, key: Data, scope: ConnectionCredentialScope, exp: Int64, persistent: Bool) throws {
        guard id != UUID(uuid: (0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0)), key.count == 32,
              exp > 0 || (exp == 0 && persistent) else {
            throw DeskError.invalid("账号会话凭据无效")
        }
        self.id = id
        self.key = key
        self.scope = scope
        self.exp = exp
        self.persistent = persistent
    }

    private enum CodingKeys: String, CodingKey { case id, key, scope, exp, persistent }

    public init(from decoder: any Decoder) throws {
        let fields = try decoder.container(keyedBy: CodingKeys.self)
        try self.init(id: fields.decode(UUID.self, forKey: .id), key: fields.decode(Data.self, forKey: .key),
                      scope: fields.decode(ConnectionCredentialScope.self, forKey: .scope),
                      exp: fields.decode(Int64.self, forKey: .exp), persistent: fields.decode(Bool.self, forKey: .persistent))
    }

    public func encode(to encoder: any Encoder) throws {
        var fields = encoder.container(keyedBy: CodingKeys.self)
        try fields.encode(id.uuidString.lowercased(), forKey: .id)
        try fields.encode(key, forKey: .key)
        try fields.encode(scope, forKey: .scope)
        try fields.encode(exp, forKey: .exp)
        try fields.encode(persistent, forKey: .persistent)
    }
}

public struct AccountExchangeDecision: Codable, Equatable, Sendable {
    public enum Action: String, Codable, Sendable { case approve, confirm }

    public struct Peer: Codable, Equatable, Sendable {
        public let uuid: UUID
        public let nid: Int
        public let name: String
        public let platform: String
        public let account: String
        public let sameAccount: Bool
    }

    public let mode: AccountExchangeMode
    public let action: Action
    public let scope: ConnectionCredentialScope
    public let exp: Int64
    public let expiresInMs: Int64?
    public let peer: Peer
}

public struct AccountExchangeRejection: Codable, Equatable, Sendable {
    public let reason: String
    public let message: String?
    public let retryAfter: Int?

    public init(reason: String, message: String? = nil, retryAfter: Int? = nil) {
        self.reason = reason
        self.message = message
        self.retryAfter = retryAfter
    }
}

public enum AccountExchangeResult: Codable, Equatable, Sendable {
    case approved(AccountSessionCredential, AccountDeviceIdentity)
    case rejected(AccountExchangeRejection)

    private enum CodingKeys: String, CodingKey { case ok, cred, host }

    public init(from decoder: any Decoder) throws {
        let fields = try decoder.container(keyedBy: CodingKeys.self)
        if try fields.decode(Bool.self, forKey: .ok) {
            self = try .approved(fields.decode(AccountSessionCredential.self, forKey: .cred),
                                 fields.decode(AccountDeviceIdentity.self, forKey: .host))
        } else {
            self = try .rejected(AccountExchangeRejection(from: decoder))
        }
    }

    public func encode(to encoder: any Encoder) throws {
        var fields = encoder.container(keyedBy: CodingKeys.self)
        switch self {
        case .approved(let credential, let host):
            try fields.encode(true, forKey: .ok)
            try fields.encode(credential, forKey: .cred)
            try fields.encode(host, forKey: .host)
        case .rejected(let rejection):
            try fields.encode(false, forKey: .ok)
            try rejection.encode(to: encoder)
        }
    }
}
