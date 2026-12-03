import AppKit
import SwiftUI
import QuietDeskCore

struct SessionChatControls: View {
    let localConsent: Bool
    let peerConsent: Bool
    let transcript: [ViewerSessionTools.ChatLine]
    let consent: (Bool) throws -> Void
    let send: (String) throws -> Void
    @State private var draft = ""
    @State private var failure: String?

    var body: some View {
        DisclosureGroup("会话聊天") {
            VStack(alignment: .leading, spacing: 8) {
                Toggle("同意本次会话聊天", isOn: Binding(get: { localConsent }, set: { value in
                    perform { try consent(value) }
                    if !value { draft = "" }
                }))
                Text(peerConsent ? "对方已同意聊天" : "等待对方同意聊天")
                    .foregroundStyle(DeskPalette.secondary)
                if localConsent && !transcript.isEmpty {
                    ScrollView {
                        VStack(alignment: .leading, spacing: 4) {
                            ForEach(transcript) { line in
                                Text(verbatim: (line.incoming ? "对方：" : "我：") + line.text)
                                    .textSelection(.enabled)
                            }
                        }
                        .frame(maxWidth: .infinity, alignment: .leading)
                    }
                    .frame(maxHeight: 120)
                }
                if localConsent && peerConsent {
                    HStack {
                        TextField("聊天消息", text: $draft).onSubmit(sendDraft)
                        Button("发送", action: sendDraft).disabled(draft.isEmpty)
                    }
                }
                if let failure { Text(failure).foregroundStyle(DeskPalette.secondary) }
            }
            .padding(.vertical, 6)
        }
    }

    private func sendDraft() {
        guard !draft.isEmpty else { return }
        perform {
            try send(draft)
            draft = ""
        }
    }

    private func perform(_ action: () throws -> Void) {
        do { try action(); failure = nil }
        catch { failure = error.localizedDescription }
    }
}

struct MacHostSessionToolsControls: View {
    @ObservedObject var tools: MacHostSessionTools

    var body: some View {
        if tools.mayAllowScreenshot {
            Toggle("允许对方在本次会话保存截图", isOn: Binding(get: { tools.screenshotAllowed },
                                                             set: tools.setScreenshotAllowed))
        }
        if tools.hasChat {
            SessionChatControls(localConsent: tools.localChatConsent, peerConsent: tools.peerChatConsent,
                                transcript: tools.transcript, consent: tools.setChatConsent, send: tools.sendChat)
        }
    }
}

struct MacViewerSessionToolsControls: View {
    @ObservedObject var tools: ViewerSessionTools
    @State private var summaryError: String?

    var body: some View {
        if let snapshot = tools.snapshot {
            DisclosureGroup("会话权限") {
                Text(permissionLabels(snapshot.permissions))
                    .foregroundStyle(DeskPalette.secondary)
                    .frame(maxWidth: .infinity, alignment: .leading)
            }
            if tools.hasChat, tools.allows(.chat) {
                SessionChatControls(localConsent: tools.localChatConsent, peerConsent: tools.peerChatConsent,
                                    transcript: tools.transcript, consent: tools.setChatConsent, send: tools.sendChat)
            }
            if tools.hasRecording {
                MacRecordingControls(tools: tools)
            }
            if tools.hasSummary, tools.allows(.systemSummary) {
                Button(tools.summaryPending ? "正在获取系统摘要…" : "获取远端系统摘要") {
                    do { try tools.requestSummary(); summaryError = nil }
                    catch { summaryError = error.localizedDescription }
                }
                .disabled(tools.summaryPending)
                if let summaryError { Text(summaryError) }
                if let summary = tools.summary {
                    Text(summaryText(summary)).textSelection(.enabled)
                }
            }
        }
    }

    private func permissionLabels(_ grants: SessionPermission) -> String {
        let labels: [(SessionPermission, String)] = [
            (.view, "观看"), (.input, "键鼠输入"), (.clipboardToHost, "发送剪贴板"),
            (.clipboardToViewer, "接收剪贴板"), (.filesToHost, "发送文件"),
            (.filesToViewer, "接收文件"), (.chat, "请求聊天"), (.systemSummary, "获取系统摘要"),
            (.recording, "请求录制"), (.screenshot, "保存截图"), (.power, "电源操作")
        ]
        let allowed = labels.compactMap { grants.contains($0.0) ? $0.1 : nil }
        return allowed.isEmpty ? "暂无已授予权限" : allowed.joined(separator: "、")
    }

    private func summaryText(_ outcome: SessionSummaryOutcome) -> String {
        switch outcome {
        case .failed(.denied): return "远端已拒绝获取系统摘要"
        case .failed(.unavailable): return "暂时无法获取远端系统摘要"
        case .available(let summary):
            let labels = [summary.osVersion, summary.architecture, summary.hardwareModel,
                          summary.logicalProcessors.map { "\($0) 个逻辑处理器" },
                          summary.memoryMiB.map { "\($0) MiB 内存" }]
            return labels.compactMap { $0 }.joined(separator: "\n")
        }
    }
}


struct MacRecordingControls: View {
    @ObservedObject var tools: ViewerSessionTools
    @State private var failure: String?
    @State private var choosingFolder = false

    var body: some View {
        DisclosureGroup("本地录制") {
            VStack(alignment: .leading, spacing: 7) {
                Text("保存视频画面。包含视频内已有的光标，不包含独立光标、远端声音或麦克风。")
                    .foregroundStyle(DeskPalette.secondary)
                if let status = tools.recordingState.label { Text(status) }
                if let failure { Text(failure) }
                if tools.recordingState.canStop {
                    Button("停止录制", role: .destructive) { tools.stopRecording() }
                } else {
                    Button("选择保存文件夹并请求录制…", action: chooseFolder)
                        .disabled(!tools.mayRequestRecording || choosingFolder)
                }
                if !tools.recordingURLs.isEmpty {
                    Button("在访达中显示已保存的录制（\(tools.recordingURLs.count)）") {
                        NSWorkspace.shared.activateFileViewerSelecting(tools.recordingURLs)
                    }
                }
            }
            .padding(.vertical, 6)
        }
    }

    private func chooseFolder() {
        let panel = NSOpenPanel()
        panel.title = "选择会话录制保存文件夹"
        panel.prompt = "选择文件夹"
        panel.canChooseFiles = false
        panel.canChooseDirectories = true
        panel.canCreateDirectories = true
        choosingFolder = true
        panel.begin { result in
            choosingFolder = false
            guard result == .OK, let directory = panel.url else { return }
            do { try tools.requestRecording(directory: directory); failure = nil }
            catch { failure = error.localizedDescription }
        }
    }
}

struct MacRecordingStatus: View {
    @ObservedObject var tools: ViewerSessionTools
    var previousSession = false

    var body: some View {
        if let status = tools.recordingState.label {
            HStack(spacing: 8) {
                Label(status, systemImage: "record.circle")
                if tools.recordingState.canStop {
                    Button("停止") { tools.stopRecording() }
                        .accessibilityLabel("停止会话录制")
                } else if previousSession && !tools.recordingURLs.isEmpty {
                    Button("显示文件") {
                        NSWorkspace.shared.activateFileViewerSelecting(tools.recordingURLs)
                    }
                }
            }
            .font(.callout)
            .padding(8)
            .background(.regularMaterial, in: RoundedRectangle(cornerRadius: 8))
        }
    }
}
