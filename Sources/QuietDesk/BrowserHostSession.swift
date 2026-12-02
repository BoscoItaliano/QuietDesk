import AppKit
import Foundation
import QuietDeskCore

struct BrowserHostConfiguration: Encodable {
    var origin = ""
    var target: String?
    var signal = ""
    var port = 0
    var turn = ""
    var user = ""
    var pass = ""
}

struct BrowserHostInvitation: Codable {
    let version: String
    let target: String?
    let origin: String
    let signal: String
    let route: String
    let fingerprint: String
    let ticket: String
    let expires: Int64

    var code: String {
        guard let data = try? JSONEncoder().encode(self) else { return "" }
        return data.base64EncodedString()
            .replacingOccurrences(of: "+", with: "-")
            .replacingOccurrences(of: "/", with: "_")
            .replacingOccurrences(of: "=", with: "")
    }
}

struct BrowserHostOffer: Codable, Sendable {
    let sdp: String
    let mac: String
}

struct BrowserHostAnswer: Codable, Sendable {
    let statement: String
    let signature: String
}

struct BrowserHostExchange: Encodable, Sendable {
    struct Registration: Encodable, Sendable {
        let origin: String
        let fingerprint: String
        let expires: Int64
    }
    let route: String
    var open: Registration?
    var answer: BrowserHostAnswer?
    var close = false
}

struct BrowserHostReply: Decodable, Sendable {
    let offer: BrowserHostOffer?
}

typealias BrowserHostRendezvous = @Sendable (BrowserHostExchange) async throws -> BrowserHostReply

struct BrowserHostAccount: Sendable {
    private struct Parameters: Encodable {
        let server: String
        let device: String
        let request: BrowserHostExchange
    }

    let bridge: any AccountKernelBridge
    let server: String
    let device: String

    init(bridge: any AccountKernelBridge, snapshot: AccountStateSnapshot) {
        self.bridge = bridge
        self.server = snapshot.server.url
        self.device = snapshot.device.uuid.uuidString.lowercased()
    }

    func configure(_ configuration: inout BrowserHostConfiguration) {
        configuration.target = device
        configuration.signal = server + "/api/v1/browser/signal"
        configuration.port = 0
    }

    func exchange(_ request: BrowserHostExchange) async throws -> BrowserHostReply {
        try await bridge.call("account.browserHost", params: Parameters(server: server, device: device, request: request))
    }
}

final class BrowserHostPipe: @unchecked Sendable {
    private struct Command: Encodable {
        let type: String
        var frame: Data?
        var grant: String?
    }

    private let input: FileHandle
    private let queue = DispatchQueue(label: "quietdesk.browser-host.pipe")
    private let frameSlot = DispatchSemaphore(value: 1)
    private let commandSlots = DispatchSemaphore(value: 8)

    init(input: FileHandle) {
        self.input = input
        _ = fcntl(input.fileDescriptor, F_SETNOSIGPIPE, 1)
    }

    func send<T: Encodable>(_ value: T) {
        queue.async { [self] in write(value) }
    }

    func command(_ type: String, grant: String? = nil) {
        guard commandSlots.wait(timeout: .now()) == .success else { return }
        queue.async { [self] in
            defer { commandSlots.signal() }
            write(Command(type: type, grant: grant))
        }
    }

    func frame(_ data: Data) {
        guard frameSlot.wait(timeout: .now()) == .success else { return }
        queue.async { [self] in
            defer { frameSlot.signal() }
            write(Command(type: "frame", frame: data))
        }
    }

    private func write<T: Encodable>(_ value: T) {
        guard var line = try? JSONEncoder().encode(value) else { return }
        line.append(10)
        try? input.write(contentsOf: line)
    }
}

@MainActor
final class BrowserHostSession: ObservableObject {
    private struct Event: Decodable {
        let type: String
        let pair: BrowserHostInvitation?
        let answer: BrowserHostAnswer?
        let x: Double?
        let y: Double?
        let grant: String?
    }

    @Published private(set) var invitation: BrowserHostInvitation?
    @Published private(set) var running = false
    @Published private(set) var connected = false
    @Published private(set) var viewing = false
    @Published private(set) var control = false
    @Published private(set) var status = ""

    var onClick: ((Double, Double) -> Void)?
    var onStop: (() -> Void)?
    private var process: Process?
    private var controlGrant: String?
    private var accountTask: Task<Void, Never>?
    private var leaseTask: Task<Void, Never>?
    private var closeAccountRoute: (() -> Void)?
    private var pendingAnswer: BrowserHostAnswer?
    private(set) var writer: BrowserHostPipe?

    func start(
        _ configuration: BrowserHostConfiguration,
        executable: URL = Bundle.main.bundleURL.appendingPathComponent("Contents/Helpers/QuietDeskTailnet"),
        stateDirectory: URL,
        rendezvous: BrowserHostRendezvous? = nil
    ) throws {
        guard !running else { return }
        let child = Process()
        child.executableURL = executable
        child.arguments = ["--browser-host", stateDirectory.path]
        let input = Pipe(), output = Pipe()
        child.standardInput = input
        child.standardOutput = output
        child.standardError = FileHandle.nullDevice
        try child.run()

        let pipe = BrowserHostPipe(input: input.fileHandleForWriting)
        writer = pipe
        process = child
        running = true
        status = "正在创建邀请"
        pipe.send(configuration)

        let events = AsyncStream<Event> { continuation in
            DispatchQueue.global(qos: .utility).async {
                let reader = output.fileHandleForReading
                var pending = Data()
                while true {
                    let chunk = reader.availableData
                    if chunk.isEmpty { break }
                    pending.append(chunk)
                    while let newline = pending.firstIndex(of: 10) {
                        if let event = try? JSONDecoder().decode(Event.self, from: pending[..<newline]) {
                            continuation.yield(event)
                        }
                        pending.removeSubrange(...newline)
                    }
                }
                continuation.finish()
            }
        }
        Task { [weak self] in
            for await event in events {
                guard let self, self.process === child else { return }
                self.receive(event, rendezvous: rendezvous)
            }
            guard let self, self.process === child else { return }
            self.stop(self.invitation == nil && !self.connected ? "网页接入未能启动，请检查接入配置" : "网页会话已结束")
        }
    }

    func grantView() {
        guard connected, !viewing, let writer else { return }
        viewing = true
        status = "已批准观看"
        writer.command("view")
    }

    func setControl(_ enabled: Bool) {
        guard viewing else { return }
        controlGrant = enabled ? UUID().uuidString : nil
        control = enabled
        writer?.command(enabled ? "control" : "revoke", grant: controlGrant)
    }

    func stop(_ message: String = "网页会话已结束") {
        let child = process
        process = nil
        accountTask?.cancel()
        accountTask = nil
        leaseTask?.cancel()
        leaseTask = nil
        pendingAnswer = nil
        closeAccountRoute?()
        closeAccountRoute = nil
        if child?.isRunning == true { child?.terminate() }
        writer = nil
        running = false
        connected = false
        viewing = false
        control = false
        controlGrant = nil
        invitation = nil
        status = message
        let cleanup = onStop
        onStop = nil
        onClick = nil
        cleanup?()
    }

    private func renewAccountLease() {
        leaseTask?.cancel()
        leaseTask = Task { [weak self] in
            do { try await Task.sleep(for: .seconds(12)) } catch { return }
            self?.stop("账号信令连接超时")
        }
    }

    private func openAccountRoute(_ invite: BrowserHostInvitation, rendezvous: @escaping BrowserHostRendezvous) {
        guard let pipe = writer else { return }
        status = "正在登记账号接入"
        renewAccountLease()
        accountTask = Task { [weak self] in
            do {
                let registration = BrowserHostExchange.Registration(
                    origin: invite.origin, fingerprint: invite.fingerprint, expires: invite.expires)
                _ = try await rendezvous(.init(route: invite.route, open: registration))
                guard let self, self.writer === pipe, !Task.isCancelled else {
                    _ = try? await Task.detached { try await rendezvous(.init(route: invite.route, close: true)) }.value
                    return
                }
                self.closeAccountRoute = {
                    Task { _ = try? await rendezvous(.init(route: invite.route, close: true)) }
                }
                self.invitation = invite
                self.status = "等待浏览器配对"
                self.renewAccountLease()
                while !Task.isCancelled {
                    try await Task.sleep(for: .seconds(2))
                    let answer = self.pendingAnswer
                    self.pendingAnswer = nil
                    let reply = try await rendezvous(.init(route: invite.route, answer: answer))
                    guard self.writer === pipe, !Task.isCancelled else { return }
                    self.renewAccountLease()
                    if let offer = reply.offer {
                        struct OfferCommand: Encodable {
                            let type = "offer"
                            let offer: BrowserHostOffer
                        }
                        pipe.send(OfferCommand(offer: offer))
                    }
                }
            } catch {
                if self?.writer === pipe, !Task.isCancelled { self?.stop(error.localizedDescription) }
            }
        }
    }

    private func receive(_ event: Event, rendezvous: BrowserHostRendezvous?) {
        switch event.type {
        case "pair":
            if let invite = event.pair, let rendezvous {
                openAccountRoute(invite, rendezvous: rendezvous)
                return
            }
            invitation = event.pair
            status = "等待浏览器配对"
        case "answer":
            pendingAnswer = event.answer
        case "connected":
            invitation = nil
            connected = true
            status = "浏览器已配对，等待本机批准观看"
        case "click":
            guard let controlGrant, event.grant == controlGrant, let x = event.x, let y = event.y else { return }
            self.controlGrant = nil
            control = false
            onClick?(x, y)
        default:
            break
        }
    }
}
