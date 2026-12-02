import Combine
import Foundation
import QuietDeskCore

@MainActor
final class MobileSessionTools: ObservableObject {
    struct ChatLine: Identifiable {
        let id = UUID()
        let text: String
        let incoming: Bool
    }

    @Published private(set) var snapshot: SessionPermissionSnapshot?
    @Published private(set) var localChatConsent = false
    @Published private(set) var peerChatConsent = false
    @Published private(set) var transcript: [ChatLine] = []
    @Published private(set) var summary: SessionSummaryOutcome?
    @Published private(set) var summaryPending = false

    private var mirror = SessionPermissionMirror()
    private var chat: SessionChat?
    private var summaryQuery: SessionSystemSummaryQuery?
    private var summaryTimeout: Task<Void, Never>?
    private var send: ((Message) -> Void)?

    var hasChat: Bool { chat != nil }
    var hasSummary: Bool { summaryQuery != nil }

    func allows(_ permission: SessionPermission) -> Bool {
        snapshot?.permissions.contains(permission) == true
    }

    func register(in extensions: AppleSessionExtensions, send: @escaping (Message) -> Void,
                  permissionsChanged: @escaping (SessionPermission) -> Void) {
        self.send = send
        extensions.register(.sessionPermissions, requiring: .sessionPermissions, consent: {
            .init(hostAllows: true, viewerAllows: true)
        }, onEnd: { [weak self] in self?.reset() }) { [weak self, weak extensions] message in
            guard let self, let capabilities = extensions?.capabilities else { return }
            let removed = try self.mirror.receive(message, using: capabilities)
            guard let snapshot = self.mirror.snapshot else { return }
            if self.snapshot == nil {
                self.chat = SessionChat(sessionID: snapshot.sessionID, capabilities: capabilities)
                self.summaryQuery = SessionSystemSummaryQuery(sessionID: snapshot.sessionID, capabilities: capabilities)
            }
            self.snapshot = snapshot
            if removed.contains(.chat) { self.withdrawChat() }
            if removed.contains(.systemSummary) { self.clearSummary() }
            permissionsChanged(removed)
        }
        extensions.register(.sessionChat, requiring: .textChat, consent: {
            .init(hostAllows: true, viewerAllows: true)
        }) { [weak self] message in
            guard message.payload.count <= Wire.maximumControlBytes else { throw DeskError.invalid("聊天消息过大") }
            guard let self, let event = try self.chat?.receive(message) else { return }
            switch event {
            case .peerConsent(let allows):
                self.peerChatConsent = allows
            case .text(let text):
                if self.allows(.chat) { self.addChatLine(text, incoming: true) }
            }
        }
        extensions.register(.sessionSystemSummaryResult, requiring: .systemSummary, consent: { [weak self] in
            .init(hostAllows: self?.allows(.systemSummary) == true, viewerAllows: true)
        }) { [weak self] message in
            guard let self, let outcome = try self.summaryQuery?.receive(message) else { return }
            self.summaryTimeout?.cancel()
            self.summaryTimeout = nil
            self.summaryPending = false
            self.summary = outcome
        }
    }

    func setChatConsent(_ allows: Bool) throws {
        guard self.allows(.chat), let packet = try chat?.setConsent(allows) else { return }
        localChatConsent = allows
        send?(packet)
    }

    func sendChat(_ text: String) throws {
        guard allows(.chat), let packet = try chat?.send(text) else {
            throw DeskError.invalid("请确认双方已同意聊天，稍后重试")
        }
        send?(packet)
        addChatLine(text, incoming: false)
    }

    func requestSummary() throws {
        guard allows(.systemSummary), let packet = try summaryQuery?.request() else { return }
        summary = nil
        summaryPending = true
        send?(packet)
        summaryTimeout?.cancel()
        summaryTimeout = Task { [weak self] in
            do { try await Task.sleep(for: .seconds(10)) } catch { return }
            guard let self, self.summaryQuery?.expire() == true else { return }
            self.summaryTimeout = nil
            self.summaryPending = false
            self.summary = .failed(.unavailable)
        }
    }

    private func addChatLine(_ text: String, incoming: Bool) {
        transcript.append(ChatLine(text: text, incoming: incoming))
        if transcript.count > 100 { transcript.removeFirst() }
    }

    private func withdrawChat() {
        if localChatConsent, let withdrawal = try? chat?.setConsent(false) { send?(withdrawal) }
        chat?.resetConsent()
        localChatConsent = false
        peerChatConsent = false
        transcript.removeAll()
    }

    private func clearSummary() {
        summaryTimeout?.cancel()
        summaryTimeout = nil
        summaryQuery?.cancel()
        summary = nil
        summaryPending = false
    }

    private func reset() {
        send = nil
        withdrawChat()
        chat = nil
        clearSummary()
        summaryQuery = nil
        mirror = SessionPermissionMirror()
        snapshot = nil
    }
}
