#if os(iOS)
import PhotosUI
import QuietDeskCore
import SwiftUI
import UIKit
import UniformTypeIdentifiers

/// Session Control Center sheet for M-WP4: 48 kHz Opus audio, multi-display switching,
/// live quality/FPS/codec/4:4:4, host session effects, remote screen unlock, desktop actions,
/// and on-demand clipboard + explicit file transfer.
struct MobileSessionToolsSheet: View {
    @ObservedObject var session: MobileViewerSession
    @Binding var showVirtualMouse: Bool
    @Binding var showPointerButtons: Bool
    let onRotate: () -> Void
    let onHideControls: () -> Void
    let onToggleShortcuts: () -> Void
    let onOpenPassword: () -> Void
    @Environment(\.dismiss) private var dismiss

    @State private var selectedEdge: Int = 1920
    @State private var selectedFPS: Int = 60
    @State private var selectedMbps: Int = 12
    @State private var selectedCodec: VideoCodec = .h264
    @State private var use444: Bool = false

    @State private var unlockPassword: String = ""
    @State private var unlockMessage: String?
    @State private var outgoingText: String = ""
    @State private var showingFileImporter = false
    @State private var selectedPhotoItem: PhotosPickerItem?

    var body: some View {
        NavigationStack {
            Form {
                Section("控制") {
                    Toggle("仅观看", isOn: $session.viewOnly)
                    Button {
                        dismiss()
                        onRotate()
                    } label: {
                        Label("旋转屏幕", systemImage: "rotate.right")
                    }
                    Button {
                        dismiss()
                        onHideControls()
                    } label: {
                        Label("全屏", systemImage: "arrow.up.left.and.arrow.down.right")
                    }
                }

                Section("操作方式") {
                    Picker("操作方式", selection: $session.touchMode) {
                        ForEach(MobileTouchMode.allCases, id: \.self) { mode in
                            Text(mode.label).tag(mode)
                        }
                    }
                    .pickerStyle(.segmented)
                    if session.touchMode == .directTouch {
                        Toggle("虚拟鼠标", isOn: $showVirtualMouse)
                    } else {
                        Toggle("显示鼠标按键", isOn: $showPointerButtons)
                    }
                }

                Section("键盘") {
                    Button {
                        onToggleShortcuts()
                        dismiss()
                    } label: {
                        Label("切换快捷键栏显示", systemImage: "keyboard")
                    }
                    Button {
                        onOpenPassword()
                        dismiss()
                    } label: {
                        Label("模拟键入密码", systemImage: "key.horizontal")
                    }
                    .disabled(!session.effectiveCanControl)
                }

                if session.supportsRemoteAudio {
                    Section("远端系统声音（48 kHz Opus）") {
                        Toggle(
                            "播放远端系统声音",
                            isOn: Binding(
                                get: { session.remoteAudioEnabled || session.remoteAudioPending },
                                set: { session.setRemoteAudioEnabled($0) }
                            )
                        )
                        if let err = session.remoteAudioError {
                            Text(err)
                                .font(.caption)
                                .foregroundStyle(.red)
                        }
                    }
                }

                if session.supportsDisplaySwitching && !session.displays.isEmpty {
                    Section("远端显示器") {
                        ForEach(session.displays) { display in
                            Button {
                                session.selectDisplay(display.id)
                            } label: {
                                HStack {
                                    Text(display.summary)
                                        .foregroundStyle(.primary)
                                    Spacer()
                                    if session.selectedDisplayID == display.id {
                                        Image(systemName: "checkmark")
                                            .foregroundStyle(.blue)
                                    }
                                }
                            }
                        }
                    }
                }

                Section("实时画质与编码") {
                    Picker("最长边", selection: $selectedEdge) {
                        Text("1280").tag(1280)
                        Text("1920").tag(1920)
                        Text("2560").tag(2560)
                        Text("3840").tag(3840)
                        Text("原分辨率").tag(StreamSettings.nativeLongestEdge)
                    }
                    Picker("帧率", selection: $selectedFPS) {
                        Text("15 fps").tag(15)
                        Text("30 fps").tag(30)
                        Text("60 fps").tag(60)
                        Text("120 fps").tag(120)
                    }
                    Picker("码率上限", selection: $selectedMbps) {
                        ForEach([3, 5, 8, 12, 20, 30, 60], id: \.self) { mbps in
                            Text("\(mbps) Mbps").tag(mbps)
                        }
                    }
                    if session.supportsHEVC && VideoDecoder.hardwareHEVCAvailable {
                        Picker("视频编码", selection: $selectedCodec) {
                            Text("H.264").tag(VideoCodec.h264)
                            Text("HEVC (H.265)").tag(VideoCodec.hevc)
                        }
                        if selectedCodec == .hevc && session.supportsHEVC444 && VideoDecoder.hardwareHEVC444Available {
                            Toggle("HEVC 4:4:4 真彩", isOn: $use444)
                        }
                    }
                    Button("应用画质设置") {
                        try? session.chooseQuality(
                            settings: StreamSettings(longestEdge: selectedEdge, framesPerSecond: selectedFPS, megabits: selectedMbps),
                            codec: selectedCodec,
                            chroma: (selectedCodec == .hevc && use444) ? .yuv444 : .yuv420
                        )
                    }
                }

                if session.supportsDesktopActions {
                    Section("远端桌面空间") {
                        HStack {
                            Button("上一空间") { session.sendDesktopAction(.previousSpace) }
                                .buttonStyle(.bordered)
                            Spacer()
                            Button("调度中心") { session.sendDesktopAction(.missionControl) }
                                .buttonStyle(.bordered)
                            Spacer()
                            Button("下一空间") { session.sendDesktopAction(.nextSpace) }
                                .buttonStyle(.bordered)
                        }
                    }
                }

                if session.supportsSessionEffects {
                    Section("被控端隐私与节能") {
                        Toggle("被控端本机静音", isOn: Binding(
                            get: { session.sessionEffects.muted },
                            set: { v in
                                session.setSessionEffects(SessionEffectsState(
                                    muted: v,
                                    privacy: session.sessionEffects.privacy,
                                    lockOnDisconnect: session.sessionEffects.lockOnDisconnect,
                                    dimBuiltInDisplay: session.sessionEffects.dimBuiltInDisplay
                                ))
                            }
                        ))
                        Toggle("被控端隐私黑屏遮罩", isOn: Binding(
                            get: { session.sessionEffects.privacy },
                            set: { v in
                                session.setSessionEffects(SessionEffectsState(
                                    muted: session.sessionEffects.muted,
                                    privacy: v,
                                    lockOnDisconnect: session.sessionEffects.lockOnDisconnect,
                                    dimBuiltInDisplay: session.sessionEffects.dimBuiltInDisplay
                                ))
                            }
                        ))
                        if session.supportsSessionLock {
                            Toggle("断开连接时自动锁屏", isOn: Binding(
                                get: { session.sessionEffects.lockOnDisconnect },
                                set: { v in
                                    session.setSessionEffects(SessionEffectsState(
                                        muted: session.sessionEffects.muted,
                                        privacy: session.sessionEffects.privacy,
                                        lockOnDisconnect: v,
                                        dimBuiltInDisplay: session.sessionEffects.dimBuiltInDisplay
                                    ))
                                }
                            ))
                        }
                        if session.supportsDisplayDimming && session.builtInDisplayDimmable {
                            Toggle("调暗被控笔记本内建屏幕", isOn: Binding(
                                get: { session.sessionEffects.dimBuiltInDisplay },
                                set: { v in
                                    session.setSessionEffects(SessionEffectsState(
                                        muted: session.sessionEffects.muted,
                                        privacy: session.sessionEffects.privacy,
                                        lockOnDisconnect: session.sessionEffects.lockOnDisconnect,
                                        dimBuiltInDisplay: v
                                    ))
                                }
                            ))
                        }
                    }
                }

                if session.supportsSessionUnlock {
                    Section("远端锁屏解锁") {
                        SecureField("输入被控电脑锁屏密码", text: $unlockPassword)
                            .textInputAutocapitalization(.never)
                            .autocorrectionDisabled()
                        Button("解锁远端屏幕") {
                            do {
                                try session.unlockRemoteScreen(password: unlockPassword)
                                unlockPassword = ""
                                unlockMessage = "已发送加密解锁请求"
                            } catch {
                                unlockMessage = error.localizedDescription
                            }
                        }
                        .disabled(unlockPassword.isEmpty)
                        if let res = session.lastUnlockResult {
                            Text(res.error ?? (res.outcome == .unlocked ? "远端已成功解锁" : "远端当前未处于锁屏状态"))
                                .font(.caption)
                                .foregroundStyle(res.outcome == .failed ? .red : .secondary)
                        } else if let unlockMessage {
                            Text(unlockMessage)
                                .font(.caption)
                                .foregroundStyle(.secondary)
                        }
                    }
                }

                if session.supportsClipboardSync {
                    Section("按需剪贴板与文件传输（零后台读取）") {
                        TextField("输入要发送到远端的文字", text: $outgoingText)
                        HStack {
                            Button("发送上方文字") {
                                guard !outgoingText.isEmpty else { return }
                                session.pushClipboardText(outgoingText)
                                outgoingText = ""
                            }
                            .disabled(outgoingText.isEmpty)
                            Spacer()
                            Button("发送本机剪贴板") {
                                if let img = UIPasteboard.general.image, let png = img.pngData() {
                                    session.pushClipboardPNG(png)
                                } else if let str = UIPasteboard.general.string, !str.isEmpty {
                                    session.pushClipboardText(str)
                                }
                            }
                        }

                        Button {
                            session.pullRemoteClipboard()
                        } label: {
                            HStack {
                                Label("拉取远端剪贴板", systemImage: "arrow.down.doc")
                                Spacer()
                                if let manifest = session.remoteClipboardManifest {
                                    Text(manifest.kind == .png ? "远端已复制图片" : "远端已复制文字")
                                        .font(.caption)
                                        .foregroundStyle(.secondary)
                                }
                            }
                        }

                        if let rxText = session.lastReceivedClipboardText {
                            VStack(alignment: .leading, spacing: 6) {
                                Text(rxText)
                                    .font(.caption)
                                    .lineLimit(4)
                                Button("写入本机剪贴板") {
                                    UIPasteboard.general.string = rxText
                                }
                                .font(.caption.weight(.semibold))
                            }
                        }

                        if let rxPNG = session.lastReceivedClipboardPNG, let uiImg = UIImage(data: rxPNG) {
                            VStack(alignment: .leading, spacing: 6) {
                                Image(uiImage: uiImg)
                                    .resizable()
                                    .scaledToFit()
                                    .frame(maxHeight: 120)
                                    .clipShape(RoundedRectangle(cornerRadius: 8))
                                Button("保存图片到本机剪贴板") {
                                    UIPasteboard.general.image = uiImg
                                }
                                .font(.caption.weight(.semibold))
                            }
                        }

                        Button {
                            showingFileImporter = true
                        } label: {
                            Label("选择文件发送到远端…", systemImage: "paperplane")
                        }

                        PhotosPicker(selection: $selectedPhotoItem, matching: .images) {
                            Label("从相册选择图片作为文件发送…", systemImage: "photo")
                        }
                        .onChange(of: selectedPhotoItem) { _, item in
                            guard let item else { return }
                            Task {
                                if let data = try? await item.loadTransferable(type: Data.self),
                                   let uiImage = UIImage(data: data),
                                   let png = uiImage.pngData() {
                                    session.pushClipboardPNG(png)
                                }
                            }
                        }

                        if let status = session.clipboardStatusMessage {
                            Text(status)
                                .font(.caption)
                                .foregroundStyle(.secondary)
                        }
                        if !session.savedFileURLs.isEmpty {
                            Text("已接收 \(session.savedFileURLs.count) 个文件（位于「文件 → 我的 iPhone/iPad → QuietDesk → QuietDeskTransfers/ReceivedFiles」）")
                                .font(.caption2)
                                .foregroundStyle(.green)
                        }
                    }
                }
            }
            .scrollContentBackground(.hidden)
            .background(MobilePalette.session)
            .navigationTitle("会话工具")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .confirmationAction) {
                    Button("完成") { dismiss() }
                }
            }
            .onAppear {
                selectedEdge = session.appliedSettings.longestEdge
                selectedFPS = session.appliedSettings.framesPerSecond
                selectedMbps = session.appliedSettings.megabits
                selectedCodec = session.appliedCodec
                use444 = session.appliedChroma == .yuv444
            }
            .fileImporter(
                isPresented: $showingFileImporter,
                allowedContentTypes: [.item],
                allowsMultipleSelection: true
            ) { result in
                guard case .success(let urls) = result, !urls.isEmpty else { return }
                let tmpDir = FileManager.default.temporaryDirectory
                    .appendingPathComponent("quietdesk-outgoing-\(UUID().uuidString)", isDirectory: true)
                try? FileManager.default.createDirectory(at: tmpDir, withIntermediateDirectories: true)
                var copied: [URL] = []
                for url in urls {
                    let accessed = url.startAccessingSecurityScopedResource()
                    defer { if accessed { url.stopAccessingSecurityScopedResource() } }
                    let dst = tmpDir.appendingPathComponent(url.lastPathComponent)
                    if (try? FileManager.default.copyItem(at: url, to: dst)) != nil {
                        copied.append(dst)
                    }
                }
                if !copied.isEmpty {
                    session.sendFiles(copied)
                }
            }
        }
    }
}
#endif
