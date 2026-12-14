package local.quietdesk.mobile.session;

import android.os.Handler;
import android.os.Looper;

import java.util.Locale;
import java.util.UUID;
import java.util.function.Predicate;
import java.util.function.Supplier;
import local.quietdesk.mobile.core.NativeBridge;
import org.json.JSONException;
import org.json.JSONObject;

/** Owned by one foreground viewer. Only opaque SSH frames go to the desktop. */
final class MobileTerminal {
    private final Handler main = new Handler(Looper.getMainLooper());
    private final Supplier<String> grant;
    private final Predicate<String> transmit;
    private String desktop;
    private String id;
    private String reason = "";
    private int remaining;
    String title = "终端";
    String phase = "idle";
    String fingerprint = "";
    String screen = "";
    Runnable changed;

    MobileTerminal(Supplier<String> grant, Predicate<String> transmit) {
        this.grant = grant;
        this.transmit = transmit;
    }

    boolean running() { return id != null; }

    boolean allowed() {
        String current = grant.get();
        return current != null && !current.isEmpty() && (!running() || current.equals(desktop));
    }

    boolean open(String user) {
        if (running() || !allowed() || !user.matches("[a-zA-Z0-9_.][a-zA-Z0-9_.-]{0,63}")) return false;
        desktop = grant.get();
        id = UUID.randomUUID().toString();
        boolean opened = perform("open", user, null);
        if (opened) main.postDelayed(poll, 100);
        return opened;
    }

    void rename(String name) {
        String clean = name.trim();
        if (!running() || clean.isEmpty()) return;
        title = clean.substring(0, clean.offsetByCodePoints(0, Math.min(32, clean.codePointCount(0, clean.length()))));
        if (changed != null) changed.run();
    }

    void receive(JSONObject event) {
        if (running() && desktop.equals(event.optString("sessionID"))) perform("receive", null, event.optString("frame"));
    }

    void stop() { if (running()) perform("stop", null, null); }
    void verify() { if (phase.equals("verify")) perform("verify", fingerprint, null); }
    boolean authenticate(String password) {
        return phase.equals("password") && !password.isEmpty() && password.length() <= 1024 && perform("password", password, null);
    }
    boolean input(String line) { return phase.equals("active") && line.length() <= 2049 && perform("input", line, null); }

    private final Runnable poll = new Runnable() {
        @Override public void run() {
            if (!running()) return;
            perform("poll", null, null);
            if (running()) main.postDelayed(this, "requested".equals(phase) ? 250 : 32);
        }
    };

    private boolean perform(String op, String value, String frame) {
        if (!running()) return false;
        if (!op.equals("stop") && !allowed()) {
            stop();
            return false;
        }
        try {
            JSONObject request = new JSONObject().put("id", id).put("op", op).put("value", value).put("frame", frame);
            JSONObject reply = new JSONObject(NativeBridge.terminalCommand(request.toString()));
            if (reply.has("frame")) {
                String message = new JSONObject().put("op", "terminal").put("sessionId", desktop)
                        .put("frame", reply.getString("frame")).toString();
                if (!transmit.test(message)) {
                    if (!op.equals("stop")) stop();
                    else finish("disconnected");
                    return false;
                }
            }
            String next = reply.getString("phase");
            if ("ended".equals(next)) {
                finish(reply.optString("reason"));
                return false;
            }
            boolean refresh = !phase.equals(next) || remaining != reply.optInt("remaining") || reply.has("screen");
            phase = next;
            remaining = reply.optInt("remaining");
            fingerprint = reply.optString("fingerprint");
            if (reply.has("screen")) screen = reply.getString("screen");
            if (refresh && changed != null) changed.run();
            return reply.optBoolean("ok");
        } catch (JSONException invalid) {
            if (!op.equals("stop")) stop();
            else finish("failed");
            return false;
        }
    }

    private void finish(String why) {
        main.removeCallbacks(poll);
        id = desktop = null;
        reason = why;
        phase = "ended";
        title = "终端";
        screen = fingerprint = "";
        remaining = 0;
        if (changed != null) changed.run();
    }

    String status() {
        String state = switch (phase) {
            case "requested" -> "等待 Mac 上的用户批准";
            case "connecting", "connectingSSH" -> "正在连接 Mac 的 SSH 服务";
            case "verify" -> "请与主机用户核对 SSH 指纹";
            case "password" -> "输入远端系统账户密码";
            case "authenticating" -> "正在验证账户";
            case "active" -> "已连接";
            case "ended" -> switch (reason) {
                case "denied" -> "主机未批准本次请求";
                case "revoked" -> "主机已撤销权限";
                case "expired" -> "授权已到期，请重新申请";
                case "authentication" -> "认证失败，请检查账户及密码登录设置";
                case "unavailable", "disconnected" -> "当前桌面会话无法使用终端";
                case "closed" -> "终端已结束";
                default -> "连接失败，请检查 Mac 的远程登录设置";
            };
            default -> "暂无终端会话";
        };
        return remaining == 0 ? state : state + String.format(Locale.ROOT, "  ·  剩余 %d:%02d", remaining / 60, remaining % 60);
    }
}
