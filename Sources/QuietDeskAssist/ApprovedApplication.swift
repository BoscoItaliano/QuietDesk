import AppKit
import QuietDeskCore
import Security

struct ApprovedApplication {
    let url: URL
    let bundleID: String
    private let codeHash: Data

    init(at candidate: URL) throws {
        let url = candidate.resolvingSymlinksInPath().standardizedFileURL
        guard url.isFileURL, url.pathExtension.lowercased() == "app",
              let properties = try? url.resourceValues(forKeys: [.volumeIsLocalKey, .isPackageKey]),
              properties.volumeIsLocal == true, properties.isPackage == true,
              let bundle = Bundle(url: url), let bundleID = bundle.bundleIdentifier,
              !bundleID.isEmpty, bundleID != Bundle.main.bundleIdentifier,
              bundle.object(forInfoDictionaryKey: "CFBundlePackageType") as? String == "APPL",
              bundle.object(forInfoDictionaryKey: "LSBackgroundOnly") as? Bool != true,
              bundle.object(forInfoDictionaryKey: "LSUIElement") as? Bool != true,
              let hash = Self.validatedHash(at: url) else {
            throw DeskError.invalid("请选择本机磁盘上签名有效、可显示普通窗口的 App")
        }
        self.url = url
        self.bundleID = bundleID
        self.codeHash = hash
    }

    func validateRegistration() throws {
        guard url.resolvingSymlinksInPath().path == url.path, Self.validatedHash(at: url) == codeHash else {
            throw DeskError.invalid("登记的 App 已移动、移除或变更，请重新登记")
        }
    }

    @MainActor
    func launch() async throws -> NSRunningApplication {
        try validateRegistration()
        try Task.checkCancellation()
        let app = try await NSWorkspace.shared.openApplication(at: url, configuration: .init())
        try Task.checkCancellation()
        try validateRunning(app)
        return app
    }

    func validateRunning(_ app: NSRunningApplication) throws {
        try validateRegistration()
        var code: SecCode?
        var requirement: SecRequirement?
        let hex = codeHash.map { String(format: "%02x", $0) }.joined()
        guard !app.isTerminated, app.bundleIdentifier == bundleID,
              app.bundleURL?.resolvingSymlinksInPath().standardizedFileURL.path == url.path,
              SecCodeCopyGuestWithAttributes(nil, [kSecGuestAttributePid as String: app.processIdentifier] as CFDictionary,
                                             [], &code) == errSecSuccess,
              let code,
              SecRequirementCreateWithString("cdhash H\"\(hex)\"" as CFString, [], &requirement) == errSecSuccess,
              let requirement, SecCodeCheckValidity(code, [], requirement) == errSecSuccess else {
            throw DeskError.invalid("打开的 App 已退出或身份和登记记录不一致，协助已结束")
        }
    }

    func matchesWindowOwner(bundleID: String?, pid: pid_t?, applicationPID: pid_t) -> Bool {
        bundleID == self.bundleID && pid == applicationPID
    }

    private static func validatedHash(at url: URL) -> Data? {
        var code: SecStaticCode?
        guard SecStaticCodeCreateWithPath(url as CFURL, [], &code) == errSecSuccess,
              let code, SecStaticCodeCheckValidity(code, [], nil) == errSecSuccess else { return nil }
        return hash(of: code)
    }

    private static func hash(of code: SecStaticCode) -> Data? {
        var info: CFDictionary?
        guard SecCodeCopySigningInformation(code, [], &info) == errSecSuccess,
              let info = info as? [String: Any] else { return nil }
        return info[kSecCodeInfoUnique as String] as? Data
    }
}
