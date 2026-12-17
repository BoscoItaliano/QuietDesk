import AppKit
import CryptoKit
import Foundation
import Network
@testable import QuietDeskCore
@testable import QuietDesk

private struct DeskHostCheckError: LocalizedError {
    let errorDescription: String?
    init(_ text: String) { errorDescription = text }
}

private struct DeskHostAck: Decodable {}

private final class FileChannelClosure: @unchecked Sendable {
    private let lock = NSLock()
    private var ended = false
    var closed: Bool { lock.withLock { ended } }
    func finish() { lock.withLock { ended = true } }
}

private final class PendingMappingPeers: @unchecked Sendable {
    private let lock = NSLock()
    private var peers: [UUID: Peer] = [:]
    func put(_ peer: Peer, id: UUID) { lock.withLock { peers[id] = peer } }
    func take(_ id: UUID) -> Peer? { lock.withLock { peers.removeValue(forKey: id) } }
}

@main
struct AccountDeskHostChecks {
    @MainActor
    static func main() async {
        do { try await run() }
        catch {
            print("FAIL macOS DeskModel account host: \(error.localizedDescription)")
            exit(1)
        }
    }

    @MainActor
    private static func run() async throws {
        let args = CommandLine.arguments
        guard Bundle.main.bundleIdentifier == "local.quietdesk.account.wp13-checks",
              args.count == 5,
              let password = readLine(), !password.isEmpty else {
            throw DeskHostCheckError("The isolated DeskModel fixture bundle or login is missing")
        }
        _ = NSApplication.shared
        let fixtureRoot = URL(fileURLWithPath: args[2], isDirectory: true)
        let helper = URL(fileURLWithPath: args[1])
        let server = args[3]
        func makeAccount(_ name: String, capabilities: [String]) throws -> AccountKernelProcess {
            let key = try PairingKey.generate().data
            return AccountKernelProcess(executable: helper, stateDirectory: fixtureRoot.appendingPathComponent(name),
                                        testLoopback: true) {
                AccountKernelStart(storageKey: key, device: .init(name: name, platform: "macos", model: "Synthetic",
                    appVersion: "0.8.0", osVersion: "14", caps: capabilities), defaultServer: "", foreground: true)
            }
        }
        let host = try makeAccount("Desk model host", capabilities: ["host", "viewer", "qdax1", "scope-full1"])
        let viewer = try makeAccount("Desk model viewer", capabilities: ["viewer", "qdax1"])
        let account = AccountModel(bridge: host, remembersConfiguration: false)
        let services = DeskServices(account: account)
        let model = DeskModel(mode: .host, services: services)
        model.preventHostSleepOnExternalPower = false
        defer {
            model.stop()
            account.stop()
        }

        model.startHosting(interactive: false)
        guard !model.active, model.hostCodeNeedsSetup, model.hostCode.isEmpty, model.status.contains("配对码") else {
            throw DeskHostCheckError("A logged-out DeskModel did not require a real pairing code")
        }
        do {
            try await signIn(host, server: server, name: args[4], password: password)
            try await signIn(viewer, server: server, name: args[4], password: password)
            account.activate()
            try await wait("The host account was not published to DeskModel") { account.snapshot?.phase == .loggedIn }
            guard let snapshot = account.snapshot, !model.active else {
                throw DeskHostCheckError("Login started sharing without owner action")
            }
            let savedManualKey = try PairingKey.generate()
            let approvedManualDevice = UUID()
            services.portMappings.selectHostPairingKey(savedManualKey)
            services.portMappings.recordRemoteDevice(DeviceIdentity(id: approvedManualDevice, name: "Synthetic legacy mapping grant"))
            guard services.portMappings.trustedRemoteDevices.contains(where: { $0.id == approvedManualDevice }) else {
                throw DeskHostCheckError("Could not create an isolated legacy mapping grant")
            }
            let config = try model.hostListenerConfiguration()
            guard config.manualKey == nil else { throw DeskHostCheckError("Account startup created a manual pairing key") }
            // Screen capture stays outside the fixture. Start at the transition after display preparation.
            try model.startPreparedHostListener(.init(manualKey: config.manualKey, port: .any))
            do {
                try await wait("The actual DeskModel listener did not become ready") {
                    model.activeHostListenerPort != nil && !model.working
                }
            } catch {
                throw DeskHostCheckError("DeskModel listener startup failed: \(model.status) [active=\(model.active), working=\(model.working)]")
            }
            try await wait("The real kernel did not publish the DeskModel listener") {
                let state: AccountStateSnapshot = try await viewer.call("account.state", params: AccountStateParameters())
                return state.devices.contains { $0.uuid == snapshot.device.uuid && $0.status == .connectable }
            }
            // A second inbound session gets its own model; creating it must not withdraw the listener.
            let additionalSession = DeskModel(mode: .host, services: services, hostParent: model)
            try await Task.sleep(for: .seconds(2))
            let afterAdditionalSession: AccountStateSnapshot = try await viewer.call("account.state", params: AccountStateParameters())
            guard additionalSession.active, afterAdditionalSession.devices.contains(where: {
                $0.uuid == snapshot.device.uuid && $0.status == .connectable
            }) else {
                throw DeskHostCheckError("An additional inbound session reported the device as not sharing")
            }
            guard let portNumber = model.activeHostListenerPort, let port = NWEndpoint.Port(rawValue: portNumber),
                  model.hostCode.isEmpty, try KeyStore.load() == nil,
                  services.portMappings.trustedRemoteDevices.isEmpty else {
                throw DeskHostCheckError("Account-only DeskModel sharing exposed a manual pairing or mapping grant")
            }

            let connection = NWConnection(host: "127.0.0.1", port: port, using: .tcp)
            defer { connection.cancel() }
            try await ready(connection)
            let exchange = try await AccountExchange.request(connection: connection, bridge: viewer, target: .account(snapshot.device.uuid))
            guard case .approved(let credential, let peer) = exchange, peer.uuid == snapshot.device.uuid,
                  credential.scope == .full else {
                throw DeskHostCheckError("No-code DeskModel rejected a real account exchange")
            }
            let closed = FileChannelClosure()
            let file = try FileTransferClient(host: "127.0.0.1", port: port.rawValue, key: credential.pairingKey,
                clientName: "Synthetic file channel", localScope: .directoryOnly(fixtureRoot),
                onDisconnect: { _ in closed.finish() })
            _ = try await file.connect()
            try await wait("The actual DeskModel file service never accepted the authenticated session") {
                model.activeIncomingFileTransfers == 1 && !closed.closed
            }
            let viewerState: AccountStateSnapshot = try await viewer.call("account.state", params: AccountStateParameters())
            if ProcessInfo.processInfo.environment["QUIETDESK_ACCOUNT_INTEROP"] == "1" {
                guard let device = viewerState.devices.first(where: { $0.uuid == snapshot.device.uuid }) else {
                    throw DeskHostCheckError("The account directory lost the synthetic host")
                }
                let viewerAccount = AccountModel(bridge: viewer, remembersConfiguration: false, snapshot: viewerState)
                let viewerServices = DeskServices(account: viewerAccount)
                let viewerModel = DeskModel(mode: .viewer, services: viewerServices)
                let target = try viewerModel.fileTransferTarget(for: device)
                let files = FileTransferWindowSession(target: target, deviceID: viewerState.device.uuid,
                    traffic: viewerServices.fileTransferTraffic, localScope: .directoryOnly(fixtureRoot), initialLocalPath: fixtureRoot.path)
                files.open()
                defer { files.shutdown() }
                try await wait("The selected account device did not open its standalone file browser") { files.remote.listing != nil }
                guard let client = files.connectedClient, !viewerModel.connected else {
                    throw DeskHostCheckError("No standalone account file client was available")
                }
                try await checkFileBytes(client, root: fixtureRoot)
                guard let mappingRecord = viewerModel.portMappingRecord(for: device) else {
                    throw DeskHostCheckError("The account device menu could not resolve its standalone mapping record")
                }
                try await checkMappedTCP(port: port.rawValue, credential: credential, manager: services.portMappings,
                                         viewer: viewerModel, record: mappingRecord)
            }

            let deadline = ContinuousClock.now + .seconds(10)
            let _: DeskHostAck = try await host.call("account.devices.remove",
                params: ["uuid": viewerState.device.uuid.uuidString.lowercased()])
            try await wait("DeskModel did not close the revoked file channel within ten seconds", deadline: deadline) {
                closed.closed && model.activeIncomingFileTransfers == 0
            }
            let retired = try FileTransferClient(host: "127.0.0.1", port: port.rawValue, key: credential.pairingKey,
                                                 localScope: .directoryOnly(fixtureRoot))
            do {
                _ = try await retired.connect()
                throw DeskHostCheckError("Retired DeskModel credentials established a new file channel")
            } catch is FileTransferClientError {
                // The owning TLS socket has already closed before any file messages can be exchanged.
            }
            model.stop()
            services.portMappings.selectHostPairingKey(savedManualKey)
            guard services.portMappings.trustedRemoteDevices.contains(where: { $0.id == approvedManualDevice }) else {
                throw DeskHostCheckError("Account-only sharing deleted a previously approved manual mapping grant")
            }
        } catch {
            await host.stop()
            await viewer.stop()
            throw error
        }
        await host.stop()
        await viewer.stop()
        print("PASS real DeskModel code-free listener, explicit startup, authenticated file channel and ten-second revocation")
    }

    private static func checkFileBytes(_ client: FileTransferClient, root: URL) async throws {
        let source = root.appendingPathComponent("account-source.bin")
        let destination = root.appendingPathComponent("account-received", isDirectory: true)
        try FileManager.default.createDirectory(at: destination, withIntermediateDirectories: true)
        let payload = Data((0..<128 * 1024).map { UInt8(truncatingIfNeeded: $0 % 229) })
        try payload.write(to: source, options: .atomic)
        let result = try await client.upload(id: UUID(), sourcePath: source.path, destinationDirectory: destination.path,
                                             relativePath: "verified.bin", expectedSize: UInt64(payload.count), expectedModifiedAt: nil)
        let received = try Data(contentsOf: destination.appendingPathComponent("verified.bin"))
        guard result.bytes == UInt64(payload.count), SHA256.hash(data: received) == SHA256.hash(data: payload) else {
            throw DeskHostCheckError("The full-scope account file service changed the payload")
        }
        print("PASS account-only standalone file upload matches SHA-256")
    }

    @MainActor
    private static func checkMappedTCP(port: UInt16, credential: AccountSessionCredential, manager: PortMappingManager,
                                       viewer: DeskModel, record: ConnectionRecord) async throws {
        let queue = DispatchQueue(label: "quietdesk.wp20.mapping-target")
        let parameters = NWParameters.tcp
        parameters.requiredLocalEndpoint = .hostPort(host: "127.0.0.1", port: .any)
        let service = try NWListener(using: parameters)
        defer { service.cancel() }
        let input = Data("ping".utf8)
        let reply = Data("pong over mapping".utf8)
        service.newConnectionHandler = { connection in
            connection.start(queue: queue)
            connection.receive(minimumIncompleteLength: input.count, maximumLength: 64) { data, _, _, error in
                guard data == input, error == nil else { connection.cancel(); return }
                connection.send(content: reply, contentContext: .finalMessage, isComplete: true,
                                completion: .contentProcessed { _ in connection.cancel() })
            }
        }
        let targetPort: UInt16 = try await CallbackOperation.run { finish in
            service.stateUpdateHandler = {
                switch $0 {
                case .ready:
                    if let port = service.port?.rawValue { finish(.success(port)) }
                case .failed(let error): finish(.failure(error))
                default: break
                }
            }
            service.start(queue: queue)
        }
        let target = try PortMappingTarget(host: "127.0.0.1", port: targetPort)
        let restricted = try PortMappingViewer(host: "127.0.0.1", port: port, key: credential.pairingKey,
                                               target: target, localPort: 0, traffic: PortMappingTraffic())
        let authorization = Task { @MainActor in
            try await wait("The existing mapping target authorization did not run") { manager.pendingTargets.contains(target) }
            manager.decide(target, allow: false)
        }
        defer { restricted.stop(); authorization.cancel() }
        let rejection: String = try await CallbackOperation.run { finish in
            restricted.onState = { state in
                switch state {
                case .failed(let reason): finish(.success(reason))
                case .listening: finish(.failure(DeskHostCheckError("An unapproved mapping bound a listening port")))
                default: break
                }
            }
            restricted.start()
            queue.asyncAfter(deadline: .now() + 12) {
                finish(.failure(DeskHostCheckError("The actual DeskModel did not resolve the denied mapping")))
            }
        }
        try await authorization.value
        guard rejection == PortMappingControl.Rejection.denied.explanation else {
            throw DeskHostCheckError("The actual DeskModel did not preserve the mapping target denial")
        }
        let rule = PortMappingRule(id: UUID(), deviceID: record.id, name: "Account standalone mapping",
                                   localPort: 0, target: target, scope: .independent)
        defer { viewer.portMappings.stop(rule.id) }
        try viewer.startPortMapping(rule)
        try await wait("The directory account rule did not reach the real host authorization gate") {
            manager.pendingTargets.contains(target)
        }
        manager.decide(target, allow: false)
        try await wait("The directory account rule did not respect the real host's denial") {
            viewer.portMappings.states[rule.id] == .failed(PortMappingControl.Rejection.denied.explanation)
        }
        print("PASS Account directory standalone mapping reaches the host without a desktop session and enforces target approval")

        // The app requires a physical approval to permit a new target. This loopback
        // fixture authorizes its own synthetic target at the same protocol boundary.
        let host = PortMappingHost { request, _, finish in finish(request == target) }
        defer { host.stop() }
        let ingress = try ConnectionApproval.serverParameters(legacyKey: PairingKey.generate()) { id in
            id == credential.id ? credential.pairingKey : nil
        }
        let listener = try NWListener(using: ingress, on: .any)
        defer { listener.cancel() }
        let pending = PendingMappingPeers()
        listener.newConnectionHandler = { connection in
            let peer = Peer(connection: connection)
            let id = UUID()
            pending.put(peer, id: id)
            peer.onReady = {
                guard let peer = pending.take(id) else { return }
                peer.onReady = nil
                host.accept(peer, accountCredentialID: credential.id)
            }
            peer.onClose = { _ in _ = pending.take(id) }
            peer.start()
        }
        let fixturePort: UInt16 = try await CallbackOperation.run { finish in
            listener.stateUpdateHandler = {
                switch $0 {
                case .ready:
                    if let port = listener.port?.rawValue { finish(.success(port)) }
                case .failed(let error): finish(.failure(error))
                default: break
                }
            }
            listener.start(queue: queue)
        }
        let mapping = try PortMappingViewer(host: "127.0.0.1", port: fixturePort, key: credential.pairingKey,
                                            target: target, localPort: 0, traffic: PortMappingTraffic())
        defer { mapping.stop() }
        let localPort: UInt16 = try await CallbackOperation.run { finish in
            mapping.onState = { state in
                switch state {
                case .listening(let port, _): finish(.success(port))
                case .failed(let reason): finish(.failure(DeskHostCheckError(reason)))
                default: break
                }
            }
            mapping.start()
            queue.asyncAfter(deadline: .now() + 12) {
                finish(.failure(DeskHostCheckError("The authorized account mapping did not bind")))
            }
        }
        let flow = NWConnection(host: "127.0.0.1", port: NWEndpoint.Port(rawValue: localPort)!, using: .tcp)
        defer { flow.cancel() }
        try await ready(flow)
        let wire = TCPByteStream(flow)
        let deadline = wire.cancelAfter(seconds: 5)
        defer { deadline.cancel() }
        try await wire.send(input)
        guard try await wire.read(count: reply.count) == reply else {
            throw DeskHostCheckError("The account-scoped mapped TCP flow did not carry the target response")
        }
        print("PASS DeskModel denies an unapproved account mapping and the scoped fixture transports authorized TCP data")
    }

    private static func signIn(_ process: AccountKernelProcess, server: String, name: String, password: String) async throws {
        let _: DeskHostAck = try await process.call("account.server.set", params: ["url": server])
        let _: DeskHostAck = try await process.call("account.login.password", params: ["username": name, "password": password])
        try await wait("Synthetic DeskModel account login timed out") {
            let state: AccountStateSnapshot = try await process.call("account.state", params: AccountStateParameters())
            if let error = state.login.error { throw error }
            return state.phase == .loggedIn
        }
    }

    @MainActor
    private static func wait(_ message: String, deadline: ContinuousClock.Instant = ContinuousClock.now + .seconds(12),
                             until condition: () async throws -> Bool) async throws {
        repeat {
            if try await condition() { return }
            try await Task.sleep(for: .milliseconds(40))
        } while ContinuousClock.now < deadline
        throw DeskHostCheckError(message)
    }

    private static func ready(_ connection: NWConnection) async throws {
        let _: Void = try await CallbackOperation.run { resolve in
            connection.stateUpdateHandler = { state in
                switch state {
                case .ready: resolve(.success(()))
                case .failed(let error): resolve(.failure(error))
                case .cancelled: resolve(.failure(CancellationError()))
                default: break
                }
            }
            let queue = DispatchQueue(label: "quietdesk.wp13.desk-host.dial")
            queue.asyncAfter(deadline: .now() + 4) { resolve(.failure(DeskHostCheckError("DeskModel fixture TCP did not connect"))) }
            connection.start(queue: queue)
        }
        connection.stateUpdateHandler = nil
    }
}
