import Foundation

@main
enum MobileStageInputChecks {
    static func main() {
        func gate(focused: Bool = true, blocked: Bool = false, controllable: Bool = true,
                  mouse: Bool = true, editing: Bool = false, game: Bool = false) -> MobileStageInputGate {
            MobileStageInputGate(focused: focused, blocked: blocked, controllable: controllable,
                                 mouseMode: mouse, editing: editing, gameKeysActive: game)
        }

        let functions = MobileKeyMap.functionRows.flatMap { $0 }
        precondition(MobileKeyMap.functionRows.map(\.count) == [9, 9, 9])
        precondition(Set(functions.map(\.id)).count == functions.count)
        precondition(MobileKeyMap.primaryQuickKeys.allSatisfy { key in
            functions.contains { $0.id == key.id && $0.keyCode == key.keyCode && $0.extraFlags == key.extraFlags }
        })
        precondition(functions.contains { $0.id == "grave" && $0.keyCode == 0x32 })
        precondition(functions.contains { $0.id == "del" && $0.keyCode == 0x75 })

        precondition(MobileWheelPosition(CGSize(width: 4, height: -3)).delta == .zero)
        let farLeft = MobileWheelPosition(CGSize(width: -100, height: 8))
        precondition(farLeft.offset == CGSize(width: -38, height: 0) && farLeft.delta == CGSize(width: 60, height: 0))
        precondition(MobileWheelPosition(CGSize(width: 100, height: 0)).delta == CGSize(width: -60, height: 0))
        precondition(MobileWheelPosition(CGSize(width: -4, height: -24)).delta == CGSize(width: 0, height: 36))
        precondition(MobileWheelPosition(CGSize(width: 12, height: 24)).delta == CGSize(width: 0, height: -36))
        for size in [CGSize(width: 375, height: 750), CGSize(width: 730, height: 320)] {
            for x in [-30.0, 100, size.width + 32] {
                for y in [-30.0, 110, size.height + 80] {
                    let tip = MobileMouseGeometry.bounded(CGPoint(x: x, y: y), in: size)
                    let frame = CGRect(origin: MobileMouseGeometry.corner(for: tip, in: size),
                                       size: MobileMouseGeometry.shell)
                    precondition(CGRect(origin: .zero, size: size).contains(frame) && !frame.contains(tip))
                    precondition(frame.minY >= 32 && frame.maxX <= size.width - 8)
                }
            }
        }
        var mouse = MobileHardwareMouseState()
        precondition(!mouse.acceptsInput(gate(), locked: false))
        mouse.hovering = true
        precondition(mouse.acceptsInput(gate(), locked: false))
        precondition(!mouse.acceptsInput(gate(), locked: true))
        mouse.hovering = false
        mouse.lockRequested = true
        precondition(!mouse.acceptsInput(gate(), locked: false))
        precondition(mouse.acceptsInput(gate(), locked: true))
        mouse.hovering = true
        for blocked in [gate(blocked: true), gate(focused: false)] {
            precondition(!blocked.surfaceAvailable && !blocked.gesturesEnabled && !blocked.forwardsKeyboard)
            precondition(!mouse.acceptsInput(blocked, locked: false) && !mouse.acceptsInput(blocked, locked: true))
        }
        for blocked in [gate(controllable: false), gate(mouse: false), gate(editing: true)] {
            precondition(!mouse.acceptsInput(blocked, locked: false) && !mouse.acceptsInput(blocked, locked: true))
        }
        precondition(gate(controllable: false).gesturesEnabled)
        precondition(gate().forwardsKeyboard && !gate(editing: true).forwardsKeyboard && !gate(game: true).forwardsKeyboard)
        for button in 0...2 {
            precondition(mouse.button(button, pressed: true))
            precondition(!mouse.button(button, pressed: true))
        }
        precondition(mouse.pressedButtons.contains(0))
        mouse.reset()
        precondition(!mouse.lockRequested && !mouse.hovering && mouse.pressedButtons.isEmpty)
        for button in 0...2 {
            precondition(!mouse.button(button, pressed: false))
            precondition(mouse.button(button, pressed: true) && mouse.button(button, pressed: false))
        }
        print("PASS: synthetic iPad stage focus, modal blocking, capture confirmation and mouse release")
    }
}
