import SwiftUI

struct MacSessionPDFPrintControls: View {
    @ObservedObject var printer: MacSessionPDFPrint
    let host: Bool
    var choose: (() -> Void)?

    var body: some View {
        if printer.permitted || printer.status != nil || !host {
            VStack(alignment: .leading, spacing: 5) {
                if let status = printer.status {
                    Label(status, systemImage: "printer")
                } else if !host {
                    LabeledContent("PDF 打印", value: printer.permitted ? "等待被控端选择文件" : "当前会话不可用")
                }
                if let offer = printer.offer {
                    Text(offer.names.first ?? "")
                        .lineLimit(1)
                        .truncationMode(.middle)
                    Text(ByteCountFormatter.string(fromByteCount: Int64(offer.bytes), countStyle: .file))
                }
                HStack {
                    if host && printer.permitted && !printer.active {
                        Button("选择 PDF 交给控制端打印…") { choose?() }
                    }
                    if printer.offer != nil { Button("接收 PDF") { printer.accept() } }
                    if printer.readyName != nil { Button("打开系统打印面板…") { printer.openPanel() } }
                    if printer.active {
                        Button(printer.offer == nil ? "取消 PDF 任务" : "拒收", role: .destructive) { printer.cancel() }
                    }
                }
            }
        }
    }
}

struct MacViewerPrintNotice: View {
    @ObservedObject var printer: MacSessionPDFPrint

    var body: some View {
        if printer.active {
            MacSessionPDFPrintControls(printer: printer, host: false)
                .padding(8)
                .background(.regularMaterial, in: RoundedRectangle(cornerRadius: 8))
        }
    }
}
