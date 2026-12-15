import Foundation
import QuietDeskCore

func runRemoteApplicationChecks() {
    typealias Request = RemoteApplicationRequest
    typealias Response = RemoteApplicationResponse
    let key = String(repeating: "a", count: 32)
    let window = RemoteApplication.Window(title: "项目文件")
    let app = RemoteApplication(name: "示例", key: key, windows: [window])
    let id = UUID()

    run("Remote application respects capability negotiation and leaves old input unchanged") {
        var old = SessionCapabilities.host(local: [.sessionPermissions])
        var viewer = SessionCapabilities.viewer(hostAdvertised: true, local: [.sessionPermissions, .remoteApplication])
        try viewer.receive(old.receive(viewer.initialOffer()!.payload)!.payload)
        try check(!viewer.negotiated.contains(.remoteApplication), "Old host negotiated app access")
        var input = RemoteInput(kind: .down)
        let original = try JSONEncoder().encode(input)
        try check(!String(decoding: original, as: UTF8.self).contains("applicationEpoch"), "Changed legacy payload")
        input.applicationEpoch = id
        try check(Wire.readJSON(RemoteInput.self, JSONEncoder().encode(input)).applicationEpoch == id, "Lost epoch")
    }

    run("Remote application round-trips catalog, scoped selection and desktop return") {
        for request in [Request(.list), Request(.dismiss, id: id), Request(.select, applicationID: app.id),
                        Request(.select, applicationID: app.id, windowID: window.id, activate: false),
                        Request(.select, applicationID: app.id, activate: true), Request(.desktop)] {
            let message = try request.message()
            try check(message.kind == .remoteApplication && Request.read(message.payload) == request, "Request mismatch")
            try rejects("Accepted request as host response") { _ = try Response.read(message.payload) }
        }
        let selection = RemoteApplicationSelection(name: app.name, windowTitle: window.title, focused: true)
        for response in [Response.catalog([app], id: id), .thumbnail(Data(count: 5500), windowID: window.id, id: id),
                         .state(selection, id: id), .state(selection, id: nil), .state(nil, id: id), .failure("请刷新", id: id)] {
            let message = try response.message()
            try check(message.kind == .remoteApplication && Response.read(message.payload) == response, "Response mismatch")
            try rejects("Accepted response as viewer request") { _ = try Request.read(message.payload) }
        }
    }

    run("Remote application rejects invalid references, ambiguous state and oversized content") {
        try rejects("Unexpected activation") { _ = try Request(.list, activate: true).message() }
        try rejects("Missing app") { _ = try Request(.select, windowID: window.id).message() }
        try rejects("Mixed modes") { _ = try Request(.desktop, applicationID: id).message() }
        try rejects("Unsolicited return") { _ = try Response.state(nil, id: nil).message() }
        try rejects("Repeated app") { _ = try Response.catalog([app, app], id: id).message() }
        let other = RemoteApplication(name: "Duplicate", key: key, windows: [window])
        try rejects("Repeated window") { _ = try Response.catalog([app, other], id: id).message() }
        try rejects("Control character") { _ = try Response.failure("bad\nname", id: id).message() }
        try rejects("Oversized label") { _ = try Response.failure(String(repeating: "字", count: 86), id: id).message() }
        try rejects("Oversized thumbnail") {
            _ = try Response.thumbnail(Data(count: Response.maximumThumbnailBytes + 1), windowID: id, id: id).message()
        }
        try rejects("Oversized envelope") { _ = try Response.read(Data(count: Response.maximumBytes + 1)) }
        let payload = Data("{\"operation\":\"state\",\"id\":\"\(id)\",\"applications\":[]}".utf8)
        try rejects("Mixed response") { _ = try Response.read(payload) }
    }
}
