@testable import QuietDeskCore
import Foundation

private struct ServiceFixture: AccountKernelBridge {
    enum Response: CaseIterable {
        case ready, pending, wrongDevice, wrongMachine, wrongVersion, wrongNonce, expired, late,
             badLease, future, unbound, otherRole, stale, missing
    }

    let response: Response
    let machine: UUID
    let device: UUID
    let id: UUID

    func request(_ data: Data) async throws -> Data {
        let input = try JSONSerialization.jsonObject(with: data) as! [String: Any]
        precondition(input["op"] as? String == "account.machines.manage")
        let params = input["params"] as! [String: Any]
        precondition(params["action"] as? String == (response == .pending ? "checkBoot" : "readBootCheck"))
        precondition(params["id"] as? String == machine.uuidString.lowercased())
        precondition(params["deviceUUID"] as? String == device.uuidString.lowercased())
        precondition(params["version"] as? Int == 7 && params["checkID"] as? String == id.uuidString.lowercased())
        var check: [String: Any] = [
            "id": (response == .wrongNonce ? UUID() : id).uuidString,
            "expiresAt": response == .expired ? 116 : 150
        ]
        if response != .pending { check["respondedAt"] = response == .late ? 150 : (response == .stale ? 100 : 115) }
        var result: [String: Any] = [
            "id": (response == .wrongMachine ? UUID() : machine).uuidString,
            "deviceUUID": (response == .wrongDevice ? UUID() : device).uuidString,
            "version": response == .wrongVersion ? 8 : 7,
            "state": response == .unbound ? "revoked" : "bound",
            "onlineRole": response == .otherRole ? "host" : "agent",
            "lastSeen": response == .future ? 117 : 115,
            "onlineUntil": response == .badLease ? Int64.max : 190
        ]
        if response != .missing { result["bootCheck"] = check }
        return try JSONSerialization.data(withJSONObject: ["id": input["id"]!, "result": result])
    }
}

@main
private struct WindowsBootServiceChecks {
    static func main() async throws {
        let owner = UUID(), local = UUID(), machine = UUID(), target = UUID()
        let now = Date(timeIntervalSince1970: 116)
        func peer(_ version: Int64? = 7) -> AccountPeerState {
            .init(uuid: target, nid: 123456789, name: "Test", platform: "windows", online: false, status: .offline,
                  managedMachine: .init(id: machine, onlineRole: "agent", lastSeen: 100, onlineUntil: 190, version: version))
        }
        func snapshot(_ version: Int64? = 7, feature: Bool? = true, epoch: UInt64? = 2,
                      profile: UUID? = nil, device: UUID? = nil) -> AccountStateSnapshot {
            .init(rev: 7, phase: .loggedIn,
                  server: .init(url: "https://account.example", features: .init(windowsBootCheck: feature)),
                  account: .init(id: profile ?? owner, username: "test", displayName: "Test"),
                  device: .init(uuid: device ?? local, name: "Viewer"), devices: [peer(version)], directoryEpoch: epoch)
        }
        let state = try JSONDecoder().decode(AccountStateSnapshot.self, from: JSONEncoder().encode(snapshot()))
        let check = WindowsBootCheck(snapshot: state, peer: peer(), now: now)!
        precondition(check.current(state, now: now))
        precondition(WindowsBootCheck(snapshot: state, peer: peer(), now: now)?.id != check.id)
        precondition(!check.current(state, now: Date(timeIntervalSince1970: 190)))
        precondition(!check.current(nil, now: now))
        for old in [snapshot(nil), snapshot(8), snapshot(feature: nil), snapshot(feature: false),
                    snapshot(epoch: nil), snapshot(device: target)] {
            precondition(WindowsBootCheck(snapshot: old, peer: peer(), now: now) == nil)
        }
        for changed in [snapshot(8), snapshot(feature: nil), snapshot(epoch: 3), snapshot(profile: UUID()), snapshot(device: UUID())] {
            precondition(!check.current(changed, now: now))
        }
        for response in ServiceFixture.Response.allCases {
            let bridge = ServiceFixture(response: response, machine: machine, device: target, id: check.id)
            let value = try? await check.poll(start: response == .pending, through: bridge, now: { now })
            switch response {
            case .ready: precondition(value == true)
            case .pending: precondition(value == false)
            default: precondition(value == nil, "accepted invalid reply \(response)")
            }
        }
        print("PASS Windows signed service check, pending, downgrade, rebind, identity changes and expiry")
    }
}
