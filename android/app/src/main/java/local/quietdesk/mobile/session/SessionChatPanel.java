package local.quietdesk.mobile.session;

import android.app.Activity;
import android.app.AlertDialog;
import android.view.ViewGroup;
import android.widget.Button;
import android.widget.EditText;
import android.widget.LinearLayout;
import android.widget.ScrollView;
import android.widget.TextView;
import android.widget.Toast;

import org.json.JSONObject;

import java.util.ArrayDeque;
import java.util.function.BiConsumer;

public final class SessionChatPanel {
    private final ArrayDeque<String> transcript = new ArrayDeque<>();
    private boolean localConsent;
    private boolean peerConsent;
    private boolean canConsent;
    private AlertDialog dialog;
    private ScrollView transcriptView;
    private TextView messages;
    private TextView status;
    private Button consentButton;
    private Button sendButton;
    private EditText text;

    public void show(Activity activity, boolean canConsent, BiConsumer<Boolean, String> command) {
        close();
        this.canConsent = canConsent;
        LinearLayout panel = new LinearLayout(activity);
        panel.setOrientation(LinearLayout.VERTICAL);
        int padding = Math.round(activity.getResources().getDisplayMetrics().density * 16);
        panel.setPadding(padding, padding, padding, 0);
        status = new TextView(activity);
        panel.addView(status);
        messages = new TextView(activity);
        messages.setTextIsSelectable(true);
        transcriptView = new ScrollView(activity);
        transcriptView.addView(messages);
        panel.addView(transcriptView, new LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, padding * 8));
        consentButton = new Button(activity);
        consentButton.setOnClickListener(v -> command.accept(!localConsent, null));
        panel.addView(consentButton);
        text = new EditText(activity);
        text.setHint("输入消息");
        text.setSingleLine(true);
        panel.addView(text);
        sendButton = new Button(activity);
        sendButton.setText("发送");
        sendButton.setOnClickListener(v -> {
            String message = text.getText().toString().trim();
            if (message.isEmpty()) return;
            if (message.getBytes(java.nio.charset.StandardCharsets.UTF_8).length > 1024) {
                Toast.makeText(activity, "消息超过 1024 字节", Toast.LENGTH_SHORT).show();
                return;
            }
            command.accept(null, message);
        });
        panel.addView(sendButton);
        AlertDialog opened = new AlertDialog.Builder(activity).setTitle("会话聊天").setView(panel)
                .setNegativeButton("关闭", null).create();
        dialog = opened;
        opened.setOnDismissListener(d -> { if (dialog == opened) clearViews(); });
        opened.show();
        render();
    }

    public void permission(boolean allowed) {
        canConsent = allowed;
        if (!allowed) resetConversation();
        render();
    }

    public void receive(JSONObject event) {
        switch (event.optString("event")) {
            case "chatLocal" -> {
                localConsent = event.optBoolean("allowed");
                if (!localConsent) transcript.clear();
            }
            case "chatPeer" -> {
                peerConsent = event.optBoolean("allowed");
                if (!peerConsent) transcript.clear();
            }
            case "chatText" -> {
                if (!localConsent || !peerConsent) return;
                boolean local = event.optBoolean("local");
                if (transcript.size() >= 40) transcript.removeFirst();
                transcript.addLast((local ? "我  " : "对方  ") + event.optString("text"));
                if (local && text != null && text.getText().toString().trim().equals(event.optString("text"))) {
                    text.setText("");
                }
            }
        }
        render();
    }

    public void reset() {
        resetConversation();
        close();
    }

    public void close() {
        if (dialog != null) dialog.dismiss();
        clearViews();
    }

    private void resetConversation() {
        localConsent = false;
        peerConsent = false;
        transcript.clear();
    }

    private void clearViews() {
        dialog = null;
        messages = null;
        status = null;
        consentButton = null;
        sendButton = null;
        text = null;
        transcriptView = null;
    }

    private void render() {
        if (dialog == null) return;
        boolean ready = localConsent && peerConsent && canConsent;
        status.setText(ready ? "双方已同意聊天" : !canConsent ? "等待被控端允许聊天" : "聊天需要双方同意");
        consentButton.setText(localConsent ? "撤销聊天同意" : "同意聊天");
        consentButton.setEnabled(canConsent);
        messages.setText(String.join("\n", transcript));
        text.setEnabled(ready);
        sendButton.setEnabled(ready);
        transcriptView.post(() -> {
            if (transcriptView != null) transcriptView.fullScroll(ScrollView.FOCUS_DOWN);
        });
    }
}
