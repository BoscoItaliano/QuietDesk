import Foundation
@testable import QuietDeskCore

private struct Lookup: AccountKernelBridge {
    let device: UUID
    let machine: UUID
    var address = "10.4.1.23:3389"
    var version = 3
    var seconds = 60
    var bound = true
    var approve = true

    func request(_ json: Data) async throws -> Data {
        let input = try JSONSerialization.jsonObject(with: json) as! [String: Any]
        let params = input["params"] as! [String: Any]
        precondition(input["op"] as? String == "account.machines.manage")
        precondition(params.count == 4 && params["action"] as? String == "windowsSignIn")
        precondition(params["id"] as? String == machine.uuidString.lowercased())
        precondition(params["version"] as? Int == 3 && params["deviceUUID"] as? String == device.uuidString.lowercased())
        let reply: [String: Any] = [
            "deviceUUID": device.uuidString, "id": machine.uuidString, "version": version,
            "state": bound ? "bound" : "retired", "onlineRole": "agent", "onlineUntil": Int(Date().timeIntervalSince1970) + seconds,
            "windowsSignIn": approve, "windowsSignInAddress": address
        ]
        return try JSONSerialization.data(withJSONObject: ["id": input["id"]!, "result": reply])
    }
}

@main
struct WindowsSignInChecks {
    static func main() async throws {
        let fixture = Lookup(device: UUID(), machine: UUID())
        let local = UUID(), owner = UUID(), now = Int64(Date().timeIntervalSince1970)
        func target(epoch: UInt64 = 8, duplicate: Bool = false, viewer: UUID? = nil, until: Int64? = nil,
                    policy: Bool? = true, platform: String = "windows", role: String = "agent") -> WindowsSignInTarget? {
            let entry = AccountPeerState.ManagedMachine(id: fixture.machine, onlineRole: role, version: 3,
                                                        onlineUntil: until ?? now + 60, windowsSignIn: true)
            let peer = AccountPeerState(uuid: fixture.device, nid: 987654321, name: "Fixture", platform: platform,
                                        online: false, status: .offline, managedMachine: entry)
            let state = AccountStateSnapshot(
                rev: 3, phase: .loggedIn, server: .init(url: "https://example.invalid", reachable: true,
                                                       features: .init(managedMachines: policy)),
                account: .init(id: owner, username: "test", displayName: "Test"),
                device: .init(uuid: viewer ?? local, nid: 123456789, name: "Test"),
                devices: duplicate ? [peer, peer] : [peer], directoryEpoch: epoch)
            return WindowsSignInTarget(state, device: peer.id)
        }
        let legacy = try JSONDecoder().decode(AccountPeerState.ManagedMachine.self,
                                              from: Data("{\"id\":\"\(fixture.machine)\"}".utf8))
        precondition(legacy.windowsSignIn == nil && legacy.version == nil)
        let approved = target()!
        precondition(approved != target(epoch: 9) && target(duplicate: true) == nil && target(viewer: fixture.device) == nil)
        precondition(target(until: now) == nil && target(until: now + 300) == nil && target(policy: nil) == nil)
        precondition(target(platform: "Mac") == nil && target(role: "desktop") == nil)
        let address = try await approved.resolve(using: fixture)
        let confirmed = try await approved.resolve(using: fixture, confirming: address)
        precondition(confirmed.authority == fixture.address)
        for i in 0..<6 {
            var stale = fixture
            switch i {
            case 0: stale.address = "10.4.1.24:3389"
            case 1: stale.version += 1
            case 2: stale.bound = false
            case 3: stale.seconds = -1
            case 4: stale.seconds = 500
            default: stale.approve = false
            }
            do {
                _ = try await approved.resolve(using: stale, confirming: address)
                fatalError("accepted stale or revoked destination")
            } catch {}
        }
        for bad in ["127.0.0.1:3389", "127.1:22", "host:3389", "[::1]:22", "10.2.3.4:0", "10.2.3.4:65536",
                    "10.02.3.4:3389", "10.0.0.1:22\r\n", "172.32.4.1:3389", "100.128.0.1:22", "10.0.0.1:1 /admin"] {
            precondition(WindowsSignInAddress(bad, until: now + 60) == nil)
        }
        for value in ["172.16.0.1:1", "100.64.0.1:22", "100.127.255.255:65535", "192.168.4.2:3389"] {
            precondition(WindowsSignInAddress(value, until: now + 60)?.authority == value)
        }
        let rdp = try SystemClientTarget(windowsSignIn: confirmed).rdpSettings
        precondition(rdp.hasPrefix("full address:s:\(fixture.address)\r\nauthentication level:i:2\r\n"))
        precondition(rdp.contains("enablecredsspsupport:i:1") && rdp.contains("redirectclipboard:i:0"))
        precondition(!rdp.contains("username") && !rdp.contains("password") && !rdp.contains(":*"))
        let manual = try SystemClientTarget(service: .rdp, host: "example.invalid", port: "", user: "").rdpSettings
        precondition(manual == "full address:s:example.invalid:3389\r\nauthentication level:i:2\r\n")
        print("PASS Windows sign-in directory, owner checks, lease renewal, private sockets and credential-free RDP handoff")
    }
}
