import Foundation
import Security

@main
struct ManagedMacLifecycleChecks {
    private enum FixtureError: Error { case unsigned }

    @MainActor
    static func main() throws {
        var unsigned: SecStaticCode?
        let fixture = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        try Data("#!/bin/sh\n".utf8).write(to: fixture)
        defer { try? FileManager.default.removeItem(at: fixture) }
        precondition(SecStaticCodeCreateWithPath(fixture as CFURL, [], &unsigned) == errSecSuccess, "Fixture must open")
        precondition(SecStaticCodeCheckValidity(unsigned!, ManagedMacLifecycle.signatureChecks, nil) != errSecSuccess,
                     "Unsigned code must not pass the installation check")
        var registration = 0
        var removal = 0
        let install = { registration += 1 }
        let uninstall = { removal += 1 }
        do {
            try ManagedMacLifecycle.changeService(true, from: .notRegistered, register: {
                throw FixtureError.unsigned
            }, unregister: uninstall)
            preconditionFailure("Signing failure must be reported")
        } catch FixtureError.unsigned {}
        try ManagedMacLifecycle.changeService(true, from: .requiresApproval, register: install, unregister: uninstall)
        precondition(registration == 0, "Pending or revoked system consent must remain with System Settings")
        try ManagedMacLifecycle.changeService(true, from: .notRegistered, register: install, unregister: uninstall)
        try ManagedMacLifecycle.changeService(false, from: .requiresApproval, register: install, unregister: uninstall)
        try ManagedMacLifecycle.changeService(false, from: .notRegistered, register: install, unregister: uninstall)
        precondition(registration == 1 && removal == 1, "One explicit registration and one removal")

        var recovery = ManagedMacRecovery()
        recovery.suspend(resume: true)
        let otherUser = ManagedMacDesktop(session: .switchedOut, screenRecording: true, accessibility: true)
        precondition(!otherUser.permitsControl && !recovery.consume(ifReady: otherUser.permitsSharing))
        let locked = ManagedMacDesktop(session: .waitingForUnlock, screenRecording: true, accessibility: true)
        precondition(!locked.permitsControl && !recovery.consume(ifReady: locked.permitsSharing))
        let revoked = ManagedMacDesktop(session: .foreground, screenRecording: false, accessibility: true)
        precondition(!revoked.permitsControl && !recovery.consume(ifReady: revoked.permitsSharing))
        let viewing = ManagedMacDesktop(session: .foreground, screenRecording: true, accessibility: false)
        precondition(!viewing.permitsControl && recovery.consume(ifReady: viewing.permitsSharing))
        precondition(!recovery.consume(ifReady: true), "A resume request is consumed once")
        recovery.suspend(resume: true)
        recovery.cancel()
        precondition(!recovery.consume(ifReady: true), "Explicit cancellation survives permission recovery")
        print("Managed Mac simulated approval, removal, user switch, unlock, revocation, viewing and cancellation passed")
    }
}
