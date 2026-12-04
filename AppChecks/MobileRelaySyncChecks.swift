import Foundation
import QuietDeskCore

@MainActor
func checkMobileRelaySync(rustLibrary: String, tailnetLibrary: String) async throws {
    guard let executable = ProcessInfo.processInfo.environment["QUIETDESK_MOBILE_ID_FIXTURE_BIN"] else {
        throw RelaySyncCheckFailure("Missing real account relay fixture")
    }
    let fixture = try RelaySyncLiveFixture(executable: URL(fileURLWithPath: executable))
    defer { fixture.stop() }
    let directory = URL(fileURLWithPath: NSTemporaryDirectory(), isDirectory: true)
        .appendingPathComponent("QuietDesk-relay-sync-" + UUID().uuidString, isDirectory: true)
    try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true,
                                            attributes: [.posixPermissions: 0o700])
    defer { try? FileManager.default.removeItem(at: directory) }
    let memory = InMemoryMobileRelaySecretStore()
    let store = MobileRelayStore(directory: directory.appendingPathComponent("settings"), secrets: memory)
    let account = try MobileAccountManager(dylibPath: tailnetLibrary, directory: directory.appendingPathComponent("account"),
                                            storageKey: PairingKey.generate().data)
    try await account.activate()
    _ = try await account.configureServer(fixture.manifest.origin, fingerprint: fixture.manifest.fingerprint)
    try await account.login(username: fixture.manifest.username, password: fixture.password)
    func refreshStore() async throws -> AccountStateSnapshot? {
        try await account.refresh()
        let snapshot = account.snapshot
        store.replaceAccountNodes(snapshot?.relayConfigs ?? [], scope: RelayAccountScope(snapshot))
        return snapshot
    }
    let primary = try RelayEndpoint(address: fixture.manifest.endpoint)
    let backup = try RelayEndpoint(address: fixture.manifest.alternative)
    let snapshot: AccountStateSnapshot = try await waitForRelaySync("the primary and backup iOS account relays") {
        guard let snapshot = try await refreshStore(), let configs = snapshot.relayConfigs,
              configs.contains(where: { $0.address == primary.address }),
              configs.contains(where: { $0.address == backup.address }) else { return nil }
        return snapshot
    }
    func checkAccountNode(for endpoint: RelayEndpoint, in snapshot: AccountStateSnapshot,
                          expectedPin: String? = nil) async throws -> RelayConfiguredCredentials {
        guard let config = snapshot.relayConfigs?.first(where: { $0.address == endpoint.address }),
              let scope = RelayAccountScope(snapshot), let record = store.node(for: endpoint),
              record.displayTitle.contains("来自账号"),
              record.accountRelayID == scope.reference(to: config.id),
              let credentials = try store.credentials(for: endpoint, requiring: record.accountRelayID),
              credentials.accountRelayID == record.accountRelayID,
              let pin = try RelayLeafPin(sha256: expectedPin ?? config.certSHA256),
              credentials.leafPin == pin, credentials.accessKey == (try PairingKey(code: config.accessKey)).data,
              memory.loadAccessKey(for: endpoint.credentialAccount) == nil else {
            throw RelaySyncCheckFailure("The mobile account node at \(endpoint.address) did not retain its scope, key and TLS pin")
        }
        try await verifySyncedRelayEcho(endpoint: endpoint, credentials: credentials)
        return credentials
    }
    let endpoint = primary
    let credentials = try await checkAccountNode(for: endpoint, in: snapshot, expectedPin: fixture.manifest.certSHA256)
    _ = try await checkAccountNode(for: backup, in: snapshot)
    guard let reference = credentials.accountRelayID else {
        throw RelaySyncCheckFailure("The primary relay is missing its account reference")
    }

    let manual = try PairingKey.generate()
    _ = try store.upsert(endpoint: endpoint, accessKeyHex: manual.code)
    guard store.nodes().filter({ $0.endpoint == endpoint }).count == 1,
          store.node(for: endpoint)?.accountRelayID == nil, store.node(for: backup)?.accountRelayID != nil,
          let unbound = try store.credentials(for: endpoint), unbound.accessKey == manual.data,
          unbound.leafPin == nil, unbound.accountRelayID == nil else {
        throw RelaySyncCheckFailure("The manual mobile relay did not take precedence")
    }
    guard let bound = try store.credentials(for: endpoint, requiring: reference),
          bound.accessKey == credentials.accessKey, bound.leafPin == credentials.leafPin,
          bound.accountRelayID == reference else {
        throw RelaySyncCheckFailure("The bound mobile relay did not retain its account key and TLS pin")
    }
    try await verifySyncedRelayEcho(endpoint: endpoint, credentials: bound)
    do {
        _ = try store.credentials(for: endpoint, requiring: reference + "-invalid")
        throw RelaySyncCheckFailure("A mismatched account reference fell back to the manual relay")
    } catch is DeskError {}
    let deviceStore = MobileDeviceStore(directory: directory.appendingPathComponent("records"), secrets: InMemoryMobileSecretStore())
    let pairing = try PairingKey.generate()
    let relay = try RelayConnectionInfo(endpoint: endpoint, deviceID: UUID(), strategy: .relay)
    let scopedRecord = try deviceStore.upsert(address: "", port: 5908, name: "Scoped relay", code: pairing.code,
                                               relay: relay, accountRelayID: reference)
    let editedRecord = try deviceStore.upsert(id: scopedRecord.id, address: "", port: 5908, name: "Renamed relay",
                                               code: pairing.code, relay: relay)
    guard editedRecord.accountRelayID == reference else {
        throw RelaySyncCheckFailure("Editing a same-address record removed the account relay scope")
    }
    try store.remove(endpoint)
    let persisted = try String(contentsOf: directory.appendingPathComponent("settings/relay_nodes.json"), encoding: .utf8)
    guard let configs = snapshot.relayConfigs, let scope = RelayAccountScope(snapshot),
          configs.allSatisfy({ !persisted.contains($0.accessKey) && !persisted.contains(scope.reference(to: $0.id)) }),
          memory.loadAccessKey(for: endpoint.credentialAccount) == nil else {
        throw RelaySyncCheckFailure("A synced relay entered mobile persistent settings")
    }

    let android = try AndroidNativeDylib(path: rustLibrary)
    let androidID = UUID()
    let host = try android.hostStart(["deviceName": "Synthetic synced Android", "deviceId": androidID.uuidString,
        "pairingCode": PairingKey.generate().code, "ownerKeyBase64": PairingKey.generate().data.base64EncodedString(),
        "port": 0, "allowEphemeralFallback": true, "storageDir": directory.appendingPathComponent("host").path])
    guard host["ok"] as? Bool == true, let handle = host["handle"] as? UInt64 else {
        throw RelaySyncCheckFailure("Could not start the Android relay test host")
    }
    defer { android.hostStop(handle) }
    let row = ["endpoint": endpoint.address, "accessKeyBase64": credentials.accessKey.base64EncodedString(),
               "pinnedCertSha256Hex": fixture.manifest.certSHA256, "peerAssist": "off"]
    let activated = try android.hostCommand(handle, ["cmd": "replaceRelays", "relays": [row]])
    guard activated["ok"] as? Bool == true else { throw RelaySyncCheckFailure("Android rejected the account relay update") }
    _ = try await waitForRelaySync("Android registering the new pinned relay") {
        let online = android.hostPollEvents(handle).contains {
            ($0["event"] as? String) == "relayStatus" && ($0["state"] as? String) == "online"
        }
        return online ? true : nil
    }

    try fixture.removeNode()
    _ = try await waitForRelaySync("the iOS removal notification") {
        let configs = try await refreshStore()?.relayConfigs ?? []
        return !configs.contains(where: { $0.address == primary.address })
            && store.node(for: primary) == nil && store.node(for: backup)?.accountRelayID != nil ? true : nil
    }
    do {
        _ = try store.credentials(for: endpoint, requiring: reference)
        throw RelaySyncCheckFailure("A withdrawn mobile relay reference remained usable")
    } catch is DeskError {}

    let retired = try android.hostCommand(handle, ["cmd": "replaceRelays", "relays": []])
    guard retired["ok"] as? Bool == true else { throw RelaySyncCheckFailure("Android did not clear the removed relay") }
    _ = try await waitForRelaySync("Android unregistering the removed relay") {
        let info = try await RelayNodeInspector.inspect(endpoint: endpoint,
            credential: .accessKey(credentials.accessKey), leafPin: credentials.leafPin,
            targetDeviceID: androidID, currentAppVersion: "0.7.3").get()
        return info.deviceOnline == false ? true : nil
    }

    try fixture.restoreNode()
    let restored: AccountStateSnapshot = try await waitForRelaySync("iOS receiving the restored primary relay") {
        guard let snapshot = try await refreshStore(),
              snapshot.relayConfigs?.contains(where: { $0.address == primary.address }) == true,
              store.node(for: primary)?.accountRelayID != nil,
              store.node(for: backup)?.accountRelayID != nil else { return nil }
        return snapshot
    }
    _ = try await checkAccountNode(for: primary, in: restored, expectedPin: fixture.manifest.certSHA256)
    try await account.logout()
    _ = try await refreshStore()
    guard store.nodes().isEmpty, account.snapshot?.phase == .loggedOut else {
        throw RelaySyncCheckFailure("Logout did not drop the mobile account relay list")
    }
    print("PASS iOS account relay echo and memory-only settings, Android live pinned relay registration and withdrawal")
}
