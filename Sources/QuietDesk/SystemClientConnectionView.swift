import SwiftUI

struct SystemClientConnectionView: View {
    let dismiss: () -> Void
    @Binding var opening: Bool

    @State private var service: SystemClientService = .rdp
    @State private var host = ""
    @State private var port = ""
    @State private var user = ""
    @State private var failure: String?
    @FocusState private var addressFocused: Bool

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            VStack(alignment: .leading, spacing: 12) {
                Picker("协议", selection: $service) {
                    ForEach(SystemClientService.allCases) { service in
                        Text(service.rawValue).tag(service)
                    }
                }
                HStack(alignment: .top, spacing: 12) {
                    VStack(alignment: .leading, spacing: 4) {
                        Text("域名或 IP").font(.caption)
                        TextField("host.example.com", text: $host)
                            .accessibilityLabel("域名或 IP")
                            .focused($addressFocused)
                    }
                    VStack(alignment: .leading, spacing: 4) {
                        Text("端口（可选）").font(.caption)
                        TextField(String(service.defaultPort), text: $port)
                            .accessibilityLabel("端口（可选）")
                    }
                    .frame(width: 108)
                }
                if service == .ssh {
                    TextField("SSH 用户名（可选）", text: $user)
                        .accessibilityLabel("SSH 用户名（可选）")
                }
                Text(service == .vnc
                     ? "请使用支持服务器身份验证的 VNC 配置。传统 VNC 密码无法核对服务器身份。"
                     : "请在\(service.clientName)中核对服务器身份，再选择凭据。")
                    .font(.caption)
                    .foregroundStyle(DeskPalette.secondary)
                if let failure {
                    DeskCalloutBox(message: failure, symbol: "exclamationmark.circle", tone: .danger)
                }
            }
            .disabled(opening)
            .padding(.horizontal, 24)
            .padding(.bottom, 16)
            Divider()
            HStack(spacing: 8) {
                Spacer()
                Button("取消", action: dismiss)
                    .buttonStyle(DeskButtonStyle(.secondary))
                    .keyboardShortcut(.cancelAction)
                    .disabled(opening)
                Button(opening ? "正在打开…" : "打开客户端", action: openClient)
                    .buttonStyle(DeskButtonStyle(.primary))
                    .keyboardShortcut(.defaultAction)
                    .disabled(opening || host.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
            }
            .padding(.horizontal, 24)
            .padding(.vertical, 12)
            .background(DeskPalette.insetBackground)
        }
        .onAppear { addressFocused = true }
        .onChange(of: service) { _, _ in
            port = ""
            failure = nil
        }
    }

    private func openClient() {
        do {
            let target = try SystemClientTarget(service: service, host: host, port: port, user: user)
            opening = true
            failure = nil
            Task { @MainActor in
                defer { opening = false }
                do {
                    try await target.open()
                    dismiss()
                } catch {
                    failure = error.localizedDescription
                }
            }
        } catch {
            failure = error.localizedDescription
        }
    }
}
