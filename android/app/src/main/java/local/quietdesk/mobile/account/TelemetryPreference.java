package local.quietdesk.mobile.account;

import org.json.JSONObject;
import static local.quietdesk.mobile.account.AccountActivity.data;
import static local.quietdesk.mobile.account.AccountActivity.object;

/** A consent prompt is valid only for the login and local preference that opened it. */
record TelemetryPreference(String server, String owner, String device, long epoch, String revision) {
    static TelemetryPreference from(JSONObject snapshot) {
        JSONObject server = object(snapshot, "server");
        return checked(snapshot.optString("phase"), server.optString("url"),
                object(snapshot, "account").optString("id"), object(snapshot, "device").optString("uuid"),
                snapshot.optLong("directoryEpoch", -1), snapshot.optString("telemetryRevision"),
                Boolean.TRUE.equals(object(server, "features").opt("clientIncidents")));
    }

    static TelemetryPreference checked(String phase, String server, String owner, String device, long epoch,
                                       String revision, boolean supported) {
        if (!"loggedIn".equals(phase) || server.isEmpty() || owner.isEmpty() || device.isEmpty() || epoch < 0
                || (revision.isEmpty() ? !supported : !revision.matches("[0-9a-f]{32}"))) return null;
        return new TelemetryPreference(server, owner, device, epoch, revision);
    }

    boolean enabled() { return !revision.isEmpty(); }

    boolean canChange(TelemetryPreference current, boolean remoteControl) {
        return equals(current) && (enabled() || !remoteControl);
    }

    JSONObject change() {
        return data("server", server, "accountID", owner, "deviceUUID", device, "revision", revision, "enabled", !enabled());
    }

    boolean acknowledged(String value) {
        return enabled() ? value.isEmpty() : value.matches("[0-9a-f]{32}");
    }
}
