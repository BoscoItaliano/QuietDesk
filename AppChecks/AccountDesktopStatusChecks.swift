@testable import QuietDeskCore
import Foundation

@main
struct AccountDesktopStatusChecks {
    static func main() throws {
        let machine = UUID()
        let now = Date(timeIntervalSince1970: 50)
        func peer(_ role: String? = "agent", seen: Int64? = 17, until: Int64? = 107,
                  platform: String = "windows", local: Bool = false,
                  status: AccountDeviceStatus = .offline) -> AccountPeerState {
            AccountPeerState(uuid: UUID(), nid: 123456789, name: "Test", platform: platform,
                             isSelf: local, online: status == .connectable, status: status,
                             managedMachine: .init(id: machine, onlineRole: role, lastSeen: seen, onlineUntil: until))
        }
        let device = peer()
        let encoded = try JSONEncoder().encode(device)
        let copy = try JSONDecoder().decode(AccountPeerState.self, from: encoded)
        precondition(copy == device && copy.status == .offline && !copy.online)
        let end = Date(timeIntervalSince1970: 107)
        precondition(copy.windowsServiceExpiry(at: now) == end)
        precondition(copy.windowsServiceExpiry(at: end.addingTimeInterval(-0.1)) == end)
        precondition(copy.windowsServiceExpiry(at: end) == nil)
        precondition(copy.desktopStatusLabel(at: end, fallback: "previous") == "previous")
        precondition(!copy.desktopStatusLabel(at: now, fallback: "previous").contains("previous"))
        precondition(peer(status: .connectable).desktopStatusLabel(at: now, fallback: "ready").hasPrefix("ready"))
        for unknown in [peer(nil), peer("host"), peer("other"), peer(until: nil), peer(seen: nil),
                        peer(seen: Int64.min, until: Int64.max), peer(until: 108), peer(until: 17),
                        peer(seen: 51), peer(platform: "macos"), peer(local: true)] {
            precondition(unknown.windowsServiceExpiry(at: now) == nil)
            precondition(unknown.desktopStatusLabel(at: now, fallback: "old") == "old")
        }
        let legacy = try JSONDecoder().decode(AccountPeerState.ManagedMachine.self,
                                               from: Data(#"{"id":"\#(machine)","onlineRole":"agent"}"#.utf8))
        precondition(legacy.onlineUntil == nil && legacy.lastSeen == nil)
        print("PASS Windows agent presence, expiry, legacy fields and independent desktop authorization")
    }
}
