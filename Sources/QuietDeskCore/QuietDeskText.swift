import Foundation

/// Presentation strings shared by the Apple apps. Peer messages and diagnostics retain their original values.
public enum QuietDeskText {
    private static var bundle: Bundle {
        #if SWIFT_PACKAGE
        #if os(macOS)
        if let url = Bundle.main.url(forResource: "QuietDesk_QuietDeskCore", withExtension: "bundle"),
           let resources = Bundle(url: url) {
            return resources
        }
        #endif
        return .module
        #else
        return .main
        #endif
    }

    public static func text(_ key: String) -> String {
        bundle.localizedString(forKey: key, value: key, table: nil)
    }

    public static func format(_ key: String, _ arguments: CVarArg...) -> String {
        String(format: text(key), locale: .current, arguments: arguments)
    }

    public static func secondsUntilRetry(_ seconds: Int, attempt: Int) -> String {
        let duration = count(seconds, key: "%lld 秒")
        return format("%@后第 %lld 次重连", duration, Int64(attempt))
    }

    public static func count(_ count: Int, key: String) -> String {
        format(key, Int64(count))
    }
}
