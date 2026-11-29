package local.quietdesk.mobile;

import android.app.Activity;
import android.graphics.Color;
import android.graphics.Typeface;
import android.os.Bundle;
import android.text.Editable;
import android.text.TextWatcher;
import android.util.TypedValue;
import android.view.Gravity;
import android.widget.EditText;
import android.widget.LinearLayout;
import android.widget.ScrollView;
import android.widget.TextView;
import local.quietdesk.mobile.core.NativeBridge;
import org.json.JSONObject;

public final class MainActivity extends Activity {
    @Override
    protected void onCreate(Bundle savedInstanceState) {
        super.onCreate(savedInstanceState);

        ScrollView scroll = new ScrollView(this);
        scroll.setFillViewport(true);
        scroll.setBackgroundColor(Color.parseColor("#FBFCFE"));

        LinearLayout root = new LinearLayout(this);
        root.setOrientation(LinearLayout.VERTICAL);
        int pad = dp(20);
        root.setPadding(pad, dp(32), pad, pad);

        TextView title = new TextView(this);
        title.setText("QuietDesk");
        title.setTextColor(Color.parseColor("#1C2839"));
        title.setTextSize(TypedValue.COMPLEX_UNIT_SP, 24);
        title.setTypeface(Typeface.DEFAULT_BOLD);
        root.addView(title);

        TextView subtitle = new TextView(this);
        subtitle.setText("远程控制 Mac 与 Windows · 原生加密直连");
        subtitle.setTextColor(Color.parseColor("#55647A"));
        subtitle.setTextSize(TypedValue.COMPLEX_UNIT_SP, 14);
        subtitle.setPadding(0, dp(4), 0, dp(20));
        root.addView(subtitle);

        EditText inviteInput = new EditText(this);
        inviteInput.setHint("粘贴 quietdesk:// 连接信息验证核心引擎");
        inviteInput.setSingleLine(true);
        inviteInput.setBackgroundColor(Color.WHITE);
        inviteInput.setPadding(dp(12), dp(12), dp(12), dp(12));
        root.addView(inviteInput);

        final TextView statusView = new TextView(this);
        statusView.setText("核心引擎已就绪");
        statusView.setTextColor(Color.parseColor("#127A50"));
        statusView.setTextSize(TypedValue.COMPLEX_UNIT_SP, 13);
        statusView.setGravity(Gravity.START);
        statusView.setPadding(0, dp(12), 0, 0);
        root.addView(statusView);

        inviteInput.addTextChangedListener(new TextWatcher() {
            @Override
            public void beforeTextChanged(CharSequence s, int start, int count, int after) {}

            @Override
            public void onTextChanged(CharSequence s, int start, int before, int count) {}

            @Override
            public void afterTextChanged(Editable s) {
                String raw = s.toString().trim();
                if (raw.isEmpty()) {
                    statusView.setText("核心引擎已就绪");
                    return;
                }
                try {
                    JSONObject parsed = new JSONObject(NativeBridge.parseInvitation(raw));
                    if (parsed.optBoolean("ok")) {
                        statusView.setText("已识别连接目标：" + parsed.optString("address") + ":" + parsed.optInt("port"));
                    } else {
                        statusView.setText("未识别为完整连接邀请串");
                    }
                } catch (Exception e) {
                    statusView.setText("解析异常：" + e.getMessage());
                }
            }
        });

        scroll.addView(root);
        setContentView(scroll);
    }

    private int dp(int value) {
        return Math.round(TypedValue.applyDimension(
                TypedValue.COMPLEX_UNIT_DIP, value, getResources().getDisplayMetrics()));
    }
}
