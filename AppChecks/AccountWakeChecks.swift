@testable import QuietDeskCore
import Foundation

private actor WakeFixture: AccountKernelBridge {
    private let target: String
    private let job = UUID().uuidString.lowercased()
    private let proxy = UUID().uuidString.lowercased()
    private var keys = [String]()
    private var phase = "pending"

    init(target: String) { self.target = target }
    func mutationKeys() -> [String] { keys }

    func request(_ json: Data) async throws -> Data {
        let envelope = try JSONSerialization.jsonObject(with: json) as! [String: Any]
        precondition(envelope["op"] as? String == "wake.owner")
        let params = envelope["params"] as! [String: String]
        let action = params["action"]
        var reason = ""
        switch action {
        case "create":
            precondition(params["machine"] == target)
            precondition(params["mac"] == nil && params["proxy"] == nil)
            keys.append(params["key"]!)
            if keys.count == 1 { throw URLError(.networkConnectionLost) }
        case "inspect":
            precondition(params["id"] == job)
            phase = phase == "pending" ? "claimed" : "sent"
        case "cancel":
            precondition(params["id"] == job)
            phase = "revoked"
            reason = "canceled"
        default:
            fatalError("Unexpected wake action")
        }
        let result = ["job": ["id": job, "target": target, "proxy": proxy, "state": phase, "reason": reason]]
        return try JSONSerialization.data(withJSONObject: ["id": envelope["id"]!, "result": result])
    }
}

@main
struct AccountWakeChecks {
    @MainActor
    static func main() async throws {
        let target = UUID().uuidString.lowercased()
        let fixture = WakeFixture(target: target)
        let wake = AccountWake()
        let snapshot = AccountStateSnapshot(
            rev: 1, phase: .loggedIn,
            server: .init(url: "https://fixture.invalid", reachable: true, features: .init(wakeRelay: true)),
            account: .init(id: UUID(), username: "fictional", displayName: "Fixture"),
            device: .init(uuid: UUID(), name: "Fixture"))
        wake.reconcile(snapshot)
        let generation = wake.generation
        do {
            try await wake.update("create", machine: target, through: fixture, generation: generation)
            preconditionFailure("Expected a lost create response")
        } catch is URLError {
            precondition(wake.attempt(target)?.job == nil)
        }
        try await wake.update("create", machine: target, through: fixture, generation: generation)
        precondition(wake.attempt(target)?.job?.status == "已受理，等待代理领取")
        let keys = await fixture.mutationKeys()
        precondition(keys.count == 2 && keys[0] == keys[1])
        try await wake.update("inspect", machine: target, through: fixture, generation: generation)
        precondition(wake.attempt(target)?.job?.status == "代理已领取，等待代发回执")
        try await wake.update("inspect", machine: target, through: fixture, generation: generation)
        precondition(wake.attempt(target)?.job?.status == "代理已代发，等待目标上线")
        precondition(wake.attempt(target)?.job?.outstanding == true)
        try await wake.update("cancel", machine: target, through: fixture, generation: generation)
        precondition(wake.attempt(target)?.job?.status == "已取消等待")
        precondition(wake.attempt(target)?.job?.outstanding == false)
        wake.invalidate()
        precondition(wake.attempt(target) == nil)
        do {
            try await wake.update("create", machine: target, through: fixture, generation: generation)
            preconditionFailure("Expected stale owner requests to be rejected")
        } catch is CancellationError {}
        print("Wake owner: lost create replay, accepted, claimed, sent still waiting, server cancellation and scope invalidation passed")
    }
}
