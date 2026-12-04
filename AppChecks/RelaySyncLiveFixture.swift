import Foundation
import Network
import QuietDeskCore

struct RelaySyncCheckFailure: LocalizedError {
    let reason: String
    var errorDescription: String? { reason }
    init(_ reason: String) { self.reason = reason }
}

final class RelaySyncLiveFixture {
    struct Manifest: Decodable {
        let type: String
        let origin: String
        let fingerprint: String
        let username: String
        let endpoint: String
        let certSHA256: String
        let alternative: String
    }

    private struct Ack: Decodable {
        let type: String
        let op: String
    }

    let password = UUID().uuidString + UUID().uuidString
    let manifest: Manifest
    private let fixture: Process
    private let writer: FileHandle
    private let reader: FileHandle
    private var stopped = false

    init(executable: URL) throws {
        let owner = Process()
        owner.executableURL = executable
        owner.arguments = ["-test.run=^TestNativeRelaySyncFixture$", "-test.timeout=0"]
        owner.environment = ProcessInfo.processInfo.environment.merging(["QUIETDESK_RELAY_SYNC_FIXTURE": "1"]) { _, new in new }
        let input = Pipe()
        let output = Pipe()
        owner.standardInput = input
        owner.standardOutput = output
        try owner.run()
        let inputHandle = input.fileHandleForWriting
        let outputHandle = output.fileHandleForReading
        do {
            try Self.write(["password": password], to: inputHandle)
            manifest = try Self.read(Manifest.self, from: outputHandle)
            guard manifest.type == "ready" else { throw RelaySyncCheckFailure("The real relay fixture did not become ready") }
        } catch {
            try? inputHandle.close()
            owner.waitUntilExit()
            throw error
        }
        fixture = owner
        writer = inputHandle
        reader = outputHandle
    }

    func removeNode() throws {
        try Self.write(["op": "delete"], to: writer)
        let ack = try Self.read(Ack.self, from: reader)
        guard ack.type == "ack", ack.op == "delete" else { throw RelaySyncCheckFailure("The fixture did not delete its relay") }
    }

    func restoreNode() throws {
        try Self.write(["op": "restore"], to: writer)
        let ack = try Self.read(Ack.self, from: reader)
        guard ack.type == "ack", ack.op == "restore" else { throw RelaySyncCheckFailure("The fixture did not restore its relay") }
    }

    func stop() {
        guard !stopped else { return }
        stopped = true
        try? writer.close()
        fixture.waitUntilExit()
        try? reader.close()
    }

    private static func write(_ payload: [String: String], to writer: FileHandle) throws {
        try writer.write(contentsOf: JSONEncoder().encode(payload) + Data([0x0a]))
    }

    private static func read<T: Decodable>(_ type: T.Type, from reader: FileHandle) throws -> T {
        var line = Data()
        while line.count < 4096, let byte = try reader.read(upToCount: 1), !byte.isEmpty {
            if byte.first == 0x0a { return try JSONDecoder().decode(type, from: line) }
            line.append(byte)
        }
        throw RelaySyncCheckFailure("The relay fixture returned an incomplete response")
    }
}

@MainActor
func waitForRelaySync<T>(_ label: String, _ check: () async throws -> T?) async throws -> T {
    let deadline = ContinuousClock.now + .seconds(12)
    repeat {
        if let result = try await check() { return result }
        try await Task.sleep(for: .milliseconds(40))
    } while ContinuousClock.now < deadline
    throw RelaySyncCheckFailure("Timed out waiting for " + label)
}

private final class RelayFixtureValue<T>: @unchecked Sendable {
    private let lock = NSLock()
    private var value: T?
    var last: T? { lock.withLock { value } }
    func set(_ value: T) { lock.withLock { self.value = value } }
}

@MainActor
func verifySyncedRelayEcho(endpoint: RelayEndpoint, credentials: RelayConfiguredCredentials) async throws {
    let queue = DispatchQueue(label: "quietdesk.relay-sync-fixture")
    let parameters = NWParameters.tcp
    parameters.requiredLocalEndpoint = .hostPort(host: "127.0.0.1", port: .any)
    let listener = try NWListener(using: parameters)
    defer { listener.cancel() }
    let localPort = RelayFixtureValue<UInt16>()
    listener.stateUpdateHandler = { [weak listener] state in
        if case .ready = state, let port = listener?.port { localPort.set(port.rawValue) }
    }
    let sent = Data("synthetic private relay echo".utf8)
    listener.newConnectionHandler = { connection in
        connection.start(queue: queue)
        connection.receive(minimumIncompleteLength: sent.count, maximumLength: sent.count) { data, _, _, _ in
            connection.send(content: data, completion: .contentProcessed { _ in connection.cancel() })
        }
    }
    listener.start(queue: queue)
    let port = try await waitForRelaySync("the authenticated echo listener") { localPort.last }

    let device = UUID()
    let owner = try PairingKey.generate()
    let registration = try RelayHostRegistration(endpoint: endpoint, credential: .accessKey(credentials.accessKey),
        deviceID: device, ownerKey: owner.data, localPort: port,
        trustedCertificate: credentials.certificate, leafPin: credentials.leafPin)
    defer { registration.stop() }
    let registered = RelayFixtureValue<Bool>()
    registration.onStatus = { status in
        if case .online = status { registered.set(true) }
    }
    registration.start()
    _ = try await waitForRelaySync("the access-key relay registration") { registered.last }

    let bridge = try RelayViewerBridge(endpoint: endpoint, credential: .accessKey(credentials.accessKey), deviceID: device,
        udpEnabled: false, trustedCertificate: credentials.certificate, leafPin: credentials.leafPin)
    defer { bridge.stop() }
    let dialPort = RelayFixtureValue<UInt16>()
    bridge.onReady = { dialPort.set($0) }
    bridge.start()
    let readyPort = try await waitForRelaySync("the account-configured relay connection") { dialPort.last }
    guard let resolved = NWEndpoint.Port(rawValue: readyPort) else { throw RelaySyncCheckFailure("Invalid relay forward port") }
    let connection = NWConnection(host: "127.0.0.1", port: resolved, using: .tcp)
    defer { connection.cancel() }
    let received = RelayFixtureValue<Data>()
    connection.start(queue: queue)
    connection.send(content: sent, completion: .contentProcessed { _ in })
    connection.receive(minimumIncompleteLength: sent.count, maximumLength: sent.count) { data, _, _, _ in
        if let data { received.set(data) }
    }
    let echoed = try await waitForRelaySync("the real relay echo bytes") { received.last }
    guard echoed == sent else { throw RelaySyncCheckFailure("The relay changed the echoed payload") }
}
