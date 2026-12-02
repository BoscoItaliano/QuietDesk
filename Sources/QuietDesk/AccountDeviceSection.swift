import QuietDeskCore
import SwiftUI

struct AccountDeviceSection: View {
    let devices: [AccountPeerState]
    let locked: Bool
    let openAccountDevice: (AccountPeerState) -> Void
    let openFileTransfer: (AccountPeerState) -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            Text("我的设备").font(.system(size: 17, weight: .semibold)).accessibilityAddTraits(.isHeader)
            if devices.isEmpty {
                Text("此账号下暂无其他设备").font(.system(size: 13)).foregroundStyle(DeskPalette.secondary)
            }
            ForEach(devices) { peer in
                HStack(spacing: 12) {
                    Button { openAccountDevice(peer) } label: {
                        HStack(spacing: 12) {
                            Image(systemName: accountDeviceSymbol(peer.platform)).frame(width: 24)
                            VStack(alignment: .leading, spacing: 3) {
                                Text(peer.name).font(.system(size: 13, weight: .semibold))
                                Text(accountDeviceStatus(peer)).font(.system(size: 12)).foregroundStyle(DeskPalette.secondary)
                            }
                            Spacer()
                            if peer.status == .connectable { Image(systemName: "chevron.right").foregroundStyle(DeskPalette.accent) }
                        }
                        .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                    Button("文件传输") { openFileTransfer(peer) }
                        .buttonStyle(DeskButtonStyle(.secondary))
                        .accessibilityLabel("与\(peer.name)传输文件")
                }
                .padding(11)
                .background(DeskPalette.cardBackground, in: RoundedRectangle(cornerRadius: 8))
                .overlay { RoundedRectangle(cornerRadius: 8).strokeBorder(DeskPalette.hairline) }
                .disabled(locked || peer.status != .connectable)
            }
        }
    }

    private func accountDeviceSymbol(_ platform: String) -> String {
        switch platform {
        case "ios": return "ipad"
        case "android": return "iphone"
        case "windows": return "desktopcomputer"
        default: return "laptopcomputer"
        }
    }

    private func accountDeviceStatus(_ peer: AccountPeerState) -> String {
        guard peer.status == .offline, peer.lastSeen > 0 else { return peer.status.title }
        let last = Date(timeIntervalSince1970: Double(peer.lastSeen))
        return "离线 · 最后在线 \(last.formatted(date: .abbreviated, time: .shortened))"
    }

}
