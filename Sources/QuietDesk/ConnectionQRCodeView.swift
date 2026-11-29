import AppKit
import QuietDeskCore
import SwiftUI

struct ConnectionQRCodeSheet: View {
    @ObservedObject var model: DeskModel
    @ObservedObject var tailnet: EmbeddedTailnet
    let localAddresses: [String]
    let initialAddress: String?
    let close: () -> Void

    @State private var selectedAddress: String = ""
    @State private var copyStatus: String?

    private var endpoints: [ConnectionInvitationEndpoint] {
        ConnectionInvitationEndpoint.candidates(
            localAddresses: localAddresses,
            officialTailnetIP: tailnet.official.isRunning ? tailnet.official.ip : nil,
            customTailnetIP: tailnet.custom.isRunning ? tailnet.custom.ip : nil
        )
    }

    private var activeEndpoint: ConnectionInvitationEndpoint? {
        endpoints.first { $0.address == selectedAddress } ?? endpoints.first
    }

    private var currentInvitation: ConnectionInvitation? {
        guard let endpoint = activeEndpoint,
              let port = UInt16(model.hostPort),
              let key = try? PairingKey(code: model.hostCode) else { return nil }
        return try? ConnectionInvitation(address: endpoint.address, port: port, key: key)
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 16) {
            HStack(alignment: .firstTextBaseline) {
                VStack(alignment: .leading, spacing: 4) {
                    Text("连接二维码")
                        .font(.system(size: 16, weight: .semibold))
                        .foregroundStyle(DeskPalette.ink)
                    Text("使用手机或平板端 QuietDesk 扫描即可填入地址、端口与配对码。")
                        .font(.system(size: 12.5))
                        .foregroundStyle(DeskPalette.secondary)
                }
                Spacer(minLength: 12)
                Button("关闭") { close() }
                    .buttonStyle(DeskButtonStyle(.secondary))
                    .keyboardShortcut(.cancelAction)
            }

            if endpoints.count > 1 {
                DeskSettingsGroup(title: "连接线路") {
                    Picker("选择二维码携带的地址", selection: $selectedAddress) {
                        ForEach(endpoints) { endpoint in
                            Text("\(endpoint.source.badge) · \(endpoint.endpointLabel(port: model.hostPort))")
                                .tag(endpoint.address)
                        }
                    }
                    .pickerStyle(.menu)
                    .labelsHidden()
                    .padding(.vertical, 6)
                }
            }

            if let endpoint = activeEndpoint, let invitation = currentInvitation,
               let qrImage = ConnectionQRCode.cgImage(for: invitation, moduleScale: 8, quietZoneModules: 2) {
                VStack(spacing: 12) {
                    Image(nsImage: NSImage(cgImage: qrImage, size: NSSize(width: 224, height: 224)))
                        .interpolation(.none)
                        .resizable()
                        .scaledToFit()
                        .frame(width: 224, height: 224)
                        .padding(12)
                        .background(Color.white)
                        .clipShape(RoundedRectangle(cornerRadius: 12, style: .continuous))
                        .overlay(
                            RoundedRectangle(cornerRadius: 12, style: .continuous)
                                .stroke(DeskPalette.hairline, lineWidth: 1)
                        )
                        .accessibilityLabel("QuietDesk 连接二维码")

                    HStack(spacing: 8) {
                        DeskPillBadge(text: endpoint.source.badge, symbol: "qrcode", tint: DeskPalette.accent)
                        Text(endpoint.endpointLabel(port: model.hostPort))
                            .font(.system(size: 12.5, design: .monospaced))
                            .foregroundStyle(DeskPalette.secondary)
                            .textSelection(.enabled)
                    }
                }
                .frame(maxWidth: .infinity)
                .padding(.vertical, 4)

                HStack(spacing: 10) {
                    Button("复制连接信息") {
                        copyStatus = model.copyConnectionInvitation(address: endpoint.address)
                    }
                    .buttonStyle(DeskButtonStyle(.secondary))

                    if let copyStatus {
                        Text(copyStatus)
                            .font(.system(size: 11.5))
                            .foregroundStyle(DeskPalette.secondary)
                            .lineLimit(2)
                    }
                    Spacer(minLength: 0)
                }
            } else {
                DeskSurfaceCard(padding: 14) {
                    Text(model.hostCode.isEmpty ? "尚未生成本机配对码，请先生成配对码。" : "当前没有可用的局域网或 Tailscale 地址。")
                        .font(.system(size: 13))
                        .foregroundStyle(DeskPalette.secondary)
                        .frame(maxWidth: .infinity, alignment: .leading)
                }
            }

            Text("安全提示：二维码在本地离线生成，包含完整配对码。离开当前窗口会自动关闭，请仅限本人设备当面扫描，切勿截图发送。")
                .font(.system(size: 11.5))
                .foregroundStyle(DeskPalette.amber)
                .fixedSize(horizontal: false, vertical: true)
        }
        .padding(22)
        .frame(width: 420)
        .deskSurface()
        .onAppear {
            if let initialAddress, endpoints.contains(where: { $0.address == initialAddress }) {
                selectedAddress = initialAddress
            } else if let first = endpoints.first {
                selectedAddress = first.address
            }
        }
    }
}
