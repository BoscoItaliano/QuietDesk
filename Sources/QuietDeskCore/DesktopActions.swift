import Foundation

public enum RemoteDesktopAction: String, Codable, CaseIterable, Sendable {
    case previousSpace, nextSpace, missionControl, showDesktop
}

public struct DesktopActionRequest: Codable, Equatable, Sendable {
    public let id: UUID
    public let action: RemoteDesktopAction

    public init(id: UUID = UUID(), action: RemoteDesktopAction) {
        self.id = id; self.action = action
    }
}

/// A successful reply confirms that the host sent the system shortcut.
public struct DesktopActionResult: Codable, Equatable, Sendable {
    public let id: UUID
    public let error: String?

    public init(id: UUID, error: String? = nil) {
        self.id = id; self.error = error
    }
}
