import Foundation
import QuietDeskCore
@testable import QuietDesk

private struct CheckFailure: LocalizedError {
    let errorDescription: String?
    init(_ message: String) { errorDescription = message }
}

private func assert(_ condition: Bool, _ message: String) throws {
    guard condition else { throw CheckFailure(message) }
}

private actor Fixture: AccountKernelBridge {
    private(set) var requests: [(String, Data)] = []
    private var mode = "whitelist"
    private var state: AccountStateSnapshot
    let visitor: UUID

    init(state: AccountStateSnapshot, visitor: UUID) {
        self.state = state
        self.visitor = visitor
    }

    func update(_ state: AccountStateSnapshot) { self.state = state }

    func request(_ json: Data) async throws -> Data {
        guard let call = try JSONSerialization.jsonObject(with: json) as? [String: Any],
              let id = call["id"] as? NSNumber, let op = call["op"] as? String,
              let params = call["params"] as? [String: Any] else { throw CheckFailure("Invalid request envelope") }
        requests.append((op, try JSONSerialization.data(withJSONObject: params)))
        if op == "idconnect.list.mode" {
            guard let selected = params["mode"] as? String else { throw CheckFailure("missing mode") }
            mode = selected
        }
        let result: [String: Any]
        switch op {
        case "account.state":
            guard let encoded = try JSONSerialization.jsonObject(with: JSONEncoder().encode(state)) as? [String: Any]
            else { throw CheckFailure("Invalid snapshot") }
            result = encoded
        case "idconnect.lists", "idconnect.list.mode", "idconnect.list.add", "idconnect.list.remove", "idconnect.list.blockVisit":
            result = ["mode": mode, "blacklist": [
                ["kind": "device", "deviceID": 214952367, "label": "fixture node", "addedAt": 1]
            ], "whitelist": [
                ["kind": "account", "accountID": visitor.uuidString.lowercased(), "label": "fixture account", "addedAt": 2]
            ]]
        case "report.submit":
            result = ["id": UUID().uuidString]
        default:
            throw CheckFailure("Unexpected operation \(op)")
        }
        return try JSONSerialization.data(withJSONObject: ["id": id, "result": result])
    }
}

@main
private struct AccountIDHostPolicyChecks {
    @MainActor
    static func main() async throws {
        let account = UUID(), installation = UUID(), visitor = UUID()
        let phase3 = try settings(updated: false, visitor: visitor)
        let phase4 = try settings(updated: true, visitor: visitor)
        func snapshot(_ id: UUID, _ state: AccountIDConnectState, reports: Bool?, revision: UInt64 = 1) -> AccountStateSnapshot {
            .init(rev: revision, phase: .loggedIn, server: .init(url: "https://fixture.example.invalid", features: .init(reports: reports)),
                account: .init(id: id, username: "fixture", displayName: "Fixture"),
                device: .init(uuid: installation, nid: 123456789, name: "Fixture Mac"), idConnect: state)
        }
        let before = snapshot(account, phase3, reports: nil)
        let synthetic = Fixture(state: before, visitor: visitor)
        let model = AccountModel(bridge: synthetic, remembersConfiguration: false, snapshot: before)
        try assert(AccountIDLocalActions(account: model) == nil, "Legacy helper appeared to support list management")
        try assert(phase3.restriction(.verify, "fixed") == nil && phase3.allowsFixedPassword != false
            && AccountIDSharingSettings.meetsMinimum(String(repeating: "a", count: 8), state: phase3),
                   "Legacy policy behavior changed")
        let legacyData = try JSONSerialization.data(withJSONObject: ["platformNetwork": false, "platformRelay": false,
                                                                    "idConnect": true, "personalLines": false])
        try assert(try JSONDecoder().decode(AccountServerFeatures.self, from: legacyData).reports == nil,
                   "An old helper missing reports could no longer decode")

        await synthetic.update(snapshot(account, phase4, reports: true, revision: 2))
        await model.refresh(force: true)
        guard let actions = AccountIDLocalActions(account: model) else { throw CheckFailure("Updated helper did not expose list management") }
        let list = try await actions.lists()
        try assert(list.mode == .whitelist && list[.whitelist].first?.id == .account(visitor), "Reading mode or account entries failed")
        for mode in AccountIDListMode.allCases {
            let updated = try await actions.setMode(mode)
            try assert(updated.mode == mode, "Mode change did not return the kernel's actual mode")
        }
        _ = try await actions.add(.account(visitor), label: "fixture", to: .whitelist)
        _ = try await actions.remove(.device(214952367), from: .blacklist)
        let code = try decision(mode: "code", visitor: visitor, session: "s_verified_fixture")
        let same = try decision(mode: "account", visitor: visitor, session: nil)
        let unsigned = try decision(mode: "code", visitor: nil, session: "s_unbound_fixture")
        try assert(actions.actions(for: same) == nil && actions.actions(for: unsigned) == nil,
                   "An unrelated confirmation acquired host report or list actions")
        guard let visitActions = actions.actions(for: code), let report = visitActions.report else {
            throw CheckFailure("Verified ID confirmation lost its enabled visitor actions")
        }
        try await visitActions.block()
        let initial = AccountIDReportFlow.Stage.choose
        try assert(initial.confirmation == nil && AccountIDReportFlow.Stage.confirm(.fraud).confirmation == .fraud,
                   "Report dispatch could bypass the explicit confirmation step")
        try await report(.fraud)
        let calls = await synthetic.requests
        let recorded = try calls.map { ($0.0, try JSONSerialization.jsonObject(with: $0.1) as? [String: Any] ?? [:]) }
        try assert(recorded.contains { $0.0 == "idconnect.list.add" && $0.1["accountID"] as? String == visitor.uuidString.lowercased()
            && $0.1["deviceID"] == nil && $0.1["label"] as? String == "fixture" }, "Account list request lost the authenticated target or label")
        try assert(recorded.contains { $0.0 == "idconnect.list.remove" && $0.1["deviceID"] as? Int == 214952367
            && $0.1["accountID"] == nil }, "Device removal did not serialize its exact target")
        try assert(recorded.contains { $0.0 == "idconnect.list.blockVisit" && $0.1["id"] as? String == "s_verified_fixture" },
                   "Blacklisting did not use the verified visit identifier")
        try assert(recorded.contains { $0.0 == "report.submit" && $0.1["session"] as? String == "s_verified_fixture"
            && $0.1["reason"] as? String == "fraud" && $0.1["targetNID"] == nil }, "Report lost the verified visit and selected reason")

        await synthetic.update(snapshot(account, phase4, reports: false, revision: 3))
        await model.refresh(force: true)
        try assert(actions.actions(for: code)?.report == nil, "Report was offered when the server disabled it")
        await synthetic.update(snapshot(UUID(), phase4, reports: true, revision: 4))
        await model.refresh(force: true)
        let previousCount = await synthetic.requests.count
        do {
            try await visitActions.block()
            throw CheckFailure("A previous account's dialog edited the new account")
        } catch is CancellationError {
            let count = await synthetic.requests.count
            try assert(count == previousCount, "Account change sent an unintended bridge mutation")
        }
        print("PASS macOS ID list modes and scoped visitor actions with report availability and serialisation")

        let codeChoices = AccountIDPolicyChoices(title: "验证码形态", selected: phase4.codeStyle, state: phase4, field: .codeStyle,
            values: AccountIDConnectState.CodeStyle.allCases, label: { $0.title }, select: { _ in })
        try assert(codeChoices.restriction(for: .digits6)?.reason == "服务要求更强的验证码"
            && codeChoices.restriction(for: .alnum8) == nil && phase4.restriction(.rotate, "manual") != nil
            && phase4.restriction(.verify, "fixed") != nil && phase4.allowsFixedPassword == true,
            "A restricted policy choice lost its reason or disabled a corrective password replacement")
        try assert(!AccountIDSharingSettings.meetsMinimum(String(repeating: "a", count: 11), state: phase4)
            && AccountIDSharingSettings.meetsMinimum(String(repeating: "e\u{301}", count: 6), state: phase4),
                   "Fixed-password minimum was not counted in Unicode code points")
        print("PASS macOS restricted policy controls and effective Unicode password minimum")
    }

    private static func settings(updated: Bool, visitor: UUID) throws -> AccountIDConnectState {
        var fields: [String: Any] = ["available": true, "reason": "", "permission": "confirm", "verify": "temp",
            "codeStyle": "alnum8", "rotate": "afterSession", "code": "", "codeIssuedAt": 1,
            "hasPassword": false, "lockedUntil": 0, "lockAfterSession": false]
        if updated {
            fields["listMode"] = "whitelist"
            fields["minFixedPassword"] = 12
            fields["allowsFixedPassword"] = true
            fields["restrictions"] = [
                ["field": "codeStyle", "value": "digits6", "reason": "服务要求更强的验证码"],
                ["field": "rotate", "value": "manual", "reason": "服务要求自动更新"],
                ["field": "verify", "value": "fixed", "reason": "请先设置符合服务策略的固定密码"]
            ]
            fields["recentVisitors"] = [["id": "s_verified_fixture", "accountID": visitor.uuidString,
                "accountName": "Fixture", "deviceID": 214952367, "deviceName": "Fixture Mac", "at": 1, "result": "pending"]]
        }
        return try JSONDecoder().decode(AccountIDConnectState.self, from: JSONSerialization.data(withJSONObject: fields))
    }

    private static func decision(mode: String, visitor: UUID?, session: String?) throws -> AccountExchangeDecision {
        var peer: [String: Any] = ["uuid": UUID().uuidString, "nid": 214952367, "name": "Fixture Mac", "platform": "macos",
            "account": "Fixture", "sameAccount": mode == "account"]
        if let visitor { peer["accountID"] = visitor.uuidString.lowercased() }
        var fields: [String: Any] = ["mode": mode, "scope": mode == "code" ? "desktop" : "full", "exp": 2_000_000_000,
                                    "peer": peer, "action": "confirm"]
        if let session { fields["session"] = session }
        return try JSONDecoder().decode(AccountExchangeDecision.self, from: JSONSerialization.data(withJSONObject: fields))
    }
}
