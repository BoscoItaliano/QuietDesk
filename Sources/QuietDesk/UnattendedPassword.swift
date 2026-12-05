import AppKit
import CommonCrypto
import CryptoKit
import Foundation
import QuietDeskCore
import Security

@MainActor
final class UnattendedPassword {
    struct Policy: Codable {
        let salt: Data
        let verifier: Data
        let expiresAt: Date?
        /// Account devices that already entered this password; a new password starts with none.
        var remembered: [UUID]?

        func remembers(_ peer: UUID) -> Bool { remembered?.contains(peer) == true }

        func isCurrent(at now: Date = Date()) -> Bool {
            expiresAt.map { $0 > now } ?? true
        }
    }

    static let shared = UnattendedPassword()
    private var failures: [UUID: [Date]] = [:]
    private var allFailures: [Date] = []
    private let interval: TimeInterval = 300

    static func valid(_ pin: String) -> Bool {
        pin.utf8.count == 6 && pin.utf8.allSatisfy { (48...57).contains($0) }
    }

    func load(_ owner: AccountInstallationBinding) throws -> Policy? {
        var query = try key(owner)
        query[kSecReturnData as String] = true
        query[kSecMatchLimit as String] = kSecMatchLimitOne
        var result: CFTypeRef?
        let status = SecItemCopyMatching(query as CFDictionary, &result)
        if status == errSecItemNotFound { return nil }
        guard status == errSecSuccess, let data = result as? Data else { throw Self.storageError }
        let policy = try JSONDecoder().decode(Policy.self, from: data)
        guard policy.salt.count == 32, policy.verifier.count == 32 else { throw Self.storageError }
        return policy
    }

    func save(_ pin: String, expiresAt: Date?, for owner: AccountInstallationBinding) throws {
        guard Self.valid(pin), expiresAt.map({ $0 > Date() }) ?? true else {
            throw DeskError.invalid(QuietDeskText.text("请输入六位安全密码和有效的到期时间"))
        }
        var salt = Data(count: 32)
        guard salt.withUnsafeMutableBytes({ SecRandomCopyBytes(kSecRandomDefault, $0.count, $0.baseAddress!) }) == errSecSuccess else {
            throw Self.storageError
        }
        try store(Policy(salt: salt, verifier: try Self.derive(pin, salt: salt), expiresAt: expiresAt), for: owner)
    }

    /// Lets `peer` reconnect without the password for as long as this password stays set.
    func remember(_ peer: UUID, policy: Policy, for owner: AccountInstallationBinding) throws {
        guard var stored = try load(owner), stored.salt == policy.salt, stored.verifier == policy.verifier,
              !stored.remembers(peer) else { return }
        stored.remembered = Array(((stored.remembered ?? []) + [peer]).suffix(Self.rememberedLimit))
        try store(stored, for: owner)
    }

    static let rememberedLimit = 64

    private func store(_ policy: Policy, for owner: AccountInstallationBinding) throws {
        let query = try key(owner)
        let value: [String: Any] = [kSecValueData as String: try JSONEncoder().encode(policy)]
        var status = SecItemUpdate(query as CFDictionary, value as CFDictionary)
        if status == errSecItemNotFound {
            status = SecItemAdd(query.merging(value) { _, new in new } as CFDictionary, nil)
        }
        guard status == errSecSuccess else { throw Self.storageError }
    }

    func remove(_ owner: AccountInstallationBinding) throws {
        let status = SecItemDelete(try key(owner) as CFDictionary)
        guard status == errSecSuccess || status == errSecItemNotFound else { throw Self.storageError }
    }

    func verify(_ pin: String, peer: UUID, policy: Policy, now: Date = Date()) throws -> String? {
        guard policy.isCurrent(at: now) else { return "denied" }
        let cutoff = now.addingTimeInterval(-interval)
        allFailures.removeAll { $0 <= cutoff }
        failures = failures.compactMapValues { attempts in
            let recent = attempts.filter { $0 > cutoff }
            return recent.isEmpty ? nil : recent
        }
        if (failures[peer]?.count ?? 0) >= 5 { return "unattended_pin_locked" }
        // A device that already proved the password is not guessing, so other devices' failures do not lock it out.
        if pin.isEmpty, policy.remembers(peer) { return nil }
        if allFailures.count >= 12 { return "unattended_pin_locked" }
        if pin.isEmpty { return "unattended_pin_required" }
        if Self.valid(pin), try Self.matches(pin, policy: policy) { return nil }
        allFailures.append(now)
        failures[peer, default: []].append(now)
        return allFailures.count >= 12 || failures[peer, default: []].count >= 5 ? "unattended_pin_locked" : "unattended_pin_invalid"
    }

    private static func matches(_ pin: String, policy: Policy) throws -> Bool {
        let candidate = try derive(pin, salt: policy.salt)
        let key = SymmetricKey(data: policy.verifier)
        let message = Data("QuietDesk unattended password v1".utf8)
        let proof = HMAC<SHA256>.authenticationCode(for: message, using: SymmetricKey(data: candidate))
        return HMAC<SHA256>.isValidAuthenticationCode(proof, authenticating: message, using: key)
    }

    static func derive(_ pin: String, salt: Data) throws -> Data {
        var output = Data(count: 32)
        let status = output.withUnsafeMutableBytes { out in
            salt.withUnsafeBytes { salt in
                pin.withCString {
                    CCKeyDerivationPBKDF(CCPBKDFAlgorithm(kCCPBKDF2), $0, pin.utf8.count,
                                         salt.bindMemory(to: UInt8.self).baseAddress, salt.count,
                                         CCPseudoRandomAlgorithm(kCCPRFHmacAlgSHA256), 600_000,
                                         out.bindMemory(to: UInt8.self).baseAddress, out.count)
                }
            }
        }
        guard status == kCCSuccess else { throw storageError }
        return output
    }

    private func key(_ owner: AccountInstallationBinding) throws -> [String: Any] {
        let identifier = SHA256.hash(data: try JSONEncoder.sorted.encode(owner))
        return [kSecClass as String: kSecClassGenericPassword,
                kSecAttrService as String: (Bundle.main.bundleIdentifier ?? "QuietDesk") + ".unattended-v1",
                kSecAttrAccount as String: Data(identifier).base64EncodedString()]
    }

    private static var storageError: DeskError { .invalid(QuietDeskText.text("无法访问无人值守钥匙串设置")) }
}

private extension JSONEncoder {
    static var sorted: JSONEncoder {
        let encoder = JSONEncoder()
        encoder.outputFormatting = .sortedKeys
        return encoder
    }
}

@MainActor
enum UnattendedPasswordPrompt {
    static func request(device: String, incorrect: Bool) async -> String? {
        var title = incorrect ? "无人值守安全密码不正确" : "输入无人值守安全密码"
        while !Task.isCancelled {
            guard let pin = await request(device: device, title: title) else { return nil }
            if UnattendedPassword.valid(pin) { return pin }
            title = "请输入六位安全密码"
        }
        return nil
    }

    static func showLockout(device: String) async {
        let alert = NSAlert()
        alert.messageText = QuietDeskText.text("无人值守尝试过多，请稍后再试")
        alert.informativeText = device
        _ = await present(alert)
    }

    private static func request(device: String, title: String) async -> String? {
        let alert = NSAlert()
        alert.messageText = QuietDeskText.text(title)
        alert.informativeText = device
        alert.addButton(withTitle: QuietDeskText.text("连接"))
        alert.addButton(withTitle: QuietDeskText.text("取消"))
        let field = NSSecureTextField(frame: NSRect(x: 0, y: 0, width: 230, height: 24))
        field.placeholderString = QuietDeskText.text("六位安全密码")
        field.setAccessibilityLabel(field.placeholderString)
        alert.accessoryView = field
        alert.window.initialFirstResponder = field
        let response = await present(alert)
        let pin = field.stringValue
        field.stringValue = ""
        guard !Task.isCancelled, response == .alertFirstButtonReturn else { return nil }
        return pin
    }

    private static func present(_ alert: NSAlert) async -> NSApplication.ModalResponse {
        guard !Task.isCancelled else { return .cancel }
        if let window = NSApp.keyWindow, window.attachedSheet == nil {
            return await withTaskCancellationHandler {
                await alert.beginSheetModal(for: window)
            } onCancel: {
                Task { @MainActor in
                    if alert.window.sheetParent === window { window.endSheet(alert.window, returnCode: .cancel) }
                }
            }
        } else {
            return alert.runModal()
        }
    }
}
