import Foundation
import QuietDeskCore

@MainActor
final class MacHostSessionTools: ObservableObject {
    @Published private(set) var hasChat = false
    @Published private(set) var localChatConsent = false
    @Published private(set) var peerChatConsent = false
    @Published private(set) var transcript: [ViewerSessionTools.ChatLine] = []

    let gate: SessionPermissionGate
    private weak var extensions: AppleSessionExtensions?
    private var send: ((Message) -> Void)?
    private var chat: SessionChat?
    private var summary: SessionSystemSummary?
    private let readSummary: () -> SessionSystemSummary

    init(binding: SessionPermissionBinding, readSummary: @escaping () -> SessionSystemSummary = {
        let info = ProcessInfo.processInfo
        #if arch(arm64)
        let architecture = "arm64"
        #else
        let architecture = "x86_64"
        #endif
        return SessionSystemSummary(osVersion: info.operatingSystemVersionString, architecture: architecture,
                                    logicalProcessors: UInt32(clamping: info.processorCount),
                                    memoryMiB: UInt32(clamping: info.physicalMemory / 1_048_576))
    }) {
        gate = SessionPermissionGate(binding: binding, permissions: [])
        self.readSummary = readSummary
    }

    func register(in extensions: AppleSessionExtensions, send: @escaping (Message) -> Void) {
        self.extensions = extensions
        self.send = send
        extensions.registerOutbound(.sessionPermissions)
        extensions.register(.sessionChat, requiring: .textChat, consent: Self.negotiatedConsent,
                            onEnd: { [weak self] in self?.end() }) { [weak self] message in
            try self?.receiveChat(message)
        }
        extensions.register(.sessionSystemSummaryRequest, requiring: .systemSummary,
                            consent: Self.negotiatedConsent) { [weak self] message in
            try self?.replyToSummary(message)
        }
    }

    func negotiated() throws {
        guard let capabilities = extensions?.capabilities else { return }
        chat = SessionChat(sessionID: gate.binding.sessionID, capabilities: capabilities)
        hasChat = chat != nil
        try sendSnapshot()
    }

    func setPermissions(_ permissions: SessionPermission) {
        let previous = gate.snapshot.revision
        let removed = gate.replace(permissions)
        guard gate.snapshot.revision != previous else { return }
        if removed.contains(.chat) { withdrawChat() }
        try? sendSnapshot()
    }

    func setChatConsent(_ allows: Bool) throws {
        guard gate.snapshot.permissions.contains(.chat), let packet = try chat?.setConsent(allows) else { return }
        localChatConsent = allows
        if !allows { transcript.removeAll() }
        send?(packet)
    }

    func sendChat(_ text: String) throws {
        guard gate.snapshot.permissions.contains(.chat), let packet = try chat?.send(text) else {
            throw DeskError.invalid("请确认双方已同意聊天，稍后重试")
        }
        send?(packet)
        appendChat(text, incoming: false)
    }

    private func receiveChat(_ message: Message) throws {
        switch try chat?.receive(message) {
        case .peerConsent(let allows):
            peerChatConsent = allows
        case .text(let text):
            if gate.snapshot.permissions.contains(.chat) { appendChat(text, incoming: true) }
        case nil:
            break
        }
    }

    private func appendChat(_ text: String, incoming: Bool) {
        transcript.append(.init(text: text, incoming: incoming))
        if transcript.count > 100 { transcript.removeFirst() }
    }

    private func withdrawChat() {
        if localChatConsent, let packet = try? chat?.setConsent(false) { send?(packet) }
        chat?.resetConsent()
        localChatConsent = false
        peerChatConsent = false
        transcript.removeAll()
    }

    private func replyToSummary(_ message: Message) throws {
        guard let capabilities = extensions?.capabilities else { return }
        let request = try SessionSystemSummaryRequest.receive(message, sessionID: gate.binding.sessionID, using: capabilities)
        guard let ticket = gate.authorize(.systemSummary, for: gate.binding) else {
            send?(try request.reply(.failed(.denied)))
            return
        }
        let value = summary ?? readSummary()
        summary = value
        try gate.perform(ticket, requiring: .systemSummary) {
            send?(try request.reply(.available(value)))
        }
    }

    private func sendSnapshot() throws {
        guard let capabilities = extensions?.capabilities,
              let packet = try gate.snapshot.message(using: capabilities) else { return }
        send?(packet)
    }

    private func end() {
        gate.end()
        send = nil
        withdrawChat()
        chat = nil
        hasChat = false
        summary = nil
    }

    static func negotiatedConsent() -> AppleSessionExtensions.Consent {
        .init(hostAllows: true, viewerAllows: true)
    }
}
