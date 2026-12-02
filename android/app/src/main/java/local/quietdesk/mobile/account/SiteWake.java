package local.quietdesk.mobile.account;

import static local.quietdesk.mobile.account.AccountActivity.data;
import static local.quietdesk.mobile.account.AccountActivity.object;

import android.app.Activity;
import android.app.AlertDialog;
import android.os.Handler;
import android.os.Looper;
import android.widget.EditText;
import java.util.ArrayList;
import java.util.List;
import java.util.UUID;
import local.quietdesk.mobile.MobileUi;
import org.json.JSONArray;
import org.json.JSONObject;

public final class SiteWake {
    private final Activity activity;
    private final AccountManager account;
    private final Handler main = new Handler(Looper.getMainLooper());
    private boolean active;
    private int generation;
    private String owner = "";
    private AlertDialog dialog;

    public SiteWake(Activity activity) {
        this.activity = activity;
        account = AccountManager.get(activity);
    }

    public void resume(JSONObject state) {
        active = true;
        reconcile(state);
    }

    public void reconcile(JSONObject state) {
        String next = membership(state);
        if (!next.equals(owner)) {
            owner = next;
            reset();
        }
    }

    public void stop() {
        active = false;
        reset();
    }

    private void reset() {
        generation++;
        if (dialog != null) dialog.dismiss();
        dialog = null;
        main.removeCallbacksAndMessages(null);
    }

    private static String membership(JSONObject state) {
        JSONObject server = object(state, "server");
        if (!"loggedIn".equals(state.optString("phase")) || !object(server, "features").optBoolean("wakeRelay")) return "";
        return server.optString("url") + "|" + object(state, "account").optString("id") + "|"
                + object(state, "device").optString("uuid") + "|" + state.optLong("directoryEpoch");
    }

    public boolean available(JSONObject peer) {
        return active && !owner.isEmpty() && !object(peer, "managedMachine").optString("id").isEmpty();
    }

    public void open(MobileUi ui, JSONObject peer) {
        if (!available(peer)) return;
        reset();
        String machine = object(peer, "managedMachine").optString("id");
        String name = peer.optString("name");
        show(ui, machine, name, "inspect");
    }

    private void call(String action, String machine, JSONObject parameters, AccountManager.Completion done) {
        JSONObject state = account.state();
        if (!active || owner.isEmpty() || !owner.equals(membership(state))) return;
        int captured = generation;
        try {
            parameters.put("action", action).put("machine", machine).put("epoch", state.optLong("directoryEpoch"));
        } catch (org.json.JSONException error) {
            throw new IllegalArgumentException(error);
        }
        account.call("directory.wake", parameters, (result, error) -> {
            if (active && generation == captured && owner.equals(membership(account.state()))) done.finished(result, error);
        });
    }

    private void show(MobileUi ui, String machine, String name, String action) {
        call(action, machine, new JSONObject(), (reply, error) -> {
            JSONObject state = reply == null ? new JSONObject() : object(reply, "job");
            String status = !error.isEmpty() ? error : reply == null ? "" : reply.optString("status");
            boolean waiting = outstanding(state);
            if (status.isEmpty()) status = "通过已授权的同站点代理请求唤醒。";
            dialog = ui.alert().setTitle(name + " · 站点唤醒")
                    .setMessage(status + "\n\n此 Android 客户端可发起请求。站点代发需要另一个已配置的代理。")
                    .setPositiveButton(waiting ? "取消等待" : "请求唤醒", (d, w) -> show(ui, machine, name, waiting ? "cancel" : "create"))
                    .setNeutralButton("站点设置", (d, w) -> settings(ui, machine, name))
                    .setNegativeButton("关闭", null).show();
            AlertDialog current = dialog;
            Runnable refresh = new Runnable() {
                @Override public void run() {
                    if (!current.isShowing()) return;
                    call("inspect", machine, new JSONObject(), (next, failure) -> {
                        if (!current.isShowing()) return;
                        if (!failure.isEmpty()) current.setMessage(failure);
                        else if (next != null && next.has("status")) current.setMessage(next.optString("status"));
                        if (next != null && !outstanding(object(next, "job"))) {
                            var button = current.getButton(AlertDialog.BUTTON_POSITIVE);
                            button.setText("请求唤醒");
                            button.setOnClickListener(v -> { current.dismiss(); show(ui, machine, name, "create"); });
                        } else {
                            main.postDelayed(this, 2500);
                        }
                    });
                }
            };
            if (waiting) main.postDelayed(refresh, 2500);
        });
    }

    private static boolean outstanding(JSONObject job) {
        return List.of("pending", "claimed", "sent").contains(job.optString("state"));
    }

    private void settings(MobileUi ui, String machine, String name) {
        call("list", "", new JSONObject(), (reply, error) -> {
            if (reply == null) {
                dialog = ui.alert().setTitle("站点设置").setMessage(error).setPositiveButton("关闭", null).show();
                return;
            }
            JSONArray members = reply.optJSONArray("members");
            String site = "", mac = "", proxy = "";
            if (members != null) for (int i = 0; i < members.length(); i++) {
                JSONObject member = members.optJSONObject(i);
                if (member != null && machine.equals(member.optString("machine"))) {
                    site = member.optString("site");
                    mac = member.optString("mac");
                    proxy = member.optString("proxy");
                    break;
                }
            }
            final String assigned = site;
            final String address = mac;
            final String configuredProxy = proxy;
            List<String> options = new ArrayList<>(List.of("加入已有站点", "建立新站点", "移出站点"));
            if (!assigned.isEmpty()) options.add("授权同站点代理与登记网卡");
            if (!address.isEmpty()) options.add("撤销唤醒授权");
            dialog = ui.alert().setTitle("站点设置").setItems(options.toArray(new String[0]), (d, item) -> {
                switch (item) {
                    case 0 -> input(ui, "站点 UUID", assigned, value -> adjust(ui, machine, name, "site", data("site", value)));
                    case 1 -> adjust(ui, machine, name, "site", data("site", UUID.randomUUID().toString()));
                    case 2 -> adjust(ui, machine, name, "site", new JSONObject());
                    case 3 -> input(ui, "已配置代发的同站点机器 UUID", configuredProxy, relay ->
                            input(ui, "目标网卡 MAC 地址", address, value ->
                                    adjust(ui, machine, name, "register", data("site", assigned, "proxy", relay, "mac", value))));
                    case 4 -> adjust(ui, machine, name, "unregister", new JSONObject());
                    default -> { }
                }
            }).setNegativeButton("关闭", null).show();
        });
    }

    private void input(MobileUi ui, String title, String initial, java.util.function.Consumer<String> accept) {
        EditText field = new EditText(activity);
        field.setSingleLine();
        field.setText(initial);
        dialog = ui.alert().setTitle(title).setView(field).setPositiveButton("保存", (d, w) -> accept.accept(field.getText().toString().trim()))
                .setNegativeButton("取消", null).show();
    }

    private void adjust(MobileUi ui, String machine, String name, String action, JSONObject data) {
        call(action, machine, data, (reply, error) -> {
            String result = reply == null ? error : reply.optString("status");
            if (result.isEmpty()) result = "站点设置已保存";
            dialog = ui.alert().setTitle(name + " · 站点设置").setMessage(result).setPositiveButton("关闭", null).show();
        });
    }
}
