import QuietDeskCore
import SwiftUI

@main
struct QuietDeskMobileApp: App {
    var body: some Scene {
        WindowGroup {
            MobileRootView()
        }
    }
}

struct MobileRootView: View {
    @State private var invitationInput = ""
    @State private var parsedSummary: String?

    var body: some View {
        NavigationStack {
            List {
                Section("快速连接") {
                    TextField("粘贴 quietdesk:// 连接信息", text: $invitationInput)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                        .onChange(of: invitationInput) { _, value in
                            if let inv = ConnectionInvitation(text: value) {
                                parsedSummary = "\(inv.address):\(inv.port)"
                            } else {
                                parsedSummary = nil
                            }
                        }
                    if let parsedSummary {
                        LabeledContent("已识别目标", value: parsedSummary)
                    }
                }
                Section("核心能力状态") {
                    LabeledContent("硬件 HEVC 解码", value: VideoDecoder.hardwareHEVCAvailable ? "支持" : "仅 H.264")
                    LabeledContent("硬件 HEVC 4:4:4", value: VideoDecoder.hardwareHEVC444Available ? "支持" : "不支持")
                }
            }
            .navigationTitle("QuietDesk")
        }
    }
}
