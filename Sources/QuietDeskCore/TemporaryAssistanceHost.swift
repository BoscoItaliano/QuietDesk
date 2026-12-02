import Foundation
import Network

@MainActor
public final class TemporaryAssistanceHost {
    private let gate: SessionPermissionGate
    private let hello: Hello
    private let listener: NWListener
    private var relay: RelayHostRegistration?
    private var peer: Peer?
    private var authenticated = false
    private var capabilities = SessionCapabilities.host(local: [.sessionPermissions])
    private var stopped = false

    public var onAdmitted: (() -> Void)?
    public var onEnd: ((String) -> Void)?
    public var onInput: ((RemoteInput) throws -> Void)?
    public var onRelease: (() -> Void)?
    public var onAcknowledgement: ((UInt32) -> Void)?

    public init(route: TemporaryAssistance.Route, hello: Hello, deadline: ContinuousClock.Instant) throws {
        self.hello = hello
        gate = SessionPermissionGate(binding: .init(sessionID: route.session, actorID: "technician", targetID: "guest"),
                                     permissions: .view, deadline: deadline)
        let parameters = SecureTransport.parameters(key: try route.transportKey())
        parameters.requiredLocalEndpoint = .hostPort(host: "127.0.0.1", port: .any)
        listener = try NWListener(using: parameters)
        listener.stateUpdateHandler = { [weak self] state in
            DispatchQueue.main.async {
                guard let self, !self.stopped else { return }
                do {
                    switch state {
                    case .ready:
                        guard let port = self.listener.port else { throw RelayServiceError.invalid }
                        let relay = try route.hostTransport(port: port.rawValue)
                        self.relay = relay
                        relay.onStatus = { [weak self] status in
                            if case .failed(let error) = status {
                                DispatchQueue.main.async { self?.end(error.localizedDescription) }
                            }
                        }
                        relay.start()
                    case .failed(let error): throw error
                    default: break
                    }
                } catch { self.end(error.localizedDescription) }
            }
        }
        listener.newConnectionHandler = { [weak self] connection in
            DispatchQueue.main.async {
                guard let self, !self.stopped, self.peer == nil else {
                    connection.cancel()
                    return
                }
                self.accept(connection)
            }
        }
    }

    public func start() { listener.start(queue: .main) }

    public func renew(until deadline: ContinuousClock.Instant) -> Bool { gate.renew(until: deadline) }

    public func setControl(_ enabled: Bool) throws {
        let before = gate.snapshot.permissions
        let removed = gate.replace(enabled ? [.view, .input] : .view)
        if removed.contains(.input) { onRelease?() }
        if before != gate.snapshot.permissions { try publishPermissions() }
    }

    public func frameSender() -> (VideoPacket) -> Void {
        guard let peer else { return { _ in } }
        return { [gate, weak peer] packet in
            guard let payload = try? packet.encode() else { return }
            peer?.sendGuarded(Message(.video, payload), committing: { commit in
                // Viewing lasts until the connection ends. Input changes must not drop video frames.
                gate.performIfGranted(.view, commit)
            })
        }
    }

    public func stop() {
        stopped = true
        gate.end()
        onRelease?()
        onRelease = nil
        listener.cancel()
        relay?.stop()
        relay = nil
        peer?.close()
        peer = nil
    }

    private func end(_ reason: String) {
        guard !stopped else { return }
        stop()
        onEnd?(reason)
    }

    private func accept(_ connection: NWConnection) {
        let candidate = Peer(connection: connection, handshakeTimeout: 4)
        peer = candidate
        candidate.onReady = { [weak self, weak candidate] in
            DispatchQueue.main.async {
                guard let self, let candidate, self.peer === candidate else { return }
                do {
                    guard self.gate.snapshot.permissions.contains(.view) else { throw Self.expired }
                    self.authenticated = true
                    self.listener.cancel()
                    candidate.send(try Wire.json(.hello, self.hello))
                } catch { self.end(error.localizedDescription) }
            }
        }
        candidate.onMessageHandled = { [gate, weak self, weak candidate] message, done in
            let ticket = message.kind == .input ? gate.authorize(.input, for: gate.binding) : nil
            DispatchQueue.main.async {
                defer { done() }
                guard let self, let candidate, self.peer === candidate else { return }
                do { try self.receive(message, peer: candidate, inputTicket: ticket) }
                catch { self.end(error.localizedDescription) }
            }
        }
        candidate.onClose = { [weak self, weak candidate] reason in
            DispatchQueue.main.async {
                guard let self, let candidate, self.peer === candidate else { return }
                self.peer = nil
                if self.authenticated { self.end(reason) }
            }
        }
        candidate.start()
    }

    private func receive(_ message: Message, peer: Peer, inputTicket: SessionPermissionTicket?) throws {
        switch message.kind {
        case .capabilityOffer:
            guard gate.snapshot.permissions.contains(.view) else { throw Self.expired }
            let offer = try capabilities.receive(message.payload)
            guard let offer, capabilities.negotiated.contains(.sessionPermissions) else {
                throw DeskError.invalid("技术员客户端不支持临时协助授权")
            }
            peer.send(offer)
            try publishPermissions()
            onAdmitted?()
        case .acknowledgement:
            guard message.payload.count == 4 else { throw DeskError.invalid("画面确认无效") }
            var reader = ByteReader(message.payload)
            onAcknowledgement?(try reader.take())
        case .input:
            guard let inputTicket else { return }
            let input = try Wire.readJSON(RemoteInput.self, message.payload)
            try gate.perform(inputTicket, requiring: .input) { try onInput?(input) }
        case .releaseInput:
            onRelease?()
        default:
            break
        }
    }

    private func publishPermissions() throws {
        if let message = try gate.snapshot.message(using: capabilities) { peer?.send(message) }
    }

    private static let expired = DeskError.invalid("临时协助授权已过期")
}
