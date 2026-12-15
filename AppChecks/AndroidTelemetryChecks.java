package local.quietdesk.mobile.account;

public final class AndroidTelemetryChecks {
    private static final String REVISION = "a".repeat(32);

    private static TelemetryPreference choice(String server, String owner, String device, long epoch,
                                              String revision, boolean supported) {
        return TelemetryPreference.checked("loggedIn", server, owner, device, epoch, revision, supported);
    }

    public static void main(String[] args) {
        var off = choice("server", "owner", "device", 5, "", true);
        var on = choice("server", "owner", "device", 5, REVISION, true);
        if (off.enabled() || !on.enabled() || !off.canChange(off, false) || off.canChange(off, true)
                || !on.canChange(on, true) || off.canChange(null, false) || off.canChange(on, false)) {
            throw new AssertionError("only grant from a local review, always allow revocation");
        }
        if (off.canChange(choice("other", "owner", "device", 5, "", true), false)
                || off.canChange(choice("server", "other", "device", 5, "", true), false)
                || off.canChange(choice("server", "owner", "other", 5, "", true), false)
                || off.canChange(choice("server", "owner", "device", 6, "", true), false)) {
            throw new AssertionError("stale approval");
        }
        if (choice("server", "owner", "device", 5, "", false) != null
                || choice("server", "owner", "device", 5, "invalid", true) != null
                || !on.equals(choice("server", "owner", "device", 5, REVISION, false))
                || TelemetryPreference.checked("loggedOut", "server", "owner", "device", 5, REVISION, true) != null
                || !on.acknowledged("") || on.acknowledged(REVISION) || !off.acknowledged(REVISION)
                || off.acknowledged("") || off.acknowledged("unexpected")) {
            throw new AssertionError("consent scope or receipt");
        }
        System.out.println("PASS Android telemetry scope, local confirmation, withdrawal and receipt checks");
    }
}
