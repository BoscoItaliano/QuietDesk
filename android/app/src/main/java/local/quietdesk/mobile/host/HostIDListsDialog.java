package local.quietdesk.mobile.host;

import android.app.Activity;
import android.app.AlertDialog;
import android.text.InputType;
import android.view.ViewGroup;
import android.widget.Button;
import android.widget.EditText;
import android.widget.LinearLayout;
import android.widget.ScrollView;
import android.widget.Toast;
import java.text.DateFormat;
import java.util.ArrayList;
import java.util.Date;
import java.util.HashMap;
import java.util.Map;
import java.util.function.Consumer;
import local.quietdesk.mobile.MobileUi;
import local.quietdesk.mobile.account.AccountManager;
import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;

final class HostIDListsDialog {
    private static final String[] MODES = {"none", "blacklist", "whitelist"};
    private static final String[] MODE_LABELS = {"不使用名单", "仅黑名单", "仅白名单"};
    private static final String[] REPORT_REASONS = {"spam", "harassment", "fraud", "other"};
    private static final String[] REPORT_LABELS = {"垃圾行为", "骚扰", "欺诈", "其他"};

    private final Activity activity;
    private final MobileUi ui;
    private final AccountManager account;
    private final String owner;
    private final ArrayList<AlertDialog> openDialogs = new ArrayList<>();
    private final Map<LinearLayout, AlertDialog> sheets = new HashMap<>();
    private boolean closed;
    private JSONObject listState;
    private Button blacklistRow, whitelistRow;

    HostIDListsDialog(Activity activity, MobileUi ui, AccountManager account) {
        this.activity = activity;
        this.ui = ui;
        this.account = account;
        this.owner = membership(account.state());
    }

    void open() {
        perform("idconnect.lists", new JSONObject(), this::showOverview);
    }

    void close() {
        closed = true;
        for (AlertDialog dialog : new ArrayList<>(openDialogs)) dialog.dismiss();
    }

    private boolean currentMember() {
        return !closed && owner != null && owner.equals(membership(account.state())) && !activity.isDestroyed();
    }

    private static String membership(JSONObject state) {
        if (!"loggedIn".equals(state.optString("phase"))) return null;
        JSONObject profile = state.optJSONObject("account");
        JSONObject server = state.optJSONObject("server");
        JSONObject device = state.optJSONObject("device");
        if (profile == null || server == null || device == null) return null;
        String id = profile.optString("id");
        String origin = server.optString("url");
        String uuid = device.optString("uuid");
        return id.isEmpty() || origin.isEmpty() || uuid.isEmpty() ? null : origin + "|" + id + "|" + uuid;
    }

    private void perform(String operation, JSONObject params, Consumer<JSONObject> success) {
        if (!currentMember()) return;
        account.call(operation, params, (reply, error) -> {
            if (!currentMember()) return;
            if (!error.isEmpty()) message(error);
            else if (reply != null) success.accept(reply);
        });
    }

    private void showOverview(JSONObject lists) {
        listState = lists;
        LinearLayout content = content();
        int mode = java.util.Arrays.asList(MODES).indexOf(lists.optString("mode"));
        row(content, "名单模式 · " + (mode < 0 ? MODE_LABELS[0] : MODE_LABELS[mode]), () ->
                show(ui.alert().setTitle("名单模式").setSingleChoiceItems(MODE_LABELS, mode, (dialog, selected) -> {
                    dialog.dismiss();
                    perform("idconnect.list.mode", json("mode", MODES[selected]), next -> {
                        dismissContent(content);
                        showOverview(next);
                    });
                }).setNegativeButton("取消", null)));
        blacklistRow = row(content, "黑名单", () -> showList(listState, "blacklist"));
        whitelistRow = row(content, "白名单", () -> showList(listState, "whitelist"));
        updateListCounts(lists);
        row(content, "最近来访", () -> showVisits(null, null));
        sheet("ID 连接名单", content);
    }

    private void showList(JSONObject lists, String list) {
        LinearLayout content = content();
        String title = "blacklist".equals(list) ? "黑名单" : "白名单";
        Consumer<JSONObject> refresh = next -> {
            updateListCounts(next);
            dismissContent(content);
            showList(next, list);
        };
        row(content, "添加设备 ID 或账号 ID", () -> show(ui.alert().setTitle("添加到" + title)
                .setItems(new String[]{"设备 ID", "账号 ID"}, (dialog, selected) ->
                        showAdd(list, selected == 0 ? "device" : "account", refresh))
                .setNegativeButton("取消", null)));
        row(content, "从最近来访添加", () -> showVisits(list, refresh));
        JSONArray entries = lists.optJSONArray(list);
        if (length(entries) == 0) content.addView(ui.text("当前名单为空", 14, ui.muted, false));
        for (int i = 0; i < length(entries); i++) {
            JSONObject entry = entries.optJSONObject(i);
            if (entry == null) continue;
            String label = entry.optString("label");
            String identity = "account".equals(entry.optString("kind")) ?
                    "账号 " + entry.optString("accountID") : "设备 " + grouped(entry.optLong("deviceID"));
            String joined = date(entry.optLong("addedAt"));
            entryRow(content, (label.isEmpty() ? identity : label + " · " + identity) + "\n加入于 " + joined, () ->
                    show(ui.alert().setTitle("删除名单条目").setMessage(label.isEmpty() ? identity : label)
                            .setNegativeButton("取消", null)
                            .setPositiveButton("删除", (dialog, which) -> perform("idconnect.list.remove",
                                    target(list, entry.optString("kind"), entry, ""), refresh))));
        }
        sheet(title, content);
    }

    private void showAdd(String list, String kind, Consumer<JSONObject> success) {
        boolean device = "device".equals(kind);
        LinearLayout content = content();
        EditText identifier = ui.input(device ? "9 位设备 ID" : "账号 UUID", "",
                InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_FLAG_NO_SUGGESTIONS);
        EditText label = ui.input("备注（可选）", "", InputType.TYPE_CLASS_TEXT);
        content.addView(identifier);
        content.addView(label);
        AlertDialog dialog = ui.alert().setTitle(device ? "添加设备 ID" : "添加账号 ID").setView(content)
                .setNegativeButton("取消", null).setPositiveButton("添加", null).create();
        dialog.setOnShowListener(ignored -> dialog.getButton(AlertDialog.BUTTON_POSITIVE).setOnClickListener(view -> {
            String id = identifier.getText().toString().trim();
            if (device) id = id.replace(" ", "").replace("-", "");
            if (!(device ? id.matches("[1-9][0-9]{8}") : id.matches("[0-9a-fA-F]{8}(-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}"))) {
                identifier.setError(device ? "请输入有效的设备 ID" : "请输入有效的账号 UUID");
                return;
            }
            JSONObject entry = device ? json("deviceID", Long.parseLong(id)) :
                    json("accountID", id.toLowerCase(java.util.Locale.ROOT));
            perform("idconnect.list.add", target(list, kind, entry, label.getText().toString().trim()), next -> {
                dialog.dismiss();
                success.accept(next);
            });
        }));
        show(dialog);
    }

    private void showVisits(String list, Consumer<JSONObject> success) {
        JSONObject idConnect = account.state().optJSONObject("idConnect");
        JSONArray visits = idConnect == null ? null : idConnect.optJSONArray("recentVisitors");
        LinearLayout content = content();
        if (length(visits) == 0) content.addView(ui.text("暂无来访记录", 14, ui.muted, false));
        for (int i = 0; i < length(visits); i++) {
            JSONObject visit = visits.optJSONObject(i);
            if (visit == null || !validSession(visit.optString("id"))) continue;
            String name = visit.optString("deviceName");
            String identity = name + " · " + visit.optString("accountName") + " · " + grouped(visit.optLong("deviceID"));
            row(content, identity + "\n" + date(visit.optLong("at")) + " · " + outcome(visit.optString("result")), () -> {
                if (list == null) showVisitActions(visit.optString("id"), name, null);
                else show(ui.alert().setTitle("选择来访身份").setItems(new String[]{"设备 ID", "账号 ID"}, (dialog, selected) -> {
                    String kind = selected == 0 ? "device" : "account";
                    String label = selected == 0 ? name : visit.optString("accountName");
                    perform("idconnect.list.add", target(list, kind, visit, label), next -> {
                        dismissContent(content);
                        success.accept(next);
                    });
                }).setNegativeButton("取消", null));
            });
        }
        sheet("最近来访", content);
    }

    void showVisitActions(String session, String name, Runnable blocked) {
        if (!currentMember() || !validSession(session)) return;
        JSONObject server = account.state().optJSONObject("server");
        JSONObject features = server == null ? null : server.optJSONObject("features");
        boolean reports = features != null && features.optBoolean("reports");
        String blockLabel = blocked == null ? "加入黑名单" : "加入黑名单并拒绝本次来访";
        String[] actions = reports ? new String[]{blockLabel, "举报"} : new String[]{blockLabel};
        show(ui.alert().setTitle(name).setItems(actions, (dialog, selected) -> {
            if (selected == 0) {
                show(ui.alert().setTitle(blockLabel).setMessage("将此来访的设备 ID 加入黑名单。")
                        .setNegativeButton("取消", null).setPositiveButton("加入黑名单", (confirmation, which) ->
                                perform("idconnect.list.blockVisit", json("id", session), result -> {
                                    updateListCounts(result);
                                    message("已加入黑名单");
                                    if (blocked != null) blocked.run();
                                })));
            } else chooseReportReason(session, name);
        }).setNegativeButton("取消", null));
    }

    private void chooseReportReason(String session, String name) {
        show(ui.alert().setTitle("选择举报原因").setItems(REPORT_LABELS,
                (dialog, selected) -> confirmReport(session, name, selected)).setNegativeButton("取消", null));
    }

    private void confirmReport(String session, String name, int selected) {
        show(ui.alert().setTitle("确认举报")
                .setMessage("向账号服务提交「" + name + "」的本次来访。原因：" + REPORT_LABELS[selected])
                .setNegativeButton("取消", null).setPositiveButton("提交举报", (confirmation, which) ->
                        perform("report.submit", json("session", session, "reason", REPORT_REASONS[selected]),
                                result -> message("举报已提交"))));
    }

    private void sheet(String title, LinearLayout content) {
        ScrollView scroll = new ScrollView(activity);
        scroll.addView(content);
        AlertDialog dialog = ui.alert().setTitle(title).setView(scroll).setPositiveButton("完成", null).create();
        if (!currentMember()) return;
        sheets.put(content, dialog);
        show(dialog, () -> sheets.remove(content));
    }

    private void dismissContent(LinearLayout content) {
        AlertDialog dialog = sheets.get(content);
        if (dialog != null) dialog.dismiss();
    }

    private void show(AlertDialog.Builder builder) { show(builder.create()); }

    private void show(AlertDialog dialog) { show(dialog, () -> {}); }

    private void show(AlertDialog dialog, Runnable closedAction) {
        if (!currentMember()) return;
        openDialogs.add(dialog);
        dialog.setOnDismissListener(ignored -> {
            openDialogs.remove(dialog);
            closedAction.run();
        });
        dialog.show();
    }

    private LinearLayout content() {
        LinearLayout content = ui.vertical();
        content.setPadding(ui.dp(20), ui.dp(6), ui.dp(20), ui.dp(9));
        return content;
    }

    private void entryRow(LinearLayout content, String title, Runnable remove) {
        LinearLayout entry = new LinearLayout(activity);
        entry.setGravity(android.view.Gravity.CENTER_VERTICAL);
        entry.addView(ui.text(title, 14, ui.text, false),
                new LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f));
        Button delete = ui.button("删除", false);
        delete.setContentDescription("删除 " + title);
        delete.setOnClickListener(view -> remove.run());
        entry.addView(delete);
        LinearLayout.LayoutParams layout = new LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        layout.topMargin = ui.dp(7);
        content.addView(entry, layout);
    }

    private Button row(LinearLayout content, String title, Runnable action) {
        Button button = ui.button(title, false);
        button.setSingleLine(false);
        button.setGravity(android.view.Gravity.START | android.view.Gravity.CENTER_VERTICAL);
        button.setOnClickListener(view -> action.run());
        LinearLayout.LayoutParams layout = new LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        layout.topMargin = ui.dp(7);
        content.addView(button, layout);
        return button;
    }

    private void updateListCounts(JSONObject lists) {
        listState = lists;
        if (blacklistRow != null) blacklistRow.setText("黑名单 · " + length(lists.optJSONArray("blacklist")));
        if (whitelistRow != null) whitelistRow.setText("白名单 · " + length(lists.optJSONArray("whitelist")));
    }

    private void message(String text) { Toast.makeText(activity, text, Toast.LENGTH_LONG).show(); }

    static boolean validSession(String session) { return session.matches("s_[A-Za-z0-9_-]{22}"); }

    private static int length(JSONArray values) { return values == null ? 0 : values.length(); }

    private static String grouped(long nid) {
        return String.format(java.util.Locale.ROOT, "%03d %03d %03d", nid / 1000000, nid / 1000 % 1000, nid % 1000);
    }

    private static String date(long at) { return DateFormat.getDateTimeInstance(DateFormat.SHORT, DateFormat.SHORT).format(new Date(at * 1000)); }

    private static String outcome(String value) {
        return switch (value) {
            case "pending" -> "待确认";
            case "blocked" -> "名单拒绝";
            case "locked" -> "本机暂时锁定";
            case "bad_secret" -> "验证失败";
            case "approved" -> "已允许";
            case "denied" -> "已拒绝";
            case "expired" -> "已过期";
            default -> "连接结束";
        };
    }

    static String restriction(JSONObject state, String field, String value) {
        JSONArray restrictions = state.optJSONArray("restrictions");
        for (int i = 0; i < length(restrictions); i++) {
            JSONObject entry = restrictions.optJSONObject(i);
            if (entry != null && field.equals(entry.optString("field")) && value.equals(entry.optString("value"))) {
                return entry.optString("reason", "服务策略禁用");
            }
        }
        return "";
    }

    private static JSONObject target(String list, String kind, JSONObject entry, String label) {
        JSONObject result = "account".equals(kind) ?
                json("list", list, "kind", kind, "accountID", entry.optString("accountID")) :
                json("list", list, "kind", kind, "deviceID", entry.optLong("deviceID"));
        return label.isEmpty() ? result : join(result, "label", label);
    }

    private static JSONObject json(Object... fields) {
        JSONObject result = new JSONObject();
        for (int i = 0; i < fields.length; i += 2) join(result, (String) fields[i], fields[i + 1]);
        return result;
    }

    private static JSONObject join(JSONObject result, String key, Object value) {
        try { return result.put(key, value); }
        catch (JSONException impossible) { throw new IllegalArgumentException(impossible); }
    }
}
