import SwiftUI
import PDFKit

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
                if let name = printer.queueName {
                    LabeledContent("本机打印目标", value: name)
                    if let uri = printer.queueURI { Text(uri).textSelection(.enabled) }
                }
                if let job = printer.queuedJob {
                    if let page = job.pdf.page(at: 0) {
                        Image(nsImage: page.thumbnail(of: NSSize(width: 144, height: 144), for: .cropBox))
                            .accessibilityLabel("作业首页预览")
                    }
                    Text("\(job.pdf.pageCount) 页")
                    if let media = job.media { LabeledContent("纸型", value: media) }
                    if let sides = job.sides {
                        let label = switch sides {
                        case "one-sided": "单面"
                        case "two-sided-long-edge": "沿长边翻转"
                        case "two-sided-short-edge": "沿短边翻转"
                        default: sides
                        }
                        LabeledContent("双面", value: label)
                    }
                }
                HStack {
                    if host && printer.permitted && !printer.active && !printer.queueActive {
                        Button("选择 PDF 交给控制端打印…") { choose?() }
                        if printer.queuePermitted {
                            Button("开启此会话的打印队列") { printer.startQueue() }
                        }
                    }
                    if printer.queueActive {
                        if printer.queuedJob != nil { Button("发送给此会话的控制端") { printer.sendQueuedPDF() } }
                        Button("关闭并丢弃队列", role: .destructive) { printer.cancel() }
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
