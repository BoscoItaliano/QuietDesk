import Foundation

enum ManagedHostMode: Equatable {
    case personal, organization, blocked

    static let reason = "此设备受组织条件访问保护，仅接受经审批的团队桌面连接"
    static let unavailable = "组织主机策略不可用或绑定已撤销，请在本机核对绑定和网络"
}

final class ManagedHostAccess: @unchecked Sendable {
    private struct Channel {
        let organization: Bool
        let close: () -> Void
    }

    private var channels: [UUID: Channel] = [:]
    private let lock = NSLock()
    private var policy: (ManagedHostMode, ContinuousClock.Instant?) = (.personal, nil)

    func update(_ mode: ManagedHostMode, until deadline: ContinuousClock.Instant? = nil) {
        let retired = lock.withLock {
            policy = (mode, deadline)
            let ids = channels.compactMap { permitted($0.value.organization) ? nil : $0.key }
            return ids.compactMap { channels.removeValue(forKey: $0) }
        }
        for channel in retired { channel.close() }
    }

    var mode: ManagedHostMode {
        lock.withLock { currentMode }
    }

    func permitsOrganization(_ organization: Bool) -> Bool {
        lock.withLock { permitted(organization) }
    }

    func attach(_ id: UUID, organization: Bool, close: @escaping () -> Void) -> Bool {
        lock.withLock {
            guard permitted(organization) else { return false }
            channels[id] = Channel(organization: organization, close: close)
            return true
        }
    }

    func detach(_ id: UUID) {
        _ = lock.withLock { channels.removeValue(forKey: id) }
    }

    private var currentMode: ManagedHostMode {
        if let deadline = policy.1, ContinuousClock.now >= deadline { return .blocked }
        return policy.0
    }

    private func permitted(_ organization: Bool) -> Bool {
        switch currentMode {
        case .personal: true
        case .organization: organization
        case .blocked: false
        }
    }
}
