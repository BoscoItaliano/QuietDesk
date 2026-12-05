import Foundation
import Network

public enum AccountExchangeTarget: Sendable {
    case account(UUID)
    case organization(id: UUID, machine: UUID, audience: UUID? = nil, directoryEpoch: UInt64? = nil)
    case code(nid: Int, secret: String, session: String)
}

public enum AccountExchangeAuthorization: Sendable {
    case allow(AccountSessionCredential)
    case deny
    case rejectUnattended(String)
}

public enum AccountHostExchangeResult: Equatable, Sendable {
    case approved(AccountSessionCredential, AccountExchangeDecision.Peer)
    case rejected(AccountExchangeRejection)
}

public struct AccountExchangeFailure: LocalizedError, Sendable {
    public enum Stage: Sendable {
        case beforeHostReply, invalidHostReply, afterHostReply
    }

    public let stage: Stage
    public let sentPrefix: Bool
    public let underlyingError: any Error

    public var allowsAlternateRoute: Bool { stage != .afterHostReply }
    public var closedAfterPrefix: Bool {
        guard sentPrefix, stage == .beforeHostReply else { return false }
        if case .invalid(AccountExchange.incompleteMessage) = underlyingError as? DeskError { return true }
        if case .posix(.ECONNRESET) = underlyingError as? NWError { return true }
        return false
    }
    public var errorDescription: String? { underlyingError.localizedDescription }
}

public enum AccountExchange {
    public static let prefix = Data([0x51, 0x44, 0x50, 0x58, 0x01])
    static let maximumFrameSize = 8192
    fileprivate static let incompleteMessage = "账号握手连接已中断"

    struct Deadlines {
        var hostFirstFrame: Duration = .seconds(10)
        var hostSecondFrame: Duration = .seconds(75)
        var viewerFirstFrame: Duration = .seconds(10)
        var viewerSecondFrame: Duration = .seconds(10)
        var confirmation: Duration = .seconds(60)
    }

    /// Uses an already-ready plaintext TCP connection and closes it when the exchange ends.
    public static func request(connection: NWConnection, bridge: any AccountKernelBridge,
                               target: AccountExchangeTarget,
                               publicDirectProbe: Bool = false,
                               unattendedPIN: String? = nil,
                               onAwaitingHostResult: (@Sendable () async -> Void)? = nil) async throws -> AccountExchangeResult {
        var deadlines = Deadlines()
        if publicDirectProbe { deadlines.hostFirstFrame = .milliseconds(1500) }
        return try await request(connection: connection, bridge: bridge, target: target, deadlines: deadlines, unattendedPIN: unattendedPIN,
                          onAwaitingHostResult: onAwaitingHostResult)
    }

    static func request(connection: NWConnection, bridge: any AccountKernelBridge, target: AccountExchangeTarget,
                        deadlines: Deadlines,
                        unattendedPIN: String? = nil,
                        onAwaitingHostResult: (@Sendable () async -> Void)? = nil) async throws -> AccountExchangeResult {
        let wire = TCPByteStream(connection)
        defer { connection.cancel() }
        return try await withTaskCancellationHandler {
            var stage = AccountExchangeFailure.Stage.beforeHostReply
            var sentPrefix = false
            do {
                let start: ViewerStart
                switch target {
                case .account(let id):
                    start = try await bridge.call("qdax.viewer.start", params: ViewerTarget(
                        mode: .account, uuid: id.uuidString.lowercased(), unattendedPIN: unattendedPIN))
                case .organization(let id, let machine, let audience, let directoryEpoch):
                    start = try await bridge.call("qdax.viewer.organization", params: OrganizationTarget(
                        organizationId: id.uuidString.lowercased(), machineId: machine.uuidString.lowercased(), expectedAudience: audience?.uuidString.lowercased(), directoryEpoch: directoryEpoch))
                case .code(let nid, let secret, let session):
                    start = try await bridge.call("qdax.viewer.start", params: CodeTarget(
                        nid: nid, secret: secret, session: session))
                }
                var completed = false
                defer { if !completed { cancel(start.session, bridge: bridge) } }
                try Task.checkCancellation()
                try await wire.send(prefix + frame(start.send))
                sentPrefix = true
                let h1 = try await readFrame(wire, timeout: deadlines.hostFirstFrame)
                stage = .afterHostReply
                let response: ViewerStep
                do {
                    response = try await bridge.call("qdax.viewer.step", params: Step(session: start.session, recv: h1))
                } catch let error as AccountKernelError where error.code == "handshake" {
                    stage = .invalidHostReply
                    throw error
                }
                guard !response.done, let v2 = response.send else { throw invalidBridgeStep }
                try Task.checkCancellation()
                try await wire.send(frame(v2))
                await onAwaitingHostResult?()
                let h2 = try await readFrame(wire, timeout: deadlines.hostSecondFrame)
                let finish: ViewerStep = try await bridge.call("qdax.viewer.step", params: Step(session: start.session, recv: h2))
                guard finish.done, let result = finish.result else { throw invalidBridgeStep }
                try Task.checkCancellation()
                completed = true
                return result
            } catch {
                try Task.checkCancellation()
                throw AccountExchangeFailure(stage: stage, sentPrefix: sentPrefix, underlyingError: error)
            }
        } onCancel: { connection.cancel() }
    }

    /// Starts after ingress routes an account exchange. The optional first byte may have been read by the caller.
    /// A confirmation handler must observe cancellation before registering a credential.
    @discardableResult
    public static func serve(connection: NWConnection, bridge: any AccountKernelBridge, firstByte: UInt8? = nil,
                             decide: @escaping @Sendable (AccountExchangeDecision) async -> AccountExchangeAuthorization
    ) async throws -> AccountHostExchangeResult {
        try await serve(connection: connection, bridge: bridge, firstByte: firstByte, deadlines: Deadlines(), decide: decide)
    }

    /// Supplies the monotonic start of host.step(V2) for deriving the local credential deadline.
    @discardableResult
    public static func serve(connection: NWConnection, bridge: any AccountKernelBridge, firstByte: UInt8? = nil,
                             decideWithStart: @escaping @Sendable (AccountExchangeDecision, ContinuousClock.Instant) async -> AccountExchangeAuthorization
    ) async throws -> AccountHostExchangeResult {
        try await serve(connection: connection, bridge: bridge, firstByte: firstByte, deadlines: Deadlines(),
                        decideWithStart: decideWithStart)
    }

    static func serve(connection: NWConnection, bridge: any AccountKernelBridge, firstByte: UInt8? = nil, deadlines: Deadlines,
                      decide: @escaping @Sendable (AccountExchangeDecision) async -> AccountExchangeAuthorization
    ) async throws -> AccountHostExchangeResult {
        try await serve(connection: connection, bridge: bridge, firstByte: firstByte, deadlines: deadlines) { decision, _ in
            await decide(decision)
        }
    }

    private static func serve(connection: NWConnection, bridge: any AccountKernelBridge, firstByte: UInt8?, deadlines: Deadlines,
                              decideWithStart: @escaping @Sendable (AccountExchangeDecision, ContinuousClock.Instant) async -> AccountExchangeAuthorization
    ) async throws -> AccountHostExchangeResult {
        let wire = TCPByteStream(connection)
        defer { connection.cancel() }
        return try await withTaskCancellationHandler {
            let v1 = try await readFrame(wire, timeout: deadlines.viewerFirstFrame, expectPrefix: true, firstByte: firstByte)
            let start: HostStart = try await bridge.call("qdax.host.start", params: Empty())
            var completed = false
            defer { if !completed { cancel(start.session, bridge: bridge) } }
            let first: HostStep = try await bridge.call("qdax.host.step", params: Step(session: start.session, recv: v1))
            guard !first.done, let h1 = first.send else { throw invalidBridgeStep }
            try Task.checkCancellation()
            try await wire.send(frame(h1))
            let v2 = try await readFrame(wire, timeout: deadlines.viewerSecondFrame)
            let startedAt = ContinuousClock.now
            let second: HostStep = try await bridge.call("qdax.host.step", params: Step(session: start.session, recv: v2))
            if second.done, let h2 = second.send, let rejection = second.rejected {
                completed = true
                try await sendHostResult(h2, over: wire, ending: second.endSession, bridge: bridge)
                return .rejected(rejection)
            }
            try Task.checkCancellation()
            guard !second.done, let decision = second.decision else { throw invalidBridgeStep }
            let authorization: AccountExchangeAuthorization
            if decision.action == .confirm || decision.mode == .account {
                authorization = await confirm(for: deadlines.confirmation) { await decideWithStart(decision, startedAt) }
            } else {
                authorization = await decideWithStart(decision, startedAt)
            }
            try Task.checkCancellation()
            let params: HostFinish
            let result: AccountHostExchangeResult
            switch authorization {
            case .allow(let credential):
                params = HostFinish(session: start.session, allow: true, cred: credential, rejection: nil)
                result = .approved(credential, decision.peer)
            case .deny:
                params = HostFinish(session: start.session, allow: false, cred: nil, rejection: nil)
                result = .rejected(AccountExchangeRejection(reason: "denied"))
            case .rejectUnattended(let reason):
                params = HostFinish(session: start.session, allow: false, cred: nil, rejection: reason)
                result = .rejected(AccountExchangeRejection(reason: reason))
            }
            let finish: HostStep = try await bridge.call("qdax.host.finish", params: params)
            guard finish.done, let h2 = finish.send else { throw invalidBridgeStep }
            completed = true
            try await sendHostResult(h2, over: wire, ending: finish.endSession, bridge: bridge)
            return finish.rejected.map(AccountHostExchangeResult.rejected) ?? result
        } onCancel: { connection.cancel() }
    }

    static func frame(_ payload: Data) throws -> Data {
        guard (1...maximumFrameSize).contains(payload.count) else { throw invalidFrameLength }
        return Data([UInt8(payload.count >> 8), UInt8(truncatingIfNeeded: payload.count)]) + payload
    }

    private static func readFrame(_ wire: TCPByteStream, timeout: Duration, expectPrefix: Bool = false,
                                  firstByte: UInt8? = nil) async throws -> Data {
        try await withThrowingTaskGroup(of: Data.self) { group in
            group.addTask {
                try await withTaskCancellationHandler {
                    let incomplete = DeskError.invalid(incompleteMessage)
                    if expectPrefix {
                        let received: Data
                        if let firstByte {
                            received = Data([firstByte]) + (try await wire.read(count: prefix.count - 1, incomplete: incomplete))
                        } else {
                            received = try await wire.read(count: prefix.count, incomplete: incomplete)
                        }
                        guard received == prefix else { throw DeskError.invalid("账号握手前缀无效") }
                    }
                    let header = try await wire.read(count: 2, incomplete: incomplete)
                    let length = header.reduce(0) { ($0 << 8) | Int($1) }
                    guard (1...maximumFrameSize).contains(length) else { throw invalidFrameLength }
                    return try await wire.read(count: length, incomplete: incomplete)
                } onCancel: { wire.connection.cancel() }
            }
            group.addTask {
                try await Task.sleep(for: timeout)
                throw DeskError.invalid("账号握手超时")
            }
            defer { group.cancelAll() }
            guard let payload = try await group.next() else { throw CancellationError() }
            return payload
        }
    }

    private static func confirm(for duration: Duration, decide: @escaping @Sendable () async -> AccountExchangeAuthorization
    ) async -> AccountExchangeAuthorization {
        let (outcomes, result) = AsyncStream.makeStream(of: AccountExchangeAuthorization.self, bufferingPolicy: .bufferingOldest(1))
        let decisionTask = Task { result.yield(await decide()) }
        let timeoutTask = Task {
            do { try await Task.sleep(for: duration) }
            catch { return }
            result.yield(.deny)
        }
        defer {
            decisionTask.cancel()
            timeoutTask.cancel()
            result.finish()
        }
        var iterator = outcomes.makeAsyncIterator()
        return await iterator.next() ?? .deny
    }

    private static var invalidBridgeStep: DeskError { .invalid("账号内核握手响应无效") }
    private static var invalidFrameLength: DeskError { .invalid("账号握手数据长度无效") }

    private static func sendHostResult(_ payload: Data, over wire: TCPByteStream, ending session: String?,
                                       bridge: any AccountKernelBridge) async throws {
        defer {
            if let session {
                Task.detached {
                    let _: Empty? = try? await bridge.call("session.flushEnd", params: Session(session: session))
                }
            }
        }
        try Task.checkCancellation()
        try await wire.send(frame(payload))
    }

    private static func cancel(_ session: String, bridge: any AccountKernelBridge) {
        Task { _ = try? await bridge.call("qdax.cancel", params: Session(session: session), as: Empty.self) }
    }

    private struct Empty: Codable {}
    private struct Session: Encodable { let session: String }
    private struct ViewerTarget: Encodable {
        let mode: AccountExchangeMode
        let uuid: String
        let unattendedPIN: String?
    }
    private struct OrganizationTarget: Encodable {
        let organizationId: String
        let machineId: String
        let expectedAudience: String?
        let directoryEpoch: UInt64?
        let action = "desktop"
    }
    private struct CodeTarget: Encodable {
        let mode = AccountExchangeMode.code
        let nid: Int
        let secret: String
        let session: String
    }
    private struct ViewerStart: Decodable {
        let session: String
        let send: Data
    }
    private struct HostStart: Decodable { let session: String }
    private struct Step: Encodable {
        let session: String
        let recv: Data
    }
    private struct ViewerStep: Decodable {
        let send: Data?
        let done: Bool
        let result: AccountExchangeResult?
    }
    private struct HostStep: Decodable {
        let send: Data?
        let done: Bool
        let decision: AccountExchangeDecision?
        let rejected: AccountExchangeRejection?
        let endSession: String?
    }
    private struct HostFinish: Encodable {
        let session: String
        let allow: Bool
        let cred: AccountSessionCredential?
        let rejection: String?
    }
}
