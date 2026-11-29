import Foundation
import Network
import Security

extension ConnectionApproval {
    public static func serverParameters(
        legacyKey: PairingKey,
        lookup: @escaping @Sendable (UUID) -> PairingKey?
    ) throws -> NWParameters {
        guard legacyKey.approvedConnectionID == nil else { throw DeskError.invalid("本机配对码无效") }
        let tcp = NWProtocolTCP.Options()
        tcp.noDelay = true
        tcp.disableAckStretching = true
        tcp.enableKeepalive = true
        tcp.keepaliveIdle = 15
        tcp.connectionTimeout = 10
        let parameters = NWParameters(tls: nil, tcp: tcp)
        parameters.allowLocalEndpointReuse = true
        parameters.defaultProtocolStack.applicationProtocols = [ApprovalTransportFramer.serverOptions(legacyKey: legacyKey, lookup: lookup)]
        return parameters
    }

    /// Ingress installs a fresh TLS configuration with exactly one desktop PSK. The optional
    /// legacy mapping identity is separate and cannot select the desktop connection secret.
    public static func authenticatedKey(on connection: NWConnection) -> PairingKey? {
        guard let metadata = connection.metadata(definition: NWProtocolTLS.definition) as? NWProtocolTLS.Metadata else { return nil }
        var key: PairingKey?
        _ = sec_protocol_metadata_access_pre_shared_keys(metadata.securityProtocolMetadata) { psk, identity in
            guard let name = String(data: Data(identity as DispatchData), encoding: .utf8) else { return }
            let bytes = Data(psk as DispatchData)
            guard bytes.count == 32 else { return }
            if name == "quietdesk-v1" {
                key = PairingKey(data: bytes)
            } else if name.hasPrefix(tlsIdentityPrefix),
                      let id = UUID(uuidString: String(name.dropFirst(tlsIdentityPrefix.count))) {
                key = PairingKey(data: bytes, approvedConnectionID: id)
            }
        }
        return key
    }
}

final class ApprovalTransportFramer: NWProtocolFramerImplementation {
    static let label = "quietdesk-approval-ingress"
    static let definition = NWProtocolFramer.Definition(implementation: ApprovalTransportFramer.self)

    private struct ServerConfiguration {
        let legacyKey: PairingKey
        let lookup: @Sendable (UUID) -> PairingKey?
    }

    private let server: ServerConfiguration?
    private let outgoingPrefix: Data?
    private var routeReady = false

    static func serverOptions(legacyKey: PairingKey, lookup: @escaping @Sendable (UUID) -> PairingKey?) -> NWProtocolFramer.Options {
        let options = NWProtocolFramer.Options(definition: definition)
        options["server"] = ServerConfiguration(legacyKey: legacyKey, lookup: lookup)
        return options
    }

    static func clientOptions(id: UUID) -> NWProtocolFramer.Options {
        let options = NWProtocolFramer.Options(definition: definition)
        options["prefix"] = ConnectionApproval.trustedPrefix + ConnectionApproval.uuidBytes(id)
        return options
    }

    init(framer: NWProtocolFramer.Instance) {
        server = framer.options["server"] as? ServerConfiguration
        outgoingPrefix = framer.options["prefix"] as? Data
    }

    func start(framer: NWProtocolFramer.Instance) -> NWProtocolFramer.StartResult {
        if let outgoingPrefix {
            framer.writeOutput(data: outgoingPrefix)
            routeReady = true
            return .ready
        }
        return .willMarkReady
    }

    func handleInput(framer: NWProtocolFramer.Instance) -> Int {
        if !routeReady {
            guard let server else { return fail(framer) }
            switch chooseRoute(framer) {
            case .pending(let length): return length
            case .invalid: return fail(framer)
            case .approval: break
            case .legacy:
                guard installTLS(framer, key: server.legacyKey, roles: MediaChannelRole.allCases) else { return fail(framer) }
            case .trusted(let id):
                guard let saved = server.lookup(id) else { return fail(framer) }
                let key = ApprovedConnectionCredential(id: id, key: saved).pairingKey
                guard installTLS(framer, key: key, roles: [.control, .video, .bulk]) else { return fail(framer) }
            }
            routeReady = true
            framer.markReady()
        }
        while true {
            var count = 0
            _ = framer.parseInput(minimumIncompleteLength: 1, maximumLength: 65_536) { buffer, _ in
                count = buffer?.count ?? 0
                return 0
            }
            guard count > 0 else { return 1 }
            let delivered = framer.deliverInputNoCopy(length: count, message: NWProtocolFramer.Message(instance: framer), isComplete: false)
            guard delivered else { return 0 }
            if count < 65_536 { return 1 }
        }
    }

    private enum Route { case legacy, approval, trusted(UUID), pending(Int), invalid }

    private func chooseRoute(_ framer: NWProtocolFramer.Instance) -> Route {
        var first: UInt8?
        _ = framer.parseInput(minimumIncompleteLength: 1, maximumLength: 1) { buffer, _ in
            first = buffer?.first
            return 0
        }
        // The unchanged TLS 1.2 ClientHello begins with a TLS handshake record.
        guard let first else { return .pending(1) }
        if first == 0x16 { return .legacy }
        guard first == 0x51 else { return .invalid }

        var prefix: Data?
        _ = framer.parseInput(minimumIncompleteLength: 5, maximumLength: 5) { buffer, _ in
            guard let buffer, buffer.count == 5 else { return 0 }
            prefix = Data(buffer)
            return prefix == ConnectionApproval.approvalPrefix ? 5 : 0
        }
        guard let prefix else { return .pending(5) }
        if prefix == ConnectionApproval.approvalPrefix { return .approval }
        guard prefix == ConnectionApproval.trustedPrefix else { return .invalid }

        var route = Route.pending(21)
        _ = framer.parseInput(minimumIncompleteLength: 21, maximumLength: 21) { buffer, _ in
            guard let buffer, buffer.count == 21 else { return 0 }
            route = ConnectionApproval.uuid(Data(buffer.dropFirst(5))).map(Route.trusted) ?? .invalid
            return 21
        }
        return route
    }

    private func installTLS(_ framer: NWProtocolFramer.Instance, key: PairingKey, roles: [MediaChannelRole]) -> Bool {
        do {
            let parameters = try MediaSecureTransport.tlsParameters(key: key, roles: roles)
            guard let options = parameters.defaultProtocolStack.applicationProtocols.first as? NWProtocolTLS.Options else { return false }
            try framer.prependApplicationProtocol(options: options)
            return true
        } catch { return false }
    }

    private func fail(_ framer: NWProtocolFramer.Instance) -> Int {
        framer.markFailed(error: .posix(.ECONNREFUSED))
        return 0
    }

    func handleOutput(framer: NWProtocolFramer.Instance, message: NWProtocolFramer.Message, messageLength: Int, isComplete: Bool) {
        do { try framer.writeOutputNoCopy(length: messageLength) }
        catch { framer.markFailed(error: .posix(.EBADMSG)) }
    }

    func wakeup(framer: NWProtocolFramer.Instance) {}
    func stop(framer: NWProtocolFramer.Instance) -> Bool { true }
    func cleanup(framer: NWProtocolFramer.Instance) {}
}
