package local.quietdesk.mobile.account;

import android.app.Activity;
import android.app.AlertDialog;
import android.os.Handler;
import android.os.Looper;
import org.json.JSONException;
import org.json.JSONObject;
import org.json.JSONArray;
import java.util.ArrayList;
import java.util.List;
import local.quietdesk.mobile.session.SessionActivity;

public final class TeamDirectory {
    private final Activity activity;
    private final AccountManager account;
    private final Handler handler = new Handler(Looper.getMainLooper());
    private AlertDialog dialog;
    private long generation;
    private String owner;
    private long epoch;

    public TeamDirectory(Activity activity) {
        this.activity = activity;
        this.account = AccountManager.get(activity);
    }

    public void show() {
        close();
        JSONObject state = account.state();
        owner = ownerOf(state);
        epoch = state.optLong("directoryEpoch");
        if (owner == null || !state.has("directoryEpoch")) return;
        showLoading();
        load(generation, null, null, "", 0, new ArrayList<>());
    }

    public void reconcile(JSONObject state) {
        if (owner != null && (!owner.equals(ownerOf(state)) || epoch != state.optLong("directoryEpoch"))) close();
    }

    public void close() {
        generation++;
        handler.removeCallbacksAndMessages(null);
        owner = null;
        dismissDialog();
    }

    private void dismissDialog() {
        if (dialog != null) {
            dialog.dismiss();
            dialog = null;
        }
    }

    private static String ownerOf(JSONObject state) {
        JSONObject account = state.optJSONObject("account");
        if (account == null || !"loggedIn".equals(state.optString("phase"))) return null;
        return account.optString("id");
    }

    private boolean current(long request) {
        reconcile(account.state());
        return owner != null && generation == request && !activity.isFinishing() && !activity.isDestroyed();
    }

    private void load(long request, String organization, String title, String after, long revision, List<JSONObject> entries) {
        JSONObject params = new JSONObject();
        try {
            params.put("directoryEpoch", epoch).put("after", after);
            if (organization == null) params.put("view", "organizations");
            else params.put("view", "team-devices").put("organizationId", organization);
        } catch (JSONException e) {
            showMessage("无法读取团队目录");
            return;
        }
        account.call("account.organization.list", params, (page, error) -> {
            if (!current(request)) return;
            JSONArray rows = page == null ? null : page.optJSONArray("entries");
            if (rows == null) {
                showMessage(error.isEmpty() ? "无法读取团队目录" : error);
                return;
            }
            long pageRevision = revision(page);
            if (revision != 0 && revision != pageRevision) {
                showMessage("团队目录已更新，请重新选择");
                return;
            }
            for (int i = 0; i < rows.length(); i++) {
                JSONObject row = rows.optJSONObject(i);
                if (row != null) entries.add(row);
            }
            String next = page.optString("next");
            if (next.isEmpty()) choose(request, organization, title, pageRevision, entries);
            else load(request, organization, title, next, pageRevision, entries);
        });
    }

    private void choose(long request, String organization, String title, long revision, List<JSONObject> entries) {
        JSONObject server = account.state().optJSONObject("server");
        JSONObject features = server == null ? null : server.optJSONObject("features");
        boolean canRegister = organization != null && features != null && features.optBoolean("managedMachines")
                && entries.stream().noneMatch(row -> "self".equals(row.optString("desktopAccess")));
        if (entries.isEmpty() && !canRegister) {
            showMessage(organization == null ? "当前账号尚未加入团队" : "此团队暂无设备");
            return;
        }
        dismissDialog();
        String[] labels = new String[entries.size() + (canRegister ? 1 : 0)];
        for (int i = 0; i < entries.size(); i++) {
            JSONObject row = entries.get(i);
            String name = row.optString("name", "未命名");
            String id = row.optString("id");
            if (entries.stream().anyMatch(other -> other != row && row.optString("name").equals(other.optString("name")))) {
                name += " · " + id.substring(0, Math.min(id.length(), 8));
            }
            labels[i] = organization == null ? name : name + " · 所有者：" + row.optString("ownerName", "未知") + " · " + access(row);
        }
        if (organization == null) {
            dialog = new AlertDialog.Builder(activity).setTitle("选择团队空间")
                    .setItems(labels, (d, index) -> {
                        if (!current(request)) return;
                        JSONObject row = entries.get(index);
                        long next = ++generation;
                        showLoading();
                        load(next, row.optString("id"), labels[index], "", 0, new ArrayList<>());
                    }).setNegativeButton("取消", (d, ignored) -> close()).setOnCancelListener(d -> close()).show();
        } else {
            if (canRegister) labels[entries.size()] = "将本机加入此团队";
            int[] selection = {-1};
            dialog = new AlertDialog.Builder(activity).setTitle(title)
                    .setSingleChoiceItems(labels, -1, (d, index) -> {
                        selection[0] = index;
                        boolean register = canRegister && index == entries.size();
                        android.widget.Button action = ((AlertDialog) d).getButton(AlertDialog.BUTTON_POSITIVE);
                        action.setText(register ? "加入" : "连接");
                        action.setEnabled(register || canConnect(entries.get(index)));
                    }).setPositiveButton("连接", (d, ignored) -> {
                        if (!current(request) || selection[0] < 0) return;
                        if (canRegister && selection[0] == entries.size()) {
                            confirmRegistration(request, organization, title);
                            return;
                        }
                        JSONObject row = entries.get(selection[0]);
                        if (!canConnect(row)) return;
                        SessionActivity.launchTeam(activity, organization, row.optString("id"), row.optString("name", "未命名"), owner, epoch);
                        close();
                    }).setNeutralButton("切换团队", (d, ignored) -> show())
                    .setNegativeButton("取消", (d, ignored) -> close()).setOnCancelListener(d -> close()).show();
            dialog.getButton(AlertDialog.BUTTON_POSITIVE).setEnabled(false);
            watch(request, organization, revision, dialog);
        }
    }

    private void confirmRegistration(long request, String organization, String title) {
        dismissDialog();
        dialog = new AlertDialog.Builder(activity).setTitle("将本机加入团队")
                .setMessage("将本机加入「" + title + "」？团队管理员可在本机共享桌面时请求连接，连接仍需本机批准。")
                .setNegativeButton("取消", (d, ignored) -> show())
                .setPositiveButton("加入", (d, ignored) -> {
                    if (!current(request)) return;
                    JSONObject params = new JSONObject();
                    try {
                        params.put("organizationId", organization).put("directoryEpoch", epoch);
                    } catch (JSONException error) {
                        showMessage("无法登记本机");
                        return;
                    }
                    showLoading();
                    account.call("account.organization.registerDevice", params, (reply, error) -> {
                        if (!current(request)) return;
                        showMessage(reply != null && !reply.optString("id").isEmpty()
                                ? "本机已加入团队目录。共享桌面时，团队连接仍需本机批准。"
                                : error.isEmpty() ? "无法登记本机" : error);
                    });
                }).show();
    }

    private static long revision(JSONObject page) {
        JSONObject team = page.optJSONObject("organization");
        return team == null ? 0 : team.optLong("revision");
    }

    private void watch(long request, String organization, long revision, AlertDialog watched) {
        handler.postDelayed(() -> {
            if (!current(request) || !watched.isShowing()) return;
            JSONObject params = new JSONObject();
            try {
                params.put("view", "team-devices").put("organizationId", organization).put("directoryEpoch", epoch);
            } catch (JSONException e) {
                return;
            }
            account.call("account.organization.list", params, (page, error) -> {
                if (!current(request) || !watched.isShowing()) return;
                if (page == null || revision(page) != revision) {
                    watched.dismiss();
                    showMessage(page == null && !error.isEmpty() ? error : "团队目录已更新，请重新选择");
                } else {
                    watch(request, organization, revision, watched);
                }
            });
        }, 5000);
    }

    private static boolean canConnect(JSONObject row) {
        String access = row.optString("desktopAccess");
        return access.equals("available") || access.equals("view");
    }

    private static String access(JSONObject row) {
        return switch (row.optString("desktopAccess")) {
            case "available" -> "桌面访问，需现场批准";
            case "view" -> "仅查看，需现场批准";
            case "denied" -> "当前角色无桌面访问权限";
            case "self" -> "本机";
            default -> "此设备不支持团队桌面访问";
        };
    }

    private void showLoading() {
        dismissDialog();
        dialog = new AlertDialog.Builder(activity).setTitle("团队设备").setMessage("正在加载团队目录…")
                .setNegativeButton("取消", (d, ignored) -> close()).setOnCancelListener(d -> close()).show();
    }

    private void showMessage(String message) {
        dismissDialog();
        dialog = new AlertDialog.Builder(activity).setTitle("团队设备").setMessage(message)
                .setPositiveButton("关闭", (d, ignored) -> close()).setOnCancelListener(d -> close()).show();
    }
}
