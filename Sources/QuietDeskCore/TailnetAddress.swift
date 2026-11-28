import Foundation
import Network

public enum TailnetSource: String, Codable, Equatable, Hashable, Sendable {
    case official, custom

    public var title: String {
        switch self {
        case .official: return "官方 Tailscale"
        case .custom: return "自建 Tailscale"
        }
    }

    public var shortBadge: String {
        switch self {
        case .official: return "官方"
        case .custom: return "自建"
        }
    }
}

public enum TailnetAddress {
    public static let prefix = "tailscale:"
    public static let headscalePrefix = "headscale:"

    public static func hasPrefix(_ address: String) -> Bool {
        let address = address.lowercased()
        return address.hasPrefix(prefix) || address.hasPrefix(headscalePrefix)
    }

    public static func parsed(_ address: String) throws -> (host: String, explicitSource: TailnetSource?)? {
        let lowercase = address.lowercased()
        let custom = lowercase.hasPrefix(headscalePrefix)
        guard custom || lowercase.hasPrefix(prefix) else { return nil }
        let value = String(address.dropFirst(custom ? headscalePrefix.count : prefix.count))
        guard let ip = IPv4Address(value), ip.debugDescription == value,
              ip.rawValue[0] == 100, (64...127).contains(ip.rawValue[1]) else {
            throw DeskError.invalid("请填写 tailscale:100.x.y.z 或 headscale:100.x.y.z，使用对端 QuietDesk 显示的 IPv4 地址")
        }
        return (value, custom ? .custom : nil)
    }

    public static func host(in address: String) throws -> String? { try parsed(address)?.host }

    public static func canonicalAddress(for host: String) -> String { prefix + host }
}
