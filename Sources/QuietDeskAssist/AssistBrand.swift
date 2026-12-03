import CryptoKit
import Foundation
import ImageIO

struct AssistBrand: Decodable {
    let version: Int
    let organizationId: String
    let serverId: String
    let origin: URL
    let name: String
    let supportURL: URL?
    let logoPNG: Data?
    let profile: Profile
    let expiresAt: Int64

    enum Profile: String, Decodable {
        case viewOnly = "view-only"
        case viewAndControl = "view-and-control"
    }

    private struct Trust: Decodable {
        let organizationId: String
        let publicKey: Data
    }

    private struct Envelope: Decodable {
        let payload: Data
        let signature: Data
    }

    static func load(resources: URL, trustData: Data?, now: Date = Date()) throws -> AssistBrand? {
        func read(_ name: String) throws -> Data? {
            let url = resources.appending(path: name)
            do {
                let handle = try FileHandle(forReadingFrom: url)
                defer { try? handle.close() }
                let bytes = try handle.read(upToCount: 48 * 1024 + 1) ?? Data()
                guard bytes.count <= 48 * 1024 else { throw Invalid() }
                return bytes
            } catch let error as CocoaError where error.code == .fileNoSuchFile || error.code == .fileReadNoSuchFile {
                return nil
            }
        }
        let manifest = try read("assist-brand.json")
        let anchor = trustData
        if manifest == nil && anchor == nil { return nil }
        guard let manifest, let anchor else { throw Invalid() }

        let decoder = JSONDecoder()
        let trust = try decoder.decode(Trust.self, from: anchor)
        let envelope = try decoder.decode(Envelope.self, from: manifest)
        let key = try Curve25519.Signing.PublicKey(rawRepresentation: trust.publicKey)
        guard key.isValidSignature(envelope.signature, for: envelope.payload) else { throw Invalid() }
        let brand = try decoder.decode(Self.self, from: envelope.payload)
        guard brand.version == 1, brand.organizationId == trust.organizationId,
              UUID(uuidString: brand.organizationId)?.uuidString.lowercased() == brand.organizationId,
              brand.serverId.utf8.count == 32, brand.serverId.allSatisfy({ "0123456789abcdef".contains($0) }),
              brand.expiresAt > Int64(now.timeIntervalSince1970),
              validURL(brand.origin, origin: true),
              brand.supportURL.map({ validURL($0, origin: false) }) ?? true,
              (1...48).contains(brand.name.count),
              !brand.name.unicodeScalars.contains(where: { [.control, .format, .lineSeparator, .paragraphSeparator].contains($0.properties.generalCategory) }),
              brand.logoPNG == nil || brand.logo != nil
        else { throw Invalid() }
        return brand
    }

    var logo: CGImage? {
        guard let logoPNG, logoPNG.count <= 24 * 1024,
              let source = CGImageSourceCreateWithData(logoPNG as CFData, nil),
              CGImageSourceGetType(source) as String? == "public.png",
              CGImageSourceGetCount(source) == 1,
              let properties = CGImageSourceCopyPropertiesAtIndex(source, 0, nil) as? [CFString: Any],
              let width = properties[kCGImagePropertyPixelWidth] as? Int, (1...256).contains(width),
              let height = properties[kCGImagePropertyPixelHeight] as? Int, (1...256).contains(height)
        else { return nil }
        return CGImageSourceCreateImageAtIndex(source, 0, nil)
    }

    private static func validURL(_ url: URL, origin: Bool) -> Bool {
        guard let parts = URLComponents(url: url, resolvingAgainstBaseURL: false),
              parts.scheme == "https", let host = parts.host, !host.isEmpty,
              parts.user == nil, parts.password == nil, parts.fragment == nil,
              !origin || (parts.percentEncodedPath.isEmpty && parts.percentEncodedQuery == nil)
        else { return false }
        return true
    }

    static var packagedTrust: Data? {
        #if ASSIST_BRANDED_BUILD
        Data(base64Encoded: packagedAssistTrust)
        #else
        nil
        #endif
    }

    struct Invalid: Error {}
}
