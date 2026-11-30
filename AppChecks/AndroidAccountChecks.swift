import CoreGraphics
import ImageIO
import UniformTypeIdentifiers
import Foundation
import Network
import QuietDeskCore

private struct CheckFailure: Error, CustomStringConvertible {
    let description: String
    init(_ description: String) { self.description = description }
}

private func require(_ condition: @autoclosure () -> Bool, _ detail: String) throws {
    if !condition() { throw CheckFailure(detail) }
}

private final class Locked<Value>: @unchecked Sendable {
    private let lock = NSLock()
    private var value: Value
    init(_ value: Value) { self.value = value }
    func read() -> Value { lock.withLock { value } }
    func update<T>(_ edit: (inout Value) throws -> T) rethrows -> T {
        try lock.withLock { try edit(&value) }
    }
}

private let sequence = Locked<UInt64>(0)

private func nextID() -> UInt64 {
    sequence.update { $0 += 1; return $0 }
}

private func awaitCondition<T>(_ label: String, seconds: Int = 15, _ probe: () throws -> T?) async throws -> T {
    let deadline = ContinuousClock.now + .seconds(seconds)
    repeat {
        if let value = try probe() { return value }
        try await Task.sleep(for: .milliseconds(25))
    } while ContinuousClock.now < deadline
    throw CheckFailure("Timed out: \(label)")
}

private final class DynamicLibrary: @unchecked Sendable {
    let handle: UnsafeMutableRawPointer
    init(_ path: String) throws {
        guard let result = dlopen(path, RTLD_NOW | RTLD_LOCAL) else { throw CheckFailure("Could not load native fixture library") }
        handle = result
    }
    func symbol<T>(_ name: String, _ type: T.Type = T.self) throws -> T {
        guard let address = dlsym(handle, name) else { throw CheckFailure("Missing \(name)") }
        return unsafeBitCast(address, to: type)
    }
}

private final class NativeAccount: AccountKernelBridge, @unchecked Sendable {
    private typealias Start = @convention(c) (UnsafePointer<CChar>?) -> UnsafeMutablePointer<CChar>?
    private typealias Request = @convention(c) (UInt64, UnsafePointer<CChar>?) -> UnsafeMutablePointer<CChar>?
    private typealias Stop = @convention(c) (UInt64) -> Void
    private typealias Free = @convention(c) (UnsafeMutablePointer<CChar>?) -> Void
    private let handle: UInt64
    private let invoke: Request
    private let stop: Stop
    private let free: Free

    init(library: DynamicLibrary, config: [String: Any]) throws {
        let start = try library.symbol("qd_account_start", Start.self)
        invoke = try library.symbol("qd_account_request", Request.self)
        stop = try library.symbol("qd_account_stop", Stop.self)
        let release = try library.symbol("qd_tailnet_free_string", Free.self)
        free = release
        let input = try JSONSerialization.data(withJSONObject: config)
        guard let string = String(data: input, encoding: .utf8),
              let pointer = string.withCString({ start($0) }) else {
            throw CheckFailure("No native account startup response")
        }
        defer { release(pointer) }
        let reply = try object(Data(String(cString: pointer).utf8))
        guard reply["ok"] as? Bool == true, let id = reply["handle"] as? NSNumber else {
            throw CheckFailure("Native account startup failed")
        }
        handle = id.uint64Value
    }

    deinit { stop(handle) }

    func request(_ data: Data) async throws -> Data { try raw(data) }

    private func raw(_ data: Data) throws -> Data {
        guard let string = String(data: data, encoding: .utf8),
              let response = string.withCString({ invoke(handle, $0) }) else { throw CheckFailure("Account kernel did not reply") }
        defer { free(response) }
        return Data(String(cString: response).utf8)
    }

    func call(_ op: String, _ params: [String: Any] = [:]) throws -> [String: Any] {
        let id = nextID()
        let input = try JSONSerialization.data(withJSONObject: ["id": id, "op": op, "params": params])
        return try validatedReply(raw(input), id: id, op: op)
    }
}

private func object(_ data: Data) throws -> [String: Any] {
    guard let result = try JSONSerialization.jsonObject(with: data) as? [String: Any] else {
        throw CheckFailure("Expected a JSON result")
    }
    return result
}

private func validatedReply(_ bytes: Data, id: UInt64, op: String) throws -> [String: Any] {
    let reply = try object(bytes)
    try require((reply["id"] as? NSNumber)?.uint64Value == id, "Reply did not match \(op)")
    if let err = reply["error"] as? [String: Any] {
        throw CheckFailure("\(op): \(err["code"] as? String ?? "internal")")
    }
    guard let result = reply["result"] as? [String: Any] else { throw CheckFailure("No result for \(op)") }
    return result
}

private final class AndroidCore: @unchecked Sendable {
    typealias TextCall = @convention(c) (UnsafePointer<UInt8>?, Int) -> UnsafeMutablePointer<CChar>?
    private typealias Start = @convention(c) (UnsafePointer<UInt8>?, Int) -> UInt64
    private typealias Events = @convention(c) (UInt64, UInt32) -> UnsafeMutablePointer<CChar>?
    private typealias Stop = @convention(c) (UInt64) -> Void
    private typealias Free = @convention(c) (UnsafeMutablePointer<CChar>?) -> Void
    private let tailnet: TextCall, account: TextCall, portMapping: TextCall
    private let start: Start, events: Events, stop: Stop, free: Free

    init(library: DynamicLibrary) throws {
        tailnet = try library.symbol("qd_mobile_tailnet_command")
        account = try library.symbol("qd_mobile_account_command")
        portMapping = try library.symbol("qd_mobile_port_mapping_command")
        start = try library.symbol("qd_mobile_viewer_start")
        events = try library.symbol("qd_mobile_viewer_poll_events")
        stop = try library.symbol("qd_mobile_viewer_stop")
        free = try library.symbol("qd_mobile_string_free")
    }

    private func text(_ invoke: TextCall, _ input: [String: Any]) throws -> Data {
        let data = try JSONSerialization.data(withJSONObject: input)
        guard let response = data.withUnsafeBytes({ invoke($0.bindMemory(to: UInt8.self).baseAddress, $0.count) }) else {
            throw CheckFailure("Android bridge did not reply")
        }
        defer { free(response) }
        return Data(String(cString: response).utf8)
    }

    func configureGoLibrary(_ path: String) throws {
        let response = try object(text(tailnet, ["op": "setLibraryPath", "path": path]))
        try require(response["ok"] as? Bool == true, "Android loader did not find the Go library")
    }

    func call(_ op: String, _ params: [String: Any] = [:]) throws -> [String: Any] {
        let id = nextID()
        return try validatedReply(text(account, ["id": id, "op": op, "params": params]), id: id, op: op)
    }

    func map(_ params: [String: Any]) throws -> [String: Any] {
        let result = try object(text(portMapping, params))
        try require(result["ok"] as? Bool == true, "Android account port mapping failed")
        return result["mapping"] as? [String: Any] ?? [:]
    }

    func open(nid: Int) throws -> UInt64 {
        let config = try JSONSerialization.data(withJSONObject: ["host": "qd:\(nid)", "autoReconnect": false])
        let handle = config.withUnsafeBytes { start($0.bindMemory(to: UInt8.self).baseAddress, $0.count) }
        try require(handle != 0, "Android viewer rejected account addressing")
        return handle
    }

    func readEvents(_ handle: UInt64) throws -> [[String: Any]] {
        guard let pointer = events(handle, 32) else { throw CheckFailure("Missing viewer events") }
        defer { free(pointer) }
        let response = Data(String(cString: pointer).utf8)
        guard let result = try JSONSerialization.jsonObject(with: response) as? [[String: Any]] else {
            throw CheckFailure("Malformed viewer events")
        }
        return result
    }

    func close(_ handle: UInt64) { stop(handle) }
}

private final class AccountFixtureHost: @unchecked Sendable {
    private let account: NativeAccount
    private let deviceID: UUID
    private let listener: NWListener
    private let echo: NWListener
    private let mapping: PortMappingHost
    private let credentials = Locked<[UUID: PairingKey]>([:])
    private let clients = Locked<[UUID: Peer]>([:])
    private let udpUnused = DispatchQueue(label: "quietdesk.android.account-fixture")
    let roles = Locked<[MediaChannelRole]>([])
    let problems = Locked<[String]>([])
    var port: UInt16 { listener.port?.rawValue ?? 0 }
    var echoPort: UInt16 { echo.port?.rawValue ?? 0 }

    init(account: NativeAccount, deviceID: UUID, ip: String) throws {
        self.account = account
        self.deviceID = deviceID
        let echoParameters = NWParameters.tcp
        echoParameters.requiredLocalEndpoint = .hostPort(host: "127.0.0.1", port: .any)
        echo = try NWListener(using: echoParameters)
        let echoPort = Locked<UInt16>(0)
        mapping = PortMappingHost { target, _, complete in
            complete(target.host == "127.0.0.1" && target.port == echoPort.read())
        }
        let trusted = credentials
        let parameters = try ConnectionApproval.serverParameters(legacyKey: PairingKey.generate()) { id in
            trusted.read()[id]
        }
        parameters.requiredLocalEndpoint = .hostPort(host: NWEndpoint.Host(ip), port: .any)
        listener = try NWListener(using: parameters)
        listener.newConnectionHandler = { [weak self] connection in self?.accept(connection) }
        echo.newConnectionHandler = { connection in
            let queue = DispatchQueue(label: "quietdesk.android.account-echo")
            connection.start(queue: queue)
            connection.receive(minimumIncompleteLength: 1, maximumLength: 256) { bytes, _, _, error in
                guard let bytes, error == nil else { connection.cancel(); return }
                connection.send(content: bytes, completion: .contentProcessed { _ in connection.cancel() })
            }
        }
        echo.stateUpdateHandler = { [weak echo = echo] state in
            if case .ready = state, let port = echo?.port?.rawValue { echoPort.update { $0 = port } }
        }
        listener.start(queue: udpUnused)
        echo.start(queue: udpUnused)
    }

    deinit {
        listener.cancel()
        echo.cancel()
        mapping.stop()
        for peer in clients.read().values { peer.close("合成测试结束") }
    }

    private func accept(_ connection: NWConnection) {
        let peer = Peer(connection: connection)
        let peerID = UUID()
        clients.update { $0[peerID] = peer }
        peer.onUnsecuredReady = { [weak self] connection in
            guard let self else { connection.cancel(); return }
            Task {
                do {
                    try await Task.sleep(for: .milliseconds(700))
                    try await AccountExchange.serve(connection: connection, bridge: self.account) { decision in
                        do {
                            let credential = try AccountSessionCredential(id: UUID(), key: PairingKey.generate().data,
                                scope: decision.scope, exp: decision.exp, persistent: false)
                            self.credentials.update { $0[credential.id] = credential.pairingKey }
                            return .allow(credential)
                        } catch {
                            return .deny
                        }
                    }
                } catch {
                    self.problems.update { $0.append(error.localizedDescription) }
                }
                self.clients.update { _ = $0.removeValue(forKey: peerID) }
            }
        }
        peer.onReady = { [weak self, weak peer] in
            guard let self, let peer else { return }
            guard let role = MediaSecureTransport.negotiatedRole(on: connection),
                  ConnectionApproval.authenticatedCredential(on: connection)?.scope == .full else {
                peer.close("合成检查收到未授权通道")
                return
            }
            self.roles.update { $0.append(role) }
            switch role {
            case .portMapping: self.mapping.accept(peer)
            case .control:
                if let hello = try? Wire.json(.hello, Hello(name: "合成账号被控", width: 640, height: 360,
                        settings: StreamSettings(), canControl: true, deviceID: self.deviceID)) {
                    peer.send(hello)
                }
            default: break
            }
        }
        peer.onClose = { [weak self] _ in self?.clients.update { _ = $0.removeValue(forKey: peerID) } }
        peer.start()
    }
}

private func config(_ directory: String, url: String, name: String, caps: [String], foreground: Bool = true) throws -> [String: Any] {
    let key = try PairingKey.generate().data.base64EncodedString()
    return ["stateDir": directory, "storageKey": key, "defaultServer": url, "foreground": foreground,
            "device": ["name": name, "platform": name.hasPrefix("合成") ? "macos" : "android",
                       "model": "fixture", "appVersion": "0.8.0", "osVersion": "14", "caps": caps]]
}

private func logIn(_ account: NativeAccount, url: String, pin: String, username: String, password: String) async throws -> [String: Any] {
    _ = try account.call("account.server.set", ["url": url, "fingerprint": pin])
    _ = try account.call("account.login.password", ["username": username, "password": password])
    return try await awaitCondition("native account login") {
        let state = try account.call("account.state")
        if let login = state["login"] as? [String: Any], login["stage"] as? String == "failed" {
            throw CheckFailure("Fixture login failed: \(login["error"] ?? "")")
        }
        return state["phase"] as? String == "loggedIn" ? state : nil
    }
}


private func makeQR(_ value: String, rustLibrary: String, output: URL) throws {
    let library = try DynamicLibrary(rustLibrary)
    let encode = try library.symbol("qd_mobile_encode_qr", AndroidCore.TextCall.self)
    let free = try library.symbol("qd_mobile_string_free", (@convention(c) (UnsafeMutablePointer<CChar>?) -> Void).self)
    let raw = Data(value.utf8)
    guard let buffer = raw.withUnsafeBytes({ encode($0.bindMemory(to: UInt8.self).baseAddress, $0.count) }) else {
        throw CheckFailure("Fixture QR encoding unavailable")
    }
    defer { free(buffer) }
    let result = try object(Data(String(cString: buffer).utf8))
    guard result["ok"] as? Bool == true, let rows = result["rows"] as? [String], !rows.isEmpty else {
        throw CheckFailure("Fixture QR matrix missing")
    }
    let scale = 8
    let width = (rows.count + 8) * scale
    var pixels = [UInt8](repeating: 255, count: width * width)
    for (y, row) in rows.enumerated() {
        for (x, byte) in row.utf8.enumerated() where byte == 49 {
            for yy in 0..<scale {
                let start = ((y + 4) * scale + yy) * width + (x + 4) * scale
                for xx in 0..<scale { pixels[start + xx] = 0 }
            }
        }
    }
    guard let provider = CGDataProvider(data: Data(pixels) as CFData),
          let image = CGImage(width: width, height: width, bitsPerComponent: 8, bitsPerPixel: 8,
            bytesPerRow: width, space: CGColorSpaceCreateDeviceGray(),
            bitmapInfo: CGBitmapInfo(rawValue: CGImageAlphaInfo.none.rawValue), provider: provider,
            decode: nil, shouldInterpolate: false, intent: .defaultIntent),
          let destination = CGImageDestinationCreateWithURL(output as CFURL, UTType.png.identifier as CFString, 1, nil) else {
        throw CheckFailure("Unable to write fixture QR image")
    }
    CGImageDestinationAddImage(destination, image, nil)
    try require(CGImageDestinationFinalize(destination), "Unable to finish fixture QR image")
}

@main private enum AndroidAccountChecks {
    static func main() async {
        do { try await run() }
        catch {
            print("FAIL Android account interop: \(error)")
            exit(1)
        }
    }

    private static func run() async throws {
        let args = CommandLine.arguments
        try require(args.count == 5 || args.count == 6, "Usage: AndroidAccountChecks <Rust dylib> <Go dylib> <work directory> <host IP> [--serve]")
        let serve = args.count == 6 && args[5] == "--serve"
        let environment = ProcessInfo.processInfo.environment
        guard let url = environment["QUIETDESK_MOBILE_ACCOUNT_URL"], let pin = environment["QUIETDESK_MOBILE_ACCOUNT_FINGERPRINT"],
              let username = environment["QUIETDESK_MOBILE_ACCOUNT_USERNAME"], let password = environment["QUIETDESK_MOBILE_ACCOUNT_PASSWORD"] else {
            throw CheckFailure("Missing disposable account configuration")
        }
        let localPath = args[3]
        let go = try DynamicLibrary(args[2])
        let account = try NativeAccount(library: go, config: config(localPath + "/host", url: url, name: "合成账号被控 🧪",
                caps: ["host", "viewer", "qdax1", "scope-full1"]))
        let state = try await logIn(account, url: url, pin: pin, username: username, password: password)
        guard let device = state["device"] as? [String: Any], let rawID = device["uuid"] as? String,
              let deviceID = UUID(uuidString: rawID), let nid = device["nid"] as? Int else { throw CheckFailure("Host device identity missing") }
        let host = try AccountFixtureHost(account: account, deviceID: deviceID, ip: args[4])
        let _: Bool = try await awaitCondition("Swift fixture listener") { host.port != 0 && host.echoPort != 0 ? true : nil }
        let announcedAddress = serve ? "10.0.2.2" : args[4]
        _ = try account.call("account.host.set", ["sharing": true, "port": host.port, "udp": false, "lan": [announcedAddress]])
        let enrollment = try account.call("account.enroll.createLink")
        guard let link = enrollment["link"] as? String else { throw CheckFailure("Real server returned no login link") }

        if serve {
            var occupants: [NativeAccount] = []
            for (name, caps) in [
                ("合成 · 未共享", ["host", "qdax1"]), ("合成 · 对端需升级", ["host"]),
                ("合成 · 仅主控设备", ["viewer", "qdax1"]),
            ] {
                let member = try NativeAccount(library: go, config: config(localPath + "/status-\(occupants.count)",
                    url: url, name: name, caps: caps))
                _ = try await logIn(member, url: url, pin: pin, username: username, password: password)
                occupants.append(member)
            }
            var offlineConfig = try config(localPath + "/offline", url: url, name: "合成 · 离线", caps: ["host", "qdax1"], foreground: false)
            offlineConfig["device"] = ["name": "合成 · 离线", "platform": "android", "model": "fixture",
                                      "appVersion": "0.8.0", "osVersion": "14", "caps": ["host", "qdax1"]]
            let offline = try NativeAccount(library: go, config: offlineConfig)
            _ = try await logIn(offline, url: url, pin: pin, username: username, password: password)
            occupants.append(offline)
            try makeQR(link, rustLibrary: args[1], output: URL(fileURLWithPath: localPath).appendingPathComponent("login-fixture.png"))
            print("READY Android synthetic account fixture")
            defer { withExtendedLifetime(occupants) {} }
            try await Task.sleep(for: .seconds(1200))
            return
        }

        let android = try AndroidCore(library: DynamicLibrary(args[1]))
        try android.configureGoLibrary(args[2])
        _ = try android.call("account.start", config(localPath + "/android", url: url, name: "Android 工具 🧪",
                caps: ["viewer", "qdax1"]))
        defer { _ = try? android.call("account.stop") }
        let enrollmentStarted = ContinuousClock.now
        _ = try android.call("account.login.link", ["link": link])
        let androidID: String = try await awaitCondition("Android link login and account directory") {
            let state = try android.call("account.state")
            if (state["login"] as? [String: Any])?["stage"] as? String == "failed" { throw CheckFailure("Android link login failed") }
            guard state["phase"] as? String == "loggedIn", let own = state["device"] as? [String: Any],
                  let list = state["devices"] as? [[String: Any]],
                  list.contains(where: { $0["nid"] as? Int == nid && $0["status"] as? String == "connectable" }) else { return nil }
            try require(own["name"] as? String == "Android 工具 🧪", "Account name did not round-trip in UTF-8")
            return own["uuid"] as? String
        }
        let enrollmentElapsed = enrollmentStarted.duration(to: .now)
        try require(enrollmentElapsed <= .seconds(30), "The Android enrollment link missed the directory target")
        print("PASS Android enrollment link reached the live directory in \(enrollmentElapsed)")

        let viewer = try android.open(nid: nid)
        defer { android.close(viewer) }
        var route = false
        let _: Bool = try await awaitCondition("Android control channel") {
            let events = try android.readEvents(viewer)
            if events.contains(where: { $0["event"] as? String == "ended" }) {
                throw CheckFailure("Account viewer ended before hello")
            }
            if events.contains(where: { $0["event"] as? String == "accountRoute" && $0["label"] as? String == "局域网直连" }) { route = true }
            return route && events.contains(where: { $0["event"] as? String == "connected" }) ? true : nil
        }
        let mapping = "account-synthetic-mapping"
        _ = try android.map(["op": "start", "id": mapping, "host": "qd:\(nid)", "targetHost": "127.0.0.1", "targetPort": host.echoPort])
        defer { _ = try? android.map(["op": "stop", "id": mapping]) }
        let localPort: UInt16 = try await awaitCondition("full scope port mapping") {
            let state = try android.map(["op": "status", "id": mapping])
            if state["state"] as? String == "failed" { throw CheckFailure("Mapping grant failed: \(state["reason"] ?? "")") }
            guard state["state"] as? String == "listening", let port = state["boundPort"] as? NSNumber else { return nil }
            return port.uint16Value
        }
        try await checkEcho(port: localPort)
        try require(host.roles.read().contains(.control) && host.roles.read().contains(.portMapping),
                    "Swift host did not observe the authenticated control and mapping channels")

        _ = try account.call("account.devices.remove", ["uuid": androidID])
        var ended = false
        let _: Bool = try await awaitCondition("device removal clears account and closes viewer and mapping") {
            if let events = try? android.readEvents(viewer), events.contains(where: { $0["event"] as? String == "ended" }) { ended = true }
            let state = try android.call("account.state")
            let mapped = try android.map(["op": "status", "id": mapping])
            guard ended && state["phase"] as? String == "loggedOut" && mapped["state"] as? String == "stopped",
                  let own = state["device"] as? [String: Any] else { return nil }
            try require(state["account"] is NSNull && own["uuid"] as? String == androidID && own["nid"] as? Int == 0,
                        "Removal did not preserve only the Android installation identity")
            return true
        }
        print("PASS Android account link login, Swift QDAX1 control, full port mapping and removal")
    }

    private static func checkEcho(port: UInt16) async throws {
        guard let p = NWEndpoint.Port(rawValue: port) else { throw CheckFailure("Invalid mapping port") }
        let client = NWConnection(host: "127.0.0.1", port: p, using: .tcp)
        let received = Locked<Result<Bool, any Error>?>(nil)
        let marker = Data("qp-synthetic-echo".utf8)
        client.stateUpdateHandler = { state in
            switch state {
            case .ready:
                client.send(content: marker, completion: .contentProcessed { error in
                    if let error { received.update { $0 = .failure(error) } }
                })
                client.receive(minimumIncompleteLength: marker.count, maximumLength: marker.count) { bytes, _, _, error in
                    if let error { received.update { $0 = .failure(error) } }
                    else { received.update { $0 = .success(bytes == marker) } }
                }
            case .failed(let error): received.update { $0 = .failure(error) }
            default: break
            }
        }
        client.start(queue: DispatchQueue(label: "quietdesk.android.account-mapping-check"))
        defer { client.cancel() }
        let valid = try await awaitCondition("echo round trip through authorized mapping") { try received.read()?.get() }
        try require(valid, "Mapping did not return the expected payload")
    }
}
