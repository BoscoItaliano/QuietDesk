import QuietDeskCore
import SwiftUI

struct AccountDeviceSection: View {
    let devices: [AccountPeerState]
    @ObservedObject var book: AccountAddressBook
    @State private var editor: AccountDeviceReference?
    let locked: Bool
    let openAccountDevice: (AccountPeerState) -> Void
    let openFileTransfer: (AccountPeerState) -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            Text("我的设备").font(.system(size: 17, weight: .semibold)).accessibilityAddTraits(.isHeader)
            if devices.isEmpty {
                Text("此账号下暂无其他设备").font(.system(size: 13)).foregroundStyle(DeskPalette.secondary)
            }
            AccountBookActions(book: book, peers: devices)
            ForEach(book.ordered(devices)) { peer in
                HStack(spacing: 12) {
                    Button { openAccountDevice(peer) } label: {
                        HStack(spacing: 12) {
                            Image(systemName: accountDeviceSymbol(peer.platform)).frame(width: 24)
                            VStack(alignment: .leading, spacing: 3) {
                                Text(book.title(peer)).font(.system(size: 13, weight: .semibold))
                                Text(accountDeviceStatus(peer)).font(.system(size: 12)).foregroundStyle(DeskPalette.secondary)
                                if let details = book.details(peer) {
                                    Text(details).font(.footnote).foregroundStyle(DeskPalette.secondary)
                                }
                            }
                            Spacer()
                            if peer.status == .connectable { Image(systemName: "chevron.right").foregroundStyle(DeskPalette.accent) }
                        }
                        .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                    .disabled(locked || peer.status != .connectable)
                    Button("文件传输") { openFileTransfer(peer) }
                        .buttonStyle(DeskButtonStyle(.secondary))
                        .accessibilityLabel("与\(peer.name)传输文件")
                        .disabled(locked || peer.status != .connectable)
                    if book.available { AccountBookDeviceMenu(peer: peer) { editor = $0 } }
                }
                .padding(11)
                .background(DeskPalette.cardBackground, in: RoundedRectangle(cornerRadius: 8))
                .overlay { RoundedRectangle(cornerRadius: 8).strokeBorder(DeskPalette.hairline) }
            }
        }
        .sheet(item: $editor) { ref in
            NavigationStack { AccountBookEditor(book: book, ref: ref, title: "地址簿资料") }
        }
        .onChange(of: book.generation) { _, _ in editor = nil }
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
