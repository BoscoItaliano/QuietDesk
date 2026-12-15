import Foundation
import QuietDeskCore

private struct TelemetryFixture: AccountKernelBridge {
    let enabled: Bool
    let owner: UUID
    let device: UUID
    var validReceipt = true

    func request(_ data: Data) async throws -> Data {
        let input = try JSONSerialization.jsonObject(with: data) as! [String: Any]
        precondition(input["op"] as? String == "account.telemetry.set")
        let params = input["params"] as! [String: Any]
        precondition(params.count == 5 && params["enabled"] as? Bool == enabled)
        precondition(params["server"] as? String == "https://account.example")
        precondition(params["accountID"] as? String == owner.uuidString.lowercased())
        precondition(params["deviceUUID"] as? String == device.uuidString.lowercased())
        let marker = String(repeating: "a", count: 32)
        precondition(params["revision"] as? String == (enabled ? "" : marker))
        let result = enabled == validReceipt ? ["revision": marker] : [:]
        return try JSONSerialization.data(withJSONObject: ["id": input["id"]!, "result": result])
    }
}

@main
private struct AccountTelemetryChecks {
    static func main() async throws {
        let owner = UUID(), device = UUID(), marker = String(repeating: "a", count: 32)
        func snapshot(_ revision: String?, support: Bool? = true, phase: AccountPhase = .loggedIn,
                      source: UUID? = nil) throws -> AccountStateSnapshot {
            let state = AccountStateSnapshot(
                rev: 7, phase: phase,
                server: .init(url: "https://account.example", features: .init(clientIncidents: support)),
                account: .init(id: source ?? owner, username: "test", displayName: "Test"),
                device: .init(uuid: device, name: "Test"), telemetryRevision: revision)
            return try JSONDecoder().decode(AccountStateSnapshot.self, from: JSONEncoder().encode(state))
        }
        let off = AccountTelemetry(try snapshot(nil))!
        let on = AccountTelemetry(try snapshot(marker))!
        let downgraded = AccountTelemetry(try snapshot(marker, support: nil))
        let legacy = AccountTelemetry(try snapshot(nil, support: nil))
        let wrong = AccountTelemetry(try snapshot(marker, source: UUID()))
        let invalid = AccountTelemetry(try snapshot("bad"))
        let signedOut = AccountTelemetry(try snapshot(marker, phase: .loggedOut))
        precondition(!off.enabled && on.enabled && downgraded == on)
        precondition(legacy == nil && signedOut == nil && on != wrong && invalid == nil)
        for value in [off, on] {
            var bridge = TelemetryFixture(enabled: !value.enabled, owner: owner, device: device)
            try await value.setEnabled(!value.enabled, through: bridge)
            bridge.validReceipt = false
            do {
                try await value.setEnabled(!value.enabled, through: bridge)
                fatalError("mismatched telemetry acknowledgement")
            } catch {}
        }
        print("PASS account telemetry consent, withdrawal, server downgrade and signed-out state")
    }
}
