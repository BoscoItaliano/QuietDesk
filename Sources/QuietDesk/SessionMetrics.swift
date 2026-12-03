import Observation

/// Live display values for one DeskModel. Reading a metric tracks just that value in SwiftUI.
@MainActor
@Observable
final class SessionMetrics {
    var traffic = "0.00 Mbps"
    /// What the current viewer connection has sent and received on all of its channels, for the full-screen status;
    /// empty until the host's hello, and an automatic reconnect starts a new count like `connectedSince`.
    var sessionTraffic = ""
    var frameRate = "0 fps"
    var latency = "— ms"
}
