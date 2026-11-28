import Foundation
import QuietDeskCore

enum ConnectionStore {
    static func matching(_ records: [ConnectionRecord], address: String, port: UInt16,
                         preferredID: UUID? = nil, relay: RelayConnectionInfo? = nil,
                         preferredTailnetSource: TailnetSource? = nil, preferredControlURL: String? = nil,
                         authenticatedDeviceID: UUID? = nil) -> ConnectionRecord? {
        func matches(_ record: ConnectionRecord) -> Bool {
            if let relay { return record.relay?.endpoint == relay.endpoint && record.relay?.deviceID == relay.deviceID }
            if let authenticatedDeviceID, let known = record.deviceID, authenticatedDeviceID != known { return false }
            return record.relay == nil && record.matches(address: address, port: port)
        }
        if let preferredID, let selected = records.first(where: { $0.id == preferredID && matches($0) }) {
            return selected
        }
        guard let preferredTailnetSource else { return records.first(where: matches) }
        let identified = records.first {
            matches($0) && $0.tailnetSource == preferredTailnetSource
                && (preferredControlURL == nil || $0.tailnetControlURL == nil || $0.tailnetControlURL == preferredControlURL)
        }
        return identified ?? records.first { matches($0) && $0.tailnetSource == nil }
    }

    static func load() -> [ConnectionRecord] {
        guard let data = UserDefaults.standard.data(forKey: "connections"),
              let records = try? JSONDecoder().decode([ConnectionRecord].self, from: data) else { return [] }
        return normalized(records).sorted { $0.lastConnected > $1.lastConnected }
    }
    static func save(_ records: [ConnectionRecord]) throws {
        UserDefaults.standard.set(try JSONEncoder().encode(normalized(records)), forKey: "connections")
    }

    private static func normalized(_ records: [ConnectionRecord]) -> [ConnectionRecord] {
        records.map {
            var record = $0
            record.normalizeTailnetAddress()
            return record
        }
    }
}
