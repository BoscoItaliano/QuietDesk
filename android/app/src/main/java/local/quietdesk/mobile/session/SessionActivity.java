package local.quietdesk.mobile.session;

import android.app.Activity;
import android.app.AlertDialog;
import android.content.Context;
import android.graphics.Color;
import android.graphics.Typeface;
import android.graphics.drawable.GradientDrawable;
import android.os.Build;
import android.os.Bundle;
import android.os.Handler;
import android.os.Looper;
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
import java.util.Locale;
import local.quietdesk.mobile.core.NativeBridge;
import local.quietdesk.mobile.storage.DeviceRecord;
import local.quietdesk.mobile.storage.DeviceRecordStore;
import org.json.JSONArray;
import org.json.JSONObject;

/**
 * Fullscreen remote desktop viewer Activity hosting SurfaceView hardware video decoding,
 * dual touch modes (Trackpad + Direct Touch), local instant CursorShape overlay,
 * sticky modifier & special-key bar, IME `typeTextV1` routing, and hardware peripherals.
 */
public final class SessionActivity extends Activity implements TouchInputController.Callback {
    public static final String EXTRA_RECORD_ID = "record_id";
    private static final String IME_SENTINEL = "\u200B";

    private static final long FLAG_CONTROL = (1L << 18) | 0x01L;
    private static final long FLAG_SHIFT = (1L << 17) | 0x02L;
    private static final long FLAG_OPTION = (1L << 19) | 0x20L;
    private static final long FLAG_COMMAND = (1L << 20) | 0x08L;

    private DeviceRecordStore store;
    private DeviceRecord record;
    private long sessionHandle;
    private VideoSurfaceDecoder decoder;
    private TouchInputController touchController;

    private FrameLayout stageLayout;
    private FrameLayout zoomContainer;
    private SurfaceView surfaceView;
    private CursorOverlayView cursorView;
    private EditText hiddenImeInput;

    private LinearLayout topHud;
    private TextView hudTitle;
    private TextView hudMetrics;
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
    private double latestRttMs = -1;
    private boolean connected;
    private boolean hostCanControl;
    private boolean viewOnly;
    private boolean supportsRelativeMouse;
    private boolean supportsTypeText;
    private boolean supportsInputActions;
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

        Button disconnectBtn = new Button(this);
        disconnectBtn.setText("断开");
        disconnectBtn.setTextSize(TypedValue.COMPLEX_UNIT_SP, 12);
        disconnectBtn.setOnClickListener(v -> finish());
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
                        connected = true;
                        hostCanControl = ev.optBoolean("canControl", false);
                        supportsRelativeMouse = ev.optBoolean("relativeMouse", false);
                        supportsTypeText = ev.optBoolean("typeText", false);
                        supportsInputActions = ev.optBoolean("inputActions", false);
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
                        cursorView.setRemoteDimensions(videoWidth, videoHeight);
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
                        connected = false;
                        mediaCommitted = false;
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
