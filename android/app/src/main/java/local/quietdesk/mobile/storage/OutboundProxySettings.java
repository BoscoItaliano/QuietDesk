package local.quietdesk.mobile.storage;

import android.app.Activity;
import android.app.AlertDialog;
import android.content.Context;
import android.text.InputType;
import android.widget.EditText;
import android.widget.LinearLayout;
import android.widget.TextView;
import android.widget.Toast;
import local.quietdesk.mobile.core.NativeBridge;
import org.json.JSONObject;

public final class OutboundProxySettings {
    private static final String[] SCOPES = {"account", "relay", "direct"};
    private static final String[] LABELS = {"账号控制面", "应用中继", "设备直连"};

    private OutboundProxySettings() {}

    public static void install(Context context) {
        SecureCredentialStore store = new SecureCredentialStore(context);
        JSONObject scopes = new JSONObject();
        for (String scope : SCOPES) {
            if (!store.hasOutboundProxy(scope)) continue;
            Object value = JSONObject.NULL;
            try {
                value = new JSONObject(store.loadOutboundProxy(scope));
            } catch (Exception ignored) {
                // Keep the scope enabled so native dialing reports a configuration error.
            }
            try {
                scopes.put(scope, value);
            } catch (org.json.JSONException impossible) {
                throw new IllegalStateException(impossible);
            }
        }
        NativeBridge.configureOutboundProxy(scopes.toString());
    }

    public static void show(Activity activity) {
        SecureCredentialStore store = new SecureCredentialStore(activity);
        String[] rows = LABELS.clone();
        for (int i = 0; i < rows.length; i++) {
            rows[i] += store.hasOutboundProxy(SCOPES[i]) ? " · 必经代理" : " · 原有线路";
        }
        new AlertDialog.Builder(activity).setTitle("出站代理").setItems(rows, (dialog, scope) ->
            new AlertDialog.Builder(activity).setTitle(LABELS[scope])
                .setItems(new String[]{"使用原有线路", "必经 HTTP CONNECT", "必经 SOCKS5"}, (modeDialog, mode) -> {
                    if (mode == 0) {
                        save(activity, store, scope, null);
                    } else {
                        edit(activity, store, scope, mode == 1 ? "connect" : "socks5");
                    }
                }).setNegativeButton("取消", null).show()
        ).setNegativeButton("关闭", null).show();
    }

    private static void edit(Activity activity, SecureCredentialStore store, int scope, String protocol) {
        LinearLayout fields = new LinearLayout(activity);
        fields.setOrientation(LinearLayout.VERTICAL);
        int padding = Math.round(20 * activity.getResources().getDisplayMetrics().density);
        fields.setPadding(padding, 0, padding, 0);
        TextView note = new TextView(activity);
        note.setText("目标域名由代理解析。请使用可信的代理和网络。");
        fields.addView(note);
        EditText host = field(activity, fields, "代理域名或 IP", InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_FLAG_NO_SUGGESTIONS);
        EditText port = field(activity, fields, "端口", InputType.TYPE_CLASS_NUMBER);
        int secret = InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_VARIATION_PASSWORD;
        EditText username = field(activity, fields, "认证用户名（可选）", secret);
        EditText password = field(activity, fields, "认证密码（可选）", secret);
        AlertDialog dialog = new AlertDialog.Builder(activity).setTitle(LABELS[scope]).setView(fields)
            .setPositiveButton("保存", null).setNegativeButton("取消", null).create();
        dialog.setOnShowListener(ignored -> dialog.getButton(AlertDialog.BUTTON_POSITIVE).setOnClickListener(view -> {
            try {
                JSONObject input = new JSONObject().put("protocol", protocol).put("host", host.getText().toString())
                    .put("port", Integer.parseInt(port.getText().toString()))
                    .put("username", username.getText().toString()).put("password", password.getText().toString());
                if (NativeBridge.validateOutboundProxy(input.toString()) && save(activity, store, scope, input.toString())) {
                    dialog.dismiss();
                    return;
                }
            } catch (org.json.JSONException | NumberFormatException ignoredError) {}
            note.setText("请检查代理地址、端口，以及是否同时填写用户名和密码。");
        }));
        dialog.setOnDismissListener(ignored -> {
            username.getText().clear();
            password.getText().clear();
        });
        dialog.show();
    }

    private static EditText field(Activity activity, LinearLayout fields, String label, int inputType) {
        EditText field = new EditText(activity);
        field.setHint(label);
        field.setInputType(inputType);
        field.setSingleLine(true);
        field.setImportantForAutofill(EditText.IMPORTANT_FOR_AUTOFILL_NO);
        fields.addView(field);
        return field;
    }

    private static boolean save(Activity activity, SecureCredentialStore store, int scope, String profile) {
        try {
            store.saveOutboundProxy(SCOPES[scope], profile);
            Toast.makeText(activity, "已保存。请从系统应用信息强行停止 QuietDesk，再重新打开。", Toast.LENGTH_LONG).show();
            return true;
        } catch (Exception ignored) {
            Toast.makeText(activity, "无法保存安全代理配置。", Toast.LENGTH_LONG).show();
            return false;
        }
    }
}
