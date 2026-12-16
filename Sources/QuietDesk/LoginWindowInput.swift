import CoreGraphics
import IOKit
import IOKit.hidsystem

/// Keyboard and pointer delivery for the login window. Events posted with `CGEvent.post` by a
/// root launch agent never reach the login window, and creating an HID-state event source there
/// blocks forever. The HID system connection delivers them and is still gated by the same
/// accessibility grant.
enum LoginWindowInput {
    private static let connection: io_connect_t = {
        let service = IOServiceGetMatchingService(kIOMainPortDefault, IOServiceMatching(kIOHIDSystemClass))
        guard service != 0 else { return 0 }
        defer { IOObjectRelease(service) }
        var connection: io_connect_t = 0
        guard IOServiceOpen(service, mach_task_self_, UInt32(kIOHIDParamConnectType), &connection) == KERN_SUCCESS else { return 0 }
        return connection
    }()

    static func post(_ event: CGEvent) {
        guard connection != 0 else { return }
        var data = NXEventData()
        var options: UInt32 = 0
        let flags = UInt32(truncatingIfNeeded: event.flags.rawValue)
        switch event.type {
        case .keyDown, .keyUp:
            data.key.keyCode = UInt16(truncatingIfNeeded: event.getIntegerValueField(.keyboardEventKeycode))
            data.key.repeat = Int16(event.getIntegerValueField(.keyboardEventAutorepeat) == 0 ? 0 : 1)
            options = UInt32(kIOHIDSetGlobalEventFlags)
        case .flagsChanged:
            data.key.keyCode = UInt16(truncatingIfNeeded: event.getIntegerValueField(.keyboardEventKeycode))
            options = UInt32(kIOHIDSetGlobalEventFlags)
        case .leftMouseDown, .leftMouseUp, .rightMouseDown, .rightMouseUp, .otherMouseDown, .otherMouseUp:
            let down = [.leftMouseDown, .rightMouseDown, .otherMouseDown].contains(event.type)
            data.mouse.click = Int32(truncatingIfNeeded: event.getIntegerValueField(.mouseEventClickState))
            data.mouse.buttonNumber = UInt8(truncatingIfNeeded: event.getIntegerValueField(.mouseEventButtonNumber))
            data.mouse.pressure = down ? 255 : 0
            options = UInt32(kIOHIDSetCursorPosition)
        case .mouseMoved, .leftMouseDragged, .rightMouseDragged, .otherMouseDragged:
            data.mouseMove.dx = Int32(truncatingIfNeeded: event.getIntegerValueField(.mouseEventDeltaX))
            data.mouseMove.dy = Int32(truncatingIfNeeded: event.getIntegerValueField(.mouseEventDeltaY))
            options = UInt32(kIOHIDSetCursorPosition)
        case .scrollWheel:
            data.scrollWheel.deltaAxis1 = Int16(truncatingIfNeeded: event.getIntegerValueField(.scrollWheelEventDeltaAxis1))
            data.scrollWheel.deltaAxis2 = Int16(truncatingIfNeeded: event.getIntegerValueField(.scrollWheelEventDeltaAxis2))
            data.scrollWheel.pointDeltaAxis1 = Int32(truncatingIfNeeded: event.getIntegerValueField(.scrollWheelEventPointDeltaAxis1))
            data.scrollWheel.pointDeltaAxis2 = Int32(truncatingIfNeeded: event.getIntegerValueField(.scrollWheelEventPointDeltaAxis2))
        default:
            return
        }
        let location = event.location
        let point = IOGPoint(x: Int16(clamping: Int(location.x.rounded())), y: Int16(clamping: Int(location.y.rounded())))
        _ = IOHIDPostEvent(connection, event.type.rawValue, point, &data, UInt32(kNXEventDataVersion), flags, options)
    }
}
