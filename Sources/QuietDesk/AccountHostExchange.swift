import Foundation
import Network
import QuietDeskCore

@MainActor
final class AccountHostExchange {
    private let credentials: AccountCredentialTable
    private var issued: AccountCredentialTable.Entry?
    private var issuanceFailure: (any Error)?

    init(credentials: AccountCredentialTable) {
        self.credentials = credentials
    }

    func serve(on connection: NWConnection, firstByte: UInt8, bridge: any AccountKernelBridge,
               permits: @escaping @MainActor (AccountExchangeDecision.Peer) -> Bool,
               confirm: @escaping @MainActor (AccountExchangeDecision.Peer) async -> Bool) async throws -> AccountHostExchangeResult {
        defer {
            if let issued { credentials.remove(issued.credential.id, reason: "账号握手未完成") }
            issued = nil
            issuanceFailure = nil
        }
        let result = try await AccountExchange.serve(connection: connection, bridge: bridge, firstByte: firstByte,
                                                     decideWithStart: { decision, startedAt in
            await self.decide(decision, startedAt: startedAt, permits: permits, confirm: confirm)
        })
        if let issuanceFailure { throw issuanceFailure }
        if case .approved = result { issued = nil }
        return result
    }

    private func decide(_ decision: AccountExchangeDecision, startedAt: ContinuousClock.Instant,
                        permits: @MainActor (AccountExchangeDecision.Peer) -> Bool,
                        confirm: @MainActor (AccountExchangeDecision.Peer) async -> Bool) async -> AccountExchangeAuthorization {
        guard permits(decision.peer) else { return .deny }
        if decision.action == .confirm {
            guard await confirm(decision.peer), !Task.isCancelled, permits(decision.peer) else { return .deny }
        }
        do {
            guard !Task.isCancelled, let entry = try credentials.register(decision, startedAt: startedAt) else {
                return .deny
            }
            issued = entry
            return .allow(entry.credential)
        } catch {
            issuanceFailure = error
            return .deny
        }
    }

    nonisolated static func firstUnsecuredByte(on connection: NWConnection) async throws -> UInt8 {
        let timeout = DispatchWorkItem { connection.cancel() }
        DispatchQueue.global().asyncAfter(deadline: .now() + 10, execute: timeout)
        defer { timeout.cancel() }
        return try await CallbackOperation.run { finish in
            connection.receive(minimumIncompleteLength: 1, maximumLength: 1) { data, _, _, error in
                if let error { finish(.failure(error)) }
                else if let byte = data?.first { finish(.success(byte)) }
                else { finish(.failure(DeskError.invalid("远端在握手开始前关闭连接"))) }
            }
        }
    }
}
