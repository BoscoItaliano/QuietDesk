package local.quietdesk.mobile.account;

import static local.quietdesk.mobile.account.AccountActivity.data;
import static local.quietdesk.mobile.account.AccountActivity.object;

import android.os.Handler;
import android.os.Looper;
import android.os.SystemClock;
import java.util.UUID;
import org.json.JSONObject;

/** Read-only check of the signed Windows service. Never starts or authorizes a desktop. */
final class WindowsBootCheck {
    enum Status { IDLE, WAITING, RESPONDED, FAILED }

    record Target(DeviceRoute route, String machine, long version) {
        static Target current(DeviceRoute route, JSONObject state, long now) {
            JSONObject peer = route.resolve(state);
            JSONObject features = object(object(state, "server"), "features");
            if (peer == null || route.epoch() < 0 || route.uuid().equalsIgnoreCase(route.local())
                    || !Boolean.TRUE.equals(features.opt("windowsBootCheck")) || expires(peer, now) == 0) return null;
            JSONObject agent = object(peer, "managedMachine");
            long version = number(agent.opt("version"));
            return version > 0 ? new Target(route, agent.optString("id"), version) : null;
        }

        Status read(JSONObject reply, String nonce, long now) {
            if (reply == null || !"bound".equals(reply.opt("state"))) return Status.FAILED;
            JSONObject receipt = object(reply, "bootCheck");
            return check(nonce, now, reply.optString("deviceUUID"), reply.optString("id"), number(reply.opt("version")),
                    reply.optString("onlineRole"), number(reply.opt("lastSeen")), number(reply.opt("onlineUntil")),
                    receipt.optString("id"), number(receipt.opt("expiresAt")),
                    receipt.has("respondedAt") ? number(receipt.opt("respondedAt")) : null);
        }

        Status check(String nonce, long now, String device, String id, long revision, String role, long seen, long until,
                     String request, long end, Long response) {
            if (!route.uuid().equals(device) || !machine.equals(id) || revision != version || !nonce.equals(request)
                    || !live(role, seen, until, now) || end <= now || end - now > 50) return Status.FAILED;
            if (response == null) return Status.WAITING;
            return response > 0 && response <= seen && end - response <= 45 ? Status.RESPONDED : Status.FAILED;
        }
    }

    static long number(Object value) {
        return value instanceof Long n ? n : value instanceof Integer n ? n.longValue() : -1L;
    }

    static boolean live(String role, long seen, long until, long now) {
        return "agent".equals(role) && seen > 0 && seen <= now && now < until && until - seen <= 90;
    }

    static long expires(JSONObject peer, long now) {
        if (!"windows".equalsIgnoreCase(peer.optString("platform")) || peer.optBoolean("self")) return 0;
        JSONObject agent = object(peer, "managedMachine");
        String id = agent.optString("id");
        if (id.equals("00000000-0000-0000-0000-000000000000")) return 0;
        try {
            if (!UUID.fromString(id).toString().equals(id)) return 0;
        } catch (IllegalArgumentException invalid) { return 0; }
        long until = number(agent.opt("onlineUntil"));
        return live(agent.optString("onlineRole"), number(agent.opt("lastSeen")), until, now) ? until : 0;
    }

    private final DeviceRoute route;
    private final AccountManager account;
    private final Runnable render;
    private final Handler main = new Handler(Looper.getMainLooper());
    private Target target;
    private String pending;
    private Status status = Status.IDLE;
    private long deadline;

    WindowsBootCheck(DeviceRoute route, AccountManager account, Runnable render) {
        this.route = route;
        this.account = account;
        this.render = render;
    }

    Status reconcile() {
        Target current = Target.current(route, account.state(), System.currentTimeMillis() / 1000);
        if (target != null && !target.equals(current)) stop();
        return current != null ? status : null;
    }

    void toggle() {
        if (pending != null) {
            stop();
        } else {
            target = Target.current(route, account.state(), System.currentTimeMillis() / 1000);
            if (target != null) {
                String nonce = UUID.randomUUID().toString();
                pending = nonce;
                status = Status.WAITING;
                deadline = SystemClock.elapsedRealtime() + 45_000;
                main.postDelayed(() -> finish(nonce, Status.FAILED), 45_000);
                poll(nonce, true);
            }
        }
        render.run();
    }

    private void poll(String nonce, boolean start) {
        if (!nonce.equals(pending) || reconcile() != Status.WAITING) return;
        if (SystemClock.elapsedRealtime() >= deadline) { finish(nonce, Status.FAILED); return; }
        JSONObject params = data("action", start ? "checkBoot" : "readBootCheck", "id", target.machine(),
                "version", target.version(), "deviceUUID", route.uuid(), "checkID", nonce);
        account.call("account.machines.manage", params, (reply, error) -> {
            if (!nonce.equals(pending) || reconcile() != Status.WAITING) return;
            Status result = error.isEmpty() && SystemClock.elapsedRealtime() < deadline
                    ? target.read(reply, nonce, System.currentTimeMillis() / 1000) : Status.FAILED;
            if (result == Status.WAITING) main.postDelayed(() -> poll(nonce, false), 3000);
            else finish(nonce, result);
        });
    }

    private void finish(String nonce, Status result) {
        if (!nonce.equals(pending)) return;
        main.removeCallbacksAndMessages(null);
        pending = null;
        status = result;
        render.run();
    }

    void stop() {
        main.removeCallbacksAndMessages(null);
        pending = null;
        target = null;
        status = Status.IDLE;
    }
}
