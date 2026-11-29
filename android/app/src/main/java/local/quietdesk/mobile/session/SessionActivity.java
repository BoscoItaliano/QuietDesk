package local.quietdesk.mobile.session;

import android.app.Activity;
import android.app.AlertDialog;
import android.content.ClipData;
import android.content.ClipboardManager;
import android.content.Context;
import android.content.Intent;
import android.database.Cursor;
import android.graphics.Color;
import android.graphics.Typeface;
import android.graphics.drawable.GradientDrawable;
import android.net.ConnectivityManager;
import android.net.Network;
import android.net.Uri;
import android.os.Build;
import android.os.Bundle;
import android.os.Handler;
import android.os.Looper;
import android.provider.OpenableColumns;
import android.text.Editable;
import android.text.InputType;
import android.text.TextWatcher;
import android.util.TypedValue;
import android.view.Gravity;
import android.view.KeyEvent;
import android.view.MotionEvent;
import android.view.SurfaceHolder;
import android.view.SurfaceView;
import android.view.View;
import android.view.WindowInsets;
import android.view.WindowInsetsController;
import android.view.WindowManager;
import android.view.inputmethod.BaseInputConnection;
import android.view.inputmethod.EditorInfo;
import android.view.inputmethod.InputMethodManager;
import android.widget.Button;
import android.widget.CheckBox;
import android.widget.EditText;
import android.widget.FrameLayout;
import android.widget.HorizontalScrollView;
import android.widget.LinearLayout;
import android.widget.TextView;
import android.widget.Toast;
import java.io.File;
import java.io.FileOutputStream;
import java.io.InputStream;
import java.util.ArrayList;
import java.util.List;
import java.util.Locale;
import local.quietdesk.mobile.core.NativeBridge;
import local.quietdesk.mobile.storage.DeviceRecord;
import local.quietdesk.mobile.storage.DeviceRecordStore;
import local.quietdesk.mobile.storage.RelayNodeStore;
import org.json.JSONArray;
import org.json.JSONObject;

/**
 * Fullscreen remote desktop viewer Activity hosting SurfaceView hardware video decoding,
 * dual touch modes (Trackpad + Direct Touch), local instant CursorShape overlay,
 * sticky modifier & special-key bar, IME `typeTextV1` routing, Opus 48 kHz audio playout,
 * multi-display switching, session effects/unlock, and on-demand clipboard/file transfer.
 */
public final class SessionActivity extends Activity implements TouchInputController.Callback {
    public static final String EXTRA_RECORD_ID = "record_id";

    private static volatile int activeSessionCount = 0;
    private static volatile long lastSessionEndedElapsedMs = 0L;

    public static boolean isAnySessionActive() {
        return activeSessionCount > 0;
    }

    public static long lastSessionEndedElapsedMs() {
        return lastSessionEndedElapsedMs;
    }
    private static final String IME_SENTINEL = "\u200B";
    private static final int REQ_PICK_SEND_FILES = 401;

    private static final long FLAG_CONTROL = (1L << 18) | 0x01L;
    private static final long FLAG_SHIFT = (1L << 17) | 0x02L;
    private static final long FLAG_OPTION = (1L << 19) | 0x20L;
    private static final long FLAG_COMMAND = (1L << 20) | 0x08L;

    private static final class DisplayItem {
        final long id;
        final String name;
        final int width;
        final int height;
        final boolean isMain;

        DisplayItem(long id, String name, int width, int height, boolean isMain) {
            this.id = id;
            this.name = name;
            this.width = width;
            this.height = height;
            this.isMain = isMain;
        }
    }

    private DeviceRecordStore store;
    private DeviceRecord record;
    private long sessionHandle;
    private VideoSurfaceDecoder decoder;
    private AudioTrackPlayer audioPlayer;
    private TouchInputController touchController;

    private FrameLayout stageLayout;
    private FrameLayout zoomContainer;
    private SurfaceView surfaceView;
    private CursorOverlayView cursorView;
    private EditText hiddenImeInput;

    private LinearLayout topHud;
    private TextView hudTitle;
    private TextView hudMetrics;
    private Button audioBtn;
    private Button toolsBtn;
    private LinearLayout bottomToolbar;
    private Button modeBtn;
    private Button zoomResetBtn;
    private Button viewOnlyBtn;
    private Button inputSourceBtn;
    private Button cmdModBtn;
    private Button ctrlModBtn;
    private Button optModBtn;
    private Button shiftModBtn;

    private LinearLayout centerOverlay;
    private TextView overlayTitle;
    private TextView overlayMessage;
    private Button retryButton;

    private int videoWidth = 1920;
    private int videoHeight = 1080;
    private long appliedLongestEdge = 1920;
    private long appliedFps = 60;
    private long appliedMbps = 12;
    private double latestRttMs = -1;
    private boolean connected;
    private boolean hostCanControl;
    private boolean viewOnly;
    private boolean supportsLiveSettings;
    private boolean supportsRelativeMouse;
    private boolean supportsTypeText;
    private boolean supportsInputActions;
    private boolean supportsRemoteAudio;
    private boolean remoteAudioEnabled;
    private boolean supportsClipboardSync;
    private boolean supportsSessionEffects;
    private boolean supportsSessionLock;
    private boolean supportsDisplayDimming;
    private boolean builtInDisplayDimmable;
    private boolean supportsSessionUnlock;
    private boolean remoteScreenLocked;
    private boolean supportsDesktopActions;
    private boolean effectMuted;
    private boolean effectPrivacy;
    private boolean effectLockOnDisconnect;
    private boolean effectDimBuiltIn;
    private String remoteClipboardKind = "";
    private String relayPathStatus = "";
    private ConnectivityManager.NetworkCallback networkCallback;
    private String activeNetworkKey = "";
    private final List<DisplayItem> remoteDisplays = new ArrayList<>();
    private long selectedDisplayId = -1;
    private boolean mediaCommitted;
    private long lastCursorImageSeq = -1;
    private boolean hudExpanded = true;
    private boolean updatingImeText;
    private boolean polling;

    // 0 = off, 1 = one-shot, 2 = locked
    private int stickyCmd;
    private int stickyCtrl;
    private int stickyOpt;
    private int stickyShift;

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

        activeSessionCount++;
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

            @Override
            public boolean onTouchEvent(MotionEvent event) {
                return touchController != null && touchController.onTouchEvent(event);
            }

            @Override
            public boolean onGenericMotionEvent(MotionEvent event) {
                return (touchController != null && touchController.onGenericMotionEvent(event))
                        || super.onGenericMotionEvent(event);
            }
        };
        stageLayout.setBackgroundColor(Color.BLACK);
        stageLayout.setFocusable(true);
        stageLayout.setFocusableInTouchMode(true);

        zoomContainer = new FrameLayout(this);
        stageLayout.addView(zoomContainer, new FrameLayout.LayoutParams(
                FrameLayout.LayoutParams.MATCH_PARENT, FrameLayout.LayoutParams.MATCH_PARENT));

        surfaceView = new SurfaceView(this);
        zoomContainer.addView(surfaceView, new FrameLayout.LayoutParams(
                FrameLayout.LayoutParams.MATCH_PARENT, FrameLayout.LayoutParams.MATCH_PARENT, Gravity.CENTER));

        cursorView = new CursorOverlayView(this);
        zoomContainer.addView(cursorView, new FrameLayout.LayoutParams(
                FrameLayout.LayoutParams.MATCH_PARENT, FrameLayout.LayoutParams.MATCH_PARENT, Gravity.CENTER));

        touchController = new TouchInputController(this, stageLayout, zoomContainer, cursorView, this);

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

        setupHiddenImeField();
        buildTopHud();
        buildBottomToolbar();
        buildCenterOverlay();

        setContentView(stageLayout);
    }

    private void setupHiddenImeField() {
        hiddenImeInput = new EditText(this);
        hiddenImeInput.setImeOptions(EditorInfo.IME_FLAG_NO_FULLSCREEN | EditorInfo.IME_FLAG_NO_EXTRACT_UI | EditorInfo.IME_ACTION_NONE);
        hiddenImeInput.setInputType(InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_FLAG_NO_SUGGESTIONS);
        hiddenImeInput.setText(IME_SENTINEL);
        hiddenImeInput.setSelection(IME_SENTINEL.length());
        hiddenImeInput.setAlpha(0f);
        FrameLayout.LayoutParams imeLp = new FrameLayout.LayoutParams(dp(2), dp(2), Gravity.TOP | Gravity.START);
        stageLayout.addView(hiddenImeInput, imeLp);

        hiddenImeInput.setOnKeyListener((v, keyCode, event) -> {
            if (keyCode == KeyEvent.KEYCODE_DEL && event.getAction() == KeyEvent.ACTION_DOWN) {
                sendMacKeyTap(0x33, 0L);
                return true;
            }
            if (keyCode == KeyEvent.KEYCODE_ENTER && event.getAction() == KeyEvent.ACTION_DOWN) {
                sendMacKeyTap(0x24, 0L);
                return true;
            }
            return false;
        });

        hiddenImeInput.addTextChangedListener(new TextWatcher() {
            @Override
            public void beforeTextChanged(CharSequence s, int start, int count, int after) {}

            @Override
            public void onTextChanged(CharSequence s, int start, int before, int count) {}

            @Override
            public void afterTextChanged(Editable s) {
                if (updatingImeText) {
                    return;
                }
                if (BaseInputConnection.getComposingSpanStart(s) != -1) {
                    return;
                }
                String raw = s.toString();
                if (raw.isEmpty()) {
                    sendMacKeyTap(0x33, 0L);
                    resetImeSentinel();
                    return;
                }
                String committed = raw.replace(IME_SENTINEL, "");
                if (committed.isEmpty()) {
                    return;
                }
                resetImeSentinel();
                handleCommittedImeText(committed, false);
            }
        });
    }

    private void resetImeSentinel() {
        updatingImeText = true;
        hiddenImeInput.setText(IME_SENTINEL);
        hiddenImeInput.setSelection(IME_SENTINEL.length());
        updatingImeText = false;
    }

    private void buildTopHud() {
        topHud = new LinearLayout(this);
        topHud.setOrientation(LinearLayout.HORIZONTAL);
        topHud.setGravity(Gravity.CENTER_VERTICAL);
        GradientDrawable hudBg = new GradientDrawable();
        hudBg.setColor(Color.argb(190, 22, 28, 38));
        hudBg.setCornerRadius(dp(24));
        topHud.setBackground(hudBg);
        topHud.setPadding(dp(10), dp(6), dp(10), dp(6));

        Button toggleHudBtn = new Button(this);
        toggleHudBtn.setText("≡");
        toggleHudBtn.setTextSize(TypedValue.COMPLEX_UNIT_SP, 13);
        toggleHudBtn.setOnClickListener(v -> {
            hudExpanded = !hudExpanded;
            hudTitle.setVisibility(hudExpanded ? View.VISIBLE : View.GONE);
            hudMetrics.setVisibility(hudExpanded ? View.VISIBLE : View.GONE);
            bottomToolbar.setVisibility(hudExpanded && connected ? View.VISIBLE : View.GONE);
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

        audioBtn = smallBarButton("声音", v -> toggleRemoteAudio());
        audioBtn.setVisibility(View.GONE);
        topHud.addView(audioBtn);

        toolsBtn = smallBarButton("控制", v -> showSessionToolsDialog());
        toolsBtn.setVisibility(View.GONE);
        topHud.addView(toolsBtn);

        Button disconnectBtn = smallBarButton("断开", v -> finish());
        topHud.addView(disconnectBtn);

        FrameLayout.LayoutParams hudLp = new FrameLayout.LayoutParams(
                FrameLayout.LayoutParams.MATCH_PARENT, FrameLayout.LayoutParams.WRAP_CONTENT, Gravity.TOP);
        hudLp.setMargins(dp(12), dp(20), dp(12), 0);
        stageLayout.addView(topHud, hudLp);
    }

    private void buildBottomToolbar() {
        bottomToolbar = new LinearLayout(this);
        bottomToolbar.setOrientation(LinearLayout.VERTICAL);
        GradientDrawable barBg = new GradientDrawable();
        barBg.setColor(Color.argb(205, 18, 24, 34));
        barBg.setCornerRadius(dp(16));
        bottomToolbar.setBackground(barBg);
        int p = dp(8);
        bottomToolbar.setPadding(p, p, p, p);
        bottomToolbar.setVisibility(View.GONE);

        LinearLayout row1 = new LinearLayout(this);
        row1.setOrientation(LinearLayout.HORIZONTAL);
        row1.setGravity(Gravity.CENTER_VERTICAL);

        modeBtn = smallBarButton("触控板", v -> {
            int next = touchController.getTouchMode() == TouchInputController.MODE_TRACKPAD
                    ? TouchInputController.MODE_DIRECT_TOUCH
                    : TouchInputController.MODE_TRACKPAD;
            touchController.setTouchMode(next);
            modeBtn.setText(next == TouchInputController.MODE_TRACKPAD ? "触控板" : "触屏");
        });
        row1.addView(modeBtn);

        zoomResetBtn = smallBarButton("1.0×", v -> touchController.resetZoom());
        zoomResetBtn.setVisibility(View.GONE);
        row1.addView(zoomResetBtn);

        viewOnlyBtn = smallBarButton("可控", v -> {
            viewOnly = !viewOnly;
            if (viewOnly) {
                sendCommandJson("{\"op\":\"releaseInput\"}");
                clearAllStickyModifiers();
            }
            viewOnlyBtn.setText(viewOnly ? "仅观看" : "可控");
            cursorView.setCursorVisible(canInjectControl());
        });
        row1.addView(viewOnlyBtn);

        inputSourceBtn = smallBarButton("中/英", v -> sendCommandJson("{\"op\":\"inputAction\",\"action\":\"switchInputSource\"}"));
        inputSourceBtn.setVisibility(View.GONE);
        row1.addView(inputSourceBtn);

        Button pwdBtn = smallBarButton("键入密码", v -> showSecurePasswordDialog());
        row1.addView(pwdBtn);

        View spacer = new View(this);
        row1.addView(spacer, new LinearLayout.LayoutParams(0, 1, 1f));

        Button kbBtn = smallBarButton("软键盘", v -> toggleSoftKeyboard());
        row1.addView(kbBtn);

        bottomToolbar.addView(row1);

        HorizontalScrollView keyScroll = new HorizontalScrollView(this);
        keyScroll.setHorizontalScrollBarEnabled(false);
        LinearLayout keyRow = new LinearLayout(this);
        keyRow.setOrientation(LinearLayout.HORIZONTAL);
        keyRow.setPadding(0, dp(6), 0, 0);

        cmdModBtn = smallBarButton("⌘", v -> { stickyCmd = (stickyCmd + 1) % 3; refreshModifierPills(); });
        ctrlModBtn = smallBarButton("⌃", v -> { stickyCtrl = (stickyCtrl + 1) % 3; refreshModifierPills(); });
        optModBtn = smallBarButton("⌥", v -> { stickyOpt = (stickyOpt + 1) % 3; refreshModifierPills(); });
        shiftModBtn = smallBarButton("⇧", v -> { stickyShift = (stickyShift + 1) % 3; refreshModifierPills(); });
        keyRow.addView(cmdModBtn);
        keyRow.addView(ctrlModBtn);
        keyRow.addView(optModBtn);
        keyRow.addView(shiftModBtn);
        refreshModifierPills();

        Object[][] quickKeys = new Object[][] {
            {"Esc", 0x35}, {"Tab", 0x30}, {"←", 0x7B}, {"↓", 0x7D}, {"↑", 0x7E}, {"→", 0x7C},
            {"⌫", 0x33}, {"⏎", 0x24}, {"Space", 0x31}, {"Home", 0x73}, {"End", 0x77},
            {"PgUp", 0x74}, {"PgDn", 0x79},
            {"F1", 0x7A}, {"F2", 0x78}, {"F3", 0x63}, {"F4", 0x76}, {"F5", 0x60}, {"F6", 0x61},
            {"F7", 0x62}, {"F8", 0x64}, {"F9", 0x65}, {"F10", 0x6D}, {"F11", 0x67}, {"F12", 0x6F}
        };
        for (Object[] item : quickKeys) {
            final String label = (String) item[0];
            final int macCode = (Integer) item[1];
            keyRow.addView(smallBarButton(label, v -> sendMacKeyTap(macCode, activeModifierFlags())));
        }

        keyScroll.addView(keyRow);
        bottomToolbar.addView(keyScroll);

        FrameLayout.LayoutParams barLp = new FrameLayout.LayoutParams(
                FrameLayout.LayoutParams.MATCH_PARENT, FrameLayout.LayoutParams.WRAP_CONTENT, Gravity.BOTTOM);
        barLp.setMargins(dp(10), 0, dp(10), dp(14));
        stageLayout.addView(bottomToolbar, barLp);
    }

    private Button smallBarButton(String label, View.OnClickListener onClick) {
        Button b = new Button(this);
        b.setText(label);
        b.setAllCaps(false);
        b.setTextSize(TypedValue.COMPLEX_UNIT_SP, 11);
        b.setMinimumWidth(dp(42));
        b.setMinWidth(dp(42));
        b.setMinimumHeight(dp(34));
        b.setMinHeight(dp(34));
        b.setPadding(dp(8), dp(4), dp(8), dp(4));
        b.setOnClickListener(onClick);
        return b;
    }

    private void refreshModifierPills() {
        styleModButton(cmdModBtn, "⌘", stickyCmd);
        styleModButton(ctrlModBtn, "⌃", stickyCtrl);
        styleModButton(optModBtn, "⌥", stickyOpt);
        styleModButton(shiftModBtn, "⇧", stickyShift);
    }

    private void styleModButton(Button btn, String label, int state) {
        btn.setText(state == 2 ? label + "•" : label);
        btn.setTextColor(state == 0 ? Color.BLACK : Color.WHITE);
        if (state == 0) {
            btn.getBackground().clearColorFilter();
        } else {
            GradientDrawable bg = new GradientDrawable();
            bg.setCornerRadius(dp(6));
            bg.setColor(state == 2 ? Color.parseColor("#EA580C") : Color.parseColor("#2563EB"));
            btn.setBackground(bg);
        }
    }

    private void buildCenterOverlay() {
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
    }

    private void startNativeSession(String pairingCode) {
        try {
            appliedLongestEdge = record.longestEdge;
            appliedFps = record.framesPerSecond;
            appliedMbps = record.megabits;

            File clipStorage = new File(getFilesDir(), "session_clipboard");
            if (!clipStorage.exists()) {
                clipStorage.mkdirs();
            }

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
            cfg.put("storageDir", clipStorage.getAbsolutePath());

            if (record.relayStrategy != null && !"direct".equals(record.relayStrategy)) {
                cfg.put("relayStrategy", record.relayStrategy);
                cfg.put("relayEndpoint", record.relayEndpoint);
                cfg.put("relayDeviceId", record.relayDeviceId);
                String relayKey = store.relays.loadAccessKey(record.relayEndpoint);
                if (relayKey != null && !relayKey.isEmpty()) {
                    cfg.put("relayAccessKey", relayKey);
                }
                RelayNodeStore.RelayNode node = store.relays.find(record.relayEndpoint);
                if (node != null) {
                    cfg.put("relayPeerAssist", node.peerAssist);
                    if (!node.pinnedCertBase64.isEmpty()) {
                        cfg.put("relayPinnedCert", node.pinnedCertBase64);
                    }
                }
            }

            sessionHandle = NativeBridge.viewerStart(cfg.toString());
            if (sessionHandle == 0) {
                showOverlay("无法启动会话", "连接配置或中继密钥无效，请检查地址与配对码", false);
                return;
            }
            registerNetworkHandoffMonitor();
            polling = true;
            uiHandler.post(pollTask);
        } catch (Exception e) {
            showOverlay("启动异常", e.getMessage(), false);
        }
    }

    // MARK: - Hardware Key Events & IME Routing

    @Override
    public boolean dispatchKeyEvent(KeyEvent event) {
        int keyCode = event.getKeyCode();
        if (keyCode == KeyEvent.KEYCODE_VOLUME_UP
                || keyCode == KeyEvent.KEYCODE_VOLUME_DOWN
                || keyCode == KeyEvent.KEYCODE_VOLUME_MUTE) {
            return super.dispatchKeyEvent(event);
        }
        if (keyCode == KeyEvent.KEYCODE_ESCAPE && event.getAction() == KeyEvent.ACTION_DOWN) {
            touchController.releasePointerCaptureIfHeld();
        }
        if (canInjectControl() && event.getDeviceId() > 0) {
            boolean down = event.getAction() == KeyEvent.ACTION_DOWN;
            if (down || event.getAction() == KeyEvent.ACTION_UP) {
                try {
                    JSONObject cmd = new JSONObject();
                    cmd.put("op", "androidKey");
                    cmd.put("keyCode", keyCode);
                    cmd.put("down", down);
                    cmd.put("repeat", event.getRepeatCount() > 0);
                    cmd.put("metaState", event.getMetaState());
                    cmd.put("stickyFlags", activeModifierFlags());
                    if (NativeBridge.viewerCommand(sessionHandle, cmd.toString()) == 0) {
                        if (!down) {
                            consumeOneShotModifiers();
                        }
                        return true;
                    }
                } catch (Exception ignored) {
                }
            }
        }
        return super.dispatchKeyEvent(event);
    }

    private void handleCommittedImeText(String text, boolean submitReturn) {
        if (!canInjectControl() || text == null || text.isEmpty()) {
            return;
        }
        boolean hasNonShiftSticky = stickyCmd != 0 || stickyCtrl != 0 || stickyOpt != 0;
        boolean singleAscii = text.length() == 1 && text.charAt(0) < 128;

        try {
            if (supportsTypeText && (!singleAscii || (!hasNonShiftSticky && submitReturn))) {
                JSONObject cmd = new JSONObject();
                cmd.put("op", "typeText");
                cmd.put("text", text);
                cmd.put("submitReturn", submitReturn);
                NativeBridge.viewerCommand(sessionHandle, cmd.toString());
                consumeOneShotModifiers();
                return;
            }
            JSONObject cmd = new JSONObject();
            cmd.put("op", "asciiText");
            cmd.put("text", text);
            cmd.put("stickyFlags", activeModifierFlags());
            NativeBridge.viewerCommand(sessionHandle, cmd.toString());
            if (submitReturn) {
                sendMacKeyTap(0x24, 0L);
            }
            consumeOneShotModifiers();
        } catch (Exception ignored) {
        }
    }

    private void sendMacKeyTap(int macKeyCode, long flags) {
        if (!canInjectControl()) {
            return;
        }
        try {
            JSONObject down = new JSONObject();
            down.put("op", "macKey");
            down.put("keyCode", macKeyCode);
            down.put("down", true);
            down.put("repeat", false);
            down.put("flags", flags);
            NativeBridge.viewerCommand(sessionHandle, down.toString());

            JSONObject up = new JSONObject();
            up.put("op", "macKey");
            up.put("keyCode", macKeyCode);
            up.put("down", false);
            up.put("repeat", false);
            up.put("flags", flags);
            NativeBridge.viewerCommand(sessionHandle, up.toString());
            consumeOneShotModifiers();
        } catch (Exception ignored) {
        }
    }

    private void toggleSoftKeyboard() {
        InputMethodManager imm = (InputMethodManager) getSystemService(Context.INPUT_METHOD_SERVICE);
        if (imm == null) {
            return;
        }
        hiddenImeInput.requestFocus();
        imm.toggleSoftInput(InputMethodManager.SHOW_FORCED, 0);
    }

    private void showSecurePasswordDialog() {
        LinearLayout box = new LinearLayout(this);
        box.setOrientation(LinearLayout.VERTICAL);
        int pad = dp(18);
        box.setPadding(pad, dp(12), pad, dp(4));

        final EditText pwdInput = new EditText(this);
        pwdInput.setHint("输入模拟键入内容（不写入剪贴板）");
        pwdInput.setInputType(InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_VARIATION_PASSWORD);
        pwdInput.setSingleLine(true);
        box.addView(pwdInput);

        final CheckBox enterBox = new CheckBox(this);
        enterBox.setText("键入完成后自动按下回车（Return）");
        enterBox.setChecked(true);
        box.addView(enterBox);

        new AlertDialog.Builder(this)
                .setTitle("安全模拟键入")
                .setView(box)
                .setPositiveButton("立即键入", (d, w) -> {
                    String secret = pwdInput.getText().toString();
                    pwdInput.setText("");
                    if (!secret.isEmpty()) {
                        handleCommittedImeText(secret, enterBox.isChecked());
                    }
                })
                .setNegativeButton("取消", null)
                .show();
    }

    // MARK: - TouchInputController.Callback

    @Override
    public long sessionHandle() {
        return sessionHandle;
    }

    @Override
    public boolean canInjectControl() {
        return connected && hostCanControl && !viewOnly;
    }

    @Override
    public long activeModifierFlags() {
        long flags = 0L;
        if (stickyCmd != 0) flags |= FLAG_COMMAND;
        if (stickyCtrl != 0) flags |= FLAG_CONTROL;
        if (stickyOpt != 0) flags |= FLAG_OPTION;
        if (stickyShift != 0) flags |= FLAG_SHIFT;
        return flags;
    }

    @Override
    public void consumeOneShotModifiers() {
        boolean changed = false;
        if (stickyCmd == 1) { stickyCmd = 0; changed = true; }
        if (stickyCtrl == 1) { stickyCtrl = 0; changed = true; }
        if (stickyOpt == 1) { stickyOpt = 0; changed = true; }
        if (stickyShift == 1) { stickyShift = 0; changed = true; }
        if (changed) {
            runOnUiThread(this::refreshModifierPills);
        }
    }

    private void clearAllStickyModifiers() {
        stickyCmd = 0;
        stickyCtrl = 0;
        stickyOpt = 0;
        stickyShift = 0;
        refreshModifierPills();
    }

    @Override
    public int remoteWidth() {
        return videoWidth;
    }

    @Override
    public int remoteHeight() {
        return videoHeight;
    }

    @Override
    public boolean supportsRelativeMouse() {
        return supportsRelativeMouse;
    }

    @Override
    public void onZoomChanged(float scale) {
        if (scale > 1.02f) {
            zoomResetBtn.setText(String.format(Locale.US, "%.1f×重置", scale));
            zoomResetBtn.setVisibility(View.VISIBLE);
        } else {
            zoomResetBtn.setVisibility(View.GONE);
        }
    }

    // MARK: - Lifecycle & Event Polling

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
        touchController.releasePointerCaptureIfHeld();
        clearAllStickyModifiers();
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
        unregisterNetworkHandoffMonitor();
        stopAudioPlayer();
        stopDecoder();
        if (sessionHandle != 0) {
            NativeBridge.viewerStop(sessionHandle);
            sessionHandle = 0;
        }
        if (activeSessionCount > 0) {
            activeSessionCount--;
        }
        lastSessionEndedElapsedMs = android.os.SystemClock.elapsedRealtime();
        super.onDestroy();
    }

    private void registerNetworkHandoffMonitor() {
        ConnectivityManager cm = (ConnectivityManager) getSystemService(Context.CONNECTIVITY_SERVICE);
        if (cm == null || networkCallback != null) {
            return;
        }
        networkCallback = new ConnectivityManager.NetworkCallback() {
            @Override
            public void onAvailable(Network network) {
                String nextKey = network.toString();
                if (!activeNetworkKey.isEmpty() && !activeNetworkKey.equals(nextKey) && sessionHandle != 0) {
                    uiHandler.post(() -> sendCommandJson("{\"op\":\"networkChanged\"}"));
                }
                activeNetworkKey = nextKey;
            }
        };
        try {
            cm.registerDefaultNetworkCallback(networkCallback);
        } catch (Exception ignored) {
            networkCallback = null;
        }
    }

    private void unregisterNetworkHandoffMonitor() {
        ConnectivityManager cm = (ConnectivityManager) getSystemService(Context.CONNECTIVITY_SERVICE);
        if (cm != null && networkCallback != null) {
            try {
                cm.unregisterNetworkCallback(networkCallback);
            } catch (Exception ignored) {
            }
            networkCallback = null;
        }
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
                        connected = true;
                        hostCanControl = ev.optBoolean("canControl", false);
                        supportsLiveSettings = ev.optBoolean("liveSettings", false);
                        supportsRelativeMouse = ev.optBoolean("relativeMouse", false);
                        supportsTypeText = ev.optBoolean("typeText", false);
                        supportsInputActions = ev.optBoolean("inputActions", false);
                        supportsRemoteAudio = ev.optBoolean("remoteAudio", false);
                        supportsClipboardSync = ev.optBoolean("clipboardSync", false);
                        supportsSessionEffects = ev.optBoolean("sessionEffects", false);
                        supportsSessionLock = ev.optBoolean("sessionLock", false);
                        supportsDisplayDimming = ev.optBoolean("displayDimming", false);
                        builtInDisplayDimmable = ev.optBoolean("builtInDisplayDimmable", false);
                        supportsSessionUnlock = ev.optBoolean("sessionUnlock", false);
                        remoteScreenLocked = ev.optBoolean("screenLocked", false);
                        supportsDesktopActions = ev.optBoolean("desktopActions", false);
                        appliedLongestEdge = ev.optLong("longestEdge", appliedLongestEdge);
                        appliedFps = ev.optLong("framesPerSecond", appliedFps);
                        appliedMbps = ev.optLong("megabits", appliedMbps);
                        String remoteName = ev.optString("name", "");
                        String remoteId = ev.isNull("deviceId") ? "" : ev.optString("deviceId", "");
                        videoWidth = Math.max(2, ev.optInt("width", videoWidth));
                        videoHeight = Math.max(2, ev.optInt("height", videoHeight));
                        cursorView.setRemoteDimensions(videoWidth, videoHeight);
                        cursorView.setCursorVisible(canInjectControl());
                        if (decoder != null) {
                            decoder.updateDimensions(videoWidth, videoHeight);
                        }
                        if (!remoteName.isEmpty()) {
                            hudTitle.setText(remoteName);
                        }
                        audioBtn.setVisibility(supportsRemoteAudio ? View.VISIBLE : View.GONE);
                        audioBtn.setText(remoteAudioEnabled ? "音频开" : "声音");
                        toolsBtn.setVisibility(View.VISIBLE);
                        inputSourceBtn.setVisibility(supportsInputActions ? View.VISIBLE : View.GONE);
                        bottomToolbar.setVisibility(hudExpanded ? View.VISIBLE : View.GONE);
                        store.updateConfirmedHost(record.id, remoteName, remoteId);
                        applyAspectFitLayout();
                        updateHudMetrics();
                        centerOverlay.setVisibility(View.GONE);
                        break;
                    }
                    case "control": {
                        hostCanControl = ev.optBoolean("canControl", false);
                        cursorView.setCursorVisible(canInjectControl());
                        break;
                    }
                    case "cursor": {
                        long seq = ev.optLong("imageSeq", 0L);
                        if (seq != lastCursorImageSeq) {
                            lastCursorImageSeq = seq;
                            byte[] png = ev.optBoolean("hasImage", false)
                                    ? NativeBridge.viewerGetCursorPng(sessionHandle)
                                    : null;
                            cursorView.updateShape(
                                    png,
                                    ev.optDouble("logicalWidth", 16.0),
                                    ev.optDouble("logicalHeight", 24.0),
                                    ev.optDouble("hotSpotX", 0.0),
                                    ev.optDouble("hotSpotY", 0.0));
                        }
                        if (touchController.getTouchMode() == TouchInputController.MODE_DIRECT_TOUCH
                                && ev.optBoolean("inDisplay", false)) {
                            cursorView.setCursorPosition(ev.optDouble("x", 0.5), ev.optDouble("y", 0.5));
                        }
                        break;
                    }
                    case "typeTextResult": {
                        String err = ev.isNull("error") ? null : ev.optString("error", null);
                        if (err != null && !err.isEmpty()) {
                            Toast.makeText(this, "模拟键入提示：" + err, Toast.LENGTH_SHORT).show();
                        }
                        break;
                    }
                    case "stream": {
                        videoWidth = Math.max(2, ev.optInt("width", videoWidth));
                        videoHeight = Math.max(2, ev.optInt("height", videoHeight));
                        appliedLongestEdge = ev.optLong("longestEdge", appliedLongestEdge);
                        appliedFps = ev.optLong("framesPerSecond", appliedFps);
                        appliedMbps = ev.optLong("megabits", appliedMbps);
                        cursorView.setRemoteDimensions(videoWidth, videoHeight);
                        if (decoder != null) {
                            decoder.updateDimensions(videoWidth, videoHeight);
                        }
                        String err = ev.isNull("error") ? null : ev.optString("error", null);
                        if (err != null && !err.isEmpty()) {
                            Toast.makeText(this, "画质调整提示：" + err, Toast.LENGTH_SHORT).show();
                        }
                        applyAspectFitLayout();
                        updateHudMetrics();
                        break;
                    }
                    case "displays": {
                        remoteDisplays.clear();
                        JSONArray arr = ev.optJSONArray("displays");
                        if (arr != null) {
                            for (int d = 0; d < arr.length(); d++) {
                                JSONObject obj = arr.optJSONObject(d);
                                if (obj != null) {
                                    remoteDisplays.add(new DisplayItem(
                                            obj.optLong("id", 0L),
                                            obj.optString("name", "显示器"),
                                            obj.optInt("width", 0),
                                            obj.optInt("height", 0),
                                            obj.optBoolean("isMain", false)));
                                }
                            }
                        }
                        if (!ev.isNull("selected")) {
                            selectedDisplayId = ev.optLong("selected", selectedDisplayId);
                        }
                        String err = ev.isNull("error") ? null : ev.optString("error", null);
                        if (err != null && !err.isEmpty()) {
                            Toast.makeText(this, "显示器切换失败：" + err, Toast.LENGTH_SHORT).show();
                        }
                        break;
                    }
                    case "audio": {
                        remoteAudioEnabled = ev.optBoolean("enabled", false);
                        audioBtn.setText(remoteAudioEnabled ? "音频开" : "声音");
                        if (remoteAudioEnabled) {
                            startAudioPlayer();
                        } else {
                            stopAudioPlayer();
                        }
                        String err = ev.isNull("error") ? null : ev.optString("error", null);
                        if (err != null && !err.isEmpty()) {
                            Toast.makeText(this, "音频提示：" + err, Toast.LENGTH_SHORT).show();
                        }
                        updateHudMetrics();
                        break;
                    }
                    case "sessionEffects": {
                        effectMuted = ev.optBoolean("muted", false);
                        effectPrivacy = ev.optBoolean("privacy", false);
                        effectLockOnDisconnect = ev.optBoolean("lockOnDisconnect", false);
                        effectDimBuiltIn = ev.optBoolean("dimBuiltInDisplay", false);
                        String err = ev.isNull("error") ? null : ev.optString("error", null);
                        if (err != null && !err.isEmpty()) {
                            Toast.makeText(this, "主机模式提示：" + err, Toast.LENGTH_SHORT).show();
                        }
                        break;
                    }
                    case "sessionUnlock": {
                        String outcome = ev.optString("outcome", "");
                        String err = ev.isNull("error") ? null : ev.optString("error", null);
                        if ("unlocked".equals(outcome) || "notLocked".equals(outcome)) {
                            remoteScreenLocked = false;
                            Toast.makeText(this, "远端屏幕已解锁", Toast.LENGTH_SHORT).show();
                        } else if (err != null && !err.isEmpty()) {
                            Toast.makeText(this, "解锁未完成：" + err, Toast.LENGTH_SHORT).show();
                        }
                        break;
                    }
                    case "desktopAction": {
                        String err = ev.isNull("error") ? null : ev.optString("error", null);
                        if (err != null && !err.isEmpty()) {
                            Toast.makeText(this, "桌面动作失败：" + err, Toast.LENGTH_SHORT).show();
                        }
                        break;
                    }
                    case "clipboardManifest": {
                        remoteClipboardKind = ev.optString("kind", "");
                        break;
                    }
                    case "clipboardText": {
                        String text = ev.optString("text", "");
                        ClipboardManager cm = (ClipboardManager) getSystemService(Context.CLIPBOARD_SERVICE);
                        if (cm != null && !text.isEmpty()) {
                            cm.setPrimaryClip(ClipData.newPlainText("QuietDesk", text));
                            Toast.makeText(this, "已拉取远端文本到本机剪贴板（" + text.length() + " 字）", Toast.LENGTH_SHORT).show();
                        }
                        break;
                    }
                    case "clipboardPng": {
                        byte[] png = NativeBridge.viewerPopReceivedPng(sessionHandle);
                        if (png != null && png.length > 0) {
                            File outDir = receivedDownloadsDir();
                            File outFile = new File(outDir, "clipboard-" + System.currentTimeMillis() + ".png");
                            try (FileOutputStream fos = new FileOutputStream(outFile)) {
                                fos.write(png);
                                Toast.makeText(this, "已接收剪贴板图片：" + outFile.getName(), Toast.LENGTH_SHORT).show();
                            } catch (Exception ignored) {
                            }
                        }
                        break;
                    }
                    case "fileOffer": {
                        showIncomingFileOfferDialog(ev);
                        break;
                    }
                    case "filesReceived": {
                        boolean ok = ev.optBoolean("success", false);
                        JSONArray paths = ev.optJSONArray("paths");
                        int count = paths != null ? paths.length() : 0;
                        Toast.makeText(
                                this,
                                ok ? ("已接收并保存 " + count + " 个文件") : "接收文件保存时部分失败",
                                Toast.LENGTH_LONG).show();
                        break;
                    }
                    case "mediaCommitted": {
                        mediaCommitted = true;
                        updateHudMetrics();
                        break;
                    }
                    case "relayPath": {
                        String st = ev.optString("state", "");
                        switch (st) {
                            case "directHost":
                                relayPathStatus = "打洞直连(LAN)";
                                break;
                            case "directSrflx":
                            case "directPrflx":
                                relayPathStatus = "打洞直连(P2P)";
                                break;
                            case "checking":
                                relayPathStatus = "中继·打洞中";
                                break;
                            case "relayFaster":
                            case "relay":
                            case "unreachable":
                                relayPathStatus = "中继转发";
                                break;
                            case "direct":
                                relayPathStatus = "";
                                break;
                            default:
                                break;
                        }
                        updateHudMetrics();
                        break;
                    }
                    case "rtt": {
                        latestRttMs = ev.optDouble("milliseconds", -1);
                        updateHudMetrics();
                        break;
                    }
                    case "reconnecting": {
                        connected = false;
                        mediaCommitted = false;
                        remoteAudioEnabled = false;
                        stopAudioPlayer();
                        audioBtn.setVisibility(View.GONE);
                        toolsBtn.setVisibility(View.GONE);
                        bottomToolbar.setVisibility(View.GONE);
                        int attempt = ev.optInt("attempt", 1);
                        int secs = Math.max(1, (int) Math.ceil(ev.optDouble("delaySeconds", 1.0)));
                        String reason = ev.optString("reason", "连接已中断");
                        showOverlay("正在重连（第 " + attempt + " 次，" + secs + " 秒后重试）", reason, true);
                        break;
                    }
                    case "retryConnecting": {
                        int attempt = ev.optInt("attempt", 1);
                        showOverlay("正在尝试第 " + attempt + " 次重连…", record.endpointLabel(), false);
                        break;
                    }
                    case "ended": {
                        connected = false;
                        remoteAudioEnabled = false;
                        stopAudioPlayer();
                        audioBtn.setVisibility(View.GONE);
                        toolsBtn.setVisibility(View.GONE);
                        bottomToolbar.setVisibility(View.GONE);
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

    // MARK: - M-WP4 Audio, Displays, Quality, Effects, Unlock & Clipboard/Files

    private void toggleRemoteAudio() {
        if (!supportsRemoteAudio || sessionHandle == 0) {
            return;
        }
        try {
            JSONObject cmd = new JSONObject();
            cmd.put("op", "remoteAudio");
            cmd.put("enabled", !remoteAudioEnabled);
            NativeBridge.viewerCommand(sessionHandle, cmd.toString());
        } catch (Exception ignored) {
        }
    }

    private void startAudioPlayer() {
        if (audioPlayer == null && sessionHandle != 0) {
            audioPlayer = new AudioTrackPlayer(this, sessionHandle);
            audioPlayer.start();
        }
    }

    private void stopAudioPlayer() {
        if (audioPlayer != null) {
            audioPlayer.stop();
            audioPlayer = null;
        }
    }

    private void showSessionToolsDialog() {
        final List<String> labels = new ArrayList<>();
        final List<Runnable> actions = new ArrayList<>();

        if (supportsRemoteAudio) {
            labels.add("远端音频：" + (remoteAudioEnabled ? "已开启（点击关闭）" : "已关闭（点击开启）"));
            actions.add(this::toggleRemoteAudio);
        }
        if (remoteDisplays.size() > 1) {
            labels.add("切换远端显示器（共 " + remoteDisplays.size() + " 台）");
            actions.add(this::showDisplayPickerDialog);
        }
        if (supportsLiveSettings) {
            labels.add("画质与帧率档位（当前 " + appliedLongestEdge + "p · " + appliedFps + "fps · " + appliedMbps + "Mbps）");
            actions.add(this::showQualityPickerDialog);
        }
        if (supportsDesktopActions && canInjectControl()) {
            labels.add("远端桌面空间切换（左右桌面 / 调度中心）");
            actions.add(this::showDesktopActionsDialog);
        }
        if (supportsSessionEffects) {
            labels.add("被控端静音 / 隐私黑屏 / 断开锁屏");
            actions.add(this::showSessionEffectsDialog);
        }
        if (supportsSessionUnlock && hostCanControl) {
            labels.add("远端锁屏密码解锁" + (remoteScreenLocked ? "（当前已锁屏）" : ""));
            actions.add(this::showRemoteUnlockDialog);
        }
        if (supportsClipboardSync) {
            labels.add("按需剪贴板同步与文件传输");
            actions.add(this::showClipboardAndFilesDialog);
        }

        if (labels.isEmpty()) {
            Toast.makeText(this, "当前会话暂无更多可用扩展项", Toast.LENGTH_SHORT).show();
            return;
        }

        new AlertDialog.Builder(this)
                .setTitle("会话控制中心")
                .setItems(labels.toArray(new String[0]), (d, which) -> {
                    if (which >= 0 && which < actions.size()) {
                        actions.get(which).run();
                    }
                })
                .setNegativeButton("关闭", null)
                .show();
    }

    private void showDisplayPickerDialog() {
        if (remoteDisplays.isEmpty()) {
            return;
        }
        String[] items = new String[remoteDisplays.size()];
        int checked = 0;
        for (int i = 0; i < remoteDisplays.size(); i++) {
            DisplayItem item = remoteDisplays.get(i);
            String mainTag = item.isMain ? " · 主屏" : "";
            items[i] = item.name + " (" + item.width + "×" + item.height + mainTag + ")";
            if (item.id == selectedDisplayId) {
                checked = i;
            }
        }
        new AlertDialog.Builder(this)
                .setTitle("选择远端显示器")
                .setSingleChoiceItems(items, checked, (d, which) -> {
                    DisplayItem chosen = remoteDisplays.get(which);
                    try {
                        JSONObject cmd = new JSONObject();
                        cmd.put("op", "selectDisplay");
                        cmd.put("displayId", chosen.id);
                        NativeBridge.viewerCommand(sessionHandle, cmd.toString());
                    } catch (Exception ignored) {
                    }
                    d.dismiss();
                })
                .setNegativeButton("取消", null)
                .show();
    }

    private void showQualityPickerDialog() {
        final long[][] presets = new long[][] {
            {1280, 30, 4},
            {1600, 30, 8},
            {1920, 60, 12},
            {2560, 60, 20},
            {3840, 60, 35}
        };
        final String[] names = new String[] {
            "省流顺畅 · 1280p / 30fps / 4 Mbps",
            "移动均衡 · 1600p / 30fps / 8 Mbps",
            "高清高刷 · 1920p / 60fps / 12 Mbps",
            "2K 桌面 · 2560p / 60fps / 20 Mbps",
            "4K 原画 · 3840p / 60fps / 35 Mbps"
        };
        new AlertDialog.Builder(this)
                .setTitle("选择串流画质档位")
                .setItems(names, (d, which) -> {
                    long[] p = presets[which];
                    try {
                        JSONObject cmd = new JSONObject();
                        cmd.put("op", "quality");
                        cmd.put("longestEdge", p[0]);
                        cmd.put("framesPerSecond", p[1]);
                        cmd.put("megabits", p[2]);
                        NativeBridge.viewerCommand(sessionHandle, cmd.toString());
                    } catch (Exception ignored) {
                    }
                })
                .setNegativeButton("取消", null)
                .show();
    }

    private void showDesktopActionsDialog() {
        final String[] labels = new String[] {"切到左一桌面空间", "打开调度中心 (Mission Control)", "切到右一桌面空间"};
        final String[] ops = new String[] {"previousSpace", "missionControl", "nextSpace"};
        new AlertDialog.Builder(this)
                .setTitle("远端桌面空间")
                .setItems(labels, (d, which) -> {
                    try {
                        JSONObject cmd = new JSONObject();
                        cmd.put("op", "desktopAction");
                        cmd.put("action", ops[which]);
                        NativeBridge.viewerCommand(sessionHandle, cmd.toString());
                    } catch (Exception ignored) {
                    }
                })
                .setNegativeButton("取消", null)
                .show();
    }

    private void showSessionEffectsDialog() {
        LinearLayout box = new LinearLayout(this);
        box.setOrientation(LinearLayout.VERTICAL);
        int pad = dp(18);
        box.setPadding(pad, dp(10), pad, dp(6));

        final CheckBox muteBox = new CheckBox(this);
        muteBox.setText("被控端扬声器静音");
        muteBox.setChecked(effectMuted);
        box.addView(muteBox);

        final CheckBox privacyBox = new CheckBox(this);
        privacyBox.setText("被控端开启隐私黑屏遮罩");
        privacyBox.setChecked(effectPrivacy);
        box.addView(privacyBox);

        final CheckBox lockBox = new CheckBox(this);
        lockBox.setText("断开连接后自动锁屏");
        lockBox.setChecked(effectLockOnDisconnect);
        lockBox.setEnabled(supportsSessionLock);
        box.addView(lockBox);

        final CheckBox dimBox = new CheckBox(this);
        dimBox.setText("调暗被控端内建屏幕亮度");
        dimBox.setChecked(effectDimBuiltIn);
        dimBox.setEnabled(supportsDisplayDimming && builtInDisplayDimmable);
        box.addView(dimBox);

        new AlertDialog.Builder(this)
                .setTitle("被控端静音与隐私选项")
                .setView(box)
                .setPositiveButton("应用", (d, w) -> {
                    try {
                        JSONObject cmd = new JSONObject();
                        cmd.put("op", "sessionEffects");
                        cmd.put("muted", muteBox.isChecked());
                        cmd.put("privacy", privacyBox.isChecked());
                        cmd.put("lockOnDisconnect", supportsSessionLock && lockBox.isChecked());
                        cmd.put("dimBuiltInDisplay", supportsDisplayDimming && builtInDisplayDimmable && dimBox.isChecked());
                        NativeBridge.viewerCommand(sessionHandle, cmd.toString());
                    } catch (Exception ignored) {
                    }
                })
                .setNegativeButton("取消", null)
                .show();
    }

    private void showRemoteUnlockDialog() {
        LinearLayout box = new LinearLayout(this);
        box.setOrientation(LinearLayout.VERTICAL);
        int pad = dp(18);
        box.setPadding(pad, dp(12), pad, dp(4));

        final EditText pwdInput = new EditText(this);
        pwdInput.setHint("输入远端系统登录密码");
        pwdInput.setInputType(InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_VARIATION_PASSWORD);
        pwdInput.setSingleLine(true);
        box.addView(pwdInput);

        new AlertDialog.Builder(this)
                .setTitle("解锁远端锁屏")
                .setView(box)
                .setPositiveButton("解锁", (d, w) -> {
                    String pwd = pwdInput.getText().toString();
                    pwdInput.setText("");
                    if (!pwd.isEmpty()) {
                        try {
                            JSONObject cmd = new JSONObject();
                            cmd.put("op", "unlockSession");
                            cmd.put("password", pwd);
                            NativeBridge.viewerCommand(sessionHandle, cmd.toString());
                        } catch (Exception ignored) {
                        }
                    }
                })
                .setNegativeButton("取消", null)
                .show();
    }

    private void showClipboardAndFilesDialog() {
        String remoteHint = remoteClipboardKind.isEmpty() ? "" : ("（远端当前：" + remoteClipboardKind + "）");
        String[] items = new String[] {
            "发送本机当前剪贴板文本到远端",
            "手动输入文本发送到远端剪贴板",
            "拉取远端剪贴板内容到本机" + remoteHint,
            "选择本机文件发送到远端…"
        };
        new AlertDialog.Builder(this)
                .setTitle("按需剪贴板与文件传输")
                .setItems(items, (d, which) -> {
                    switch (which) {
                        case 0:
                            pushSystemClipboardToRemote();
                            break;
                        case 1:
                            showManualClipboardTextDialog();
                            break;
                        case 2:
                            sendCommandJson("{\"op\":\"pullRemoteClipboard\"}");
                            break;
                        case 3:
                            launchSendFilesPicker();
                            break;
                        default:
                            break;
                    }
                })
                .setNegativeButton("关闭", null)
                .show();
    }

    private void pushSystemClipboardToRemote() {
        ClipboardManager cm = (ClipboardManager) getSystemService(Context.CLIPBOARD_SERVICE);
        if (cm == null || !cm.hasPrimaryClip() || cm.getPrimaryClip() == null
                || cm.getPrimaryClip().getItemCount() == 0) {
            Toast.makeText(this, "本机剪贴板当前没有可读文本", Toast.LENGTH_SHORT).show();
            return;
        }
        CharSequence text = cm.getPrimaryClip().getItemAt(0).coerceToText(this);
        if (text == null || text.length() == 0) {
            Toast.makeText(this, "本机剪贴板文本为空", Toast.LENGTH_SHORT).show();
            return;
        }
        try {
            JSONObject cmd = new JSONObject();
            cmd.put("op", "pushClipboardText");
            cmd.put("text", text.toString());
            NativeBridge.viewerCommand(sessionHandle, cmd.toString());
            Toast.makeText(this, "已发送剪贴板文本到远端", Toast.LENGTH_SHORT).show();
        } catch (Exception ignored) {
        }
    }

    private void showManualClipboardTextDialog() {
        final EditText input = new EditText(this);
        input.setHint("输入要写入远端剪贴板的文本");
        new AlertDialog.Builder(this)
                .setTitle("发送文本到远端剪贴板")
                .setView(input)
                .setPositiveButton("发送", (d, w) -> {
                    String val = input.getText().toString();
                    if (!val.isEmpty()) {
                        try {
                            JSONObject cmd = new JSONObject();
                            cmd.put("op", "pushClipboardText");
                            cmd.put("text", val);
                            NativeBridge.viewerCommand(sessionHandle, cmd.toString());
                        } catch (Exception ignored) {
                        }
                    }
                })
                .setNegativeButton("取消", null)
                .show();
    }

    private void launchSendFilesPicker() {
        Intent intent = new Intent(Intent.ACTION_OPEN_DOCUMENT);
        intent.addCategory(Intent.CATEGORY_OPENABLE);
        intent.setType("*/*");
        intent.putExtra(Intent.EXTRA_ALLOW_MULTIPLE, true);
        startActivityForResult(intent, REQ_PICK_SEND_FILES);
    }

    @Override
    protected void onActivityResult(int requestCode, int resultCode, Intent data) {
        super.onActivityResult(requestCode, resultCode, data);
        if (requestCode != REQ_PICK_SEND_FILES || resultCode != Activity.RESULT_OK || data == null || sessionHandle == 0) {
            return;
        }
        final List<Uri> uris = new ArrayList<>();
        if (data.getClipData() != null) {
            ClipData clip = data.getClipData();
            for (int i = 0; i < clip.getItemCount(); i++) {
                Uri u = clip.getItemAt(i).getUri();
                if (u != null) uris.add(u);
            }
        } else if (data.getData() != null) {
            uris.add(data.getData());
        }
        if (uris.isEmpty()) {
            return;
        }
        new Thread(() -> stageAndSendPickedUris(uris), "quietdesk-file-stage").start();
    }

    private void stageAndSendPickedUris(List<Uri> uris) {
        File stageRoot = new File(getCacheDir(), "outgoing_files_" + System.currentTimeMillis());
        stageRoot.mkdirs();
        JSONArray paths = new JSONArray();
        byte[] buf = new byte[64 * 1024];

        for (int i = 0; i < uris.size(); i++) {
            Uri uri = uris.get(i);
            String name = queryDisplayName(uri, "file-" + (i + 1));
            File dst = new File(stageRoot, sanitizeFileName(name));
            try (InputStream in = getContentResolver().openInputStream(uri);
                 FileOutputStream out = new FileOutputStream(dst)) {
                if (in == null) continue;
                int n;
                while ((n = in.read(buf)) > 0) {
                    out.write(buf, 0, n);
                }
                paths.put(dst.getAbsolutePath());
            } catch (Exception ignored) {
            }
        }

        if (paths.length() == 0 || sessionHandle == 0) {
            return;
        }
        try {
            JSONObject cmd = new JSONObject();
            cmd.put("op", "sendFiles");
            cmd.put("paths", paths);
            NativeBridge.viewerCommand(sessionHandle, cmd.toString());
            runOnUiThread(() -> Toast.makeText(
                    this, "正在向远端发送 " + paths.length() + " 个文件…", Toast.LENGTH_SHORT).show());
        } catch (Exception ignored) {
        }
    }

    private String queryDisplayName(Uri uri, String fallback) {
        try (Cursor c = getContentResolver().query(uri, new String[] {OpenableColumns.DISPLAY_NAME}, null, null, null)) {
            if (c != null && c.moveToFirst()) {
                String val = c.getString(0);
                if (val != null && !val.trim().isEmpty()) {
                    return val.trim();
                }
            }
        } catch (Exception ignored) {
        }
        return fallback;
    }

    private static String sanitizeFileName(String raw) {
        String cleaned = raw.replace('/', '_').replace('\\', '_').replace('\0', '_').trim();
        if (cleaned.isEmpty() || ".".equals(cleaned) || "..".equals(cleaned)) {
            return "file.bin";
        }
        return cleaned;
    }

    private void showIncomingFileOfferDialog(JSONObject ev) {
        JSONArray names = ev.optJSONArray("names");
        long bytes = ev.optLong("bytes", 0L);
        int entries = ev.optInt("entries", 1);
        StringBuilder sb = new StringBuilder();
        sb.append("远端请求发送 ").append(entries).append(" 个项目（共 ")
                .append(formatBytes(bytes)).append("）：\n\n");
        if (names != null) {
            int limit = Math.min(names.length(), 6);
            for (int i = 0; i < limit; i++) {
                sb.append("• ").append(names.optString(i, "文件")).append('\n');
            }
            if (names.length() > limit) {
                sb.append("…等 ").append(names.length()).append(" 项\n");
            }
        }
        final boolean[] responded = new boolean[] {false};
        new AlertDialog.Builder(this)
                .setTitle("接收远端文件确认")
                .setMessage(sb.toString().trim())
                .setPositiveButton("接收保存", (d, w) -> {
                    responded[0] = true;
                    sendCommandJson("{\"op\":\"respondFileOffer\",\"accept\":true}");
                })
                .setNegativeButton("拒绝", (d, w) -> {
                    responded[0] = true;
                    sendCommandJson("{\"op\":\"respondFileOffer\",\"accept\":false}");
                })
                .setOnCancelListener(d -> {
                    if (!responded[0]) {
                        sendCommandJson("{\"op\":\"respondFileOffer\",\"accept\":false}");
                    }
                })
                .show();
    }

    private File receivedDownloadsDir() {
        File ext = getExternalFilesDir(null);
        File dir = new File(ext != null ? ext : getFilesDir(), "ReceivedFiles");
        if (!dir.exists()) {
            dir.mkdirs();
        }
        return dir;
    }

    private static String formatBytes(long bytes) {
        if (bytes < 1024) return bytes + " B";
        if (bytes < 1024 * 1024) return String.format(Locale.US, "%.1f KB", bytes / 1024.0);
        return String.format(Locale.US, "%.2f MB", bytes / (1024.0 * 1024.0));
    }

    private void updateHudMetrics() {
        String codecLabel = (decoder != null && decoder.currentCodec() == 1) ? "HEVC" : "H.264";
        String baseTransport = record.tcpOnly ? "仅 TCP" : (mediaCommitted ? "媒体流已就绪" : "TLS 控制流");
        String transportLabel = relayPathStatus.isEmpty() ? baseTransport : (relayPathStatus + " · " + baseTransport);
        String audioPart = remoteAudioEnabled ? " · 音频" : "";
        String rttPart = latestRttMs >= 0 ? String.format(Locale.US, " · %.0f ms", latestRttMs) : "";
        hudMetrics.setText(videoWidth + "×" + videoHeight + " · " + codecLabel + " · " + transportLabel + audioPart + rttPart);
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
        for (View v : new View[] {surfaceView, cursorView}) {
            FrameLayout.LayoutParams lp = (FrameLayout.LayoutParams) v.getLayoutParams();
            if (lp.width != targetW || lp.height != targetH) {
                lp.width = targetW;
                lp.height = targetH;
                lp.gravity = Gravity.CENTER;
                v.setLayoutParams(lp);
            }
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
