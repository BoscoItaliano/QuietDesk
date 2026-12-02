import SwiftUI

@MainActor
public struct AccountWakeView: View {
    @ObservedObject private var wake: AccountWake
    @Environment(\.dismiss) private var dismiss
    private let peer: AccountPeerState
    private let peers: [AccountPeerState]
    private let bridge: any AccountKernelBridge
    @State private var generation: UUID
    @State private var members: [AccountWake.Member] = []
    @State private var loaded = false
    @State private var site = ""
    @State private var proxy = ""
    @State private var mac = ""
    @State private var busy = false
    @State private var issue: String?
    @State private var operation: Task<Void, Never>?
    @State private var confirmSite = false

    public init(wake: AccountWake, peer: AccountPeerState, peers: [AccountPeerState], bridge: any AccountKernelBridge) {
        self.wake = wake
        self.peer = peer
        self.peers = peers
        self.bridge = bridge
        _generation = State(initialValue: wake.generation)
    }

    private var machine: String? { peer.managedMachine?.id.uuidString.lowercased() }
    private var member: AccountWake.Member? { members.first { $0.machine == machine } }
    private var attempt: AccountWake.Attempt? { machine.flatMap { wake.attempt($0) } }
    private var candidates: [AccountWake.Member] {
        guard let member else { return [] }
        return members.filter { $0.site == member.site && $0.machine != machine }
    }

    public var body: some View {
        Form {
            if let machine {
                Section("唤醒请求") {
                    if let job = attempt?.job {
                        Text(job.status).accessibilityIdentifier("wake-status")
                        LabeledContent("代理", value: machineName(job.proxy))
                        if let reason = job.reason, !AccountWake.reason(reason).isEmpty {
                            Text(AccountWake.reason(reason)).foregroundStyle(.secondary)
                        }
                        if job.outstanding {
                            Button("取消等待") { update("cancel", machine: machine) }.disabled(busy)
                            Text("已经发出的唤醒包无法撤回。").font(.footnote).foregroundStyle(.secondary)
                        }
                    }
                    if attempt?.job?.outstanding != true {
                        if (!peer.isSelf && member?.proxy != nil) || (attempt != nil && attempt?.job == nil) {
                            Button(attempt == nil || attempt?.job != nil ? "请求唤醒" : "恢复请求") {
                                update("create", machine: machine)
                            }.disabled(busy)
                        } else if loaded {
                            Text("尚未登记代理。先为目标及可代发机器设置同一站点，再登记目标网卡和代理。")
                        }
                    }
                }
                if loaded {
                    Section("站点与代理") {
                        Picker("站点", selection: $site) {
                            Text("未分配").tag("")
                            ForEach(Array(Set(members.map(\.site))).sorted(), id: \.self) { id in
                                Text(siteName(id)).tag(id)
                            }
                            Text("创建新站点").tag("new")
                        }
                        Button("保存站点") { confirmSite = true }
                            .disabled(busy || site == (member?.site ?? ""))
                        if let member {
                            if let registered = member.proxy, !registered.isEmpty {
                                LabeledContent("已登记代理", value: machineName(registered))
                            }
                            LabeledContent("站点 UUID", value: member.site).textSelection(.enabled)
                            Picker("同站点代理", selection: $proxy) {
                                Text("请选择").tag("")
                                ForEach(candidates, id: \.machine) { relay in
                                    Text(machineName(relay.machine)).tag(relay.machine)
                                }
                            }
                            if !proxy.isEmpty {
                                TextField("目标有线网卡 MAC", text: $mac)
                                Button("登记目标与代理") {
                                    perform {
                                        let address = try MACAddress(parsing: mac)
                                        let reply = try await send(.init(action: "register", machine: machine,
                                                                         site: member.site, proxy: proxy, mac: address.formatted))
                                        if let reason = reply.reason, !reason.isEmpty { throw DeskError.invalid(AccountWake.reason(reason)) }
                                        try await load()
                                    }
                                }
                                .disabled(busy || (try? MACAddress(parsing: mac)) == nil)
                            }
                            if member.proxy != nil {
                                Button("移除唤醒登记", role: .destructive) {
                                    perform {
                                        _ = try await send(.init(action: "unregister", machine: machine))
                                        try await load()
                                    }
                                }.disabled(busy)
                            }
                            Text("代理需在同一局域网启用代发。在受管 Mac 上，由管理员运行 QuietDeskManagedMac wake-enable，提供站点 UUID 和本地接口名。")
                                .font(.footnote).foregroundStyle(.secondary)
                        }
                    }
                }
                if let issue { Text(issue).foregroundStyle(.secondary) }
                if attempt != nil, attempt?.job == nil {
                    Text("尚未确认服务器是否已受理。恢复请求会查询同一任务。").font(.footnote)
                }
                Button("刷新站点与代理") { perform { try await load() } }.disabled(busy)
            } else {
                Text("请先在目标和代理设备完成受管机器绑定，再分配站点。仍可在已保存的连接中使用局域网唤醒。")
            }
        }
        .formStyle(.grouped)
        .navigationTitle("唤醒 · \(peer.name)")
        .toolbar { Button("关闭") { dismiss() } }
        .disabled(generation != wake.generation)
        .confirmationDialog("保存站点会撤销受影响的唤醒登记和请求。", isPresented: $confirmSite) {
            Button("保存站点") {
                guard let machine else { return }
                perform {
                    let selected = site == "new" ? UUID().uuidString.lowercased() : site
                    _ = try await send(.init(action: "site", machine: machine, site: selected))
                    try await load()
                }
            }
        }
        .task {
            guard let machine else { return }
            perform { try await load() }
            while !Task.isCancelled {
                do { try await Task.sleep(for: .seconds(2)) } catch { return }
                if !busy, attempt?.job?.outstanding == true { update("inspect", machine: machine) }
            }
        }
        .onChange(of: wake.generation) { _, _ in dismiss() }
        .onDisappear { operation?.cancel() }
        .frame(idealWidth: 470, idealHeight: 520)
    }

    private func send(_ request: AccountWake.Request) async throws -> AccountWake.Reply {
        try await wake.call(request, through: bridge, generation: generation)
    }

    private func load() async throws {
        members = try await send(.init(action: "list")).members ?? []
        site = member?.site ?? ""
        proxy = member?.proxy ?? ""
        mac = member?.mac ?? ""
        loaded = true
    }

    private func perform(_ work: @escaping @MainActor () async throws -> Void) {
        guard !busy else { return }
        busy = true
        issue = nil
        operation = Task {
            defer { busy = false }
            do { try await work() }
            catch is CancellationError {}
            catch { issue = error.localizedDescription }
        }
    }

    private func update(_ action: String, machine: String) {
        perform { try await wake.update(action, machine: machine, through: bridge, generation: generation) }
    }

    private func machineName(_ id: String) -> String {
        guard let device = peers.first(where: { $0.managedMachine?.id.uuidString.lowercased() == id }) else { return id }
        let presence = device.managedMachine?.onlineRole == nil ? "离线" : "在线"
        return "\(device.name) · \(id.prefix(8)) · \(presence)"
    }

    private func siteName(_ id: String) -> String {
        let devices = members.filter { $0.site == id }
        if devices.count == 1, let device = devices.first {
            return "\(machineName(device.machine)) · \(id.prefix(8))"
        }
        return "站点 \(id.prefix(8)) · \(devices.count) 台"
    }
}
