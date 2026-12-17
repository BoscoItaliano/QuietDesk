import AppKit
import Combine
import Security
import ServiceManagement
import SystemConfiguration
import QuietDeskCore

struct ManagedMacDesktop: Equatable {
    enum Session: Equatable {
        case switchedOut, waitingForUnlock, foreground
    }

    let session: Session
    let screenRecording: Bool
    let accessibility: Bool

    var permitsSharing: Bool { session == .foreground && screenRecording }
    var permitsControl: Bool { permitsSharing && accessibility }

    @MainActor
    static func currentSession(switchedOut: Bool) -> Session {
        let console = SCDynamicStoreCopyConsoleUser(nil, nil, nil) as String?
        let session = CGSessionCopyCurrentDictionary() as? [String: Any]
        let onConsole = session?["kCGSSessionOnConsoleKey"] as? Bool ?? false
        let ownUser = console == NSUserName()
        if switchedOut || (console != nil && console != "loginwindow" && !ownUser) { return .switchedOut }
        guard ownUser, onConsole, session?["kCGSSessionLoginDoneKey"] as? Bool == true,
              !ScreenLockState.isLocked(session) else { return .waitingForUnlock }
        return .foreground
    }
}

struct ManagedMacRecovery {
    private(set) var waiting = false

    mutating func suspend(resume: Bool) { waiting = waiting || resume }

    mutating func consume(ifReady ready: Bool) -> Bool {
        guard waiting, ready else { return false }
        waiting = false
        return true
    }

    mutating func cancel() { waiting = false }
}

@MainActor
final class ManagedMacLifecycle: ObservableObject {
    private static let preference = "managedMacLoginRecovery"
    static let signatureChecks = SecCSFlags(rawValue: UInt32(kSecCSCheckAllArchitectures | kSecCSCheckNestedCode
                                                             | kSecCSStrictValidate))
    private let service = SMAppService.daemon(plistName: "local.quietdesk.managed-mac.plist")
    private var switchedOut = false
    private var observers: [(NotificationCenter, NSObjectProtocol)] = []
    private var sampling: Task<Void, Never>?
    private var changed: (() -> Void)?
    @Published private(set) var recoveryEnabled = UserDefaults.standard.bool(forKey: preference)
    @Published private(set) var serviceStatus: SMAppService.Status = .notFound
    @Published private(set) var desktop: ManagedMacDesktop?
    @Published private(set) var error: String?

    var currentSession: ManagedMacDesktop.Session { ManagedMacDesktop.currentSession(switchedOut: switchedOut) }
    var permitsSharing: Bool { currentSession == .foreground && CGPreflightScreenCaptureAccess() }

    func observe(_ changed: @escaping () -> Void) {
        guard sampling == nil else { return }
        self.changed = changed
        let workspace = NSWorkspace.shared.notificationCenter
        for (name, inactive) in [(NSWorkspace.sessionDidResignActiveNotification, true),
                                 (NSWorkspace.sessionDidBecomeActiveNotification, false)] {
            observers.append((workspace, workspace.addObserver(forName: name, object: nil, queue: .main) { [weak self] _ in
                MainActor.assumeIsolated {
                    self?.switchedOut = inactive
                    self?.refresh()
                }
            }))
        }
        let distributed = DistributedNotificationCenter.default()
        for name in ["com.apple.screenIsLocked", "com.apple.screenIsUnlocked"] {
            observers.append((distributed, distributed.addObserver(forName: Notification.Name(name), object: nil, queue: .main) { [weak self] _ in
                MainActor.assumeIsolated { self?.refresh() }
            }))
        }
        refresh()
        sampling = Task { [weak self] in
            while !Task.isCancelled {
                do { try await Task.sleep(for: .seconds(1)) } catch { return }
                self?.refresh()
            }
        }
    }

    deinit {
        sampling?.cancel()
        for (center, token) in observers { center.removeObserver(token) }
    }

    func setRecoveryEnabled(_ enabled: Bool) {
        recoveryEnabled = enabled
        UserDefaults.standard.set(enabled, forKey: Self.preference)
        refresh()
    }

    func refresh() {
        let status = service.status
        if status != serviceStatus { serviceStatus = status }
        let next = recoveryEnabled ? ManagedMacDesktop(session: currentSession,
            screenRecording: CGPreflightScreenCaptureAccess(), accessibility: AXIsProcessTrusted()) : nil
        if next != desktop {
            desktop = next
            changed?()
        }
    }

    func setServiceEnabled(_ enabled: Bool) {
        error = nil
        do {
            try Self.changeService(enabled, from: service.status, register: {
                try Self.checkInstallation()
                try service.register()
            }, unregister: {
                try service.unregister()
            })
        } catch let failure where enabled && !securing && failure.localizedDescription == Self.ownership.localizedDescription {
            securing = true
            Task {
                let secured = await Self.secureInstallation()
                securing = false
                if secured { setServiceEnabled(true) }
                else { error = Self.ownership.localizedDescription }
            }
        } catch {
            // Registration that only awaits approval in System Settings is reported by the status.
            if !enabled || service.status != .requiresApproval { self.error = error.localizedDescription }
        }
        refresh()
    }

    private var securing = false
    private static let ownership = DeskError.invalid("受管服务需要管理员所有且仅管理员可修改的应用安装")

    /// Asks for an administrator and hands the installed app to root. Returns false when cancelled or failed.
    private static func secureInstallation() async -> Bool {
        let bundle = "/Applications/QuietDesk.app"
        guard Bundle.main.bundleURL.standardizedFileURL.path == bundle,
              (try? FileManager.default.attributesOfItem(atPath: bundle))?[.type] as? FileAttributeType == .typeDirectory else { return false }
        let script = "do shell script \"/usr/sbin/chown -RP root:wheel '\(bundle)' && /bin/chmod -R go-w '\(bundle)'\" "
            + "with prompt \"QuietDesk 需要将应用安装改为仅管理员可修改，才能登记机器心跳服务。\" with administrator privileges"
        return await Task.detached {
            let process = Process()
            process.executableURL = URL(fileURLWithPath: "/usr/bin/osascript")
            process.arguments = ["-e", script]
            process.standardOutput = FileHandle.nullDevice
            process.standardError = FileHandle.nullDevice
            guard (try? process.run()) != nil else { return false }
            process.waitUntilExit()
            return process.terminationStatus == 0
        }.value
    }

    static func changeService(_ enabled: Bool, from status: SMAppService.Status,
                              register: () throws -> Void, unregister: () throws -> Void) throws {
        switch (enabled, status) {
        case (true, .enabled), (true, .requiresApproval), (false, .notRegistered), (false, .notFound):
            return
        case (true, _): try register()
        case (false, _): try unregister()
        }
    }

    private static func checkInstallation() throws {
        let bundle = Bundle.main.bundleURL.standardizedFileURL
        guard bundle.path == "/Applications/QuietDesk.app" else {
            throw DeskError.invalid("请由管理员将受管版本安装到 /Applications/QuietDesk.app")
        }
        // The root executable and its launchd configuration must be outside standard-user write access.
        for path in ["", "Contents", "Contents/Library", "Contents/Library/LaunchDaemons",
                     "Contents/Library/LaunchDaemons/local.quietdesk.managed-mac.plist",
                     "Contents/Helpers", "Contents/Helpers/QuietDeskManagedMac"] {
            let url = path.isEmpty ? bundle : bundle.appendingPathComponent(path)
            let attributes = try FileManager.default.attributesOfItem(atPath: url.path)
            guard attributes[.type] as? FileAttributeType != .typeSymbolicLink,
                  attributes[.ownerAccountID] as? Int == 0,
                  let mode = attributes[.posixPermissions] as? Int, mode & 0o022 == 0 else {
                throw ownership
            }
        }
        // Any intact signature is accepted; the administrator's approval covers who signed it.
        var code: SecStaticCode?
        guard SecStaticCodeCreateWithPath(bundle as CFURL, [], &code) == errSecSuccess, let code,
              SecStaticCodeCheckValidity(code, signatureChecks, nil) == errSecSuccess else {
            throw DeskError.invalid("受管服务需要有效且未被改动的应用签名")
        }
    }
}
