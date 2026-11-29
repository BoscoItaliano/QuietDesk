package local.quietdesk.mobile.session;

import android.app.Activity;
import android.graphics.Color;
import android.graphics.Typeface;
import android.graphics.drawable.GradientDrawable;
import android.os.Build;
import android.os.Bundle;
import android.os.Handler;
import android.os.Looper;
import android.util.TypedValue;
import android.view.Gravity;
import android.view.SurfaceHolder;
import android.view.SurfaceView;
import android.view.View;
import android.view.WindowInsets;
import android.view.WindowInsetsController;
import android.view.WindowManager;
import android.widget.Button;
import android.widget.FrameLayout;
import android.widget.LinearLayout;
import android.widget.TextView;
import java.util.Locale;
import local.quietdesk.mobile.core.NativeBridge;
import local.quietdesk.mobile.storage.DeviceRecord;
import local.quietdesk.mobile.storage.DeviceRecordStore;
import org.json.JSONArray;
import org.json.JSONObject;

/**
 * Fullscreen remote desktop viewer Activity hosting SurfaceView hardware video decoding,
 * auto-reconnect HUD, and foreground/background session pause & input release.
 */
public final class SessionActivity extends Activity {
    public static final String EXTRA_RECORD_ID = "record_id";

    private DeviceRecordStore store;
    private DeviceRecord record;
    private long sessionHandle;
    private VideoSurfaceDecoder decoder;

    private FrameLayout stageLayout;
    private SurfaceView surfaceView;
    private LinearLayout topHud;
    private TextView hudTitle;
    private TextView hudMetrics;
    private LinearLayout centerOverlay;
    private TextView overlayTitle;
    private TextView overlayMessage;
    private Button retryButton;

    private int videoWidth = 1920;
    private int videoHeight = 1080;
    private double latestRttMs = -1;
    private boolean mediaCommitted;
    private boolean hudExpanded = true;
    private boolean polling;

    private final Handler uiHandler = new Handler(Looper.getMainLooper());
    private final Runnable pollTask = new Runnable() {
        @Override
        public void run() {
            if (!polling || sessionHandle == 0) {
                return;
            }
            pollEventsOnce();
            uiHandler.postDelayed(this, 16);
        }
    };

    @Override
    protected void onCreate(Bundle savedInstanceState) {
        super.onCreate(savedInstanceState);
        getWindow().addFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON);

        store = new DeviceRecordStore(this);
        String recordId = getIntent().getStringExtra(EXTRA_RECORD_ID);
        record = store.findById(recordId);
        String pairingCode = record != null ? store.secrets.loadPairingCode(record.id) : null;
        if (record == null || pairingCode == null || pairingCode.isEmpty()) {
            finish();
            return;
        }

        buildUi();
        enterImmersiveFullscreen();
        startNativeSession(pairingCode);
    }

    private void buildUi() {
        stageLayout = new FrameLayout(this) {
            @Override
            protected void onSizeChanged(int w, int h, int oldw, int oldh) {
                super.onSizeChanged(w, h, oldw, oldh);
                post(SessionActivity.this::applyAspectFitLayout);
            }
        };
        stageLayout.setBackgroundColor(Color.BLACK);

        surfaceView = new SurfaceView(this);
        stageLayout.addView(surfaceView, new FrameLayout.LayoutParams(
                FrameLayout.LayoutParams.MATCH_PARENT, FrameLayout.LayoutParams.MATCH_PARENT, Gravity.CENTER));

        surfaceView.getHolder().addCallback(new SurfaceHolder.Callback() {
            @Override
            public void surfaceCreated(SurfaceHolder holder) {
                if (sessionHandle != 0) {
                    stopDecoder();
                    decoder = new VideoSurfaceDecoder(
                            sessionHandle,
                            holder.getSurface(),
                            videoWidth,
                            videoHeight,
                            () -> runOnUiThread(() -> centerOverlay.setVisibility(View.GONE)));
                    decoder.start();
                }
            }

            @Override
            public void surfaceChanged(SurfaceHolder holder, int format, int width, int height) {}

            @Override
            public void surfaceDestroyed(SurfaceHolder holder) {
                stopDecoder();
            }
        });

        // Collapsible top HUD pill
        topHud = new LinearLayout(this);
        topHud.setOrientation(LinearLayout.HORIZONTAL);
        topHud.setGravity(Gravity.CENTER_VERTICAL);
        GradientDrawable hudBg = new GradientDrawable();
        hudBg.setColor(Color.argb(190, 22, 28, 38));
        hudBg.setCornerRadius(dp(24));
        topHud.setBackground(hudBg);
        topHud.setPadding(dp(12), dp(8), dp(12), dp(8));

        Button toggleHudBtn = new Button(this);
        toggleHudBtn.setText("≡");
        toggleHudBtn.setTextSize(TypedValue.COMPLEX_UNIT_SP, 14);
        toggleHudBtn.setOnClickListener(v -> {
            hudExpanded = !hudExpanded;
            hudTitle.setVisibility(hudExpanded ? View.VISIBLE : View.GONE);
            hudMetrics.setVisibility(hudExpanded ? View.VISIBLE : View.GONE);
        });
        topHud.addView(toggleHudBtn, new LinearLayout.LayoutParams(dp(40), dp(36)));

        LinearLayout infoCol = new LinearLayout(this);
        infoCol.setOrientation(LinearLayout.VERTICAL);
        infoCol.setPadding(dp(8), 0, dp(8), 0);

        hudTitle = new TextView(this);
        hudTitle.setText(record.displayTitle());
        hudTitle.setTextColor(Color.WHITE);
        hudTitle.setTextSize(TypedValue.COMPLEX_UNIT_SP, 13);
        hudTitle.setTypeface(Typeface.DEFAULT_BOLD);
        hudTitle.setSingleLine(true);
        infoCol.addView(hudTitle);

        hudMetrics = new TextView(this);
        hudMetrics.setText("正在握手…");
        hudMetrics.setTextColor(Color.parseColor("#CBD5E1"));
        hudMetrics.setTextSize(TypedValue.COMPLEX_UNIT_SP, 11);
        hudMetrics.setSingleLine(true);
        infoCol.addView(hudMetrics);

        topHud.addView(infoCol, new LinearLayout.LayoutParams(0, LinearLayout.LayoutParams.WRAP_CONTENT, 1f));

        Button disconnectBtn = new Button(this);
        disconnectBtn.setText("断开");
        disconnectBtn.setTextSize(TypedValue.COMPLEX_UNIT_SP, 12);
        disconnectBtn.setOnClickListener(v -> finish());
        topHud.addView(disconnectBtn);

        FrameLayout.LayoutParams hudLp = new FrameLayout.LayoutParams(
                FrameLayout.LayoutParams.MATCH_PARENT, FrameLayout.LayoutParams.WRAP_CONTENT, Gravity.TOP);
        hudLp.setMargins(dp(14), dp(24), dp(14), 0);
        stageLayout.addView(topHud, hudLp);

        // Center status / reconnect overlay
        centerOverlay = new LinearLayout(this);
        centerOverlay.setOrientation(LinearLayout.VERTICAL);
        centerOverlay.setGravity(Gravity.CENTER_HORIZONTAL);
        GradientDrawable cardBg = new GradientDrawable();
        cardBg.setColor(Color.argb(215, 16, 21, 30));
        cardBg.setCornerRadius(dp(18));
        centerOverlay.setBackground(cardBg);
        int cardPad = dp(22);
        centerOverlay.setPadding(cardPad, cardPad, cardPad, cardPad);

        overlayTitle = new TextView(this);
        overlayTitle.setText("正在建立加密连接…");
        overlayTitle.setTextColor(Color.WHITE);
        overlayTitle.setTextSize(TypedValue.COMPLEX_UNIT_SP, 16);
        overlayTitle.setTypeface(Typeface.DEFAULT_BOLD);
        overlayTitle.setGravity(Gravity.CENTER);
        centerOverlay.addView(overlayTitle);

        overlayMessage = new TextView(this);
        overlayMessage.setText(record.endpointLabel());
        overlayMessage.setTextColor(Color.parseColor("#CBD5E1"));
        overlayMessage.setTextSize(TypedValue.COMPLEX_UNIT_SP, 13);
        overlayMessage.setGravity(Gravity.CENTER);
        overlayMessage.setPadding(0, dp(8), 0, dp(14));
        centerOverlay.addView(overlayMessage);

        LinearLayout actionRow = new LinearLayout(this);
        actionRow.setOrientation(LinearLayout.HORIZONTAL);
        actionRow.setGravity(Gravity.CENTER);

        retryButton = new Button(this);
        retryButton.setText("立即重连");
        retryButton.setVisibility(View.GONE);
        retryButton.setOnClickListener(v -> sendCommandJson("{\"op\":\"retryNow\"}"));
        actionRow.addView(retryButton);

        Button exitBtn = new Button(this);
        exitBtn.setText("返回列表");
        exitBtn.setOnClickListener(v -> finish());
        actionRow.addView(exitBtn);

        centerOverlay.addView(actionRow);

        FrameLayout.LayoutParams overlayLp = new FrameLayout.LayoutParams(
                FrameLayout.LayoutParams.WRAP_CONTENT, FrameLayout.LayoutParams.WRAP_CONTENT, Gravity.CENTER);
        overlayLp.setMargins(dp(28), dp(28), dp(28), dp(28));
        stageLayout.addView(centerOverlay, overlayLp);

        setContentView(stageLayout);
    }

    private void startNativeSession(String pairingCode) {
        try {
            JSONObject cfg = new JSONObject();
            cfg.put("host", record.address);
            cfg.put("port", record.port);
            cfg.put("code", pairingCode);
            cfg.put("longestEdge", record.longestEdge);
            cfg.put("framesPerSecond", record.framesPerSecond);
            cfg.put("megabits", record.megabits);
            cfg.put("autoReconnect", true);
            cfg.put("allowUdp", !record.tcpOnly);
            cfg.put("deviceId", store.viewerDeviceId());
            cfg.put("deviceName", store.viewerDeviceName());

            sessionHandle = NativeBridge.viewerStart(cfg.toString());
            if (sessionHandle == 0) {
                showOverlay("无法启动会话", "连接配置无效，请检查地址与配对码", false);
                return;
            }
            polling = true;
            uiHandler.post(pollTask);
        } catch (Exception e) {
            showOverlay("启动异常", e.getMessage(), false);
        }
    }

    @Override
    protected void onStart() {
        super.onStart();
        if (sessionHandle != 0) {
            sendCommandJson("{\"op\":\"idle\",\"idle\":false}");
            sendCommandJson("{\"op\":\"pause\",\"paused\":false}");
        }
    }

    @Override
    protected void onStop() {
        if (sessionHandle != 0 && !isFinishing()) {
            sendCommandJson("{\"op\":\"releaseInput\"}");
            sendCommandJson("{\"op\":\"pause\",\"paused\":true}");
            sendCommandJson("{\"op\":\"idle\",\"idle\":true}");
        }
        super.onStop();
    }

    @Override
    protected void onDestroy() {
        polling = false;
        uiHandler.removeCallbacksAndMessages(null);
        stopDecoder();
        if (sessionHandle != 0) {
            NativeBridge.viewerStop(sessionHandle);
            sessionHandle = 0;
        }
        super.onDestroy();
    }

    private void pollEventsOnce() {
        String raw = NativeBridge.viewerPollEvents(sessionHandle, 32);
        if (raw == null || raw.length() <= 2) {
            return;
        }
        try {
            JSONArray events = new JSONArray(raw);
            for (int i = 0; i < events.length(); i++) {
                JSONObject ev = events.optJSONObject(i);
                if (ev == null) {
                    continue;
                }
                String kind = ev.optString("event", "");
                switch (kind) {
                    case "connected": {
                        String remoteName = ev.optString("name", "");
                        String remoteId = ev.isNull("deviceId") ? "" : ev.optString("deviceId", "");
                        videoWidth = Math.max(2, ev.optInt("width", videoWidth));
                        videoHeight = Math.max(2, ev.optInt("height", videoHeight));
                        if (decoder != null) {
                            decoder.updateDimensions(videoWidth, videoHeight);
                        }
                        if (!remoteName.isEmpty()) {
                            hudTitle.setText(remoteName);
                        }
                        store.updateConfirmedHost(record.id, remoteName, remoteId);
                        applyAspectFitLayout();
                        updateHudMetrics();
                        centerOverlay.setVisibility(View.GONE);
                        break;
                    }
                    case "stream": {
                        videoWidth = Math.max(2, ev.optInt("width", videoWidth));
                        videoHeight = Math.max(2, ev.optInt("height", videoHeight));
                        if (decoder != null) {
                            decoder.updateDimensions(videoWidth, videoHeight);
                        }
                        applyAspectFitLayout();
                        updateHudMetrics();
                        break;
                    }
                    case "mediaCommitted": {
                        mediaCommitted = true;
                        updateHudMetrics();
                        break;
                    }
                    case "rtt": {
                        latestRttMs = ev.optDouble("milliseconds", -1);
                        updateHudMetrics();
                        break;
                    }
                    case "reconnecting": {
                        int attempt = ev.optInt("attempt", 1);
                        int secs = Math.max(1, (int) Math.ceil(ev.optDouble("delaySeconds", 1.0)));
                        String reason = ev.optString("reason", "连接已中断");
                        mediaCommitted = false;
                        showOverlay("正在重连（第 " + attempt + " 次，" + secs + " 秒后重试）", reason, true);
                        break;
                    }
                    case "retryConnecting": {
                        int attempt = ev.optInt("attempt", 1);
                        showOverlay("正在尝试第 " + attempt + " 次重连…", record.endpointLabel(), false);
                        break;
                    }
                    case "ended": {
                        String reason = ev.optString("reason", "会话已结束");
                        showOverlay("连接已结束", reason, false);
                        break;
                    }
                    default:
                        break;
                }
            }
        } catch (Exception ignored) {
        }
    }

    private void updateHudMetrics() {
        String codecLabel = (decoder != null && decoder.currentCodec() == 1) ? "HEVC" : "H.264";
        String transportLabel = record.tcpOnly ? "仅 TCP" : (mediaCommitted ? "媒体流已就绪" : "TLS 控制流");
        String rttPart = latestRttMs >= 0 ? String.format(Locale.US, " · %.0f ms", latestRttMs) : "";
        hudMetrics.setText(videoWidth + "×" + videoHeight + " · " + codecLabel + " · " + transportLabel + rttPart);
    }

    private void applyAspectFitLayout() {
        int containerW = stageLayout.getWidth();
        int containerH = stageLayout.getHeight();
        if (containerW <= 0 || containerH <= 0 || videoWidth <= 0 || videoHeight <= 0) {
            return;
        }
        double scale = Math.min((double) containerW / videoWidth, (double) containerH / videoHeight);
        int targetW = Math.max(2, (int) Math.round(videoWidth * scale));
        int targetH = Math.max(2, (int) Math.round(videoHeight * scale));
        FrameLayout.LayoutParams lp = (FrameLayout.LayoutParams) surfaceView.getLayoutParams();
        if (lp.width != targetW || lp.height != targetH) {
            lp.width = targetW;
            lp.height = targetH;
            lp.gravity = Gravity.CENTER;
            surfaceView.setLayoutParams(lp);
        }
    }

    private void showOverlay(String title, String message, boolean allowRetryNow) {
        overlayTitle.setText(title);
        overlayMessage.setText(message == null ? "" : message);
        retryButton.setVisibility(allowRetryNow ? View.VISIBLE : View.GONE);
        centerOverlay.setVisibility(View.VISIBLE);
    }

    private void sendCommandJson(String json) {
        if (sessionHandle != 0) {
            NativeBridge.viewerCommand(sessionHandle, json);
        }
    }

    private void stopDecoder() {
        if (decoder != null) {
            decoder.stop();
            decoder = null;
        }
    }

    @SuppressWarnings("deprecation")
    private void enterImmersiveFullscreen() {
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) {
            WindowInsetsController controller = getWindow().getInsetsController();
            if (controller != null) {
                controller.hide(WindowInsets.Type.statusBars() | WindowInsets.Type.navigationBars());
                controller.setSystemBarsBehavior(WindowInsetsController.BEHAVIOR_SHOW_TRANSIENT_BARS_BY_SWIPE);
            }
        } else {
            getWindow().getDecorView().setSystemUiVisibility(
                    View.SYSTEM_UI_FLAG_IMMERSIVE_STICKY
                            | View.SYSTEM_UI_FLAG_FULLSCREEN
                            | View.SYSTEM_UI_FLAG_HIDE_NAVIGATION
                            | View.SYSTEM_UI_FLAG_LAYOUT_FULLSCREEN
                            | View.SYSTEM_UI_FLAG_LAYOUT_HIDE_NAVIGATION);
        }
    }

    private int dp(int value) {
        return Math.round(TypedValue.applyDimension(
                TypedValue.COMPLEX_UNIT_DIP, value, getResources().getDisplayMetrics()));
    }
}
