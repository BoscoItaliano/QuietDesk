package local.quietdesk.mobile.account;

import android.app.Activity;
import android.app.AlertDialog;
import android.content.ClipData;
import android.content.ClipboardManager;
import android.content.Intent;
import android.net.Uri;
import android.view.View;
import android.widget.Button;
import android.widget.LinearLayout;
import android.widget.ScrollView;
import android.widget.Switch;
import android.widget.Toast;
import java.net.URI;
import java.text.DateFormat;
import java.util.Date;
import java.util.Locale;
import local.quietdesk.mobile.MobileUi;
import local.quietdesk.mobile.NetworkTunnelDialogs;
import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;

public final class AccountLinesDialog {
    private record Membership(String server, String account, String device) {}
    private record Login(Membership membership, String line, String controlUrl) {}

    private final Activity activity;
    private final AccountManager account;
    private final MobileUi ui;
    private final LinearLayout cards;
    private final AlertDialog dialog;
    private final AccountManager.Listener listener = this::render;
    private boolean busy;
    private Login pendingLogin;
    private String failure = "";

    public static void show(Activity activity) {
        AccountManager account = AccountManager.get(activity);
        if (!account.signedIn()) return;
        AccountLinesDialog screen = new AccountLinesDialog(activity, account);
        screen.dialog.setOnDismissListener(dismissed -> account.removeListener(screen.listener));
        screen.dialog.show();
        account.addListener(screen.listener);
    }

    AccountLinesDialog(Activity activity, AccountManager account) {
        this.activity = activity;
        this.account = account;
        ui = new MobileUi(activity);
        cards = ui.vertical();
        cards.setPadding(ui.dp(20), ui.dp(12), ui.dp(20), ui.dp(12));
        ScrollView scroll = new ScrollView(activity);
        scroll.addView(cards);
        dialog = ui.alert().setTitle("账号线路").setView(scroll).setNegativeButton("关闭", null).create();
    }

    void render(JSONObject snapshot, String bridgeError) {
        Membership membership = membership(snapshot);
        if (membership == null) {
            pendingLogin = null;
            dialog.dismiss();
            return;
        }
        JSONArray lines = snapshot.optJSONArray("lines");
        openPendingLogin(membership, lines);
        cards.removeAllViews();
        if (!bridgeError.isEmpty() || !failure.isEmpty()) {
            add(cards, ui.text(bridgeError.isEmpty() ? failure : bridgeError, 13, ui.danger, false), 0);
        }
        Button manage = ui.button("管理个人线路", false);
        manage.setEnabled(!busy);
        manage.setOnClickListener(v -> run("account.webLink", new JSONObject(), result -> {
            if (membership.equals(membership(account.state())) && result != null) openWeb(result.optString("url"));
        }));
        add(cards, manage, 4);

        if (lines == null || lines.length() == 0) {
            add(cards, ui.text("暂无账号线路", 14, ui.muted, false), 8);
            return;
        }
        JSONObject publicNetwork = snapshot.optJSONObject("publicNetwork");
        showPublicNetworkMode(publicNetwork, lines);
        JSONArray notices = snapshot.optJSONArray("notices");
        String manual = canonicalControl(NetworkTunnelDialogs.enabledManualHeadscaleControlUrl(activity));
        for (int i = 0; i < lines.length(); i++) {
            JSONObject line = lines.optJSONObject(i);
            if (line != null) showLine(membership, line, publicNetwork, notices, manual);
        }
    }

    private void showPublicNetworkMode(JSONObject policy, JSONArray lines) {
        if (policy == null || lines == null) return;
        java.util.List<JSONObject> nodes = new java.util.ArrayList<>();
        for (int i = 0; i < lines.length(); i++) {
            JSONObject line = lines.optJSONObject(i);
            if (line != null && "platform".equals(line.optString("kind")) && !line.optString("nodeID").isEmpty()) {
                nodes.add(line);
            }
        }
        if (nodes.isEmpty()) return;

        String mode = policy.optString("mode", "auto");
        String fixedNodeID = policy.optString("fixedNodeID");
        boolean allowOverride = policy.optBoolean("allowClientOverride", true);
        boolean overridden = policy.optBoolean("override", false);

        String fixedName = fixedNodeID;
        for (JSONObject node : nodes) {
            if (fixedNodeID.equals(node.optString("nodeID"))) {
                fixedName = node.optString("name", fixedNodeID);
                break;
            }
        }

        LinearLayout card = ui.vertical();
        card.setPadding(ui.dp(14), ui.dp(12), ui.dp(14), ui.dp(12));
        card.setBackground(ui.background(ui.surface, 14, ui.line));
        add(card, ui.text("公共网络节点模式", 16, ui.text, true), 0);
        String summary = "fixed".equals(mode) && !fixedNodeID.isEmpty()
                ? "当前：固定节点 · " + fixedName
                : "当前：自动（根据主控与被控双端延迟择优）";
        add(card, ui.text(summary, 13, ui.text, false), 4);
        if (!allowOverride) {
            add(card, ui.text("管理员已锁定当前公共网络模式，本机无法修改。", 12, ui.muted, false), 4);
        } else {
            LinearLayout buttons = ui.horizontal();
            Button autoButton = ui.button("自动择优", !"fixed".equals(mode));
            autoButton.setEnabled(!busy && "fixed".equals(mode));
            autoButton.setOnClickListener(v -> run("account.publicNetwork.set",
                    params("mode", "auto", "fixedNodeID", ""), result -> {}));
            LinearLayout.LayoutParams autoLp = new LinearLayout.LayoutParams(0, LinearLayout.LayoutParams.WRAP_CONTENT, 1f);
            buttons.addView(autoButton, autoLp);

            Button fixedButton = ui.button("fixed".equals(mode) ? "更换固定节点" : "固定节点", "fixed".equals(mode));
            fixedButton.setEnabled(!busy);
            fixedButton.setOnClickListener(v -> showFixedNodePicker(nodes, fixedNodeID));
            LinearLayout.LayoutParams fixedLp = new LinearLayout.LayoutParams(0, LinearLayout.LayoutParams.WRAP_CONTENT, 1f);
            fixedLp.leftMargin = ui.dp(8);
            buttons.addView(fixedButton, fixedLp);
            add(card, buttons, 8);

            if (overridden) {
                Button resetButton = ui.button("恢复服务默认", false);
                resetButton.setEnabled(!busy);
                resetButton.setOnClickListener(v -> run("account.publicNetwork.set",
                        params("mode", "", "fixedNodeID", ""), result -> {}));
                add(card, resetButton, 6);
            }
        }
        add(cards, card, 9);
    }

    private void showFixedNodePicker(java.util.List<JSONObject> nodes, String currentFixedID) {
        String[] labels = new String[nodes.size()];
        int checked = -1;
        for (int i = 0; i < nodes.size(); i++) {
            JSONObject node = nodes.get(i);
            String nodeID = node.optString("nodeID");
            StringBuilder label = new StringBuilder(node.optString("name", nodeID));
            int latency = node.optInt("latencyMs", 0);
            if (latency > 0) {
                label.append(" · ").append(latency).append(" ms");
            } else if ("unavailable".equals(node.optString("state"))) {
                label.append(" · 不可用");
            }
            labels[i] = label.toString();
            if (nodeID.equals(currentFixedID)) checked = i;
        }
        ui.alert()
                .setTitle("选择固定公共节点")
                .setSingleChoiceItems(labels, checked, (picker, which) -> {
                    picker.dismiss();
                    if (which >= 0 && which < nodes.size()) {
                        String chosenID = nodes.get(which).optString("nodeID");
                        if (!chosenID.isEmpty()) {
                            run("account.publicNetwork.set",
                                    params("mode", "fixed", "fixedNodeID", chosenID), result -> {});
                        }
                    }
                })
                .setNegativeButton("取消", null)
                .show();
    }

    private void showLine(Membership membership, JSONObject line, JSONObject publicNetwork, JSONArray notices, String manual) {
        String id = line.optString("id");
        if (id.isEmpty()) return;
        String state = line.optString("state");
        String kind = line.optString("kind");
        String nodeID = line.optString("nodeID");
        boolean enabled = line.optBoolean("enabled", true);
        String control = line.optString("controlURL");
        boolean isPinned = publicNetwork != null
                && "fixed".equals(publicNetwork.optString("mode"))
                && !nodeID.isEmpty()
                && nodeID.equals(publicNetwork.optString("fixedNodeID"));
        LinearLayout card = ui.vertical();
        card.setPadding(ui.dp(14), ui.dp(12), ui.dp(14), ui.dp(12));
        card.setBackground(ui.background(ui.surface, 14, ui.line));
        add(card, ui.text(line.optString("name", "账号线路"), 16, ui.text, true), 0);
        int stateColor = "running".equals(state) ? ui.success : "error".equals(state) ? ui.danger : ui.muted;
        String statusLine = kindLabel(kind) + " · " + stateLabel(state) + (isPinned ? " · 当前固定" : "");
        add(card, ui.text(statusLine, 13, stateColor, true), 4);
        String message = line.optString("message");
        if (!message.isEmpty()) add(card, ui.text(message, 13, ui.muted, false), 5);
        if (!manual.isEmpty() && !"tailscale".equals(kind) && manual.equals(canonicalControl(control))) {
            add(card, ui.text("手动 Headscale 与此线路使用同一控制服务器。两者独立运行，可停用手动节点。", 12, ui.muted, false), 5);
        }

        LinearLayout endpoint = ui.horizontal();
        String ip = line.optString("ip");
        int latency = line.optInt("latencyMs", 0);
        String endpointText = (ip.isEmpty() ? "组网地址未分配" : ip)
                + (latency > 0 ? " · 延迟 " + latency + " ms" : "")
                + " · 对端 " + line.optInt("peers");
        endpoint.addView(ui.text(endpointText, 13, ui.text, false),
                new LinearLayout.LayoutParams(0, LinearLayout.LayoutParams.WRAP_CONTENT, 1f));
        if (!ip.isEmpty()) {
            Button copy = ui.button("复制地址", false);
            copy.setOnClickListener(v -> {
                ClipboardManager clipboard = activity.getSystemService(ClipboardManager.class);
                if (clipboard != null) clipboard.setPrimaryClip(ClipData.newPlainText("组网地址", ip));
            });
            endpoint.addView(copy);
        }
        add(card, endpoint, 5);

        long expiresAt = line.optLong("credentialExpiresAt", 0);
        if (expiresAt > 0 && expiresAt <= Long.MAX_VALUE / 1000) {
            String date = DateFormat.getDateTimeInstance(DateFormat.MEDIUM, DateFormat.SHORT).format(new Date(expiresAt * 1000));
            add(card, ui.text("共享密钥到期 " + date, 12, ui.muted, false), 3);
        }
        addExpiryNotice(card, id, notices);

        LinearLayout actions = ui.horizontal();
        Switch toggle = new Switch(activity);
        toggle.setText("本机启用");
        toggle.setChecked(enabled);
        toggle.setEnabled(!busy);
        toggle.setOnCheckedChangeListener((button, checked) ->
                run("account.line.setEnabled", params("line", id, "enabled", checked), result -> {}));
        actions.addView(toggle, new LinearLayout.LayoutParams(0, LinearLayout.LayoutParams.WRAP_CONTENT, 1f));
        if (enabled && "interactive".equals(line.optString("enrollment")) && "needsLogin".equals(state)) {
            Button login = ui.button("网页登录", false);
            login.setEnabled(!busy && (pendingLogin == null || !id.equals(pendingLogin.line())));
            login.setOnClickListener(v -> run("account.line.login", params("line", id, null, null), result -> {
                pendingLogin = new Login(membership, id, control);
            }));
            actions.addView(login);
        }
        add(card, actions, 6);
        add(cards, card, 9);
    }

    private void addExpiryNotice(LinearLayout card, String line, JSONArray notices) {
        if (notices == null) return;
        for (int i = 0; i < notices.length(); i++) {
            JSONObject notice = notices.optJSONObject(i);
            if (notice == null || !"lineExpiring".equals(notice.optString("type")) ||
                    !line.equals(notice.optString("line"))) continue;
            LinearLayout reminder = ui.horizontal();
            reminder.addView(ui.text(notice.optString("text"), 13, ui.danger, true),
                    new LinearLayout.LayoutParams(0, LinearLayout.LayoutParams.WRAP_CONTENT, 1f));
            Button dismiss = ui.button("关闭提醒", false);
            dismiss.setEnabled(!busy);
            dismiss.setOnClickListener(v -> run("account.notices.dismiss", params("id", notice.optString("id"), null, null), result -> {}));
            reminder.addView(dismiss);
            add(card, reminder, 4);
        }
    }

    private void openPendingLogin(Membership membership, JSONArray lines) {
        Login login = pendingLogin;
        if (login == null) return;
        if (membership.equals(login.membership()) && lines != null) {
            for (int i = 0; i < lines.length(); i++) {
                JSONObject line = lines.optJSONObject(i);
                if (line == null || !login.line().equals(line.optString("id")) ||
                        !login.controlUrl().equals(line.optString("controlURL")) ||
                        !line.optBoolean("enabled", true) || !"interactive".equals(line.optString("enrollment"))) continue;
                String state = line.optString("state");
                if ("needsLogin".equals(state)) {
                    String url = line.optString("authURL");
                    if (!url.isEmpty()) {
                        pendingLogin = null;
                        openWeb(url);
                    }
                    return;
                }
                if ("starting".equals(state)) return;
                break;
            }
        }
        pendingLogin = null;
    }

    private void run(String operation, JSONObject params, java.util.function.Consumer<JSONObject> completed) {
        if (busy) return;
        busy = true;
        failure = "";
        render(account.state(), "");
        account.call(operation, params, (result, error) -> {
            if (!dialog.isShowing()) return;
            busy = false;
            failure = error;
            if (error.isEmpty()) completed.accept(result);
            render(account.state(), "");
        });
    }

    private void openWeb(String address) {
        Uri url = Uri.parse(address);
        String scheme = url.getScheme();
        if ((!"https".equals(scheme) && !"http".equals(scheme)) || url.getHost() == null || url.getUserInfo() != null) return;
        try {
            activity.startActivity(new Intent(Intent.ACTION_VIEW, url));
        } catch (RuntimeException unavailable) {
            Toast.makeText(activity, "无法打开系统浏览器", Toast.LENGTH_SHORT).show();
        }
    }

    private void add(LinearLayout parent, View view, int margin) {
        LinearLayout.LayoutParams lp = new LinearLayout.LayoutParams(LinearLayout.LayoutParams.MATCH_PARENT,
                LinearLayout.LayoutParams.WRAP_CONTENT);
        lp.topMargin = ui.dp(margin);
        parent.addView(view, lp);
    }

    private static JSONObject params(String key, String value, String flag, Object flagValue) {
        try {
            JSONObject params = new JSONObject().put(key, value);
            if (flag != null) params.put(flag, flagValue);
            return params;
        } catch (JSONException impossible) {
            throw new IllegalArgumentException(impossible);
        }
    }

    private static Membership membership(JSONObject snapshot) {
        if (!"loggedIn".equals(snapshot.optString("phase"))) return null;
        JSONObject profile = snapshot.optJSONObject("account");
        JSONObject server = snapshot.optJSONObject("server");
        JSONObject device = snapshot.optJSONObject("device");
        if (profile == null || server == null || device == null) return null;
        String id = profile.optString("id");
        String origin = server.optString("url");
        String uuid = device.optString("uuid");
        return id.isEmpty() || origin.isEmpty() || uuid.isEmpty() ? null : new Membership(origin, id, uuid);
    }

    private static String canonicalControl(String value) {
        try {
            URI url = new URI(value.trim());
            if (url.getHost() == null || url.getScheme() == null || url.getRawUserInfo() != null ||
                    url.getRawQuery() != null || url.getRawFragment() != null) return "";
            String scheme = url.getScheme().toLowerCase(Locale.ROOT);
            int port = url.getPort();
            if (("https".equals(scheme) && port == 443) || ("http".equals(scheme) && port == 80)) port = -1;
            return scheme + "://" + url.getHost().toLowerCase(Locale.ROOT) + (port < 0 ? "" : ":" + port) +
                    url.getRawPath().replaceFirst("/+$", "");
        } catch (Exception invalid) {
            return "";
        }
    }

    private static String kindLabel(String kind) {
        return switch (kind) {
            case "platform" -> "公共网络";
            case "headscale" -> "自建 Headscale";
            case "tailscale" -> "官方 Tailscale";
            default -> "账号线路";
        };
    }

    private static String stateLabel(String state) {
        return switch (state) {
            case "running" -> "运行中";
            case "needsLogin" -> "等待登录";
            case "needsApproval" -> "等待管理员批准";
            case "starting" -> "正在启动";
            case "disabled" -> "已停用";
            case "unavailable" -> "不可用";
            case "error" -> "线路错误";
            default -> "等待状态";
        };
    }
}
