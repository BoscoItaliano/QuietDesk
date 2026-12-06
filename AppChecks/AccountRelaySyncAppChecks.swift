import AppKit
import Foundation
@testable import QuietDesk
import QuietDeskCore

@main
struct AccountRelaySyncAppChecks {
    private struct Ack: Decodable {}

    @MainActor static func main() async {
        do { try await run() }
        catch {
            print("FAIL macOS account relay sync: \(error.localizedDescription)")
            exit(1)
        }
    }

    @MainActor private static func run() async throws {
        let args = CommandLine.arguments
        guard args.count == 4, Bundle.main.bundleIdentifier == "local.quietdesk.account.wp36-relay-checks" else {
            throw RelaySyncCheckFailure("Missing isolated macOS relay-check bundle")
        }
        _ = NSApplication.shared
        let fixture = try RelaySyncLiveFixture(executable: URL(fileURLWithPath: args[2]))
        defer { fixture.stop() }
        let storage = URL(fileURLWithPath: args[3], isDirectory: true)
        let assistant = URL(fileURLWithPath: args[1])
        let stateKey = try PairingKey.generate().data
        let bridge = AccountKernelProcess(executable: assistant, stateDirectory: storage.appendingPathComponent("mac-state"), testLoopback: true) {
            .init(storageKey: stateKey, device: .init(name: "Synthetic synced relay", platform: "macos",
                model: "App Check", appVersion: "0.8.0", osVersion: "14.0", caps: ["viewer", "qdax1"]),
                defaultServer: "", foreground: true)
        }
        let account = AccountModel(bridge: bridge, remembersConfiguration: false)
        let services = DeskServices(account: account)
        let model = DeskModel(mode: .viewer, services: services)
        defer { account.stop() }
        let _: Ack = try await bridge.call("account.server.set",
            params: ["url": fixture.manifest.origin, "fingerprint": fixture.manifest.fingerprint])
        let _: Ack = try await bridge.call("account.login.password",
            params: ["username": fixture.manifest.username, "password": fixture.password])
        account.activate()
        let endpoint = try RelayEndpoint(address: fixture.manifest.endpoint)
        let backup = try RelayEndpoint(address: fixture.manifest.alternative)
        func node(_ endpoint: RelayEndpoint, in model: DeskModel) -> AccountRelayConfig? {
            model.accountRelayNodes.first { (try? $0.endpoint()) == endpoint }
        }
        let config = try await waitForRelaySync("the primary and backup account nodes in the macOS model") {
            node(backup, in: model) == nil ? nil : node(endpoint, in: model)
        }
        let plannedNodes = model.accountRelayNodes
        let plannedRevision = services.relayRouteRevision
        let sessionModel = DeskModel(mode: .viewer, services: services)
        guard sessionModel.accountRelayNodes == plannedNodes, services.relayRouteRevision == plannedRevision else {
            throw RelaySyncCheckFailure("Creating a session window invalidated a route with the same configuration")
        }
        guard Set(model.relayNodes) == [endpoint.address, backup.address], model.relayNodes.count == 2,
              model.manualRelayNodes.isEmpty,
              let credentials = try model.relayCredentials(for: endpoint), let reference = credentials.accountRelayID,
              credentials.leafPin != nil else { throw RelaySyncCheckFailure("The account relay was not published as a pinned read-only choice") }
        try await verifySyncedRelayEcho(endpoint: endpoint, credentials: credentials)

        let defaults = UserDefaults.standard
        let originalArguments = defaults.volatileDomain(forName: UserDefaults.argumentDomain)
        var duplicate = originalArguments
        duplicate["relayNodes"] = [endpoint.address]
        defaults.setVolatileDomain(duplicate, forName: UserDefaults.argumentDomain)
        model.reloadRelayConfiguration()
        guard model.relayNodes == [endpoint.address, backup.address], model.manualRelayNodes == [endpoint.address],
              node(endpoint, in: model) == nil, node(backup, in: model) != nil else {
            throw RelaySyncCheckFailure("A same-address manual setting did not take precedence")
        }
        defaults.setVolatileDomain(originalArguments, forName: UserDefaults.argumentDomain)
        model.reloadRelayConfiguration()

        try fixture.removeNode()
        _ = try await waitForRelaySync("the removed relay disappearing from the macOS model") {
            node(endpoint, in: model) == nil && node(endpoint, in: sessionModel) == nil ? true : nil
        }
        guard node(backup, in: model) != nil, node(backup, in: sessionModel) != nil else {
            throw RelaySyncCheckFailure("Removing one account relay also removed the backup relay")
        }
        guard services.relayRouteRevision != plannedRevision else {
            throw RelaySyncCheckFailure("Removing an account relay left an existing window's route plan current")
        }
        print("PASS relay route revisions survive a new window and expire when its account relay is removed")
        do {
            _ = try model.relayCredentials(for: endpoint, requiring: reference)
            throw RelaySyncCheckFailure("A saved reference still used the deleted account node")
        } catch is DeskError {}
        try fixture.restoreNode()
        _ = try await waitForRelaySync("the restored relay appearing") { node(endpoint, in: model) }
        account.logout()
        _ = try await waitForRelaySync("logout clearing all account relay choices") {
            account.snapshot?.phase == .loggedOut && model.accountRelayNodes.isEmpty ? true : nil
        }
        let preferenceText = String(describing: defaults.dictionaryRepresentation())
        guard !preferenceText.contains(config.accessKey) else {
            throw RelaySyncCheckFailure("An account relay credential entered macOS preferences")
        }
        print("PASS macOS read-only account relay, real access-key connection, manual precedence, deletion and logout")
    }
}
