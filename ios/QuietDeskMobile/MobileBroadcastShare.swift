import CryptoKit
import QuietDeskCore
import ReplayKit
import SwiftUI

struct MobileBroadcastShare: View {
    @StateObject private var share: MobileBroadcastApproval
    @Environment(\.dismiss) private var dismiss
    @State private var code = ""

    init(account: MobileAccountManager) {
        _share = StateObject(wrappedValue: MobileBroadcastApproval(account: account))
    }

    var body: some View {
        NavigationStack {
            Form {
                Section {
                    Text(QuietDeskText.text(share.status)).accessibilityIdentifier("broadcastShareStatus")
                    if let code = share.invitationCode {
                        Text(code).font(.title3.monospaced()).textSelection(.enabled)
                        Text(QuietDeskText.text("把协助码发给你信任的技术员。"))
                    }
                }
                if !share.running && share.available {
                    Section {
                        TextField(QuietDeskText.text("技术员提供的协助码"), text: $code)
                            .textInputAutocapitalization(.characters)
                            .autocorrectionDisabled()
                        Button(QuietDeskText.text("领取邀请")) {
                            share.start(code: code.trimmingCharacters(in: .whitespacesAndNewlines))
                            code = ""
                        }
                        .disabled(code.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                        Button(QuietDeskText.text("生成协助码")) { share.start(code: nil) }
                    }
                }
                if let technician = share.technician {
                    Section {
                        Text(QuietDeskText.format("技术员：%@", technician))
                        Button(QuietDeskText.text("同意仅观看")) { share.decide("view") }
                        Button(QuietDeskText.text("拒绝"), role: .destructive) { share.decide("deny") }
                    }
                }
                if share.armed, let extensionID = share.extensionID {
                    Section {
                        if share.showPicker {
                            HStack {
                                Text(QuietDeskText.text("打开系统广播面板")).accessibilityHidden(true)
                                Spacer()
                                BroadcastPicker(extensionID: extensionID).frame(width: 44, height: 44)
                            }
                        }
                        Text(QuietDeskText.text("系统广播会共享切换后的屏幕。可在控制中心或系统录屏指示处随时停止。系统会遮挡受保护的内容。"))
                            .font(.footnote)
                    }
                }
                if share.running {
                    Button(QuietDeskText.text("结束共享"), role: .destructive) { share.finish(QuietDeskText.text("已结束共享")) }
                }
            }
            .navigationTitle(QuietDeskText.text("共享此设备屏幕"))
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button(QuietDeskText.text("关闭")) { share.finish(QuietDeskText.text("已关闭共享")); dismiss() }
                }
            }
        }
        .onDisappear { share.finish("已关闭共享") }
    }
}

private struct BroadcastPicker: UIViewRepresentable {
    let extensionID: String

    func makeUIView(context: Context) -> RPSystemBroadcastPickerView {
        let picker = RPSystemBroadcastPickerView()
        picker.preferredExtension = extensionID
        picker.showsMicrophoneButton = false
        picker.accessibilityLabel = QuietDeskText.text("打开系统广播面板")
        return picker
    }

    func updateUIView(_ uiView: RPSystemBroadcastPickerView, context: Context) {}
}

@MainActor
private final class MobileBroadcastApproval: ObservableObject {
    @Published private(set) var status = "临时共享屏幕供技术员观看。"
    @Published private(set) var running = false
    @Published private(set) var technician: String?
    @Published private(set) var invitationCode: String?
    @Published private(set) var showPicker = false

    let extensionID = Bundle.main.builtInPlugInsURL
        .flatMap { Bundle(url: $0.appending(path: "QuietDeskBroadcast.appex")) }?.bundleIdentifier
    private let mailbox = BroadcastMailbox()
    private let account: MobileAccountManager
    private var worker: Task<Void, Never>?
    private var invite: String?
    @Published private var grantID: UUID?
    private var decision: String?
    private var service: BroadcastGuestService?

    var armed: Bool { grantID != nil }

    var available: Bool {
        #if targetEnvironment(simulator)
        false
        #else
        extensionID != nil && mailbox != nil
        #endif
    }

    init(account: MobileAccountManager) {
        self.account = account
        if !available { status = "屏幕共享不可用。请在真机上使用包含广播扩展和共享容器签名的安装包。" }
    }

    func start(code: String?) {
        guard !running, available, let mailbox else { return }
        guard let server = account.snapshot?.server, !server.pinned,
              let origin = BroadcastGuestService.origin(server.url) else {
            status = "屏幕共享需要受系统信任的 HTTPS 账号服务器。当前版本未接入账号服务器的证书指纹配置。"
            return
        }
        let token = SymmetricKey(size: .bits256).withUnsafeBytes {
            Data($0).base64EncodedString().replacingOccurrences(of: "+", with: "-")
                .replacingOccurrences(of: "/", with: "_").replacingOccurrences(of: "=", with: "")
        }
        let service = BroadcastGuestService(origin: origin, token: token)
        self.service = service
        running = true
        status = "正在联系协助服务…"
        worker = Task {
            do {
                let request: TemporaryAssistance.Request
                if let code { request = .init("claim", code: code) }
                else { request = try await TemporaryAssistance.newInvitation(through: account) }
                try Task.checkCancellation()
                let created = try await service.request(request.action, invite: request.invite, code: request.code)
                guard !Task.isCancelled else {
                    _ = try? await service.request("close", invite: created.invite)
                    return
                }
                invite = created.invite
                invitationCode = created.state == "waiting" ? request.code : nil
                var state = created
                while !Task.isCancelled {
                    switch state.state {
                    case "waiting":
                        status = "等待技术员领取"
                    case "confirmation":
                        invitationCode = nil
                        technician = state.technician
                        status = "请在现场核对技术员身份"
                    default:
                        finish(state.endingMessage)
                        return
                    }
                    let selected = decision
                    decision = nil
                    if let selected {
                        let next = try await service.request("decide", invite: created.invite, decision: selected)
                        try Task.checkCancellation()
                        if selected == "view", next.state == "approved" {
                            let grant = BroadcastInvitation(id: UUID(), origin: origin, token: token,
                                invite: next.invite, startBefore: .now.addingTimeInterval(45))
                            try mailbox.arm(grant)
                            grantID = grant.id
                            showPicker = true
                            status = "请在系统广播面板中确认开始。"
                            try await monitor(grant, mailbox: mailbox)
                            return
                        }
                        state = next
                        continue
                    }
                    try await Task.sleep(for: .seconds(1))
                    state = try await service.request("status", invite: created.invite)
                    try Task.checkCancellation()
                }
            } catch {
                if !Task.isCancelled { finish(error.localizedDescription) }
            }
        }
    }

    func decide(_ decision: String) {
        guard technician != nil else { return }
        technician = nil
        self.decision = decision
    }

    private func monitor(_ grant: BroadcastInvitation, mailbox: BroadcastMailbox) async throws {
        while !Task.isCancelled {
            if let event = mailbox.status(for: grant.id) {
                showPicker = false
                let fresh = Date.now.timeIntervalSince(event.updated) < 8
                let phase = fresh ? event.phase : .revoked
                if phase == .ended || phase == .revoked {
                    finish(phase.title)
                    return
                }
                status = phase.title
            } else if .now >= grant.startBefore {
                finish("未收到系统广播启动确认，请重新发起邀请。")
                return
            }
            try await Task.sleep(for: .seconds(1))
        }
    }

    func finish(_ message: String) {
        guard running else { return }
        worker?.cancel()
        worker = nil
        if let grantID { mailbox?.disarm(grantID) }
        grantID = nil
        if let service, let invite {
            Task {
                _ = try? await service.request("close", invite: invite)
                service.invalidate()
            }
        } else {
            service?.invalidate()
        }
        service = nil
        invite = nil
        decision = nil
        technician = nil
        invitationCode = nil
        running = false
        showPicker = false
        status = message
    }
}
