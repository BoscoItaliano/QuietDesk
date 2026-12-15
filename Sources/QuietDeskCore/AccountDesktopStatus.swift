import SwiftUI

/// Redraw at the end of a signed machine heartbeat even when the account stream stalls.
public struct AccountDesktopStatus<Content: View>: View {
    private let peer: AccountPeerState
    private let fallback: String
    private let content: (String) -> Content

    public init(peer: AccountPeerState, fallback: String, @ViewBuilder content: @escaping (String) -> Content) {
        self.peer = peer
        self.fallback = fallback
        self.content = content
    }

    public var body: some View {
        let now = Date()
        if let expiry = peer.windowsServiceExpiry(at: now) {
            TimelineView(.explicit([now, expiry])) { time in
                content(peer.desktopStatusLabel(at: max(time.date, Date()), fallback: fallback))
            }
        } else {
            content(fallback)
        }
    }
}

extension AccountPeerState {
    func desktopStatusLabel(at date: Date, fallback: String) -> String {
        guard windowsServiceExpiry(at: date) != nil else { return fallback }
        let desktop = status == .offline ? QuietDeskText.text("桌面离线") : fallback
        return desktop + " · " + QuietDeskText.text("开机服务在线")
    }
}
