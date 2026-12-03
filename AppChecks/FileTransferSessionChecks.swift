import Foundation
import Network
import QuietDeskCore

@main
struct FileTransferSessionChecks {
    @MainActor
    static func main() async {
        do { try await run() }
        catch {
            FileHandle.standardError.write(Data("FAIL \(error.localizedDescription)\n".utf8))
            exit(1)
        }
    }

    @MainActor
    static func run() async throws {
        let fixture = URL(fileURLWithPath: CommandLine.arguments[1]).resolvingSymlinksInPath()
        let local = fixture.appendingPathComponent("local")
        let remote = fixture.appendingPathComponent("remote")
        let documents = local.appendingPathComponent("Documents")
        let folder = documents.appendingPathComponent("Folder")
        let large = folder.appendingPathComponent("large")
        for path in [folder.appendingPathComponent("empty"), remote] {
            try FileManager.default.createDirectory(at: path, withIntermediateDirectories: true)
        }
        let payload = Data(repeating: 0xa7, count: 3 * 1024 * 1024)
        try Data("header".utf8).write(to: folder.appendingPathComponent("a.txt"))
        try payload.write(to: large)
        try Data([1]).write(to: documents.appendingPathComponent("Other"))

        try require(FileTransferHostIngress.permits(enabled: true, desktopSharing: false, standalone: true),
                    "Standalone file hosting incorrectly requires desktop")
        try require(FileTransferHostIngress.permits(enabled: true, desktopSharing: true, standalone: false),
                    "Desktop host lost file transfer support")
        try require(!FileTransferHostIngress.permits(enabled: true, desktopSharing: false, standalone: false) &&
                    !FileTransferHostIngress.permits(enabled: false, desktopSharing: true, standalone: true),
                    "Host gating ignored service settings")

        let traffic = PortMappingTraffic()
        traffic.setDesktopActive(true)
        let key = try PairingKey.generate()
        let ingress = FileTransferHostIngress()
        let host = FileTransferHost(scope: .directoryOnly(remote), hostName: "远程测试机", traffic: traffic)
        ingress.replace(with: host)
        let listening = NotificationFlag()
        let accepted = NotificationFlag()
        let listener = try makeListener(key, ingress: ingress, ready: listening, accepted: accepted)
        try await until("File listener was not ready") { listening.value }
        guard let listeningPort = listener.port, listeningPort != .any else { throw DeskError.invalid("No upstream port") }
        defer { listener.cancel(); ingress.replace(with: nil) }

        let proxy = try RelayOpaqueProxy(target: listeningPort.rawValue)
        let ready = NotificationFlag()
        proxy.onReady = { ready.set() }
        proxy.start()
        defer { proxy.stop() }
        try await until("Opaque relay fixture was not ready") { ready.value }
        guard let port = proxy.port else { throw DeskError.invalid("No relay fixture port") }

        var routeAttempts: [String] = []
        let target = FileTransferTarget(identities: ["fixture"], title: "回退测试") {
            [
                .init(label: "直连") { _, failed in
                    routeAttempts.append("direct")
                    failed("直连不可达")
                    return {}
                },
                .init(label: "中继 · Loopback") { opened, _ in
                    routeAttempts.append("relay")
                    opened("127.0.0.1", port, key)
                    return {}
                }
            ]
        }
        let session = FileTransferWindowSession(target: target, deviceID: UUID(), traffic: traffic,
                                                localScope: .directoryOnly(local), initialLocalPath: documents.path)
        defer { session.shutdown() }
        session.open()
        do {
            try await until("File browser did not connect through relay fallback") {
                session.connection.ready && session.remote.quickLocations.count == 1 &&
                    session.remote.listing != nil && session.local.path == documents.path
            }
        } catch {
            throw DeskError.invalid("Relay fixture state: \(session.connection), routes: \(routeAttempts), listener accepted: \(accepted.value), local: \(session.local.path) / \(session.local.error ?? "-"), remote: \(session.remote.error ?? "-")")
        }
        try require(routeAttempts == ["direct", "relay"], "Route candidates did not fall back in order")
        try require(session.remote.path.isEmpty && session.remote.listing?.isVirtualRoot == true, "Remote did not start at computer root")
        session.navigate(.remote, to: remote.path)
        try await until("Remote listing did not navigate into directory") { session.remote.path == remote.path }
        try require(session.remote.canGoBack && session.remote.canGoUp, "Remote navigation history was not populated")
        session.saveMapping()
        try require(session.mappedRemotePath == remote.path, "Mapping did not capture the authorized remote directory")
        session.navigate(.remote, to: local.path)
        try await until("Out-of-scope remote path was not rejected") { session.remote.error != nil }
        session.saveMapping()
        try require(session.mappedRemotePath == remote.path, "A rejected directory replaced the mapping")
        session.refresh(.remote)
        try await until("Remote scoped directory did not refresh") { session.remote.error == nil && !session.remote.busy }
        session.selectAll(.local, selected: true)
        try require(session.canSend(.local), "Selected local items cannot be queued")
        session.enqueue(from: .local)
        try await until("Transfer did not begin") { session.tasks.first?.transferredBytes ?? 0 > 6 }
        session.pauseAll()
        try await until("Pause all did not pause both active and queued tasks") {
            session.tasks.count == 2 && session.tasks.allSatisfy { $0.state == .paused }
        }
        let committed = remote.appendingPathComponent("Folder/a.txt")
        try require(FileManager.default.fileExists(atPath: committed.path), "First nested file was not committed")
        let remoteFolder = remote.appendingPathComponent("Folder")
        let partial = try FileManager.default.contentsOfDirectory(atPath: remoteFolder.path).first { $0.hasSuffix(".qdpart") }
        try require(partial != nil, "Pause did not retain the current nested partial")
        session.startAll()
        traffic.setDesktopActive(false)
        try await until("Resumed folder and queued file did not complete") { session.tasks.allSatisfy { $0.state == .completed } }
        try require(try Data(contentsOf: remoteFolder.appendingPathComponent("large")) == payload, "Resumed folder has invalid bytes")
        try require(FileManager.default.fileExists(atPath: remoteFolder.appendingPathComponent("empty").path),
                    "Empty subdirectory was lost")
        try require(!FileManager.default.fileExists(atPath: remoteFolder.appendingPathComponent("a (2).txt").path),
                    "Resuming a folder retransferred a completed file")
        session.clearFinished()
        try require(session.tasks.isEmpty, "Clearing finished tasks left completed rows")

        traffic.setDesktopActive(true)
        try await until("Destination pane did not refresh after transfer") { session.remote.entries.contains { $0.name == "Folder" } }
        let selected = session.remote.entries.first { $0.name == "Folder" }!
        session.enqueue(from: .remote, entry: selected)
        try await until("Download did not start before cancel") { session.tasks.first?.transferredBytes ?? 0 > 6 }
        session.cancelAll()
        try await until("Cancel all did not complete cleanup") { session.tasks.first?.state == .cancelled }
        let localNames = try FileManager.default.contentsOfDirectory(atPath: folder.path)
        try require(!localNames.contains { $0.hasSuffix(".qdpart") }, "Cancel left a local partial")
        session.clearFinished()
        try require(session.tasks.isEmpty, "Clear finished did not remove cancelled work")

        ingress.replace(with: nil)
        try await until("Disabling file hosting did not close admitted sessions") { !session.connection.ready }
        ingress.replace(with: FileTransferHost(scope: .directoryOnly(remote), hostName: "恢复后", traffic: traffic))
        try await until("Transient disconnect did not reconnect through standby routes", seconds: 12) {
            if case .connected(let host, _) = session.connection { return host.hostName == "恢复后" }
            return false
        }
        try require(routeAttempts.count >= 4, "Reconnect bypassed the route resolver")
        let manager = FileTransferManager()
        let id = manager.open(.init(identities: ["machine", "first-record"], title: "First", routes: { [] }),
                              deviceID: nil, traffic: traffic)
        let alias = manager.open(.init(identities: ["machine", "second-record"], title: "Alias", routes: { [] }),
                                 deviceID: nil, traffic: traffic)
        try require(id == alias && manager.sessions.count == 1 && manager.hasWindowsOrTasks,
                    "Opening another record for the same machine created another window")
        manager.dismiss(id)
        try require(!manager.hasWindowsOrTasks, "Closing an idle transfer window kept it active")
        print("PASS file-transfer queue, gated file-only host, opaque relay fallback and reconnect")
    }

    static func makeListener(_ key: PairingKey, ingress: FileTransferHostIngress,
                             ready: NotificationFlag, accepted: NotificationFlag) throws -> NWListener {
        let parameters = try ConnectionApproval.serverParameters(legacyKey: key, lookup: { _ in nil })
        parameters.requiredLocalEndpoint = .hostPort(host: "127.0.0.1", port: .any)
        let listener = try NWListener(using: parameters)
        listener.stateUpdateHandler = { if case .ready = $0 { ready.set() } }
        listener.newConnectionHandler = { connection in
            accepted.set()
            let peer = Peer(connection: connection, handshakeTimeout: 5, heartbeatInterval: 1)
            peer.onReady = {
                if let host = ingress.host { host.accept(peer) }
                else { peer.close("独立文件传输未开启") }
            }
            peer.onClose = { [peer] _ in peer.onReady = nil }
            peer.start()
        }
        listener.start(queue: DispatchQueue(label: "checks.files.app-listener"))
        return listener
    }

    @MainActor
    static func until(_ reason: String, seconds: TimeInterval = 15, _ condition: () -> Bool) async throws {
        let deadline = SessionClock.uptime + seconds
        while !condition() {
            try require(SessionClock.uptime < deadline, reason)
            try await Task.sleep(for: .milliseconds(20))
        }
    }

    static func require(_ condition: @autoclosure () throws -> Bool, _ reason: String) throws {
        guard try condition() else { throw DeskError.invalid(reason) }
    }
}

final class NotificationFlag: @unchecked Sendable {
    private let lock = NSLock()
    private var ready = false
    var value: Bool { lock.withLock { ready } }
    func set() { lock.withLock { ready = true } }
}
