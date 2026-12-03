import Foundation
import QuietDeskCore

private actor AccountRouteFixture: AccountKernelBridge {
    enum Failure: Error { case unexpectedRequest }

    let peer: AccountPeerState
    private(set) var stages: [String] = []

    init(peer: AccountPeerState) { self.peer = peer }

    func request(_ json: Data) async throws -> Data {
        guard let request = try JSONSerialization.jsonObject(with: json) as? [String: Any],
              let id = request["id"], request["op"] as? String == "account.routes",
              let params = request["params"] as? [String: Any],
              let stage = params["stage"] as? String, stage == "preferred" || stage == "relay" else {
            throw Failure.unexpectedRequest
        }
        stages.append(stage)
        var plan: [String: Any] = ["mode": "account",
            "target": ["uuid": peer.uuid.uuidString, "nid": peer.nid, "name": peer.name, "platform": peer.platform],
            "routes": []]
        if stage == "preferred" {
            plan["routes"] = [["kind": "lan", "host": "127.0.0.1", "port": 5908]]
            plan["nextStage"] = "lines"
        }
        return try JSONSerialization.data(withJSONObject: ["id": id, "result": plan])
    }
}

@main
private struct AccountRouteProxyChecks {
    @MainActor
    static func main() async throws {
        OutboundProxyRouting.configure { scope in
            if scope == .direct { throw OutboundProxy.Failure.configuration }
            return nil
        }
        let peer = AccountPeerState(uuid: UUID(), nid: 123456789, name: "Fixture", platform: "macos",
                                    online: true, status: .connectable)
        let bridge = AccountRouteFixture(peer: peer)
        let runner = AccountRouteRunner(bridge: bridge)
        let target = AccountLaunchTarget(peer: peer, nid: peer.nid, accountID: UUID(), installationID: UUID(),
                                         serverURL: "", recordID: nil, savesRecord: false)
        var mandatory = false
        do {
            _ = try await runner.connect(target, cached: nil, onMandatoryProxyAttempt: { mandatory = true })
            throw AccountRouteFixture.Failure.unexpectedRequest
        } catch OutboundProxy.Failure.configuration {
            let stages = await bridge.stages
            precondition(mandatory && stages == ["preferred", "relay"])
            print("mandatory account proxy preserved its error and skipped the overlay stage")
        }
    }
}
