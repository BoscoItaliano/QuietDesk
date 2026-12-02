import Foundation
import QuietDeskCore

@main
struct MobileAssistanceChecks {
    @MainActor
    static func main() async throws {
        let args = CommandLine.arguments
        guard args.count == 2, let library = ProcessInfo.processInfo.environment["QUIETDESK_ASSIST_GO_DYLIB"],
              let line = readLine(), let input = try JSONSerialization.jsonObject(with: Data(line.utf8)) as? [String: String],
              let url = input["url"], let pin = input["pin"], let user = input["user"], let password = input["password"] else {
            throw DeskError.invalid("Missing mobile fixture configuration")
        }
        let account = try MobileAccountManager(dylibPath: library, directory: URL(fileURLWithPath: args[1]),
                                               storageKey: Data(repeating: 0x28, count: 32))
        try await account.activate()
        _ = try await account.configureServer(url, fingerprint: pin)
        try await account.login(username: user, password: password)
        try await until { account.snapshot?.phase == .loggedIn }
        let viewer = MobileAssistance(account: account)
        viewer.start(code: input["code"])
        if input["code"] == nil {
            try await until { viewer.code != nil }
            emit(viewer.code!)
        }
        try await until { viewer.status == "等待求助者在现场同意观看" }
        viewer.stage.click(normX: 0.5, normY: 0.5)
        viewer.stage.tapKey(0)
        emit("waiting")
        if input["mode"] == "logout" {
            try await account.logout()
            try await until { !viewer.running }
            guard viewer.status == "账号已更改", viewer.stage.mailbox.takeLatest() == nil else {
                throw DeskError.invalid("Account logout did not discard the invitation")
            }
            emit("logout")
            return
        }
        if let mode = input["mode"], mode == "denial" || mode == "timeout" {
            try await until { !viewer.running }
            let expected = mode == "denial" ? "求助者拒绝了邀请" : "协助已过期"
            guard viewer.status == expected, viewer.stage.mailbox.takeLatest() == nil else {
                throw DeskError.invalid("The unsuccessful attempt changed media state")
            }
            if mode == "denial", let code = input["code"] {
                viewer.start(code: code)
                try await until { !viewer.running }
                guard !viewer.viewing, !viewer.stage.effectiveCanControl else {
                    throw DeskError.invalid("Reclaiming the same code reopened the denied assistance")
                }
            }
            emit(mode)
            return
        }
        try await until { viewer.viewing }
        guard viewer.stage.mailbox.takeLatest() != nil, !viewer.stage.effectiveCanControl else {
            throw DeskError.invalid("Expected the first frame in view-only mode")
        }
        viewer.stage.click(normX: 0.5, normY: 0.5)
        viewer.stage.tapKey(0)
        emit("viewing")
        if input["mode"] == "lease" {
            try await until { !viewer.running }
            guard viewer.status == "协助授权已过期", viewer.stage.mailbox.takeLatest() == nil else {
                throw DeskError.invalid("The stalled account poll did not expire the video lease")
            }
            emit("lease")
            return
        }

        try await until { viewer.stage.effectiveCanControl }
        viewer.stage.tapKey(0)
        emit("control")
        try await until { viewer.viewing && !viewer.stage.effectiveCanControl }
        viewer.stage.tapKey(0)
        emit("withdrawn")
        try await until { !viewer.running }
        guard !viewer.viewing, !viewer.stage.effectiveCanControl, viewer.stage.mailbox.takeLatest() == nil else {
            throw DeskError.invalid("The ended attempt retained media or input access")
        }
        emit("ended")
    }

    @MainActor
    private static func until(_ condition: () -> Bool) async throws {
        let deadline = ContinuousClock.now + .seconds(15)
        while !condition() {
            guard ContinuousClock.now < deadline else { throw DeskError.invalid("Mobile fixture timed out") }
            try await Task.sleep(for: .milliseconds(20))
        }
    }

    private static func emit(_ value: String) {
        guard let line = try? JSONEncoder().encode(value) else { return }
        FileHandle.standardOutput.write(line + Data([10]))
    }
}
