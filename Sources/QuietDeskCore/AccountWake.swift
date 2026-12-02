import Foundation
import Combine

@MainActor
public final class AccountWake: ObservableObject {
    struct Request: Encodable {
        let action: String
        var machine: String?
        var site: String?
        var proxy: String?
        var mac: String?
        var key: String?
        var id: String?
    }

    struct Member: Decodable {
        let machine: String
        let site: String
        let proxy: String?
        let mac: String?
    }

    struct Reply: Decodable {
        let members: [Member]?
        let job: Job?
        let reason: String?
    }

    struct Job: Decodable {
        let id: String
        let target: String
        let proxy: String
        let state: String
        let reason: String?
        let sentAt: Int64?

        var outstanding: Bool { ["pending", "claimed", "sent"].contains(state) }
        var status: String {
            switch state {
            case "pending": "已受理，等待代理领取"
            case "claimed": "代理已领取，等待代发回执"
            case "sent": "代理已代发，等待目标上线"
            case "online": "已收到目标上线确认"
            case "timed_out": sentAt == nil ? "等待超时" : "代理已代发，等待上线超时"
            case "failed": "唤醒失败"
            case "revoked": reason == "canceled" ? "已取消等待" : "授权已撤销"
            default: "服务器返回未知状态"
            }
        }
    }

    struct Attempt {
        let key: String
        var job: Job?
    }

    @Published public private(set) var generation = UUID()
    @Published private var attempts: [String: Attempt] = [:]
    private var membership: AccountDirectoryMembership?

    public init() {}

    public func reconcile(_ snapshot: AccountStateSnapshot?) {
        let next = snapshot?.server.features.wakeRelay == true ? AccountDirectoryMembership(snapshot) : nil
        if next != membership {
            invalidate()
            membership = next
        }
    }

    public func invalidate() {
        membership = nil
        attempts = [:]
        generation = UUID()
    }

    func attempt(_ machine: String) -> Attempt? { attempts[machine] }

    func call(_ request: Request, through bridge: any AccountKernelBridge, generation: UUID) async throws -> Reply {
        try Task.checkCancellation()
        guard generation == self.generation, membership != nil else { throw CancellationError() }
        let reply: Reply = try await bridge.call("wake.owner", params: request)
        try Task.checkCancellation()
        guard generation == self.generation else { throw CancellationError() }
        return reply
    }

    func update(_ action: String, machine: String, through bridge: any AccountKernelBridge,
                generation: UUID) async throws {
        guard generation == self.generation, membership != nil else { throw CancellationError() }
        let previous = attempts[machine]
        let key: String
        let request: Request
        if action == "create" {
            if let previous, previous.job == nil { key = previous.key }
            else { key = UUID().uuidString.lowercased() }
            attempts[machine] = Attempt(key: key, job: nil)
            request = .init(action: action, machine: machine, key: key)
        } else {
            guard let previous, let job = previous.job else { return }
            key = previous.key
            request = .init(action: action, id: job.id)
        }
        let reply = try await call(request, through: bridge, generation: generation)
        guard let job = reply.job, job.target == machine, request.id == nil || request.id == job.id else {
            if action == "create", let reason = reply.reason, !reason.isEmpty {
                attempts.removeValue(forKey: machine)
                throw DeskError.invalid(Self.reason(reason))
            }
            throw DeskError.invalid("未收到有效的唤醒任务回执")
        }
        attempts[machine] = Attempt(key: key, job: job)
    }

    static func reason(_ reason: String) -> String {
        switch reason {
        case "not_registered": "请先设置站点并登记目标网卡。"
        case "no_proxy": "请为目标选择同站点已配置代发的代理。"
        case "site_mismatch": "请将目标和代理加入同一站点。"
        case "no_interface": "代理没有可用的已配置接口。请在代理端检查站点和网卡。"
        case "send_failed": "代理未能发送唤醒包。"
        case "dispatch_unknown": "未收到代理代发回执。"
        case "authorization_revoked": "站点或代理授权已撤销。"
        case "canceled", "expired", "": ""
        default: "服务器返回未知原因。"
        }
    }
}
