import AppKit
import Foundation
import Network
import QuietDeskCore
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
