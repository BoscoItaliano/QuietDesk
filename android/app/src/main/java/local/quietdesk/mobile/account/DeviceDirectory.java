package local.quietdesk.mobile.account;

import static local.quietdesk.mobile.account.AccountActivity.data;
import static local.quietdesk.mobile.account.AccountActivity.object;

import android.app.Activity;
import android.os.Handler;
import android.os.Looper;
import android.widget.CheckBox;
import android.widget.EditText;
import android.widget.LinearLayout;
import java.util.ArrayList;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.UUID;
import local.quietdesk.mobile.MobileUi;
import org.json.JSONArray;
import org.json.JSONObject;

public final class DeviceDirectory {
    private final Activity activity;
    private final AccountManager account;
    private final Runnable changed;
    private final Handler main = new Handler(Looper.getMainLooper());
    private final Runnable pull = () -> request("sync");
    private JSONObject view = new JSONObject();
    private String membership = "";
    private int generation;
    private long epoch;
    private boolean active;
    private boolean busy;
    private boolean online;
    private boolean supported;
    private String issue = "";
    private boolean editing;

    public DeviceDirectory(Activity activity, Runnable changed) {
        this.activity = activity;
        this.account = AccountManager.get(activity);
        this.changed = changed;
    }

    public void stop() {
        active = false;
        generation++;
        busy = false;
        editing = false;
        view = new JSONObject();
        main.removeCallbacks(pull);
    }

    public void reconcile(JSONObject state) {
        active = true;
        JSONObject server = object(state, "server");
        boolean feature = object(server, "features").optBoolean("addressBook");
        String member = "loggedIn".equals(state.optString("phase")) && feature
                ? server.optString("url") + "|" + object(state, "account").optString("id") + "|" + object(state, "device").optString("uuid") : "";
        epoch = state.optLong("directoryEpoch");
        member = member.isEmpty() ? "" : member + "|" + epoch;
        boolean reachable = server.optBoolean("reachable");
        if (!member.equals(membership)) {
            generation++;
            view = new JSONObject();
            issue = "";
            busy = false;
            editing = false;
            supported = !member.isEmpty();
            membership = member;
            main.removeCallbacks(pull);
        }
        boolean reconnected = reachable && !online;
        online = reachable;
        if (supported && !busy && (!main.hasCallbacks(pull) || reconnected)) {
            main.removeCallbacks(pull);
            request(online ? "sync" : "read");
        }
    }

    private void request(String operation) {
        if (!active || !supported || busy) return;
        busy = true;
        int requested = generation;
        account.call("directory.book." + operation, data("epoch", epoch), (result, error) -> {
            if (!active || requested != generation) return;
            busy = false;
            if (result != null) view = result;
            issue = error.isEmpty() ? view.optString("issue") : error;
            changed.run();
            main.removeCallbacks(pull);
            if (online) main.postDelayed(pull, 15000);
        });
    }

    public boolean available() { return !token().isEmpty(); }
    public String issue() { return issue; }
    private String token() { return view.optString("token"); }
    private JSONObject entries() { return object(view, "entries"); }
    private JSONObject entry(String kind, String id) { return object(entries(), kind + ":" + id); }
    private JSONObject draft(String kind, String id) { return object(object(view, "drafts"), kind + ":" + id); }
    private JSONObject value(String kind, String id) {
        JSONObject entry = entry(kind, id);
        return entry.optBoolean("deleted") ? new JSONObject() : object(entry, "value");
    }

    public boolean pinned(String id) { return value("personal", id).optBoolean("pinned"); }
    public String title(String id, String fallback) {
        String alias = value("personal", id).optString("alias");
        return alias.isEmpty() ? fallback : alias;
    }

    public String details(String kind, String id) {
        List<String> parts = new ArrayList<>();
        JSONObject value = value(kind, id);
        String group = value("group", value.optString("groupID")).optString("name");
        if (kind.equals("machine") && !value.optString("alias").isEmpty()) parts.add(value.optString("alias"));
        if (!group.isEmpty()) parts.add(group);
        parts.addAll(tags(value));
        JSONObject pending = draft(kind, id);
        if (pending.length() > 0) parts.add(pending.has("conflict") ? "待处理冲突" : "待同步");
        return String.join(" · ", parts);
    }

    private static List<String> tags(JSONObject value) {
        List<String> tags = new ArrayList<>();
        JSONArray list = value.optJSONArray("tags");
        if (list != null) for (int i = 0; i < list.length(); i++) tags.add(list.optString(i));
        return tags;
    }

    private List<JSONObject> groups() {
        List<JSONObject> groups = new ArrayList<>();
        entries().keys().forEachRemaining(key -> {
            JSONObject entry = object(entries(), key);
            if (key.startsWith("group:") && !entry.optBoolean("deleted")) groups.add(entry);
        });
        groups.sort((a, b) -> object(a, "value").optString("name").compareToIgnoreCase(object(b, "value").optString("name")));
        return groups;
    }

    public void openDevice(MobileUi ui, JSONObject device, Runnable wake) {
        List<String> labels = new ArrayList<>();
        List<Runnable> actions = new ArrayList<>();
        String id = device.optString("uuid");
        String machine = object(device, "managedMachine").optString("id");
        labels.add("编辑个人设备资料");
        actions.add(() -> editor(ui, "personal", id, device.optString("name")));
        if (!machine.isEmpty()) {
            labels.add("编辑受管机器资料");
            actions.add(() -> editor(ui, "machine", machine, "受管机器"));
        }
        if (wake != null) {
            labels.add("站点唤醒");
            actions.add(wake);
        }
        String token = token();
        ui.alert().setTitle(title(id, device.optString("name"))).setItems(labels.toArray(new String[0]),
                (dialog, which) -> { if (active && token.equals(token())) actions.get(which).run(); }).setNegativeButton("关闭", null).show();
    }

    public void openGroups(MobileUi ui, JSONArray live) {
        List<String> labels = new ArrayList<>();
        List<Runnable> actions = new ArrayList<>();
        labels.add("新建分组");
        actions.add(() -> editor(ui, "group", UUID.randomUUID().toString(), "新建分组"));
        LinkedHashSet<String> refs = new LinkedHashSet<>();
        entries().keys().forEachRemaining(refs::add);
        object(view, "drafts").keys().forEachRemaining(refs::add);
        if (live != null) for (int i = 0; i < live.length(); i++) {
            JSONObject device = live.optJSONObject(i);
            if (device == null) continue;
            refs.remove("personal:" + device.optString("uuid"));
            refs.remove("machine:" + object(device, "managedMachine").optString("id"));
        }
        for (String ref : refs) {
            String[] pair = ref.split(":", 2);
            if (pair.length != 2) continue;
            String kind = pair[0], id = pair[1];
            if (entry(kind, id).optBoolean("deleted") && draft(kind, id).length() == 0) continue;
            String label = "group".equals(kind) ? value(kind, id).optString("name") : value(kind, id).optString("alias");
            String title = label.isEmpty() ? id : label;
            String detail = details(kind, id);
            labels.add(title + ("group".equals(kind) ? "" : " · 不在当前目录") + (detail.isEmpty() ? "" : " · " + detail));
            actions.add(() -> editor(ui, kind, id, title));
        }
        String token = token();
        ui.alert().setTitle("地址簿与分组").setItems(labels.toArray(new String[0]),
                (dialog, which) -> { if (active && token.equals(token())) actions.get(which).run(); }).setNegativeButton("关闭", null).show();
    }

    private void editor(MobileUi ui, String kind, String id, String title) {
        if (editing) return;
        String token = token();
        JSONObject ref = data("kind", kind, "id", id);
        JSONObject pending = draft(kind, id);
        if (pending.length() > 0) {
            JSONObject conflict = object(pending, "conflict");
            var dialog = ui.alert().setTitle(title).setNegativeButton("关闭", null);
            if (conflict.length() > 0) {
                JSONObject write = object(pending, "write");
                dialog.setItems(new String[]{"使用服务器资料", "覆盖服务器资料", "合并我修改的字段"}, (d, which) ->
                                edit(token, ref, conflict, null, new String[]{"discard", "overwrite", "merge"}[which]));
                dialog.setTitle(title + "\n服务器：" + summary(conflict) + "\n我的草稿：" + summary(write));
            } else {
                dialog.setMessage("草稿等待同步。").setNeutralButton("撤销草稿", (d, w) -> edit(token, ref, new JSONObject(), null, "discard"));
            }
            dialog.show();
            return;
        }
        JSONObject base = entry(kind, id);
        JSONObject value = value(kind, id);
        boolean group = kind.equals("group");
        LinearLayout form = ui.vertical();
        form.setPadding(ui.dp(22), ui.dp(8), ui.dp(22), ui.dp(8));
        EditText name = new EditText(activity);
        name.setSingleLine();
        name.setHint(group ? "分组名称" : "设备别名");
        name.setText(value.optString(group ? "name" : "alias"));
        form.addView(name);
        EditText tags = new EditText(activity);
        tags.setHint("标签（每行一个）");
        tags.setText(String.join("\n", tags(value)));
        CheckBox pin = new CheckBox(activity);
        pin.setText("置顶");
        pin.setChecked(value.optBoolean("pinned"));
        String[] chosenGroup = {value.optString("groupID")};
        if (!group) {
            var choose = ui.button("分组 · " + value("group", chosenGroup[0]).optString("name", "未分组"), false);
            choose.setOnClickListener(v -> {
                List<JSONObject> groups = groups();
                List<String> names = new ArrayList<>();
                names.add("未分组");
                groups.forEach(item -> names.add(object(item, "value").optString("name")));
                ui.alert().setTitle("分组").setItems(names.toArray(new String[0]), (d, which) -> {
                    chosenGroup[0] = which == 0 ? "" : object(groups.get(which - 1), "ref").optString("id");
                    choose.setText("分组 · " + names.get(which));
                }).show();
            });
            form.addView(choose);
            form.addView(tags);
            form.addView(pin);
        }
        var dialog = ui.alert().setTitle(title).setView(form).setNegativeButton("取消", null)
                .setPositiveButton("保存", (d, w) -> {
                    String text = name.getText().toString().trim();
                    if (group) edit(token, ref, base, data("name", text), "");
                    else {
                        JSONArray list = new JSONArray();
                        for (String tag : tags.getText().toString().split("\n")) if (!tag.trim().isEmpty()) list.put(tag.trim());
                        edit(token, ref, base, data("alias", text, "groupID", chosenGroup[0], "tags", list, "pinned", pin.isChecked()), "");
                    }
                });
        if (base.optLong("version") > 0 && !base.optBoolean("deleted")) {
            dialog.setNeutralButton(group ? "删除分组" : "清除资料", (d, w) -> edit(token, ref, base, null, ""));
        }
        dialog.show();
    }

    private static String summary(JSONObject entry) {
        if (entry.optBoolean("delete") || entry.optBoolean("deleted")) return "已删除";
        JSONObject value = object(entry, "value");
        if (value.length() == 0) return "空";
        return String.join(" · ", value.optString("name", value.optString("alias", "默认名称")), String.join("、", tags(value)),
                value.optString("groupID").isEmpty() ? "未分组" : value.optString("groupID"), value.optBoolean("pinned") ? "置顶" : "未置顶");
    }

    private void edit(String token, JSONObject ref, JSONObject base, JSONObject value, String resolution) {
        if (!active || editing || !token.equals(token())) return;
        JSONObject params = data("epoch", epoch, "token", token, "ref", ref, "baseVersion", base.optLong("version"),
                "base", base.optJSONObject("value"), "value", value, "resolve", resolution);
        editing = true;
        int requested = generation;
        account.call("directory.book.edit", params, (result, error) -> {
            if (!active || requested != generation) return;
            editing = false;
            if (result != null) view = result;
            issue = error;
            changed.run();
            if (online) {
                main.removeCallbacks(pull);
                main.post(pull);
            }
        });
    }
}
