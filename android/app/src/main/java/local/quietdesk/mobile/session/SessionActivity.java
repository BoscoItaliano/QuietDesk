package local.quietdesk.mobile.session;

import android.app.Activity;
import android.app.AlertDialog;
import android.content.ClipData;
import android.content.ClipboardManager;
import android.content.Context;
import android.content.Intent;
import android.content.pm.ActivityInfo;
import android.content.res.ColorStateList;
import android.content.res.Configuration;
import android.database.Cursor;
import android.graphics.Insets;
import android.graphics.Color;
import android.graphics.Typeface;
import android.graphics.drawable.Drawable;
import android.graphics.drawable.GradientDrawable;
import android.graphics.drawable.RippleDrawable;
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
import android.text.TextUtils;
import android.text.TextWatcher;
import android.util.TypedValue;
import android.view.DisplayCutout;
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
import android.widget.ImageView;
import android.widget.ScrollView;
import android.widget.LinearLayout;
import android.widget.TextView;
import android.widget.Toast;
import java.io.File;
import java.io.FileOutputStream;
import java.io.InputStream;
import java.util.ArrayList;
import java.util.List;
import java.util.Locale;
import local.quietdesk.mobile.MobileUi;
import local.quietdesk.mobile.R;
import local.quietdesk.mobile.core.NativeBridge;
import local.quietdesk.mobile.storage.DeviceRecord;
import local.quietdesk.mobile.storage.DeviceRecordStore;
import local.quietdesk.mobile.storage.RelayNodeStore;
import local.quietdesk.mobile.storage.SecureCredentialStore;
import org.json.JSONArray;
import org.json.JSONException;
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
    private static final int CANVAS = 0xFF111623;
    private static final int DARK_SURFACE = 0xFF1D2637;
    private static final int DARK_DOCK = 0xFF232D43;
    private static final int DARK_BORDER = 0xFF38455F;
    private static final int FOREGROUND = 0xFFF2F5FF;
    private static final int SECONDARY = 0xFFAEBBD2;
    private static final int DANGER = 0xFFFFAAB5;

    private static final long FLAG_CONTROL = (1L << 18) | 0x01L;
    private static final long FLAG_SHIFT = (1L << 17) | 0x02L;
    private static final long FLAG_OPTION = (1L << 19) | 0x20L;
    private static final long FLAG_COMMAND = (1L << 20) | 0x08L;
    private static final long FLAG_WINDOWS = (1L << 20) | 0x10L;
    private static final long[] WINDOWS_VIRTUAL_MODIFIERS = {FLAG_CONTROL, FLAG_SHIFT, FLAG_OPTION, FLAG_WINDOWS};
    private static final int[] WINDOWS_VIRTUAL_MODIFIER_KEYS = {0x3B, 0x38, 0x3A, 0x36};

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
    private long approvalHandle;
    private String approvalComparisonCode;
    private boolean comparisonConfirmed;
    private SecureCredentialStore.ApprovedConnection pendingApprovedConnection;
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
    private LinearLayout sessionRow;
    private LinearLayout bottomToolbar;
    private LinearLayout dockTools;
    private FrameLayout dockBox;
    private LinearLayout keyboardPanel;
    private LinearLayout computerKeys;
    private ScrollView computerKeyScroller;
    private Button inputMethodTab;
    private Button computerKeyboardTab;
    private LinearLayout mouseControls;
    private Button mouseLauncher;
    private Button closeVirtualMouse;
    private TextView draggingLabel;
    private Button restoreToolsBtn;
    private Button disconnectBtn;
    private Button modeBtn;
    private Button operationsBtn;
    private Button keyboardBtn;
    private Button overviewBtn;
    private Button showDesktopBtn;
    private boolean keyboardPanelVisible;
    private boolean computerKeyboardSelected;
    private boolean combinationMode;
    private boolean expandedVirtualMouse;
    private boolean showVirtualMouse = true;
    private boolean showPointerButtons = true;
    private boolean keyboardRequested;
    private boolean keyboardVisible;
    private boolean pictureReady;
    private Button cmdModBtn;
    private Button ctrlModBtn;
    private Button optModBtn;
    private Button shiftModBtn;

    private LinearLayout centerOverlay;
    private TextView overlayTitle;
    private TextView overlayMessage;
    private Button retryButton;
    private Button returnButton;
    private Runnable retryAction;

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
    private boolean supportsShowDesktop;
    private String hostPlatform = "";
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
    private final Runnable approvalPollTask = new Runnable() {
        @Override
        public void run() {
            if (approvalHandle == 0 || isFinishing()) return;
            if (pollApproval()) uiHandler.postDelayed(this, 150);
        }
    };

    @Override
    protected void onCreate(Bundle savedInstanceState) {
        super.onCreate(savedInstanceState);
        getWindow().addFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON);

        store = new DeviceRecordStore(this);
        String recordId = getIntent().getStringExtra(EXTRA_RECORD_ID);
        record = store.findById(recordId);
        String pairingCode = record == null || record.requestApproval ? null : store.secrets.loadPairingCode(record.id);
        if (record == null || (!record.requestApproval && pairingCode == null)) {
            finish();
            return;
        }

        activeSessionCount++;
        buildUi();
        enterImmersiveFullscreen();
        if (!record.requestApproval) {
            startNativeSession(pairingCode, null);
        } else {
            SecureCredentialStore.ApprovedConnection approved = store.secrets.loadApprovedConnection(record.id);
            if (approved != null) {
                startNativeSession(approved.code, approved.id);
            } else {
                startApproval();
            }
        }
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
        stageLayout.setBackgroundColor(CANVAS);
        stageLayout.setFocusable(true);
        stageLayout.setFocusableInTouchMode(true);

        zoomContainer = new FrameLayout(this);
        stageLayout.addView(zoomContainer, new FrameLayout.LayoutParams(
                FrameLayout.LayoutParams.MATCH_PARENT, FrameLayout.LayoutParams.MATCH_PARENT));

        surfaceView = new SurfaceView(this);
        zoomContainer.addView(surfaceView, new FrameLayout.LayoutParams(
                FrameLayout.LayoutParams.MATCH_PARENT, FrameLayout.LayoutParams.MATCH_PARENT, Gravity.CENTER));

        cursorView = new CursorOverlayView(this);
        cursorView.addOnLayoutChangeListener((view, left, top, right, bottom,
                oldLeft, oldTop, oldRight, oldBottom) -> touchController.onStageLayoutChanged());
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
                            () -> runOnUiThread(() -> {
                                if (connected) {
                                    pictureReady = true;
                                    centerOverlay.setVisibility(View.GONE);
                                }
                            }));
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
        buildCenterOverlay();
        buildMouseControls();

        LinearLayout root = new LinearLayout(this);
        root.setOrientation(LinearLayout.VERTICAL);
        root.setBackgroundColor(CANVAS);
        buildTopHud(root);
        sessionRow = new LinearLayout(this);
        root.addView(sessionRow, new LinearLayout.LayoutParams(-1, 0, 1f));
        sessionRow.addView(stageLayout);
        buildBottomToolbar(sessionRow);
        buildKeyboardPanel(root);
        applySessionOrientation(getResources().getConfiguration());
        configureSessionInsets(root);

        setContentView(root);
        updateSessionChrome();
    }

    private void setupHiddenImeField() {
        hiddenImeInput = new EditText(this) {
            @Override
            public boolean onKeyPreIme(int keyCode, KeyEvent event) {
                if (Build.VERSION.SDK_INT < Build.VERSION_CODES.R
                        && keyCode == KeyEvent.KEYCODE_BACK && event.getAction() == KeyEvent.ACTION_UP) {
                    keyboardRequested = false;
                    keyboardPanelVisible = false;
                    updateSessionChrome();
                }
                return super.onKeyPreIme(keyCode, event);
            }
        };
        hiddenImeInput.setImportantForAccessibility(View.IMPORTANT_FOR_ACCESSIBILITY_NO);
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

    private void configureSessionInsets(LinearLayout root) {
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) {
            getWindow().setDecorFitsSystemWindows(false);
        }
        root.setOnApplyWindowInsetsListener((view, insets) -> {
            DisplayCutout cutout = insets.getDisplayCutout();
            int top = cutout == null ? 0 : cutout.getSafeInsetTop();
            int left = cutout == null ? 0 : cutout.getSafeInsetLeft();
            int right = cutout == null ? 0 : cutout.getSafeInsetRight();
            int bottom = cutout == null ? 0 : cutout.getSafeInsetBottom();
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) {
                boolean visible = insets.isVisible(WindowInsets.Type.ime());
                if (keyboardVisible != visible) {
                    keyboardVisible = visible;
                    if (!visible) {
                        keyboardRequested = false;
                        if (!computerKeyboardSelected) {
                            keyboardPanelVisible = false;
                        }
                    }
                    updateSessionChrome();
                }
                Insets ime = insets.getInsets(WindowInsets.Type.ime());
                bottom = Math.max(bottom, ime.bottom);
            }
            view.setPadding(left, top, right, bottom);
            return insets;
        });
    }

    private void buildTopHud(LinearLayout root) {
        topHud = new LinearLayout(this);
        topHud.setGravity(Gravity.CENTER_VERTICAL);
        topHud.setPadding(dp(14), dp(5), dp(14), dp(5));
        topHud.setBackgroundColor(CANVAS);

        LinearLayout identity = new LinearLayout(this);
        identity.setGravity(Gravity.CENTER_VERTICAL);
        identity.setMinimumHeight(dp(48));
        identity.setOnClickListener(v -> showConnectionDetails());
        identity.setFocusable(true);
        identity.setScreenReaderFocusable(true);
        identity.setBackground(new RippleDrawable(ColorStateList.valueOf(0x33465C8C), null,
                roundedBox(Color.WHITE, 10, 0)));
        ImageView monitor = new ImageView(this);
        monitor.setImageResource(R.drawable.qd_remote_monitor);
        monitor.setColorFilter(0xFFC2D1FF);
        monitor.setBackground(roundedBox(0xFF28344E, 11, 0));
        monitor.setPadding(dp(8), dp(8), dp(8), dp(8));
        monitor.setImportantForAccessibility(View.IMPORTANT_FOR_ACCESSIBILITY_NO);
        identity.addView(monitor, new LinearLayout.LayoutParams(dp(38), dp(38)));

        LinearLayout info = new LinearLayout(this);
        info.setOrientation(LinearLayout.VERTICAL);
        info.setPaddingRelative(dp(10), 0, dp(6), 0);
        hudTitle = hudText(record.displayTitle(), 15, FOREGROUND, true);
        hudTitle.setSingleLine(true);
        hudTitle.setEllipsize(TextUtils.TruncateAt.END);
        info.addView(hudTitle);
        hudMetrics = hudText("正在建立连接", 12, SECONDARY, false);
        hudMetrics.setSingleLine(true);
        hudMetrics.setEllipsize(TextUtils.TruncateAt.END);
        info.addView(hudMetrics);
        identity.addView(info, new LinearLayout.LayoutParams(0, -2, 1f));
        ImageView detailsArrow = new ImageView(this);
        detailsArrow.setImageResource(R.drawable.qd_remote_details);
        detailsArrow.setColorFilter(SECONDARY);
        detailsArrow.setImportantForAccessibility(View.IMPORTANT_FOR_ACCESSIBILITY_NO);
        LinearLayout.LayoutParams detailsParams = new LinearLayout.LayoutParams(dp(16), dp(16));
        detailsParams.setMarginEnd(dp(8));
        identity.addView(detailsArrow, detailsParams);
        topHud.addView(identity, new LinearLayout.LayoutParams(0, -2, 1f));

        disconnectBtn = sessionButton("退出", v -> requestDisconnect());
        styleSessionButton(disconnectBtn, DANGER, 0xFF2C2130, 0xFF794D5C);
        topHud.addView(disconnectBtn);
        root.addView(topHud, new LinearLayout.LayoutParams(-1, -2));
    }

    private void requestDisconnect() {
        if (!connected) {
            finish();
            return;
        }
        new AlertDialog.Builder(this)
                .setTitle("断开连接？")
                .setMessage("将结束与 " + hudTitle.getText() + " 的远控会话。")
                .setNegativeButton("取消", null)
                .setPositiveButton("断开连接", (dialog, which) -> finish())
                .show();
    }

    private void buildBottomToolbar(LinearLayout parent) {
        bottomToolbar = new LinearLayout(this);
        bottomToolbar.setOrientation(LinearLayout.VERTICAL);
        bottomToolbar.setBackground(roundedBox(DARK_DOCK, 17, DARK_BORDER));
        bottomToolbar.setPadding(dp(4), dp(4), dp(4), dp(4));

        dockTools = new LinearLayout(this);
        dockTools.setGravity(Gravity.CENTER);
        overviewBtn = dockButton("窗口总览", R.drawable.qd_remote_monitor, v -> sendDesktopAction("missionControl"));
        showDesktopBtn = dockButton("显示桌面", R.drawable.qd_remote_expand, v -> sendDesktopAction("showDesktop"));
        keyboardBtn = dockButton("键盘", R.drawable.qd_remote_keyboard, v -> toggleKeyboardPanel());
        modeBtn = dockButton("鼠标指针", R.drawable.qd_remote_trackpad, v -> showInputModeDialog());
        operationsBtn = dockButton("操作", R.drawable.qd_remote_tools, v -> showSessionToolsDialog());
        bottomToolbar.addView(dockTools);

        dockBox = new FrameLayout(this) {
            @Override
            protected void onMeasure(int widthMeasureSpec, int heightMeasureSpec) {
                int available = View.MeasureSpec.getSize(widthMeasureSpec) - getPaddingLeft() - getPaddingRight();
                bottomToolbar.getLayoutParams().width = Math.min(dp(430), Math.max(0, available));
                super.onMeasure(widthMeasureSpec, heightMeasureSpec);
            }
        };
        dockBox.setPadding(dp(8), dp(4), dp(8), dp(4));
        dockBox.addView(bottomToolbar, new FrameLayout.LayoutParams(-1, -2, Gravity.CENTER));
        parent.addView(dockBox);
        dockBox.setVisibility(View.GONE);

        restoreToolsBtn = sessionButton("显示工具栏", v -> setToolsExpanded(true));
        FrameLayout.LayoutParams restoreParams = new FrameLayout.LayoutParams(-2, -2, Gravity.BOTTOM | Gravity.END);
        restoreParams.setMargins(dp(12), 0, dp(12), dp(12));
        stageLayout.addView(restoreToolsBtn, restoreParams);
    }

    private void applySessionOrientation(Configuration configuration) {
        boolean landscape = configuration.orientation == Configuration.ORIENTATION_LANDSCAPE;
        sessionRow.setOrientation(landscape ? LinearLayout.HORIZONTAL : LinearLayout.VERTICAL);
        stageLayout.setLayoutParams(landscape
                ? new LinearLayout.LayoutParams(0, -1, 1f)
                : new LinearLayout.LayoutParams(-1, 0, 1f));
        dockBox.setLayoutParams(landscape
                ? new LinearLayout.LayoutParams(dp(92), -1)
                : new LinearLayout.LayoutParams(-1, -2));
        dockTools.setOrientation(landscape ? LinearLayout.VERTICAL : LinearLayout.HORIZONTAL);
        dockTools.removeAllViews();
        Button[] orderedTools = landscape
                ? new Button[] {operationsBtn, modeBtn, keyboardBtn, showDesktopBtn, overviewBtn}
                : new Button[] {overviewBtn, showDesktopBtn, keyboardBtn, modeBtn, operationsBtn};
        for (Button tool : orderedTools) {
            dockTools.addView(tool, landscape
                    ? new LinearLayout.LayoutParams(-1, -2)
                    : new LinearLayout.LayoutParams(0, -2, 1f));
        }
        dockTools.setLayoutParams(new LinearLayout.LayoutParams(-1, -2));
    }

    @Override
    public void onConfigurationChanged(Configuration configuration) {
        super.onConfigurationChanged(configuration);
        if (sessionRow != null) {
            touchController.cancelInteractions();
            touchController.releasePointerCaptureIfHeld();
            applySessionOrientation(configuration);
            enterImmersiveFullscreen();
        }
    }

    private void rotateSession() {
        boolean landscape = getResources().getConfiguration().orientation == Configuration.ORIENTATION_LANDSCAPE;
        setRequestedOrientation(landscape
                ? ActivityInfo.SCREEN_ORIENTATION_SENSOR_PORTRAIT
                : ActivityInfo.SCREEN_ORIENTATION_SENSOR_LANDSCAPE);
    }

    private void buildMouseControls() {
        mouseControls = new LinearLayout(this);
        mouseControls.setGravity(Gravity.CENTER_VERTICAL);
        mouseControls.setPadding(dp(4), dp(4), dp(4), dp(4));
        mouseControls.setBackground(roundedBox(DARK_DOCK, 12, DARK_BORDER));
        mouseControls.addView(mouseButton("左键", 0));
        mouseControls.addView(mouseButton("中键", 2));
        mouseControls.addView(mouseButton("右键", 1));
        Button wheelUp = sessionButton("↑", v -> touchController.rollMouseWheel(3));
        wheelUp.setContentDescription("滚轮向上");
        mouseControls.addView(wheelUp);
        Button wheelDown = sessionButton("↓", v -> touchController.rollMouseWheel(-3));
        wheelDown.setContentDescription("滚轮向下");
        mouseControls.addView(wheelDown);
        closeVirtualMouse = sessionButton("收起", v -> {
            expandedVirtualMouse = false;
            updateMouseControls();
        });
        mouseControls.addView(closeVirtualMouse);
        FrameLayout.LayoutParams controlsParams = new FrameLayout.LayoutParams(-2, -2, Gravity.BOTTOM | Gravity.CENTER_HORIZONTAL);
        controlsParams.bottomMargin = dp(10);
        stageLayout.addView(mouseControls, controlsParams);

        mouseLauncher = sessionButton("鼠标", v -> {
            expandedVirtualMouse = true;
            updateMouseControls();
        });
        FrameLayout.LayoutParams launcherParams = new FrameLayout.LayoutParams(-2, -2, Gravity.CENTER_VERTICAL | Gravity.END);
        launcherParams.rightMargin = dp(9);
        stageLayout.addView(mouseLauncher, launcherParams);

        draggingLabel = hudText("拖动", 13, FOREGROUND, true);
        draggingLabel.setPadding(dp(9), dp(4), dp(9), dp(4));
        draggingLabel.setBackground(roundedBox(DARK_DOCK, 8, DARK_BORDER));
        draggingLabel.setAccessibilityLiveRegion(View.ACCESSIBILITY_LIVE_REGION_POLITE);
        FrameLayout.LayoutParams draggingParams = new FrameLayout.LayoutParams(-2, -2, Gravity.TOP | Gravity.START);
        draggingParams.topMargin = dp(8);
        draggingParams.leftMargin = dp(8);
        stageLayout.addView(draggingLabel, draggingParams);
        draggingLabel.setVisibility(View.GONE);
    }

    private Button mouseButton(String label, int button) {
        return sessionButton(label, v -> touchController.clickMouseButton(button));
    }

    private void updateMouseControls() {
        boolean direct = touchController.getTouchMode() == TouchInputController.MODE_DIRECT_TOUCH;
        boolean directExpanded = direct && showVirtualMouse && expandedVirtualMouse;
        boolean show = hudExpanded && canInjectControl();
        mouseLauncher.setVisibility(show && direct && showVirtualMouse && !expandedVirtualMouse ? View.VISIBLE : View.GONE);
        mouseControls.setVisibility(show && (directExpanded || (!direct && showPointerButtons)) ? View.VISIBLE : View.GONE);
        closeVirtualMouse.setVisibility(directExpanded ? View.VISIBLE : View.GONE);
        touchController.setDirectMouseExpanded(show && directExpanded);
    }

    private void buildKeyboardPanel(LinearLayout root) {
        keyboardPanel = new LinearLayout(this);
        keyboardPanel.setOrientation(LinearLayout.VERTICAL);
        keyboardPanel.setBackgroundColor(DARK_SURFACE);
        LinearLayout tabs = new LinearLayout(this);
        inputMethodTab = sessionButton("输入法", v -> switchKeyboard(false));
        computerKeyboardTab = sessionButton("电脑键盘", v -> switchKeyboard(true));
        tabs.addView(inputMethodTab, new LinearLayout.LayoutParams(0, -2, 1f));
        tabs.addView(computerKeyboardTab, new LinearLayout.LayoutParams(0, -2, 1f));
        tabs.addView(sessionButton("关闭", v -> {
            hideSoftKeyboard();
            updateSessionChrome();
        }));
        keyboardPanel.addView(tabs, new LinearLayout.LayoutParams(-1, -2));

        computerKeys = new LinearLayout(this);
        computerKeys.setOrientation(LinearLayout.VERTICAL);
        computerKeyScroller = new ScrollView(this) {
            @Override
            protected void onMeasure(int widthMeasureSpec, int heightMeasureSpec) {
                Configuration configuration = getResources().getConfiguration();
                if (configuration.orientation == Configuration.ORIENTATION_LANDSCAPE) {
                    int heightLimit = dp(Math.max(72, configuration.screenHeightDp * 55 / 100 - 48));
                    int size = View.MeasureSpec.getMode(heightMeasureSpec) == View.MeasureSpec.UNSPECIFIED
                            ? heightLimit : Math.min(View.MeasureSpec.getSize(heightMeasureSpec), heightLimit);
                    heightMeasureSpec = View.MeasureSpec.makeMeasureSpec(size, View.MeasureSpec.AT_MOST);
                }
                super.onMeasure(widthMeasureSpec, heightMeasureSpec);
            }
        };
        computerKeyScroller.addView(computerKeys, new ScrollView.LayoutParams(-1, -2));
        keyboardPanel.addView(computerKeyScroller, new LinearLayout.LayoutParams(-1, -2));
        buildComputerKeys(false);
        root.addView(keyboardPanel, new LinearLayout.LayoutParams(-1, -2));
    }

    private void buildComputerKeys(boolean functionPage) {
        computerKeys.removeAllViews();
        LinearLayout modifiers = new LinearLayout(this);
        ctrlModBtn = desktopKeyButton("Control", v -> toggleModifier(0));
        shiftModBtn = desktopKeyButton("Shift", v -> toggleModifier(1));
        optModBtn = desktopKeyButton("Option", v -> toggleModifier(2));
        cmdModBtn = desktopKeyButton("⌘", v -> toggleModifier(3));
        for (Button button : new Button[] {ctrlModBtn, shiftModBtn, optModBtn, cmdModBtn}) {
            modifiers.addView(button, new LinearLayout.LayoutParams(0, -2, 1f));
        }
        refreshModifierPills();
        computerKeys.addView(modifiers, new LinearLayout.LayoutParams(-1, -2));

        LinearLayout keyActions = new LinearLayout(this);
        CheckBox combinations = new CheckBox(this);
        combinations.setText("组合键模式");
        combinations.setTextColor(FOREGROUND);
        combinations.setChecked(combinationMode);
        combinations.setOnCheckedChangeListener((button, checked) -> {
            combinationMode = checked;
            clearAllStickyModifiers();
        });
        keyActions.addView(combinations);
        keyActions.addView(desktopKeyButton(functionPage ? "字母数字" : "功能键", v -> buildComputerKeys(!functionPage)));
        keyActions.addView(desktopKeyButton("键入密码", v -> showSecurePasswordDialog()));
        computerKeys.addView(keyActions, new LinearLayout.LayoutParams(-1, -2));

        if (functionPage) {
            addDesktopKeyRow(new String[] {"Esc", "F1", "F2", "F3", "F4", "F5", "F6"},
                    new int[] {0x35, 0x7A, 0x78, 0x63, 0x76, 0x60, 0x61});
            addDesktopKeyRow(new String[] {"Tab", "F7", "F8", "F9", "F10", "F11", "F12"},
                    new int[] {0x30, 0x62, 0x64, 0x65, 0x6D, 0x67, 0x6F});
            addDesktopKeyRow(new String[] {"Home", "End", "PgUp", "PgDn", "Del"},
                    new int[] {0x73, 0x77, 0x74, 0x79, 0x75});
            addDesktopKeyRow(new String[] {"←", "↓", "↑", "→", "Space", "Enter"},
                    new int[] {0x7B, 0x7D, 0x7E, 0x7C, 0x31, 0x24});
        } else {
            addDesktopKeyRow(new String[] {"1", "2", "3", "4", "5", "6", "7", "8", "9", "0"},
                    new int[] {0x12, 0x13, 0x14, 0x15, 0x17, 0x16, 0x1A, 0x1C, 0x19, 0x1D});
            addDesktopKeyRow(new String[] {"Q", "W", "E", "R", "T", "Y", "U", "I", "O", "P"},
                    new int[] {0x0C, 0x0D, 0x0E, 0x0F, 0x11, 0x10, 0x20, 0x22, 0x1F, 0x23});
            addDesktopKeyRow(new String[] {"A", "S", "D", "F", "G", "H", "J", "K", "L", "⌫"},
                    new int[] {0x00, 0x01, 0x02, 0x03, 0x05, 0x04, 0x26, 0x28, 0x25, 0x33});
            addDesktopKeyRow(new String[] {"Z", "X", "C", "V", "B", "N", "M", "Space", "Enter"},
                    new int[] {0x06, 0x07, 0x08, 0x09, 0x0B, 0x2D, 0x2E, 0x31, 0x24});
            addDesktopKeyRow(new String[] {"`", "-", "=", "[", "]", "\\", ";", "'", ",", ".", "/"},
                    new int[] {0x32, 0x1B, 0x18, 0x21, 0x1E, 0x2A, 0x29, 0x27, 0x2B, 0x2F, 0x2C});
        }
    }

    private void addDesktopKeyRow(String[] labels, int[] codes) {
        LinearLayout row = new LinearLayout(this);
        for (int i = 0; i < labels.length; i++) {
            int code = codes[i];
            Button button = desktopKeyButton(labels[i], v -> sendDesktopKeyboardKey(code));
            row.addView(button, new LinearLayout.LayoutParams(0, -2, labels[i].length() >= 4 ? 2f : 1f));
        }
        computerKeys.addView(row, new LinearLayout.LayoutParams(-1, -2));
    }

    private Button desktopKeyButton(String label, View.OnClickListener action) {
        Button button = sessionButton(label, action);
        button.setMinimumWidth(0);
        button.setMinWidth(0);
        button.setMinimumHeight(dp(36));
        button.setMinHeight(dp(36));
        button.setPadding(dp(3), 0, dp(3), 0);
        button.setSingleLine(true);
        return button;
    }

    private void toggleModifier(int index) {
        int state = switch (index) {
            case 0 -> stickyCtrl;
            case 1 -> stickyShift;
            case 2 -> stickyOpt;
            default -> stickyCmd;
        };
        if (!combinationMode) {
            clearAllStickyModifiers();
        }
        int next = combinationMode ? (state + 1) % 3 : (state == 0 ? 1 : 0);
        switch (index) {
            case 0 -> stickyCtrl = next;
            case 1 -> stickyShift = next;
            case 2 -> stickyOpt = next;
            default -> stickyCmd = next;
        }
        refreshModifierPills();
    }

    private void setToolsExpanded(boolean expanded) {
        hudExpanded = expanded;
        if (!expanded) {
            hideSoftKeyboard();
        }
        updateSessionChrome();
    }

    private void updateSessionChrome() {
        boolean expanded = hudExpanded || !connected;
        boolean control = canInjectControl();
        boolean keyboardOpen = expanded && control && keyboardPanelVisible;
        topHud.setVisibility(expanded && !keyboardOpen ? View.VISIBLE : View.GONE);
        dockBox.setVisibility(connected && expanded && !keyboardOpen ? View.VISIBLE : View.GONE);
        restoreToolsBtn.setVisibility(!expanded ? View.VISIBLE : View.GONE);
        keyboardPanel.setVisibility(keyboardOpen ? View.VISIBLE : View.GONE);
        computerKeyScroller.setVisibility(keyboardOpen && computerKeyboardSelected ? View.VISIBLE : View.GONE);
        styleSessionButton(inputMethodTab, FOREGROUND, !computerKeyboardSelected ? 0xFF3A4B70 : DARK_DOCK, 0);
        styleSessionButton(computerKeyboardTab, FOREGROUND, computerKeyboardSelected ? 0xFF3A4B70 : DARK_DOCK, 0);
        keyboardBtn.setEnabled(control);
        keyboardBtn.setAlpha(control ? 1 : 0.55f);
        styleSessionButton(keyboardBtn, FOREGROUND, keyboardOpen ? 0xFF3A4B70 : DARK_DOCK, 0);
        overviewBtn.setVisibility(control && supportsDesktopActions ? View.VISIBLE : View.GONE);
        showDesktopBtn.setVisibility(control && supportsShowDesktop ? View.VISIBLE : View.GONE);
        modeBtn.setVisibility(control && !supportsDesktopActions && !supportsShowDesktop ? View.VISIBLE : View.GONE);
        boolean trackpad = touchController.getTouchMode() == TouchInputController.MODE_TRACKPAD;
        modeBtn.setText(trackpad ? "鼠标指针" : "屏幕触控");
        setDockIcon(modeBtn, trackpad ? R.drawable.qd_remote_trackpad : R.drawable.qd_remote_touch);
        disconnectBtn.setText(connected ? "断开" : "退出");
        updateMouseControls();
    }

    private void showInputModeDialog() {
        if (!canInjectControl()) {
            return;
        }
        String[] modes = {"屏幕触控", "鼠标指针"};
        boolean trackpad = touchController.getTouchMode() == TouchInputController.MODE_TRACKPAD;
        new AlertDialog.Builder(this)
                .setTitle("操作方式")
                .setSingleChoiceItems(modes, trackpad ? 1 : 0, (dialog, option) -> {
                    int mode = option == 0 ? TouchInputController.MODE_DIRECT_TOUCH : TouchInputController.MODE_TRACKPAD;
                    if (mode != touchController.getTouchMode()) {
                        expandedVirtualMouse = false;
                        touchController.setTouchMode(mode);
                        updateSessionChrome();
                    }
                    dialog.dismiss();
                })
                .setNegativeButton("取消", null)
                .show();
    }

    private void toggleViewOnly() {
        touchController.cancelInteractions();
        viewOnly = !viewOnly;
        if (viewOnly) {
            sendCommandJson("{\"op\":\"releaseInput\"}");
            clearAllStickyModifiers();
            hideSoftKeyboard();
        }
        touchController.updateCursorVisibility();
        updateSessionChrome();
        updateHudMetrics();
    }

    private Button dockButton(String label, int icon, View.OnClickListener onClick) {
        Button button = sessionButton(label, onClick);
        button.setTextSize(TypedValue.COMPLEX_UNIT_SP, 12);
        button.setPadding(0, dp(4), 0, dp(4));
        button.setGravity(Gravity.CENTER);
        button.setCompoundDrawablePadding(dp(3));
        setDockIcon(button, icon);
        styleSessionButton(button, FOREGROUND, DARK_DOCK, 0);
        return button;
    }

    private void setDockIcon(Button button, int icon) {
        Drawable drawable = getDrawable(icon);
        if (drawable != null) {
            drawable = drawable.mutate();
            drawable.setTint(FOREGROUND);
            drawable.setBounds(0, 0, dp(21), dp(21));
        }
        button.setCompoundDrawables(null, drawable, null, null);
    }

    private Button sessionButton(String label, View.OnClickListener onClick) {
        Button button = new Button(this);
        button.setText(label);
        button.setAllCaps(false);
        button.setLetterSpacing(0);
        button.setTextSize(TypedValue.COMPLEX_UNIT_SP, 13);
        button.setMinimumWidth(dp(48));
        button.setMinWidth(dp(48));
        button.setMinimumHeight(dp(48));
        button.setMinHeight(dp(48));
        button.setStateListAnimator(null);
        button.setBackgroundTintList(null);
        button.setPadding(dp(10), dp(5), dp(10), dp(5));
        styleSessionButton(button, FOREGROUND, DARK_SURFACE, DARK_BORDER);
        button.setOnClickListener(onClick);
        return button;
    }

    private void styleSessionButton(Button button, int foreground, int surface, int border) {
        button.setTextColor(foreground);
        button.setBackground(new RippleDrawable(ColorStateList.valueOf(0x339CB9FF),
                roundedBox(surface, 10, border), null));
    }

    private TextView hudText(String text, int size, int color, boolean bold) {
        TextView label = new TextView(this);
        label.setText(text);
        label.setTextColor(color);
        label.setTextSize(TypedValue.COMPLEX_UNIT_SP, size);
        if (bold) {
            label.setTypeface(Typeface.DEFAULT_BOLD);
        }
        return label;
    }

    private GradientDrawable roundedBox(int background, int radius, int border) {
        GradientDrawable shape = new GradientDrawable();
        shape.setColor(background);
        shape.setCornerRadius(dp(radius));
        if (border != 0) {
            shape.setStroke(dp(1), border);
        }
        return shape;
    }

    private void refreshModifierPills() {
        boolean windows = "windows".equals(hostPlatform);
        styleModButton(cmdModBtn, windows ? "Win" : "⌘", stickyCmd);
        styleModButton(ctrlModBtn, windows ? "Ctrl" : "Control", stickyCtrl);
        styleModButton(optModBtn, windows ? "Alt" : "Option", stickyOpt);
        styleModButton(shiftModBtn, "Shift", stickyShift);
    }

    private void styleModButton(Button button, String label, int state) {
        button.setText(state == 2 ? label + "•" : label);
        styleSessionButton(button, FOREGROUND, state == 2 ? 0xFF845027
                : state == 1 ? 0xFF315596 : DARK_SURFACE, DARK_BORDER);
    }

    private void buildCenterOverlay() {
        centerOverlay = new LinearLayout(this);
        centerOverlay.setOrientation(LinearLayout.VERTICAL);
        centerOverlay.setGravity(Gravity.CENTER_HORIZONTAL);
        centerOverlay.setBackground(roundedBox(DARK_SURFACE, 19, DARK_BORDER));
        int pad = dp(15);
        centerOverlay.setPadding(pad, pad, pad, pad);
        centerOverlay.setClickable(true);

        overlayTitle = hudText("正在建立加密连接", 18, FOREGROUND, true);
        overlayTitle.setGravity(Gravity.CENTER);
        overlayTitle.setAccessibilityHeading(true);
        overlayTitle.setAccessibilityLiveRegion(View.ACCESSIBILITY_LIVE_REGION_POLITE);
        centerOverlay.addView(overlayTitle);

        overlayMessage = hudText("正在等待远端设备响应。", 13, SECONDARY, false);
        overlayMessage.setGravity(Gravity.CENTER);
        overlayMessage.setPadding(0, dp(8), 0, dp(12));
        centerOverlay.addView(overlayMessage);

        LinearLayout actions = new LinearLayout(this);
        actions.setGravity(Gravity.CENTER);
        retryButton = sessionButton("立即重连", v -> {
            if (retryAction != null) {
                retryAction.run();
            }
        });
        retryButton.setVisibility(View.GONE);
        styleSessionButton(retryButton, Color.WHITE, MobileUi.BLUE, 0);
        LinearLayout.LayoutParams retryParams = new LinearLayout.LayoutParams(-2, -2);
        retryParams.setMarginEnd(dp(6));
        actions.addView(retryButton, retryParams);

        returnButton = sessionButton("取消连接", v -> finish());
        actions.addView(returnButton);
        centerOverlay.addView(actions);

        FrameLayout.LayoutParams overlayParams = new FrameLayout.LayoutParams(-2, -2, Gravity.CENTER);
        overlayParams.setMargins(dp(20), dp(4), dp(20), dp(4));
        stageLayout.addView(centerOverlay, overlayParams);
    }

    private JSONObject viewerConfig() throws JSONException {
        JSONObject cfg = new JSONObject();
        cfg.put("host", record.address);
        cfg.put("port", record.port);
        cfg.put("allowUdp", !record.tcpOnly);
        cfg.put("deviceId", store.viewerDeviceId());
        cfg.put("deviceName", store.viewerDeviceName());

        if (record.relayStrategy != null && !"direct".equals(record.relayStrategy)) {
            cfg.put("relayStrategy", record.relayStrategy);
            cfg.put("relayEndpoint", record.relayEndpoint);
            cfg.put("relayDeviceId", record.relayDeviceId);
            String relayKey = store.relays.loadAccessKey(record.relayEndpoint);
            if (relayKey != null && !relayKey.isEmpty()) cfg.put("relayAccessKey", relayKey);
            RelayNodeStore.RelayNode node = store.relays.find(record.relayEndpoint);
            if (node != null) {
                cfg.put("relayPeerAssist", node.peerAssist);
                if (!node.pinnedCertBase64.isEmpty()) cfg.put("relayPinnedCert", node.pinnedCertBase64);
            }
        }
        return cfg;
    }

    private void startApproval() {
        try {
            approvalHandle = NativeBridge.approvalStart(viewerConfig().toString());
            if (approvalHandle == 0) {
                showOverlay("无法发起授权", "请检查被控端地址或中继连接设置。", null, null, "返回");
                return;
            }
            approvalComparisonCode = null;
            comparisonConfirmed = false;
            pendingApprovedConnection = null;
            showOverlay("等待对方同意连接", "正在向被控设备发起授权请求。", null, null, "取消连接");
            uiHandler.post(approvalPollTask);
        } catch (JSONException e) {
            showOverlay("无法发起授权", "连接设置无效。", null, null, "返回");
        }
    }

    private boolean pollApproval() {
        try {
            JSONObject status = new JSONObject(NativeBridge.approvalStatus(approvalHandle));
            switch (status.getString("state")) {
                case "waiting":
                    return true;
                case "comparison":
                    String code = status.getString("comparison");
                    if (!code.equals(approvalComparisonCode)) {
                        approvalComparisonCode = code;
                        showApprovalComparison();
                    }
                    return true;
                case "approved":
                    approvalComparisonCode = status.getString("comparison");
                    pendingApprovedConnection = new SecureCredentialStore.ApprovedConnection(
                            status.getString("id"), status.getString("code"));
                    stopApproval();
                    if (comparisonConfirmed) finishApprovedConnection();
                    else showApprovalComparison();
                    return false;
                default:
                    String reason = status.optString("reason", "被控端未完成确认。");
                    stopApproval();
                    showOverlay("连接未获授权", reason, "重新申请", this::startApproval, "返回");
                    return false;
            }
        } catch (JSONException e) {
            stopApproval();
            showOverlay("连接未获授权", "无法读取被控端的授权状态。", "重新申请", this::startApproval, "返回");
            return false;
        }
    }

    private void showApprovalComparison() {
        showOverlay(comparisonConfirmed ? "等待对方同意连接" : "确认本次连接",
                "校验号 " + approvalComparisonCode + "\n请与被控端核对。号码一致时，双方分别确认。",
                comparisonConfirmed ? null : "校验号一致",
                comparisonConfirmed ? null : this::confirmApprovalComparison, "取消连接");
    }

    private void confirmApprovalComparison() {
        if (isFinishing() || approvalComparisonCode == null) return;
        comparisonConfirmed = true;
        if (pendingApprovedConnection != null) finishApprovedConnection();
        else showApprovalComparison();
    }

    private void finishApprovedConnection() {
        SecureCredentialStore.ApprovedConnection approved = pendingApprovedConnection;
        pendingApprovedConnection = null;
        approvalComparisonCode = null;
        try {
            store.secrets.saveApprovedConnection(record.id, approved);
        } catch (Exception e) {
            showOverlay("无法保存授权", "请检查设备的安全存储后重新连接。", "重新申请", this::startApproval, "返回");
            return;
        }
        showOverlay("正在建立加密连接", "已保存设备授权。", null, null, "取消连接");
        startNativeSession(approved.code, approved.id);
    }

    private void stopApproval() {
        if (approvalHandle == 0) return;
        NativeBridge.approvalStop(approvalHandle);
        approvalHandle = 0;
    }

    private void startNativeSession(String pairingCode, String approvedID) {
        try {
            appliedLongestEdge = record.longestEdge;
            appliedFps = record.framesPerSecond;
            appliedMbps = record.megabits;

            File clipStorage = new File(getFilesDir(), "session_clipboard");
            if (!clipStorage.exists()) {
                clipStorage.mkdirs();
            }

            JSONObject cfg = viewerConfig();
            cfg.put("code", pairingCode);
            cfg.put("approvedId", approvedID);
            cfg.put("longestEdge", record.longestEdge);
            cfg.put("framesPerSecond", record.framesPerSecond);
            cfg.put("megabits", record.megabits);
            cfg.put("autoReconnect", true);
            cfg.put("storageDir", clipStorage.getAbsolutePath());

            sessionHandle = NativeBridge.viewerStart(cfg.toString());
            if (sessionHandle == 0) {
                showOverlay("无法启动会话", "连接配置或中继密钥无效，请检查地址与配对码", null, null, "返回");
                return;
            }
            registerNetworkHandoffMonitor();
            polling = true;
            uiHandler.post(pollTask);
        } catch (Exception e) {
            showOverlay("启动异常", e.getMessage(), null, null, "返回");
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
        sendMacKey(macKeyCode, true, flags);
        sendMacKey(macKeyCode, false, flags);
        consumeOneShotModifiers();
    }

    private void sendMacKey(int code, boolean down, long flags) {
        try {
            JSONObject key = new JSONObject();
            key.put("op", "macKey");
            key.put("keyCode", code);
            key.put("down", down);
            key.put("repeat", false);
            key.put("flags", flags);
            NativeBridge.viewerCommand(sessionHandle, key.toString());
        } catch (Exception ignored) {
        }
    }

    private void sendDesktopKeyboardKey(int code) {
        if (!canInjectControl()) {
            return;
        }
        long flags = activeModifierFlags();
        if (!"windows".equals(hostPlatform) || flags == 0) {
            sendMacKeyTap(code, flags);
            return;
        }

        // Windows maintains a modifier state across events. Explicit key edges keep one-shot
        // combinations from affecting later input. The right Command wire key maps to Win.
        for (int i = 0; i < WINDOWS_VIRTUAL_MODIFIERS.length; i++) {
            long modifier = WINDOWS_VIRTUAL_MODIFIERS[i];
            if ((flags & modifier) != 0) {
                sendMacKey(WINDOWS_VIRTUAL_MODIFIER_KEYS[i], true, flags);
            }
        }
        sendMacKeyTap(code, flags);
        for (int i = WINDOWS_VIRTUAL_MODIFIERS.length - 1; i >= 0; i--) {
            long modifier = WINDOWS_VIRTUAL_MODIFIERS[i];
            if ((flags & modifier) != 0) {
                flags &= ~modifier;
                sendMacKey(WINDOWS_VIRTUAL_MODIFIER_KEYS[i], false, flags);
            }
        }
    }

    private void toggleKeyboardPanel() {
        if (keyboardPanelVisible) {
            hideSoftKeyboard();
            updateSessionChrome();
        } else {
            switchKeyboard(false);
        }
    }

    private void switchKeyboard(boolean computer) {
        if (!canInjectControl()) {
            return;
        }
        keyboardPanelVisible = true;
        computerKeyboardSelected = computer;
        updateSessionChrome();
        if (computer) {
            dismissInputMethod();
        } else {
            hiddenImeInput.post(() -> {
                if (!keyboardPanelVisible || computerKeyboardSelected || !canInjectControl()) {
                    return;
                }
                InputMethodManager imm = (InputMethodManager) getSystemService(Context.INPUT_METHOD_SERVICE);
                if (imm != null && hiddenImeInput.requestFocus()) {
                    resetImeSentinel();
                    keyboardRequested = imm.showSoftInput(hiddenImeInput, InputMethodManager.SHOW_IMPLICIT);
                }
            });
        }
    }

    private void dismissInputMethod() {
        if (keyboardRequested || keyboardVisible || hiddenImeInput.hasFocus()) {
            InputMethodManager imm = (InputMethodManager) getSystemService(Context.INPUT_METHOD_SERVICE);
            if (imm != null) {
                imm.hideSoftInputFromWindow(hiddenImeInput.getWindowToken(), 0);
            }
            stageLayout.requestFocus();
        }
        keyboardRequested = false;
    }

    private void hideSoftKeyboard() {
        keyboardPanelVisible = false;
        dismissInputMethod();
    }

    @Override
    public void onBackPressed() {
        if (keyboardPanelVisible) {
            hideSoftKeyboard();
            updateSessionChrome();
        } else {
            super.onBackPressed();
        }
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
        if (stickyCmd != 0) flags |= "windows".equals(hostPlatform) ? FLAG_WINDOWS : FLAG_COMMAND;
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
    public void onZoomChanged(float scale) {}

    @Override
    public void onDragChanged(boolean dragging) {
        draggingLabel.setVisibility(dragging ? View.VISIBLE : View.GONE);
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
        if (touchController != null) {
            touchController.cancelInteractions();
            touchController.releasePointerCaptureIfHeld();
            clearAllStickyModifiers();
        }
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
        stopApproval();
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
                        supportsShowDesktop = ev.optBoolean("showDesktop", false);
                        hostPlatform = ev.isNull("hostPlatform") ? "" : ev.optString("hostPlatform", "");
                        refreshModifierPills();
                        appliedLongestEdge = ev.optLong("longestEdge", appliedLongestEdge);
                        appliedFps = ev.optLong("framesPerSecond", appliedFps);
                        appliedMbps = ev.optLong("megabits", appliedMbps);
                        String remoteName = ev.optString("name", "");
                        String remoteId = ev.isNull("deviceId") ? "" : ev.optString("deviceId", "");
                        videoWidth = Math.max(2, ev.optInt("width", videoWidth));
                        videoHeight = Math.max(2, ev.optInt("height", videoHeight));
                        cursorView.setRemoteDimensions(videoWidth, videoHeight);
                        touchController.updateCursorVisibility();
                        if (decoder != null) {
                            decoder.updateDimensions(videoWidth, videoHeight);
                        }
                        if (!remoteName.isEmpty()) {
                            hudTitle.setText(remoteName);
                        }
                        updateSessionChrome();
                        store.updateConfirmedHost(record.id, remoteName, remoteId);
                        applyAspectFitLayout();
                        updateHudMetrics();
                        centerOverlay.setVisibility(View.GONE);
                        break;
                    }
                    case "control": {
                        if (hostCanControl && !ev.optBoolean("canControl", false)) {
                            touchController.cancelInteractions();
                        }
                        hostCanControl = ev.optBoolean("canControl", false);
                        touchController.updateCursorVisibility();
                        if (!canInjectControl()) {
                            clearAllStickyModifiers();
                            hideSoftKeyboard();
                        }
                        updateSessionChrome();
                        updateHudMetrics();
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
                        if (ev.optBoolean("inDisplay", false)) {
                            touchController.updateHostPosition(ev.optDouble("x", 0.5), ev.optDouble("y", 0.5));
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
                        updateRelayPath(ev.optString("state", ""), ev.optBoolean("viaTailnet", false));
                        updateHudMetrics();
                        break;
                    }
                    case "rtt": {
                        latestRttMs = ev.optDouble("milliseconds", -1);
                        updateHudMetrics();
                        break;
                    }
                    case "reconnecting": {
                        clearDisconnectedSessionUi();
                        int attempt = ev.optInt("attempt", 1);
                        int secs = Math.max(1, (int) Math.ceil(ev.optDouble("delaySeconds", 1.0)));
                        String reason = ev.optString("reason", "连接已中断");
                        String message = reason + "\n" + secs + " 秒后自动重试 · 第 " + attempt + " 次";
                        showOverlay("连接中断，正在重连", message, "立即重连",
                                () -> sendCommandJson("{\"op\":\"retryNow\"}"), "返回");
                        break;
                    }
                    case "retryConnecting": {
                        int attempt = ev.optInt("attempt", 1);
                        showOverlay("正在尝试重新连接", "第 " + attempt + " 次 · " + record.endpointLabel(),
                                null, null, "取消连接");
                        break;
                    }
                    case "retryDeferred": {
                        clearDisconnectedSessionUi();
                        showOverlay("等待重新连接", ev.optString("reason", ""),
                                "立即重连", () -> sendCommandJson("{\"op\":\"retryNow\"}"), "返回");
                        break;
                    }
                    case "ended": {
                        clearDisconnectedSessionUi();
                        boolean canRetry = ev.optBoolean("retryable", false)
                                && !ev.optBoolean("localStop", false) && !ev.optBoolean("hostEnded", false);
                        String reason = ev.optString("reason", "会话已结束");
                        showOverlay(canRetry ? "无法连接此设备" : "连接已结束", reason,
                                canRetry ? "重试连接" : null, canRetry ? this::recreate : null, "返回");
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
        if (!connected) {
            return;
        }
        List<String> labels = new ArrayList<>();
        List<Runnable> actions = new ArrayList<>();

        labels.add("旋转屏幕");
        actions.add(this::rotateSession);
        if (canInjectControl()) {
            boolean trackpad = touchController.getTouchMode() == TouchInputController.MODE_TRACKPAD;
            labels.add("操作方式 · " + (trackpad ? "鼠标指针" : "屏幕触控"));
            actions.add(this::showInputModeDialog);
            labels.add(trackpad
                    ? (showPointerButtons ? "隐藏鼠标按键" : "显示鼠标按键")
                    : (showVirtualMouse ? "隐藏虚拟鼠标" : "显示虚拟鼠标"));
            actions.add(() -> {
                if (trackpad) {
                    showPointerButtons = !showPointerButtons;
                } else {
                    showVirtualMouse = !showVirtualMouse;
                    expandedVirtualMouse = false;
                }
                updateMouseControls();
            });
        }
        if (remoteDisplays.size() > 1) {
            labels.add("显示器 · " + remoteDisplays.size() + " 台");
            actions.add(this::showDisplayPickerDialog);
        }
        if (supportsLiveSettings) {
            labels.add("画质 · " + appliedLongestEdge + "p / " + appliedFps + " fps");
            actions.add(this::showQualityPickerDialog);
        }
        if (supportsRemoteAudio) {
            labels.add(remoteAudioEnabled ? "关闭远端声音" : "播放远端声音");
            actions.add(this::toggleRemoteAudio);
        }
        if (hostCanControl) {
            labels.add(viewOnly ? "退出仅观看" : "仅观看");
            actions.add(this::toggleViewOnly);
        }
        if (canInjectControl()) {
            labels.add("电脑键盘");
            actions.add(() -> switchKeyboard(true));
            labels.add("键入密码");
            actions.add(this::showSecurePasswordDialog);
        }
        if (supportsInputActions && canInjectControl()) {
            labels.add("切换远端输入源");
            actions.add(() -> sendCommandJson("{\"op\":\"inputAction\",\"action\":\"switchInputSource\"}"));
        }
        if (touchController.getZoomScale() > 1.02f) {
            labels.add("重置画面缩放");
            actions.add(touchController::resetZoom);
        }
        if (supportsClipboardSync) {
            labels.add("剪贴板与文件");
            actions.add(this::showClipboardAndFilesDialog);
        }
        if (supportsDesktopActions && canInjectControl()) {
            labels.add("远端桌面空间");
            actions.add(this::showDesktopActionsDialog);
        }
        if (supportsSessionEffects) {
            labels.add("被控端隐私与节能");
            actions.add(this::showSessionEffectsDialog);
        }
        if (supportsSessionUnlock && hostCanControl) {
            labels.add("远端锁屏密码解锁" + (remoteScreenLocked ? " · 已锁屏" : ""));
            actions.add(this::showRemoteUnlockDialog);
        }
        labels.add("全屏 · 隐藏工具栏");
        actions.add(() -> setToolsExpanded(false));
        labels.add("连接详情");
        actions.add(this::showConnectionDetails);

        LinearLayout list = new LinearLayout(this);
        list.setOrientation(LinearLayout.VERTICAL);
        list.setPadding(dp(15), 0, dp(15), dp(6));
        ScrollView scroll = new ScrollView(this);
        scroll.addView(list);
        AlertDialog dialog = new AlertDialog.Builder(this)
                .setTitle("操作")
                .setView(scroll)
                .setNegativeButton("关闭", null)
                .create();
        for (int i = 0; i < labels.size(); i++) {
            Runnable action = actions.get(i);
            Button row = sessionButton(labels.get(i), v -> {
                dialog.dismiss();
                if (connected) {
                    action.run();
                }
            });
            row.setGravity(Gravity.START | Gravity.CENTER_VERTICAL);
            LinearLayout.LayoutParams params = new LinearLayout.LayoutParams(-1, -2);
            params.topMargin = dp(5);
            list.addView(row, params);
        }
        dialog.show();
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
        String overview = "windows".equals(hostPlatform) ? "窗口总览" : "打开调度中心 (Mission Control)";
        String[] labels = {"切到左一桌面空间", overview, "切到右一桌面空间"};
        String[] ops = {"previousSpace", "missionControl", "nextSpace"};
        new AlertDialog.Builder(this)
                .setTitle("远端桌面空间")
                .setItems(labels, (d, which) -> sendDesktopAction(ops[which]))
                .setNegativeButton("取消", null)
                .show();
    }

    private void sendDesktopAction(String action) {
        boolean supported = "showDesktop".equals(action) ? supportsShowDesktop : supportsDesktopActions;
        if (supported && canInjectControl()) {
            try {
                JSONObject cmd = new JSONObject();
                cmd.put("op", "desktopAction");
                cmd.put("action", action);
                NativeBridge.viewerCommand(sessionHandle, cmd.toString());
            } catch (Exception ignored) {
            }
        }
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

    private void updateRelayPath(String state, boolean viaTailnet) {
        if (viaTailnet) {
            String name = state.startsWith("headscale") ? "Headscale" : "Tailscale";
            String mode = state.substring(Math.min(name.length(), state.length()));
            if (mode.equals("Direct")) {
                relayPathStatus = name + " · P2P 直连";
            } else if (mode.startsWith("Derp")) {
                relayPathStatus = name + " · DERP 中继";
            } else {
                relayPathStatus = name;
            }
            return;
        }
        relayPathStatus = switch (state) {
            case "directHost" -> "打洞直连 · 局域网";
            case "directSrflx", "directPrflx" -> "打洞直连 · P2P";
            case "checking" -> "中继 · 正在探测直连";
            case "relayFaster", "relay", "unreachable" -> "自建中继";
            case "direct" -> "";
            default -> relayPathStatus;
        };
    }

    private String liveRouteLabel() {
        String route = relayPathStatus.isEmpty() ? "直连" : relayPathStatus;
        return record.tcpOnly ? route + " · TCP" : route;
    }

    private String rttLabel() {
        return latestRttMs >= 0 && Double.isFinite(latestRttMs)
                ? String.format(Locale.US, "%.0f ms", latestRttMs) : "";
    }

    private void updateHudMetrics() {
        if (!connected) {
            return;
        }
        String latency = rttLabel();
        String status = liveRouteLabel();
        if (!latency.isEmpty()) {
            status += " · " + latency;
        }
        if (viewOnly || !hostCanControl) {
            status += " · 仅观看";
        }
        hudMetrics.setText(status);
    }

    private void showConnectionDetails() {
        StringBuilder details = new StringBuilder("设备：").append(hudTitle.getText());
        if (connected) {
            details.append("\n状态：已连接");
            details.append("\n本机型号：").append(Build.MODEL).append(" · Android ").append(Build.VERSION.RELEASE);
            details.append("\n实际线路：").append(liveRouteLabel());
            String latency = rttLabel();
            if (!latency.isEmpty()) {
                details.append("\n控制往返延迟：").append(latency);
            }
            details.append("\n视频尺寸：").append(videoWidth).append(" × ").append(videoHeight);
            if (pictureReady && decoder != null && decoder.currentCodec() >= 0) {
                details.append(" · ").append(decoder.currentCodec() == 1 ? "HEVC" : "H.264");
            }
            if (mediaCommitted) {
                details.append("\n媒体流已就绪");
            }
            if (decoder != null) {
                details.append("\n").append(decoder.diagnosticSummary());
            }
            details.append("\n输入：").append(canInjectControl() ? "可控制" : "仅观看");
            if (remoteAudioEnabled) {
                details.append("\n远端声音已开启");
            }
        } else {
            details.append("\n状态：").append(overlayTitle.getText());
            if (overlayMessage.length() > 0) {
                details.append("\n").append(overlayMessage.getText());
            }
        }
        new AlertDialog.Builder(this)
                .setTitle("连接详情")
                .setMessage(details)
                .setPositiveButton("关闭", null)
                .show();
    }

    private void clearDisconnectedSessionUi() {
        touchController.cancelInteractions();
        connected = false;
        pictureReady = false;
        mediaCommitted = false;
        remoteAudioEnabled = false;
        latestRttMs = -1;
        relayPathStatus = "";
        clearAllStickyModifiers();
        hideSoftKeyboard();
        touchController.releasePointerCaptureIfHeld();
        cursorView.setCursorVisible(false);
        stopAudioPlayer();
        updateSessionChrome();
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
        cursorView.post(touchController::onStageLayoutChanged);
    }

    private void showOverlay(String title, String message, String retryLabel,
                             Runnable retry, String returnLabel) {
        hudMetrics.setText(title);
        overlayTitle.setText(title);
        overlayMessage.setText(message == null ? "" : message);
        overlayMessage.setVisibility(overlayMessage.length() == 0 ? View.GONE : View.VISIBLE);
        retryAction = retry;
        retryButton.setText(retryLabel);
        retryButton.setVisibility(retry != null ? View.VISIBLE : View.GONE);
        returnButton.setText(returnLabel);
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
