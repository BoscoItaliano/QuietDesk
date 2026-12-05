import AppKit
import CoreMedia
import CoreVideo
import Network
@testable import QuietDesk
@testable import QuietDeskCore

private struct CheckFailure: LocalizedError {
    let errorDescription: String?
    init(_ text: String) { errorDescription = text }
}

private struct OfflineBridge: AccountKernelBridge {
    func request(_ json: Data) async throws -> Data { throw CheckFailure("Fixture has no account server") }
}

@main
struct ScreenWallChecks {
    @MainActor
    static func main() async {
        do { try await run() }
        catch { print("FAIL screen wall: \(error.localizedDescription)"); exit(1) }
    }

    @MainActor
    private static func run() async throws {
        guard Bundle.main.bundleIdentifier == "local.quietdesk.checks.screen-wall" else {
            throw CheckFailure("Expected the isolated screen wall bundle")
        }
        _ = NSApplication.shared
        let first = AccountPeerState(uuid: UUID(), nid: 210_000_001, name: "Synthetic A", platform: "macos",
                                     online: true, status: .connectable)
        let second = AccountPeerState(uuid: UUID(), nid: 210_000_002, name: "Synthetic B", platform: "macos",
                                      online: true, status: .connectable)
        let snapshot = AccountStateSnapshot(rev: 1, phase: .loggedIn, server: .init(url: "https://screen-wall.invalid"),
            account: .init(id: UUID(), username: "fixture", displayName: "Synthetic Account"),
            device: .init(uuid: UUID(), name: "Synthetic Viewer"), devices: [first, second])
        let services = DeskServices(account: AccountModel(bridge: OfflineBridge(), remembersConfiguration: false,
                                                          snapshot: snapshot))
        let models = DeskModels(services: services)
        models.screenWall.add(first, models: models)
        models.screenWall.add(second, models: models)
        models.screenWall.add(first, models: models)
        guard models.screenWall.tiles.count == 2, models.viewerSessions.isEmpty else {
            throw CheckFailure("Manual selection reused a desktop session or added a duplicate device")
        }
        let firstTile = models.screenWall.tiles[0]
        firstTile.launchControl()
        guard let control = models.viewerSessions.first, models.viewerSessions.count == 1,
              control.screenWallTile == nil, control !== firstTile.session,
              control.address == firstTile.session.address else {
            throw CheckFailure("Opening a tile did not open a separate desktop session for exactly that device")
        }
        models.disconnectViewerSession(id: control.sessionID)
        models.screenWall.pause()
        guard models.screenWall.tiles.allSatisfy({ !$0.session.active && $0.image == nil && $0.endStatus != nil }) else {
            throw CheckFailure("Background pause did not stop every pending tile")
        }
        models.screenWall.tiles.forEach { $0.start() }
        try await wait("The real account entry did not surface an unavailable route") {
            models.screenWall.tiles.allSatisfy { $0.session.connectionError != nil && $0.image == nil }
        }
        models.screenWall.remove(firstTile)
        guard models.screenWall.tiles.first?.title == second.name else {
            throw CheckFailure("Manual removal changed another target")
        }
        models.screenWall.close()
        print("PASS product account entry, duplicate selection, single-target desktop action, background pause and route failure")

        let video = try await syntheticVideo()
        let key = PairingKey(data: Data(repeating: 0x47, count: 32), approvedConnectionID: UUID(), scope: .desktop)
        let legacy = PairingKey(data: Data(repeating: 0x29, count: 32))
        let parameters = try ConnectionApproval.serverParameters(legacyKey: legacy,
            lookup: { $0 == key.approvedConnectionID ? key : nil })
        parameters.requiredLocalEndpoint = .hostPort(host: "127.0.0.1", port: .any)
        let listener = try NWListener(using: parameters)

        let hello = try Wire.json(.hello, Hello(name: "Synthetic Mac", width: 480, height: 270,
            settings: ScreenWallStream.settings, canControl: false, organizationWatermark: true))
        var hosts: [NWEndpoint: Peer] = [:]
        listener.newConnectionHandler = { connection in
            Task { @MainActor in
                let host = Peer(connection: connection)
                hosts[connection.endpoint] = host
                host.onReady = { [weak host] in
                    guard let host else { return }
                    let role = MediaSecureTransport.negotiatedRole(on: connection)
                    switch role {
                    case .screenWall:
                        guard ConnectionApproval.authenticatedCredential(on: connection)?.id == key.approvedConnectionID else {
                            host.close("Fixture credential not authenticated")
                            return
                        }
                        host.send(hello)
                        host.send(video)
                    case nil:
                        host.send(Message(.controlStatus))
                    default: host.close("Unexpected test role")
                    }
                }
                host.start()
            }
        }
        var ready = false
        listener.stateUpdateHandler = { state in
            if case .ready = state { DispatchQueue.main.async { ready = true } }
        }
        listener.start(queue: DispatchQueue(label: "screen-wall-fixture.listener"))
        defer { listener.cancel(); hosts.values.forEach { $0.close() } }
        try await wait("Loopback listener did not start") { ready }
        guard let port = listener.port, port != .any else { throw CheckFailure("Listener did not bind a port") }

        let normal = Peer(connection: NWConnection(host: "127.0.0.1", port: port, using: SecureTransport.parameters(key: key)))
        defer { normal.close() }
        var normalMessage = false
        normal.onMessage = { message in DispatchQueue.main.async { normalMessage = message.kind == .controlStatus } }
        normal.start()
        try await wait("Existing desktop prefix failed after adding the wall role") { normalMessage }
        print("PASS existing desktop transport still negotiates independently")

        var tiles: [ScreenWallTile] = []
        var peers: [Peer] = []
        var sockets: [NWConnection] = []
        defer { peers.forEach { $0.close() } }
        for count in [4, ScreenWallStream.maximumDevices] {
            let start = ContinuousClock.now
            let cpuBefore = resources().cpu
            while tiles.count < count {
                let name = "Synthetic Mac \(tiles.count + 1)"
                let tile = ScreenWallTile(title: name, machineID: UUID(), session: DeskModel(mode: .viewer, services: services, screenWallViewer: true),
                                          launchWall: {}, launchControl: {})
                let connection = NWConnection(host: "127.0.0.1", port: port,
                    using: try MediaSecureTransport.tlsParameters(key: key, roles: [.screenWall]))
                let peer = Peer(connection: connection, handshakeTimeout: 25)
                peer.onMessageHandled = { [weak peer, weak tile] message, resume in
                    DispatchQueue.main.async {
                        guard let peer, let tile else { resume(); return }
                        tile.receive(message, peer: peer, expectedRelayID: nil, resume: resume) { _ in }
                    }
                }
                peer.onClose = { [weak tile] _ in
                    DispatchQueue.main.async { tile?.invalidateImage() }
                }
                peer.start()
                tiles.append(tile)
                peers.append(peer)
                sockets.append(connection)
            }
            try await wait("Expected \(count) independently decoded synthetic tiles") {
                tiles.allSatisfy { $0.image?.width == 480 && $0.lastFrame != nil }
            }
            let bodyBytes = peers.reduce(0 as UInt64) { $0 + $1.trafficMeter.snapshot().totals.receivedBytes }
            let usage = resources()
            let cpu = String(format: "%.3f", usage.cpu - cpuBefore)
            print("PASS \(count) tiles, first frames \(start.duration(to: .now)), \(bodyBytes) received bytes, CPU \(cpu)s, peak RSS \(usage.peakBytes) bytes")
        }

        guard let rendered = tiles.first?.image, containsWatermark(rendered) else {
            throw CheckFailure("The encoded organization watermark did not reach the rendered tile")
        }
        print("PASS organization watermark survived H.264 encoding and tile decoding")

        guard let lastFrame = tiles[0].lastFrame,
              !tiles[0].isFrameStale(at: lastFrame.addingTimeInterval(4)),
              tiles[0].isFrameStale(at: lastFrame.addingTimeInterval(5)),
              tiles[0].image != nil, tiles[0].endStatus == nil else {
            throw CheckFailure("Picture freshness changed the image or ended a live connection")
        }
        print("PASS a live tile with no recent frames retains its image and reports it as stale")

        let rejected = ScreenWallTile(title: "Refused Mac", machineID: UUID(), session: DeskModel(mode: .viewer, services: services, screenWallViewer: true),
                                     launchWall: {}, launchControl: {})
        let termination = try SessionTermination(.ended).message()
        rejected.receive(termination, peer: peers[0], expectedRelayID: nil, resume: {}) { _ in }
        guard rejected.image == nil, rejected.lastFrame == nil, rejected.endStatus != nil else {
            throw CheckFailure("Refusal displayed a frame")
        }
        rejected.receive(try SessionTermination(.ended, screenWallFailure: .captureUnavailable).message(),
                         peer: peers[0], expectedRelayID: nil, resume: {}) { _ in }
        guard rejected.endStatus == QuietDeskText.text("对方无法采集或编码屏幕，请检查共享显示器和屏幕录制权限"),
              rejected.image == nil else {
            throw CheckFailure("Capture failure was hidden behind a generic termination")
        }
        let future = try SessionTermination.read(Data(#"{"operation":"ended","wallFailure":"future"}"#.utf8))
        guard future.operation == .ended, future.screenWallFailure == nil else {
            throw CheckFailure("Unknown failure code did not use the legacy fallback")
        }
        print("PASS screen-wall failure reason, legacy refusal and future-code fallback")
        guard let revokeAddress = sockets[0].currentPath?.localEndpoint, let revokeHost = hosts[revokeAddress],
              let failedAddress = sockets[1].currentPath?.localEndpoint, let failedHost = hosts[failedAddress] else {
            throw CheckFailure("Could not resolve the two synthetic host sockets")
        }
        let stoppedAt = ContinuousClock.now
        revokeHost.closeAfterSessionTermination(notify: true)
        failedHost.close("Synthetic network break")
        try await wait("The revoked tile or disconnected tile retained its image") {
            tiles[0].image == nil && tiles[1].image == nil
        }
        guard tiles[0].image == nil, tiles[0].lastFrame != nil, tiles[2].image != nil else {
            throw CheckFailure("Revocation disturbed another tile or erased its last-update timestamp")
        }
        guard !tiles[0].isFrameStale(at: Date.distantFuture) else {
            throw CheckFailure("A cleared tile was still reported as stale")
        }
        tiles[2].invalidateImage()
        tiles[2].receive(video, peer: peers[2], expectedRelayID: nil, resume: {}) { _ in }
        guard tiles[2].image == nil, tiles[3].image != nil else {
            throw CheckFailure("A stale packet repainted a cleared tile")
        }
        print("PASS live, refused and disconnected tiles, network failure, revocation and cleared image cache (cleared in \(stoppedAt.duration(to: .now)))")


    }

    private static func containsWatermark(_ image: CGImage) -> Bool {
        let bitmap = NSBitmapImageRep(cgImage: image)
        return [0, image.height - 48].contains { top in
            var bright = 0
            for y in stride(from: top, to: top + 48, by: 2) {
                for x in stride(from: 0, to: image.width - 40, by: 2) {
                    if let color = bitmap.colorAt(x: x, y: y)?.usingColorSpace(.deviceRGB), color.redComponent > 0.8 {
                        bright += 1
                    }
                }
            }
            return bright > 40
        }
    }

    private static func resources() -> (cpu: Double, peakBytes: Int) {
        var usage = rusage()
        getrusage(RUSAGE_SELF, &usage)
        let seconds = Double(usage.ru_utime.tv_sec + usage.ru_stime.tv_sec)
        let microseconds = Double(usage.ru_utime.tv_usec + usage.ru_stime.tv_usec)
        return (seconds + microseconds / 1_000_000, usage.ru_maxrss)
    }

    @MainActor
    private static func wait(_ failure: String, until condition: () -> Bool) async throws {
        let deadline = ContinuousClock.now + .seconds(30)
        while !condition() {
            guard ContinuousClock.now < deadline else { throw CheckFailure(failure) }
            try await Task.sleep(for: .milliseconds(20))
        }
    }

    private static func syntheticVideo() async throws -> Message {
        let encoder = try VideoEncoder(width: 480, height: 270, settings: ScreenWallStream.settings)
        defer { encoder.stop() }
        var image: CVPixelBuffer?
        let attributes = [kCVPixelBufferIOSurfacePropertiesKey: [:]] as CFDictionary
        guard CVPixelBufferCreate(nil, 480, 270, kCVPixelFormatType_32BGRA, attributes, &image) == kCVReturnSuccess,
              let image else { throw CheckFailure("Could not allocate a synthetic frame") }
        CVPixelBufferLockBaseAddress(image, [])
        if let bytes = CVPixelBufferGetBaseAddress(image) {
            memset(bytes, 48, CVPixelBufferGetDataSize(image))
        }
        CVPixelBufferUnlockBaseAddress(image, [])
        let stamped = try OrganizationWatermark().apply(to: image)
        let packet: VideoPacket = try await CallbackOperation.run { finish in
            encoder.onOutput = finish
            encoder.onDropped = { _ in finish(.failure(CheckFailure("Synthetic frame was dropped"))) }
            do { try encoder.encode(stamped, time: .zero, sequence: 1, forceKeyFrame: true) }
            catch { finish(.failure(error)) }
        }
        return try Message(.video, packet.encode())
    }
}
