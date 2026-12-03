import CryptoKit
import Foundation

@main
enum BrandedAssistanceChecks {
    static func main() throws {
        let base = URL(fileURLWithPath: CommandLine.arguments[1], isDirectory: true)
        let one = try fixture(in: base, name: "Synthetic Alpha", host: "alpha.invalid")
        let two = try fixture(in: base, name: "Synthetic Beta", host: "beta.invalid")
        try require(try AssistBrand.load(resources: one.folder, trustData: one.trust)?.name == "Synthetic Alpha")
        try require(try AssistBrand.load(resources: two.folder, trustData: two.trust)?.origin.host == "beta.invalid")
        try rejects { _ = try AssistBrand.load(resources: one.folder, trustData: two.trust) }
        var mismatched = try JSONDecoder().decode([String: String].self, from: one.trust)
        mismatched["organizationId"] = UUID().uuidString.lowercased()
        let wrongOrganization = try JSONEncoder().encode(mismatched)
        try rejects { _ = try AssistBrand.load(resources: one.folder, trustData: wrongOrganization) }
        try rejects { _ = try AssistBrand.load(resources: one.folder, trustData: one.trust, now: .distantFuture) }
        try require(try AssistBrand.load(resources: base, trustData: nil) == nil)
        try rejects { _ = try AssistBrand.load(resources: base, trustData: one.trust) }

        let tampered = base.appending(path: "tampered")
        try FileManager.default.createDirectory(at: tampered, withIntermediateDirectories: true)
        var invalid = one.envelope
        var payload = Data(base64Encoded: invalid["payload"]!)!
        payload[payload.startIndex] ^= 1
        invalid["payload"] = payload.base64EncodedString()
        try JSONEncoder().encode(invalid).write(to: tampered.appending(path: "assist-brand.json"))
        try rejects { _ = try AssistBrand.load(resources: tampered, trustData: one.trust) }
        print("Two isolated Ed25519 configurations, tenant binding, tamper, expiry, missing manifests and default compatibility passed")
    }

    private static func fixture(in base: URL, name: String, host: String) throws
        -> (folder: URL, trust: Data, envelope: [String: String]) {
        let folder = base.appending(path: host)
        try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
        let org = UUID().uuidString.lowercased()
        let key = Curve25519.Signing.PrivateKey()
        let payload = try JSONSerialization.data(withJSONObject: [
            "version": 1, "organizationId": org,
            "serverId": "0123456789abcdef0123456789abcdef", "origin": "https://\(host)",
            "name": name, "profile": "view-only", "supportURL": "https://\(host)/help",
            "expiresAt": Int(Date().addingTimeInterval(3600).timeIntervalSince1970)
        ])
        let envelope = ["payload": payload.base64EncodedString(),
                        "signature": try key.signature(for: payload).base64EncodedString()]
        let trust = try JSONEncoder().encode(["organizationId": org,
            "publicKey": key.publicKey.rawRepresentation.base64EncodedString()])
        try JSONEncoder().encode(envelope).write(to: folder.appending(path: "assist-brand.json"))
        try trust.write(to: folder.appending(path: "trust.json"))
        return (folder, trust, envelope)
    }

    private static func require(_ expression: @autoclosure () throws -> Bool) throws {
        if try !expression() { throw UnexpectedResult() }
    }

    private static func rejects(_ body: () throws -> Void) throws {
        do { try body() } catch { return }
        throw UnexpectedResult()
    }

    private struct UnexpectedResult: Error {}
}
