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

    /// Returns the single configured desktop PSK on an admitted desktop route.
    /// Standalone roles use other identities and never return a desktop credential.
    public static func authenticatedKey(on connection: NWConnection) -> PairingKey? {
        let role = MediaSecureTransport.negotiatedRole(on: connection)
        guard role != .portMapping, role != .fileTransfer else { return nil }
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
            case .legacy(let files):
                // TLS 1.2 does not bind the selected PSK identity to ALPN. Give a file
                // ClientHello only the file PSK, and keep it out of the desktop TLS options.
                let roles: [MediaChannelRole] = files ? [.fileTransfer] : MediaChannelRole.allCases.filter { $0 != .fileTransfer }
                guard installTLS(framer, key: server.legacyKey, roles: roles) else { return fail(framer) }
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

    private enum Route { case legacy(files: Bool), approval, trusted(UUID), pending(Int), invalid }

    /// Inspect the bounded ClientHello without consuming it. It can span multiple TLS records.
    private func legacyTLSRoute(_ framer: NWProtocolFramer.Instance) -> Route {
        let maximumHello = 64 * 1024
        var handshake = Data()
        var offset = 0
        for _ in 0..<16 {
            let headerEnd = offset + 5
            guard let prefix = peek(framer, count: headerEnd) else { return .pending(headerEnd) }
            let header = Array(prefix.suffix(5))
            let length = Int(header[3]) * 256 + Int(header[4])
            guard header[0] == 22, length > 0, length <= 16 * 1024 else { return .invalid }
            let recordEnd = headerEnd + length
            guard recordEnd <= maximumHello + 16 * 1024 else { return .invalid }
            guard let records = peek(framer, count: recordEnd) else { return .pending(recordEnd) }
            handshake.append(records.suffix(length))
            if handshake.count >= 4 {
                let bytes = Array(handshake.prefix(4))
                let helloLength = Int(bytes[1]) * 65_536 + Int(bytes[2]) * 256 + Int(bytes[3])
                guard bytes[0] == 1, helloLength <= maximumHello else { return .invalid }
                if handshake.count >= 4 + helloLength {
                    do { return .legacy(files: try offersFileTransfer(handshake.dropFirst(4).prefix(helloLength))) }
                    catch { return .invalid }
                }
            }
            offset = recordEnd
        }
        return .invalid
    }

    private func peek(_ framer: NWProtocolFramer.Instance, count: Int) -> Data? {
        var result: Data?
        _ = framer.parseInput(minimumIncompleteLength: count, maximumLength: count) { buffer, _ in
            if let buffer, buffer.count >= count { result = Data(buffer.prefix(count)) }
            return 0
        }
        return result
    }

    private func offersFileTransfer(_ hello: Data) throws -> Bool {
        var reader = ByteReader(hello)
        try reader.skip(34) // Legacy TLS version and random.
        let sessionBytes: UInt8 = try reader.take()
        try reader.skip(Int(sessionBytes))
        let cipherBytes: UInt16 = try reader.take()
        try reader.skip(Int(cipherBytes))
        let compressionBytes: UInt8 = try reader.take()
        try reader.skip(Int(compressionBytes))
        if reader.remaining == 0 { return false }
        let extensionBytes: UInt16 = try reader.take()
        guard reader.remaining == Int(extensionBytes) else { throw DeskError.invalid("TLS ClientHello 长度无效") }
        while reader.remaining > 0 {
            let type: UInt16 = try reader.take()
            let length: UInt16 = try reader.take()
            var value = ByteReader(try reader.bytes(Int(length)))
            guard type == 16 else { continue } // Application-Layer Protocol Negotiation.
            let protocolBytes: UInt16 = try value.take()
            guard value.remaining == Int(protocolBytes) else { throw DeskError.invalid("TLS ALPN 长度无效") }
            let files = Data(MediaChannelRole.fileTransfer.applicationProtocol.utf8)
            while value.remaining > 0 {
                let size: UInt8 = try value.take()
                if try value.bytes(Int(size)) == files { return true }
            }
        }
        return false
    }

    private func chooseRoute(_ framer: NWProtocolFramer.Instance) -> Route {
        var first: UInt8?
        _ = framer.parseInput(minimumIncompleteLength: 1, maximumLength: 1) { buffer, _ in
            first = buffer?.first
            return 0
        }
        // The unchanged TLS 1.2 ClientHello begins with a TLS handshake record.
        guard let first else { return .pending(1) }
        if first == 0x16 { return legacyTLSRoute(framer) }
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
