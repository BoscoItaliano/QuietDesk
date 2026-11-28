import Foundation
import Network
import QuietDeskCore

@main
struct EmbeddedTailnetChecks {
    private static let bridgeReplyGate = "hold-bridge-reply"
    private static let remotePort: UInt16 = 15908
    private static let collision = "100.100.0.6"

    private static func require(_ condition: Bool, _ description: String) throws {
        if !condition { throw DeskError.invalid(description) }
    }

    private static func eventually(_ description: String, _ predicate: @MainActor () -> Bool) async throws {
        for _ in 0..<150 {
            if await predicate() { return }
            try await Task.sleep(for: .milliseconds(20))
        }
        throw DeskError.invalid(description)
    }

    // The fixture records arguments and operations and returns synthetic status without creating a node.
    private static func helper(directory: String, controlURL: String?) throws {
        let base = URL(fileURLWithPath: directory)
        let isCustom = controlURL != nil
        let node = isCustom ? "custom" : "official"
        let logURL = base.appendingPathComponent("requests-" + node)
        let pathFixture = base.appendingPathComponent("peer-path")
        let bridgeFixture = base.appendingPathComponent("bridge-routes")
        let replyGate = base.appendingPathComponent(bridgeReplyGate)
        let needsLogin = base.appendingPathComponent("needs-login")
        func running() -> Bool { !isCustom || !FileManager.default.fileExists(atPath: needsLogin.path) }
        if !FileManager.default.fileExists(atPath: logURL.path) { _ = FileManager.default.createFile(atPath: logURL.path, contents: nil) }
        let log = try FileHandle(forWritingTo: logURL)
        try log.seekToEnd()
        try log.write(contentsOf: Data("launch \(controlURL ?? "official")\n".utf8))
        var shared = 0, udp = false
        var bridges = Set<Int>()
        while let text = readLine(), let req = try JSONSerialization.jsonObject(with: Data(text.utf8)) as? [String: Any],
              let op = req["op"] as? String, let id = req["id"] as? Int {
            let port = req["port"] as? Int ?? 0
            try log.write(contentsOf: Data("\(op) \(port)\n".utf8))
            var reply: [String: Any] = ["id": id]
            switch op {
            case "login", "status":
                reply["state"] = running() ? "Running" : "NeedsLogin"
                if running() { reply["ip"] = isCustom ? "100.99.0.2" : "100.99.0.1" }
                reply["port"] = shared
                reply["udp"] = udp
                if controlURL != nil,
                   let path = try? String(contentsOf: pathFixture, encoding: .utf8),
                   ["direct", "derp"].contains(path) {
                    reply["peerPath"] = path
                    if path == "derp" { reply["peerRelay"] = "hkg" }
                }
                if let data = try? Data(contentsOf: bridgeFixture),
                   let routes = try? JSONSerialization.jsonObject(with: data) as? [String: Any] {
                    reply["bridgeRoutes"] = routes.filter { (Int($0.key).map { bridges.contains($0) }) == true }
                }
            case "lookup":
                let host = req["host"] as? String
                reply["state"] = running() ? "Running" : "NeedsLogin"
                if running() {
                    switch host {
                    case isCustom ? "100.99.0.2" : "100.99.0.1":
                        reply["selfMatch"] = true
                    case "100.100.0.2", "100.100.0.3":
                        reply["peerFound"] = !isCustom
                        reply["peerOnline"] = !isCustom
                    case "100.100.0.4":
                        reply["peerFound"] = isCustom
                        reply["peerOnline"] = isCustom
                    case "100.100.0.5", "100.100.0.7", collision:
                        reply["peerFound"] = true
                        reply["peerOnline"] = isCustom || host != "100.100.0.5"
                    default: break
                    }
                }
            case "share":
                try require(running(), "未登录的 mock 节点收到共享请求")
                udp = req["udp"] as? Bool ?? false
                if shared != 0 { Thread.sleep(forTimeInterval: 0.08) }
                shared = port
                reply["port"] = shared
                reply["udp"] = udp
            case "open":
                let host = req["host"] as? String
                try require(port == Int(remotePort), "错误的对端端口")
                if FileManager.default.fileExists(atPath: replyGate.path) {
                    let deadline = DispatchTime.now() + .seconds(5)
                    while FileManager.default.fileExists(atPath: replyGate.path) {
                        try require(DispatchTime.now() < deadline, "测试未释放延迟的连接回复")
                        Thread.sleep(forTimeInterval: 0.01)
                    }
                } else {
                    Thread.sleep(forTimeInterval: 0.12)
                }
                let localPort: Int
                switch host {
                case "100.100.0.2": localPort = 34907
                case "100.100.0.3": localPort = 34908
                case "100.100.0.4": localPort = 34909
                case "100.100.0.5": localPort = isCustom ? 34911 : 34910
                case "100.100.0.7": localPort = isCustom ? 34913 : 34912
                case collision:
                    let text = try String(contentsOf: base.appendingPathComponent("bridge-port-" + node), encoding: .utf8)
                    guard let configuredPort = Int(text) else { throw DeskError.invalid("测试桥端口无效") }
                    localPort = configuredPort
                    if isCustom {
                        let officialPort = try String(contentsOf: base.appendingPathComponent("bridge-port-official"), encoding: .utf8)
                        let officialLog = try String(contentsOf: base.appendingPathComponent("requests-official"), encoding: .utf8)
                        try require(officialLog.contains("close \(officialPort)\n"), "备用桥转发先于失败桥的关闭")
                    }
                default: throw DeskError.invalid("收到意外的 mock 转发对端")
                }
                bridges.insert(localPort)
                reply["port"] = localPort
            case "close":
                bridges.remove(port)
            default: break
            }
            var packet = try JSONSerialization.data(withJSONObject: reply)
            packet.append(10)
            try FileHandle.standardOutput.write(contentsOf: packet)
        }
    }

    @MainActor
    private static func migrationChecks(directory: URL, executable: URL) async throws {
        let control = "https://headscale.example:8443"
        for (oldControl, oldEnabled, savedOfficial, expectedOfficial, expectedCustom) in [
            ("", true, false, true, false),
            (control, true, false, false, true),
            (control, true, true, true, true),
            (control, false, true, true, false)
        ] {
            let suffix = UUID().uuidString
            let name = "QuietDesk.Test.Tailnet.Migration." + suffix
            let defaults = UserDefaults(suiteName: name)!
            let isolatedDirectory = directory.appendingPathComponent(suffix)
            defer { defaults.removePersistentDomain(forName: name) }
            defaults.set(oldControl, forKey: "embeddedTailnetControlURL")
            defaults.set(oldEnabled, forKey: "embeddedTailnetEnabled")
            if savedOfficial {
                try FileManager.default.createDirectory(at: isolatedDirectory, withIntermediateDirectories: true)
                try Data().write(to: isolatedDirectory.appendingPathComponent("tailscaled.state"))
            }
            let daemon = EmbeddedTailnet(defaults: defaults, executable: executable, directory: isolatedDirectory)
            try require(daemon.official.enabled == expectedOfficial && daemon.custom.enabled == expectedCustom &&
                        daemon.customControlURL == oldControl && defaults.bool(forKey: "embeddedTailnetDualNodeMigratedV1"),
                        "旧版官方或自建网络启用状态没有正确迁移")
            daemon.disable(.official, logout: false)
            daemon.disable(.custom, logout: false)
            try await eventually("迁移测试组件未停用") {
                !daemon.hasAnyEnabledNode && !daemon.official.changingAccount && !daemon.custom.changingAccount
            }
            let reopened = EmbeddedTailnet(defaults: defaults, executable: executable, directory: isolatedDirectory)
            try require(!reopened.hasAnyEnabledNode, "再次启动时重复迁移并重新启用了节点")
        }
    }

    @MainActor
    private static func startListener(_ listener: NWListener) async throws {
        try await withCheckedThrowingContinuation { (ready: CheckedContinuation<Void, Error>) in
            listener.stateUpdateHandler = { state in
                switch state {
                case .ready: listener.stateUpdateHandler = nil; ready.resume()
                case .failed(let error): listener.stateUpdateHandler = nil; ready.resume(throwing: error)
                default: break
                }
            }
            listener.start(queue: DispatchQueue(label: "tailnet-fixture.loopback"))
        }
    }

    @MainActor
    private static func open(_ operation: (@escaping (EmbeddedTailnet.Bridge) -> Void, @escaping (String) -> Void) -> (() -> Void))
        async throws -> (EmbeddedTailnet.Bridge, () -> Void) {
        var close: (() -> Void)?
        let bridge = try await withCheckedThrowingContinuation { (result: CheckedContinuation<EmbeddedTailnet.Bridge, Error>) in
            close = operation({ result.resume(returning: $0) }, { result.resume(throwing: DeskError.invalid($0)) })
        }
        guard let close else { throw DeskError.invalid("未返回桥接回收操作") }
        return (bridge, close)
    }

    @MainActor
    private static func hello(on bridge: EmbeddedTailnet.Bridge, key: PairingKey) async -> Hello? {
        let client = Peer(connection: NWConnection(host: "127.0.0.1", port: NWEndpoint.Port(rawValue: bridge.localPort)!,
                                                    using: SecureTransport.parameters(key: key)),
                          idleTimeout: 1, handshakeTimeout: 1, heartbeatInterval: 0.05)
        return await withCheckedContinuation { result in
            client.onClose = { _ in result.resume(returning: nil) }
            client.onMessage = { message in
                guard message.kind == .hello else { return }
                client.onClose = nil
                client.onMessage = nil
                let parsed = try? Wire.readJSON(Hello.self, message.payload)
                client.close()
                result.resume(returning: parsed)
            }
            client.start()
        }
    }

    @MainActor
    private static func collisionCheck(daemon: EmbeddedTailnet, directory: URL, control: String) async throws {
        let key = try PairingKey.generate()
        let hello = try Wire.json(.hello, Hello(name: "合成自建节点", width: 1366, height: 768, settings: .init(), canControl: false))
        let nodes: [TailnetSource] = [.official, .custom]
        let fixtureListeners = try nodes.map { source in
            let parameters = SecureTransport.parameters(key: key)
            parameters.requiredLocalEndpoint = .hostPort(host: "127.0.0.1", port: .any)
            let listener = try NWListener(using: parameters)
            listener.newConnectionHandler = { connection in
                let server = Peer(connection: connection, idleTimeout: 2, heartbeatInterval: 0.05)
                server.onReady = {
                    if source == .official { server.close() }
                    else { server.send(hello) }
                }
                server.start()
            }
            return listener
        }
        defer { fixtureListeners.forEach { $0.cancel() } }
        for (source, listener) in zip(nodes, fixtureListeners) {
            try await startListener(listener)
            guard let port = listener.port else { throw DeskError.invalid("回环握手测试监听器没有端口") }
            try Data(String(port.rawValue).utf8).write(to: directory.appendingPathComponent("bridge-port-" + source.rawValue), options: .atomic)
        }
        let (first, closeFirst) = try await open { ready, failed in
            daemon.bridge(host: collision, port: remotePort, ready: ready, failed: failed)
        }
        defer { closeFirst() }
        guard first.source == .official, let fallback = first.fallback, fallback.source == .custom else {
            throw DeskError.invalid("双命中没有给出官方首选和自建备用")
        }
        let failedHello = await Self.hello(on: first, key: key)
        try require(failedHello == nil, "首选连接意外完成 hello")
        closeFirst()
        let (second, closeSecond) = try await open { ready, failed in
            daemon.bridge(host: collision, port: remotePort, candidate: fallback, ready: ready, failed: failed)
        }
        defer { closeSecond() }
        let fallbackHello = await Self.hello(on: second, key: key)
        try require(second.source == .custom && second.controlURL == control && second.fallback == nil &&
                    fallbackHello?.name == "合成自建节点", "备用节点没有完成真实的 TLS PSK 和 hello")
        closeSecond()
        try await eventually("完成握手后的备用端口没有关闭") {
            let log = try? String(contentsOf: directory.appendingPathComponent("requests-custom"), encoding: .utf8)
            return log?.contains("close \(second.localPort)\n") == true
        }
    }

    @MainActor
    static func main() async throws {
        let args = Array(CommandLine.arguments.dropFirst())
        if args.first == "--state-dir" {
            try require(args.count == 2 || (args.count == 4 && args[2] == "--control-url"), "组件收到了非预期启动参数")
            try helper(directory: args[1], controlURL: args.count == 4 ? args[3] : nil)
            return
        }
        let identifier = "QuietDesk.Test.Tailnet." + UUID().uuidString
        let defaults = UserDefaults(suiteName: identifier)!
        defer { defaults.removePersistentDomain(forName: identifier) }
        let root = URL(fileURLWithPath: #filePath).deletingLastPathComponent().deletingLastPathComponent()
            .appendingPathComponent("work/tailscale/mac/test-" + UUID().uuidString)
        defer { try? FileManager.default.removeItem(at: root) }
        let base = root.appendingPathComponent("dual")
        let executable = URL(fileURLWithPath: CommandLine.arguments[0])
        try await migrationChecks(directory: root.appendingPathComponent("migration"), executable: executable)
        let daemon = EmbeddedTailnet(defaults: defaults, executable: executable, directory: base)
        let pathFixture = base.appendingPathComponent("peer-path")
        let bridgeFixture = base.appendingPathComponent("bridge-routes")
        let needsLogin = base.appendingPathComponent("needs-login")
        func log(_ source: TailnetSource) -> String {
            (try? String(contentsOf: base.appendingPathComponent("requests-" + source.rawValue), encoding: .utf8)) ?? ""
        }

        let control = "https://headscale.example:8443"
        let normalized = try EmbeddedTailnet.normalizedControlURL(" \n\(control) \t")
        let subpath = try EmbeddedTailnet.normalizedControlURL("HTTPS://HEADSCALE.EXAMPLE:443/office///")
        let loopbackURL = try EmbeddedTailnet.normalizedControlURL("HTTP://LOCALHOST:80/")
        let ipv6 = try EmbeddedTailnet.normalizedControlURL("https://[2001:0DB8::0001]:443/")
        try require(normalized == control && subpath == "https://headscale.example/office" &&
                    loopbackURL == "http://localhost" && ipv6 == "https://[2001:db8::1]" && daemon.customControlURL.isEmpty,
                    "控制服务器地址规范化结果错误")
        for value in ["http://headscale.example", "http://localhost.evil.example", "https:///headscale.example",
                      "https://user:pass@headscale.example", "https://headscale.example?token=example",
                      "https://headscale.example#login", "https://headscale.example:0", "https://headscale.example:65536"] {
            do {
                _ = try EmbeddedTailnet.normalizedControlURL(value)
                throw CocoaError(.coderInvalidValue)
            } catch is DeskError {}
        }
        try require(EmbeddedTailnet.loginURL("https://login.tailscale.com/a/example") != nil &&
                    EmbeddedTailnet.loginURL("https://controlplane.tailscale.com:443/a/example") != nil &&
                    EmbeddedTailnet.loginURL("https://login.tailscale.com:8443/a/example") == nil &&
                    EmbeddedTailnet.loginURL("https://login.tailscale.com.example.invalid/a/example") == nil &&
                    EmbeddedTailnet.loginURL("https://evil@login.tailscale.com/a/example") == nil &&
                    EmbeddedTailnet.loginURL("https://HEADSCALE.example:8443/register?key=sample", controlURL: control) != nil &&
                    EmbeddedTailnet.loginURL("http://localhost:80/register", controlURL: loopbackURL) != nil &&
                    EmbeddedTailnet.loginURL("https://headscale.example/a/example", controlURL: "https://headscale.example:443") != nil &&
                    EmbeddedTailnet.loginURL("https://headscale.example:8443/a/example") == nil,
                    "登录浏览器未按官方或自建控制服务来源验证")
        for value in ["https://login.tailscale.com/a/example", "file:///tmp/test", "http://headscale.example:8443/register",
                      "https://headscale.example/register", "https://headscale.example:8444/register",
                      "https://headscale.example.other.invalid:8443/register", "https://user:pass@headscale.example:8443/register"] {
            try require(EmbeddedTailnet.loginURL(value, controlURL: control) == nil, "登录浏览器接受了不同来源或含凭据的地址")
        }

        try daemon.setCustomControlURL(control)
        try require(daemon.customControlURL == control && defaults.string(forKey: "embeddedHeadscaleControlURL") == control,
                    "禁用时未保存自建控制服务配置")
        daemon.setSharing(port: remotePort)
        try require(!FileManager.default.fileExists(atPath: base.path), "未启用时启动了组件")
        daemon.login(.official)
        try await eventually("官方节点未发布正在运行的共享端口") {
            !daemon.official.changingAccount && daemon.official.ip == "100.99.0.1" &&
            daemon.official.shared == .init(port: remotePort, udp: false)
        }
        try require(log(.official).contains("launch official\n") && daemon.official.peerPath == nil && daemon.official.peerRelay == nil,
                    "官方节点传入了控制服务或没有路径时回报了路径")
        let mode = try FileManager.default.attributesOfItem(atPath: base.path)[.posixPermissions] as? NSNumber
        try require(mode?.intValue == 0o700, "节点状态目录权限错误")

        try Data().write(to: needsLogin, options: .atomic)
        try Data("derp".utf8).write(to: pathFixture, options: .atomic)
        daemon.login(.custom)
        try await eventually("自建节点未进入独立的待登录状态") {
            daemon.custom.state == "NeedsLogin" && !daemon.custom.changingAccount && daemon.official.isRunning
        }

        let loopback = NWParameters.udp
        loopback.requiredLocalEndpoint = .hostPort(host: "127.0.0.1", port: .any)
        let udp = try NWListener(using: loopback)
        defer { udp.cancel() }
        udp.newConnectionHandler = { $0.cancel() }
        try await startListener(udp)
        let bound = udp.port!.rawValue
        var sharingReady = false
        daemon.setSharing(port: bound)
        daemon.datagramReadiness(udp, ready: true)
        daemon.afterSharingChanges { sharingReady = true }
        try await eventually("待登录节点阻塞了官方节点的 UDP 共享") {
            sharingReady && daemon.official.shared == .init(port: bound, udp: true) &&
            daemon.custom.shared.port == 0 && !log(.custom).contains("share ")
        }
        try FileManager.default.removeItem(at: needsLogin)
        try await eventually("自建节点连接后没有自动补发最新 TCP / UDP 共享") {
            daemon.custom.isRunning && daemon.custom.ip == "100.99.0.2" && daemon.custom.shared == daemon.official.shared &&
            daemon.custom.peerPath == "derp" && daemon.custom.peerRelay == "hkg"
        }
        try require(daemon.hasAnyRunningNode && daemon.shared == .init(port: bound, udp: true),
                    "双节点共享总览没有报告已确认的 TCP / UDP 端口")

        daemon.retireDatagram(udp)
        try await eventually("撤销 UDP 时影响了 TCP 或未撤销两个节点的 UDP") {
            daemon.official.shared == .init(port: bound, udp: false) && daemon.custom.shared == daemon.official.shared
        }
        var released = false
        daemon.setSharing(port: 0) { released = true }
        try require(!released, "撤回通知尚未到达就释放了本机端口")
        try await eventually("停止共享后仍有节点暴露本机端口") {
            released && daemon.shared.port == 0 && log(.official).contains("share 0\n") && log(.custom).contains("share 0\n")
        }

        let (official, closeOfficial) = try await open { ready, failed in
            daemon.bridge(host: "100.100.0.2", port: remotePort, preferredSource: .custom, ready: ready, failed: failed)
        }
        try require(official.source == .official && official.localPort == 34907 && official.controlURL == nil &&
                    official.fallback == nil, "唯一命中官方节点时被自建来源提示覆盖")
        closeOfficial()
        try await eventually("断开后未关闭官方转发桥") { log(.official).contains("close 34907\n") }

        let (custom, closeCustom) = try await open { ready, failed in
            daemon.bridge(host: "100.100.0.4", port: remotePort, preferredSource: .official, ready: ready, failed: failed)
        }
        try require(custom.source == .custom && custom.localPort == 34909 && custom.controlURL == control &&
                    custom.fallback == nil, "唯一命中自建节点时被官方来源提示覆盖")
        closeCustom()

        let orderingCases: [(String, TailnetSource?, String?, TailnetSource)] = [
            ("100.100.0.5", nil, nil, .custom),
            ("100.100.0.5", .official, nil, .official),
            ("100.100.0.7", .custom, "https://different.example", .official),
            ("100.100.0.7", .custom, control, .custom)
        ]
        for (host, preferred, url, expected) in orderingCases {
            let (bridge, close) = try await open { ready, failed in
                daemon.bridge(host: host, port: remotePort, preferredSource: preferred, preferredControlURL: url,
                              ready: ready, failed: failed)
            }
            try require(bridge.source == expected && bridge.fallback?.source != expected && bridge.fallback != nil,
                        "双命中没有按有效来源提示和在线状态排序")
            close()
        }

        for (host, expected) in [("100.99.0.1", "本机自身"), ("100.100.0.99", "官方 Tailscale与自建 Tailscale")] {
            do {
                let (_, close) = try await open { ready, failed in daemon.bridge(host: host, port: remotePort, ready: ready, failed: failed) }
                close()
                throw CocoaError(.coderInvalidValue)
            } catch let error as DeskError {
                try require(error.localizedDescription.contains(expected), "无匹配对端时没有返回可解释的错误")
            }
        }
        try await collisionCheck(daemon: daemon, directory: base, control: control)

        let replyGate = base.appendingPathComponent(bridgeReplyGate)
        try Data().write(to: replyGate, options: .atomic)
        var cancelledCompleted = false
        let openLine = "open \(remotePort)\n"
        let preCancellationOpens = log(.official).components(separatedBy: openLine).count
        let cancel = daemon.bridge(host: "100.100.0.2", port: remotePort, ready: { _ in cancelledCompleted = true },
                                   failed: { _ in cancelledCompleted = true })
        try await eventually("组件未开始待取消的连接") {
            log(.official).components(separatedBy: openLine).count == preCancellationOpens + 1
        }
        cancel()
        try FileManager.default.removeItem(at: replyGate)
        try await eventually("取消过程中建立的端口没有释放") { log(.official).components(separatedBy: "close 34907\n").count == 3 }
        try require(!cancelledCompleted, "已取消的连接继续启动")

        try Data(#"{"34907":{"path":"direct"},"34908":{"path":"derp","relay":"test"}}"#.utf8).write(to: bridgeFixture, options: .atomic)
        var firstRoutes: [(String?, String?)] = []
        var secondRoutes: [(String?, String?)] = []
        var bridgeError: String?
        let closeFirst = daemon.bridge(host: "100.100.0.2", port: remotePort, ready: { _ in }, failed: { bridgeError = $0 },
                                       peerRouteChanged: { firstRoutes.append(($0, $1)) })
        let closeSecond = daemon.bridge(host: "100.100.0.3", port: remotePort, ready: { _ in }, failed: { bridgeError = $0 },
                                        peerRouteChanged: { secondRoutes.append(($0, $1)) })
        try await eventually("并发连接没有各自收到实时路径") {
            firstRoutes.last?.0 == "direct" && secondRoutes.last?.0 == "derp" && secondRoutes.last?.1 == "test"
        }
        closeFirst()
        try await eventually("关闭连接后未撤销旧路径观察") {
            log(.official).components(separatedBy: "close 34907\n").count == 4
        }
        let firstEvents = firstRoutes.count
        try Data(#"{"34907":{"path":"derp","relay":"other"}}"#.utf8).write(to: bridgeFixture, options: .atomic)
        var reusedRoutes: [(String?, String?)] = []
        let closeReused = daemon.bridge(host: "100.100.0.2", port: remotePort, ready: { _ in }, failed: { bridgeError = $0 },
                                        peerRouteChanged: { reusedRoutes.append(($0, $1)) })
        try await eventually("复用端口沿用了旧路径，或缺省路径仍被报告为中继") {
            reusedRoutes.last?.0 == "derp" && reusedRoutes.last?.1 == "other" &&
            secondRoutes.count == 2 && secondRoutes.last?.0 == nil
        }
        try require(firstRoutes.count == firstEvents && bridgeError == nil, "已关闭的连接收到复用端口的路径事件")
        closeSecond()

        try Data("direct".utf8).write(to: pathFixture, options: .atomic)
        daemon.login(.custom)
        try await eventually("自建节点未发布 P2P 路径或沿用了上一条 DERP 区域") {
            !daemon.custom.changingAccount && daemon.custom.peerPath == "direct" && daemon.custom.peerRelay == nil
        }
        try FileManager.default.removeItem(at: pathFixture)
        daemon.login(.custom)
        try await eventually("省略路径字段后没有清除 P2P 路径") {
            !daemon.custom.changingAccount && daemon.custom.peerPath == nil && daemon.custom.peerRelay == nil
        }

        let replacement = "https://other-headscale.example"
        try daemon.setCustomControlURL(replacement)
        try await eventually("更换控制服务后自建节点没有独立重启") {
            daemon.custom.isRunning && log(.custom).contains("launch \(replacement)\n")
        }
        try require(daemon.official.isRunning && log(.official).components(separatedBy: "launch official\n").count == 2 &&
                    reusedRoutes.count == 1, "更换自建控制服务影响了仍活跃的官方节点或桥")
        try daemon.setCustomControlURL("")
        try require(!daemon.custom.enabled && daemon.custom.peerPath == nil && daemon.official.isRunning,
                    "清空自建配置没有独立停用自建节点")
        try daemon.setCustomControlURL(control)
        daemon.login(.custom)
        try await eventually("配置恢复后无法登录自建节点") { daemon.custom.isRunning && !daemon.custom.changingAccount }
        daemon.disable(.official, logout: false)
        try await eventually("停用官方节点影响了正在运行的自建节点") {
            !daemon.official.enabled && !daemon.official.changingAccount && daemon.custom.isRunning
        }
        try require(!log(.official).contains("logout 0\n") && !defaults.bool(forKey: "embeddedTailnetEnabled") &&
                    defaults.bool(forKey: "embeddedHeadscaleEnabled"), "暂时停用调用了登出或写错了启用状态")
        try require(reusedRoutes.count == 2 && reusedRoutes.last?.0 == nil, "停止组件后没有同步清除连接的旧路径")
        closeReused()
        daemon.login(.official)
        try await eventually("停用后无法恢复官方节点") { daemon.official.isRunning && !daemon.official.changingAccount }
        daemon.disable(.custom, logout: true)
        try await eventually("自建退出账号影响了官方节点") {
            !daemon.custom.enabled && !daemon.custom.changingAccount && daemon.official.isRunning
        }
        try require(log(.custom).contains("logout 0\n") && !defaults.bool(forKey: "embeddedHeadscaleEnabled"), "自建退出账号未完成")
        daemon.disable(.official, logout: true)
        try await eventually("官方退出账号后仍然启用") { !daemon.hasAnyEnabledNode && !daemon.official.changingAccount }
        try require(log(.official).contains("logout 0\n") && !defaults.bool(forKey: "embeddedTailnetEnabled"), "官方退出账号未完成")
        print("PASS Embedded official Tailscale and Headscale migration, independent controls, dual sharing, peer routing and authenticated fallback (synthetic helpers and loopback TLS)")
    }
}
