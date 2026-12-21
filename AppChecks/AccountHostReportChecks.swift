import Foundation
@testable import QuietDeskCore

private actor HostReportBridge: AccountKernelBridge {
    private(set) var operations: [String] = []
    private(set) var reports: [Data] = []

    func request(_ json: Data) async throws -> Data {
        guard let request = try JSONSerialization.jsonObject(with: json) as? [String: Any],
              let id = request["id"], let operation = request["op"] as? String,
              let params = request["params"] else { throw Failure.invalidRequest }
        operations.append(operation)
        if operation == "account.session.report" {
            reports.append(try JSONSerialization.data(withJSONObject: params))
        }
        return try JSONSerialization.data(withJSONObject: ["id": id, "result": ["ok": true]])
    }

    enum Failure: Error { case invalidRequest, timeout, invalidReport, unexpectedOperation }

    func waitForRequests(_ count: Int) async throws {
        for _ in 0..<150 {
            if operations.count >= count { return }
            try await Task.sleep(for: .milliseconds(20))
        }
        throw Failure.timeout
    }
}

@main
private enum AccountHostReportChecks {
    static func main() async throws {
        let bridge = HostReportBridge()
        let peer = AccountExchangeDecision.Peer(uuid: UUID(), nid: 123456789, name: "Fixture", platform: "macos",
                                               account: "fixture", accountID: UUID(), sameAccount: true)
        var host = AccountHostSession(credentialID: UUID(), peer: peer, route: .relay, startedAt: Date())
        let traffic = SessionTrafficReport(TrafficTotals(sentBytes: 12, receivedBytes: 34))
        host.report(using: bridge, success: true, traffic: traffic)
        try await bridge.waitForRequests(1)
        host.report(using: bridge, success: false)
        try await bridge.waitForRequests(2)
        host.organization = true
        host.report(using: bridge, success: true, traffic: traffic)
        host.organization = false
        host.session = "fixture"
        host.report(using: bridge, success: true, traffic: traffic)
        try await bridge.waitForRequests(3)
        guard await bridge.operations == ["account.session.report", "account.session.report", "session.end"] else {
            throw HostReportBridge.Failure.unexpectedOperation
        }
        let reports = try await bridge.reports.compactMap { try JSONSerialization.jsonObject(with: $0) as? [String: Any] }
        guard reports.count == 2, reports[0]["role"] as? String == "host", reports[0]["mode"] as? String == "account",
              reports[0]["route"] as? String == "relay", reports[0]["traffic"] as? [String: Int] == ["sent": 12, "received": 34],
              reports[1]["traffic"] == nil else { throw HostReportBridge.Failure.invalidReport }
        print("PASS host audit totals, optional traffic, ID and organization exclusions")
    }
}
