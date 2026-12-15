package local.quietdesk.mobile.account;

import static local.quietdesk.mobile.account.WindowsBootCheck.Status.*;

public final class AndroidWindowsBootChecks {
    public static void main(String[] args) {
        var route = new DeviceRoute("service", "owner", "local", 6, "remote", 123456789);
        var target = new WindowsBootCheck.Target(route, "machine", 7);
        var changed = new DeviceRoute("service", "owner", "local", 7, "remote", 123456789);
        if (target.equals(new WindowsBootCheck.Target(changed, "machine", 7))
                || target.equals(new WindowsBootCheck.Target(route, "machine", 8))
                || target.equals(new WindowsBootCheck.Target(route, "rebound", 7))) {
            throw new AssertionError("stale binding");
        }
        if (!WindowsBootCheck.live("agent", 100, 190, 189)
                || WindowsBootCheck.live("host", 100, 190, 115)
                || WindowsBootCheck.live("agent", 100, 190, 190)
                || WindowsBootCheck.live("agent", 100, 191, 115)
                || WindowsBootCheck.live("agent", 120, 190, 115)
                || WindowsBootCheck.live("agent", -1, Long.MAX_VALUE, 115)) {
            throw new AssertionError("service lease");
        }
        if (WindowsBootCheck.number(5) != 5 || WindowsBootCheck.number(6L) != 6
                || WindowsBootCheck.number(7d) != -1 || WindowsBootCheck.number("8") != -1) {
            throw new AssertionError("expected a strict integer");
        }
        if (target.check("q", 116, "remote", "machine", 7, "agent", 115, 190, "q", 150, null) != WAITING
                || target.check("q", 116, "remote", "machine", 7, "agent", 115, 190, "q", 150, 115L) != RESPONDED) {
            throw new AssertionError("valid service acknowledgement");
        }
        for (var value : new WindowsBootCheck.Status[] {
            target.check("q", 116, "other", "machine", 7, "agent", 115, 190, "q", 150, 115L),
            target.check("q", 116, "remote", "other", 7, "agent", 115, 190, "q", 150, 115L),
            target.check("q", 116, "remote", "machine", 6, "agent", 115, 190, "q", 150, 115L),
            target.check("q", 116, "remote", "machine", 7, "host", 115, 190, "q", 150, 115L),
            target.check("q", 116, "remote", "machine", 7, "agent", 115, 190, "old", 150, 115L),
            target.check("q", 116, "remote", "machine", 7, "agent", 115, 190, "q", 116, 115L),
            target.check("q", 116, "remote", "machine", 7, "agent", 115, 190, "q", Long.MAX_VALUE, null),
            target.check("q", 116, "remote", "machine", 7, "agent", 115, 190, "q", 150, 120L),
            target.check("q", 116, "remote", "machine", 7, "agent", 115, 190, "q", 150, 100L)
        }) {
            if (value != FAILED) throw new AssertionError("mismatched acknowledgement");
        }
        System.out.println("PASS Android Windows boot service check, nonce, lease, version and owner scope");
    }
}
