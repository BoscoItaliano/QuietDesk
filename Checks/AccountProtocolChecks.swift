import Foundation
import QuietDeskCore

func runAccountProtocolChecks() {
    run("Account addresses use a canonical nine-digit ID and stay out of invitations") {
        let address = try AccountAddress.parsed("QD:123-456 789")
        try check(address?.nid == 123456789 && address?.canonicalAddress == "qd:123456789"
                  && address?.displayName == "123 456 789", "Account address did not round trip")
        try check(try AccountAddress.parsed("tailscale:100.64.0.1") == nil, "Tailnet address matched the account prefix")
        try rejects("Accepted an account ID with a leading zero") { _ = try AccountAddress.parsed("qd:023456789") }
        try rejects("Accepted an account ID containing non-ASCII digits") { _ = try AccountAddress.parsed("qd:12345678９") }
        let key = try PairingKey.generate()
        try rejects("Included an account address in an invitation") {
            _ = try ConnectionInvitation(address: "qd:123456789", port: 5908, key: key)
        }
    }

    run("Account credentials cross the bridge with padded Base64, UUID and scope") {
        let id = UUID()
        let bytes = Data(repeating: 0xf1, count: 32)
        let credential = try AccountSessionCredential(id: id, key: bytes, scope: .full, exp: 2000000000, persistent: false)
        let encoded = try JSONEncoder().encode(credential)
        let fields = try JSONSerialization.jsonObject(with: encoded) as? [String: Any]
        let encodedKey = fields?["key"] as? String
        try check(encodedKey == bytes.base64EncodedString() && encodedKey?.hasSuffix("=") == true,
                  "Account credential did not use padded Base64")
        try check(fields?["id"] as? String == id.uuidString.lowercased(), "Account credential did not encode a canonical UUID")
        try check(try JSONDecoder().decode(AccountSessionCredential.self, from: encoded) == credential,
                  "Account credential did not round trip")
        let key = credential.pairingKey
        try check(key.scope == .full && key.approvedConnectionID == id && key.data == bytes, "Account key lost scope or identity")
        let legacy = try PairingKey.generate()
        try check(legacy.approvedConnectionID == nil && ApprovedConnectionCredential(id: UUID(), key: legacy).scope == .desktop,
                  "Legacy key or approval defaults changed")
    }
}
