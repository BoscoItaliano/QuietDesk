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
        do {
            try checkMailAvailability()
            try await checkAccountLineControls()
            if CommandLine.arguments.dropFirst().first != "--line-ui-only" { try await run() }
        } catch {
            print("FAIL account kernel process and desktop model: \(error.localizedDescription)")
            exit(1)
        }
    }

    private static func checkMailAvailability() throws {
        for (feature, reachable, expected) in [("", true, false), (",\"mailConfigured\":true", true, false),
                                               (",\"mailConfigured\":false", true, true), (",\"mailConfigured\":false", false, false)] {
            let json = """
            {"url":"","name":"","reachable":\(reachable),"pinned":false,"registration":"closed","webURL":"",
             "features":{"platformNetwork":false,"platformRelay":false,"idConnect":false,"personalLines":false\(feature)}}
            """
            let server = try JSONDecoder().decode(AccountServerState.self, from: Data(json.utf8))
            try check((server.mailUnavailableMessage != nil) == expected, "mail availability should reflect the reachable server")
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
        func process(_ name: String, key: Data, extraCaps: [String] = []) -> AccountKernelProcess {
            AccountKernelProcess(executable: wrapper, stateDirectory: work.appendingPathComponent(name, isDirectory: true),
                                 restartInterval: .milliseconds(80), testLoopback: true) {
                AccountKernelStart(storageKey: key, device: .init(name: name, platform: "macos", model: "Fixture",
                    appVersion: "0.7.3", osVersion: "14.0", caps: ["host", "viewer", "qdax1", "scope-full1"] + extraCaps),
                    defaultServer: "", foreground: true)
            }
        }
        let first = process("first", key: storage)
        let second = process("second", key: Data(repeating: 43, count: 32), extraCaps: ["dial-back1"])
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
        try check(peer.dialBack == true && model.snapshot?.devices.contains { $0.isSelf && $0.dialBack == nil } == true,
                  "The directory did not preserve which desktop advertised dial-back")
        print("PASS dial-back capability through the local account service and kernel")
        // Match a forwarded external port, which can differ from the desktop listener's port.
        let published = ReverseDirectOffer.Endpoint(host: "viewer.example.invalid", port: 15908)
        let alternate = ReverseDirectOffer.Endpoint(host: published.host, port: 5908)
        try await first.setHost(.init(sharing: true, port: 5908, udp: false, lan: []))
        try await second.setHost(.init(sharing: true, port: 5908, udp: false, lan: [],
                                       publicDirect: .init(ip: published.host, port: published.port)))
        let deadline = ContinuousClock.now + .seconds(15)
        while !(await first.matchesDialBackEndpoint(published, for: peer.uuid)) {
            if ContinuousClock.now > deadline { throw CheckFailure(text: "Published dial-back address did not reach the other desktop") }
            try await Task.sleep(for: .milliseconds(100))
        }
        let wrongPort = await first.matchesDialBackEndpoint(alternate, for: peer.uuid)
        let wrongDevice = await first.matchesDialBackEndpoint(published, for: UUID())
        try check(!wrongPort && !wrongDevice, "Dial-back accepted a different endpoint or a different account device")
        print("PASS only the authenticated device's published public port can receive a dial-back")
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
    private static func checkAccountLineControls() async throws {
        let account = AccountProfileState(id: UUID(), username: "fixture", displayName: "合成账号")
        let device = AccountLocalDeviceState(uuid: UUID(), nid: 123456789, name: "合成设备")
        let server = AccountServerState(url: "https://account.example.test", reachable: true)
        let running = AccountLineState(id: "ln_0123456789ab", kind: "headscale", name: "合成办公线路",
                                       enrollment: "shared_key", enabled: true, state: .running, ip: "100.64.0.2")
        let waiting = AccountLineState(id: "ln_0123456789ac", kind: "headscale", name: "合成网页登录线路",
                                       enrollment: "interactive", enabled: true, state: .needsLogin,
                                       controlURL: "https://lines.example.test")
        let initial = AccountStateSnapshot(rev: 1, phase: .loggedIn, server: server, account: account,
                                           device: device, lines: [running, waiting],
                                           platformRelays: [.init(id: "ra", name: "合成中继", state: "ready", enabled: true)])
        let loggedOut = AccountStateSnapshot(rev: 9, phase: .loggedOut, server: server, device: device)
        try check(AccountLinePresentation.showsLines(initial) && !AccountLinePresentation.showsLines(loggedOut),
                  "account lines appeared without a signed-in account")
        try check(AccountLinePresentation.canLogin(waiting) && !AccountLinePresentation.canLogin(running),
                  "the web login entry did not respect the interactive waiting state")
        try check(AccountLinePresentation.manualNodeHint(for: waiting, officialEnabled: false,
                  customControlURL: "https://LINES.example.test:443/") != nil,
                  "the same configured Headscale network was not identified")

        let bridge = LineFixture(initial)
        var opened: [URL] = []
        let model = AccountModel(bridge: bridge, remembersConfiguration: false, snapshot: initial, openAccountURL: {
            opened.append($0)
            return true
        })
        defer { model.stop() }
        model.setLineEnabled(running.id, enabled: false)
        try await until("the line toggle did not reflect the kernel snapshot") {
            model.snapshot?.lines.first?.enabled == false && !model.busy
        }
        let mutation = await bridge.lineMutations()
        try check(mutation == ["disabled:\(running.id)"], "line toggle did not send the expected typed command")

        model.setPlatformRelayEnabled("ra", enabled: false)
        try await until("the platform relay toggle did not reflect the kernel snapshot") {
            model.snapshot?.platformRelays?.first?.enabled == false && !model.busy
        }

        model.startLineLogin(running.id)
        model.startLineLogin(waiting.id)
        try await until("the login handoff did not wait for the kernel URL") {
            model.lineLogin?.lineID == waiting.id && !model.busy
        }
        try check(opened.isEmpty, "browser opened before the kernel provided a login URL")
        let authURL = "https://lines.example.test/authorize"
        let ready = AccountLineState(id: waiting.id, kind: waiting.kind, name: waiting.name, enrollment: waiting.enrollment,
                                     enabled: true, state: .needsLogin, authURL: authURL, controlURL: waiting.controlURL)
        await bridge.publish(.init(rev: 4, phase: .loggedIn, server: server, account: account, device: device, lines: [ready]))
        await model.refresh(force: true)
        await model.refresh(force: true)
        try check(opened.map(\.absoluteString) == [authURL] && model.lineLogin == nil,
                  "the fresh kernel URL was not opened exactly once")
        let requests = await bridge.lineMutations()
        try check(requests == ["disabled:\(running.id)", "relay:ra", "login:\(waiting.id)"],
                  "a line without an interactive waiting state received a login command")

        guard let pending = AccountLineLoginHandoff(lineID: waiting.id, snapshot: initial) else {
            throw CheckFailure(text: "eligible interactive line could not create a handoff")
        }
        let moved = AccountLineState(id: waiting.id, kind: waiting.kind, name: waiting.name, enrollment: waiting.enrollment,
                                     enabled: true, state: .needsLogin, authURL: "https://other.example.test/authorize",
                                     controlURL: "https://other.example.test")
        try check(pending.state(in: loggedOut) == .finished &&
                   pending.state(in: .init(rev: 5, phase: .loggedIn, server: server, account: account, device: device, lines: [moved])) == .finished,
                  "a stale handoff could open a URL after logout or line replacement")
        let diagnostic = DiagnosticRoute(control: .tailnet, media: .tailnetUDP, tailnetPath: "derp",
                                         accountLineName: running.name)
        let decoded = try JSONDecoder().decode(DiagnosticRoute.self, from: JSONEncoder().encode(diagnostic))
        try check(decoded.accountLineName == running.name && decoded.tailnetPath == "derp",
                  "the diagnostic route lost its measured account line and DERP path")

        let nodeA = AccountLineState(id: "pf_east", kind: "platform", name: "华东节点", nodeID: "east",
                                     enrollment: "managed", enabled: true, state: .running, ip: "100.64.1.2", latencyMs: 18)
        let nodeB = AccountLineState(id: "pf_west", kind: "platform", name: "美西节点", nodeID: "west",
                                     enrollment: "managed", enabled: true, state: .running, ip: "100.64.2.2", latencyMs: 120)
        let multi = AccountStateSnapshot(rev: 10, phase: .loggedIn, server: server, account: account, device: device,
                                         lines: [nodeA, nodeB], publicNetwork: AccountPublicNetworkState(mode: "auto"))
        await bridge.publish(multi)
        await model.refresh(force: true)
        model.setPublicNetworkMode("fixed", fixedNodeID: "east")
        try await until("public network mode did not update to fixed east") {
            model.snapshot?.publicNetwork?.mode == "fixed" && model.snapshot?.publicNetwork?.fixedNodeID == "east" && !model.busy
        }
        let allMutations = await bridge.lineMutations()
        try check(allMutations.last == "publicNetwork:fixed:east",
                  "setPublicNetworkMode did not send expected RPC: \(allMutations)")
        print("PASS account-line visibility, kernel toggle, public node mode, and one-shot interactive browser handoff")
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

private actor LineFixture: AccountKernelBridge {
    private struct Request: Decodable {
        struct Parameters: Decodable { let line: String?; let node: String?; let enabled: Bool?; let mode: String?; let fixedNodeID: String? }
        let id: UInt64
        let op: String
        let params: Parameters
    }
    private struct Reply<Result: Encodable>: Encodable {
        let id: UInt64
        let result: Result
    }
    private struct Acknowledgement: Encodable { let ok = true }
    private var snapshot: AccountStateSnapshot
    private var mutations: [String] = []

    init(_ snapshot: AccountStateSnapshot) { self.snapshot = snapshot }
    func publish(_ snapshot: AccountStateSnapshot) { self.snapshot = snapshot }
    func lineMutations() -> [String] { mutations }

    func request(_ json: Data) async throws -> Data {
        let request = try JSONDecoder().decode(Request.self, from: json)
        let encoder = JSONEncoder()
        if request.op == "account.state" {
            return try encoder.encode(Reply(id: request.id, result: snapshot))
        }
        if request.op == "account.publicNetwork.set" {
            let mode = request.params.mode ?? ""
            let fixed = request.params.fixedNodeID ?? ""
            mutations.append("publicNetwork:\(mode):\(fixed)")
            let updated = AccountPublicNetworkState(mode: mode.isEmpty ? "auto" : mode,
                                                    fixedNodeID: fixed.isEmpty ? nil : fixed,
                                                    override: !mode.isEmpty)
            snapshot = .init(rev: snapshot.rev + 1, phase: snapshot.phase, server: snapshot.server, account: snapshot.account,
                             device: snapshot.device, lines: snapshot.lines, publicNetwork: updated, platformRelays: snapshot.platformRelays)
            return try encoder.encode(Reply(id: request.id, result: updated))
        }
        if request.op == "account.platformRelay.setEnabled", let id = request.params.node,
           request.params.enabled == false, let node = snapshot.platformRelays?.first, node.id == id {
            mutations.append("relay:" + id)
            snapshot = .init(rev: snapshot.rev + 1, phase: snapshot.phase, server: snapshot.server, account: snapshot.account,
                             device: snapshot.device, lines: snapshot.lines, publicNetwork: snapshot.publicNetwork,
                             platformRelays: [.init(id: id, name: node.name, state: node.state, enabled: false)])
            return try encoder.encode(Reply(id: request.id, result: Acknowledgement()))
        }
        guard let id = request.params.line, let line = snapshot.lines.first(where: { $0.id == id }) else {
            throw AccountKernelError(code: "invalid", message: "Unexpected fixture request")
        }
        switch request.op {
        case "account.line.setEnabled" where request.params.enabled == false:
            mutations.append("disabled:" + id)
            let disabled = AccountLineState(id: id, kind: line.kind, name: line.name, enrollment: line.enrollment,
                                            enabled: false, state: .disabled)
            snapshot = .init(rev: snapshot.rev + 1, phase: snapshot.phase, server: snapshot.server, account: snapshot.account,
                             device: snapshot.device, lines: snapshot.lines.map { $0.id == id ? disabled : $0 },
                             platformRelays: snapshot.platformRelays)
        case "account.line.login":
            mutations.append("login:" + id)
        default:
            throw AccountKernelError(code: "invalid", message: "Unexpected fixture request")
        }
        return try encoder.encode(Reply(id: request.id, result: Acknowledgement()))
    }
}
