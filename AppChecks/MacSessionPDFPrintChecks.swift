import AppKit
import PDFKit
import QuietDeskCore

@MainActor
private final class FakePrintPanel: SessionPDFPrintPanel {
    var completion: ((SessionPDFPrintOutcome) -> Void)?
    var presentations = 0
    var canPresent = true

    func show(document: PDFDocument, title: String, completion: @escaping (SessionPDFPrintOutcome) -> Void) {
        precondition(document.pageCount == 1 && title == "sample.pdf")
        presentations += 1
        self.completion = completion
    }

    func cancel() { completion = nil }
}

@main
struct MacSessionPDFPrintChecks {
    @MainActor
    static func main() async throws {
        let files = FileManager.default
        let root = files.temporaryDirectory.appendingPathComponent("PrintChecks-\(UUID())")
        let sender = root.appendingPathComponent("sender")
        let receiver = root.appendingPathComponent("receiver")
        try files.createDirectory(at: sender, withIntermediateDirectories: true)
        try files.createDirectory(at: receiver, withIntermediateDirectories: true)
        defer { try? files.removeItem(at: root) }

        let pdf = sender.appendingPathComponent("sample.pdf")
        let fakePanel = FakePrintPanel()
        var bounds = CGRect(x: 0, y: 0, width: 200, height: 200)
        let context = CGContext(pdf as CFURL, mediaBox: &bounds, nil)!
        context.beginPDFPage(nil)
        context.fill(CGRect(x: 20, y: 20, width: 20, height: 20))
        context.endPDFPage()
        context.closePDF()

        let host = MacSessionPDFPrint(host: true, temporaryDirectory: sender)
        let viewer = MacSessionPDFPrint(host: false, temporaryDirectory: receiver, makePanel: { fakePanel })
        let hostExtensions = AppleSessionExtensions()
        let viewerExtensions = AppleSessionExtensions()
        var permission = true
        var tamperFileName = false
        hostExtensions.registerOutbound(.sessionPermissions)
        viewerExtensions.registerOutbound(.sessionPermissions)
        host.register(in: hostExtensions, allowed: { permission }) { message in
            var message = message
            if tamperFileName, message.kind == .pdfPrintFile, message.payload[16] == MessageKind.clipboardEntry.rawValue {
                var entry = try! JSONSerialization.jsonObject(with: message.payload.dropFirst(17)) as! [String: Any]
                entry["path"] = "../escape.pdf"
                var payload = Data(message.payload.prefix(17))
                payload.append(try! JSONSerialization.data(withJSONObject: entry))
                message = Message(.pdfPrintFile, payload)
            }
            _ = try! viewerExtensions.receive(message, reply: { _ in })
        }
        viewer.register(in: viewerExtensions, allowed: { permission }) {
            _ = try! hostExtensions.receive($0, reply: { _ in })
        }
        hostExtensions.beginHost(advertised: true)
        precondition(!host.available && !viewer.available)
        let offer = viewerExtensions.beginViewer(hostAdvertised: true)!
        _ = try hostExtensions.receive(offer) {
            _ = try! viewerExtensions.receive($0, reply: { _ in })
        }
        precondition(host.available && viewer.available)
        func wait(_ predicate: () -> Bool) async throws {
            for _ in 0..<300 {
                if predicate() { return }
                try await Task.sleep(for: .milliseconds(10))
            }
            fatalError("PDF workflow did not reach expected state")
        }

        host.sendPDF(pdf)
        try await wait { viewer.offer != nil }
        precondition(try! files.contentsOfDirectory(atPath: receiver.path).isEmpty)
        viewer.cancel()
        precondition(!host.active && !viewer.active)
        host.sendPDF(pdf)
        try await wait { viewer.offer != nil }
        host.cancel()
        precondition(!host.active && !viewer.active)
        host.sendPDF(pdf)
        try await wait { viewer.offer != nil }
        let firstOffer = viewer.offer!.id
        host.sendPDF(pdf)
        precondition(viewer.offer?.id == firstOffer)
        viewer.accept()
        try await wait { viewer.readyName != nil && host.status?.contains("已传输") == true }
        precondition(fakePanel.presentations == 0)
        fakePanel.canPresent = false
        viewer.openPanel()
        precondition(viewer.readyName != nil && fakePanel.presentations == 0)
        fakePanel.canPresent = true
        viewer.openPanel()
        precondition(fakePanel.presentations == 1)
        fakePanel.completion?(.submitted)
        precondition(host.status?.contains("作业提交到打印队列") == true && !viewer.active)
        try await wait { (try? files.contentsOfDirectory(atPath: receiver.path).isEmpty) == true }

        host.sendPDF(pdf)
        try await wait { viewer.offer != nil }
        viewer.accept()
        try await wait { viewer.readyName != nil }
        viewer.openPanel()
        permission = false
        host.accessChanged()
        viewer.accessChanged()
        precondition(!host.active && !viewer.active && fakePanel.completion == nil)
        try await wait { (try? files.contentsOfDirectory(atPath: receiver.path).isEmpty) == true }

        permission = true
        let corrupt = sender.appendingPathComponent("corrupt.pdf")
        try Data("bad file".utf8).write(to: corrupt)
        host.sendPDF(corrupt)
        try await wait { viewer.offer != nil }
        viewer.accept()
        try await wait { !host.active && !viewer.active }
        precondition(viewer.status?.contains("无法打开") == true && fakePanel.presentations == 2)
        try await wait { (try? files.contentsOfDirectory(atPath: receiver.path).isEmpty) == true }

        tamperFileName = true
        host.sendPDF(pdf)
        try await wait { viewer.offer != nil }
        viewer.accept()
        try await wait { !host.active && !viewer.active }
        precondition(fakePanel.presentations == 2)
        precondition(!files.fileExists(atPath: root.appendingPathComponent("escape.pdf").path))
        try await wait { (try? files.contentsOfDirectory(atPath: receiver.path).isEmpty) == true }

        tamperFileName = false
        host.sendPDF(pdf)
        try await wait { viewer.offer != nil }
        viewer.accept()
        try await wait { viewer.readyName != nil }
        viewer.openPanel()
        viewerExtensions.end()
        hostExtensions.end()
        precondition(!host.active && !viewer.active && fakePanel.completion == nil)
        try await wait { (try? files.contentsOfDirectory(atPath: receiver.path).isEmpty) == true }
        precondition(files.fileExists(atPath: pdf.path))
        print("PDF offer, rejection, single-job admission, transfer, explicit print, revocation, failure recovery and cleanup passed")
    }
}
