import Foundation
import Network
import QuietDeskCore

@MainActor
func checkAndroidAccountHost(rustLibrary: String, tailnetLibrary: String, packets: [VideoPacket]) async throws {
    let env = ProcessInfo.processInfo.environment
    guard let server = env["QUIETDESK_MOBILE_ACCOUNT_URL"], let pin = env["QUIETDESK_MOBILE_ACCOUNT_FINGERPRINT"],
          let username = env["QUIETDESK_MOBILE_ACCOUNT_USERNAME"], let password = env["QUIETDESK_MOBILE_ACCOUNT_PASSWORD"]
    else { throw MobileCheckFailure("Missing isolated account server configuration") }

    let root = FileManager.default.temporaryDirectory.appendingPathComponent("android-account-host-\(UUID().uuidString)")
    try FileManager.default.createDirectory(at: root, withIntermediateDirectories: true)
    defer { try? FileManager.default.removeItem(at: root) }

    let android = try AndroidNativeDylib(path: rustLibrary)
    let loaded = try android.tailnetCommand(["op": "setLibraryPath", "path": tailnetLibrary])
    try require(loaded["ok"] as? Bool == true, "Android did not load the isolated Go account kernel")
    let _: AndroidHostAcknowledgement = try await android.call("account.start", params: AndroidHostAccountStart(
        stateDir: root.appendingPathComponent("host-account").path, storageKey: PairingKey.generate().data
    ))
    defer { closeAndroidFixtureAccount(android) }

    let config: [String: Any] = [
        "deviceName": "Android account host fixture",
        "deviceId": UUID().uuidString,
        "accountSharing": true,
        "pairingCode": "",
        "port": 0,
        "screenWidth": 320,
        "screenHeight": 240,
        "allowControl": false,
        "audioEnabled": false,
        "clipboardEnabled": false,
        "storageDir": root.appendingPathComponent("host-clipboard").path
    ]
    let loggedOutStart = try android.hostStart(config)
    if let unexpected = (loggedOutStart["handle"] as? NSNumber)?.uint64Value { android.hostStop(unexpected) }
    try require(loggedOutStart["ok"] as? Bool == false, "Logged-out Android accepted sharing without a pairing code")

    let _: MobileAccountManager.ServerProbe = try await android.call("account.server.set", params: ["url": server, "fingerprint": pin])
    let _: AndroidHostAcknowledgement = try await android.call("account.login.password", params: ["username": username, "password": password])
    let host: AccountStateSnapshot = try await pollAndroidAccountHost("Android host account login") {
        let state: AccountStateSnapshot = try await android.call("account.state", params: AccountStateParameters())
        if let error = state.login.error { throw error }
        return state.phase == .loggedIn ? state : nil
    }

    let started = try android.hostStart(config)
    guard started["ok"] as? Bool == true, let handle = (started["handle"] as? NSNumber)?.uint64Value,
          let port = (started["localPort"] as? NSNumber)?.uint16Value,
          let tcpPort = NWEndpoint.Port(rawValue: port)
    else { throw MobileCheckFailure("Android could not share the logged-in fixture without a pairing code") }
    defer { android.hostStop(handle) }
    try require((started["pairingCode"] as? String ?? "").isEmpty, "Account-only sharing exposed a manual pairing code")

    let lan = try mobileAccountFixtureLANAddress()
    let _: AndroidHostAcknowledgement = try await android.call("account.host.set", params: AndroidHostPresence(port: port, lan: [lan]))

    let swift = try MobileAccountManager(dylibPath: tailnetLibrary, directory: root.appendingPathComponent("swift-account"),
                                         storageKey: PairingKey.generate().data)
    try await swift.activate()
    let link: MobileAccountManager.IssuedLink = try await android.call("account.enroll.createLink", params: AndroidHostEmpty())
    try await swift.login(link: link.link)
    let viewerState: AccountStateSnapshot = try await pollAndroidAccountHost("Swift viewer enrollment in Android account directory") {
        if let error = swift.snapshot?.login.error { throw error }
        guard let state = swift.snapshot, state.phase == .loggedIn,
              state.devices.contains(where: { $0.uuid == host.device.uuid && $0.status == .connectable }) else { return nil }
        return state
    }

    let endpoint = NWEndpoint.hostPort(host: NWEndpoint.Host(lan), port: tcpPort)
    let localEndpoint = NWEndpoint.hostPort(host: "127.0.0.1", port: tcpPort)
    try await rejectAndroidHostKey(PairingKey.generate(), endpoint: endpoint, reason: "Android accepted an arbitrary manual pairing code")
    let plan: AccountRoutePlan = try await swift.call("account.routes", params: ["uuid": host.device.uuid.uuidString.lowercased()])
    try require(plan.routes.first?.kind == .lan && plan.routes.first?.host == lan && plan.routes.first?.port == port,
                "Android sharing did not publish its actual LAN route")

    let initial = try await exchangeWithAndroidHost(swift, target: host.device.uuid, endpoint: endpoint)
    let initialKey = try androidHostCredential(initial, target: host.device.uuid)
    for role in [MediaChannelRole.fileTransfer, .portMapping] {
        try await rejectAndroidHostKey(initialKey, endpoint: endpoint, role: role,
                                       reason: "Android granted an unavailable standalone channel")
    }
    let annexB = try framesForAndroidHost(packets)
    let viewer = MobileViewerSession(enableHardwareAudioOutput: false, clipboardBaseDirectory: root.appendingPathComponent("swift-clipboard"))
    defer { viewer.disconnect() }
    func begin(_ key: PairingKey) {
        viewer.start(.init(displayTitle: host.device.name, host: lan, port: port, key: key,
                           udpEnabled: false, autoReconnect: false, handshakeTimeout: 6))
    }
    begin(initialKey)
    try await receiveAndroidHostVideo(viewer, android: android, handle: handle, frames: annexB)

    let separate = try await exchangeWithAndroidHost(swift, target: host.device.uuid, endpoint: endpoint)
    let separateKey = try androidHostCredential(separate, target: host.device.uuid)
    try await rejectAndroidHostKey(separateKey, endpoint: endpoint, role: .video,
                                   reason: "An unrelated account credential opened an active viewer's video channel")

    let disabled: AccountSettingsState = try await android.call("account.settings.set", params: ["accountDirect": false])
    try require(!disabled.accountDirect, "Android kernel did not disable account direct access")
    try await waitForAndroidHostDisconnect(viewer, label: "direct-off closes the Android control socket")
    try rejectAndroidHostExchange(try await exchangeWithAndroidHost(swift, target: host.device.uuid, endpoint: localEndpoint),
                                  reason: "not_allowed")
    try await rejectAndroidHostKey(initialKey, endpoint: endpoint, reason: "A credential remained usable after disabling direct access")

    let enabled: AccountSettingsState = try await android.call("account.settings.set",
                                                               params: ["accountDirect": true, "confirmAccountDirect": true])
    try require(enabled.accountDirect && enabled.confirmAccountDirect, "Android kernel did not require on-device confirmation")

    func decide(allow: Bool) async throws -> AccountExchangeResult {
        let pending = Task {
            try await exchangeWithAndroidHost(swift, target: host.device.uuid, endpoint: localEndpoint)
        }
        defer { pending.cancel() }
        let approval: [String: Any] = try await pollAndroidAccountHost("Android on-device approval", timeout: .seconds(8)) {
            android.hostPollEvents(handle).first { $0["event"] as? String == "accountApproval" }
        }
        guard let id = approval["id"] as? String, UUID(uuidString: id) != nil,
              let rawViewer = approval["viewerId"] as? String, UUID(uuidString: rawViewer) == viewerState.device.uuid
        else { throw MobileCheckFailure("Android approval did not identify the authenticated viewer") }
        try require(approval["deviceName"] as? String == viewerState.device.name
                    && (approval["deviceId"] as? NSNumber)?.intValue == viewerState.device.nid,
                    "Android approval did not display the certified device name and ID")
        try require(approval["visitor"] == nil, "Same-account approval exposed ID visitor actions")
        let accepted = try android.hostCommand(handle, ["cmd": "decideAccountViewer", "id": id, "allow": allow])
        try require(accepted["ok"] as? Bool == true, "Android host did not accept the current panel decision")
        return try await pending.value
    }
    try rejectAndroidHostExchange(try await decide(allow: false), reason: "denied")
    let allowed = try await decide(allow: true)
    let confirmedKey = try androidHostCredential(allowed, target: host.device.uuid)
    begin(confirmedKey)
    try await receiveAndroidHostVideo(viewer, android: android, handle: handle, frames: annexB)

    let _: AndroidHostAcknowledgement = try await android.call("account.devices.remove",
        params: ["uuid": viewerState.device.uuid.uuidString.lowercased()])
    try await waitForAndroidHostDisconnect(viewer, label: "Android closes the revoked viewer within ten seconds")
    try await rejectAndroidHostKey(confirmedKey, endpoint: endpoint, reason: "A removed viewer's credential still opened a TLS connection")
}

private struct AndroidHostAccountStart: Encodable {
    struct Device: Encodable {
        let name = "Android host fixture"
        let platform = "android"
        let model = "Synthetic Android"
        let appVersion = "0.8.0"
        let osVersion = "15"
        let caps = ["host", "viewer", "qdax1"]
    }
    let stateDir: String
    let storageKey: Data
    let defaultServer = ""
    let foreground = true
    let device = Device()
}

private struct AndroidHostPresence: Encodable {
    let sharing = true
    let port: UInt16
    let udp = false
    let lan: [String]
}

private struct AndroidHostAcknowledgement: Decodable {}
private struct AndroidHostEmpty: Encodable {}

private func closeAndroidFixtureAccount(_ android: AndroidNativeDylib) {
    let bytes = Data(#"{"id":1,"op":"account.stop","params":{}}"#.utf8)
    // The ABI stop call is synchronous. Shut it down before the temporary directory is removed.
    _ = try? android.rawAccountRequest(bytes)
}

@MainActor
func pollAndroidAccountHost<Value>(_ label: String, timeout: Duration = .seconds(10),
                                           _ read: () async throws -> Value?) async throws -> Value {
    let deadline = ContinuousClock.now + timeout
    repeat {
        if let value = try await read() { return value }
        try await Task.sleep(for: .milliseconds(25))
    } while ContinuousClock.now < deadline
    throw MobileCheckFailure("Timed out: \(label)")
}

private func exchangeWithAndroidHost(_ viewer: any AccountKernelBridge, target: UUID,
                                     endpoint: NWEndpoint) async throws -> AccountExchangeResult {
    try await exchangeWithAndroidHost(viewer, target: .account(target), endpoint: endpoint)
}

func exchangeWithAndroidHost(_ viewer: any AccountKernelBridge, target: AccountExchangeTarget,
                             endpoint: NWEndpoint) async throws -> AccountExchangeResult {
    let connection = NWConnection(to: endpoint, using: .tcp)
    defer { connection.cancel() }
    let queue = DispatchQueue(label: "quietdesk.mobile.android-host-fixture")
    let _: Void = try await CallbackOperation.run { complete in
        connection.stateUpdateHandler = { state in
            switch state {
            case .ready: complete(.success(()))
            case .failed(let error): complete(.failure(error))
            case .cancelled: complete(.failure(CancellationError()))
            default: break
            }
        }
        queue.asyncAfter(deadline: .now() + 2) {
            complete(.failure(MobileCheckFailure("Android account fixture TCP connection timed out")))
        }
        connection.start(queue: queue)
    }
    connection.stateUpdateHandler = nil
    return try await AccountExchange.request(connection: connection, bridge: viewer, target: target)
}

private func androidHostCredential(_ result: AccountExchangeResult, target: UUID) throws -> PairingKey {
    guard case .approved(let credential, let peer) = result, peer.uuid == target, credential.scope == .full else {
        throw MobileCheckFailure("Swift viewer did not receive a full account credential for Android")
    }
    return credential.pairingKey
}

private func rejectAndroidHostExchange(_ result: AccountExchangeResult, reason: String) throws {
    guard case .rejected(let rejection) = result, rejection.reason == reason else {
        throw MobileCheckFailure("Android account exchange did not reject access with \(reason)")
    }
}

private func rejectAndroidHostKey(_ key: PairingKey, endpoint: NWEndpoint, role: MediaChannelRole = .control,
                                  reason: String) async throws {
    let parameters = try MediaSecureTransport.tlsParameters(key: key, roles: [role])
    let peer = Peer(connection: NWConnection(to: endpoint, using: parameters), handshakeTimeout: 4, heartbeatInterval: 1)
    defer { peer.close() }
    let _: Void = try await CallbackOperation.run { complete in
        peer.onReady = { complete(.failure(MobileCheckFailure(reason))) }
        peer.onClose = { _ in complete(.success(())) }
        peer.start()
    }
}

func framesForAndroidHost(_ packets: [VideoPacket]) throws -> [Data] {
    try packets.map { frame in
        let prefix = Data([0, 0, 0, 1])
        var annexB = Data()
        if !frame.sps.isEmpty { annexB.append(prefix + frame.sps) }
        if !frame.pps.isEmpty { annexB.append(prefix + frame.pps) }
        var nals = ByteReader(frame.avcc)
        while nals.remaining != 0 {
            let count: UInt32 = try nals.take()
            let bytes = try nals.bytes(Int(count))
            annexB.append(prefix + bytes)
        }
        return annexB
    }
}

@MainActor
func receiveAndroidHostVideo(_ viewer: MobileViewerSession, android: AndroidNativeDylib, handle: UInt64,
                                     frames: [Data]) async throws {
    var frameIndex = 0
    let _: Bool = try await pollAndroidAccountHost("Swift decodes real Android host H.264") {
        if case .ended(let reason) = viewer.phase { throw MobileCheckFailure(reason) }
        if android.hostPollEvents(handle).contains(where: {
            ["requestKeyFrame", "encoderConfigure"].contains($0["event"] as? String ?? "")
        }) { frameIndex = 0 }
        if frameIndex == 0 || android.hostHasFrameCredit(handle) {
            if android.hostSubmitH264(handle, annexB: frames[frameIndex]) == 1 {
                frameIndex = (frameIndex + 1) % frames.count
            }
        }
        return viewer.phase == .connected && viewer.decodedFrameCount >= 3 ? true : nil
    }
}

@MainActor
private func waitForAndroidHostDisconnect(_ viewer: MobileViewerSession, label: String) async throws {
    let _: Bool = try await pollAndroidAccountHost(label) {
        if case .ended = viewer.phase { return true }
        return nil
    }
}
