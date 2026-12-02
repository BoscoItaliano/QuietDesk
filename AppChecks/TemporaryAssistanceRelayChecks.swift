import CoreVideo
import Foundation
import Network
import QuietDeskCore

@main enum TemporaryAssistanceRelayChecks {
    static func main() async throws {
        guard let line = readLine() else { throw DeskError.invalid("Missing synthetic handoff") }
        let route = try JSONDecoder().decode(TemporaryAssistance.Route.self, from: Data(line.utf8))
        let (relay, key) = try route.viewerTransport()
        let port: UInt16 = try await CallbackOperation.run { finish in
            relay.onReady = { finish(.success($0)) }
            relay.onClose = { finish(.failure($0)) }
            relay.start()
        }
        defer { relay.stop() }
        let connection = NWConnection(host: "127.0.0.1", port: NWEndpoint.Port(rawValue: port)!,
                                      using: SecureTransport.parameters(key: key))
        let peer = Peer(connection: connection)
        let viewer = ReceiveFixture(session: route.session)
        try await CallbackOperation.run { (finish: @escaping (Result<Void, Error>) -> Void) in
            peer.onMessage = { message in
                do { try viewer.receive(message, peer: peer) }
                catch {
                    finish(.failure(error))
                    peer.close()
                }
            }
            peer.onClose = { _ in
                if viewer.controlled { finish(.success(())) }
                else { finish(.failure(DeskError.invalid("Connection ended before the control grant"))) }
            }
            peer.start()
        }
    }
}

private final class ReceiveFixture {
    var admission: TemporaryAssistance.ViewerAdmission
    var decoder = VideoDecoder()
    var controlled = false

    init(session: UUID) { admission = .init(session: session) }

    func receive(_ message: Message, peer: Peer) throws {
        switch message.kind {
        case .hello:
            let (_, offer) = try admission.acceptHello(message)
            peer.send(offer)
        case .capabilityOffer:
            try admission.acceptCapabilities(message)
        case .sessionPermissions:
            try admission.acceptPermissions(message)
            if admission.permissions == [.view, .input] {
                controlled = true
                peer.send(try Wire.json(.input, RemoteInput(kind: .keyDown)))
            } else if admission.permissions != [.view] {
                throw DeskError.invalid("Unexpected guest permissions")
            }
        case .video:
            guard admission.permissions.contains(.view) else { throw DeskError.invalid("Media arrived before approval") }
            let packet = try VideoPacket.decode(message.payload)
            decoder.decode(packet) { result in
                guard case .success(let pixels) = result, CVPixelBufferGetWidth(pixels) == 32 else {
                    peer.close("Could not decode synthetic frame")
                    return
                }
                FileHandle.standardOutput.write(Data("\"first-frame\"\n".utf8))
            }
        default: break
        }
    }
}
