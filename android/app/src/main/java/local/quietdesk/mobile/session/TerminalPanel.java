package local.quietdesk.mobile.session;

import android.app.Activity;
import android.app.AlertDialog;
import android.app.Dialog;
import android.graphics.Typeface;
import android.os.Build;
import android.text.InputType;
import android.view.Gravity;
import android.view.View;
import android.view.Window;
import android.view.WindowInsets;
import android.view.WindowManager;
import android.view.inputmethod.EditorInfo;
import android.widget.Button;
import android.widget.EditText;
import android.widget.HorizontalScrollView;
import android.widget.LinearLayout;
import android.widget.ScrollView;
import android.widget.TextView;

import static local.quietdesk.mobile.session.SessionWidgets.dp;

/** A local modal window isolates terminal keystrokes from the remote desktop. */
final class TerminalPanel {
    private final Activity activity;
    private final MobileTerminal terminal;
    private Dialog dialog;
    private AlertDialog prompt;
    private LinearLayout root;
    private TextView status, output;
    private ScrollView transcript;
    private EditText field;
    private boolean detail;
    private String page = "";

    TerminalPanel(Activity activity, MobileTerminal terminal) {
        this.activity = activity;
        this.terminal = terminal;
    }

    void show() {
        if (dialog != null || !terminal.allowed()) return;
        dialog = new Dialog(activity, android.R.style.Theme_Material_NoActionBar) {
            @SuppressWarnings("deprecation")
            @Override public void onBackPressed() { back(); }
        };
        Window window = dialog.getWindow();
        window.addFlags(WindowManager.LayoutParams.FLAG_SECURE);
        window.setSoftInputMode(WindowManager.LayoutParams.SOFT_INPUT_ADJUST_RESIZE);
        root = SessionWidgets.column(activity);
        root.setBackgroundColor(SessionPalette.KEYBOARD_BG);
        if (Build.VERSION.SDK_INT >= 30) {
            window.setDecorFitsSystemWindows(false);
            root.setOnApplyWindowInsetsListener((v, insets) -> {
                var safe = insets.getInsets(WindowInsets.Type.systemBars() | WindowInsets.Type.displayCutout() | WindowInsets.Type.ime());
                v.setPadding(safe.left, safe.top, safe.right, safe.bottom);
                return insets;
            });
        }
        dialog.setContentView(root);
        dialog.setOnDismissListener(d -> clear());
        terminal.changed = this::refresh;
        detail = false;
        render();
        dialog.show();
    }

    void close() {
        if (dialog != null) {
            dialog.setOnDismissListener(null);
            dialog.dismiss();
            clear();
        }
        terminal.stop();
    }

    private void clear() {
        terminal.changed = null;
        if (prompt != null) prompt.dismiss();
        prompt = null;
        discardField();
        if (output != null) output.setText("");
        output = status = null;
        transcript = null;
        dialog = null;
        root = null;
    }

    private void discardField() {
        if (field != null) field.getText().clear();
        field = null;
    }

    private void back() {
        if (detail) { detail = false; render(); }
        else if (dialog != null) dialog.dismiss();
    }

    private void refresh() {
        if (root == null) return;
        if (!terminal.running()) {
            detail = false;
            if (prompt != null) prompt.dismiss();
        }
        if (!page.equals(terminal.phase)) render();
        else updateText();
    }

    private void updateText() {
        status.setText(terminal.status());
        if (output == null || terminal.screen.contentEquals(output.getText())) return;
        output.setText(terminal.screen);
        ScrollView scroll = transcript;
        scroll.post(() -> scroll.fullScroll(View.FOCUS_DOWN));
    }

    private void render() {
        if (root == null) return;
        page = terminal.phase;
        discardField();
        output = null;
        transcript = null;
        root.removeAllViews();
        LinearLayout bar = new LinearLayout(activity);
        bar.setGravity(Gravity.CENTER_VERTICAL);
        bar.addView(button(detail ? "返回" : "完成", this::back));
        TextView title = label(detail ? terminal.title : "终端会话", 17);
        title.setSingleLine(true);
        title.setGravity(Gravity.CENTER);
        bar.addView(title, new LinearLayout.LayoutParams(0, -2, 1f));
        if (terminal.running()) bar.addView(button("更多", this::menu));
        else bar.addView(new View(activity), dp(activity, 74), 1);
        root.addView(bar);
        status = label(terminal.status(), 14);
        status.setTextColor(SessionPalette.SEGMENT_IDLE);
        status.setGravity(Gravity.CENTER);
        root.addView(status, -1, -2);
        if (detail && "active".equals(page)) console();
        else {
            ScrollView scroll = new ScrollView(activity);
            LinearLayout body = SessionWidgets.column(activity);
            int padding = dp(activity, 16);
            body.setPadding(padding, padding, padding, padding);
            scroll.addView(body);
            root.addView(scroll, new LinearLayout.LayoutParams(-1, 0, 1f));
            if (!detail) list(body);
            else login(body);
            body.setAlpha(0f);
            body.animate().alpha(1f).setDuration(180).start();
        }
        updateText();
    }

    private void list(LinearLayout body) {
        if (terminal.running()) {
            body.addView(SessionWidgets.row(activity, 0, terminal.title, null, true, () -> { detail = true; render(); }));
        } else {
            field = input("Mac 用户短名称", false);
            body.addView(field);
            body.addView(button("创建终端", () -> {
                if (!terminal.open(field.getText().toString().trim())) {
                    if (field != null) field.setError("请检查账户短名称和桌面控制权限");
                    return;
                }
                detail = true;
                render();
            }));
        }
        body.addView(label("需 Mac 已启用远程登录并允许密码认证。每次创建都要由主机用户批准。", 14));
        body.addView(label("返回列表可继续使用。离开应用、切到仅观看、小窗、撤销权限或断开桌面会结束终端。", 14));
    }

    private void login(LinearLayout body) {
        if ("verify".equals(page)) {
            TextView key = label(terminal.fingerprint, 16);
            key.setTypeface(Typeface.MONOSPACE);
            body.addView(key);
            body.addView(label("通过可信渠道向主机用户确认指纹。无法核对时请终止连接。", 15));
            body.addView(button("指纹一致，继续", terminal::verify));
        } else if ("password".equals(page)) {
            field = input("仅用于本次 SSH 登录", true);
            body.addView(field);
            Runnable submit = () -> {
                if (field == null) return;
                String secret = field.getText().toString();
                field.getText().clear();
                if (!terminal.authenticate(secret) && field != null) field.setError("密码为空或过长");
            };
            field.setOnEditorActionListener((v, id, event) -> { submit.run(); return true; });
            body.addView(button("登录", submit));
        } else {
            body.addView(new android.widget.ProgressBar(activity));
        }
        body.addView(button("终止", this::confirmStop));
    }

    private void console() {
        transcript = new ScrollView(activity);
        HorizontalScrollView lines = new HorizontalScrollView(activity);
        output = label("", 14);
        output.setTypeface(Typeface.MONOSPACE);
        output.setHorizontallyScrolling(true);
        output.setSaveEnabled(false);
        lines.addView(output);
        transcript.addView(lines);
        transcript.setBackgroundColor(0xFF0E131C);
        root.addView(transcript, new LinearLayout.LayoutParams(-1, 0, 1f));
        HorizontalScrollView strip = new HorizontalScrollView(activity);
        LinearLayout row = new LinearLayout(activity);
        String[] keys = {"↑", "↓", "←", "→", "Ctrl+C", "Tab", "Esc", "⌫"};
        String[] codes = {"\033[A", "\033[B", "\033[D", "\033[C", "\003", "\t", "\033", "\177"};
        for (int i = 0; i < keys.length; i++) {
            String code = codes[i];
            row.addView(button(keys[i], () -> terminal.input(code)));
        }
        strip.addView(row);
        root.addView(strip);
        LinearLayout entry = new LinearLayout(activity);
        field = input("逐行输入", false);
        Runnable send = () -> {
            if (field == null) return;
            if (terminal.input(field.getText().toString() + "\r")) field.getText().clear();
            else if (field != null) field.setError("未发送，请检查单行长度或稍后再试");
        };
        field.setOnEditorActionListener((v, id, event) -> { send.run(); return true; });
        entry.addView(field, new LinearLayout.LayoutParams(0, -2, 1f));
        entry.addView(button("发送", send));
        root.addView(entry);
    }

    private void menu() {
        if (!terminal.running()) return;
        present(new AlertDialog.Builder(dialog.getContext()).setTitle("会话操作")
                .setItems(new String[]{"重命名", "终止"}, (d, index) -> {
                    if (index == 0) rename(); else confirmStop();
                }).setNegativeButton("取消", null));
    }

    private void rename() {
        EditText name = input("名称", false);
        name.setText(terminal.title);
        present(new AlertDialog.Builder(dialog.getContext()).setTitle("重命名终端").setView(name)
                .setPositiveButton("保存", (d, w) -> { terminal.rename(name.getText().toString()); render(); })
                .setNegativeButton("取消", null));
    }

    private void confirmStop() {
        present(new AlertDialog.Builder(dialog.getContext()).setTitle("终止终端会话？")
                .setMessage("终端连接将关闭，重新连接需要主机批准。远程桌面会继续运行。")
                .setPositiveButton("终止", (d, w) -> terminal.stop()).setNegativeButton("取消", null));
    }

    private void present(AlertDialog.Builder builder) {
        if (!terminal.running() || root == null) return;
        prompt = builder.create();
        prompt.getWindow().addFlags(WindowManager.LayoutParams.FLAG_SECURE);
        prompt.setOnDismissListener(d -> { if (prompt == d) prompt = null; });
        prompt.show();
    }

    private EditText input(String hint, boolean secret) {
        EditText entry = new EditText(dialog.getContext());
        entry.setHint(hint);
        entry.setSingleLine(true);
        entry.setInputType(InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_FLAG_NO_SUGGESTIONS
                | (secret ? InputType.TYPE_TEXT_VARIATION_PASSWORD : 0));
        entry.setImportantForAutofill(View.IMPORTANT_FOR_AUTOFILL_NO_EXCLUDE_DESCENDANTS);
        entry.setImeOptions(EditorInfo.IME_FLAG_NO_PERSONALIZED_LEARNING | EditorInfo.IME_ACTION_SEND);
        entry.setSaveEnabled(false);
        return entry;
    }

    private TextView label(String text, int size) {
        TextView label = SessionWidgets.text(activity, text, size, SessionPalette.LABEL, false);
        int pad = dp(activity, 8);
        label.setPadding(pad, pad, pad, pad);
        return label;
    }

    private Button button(String title, Runnable action) {
        Button button = new Button(dialog.getContext());
        button.setText(title);
        button.setAllCaps(false);
        button.setOnClickListener(v -> action.run());
        button.setMinimumWidth(dp(activity, 48));
        button.setMinWidth(dp(activity, 48));
        button.setMinHeight(dp(activity, 48));
        return button;
    }
}
