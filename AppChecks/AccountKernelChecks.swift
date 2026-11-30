import Darwin
import Foundation
import QuietDeskCore

@main
struct AccountKernelChecks {
    private struct Empty: Encodable {}
    private struct Credentials: Encodable { let username: String; let password: String }
    private struct Accepted: Decodable { let accepted: Bool }
    private struct OK: Decodable { let ok: Bool }
    private struct CodeRequest: Encodable { let url: String }
    private struct ServerReply: Decodable { let needsPin: Bool }

    @MainActor
    static func main() async {
        do { try await run() }
        catch {
            print("FAIL account kernel process and desktop model: \(error.localizedDescription)")
            exit(1)
        }
    }

    @MainActor
    private static func run() async throws {
        let arguments = CommandLine.arguments
        try check(arguments.count == 5, "missing fixture configuration")
        let wrapper = URL(fileURLWithPath: arguments[1])
        let work = URL(fileURLWithPath: arguments[2], isDirectory: true)
        let writableFixture = work.appendingPathComponent("helper-pids")
        let origin = arguments[3]
        let username = arguments[4]
        guard let password = readLine(), !password.isEmpty else { throw CheckFailure(text: "missing isolated password") }
        let storage = Data(repeating: 42, count: 32)
        let fixtureSuite = "local.quietdesk.checks.account.\(UUID().uuidString)"
        guard let defaults = UserDefaults(suiteName: fixtureSuite) else { throw CheckFailure(text: "isolated preferences unavailable") }
        defer { defaults.removePersistentDomain(forName: fixtureSuite) }
        func process(_ name: String, key: Data) -> AccountKernelProcess {
            AccountKernelProcess(executable: wrapper, stateDirectory: work.appendingPathComponent(name, isDirectory: true),
                                 restartInterval: .milliseconds(80), testLoopback: true) {
                AccountKernelStart(storageKey: key, device: .init(name: name, platform: "macos", model: "Fixture",
                    appVersion: "0.7.3", osVersion: "14.0", caps: ["host", "viewer", "qdax1", "scope-full1"]),
                    defaultServer: "", foreground: true)
            }
        }
        let first = process("first", key: storage)
        let second = process("second", key: Data(repeating: 43, count: 32))
        let model = AccountModel(bridge: first, preferences: defaults)
        model.startIfConfigured()
        let spawned = try? String(contentsOf: writableFixture, encoding: .utf8)
        try check(!model.active && (spawned?.isEmpty ?? true), "unconfigured startup spawned an account helper")
        print("PASS unconfigured desktop startup creates no account helper")
        model.activate()
        try await until("account model did not start") { model.snapshot != nil }
        model.setServer(origin)
        try await until("account server was not configured") { model.snapshot?.server.url == origin }
        try check(model.pendingPin == nil, "test loopback unexpectedly required a pin")
        model.login(username: username, password: password, totp: "")
        try await until("desktop login did not finish") { model.isLoggedIn }
        let _: ServerReply = try await second.call("account.server.set", params: CodeRequest(url: origin))
        let _: Accepted = try await second.call("account.login.password", params: Credentials(username: username, password: password))
        try await until("directory did not show the second desktop") { model.snapshot?.devices.count == 2 }
        guard let peer = model.snapshot?.devices.first(where: { !$0.isSelf }) else {
            throw CheckFailure(text: "second device was not identified")
        }
        model.rename(peer.uuid, to: "Renamed Fixture")
        try await until("rename did not reach the directory") {
            model.snapshot?.devices.contains(where: { $0.uuid == peer.uuid && $0.name == "Renamed Fixture" }) == true
        }
        model.remove(peer.uuid)
        try await until("removed device remains in directory") {
            model.snapshot?.devices.contains(where: { $0.uuid == peer.uuid }) == false
        }
        print("PASS actual desktop account service login, directory, rename and removal")

        let logged = try String(contentsOf: writableFixture, encoding: .utf8)
        guard let firstPID = logged.split(separator: "\n").first.flatMap({ Int32($0) }) else {
            throw CheckFailure(text: "fixture helper PID was not captured")
        }
        try check(kill(firstPID, SIGKILL) == 0, "could not terminate the disposable account helper")
        try await until("desktop helper did not restart and restore its account") {
            let lines = (try? String(contentsOf: writableFixture, encoding: .utf8))?.split(separator: "\n")
            return (lines?.count ?? 0) >= 3 && model.isLoggedIn && model.transportError == nil
        }
        model.logout()
        try await until("desktop logout did not clear its account") { model.snapshot?.phase == .loggedOut }
        try check(model.snapshot?.server.url == origin, "logout lost the configured server")
        try check(!defaults.dictionaryRepresentation().values.contains { value in
            value as? String == storage.base64EncodedString() || (value as? Data) == storage
        }, "storage key leaked to preferences")
        model.stop()
        await first.stop()
        await second.stop()
        print("PASS crashed helper restarted, account restored and logout cleared only account state")
    }

    @MainActor
    private static func until(_ failure: String, condition: () -> Bool) async throws {
        let clock = ContinuousClock()
        let deadline = clock.now.advanced(by: .seconds(14))
        while !condition() && clock.now < deadline { try await Task.sleep(for: .milliseconds(50)) }
        try check(condition(), failure)
    }

    private static func check(_ condition: Bool, _ message: String) throws {
        if !condition { throw CheckFailure(text: message) }
    }

    private struct CheckFailure: LocalizedError {
        let text: String
        var errorDescription: String? { text }
    }
}
