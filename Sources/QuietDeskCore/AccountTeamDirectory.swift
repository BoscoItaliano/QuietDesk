import Foundation
import SwiftUI

public struct AccountTeamScope: Hashable, Sendable {
    fileprivate let directoryEpoch: UInt64
    private let account: UUID
    private let device: UUID
    private let server: String

    public init?(_ snapshot: AccountStateSnapshot?) {
        guard let snapshot, snapshot.phase == .loggedIn, let account = snapshot.account, let directoryEpoch = snapshot.directoryEpoch else { return nil }
        self.directoryEpoch = directoryEpoch
        self.account = account.id
        self.device = snapshot.device.uuid
        self.server = snapshot.server.url
    }
}

public struct AccountTeamDevice: Sendable {
    public let organizationId: UUID
    public let machineId: UUID
    public let name: String
    public let scope: AccountTeamScope

    public func exchangeTarget(audience: UUID) -> AccountExchangeTarget {
        .organization(id: organizationId, machine: machineId, audience: audience, directoryEpoch: scope.directoryEpoch)
    }

    public var reference: String { "organization:\(organizationId.uuidString)/\(machineId.uuidString)" }

    public func routes(through bridge: any AccountKernelBridge) async throws -> AccountRoutePlan {
        struct Request: Encodable {
            let organizationId: String
            let machineId: String
            let directoryEpoch: UInt64
        }
        return try await bridge.call("account.organization.route", params: Request(
            organizationId: organizationId.uuidString.lowercased(),
            machineId: machineId.uuidString.lowercased(), directoryEpoch: scope.directoryEpoch))
    }
}

public struct AccountTeamDirectory: View {
    private struct Entry: Decodable, Identifiable {
        let id: UUID
        let name: String?
        let ownerName: String?
        let desktopAccess: String?

        var canConnect: Bool { desktopAccess == "available" || desktopAccess == "view" }
        var accessLabel: String {
            switch desktopAccess {
            case "available": return "桌面访问 · 需现场批准"
            case "view": return "仅查看 · 需现场批准"
            case "denied": return "当前角色无桌面访问权限"
            case "approval-required": return "须使用已审批的委派访问"
            case "self": return "本机"
            default: return "此设备不支持团队桌面访问"
            }
        }
    }

    private struct RefreshKey: Hashable { let scope: AccountTeamScope; let selection: UUID? }

    private struct Page: Decodable {
        struct Organization: Decodable { let role: String }
        let entries: [Entry]
        let next: String?
        let organization: Organization?
    }

    private let bridge: any AccountKernelBridge
    private let scope: AccountTeamScope
    private let currentScope: @MainActor () -> AccountTeamScope?
    private let disabled: Bool
    private let connect: (AccountTeamDevice) -> Void
    private let connectTitle: String
    private let allowsHostEnrollment: Bool
    @State private var confirmsEnrollment = false
    @State private var enrolling = false
    @State private var enrollmentMessage: String?
    @State private var canEnroll = false
    @State private var organizations: [Entry] = []
    @State private var loadedDevices: (RefreshKey, [Entry])?
    @State private var organizationID: UUID?
    @State private var selectedID: UUID?
    @State private var error: String?
    @State private var loading = true

    public init(bridge: any AccountKernelBridge, scope: AccountTeamScope, disabled: Bool = false,
                connectTitle: String = "连接", allowsHostEnrollment: Bool = false, currentScope: @escaping @MainActor () -> AccountTeamScope?,
                connect: @escaping (AccountTeamDevice) -> Void) {
        self.bridge = bridge
        self.scope = scope
        self.currentScope = currentScope
        self.disabled = disabled
        self.connectTitle = connectTitle
        self.allowsHostEnrollment = allowsHostEnrollment
        self.connect = connect
    }

    private var refreshKey: RefreshKey { RefreshKey(scope: scope, selection: organizationID) }

    private var devices: [Entry] {
        guard let (key, rows) = loadedDevices, key == refreshKey else { return [] }
        return rows
    }

    public var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            Text("团队设备").font(.headline).accessibilityAddTraits(.isHeader)
            Picker("空间", selection: $organizationID) {
                Text("个人空间").tag(nil as UUID?)
                ForEach(organizations) { organization in
                    Text(title(organization, in: organizations)).tag(Optional(organization.id))
                }
            }
            if loading {
                ProgressView("正在加载团队目录…").controlSize(.small)
            } else if let error {
                Text(error).font(.footnote).foregroundStyle(.secondary)
            } else if organizationID != nil {
                if devices.isEmpty { Text("此团队暂无设备").foregroundStyle(.secondary) }
                if allowsHostEnrollment, canEnroll, let organizationID, !devices.contains(where: { $0.desktopAccess == "self" }) {
                    Button("将本机加入此团队…") { confirmsEnrollment = true }
                        .disabled(disabled || enrolling)
                        .confirmationDialog("加入后，本机共享将受此团队的主机策略约束。",
                                            isPresented: $confirmsEnrollment) {
                            Button("加入团队") { Task { await enrollHost(in: organizationID) } }
                        }
                    if let enrollmentMessage { Text(enrollmentMessage).foregroundStyle(.secondary) }
                }
                ForEach(devices) { device in
                    Button {
                        selectedID = device.id
                    } label: {
                        VStack(alignment: .leading, spacing: 4) {
                            Label(title(device, in: devices),
                                  systemImage: selectedID == device.id ? "largecircle.fill.circle" : "circle")
                            Text("所有者：\(device.ownerName ?? "未知") · \(device.accessLabel)")
                                .font(.footnote).foregroundStyle(.secondary)
                        }
                        .frame(maxWidth: .infinity, minHeight: 44, alignment: .leading)
                        .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                    .accessibilityAddTraits(selectedID == device.id ? .isSelected : [])
                    .disabled(!device.canConnect || disabled)
                }
                if let organizationID, let device = devices.first(where: { $0.id == selectedID && $0.canConnect }) {
                    HStack {
                        Button(connectTitle, action: {
                            if currentScope() == scope {
                                selectedID = nil
                                connect(.init(organizationId: organizationID, machineId: device.id, name: device.name ?? device.id.uuidString, scope: scope))
                            }
                        })
                        .disabled(disabled)
                        Button("取消选择") { selectedID = nil }
                    }
                }
            }
        }
        .onChange(of: scope) { _, _ in
            organizations = []
            loadedDevices = nil
            organizationID = nil
            selectedID = nil
            error = nil
            loading = true
        }
        .onChange(of: organizationID) { _, _ in
            enrollmentMessage = nil
            canEnroll = false
            selectedID = nil
            loadedDevices = nil
            error = nil
            loading = true
        }
        .task(id: refreshKey) {
            let selection = organizationID
            while !Task.isCancelled {
                await refresh(selection)
                do { try await Task.sleep(for: .seconds(5)) } catch { return }
            }
        }
    }

    @MainActor
    private func enrollHost(in organization: UUID) async {
        struct Receipt: Decodable { let id: UUID }
        struct Request: Encodable { let organizationId: String; let directoryEpoch: UInt64 }
        guard currentScope() == scope, organizationID == organization, !enrolling else { return }
        enrolling = true
        defer { enrolling = false }
        do {
            let _: Receipt = try await bridge.call("account.organization.registerDevice",
                params: Request(organizationId: organization.uuidString.lowercased(), directoryEpoch: scope.directoryEpoch))
            try checkCurrent(organization)
            enrollmentMessage = nil
            await refresh(organization)
        } catch is CancellationError {
            return
        } catch {
            if (try? checkCurrent(organization)) != nil {
                enrollmentMessage = error.localizedDescription
            }
        }
    }

    private func title(_ entry: Entry, in entries: [Entry]) -> String {
        let name = entry.name ?? entry.id.uuidString
        if entries.contains(where: { $0.id != entry.id && $0.name == entry.name }) {
            return "\(name) · \(entry.id.uuidString.prefix(8))"
        }
        return name
    }

    @MainActor private func refresh(_ selection: UUID?) async {
        do {
            let (teams, _) = try await pages(view: "organizations", organization: nil)
            try checkCurrent(selection)
            organizations = teams
            if let selection, !teams.contains(where: { $0.id == selection }) {
                loadedDevices = nil
                organizationID = nil
                return
            }
            let rows: [Entry]
            let role: String?
            if let selection { (rows, role) = try await pages(view: "team-devices", organization: selection) }
            else { (rows, role) = ([], nil) }
            try checkCurrent(selection)
            canEnroll = role == "owner" || role == "admin" || role == "member"
            loadedDevices = (refreshKey, rows)
            if !rows.contains(where: { $0.id == selectedID && $0.canConnect }) { selectedID = nil }
            error = nil
        } catch is CancellationError {
            return
        } catch {
            guard (try? checkCurrent(selection)) != nil else { return }
            organizations = []
            loadedDevices = nil
            selectedID = nil
            self.error = error.localizedDescription
        }
        loading = false
    }

    @MainActor private func checkCurrent(_ selection: UUID?) throws {
        try Task.checkCancellation()
        guard organizationID == selection, currentScope() == scope else { throw CancellationError() }
    }

    private func pages(view: String, organization: UUID?) async throws -> ([Entry], String?) {
        struct Request: Encodable {
            let directoryEpoch: UInt64
            let view: String
            let organizationId: String?
            var after: String?
        }
        var query = Request(directoryEpoch: scope.directoryEpoch, view: view, organizationId: organization?.uuidString.lowercased())
        var entries: [Entry] = []
        var role: String?
        repeat {
            try Task.checkCancellation()
            let page: Page = try await bridge.call("account.organization.list", params: query)
            entries.append(contentsOf: page.entries)
            role = page.organization?.role
            query.after = page.next
        } while query.after != nil
        return (entries, role)
    }
}
