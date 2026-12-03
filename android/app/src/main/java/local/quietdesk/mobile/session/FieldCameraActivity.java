package local.quietdesk.mobile.session;

import android.Manifest;
import android.app.Activity;
import android.content.Context;
import android.content.Intent;
import android.content.pm.PackageManager;
import android.graphics.Bitmap;
import android.graphics.Canvas;
import android.graphics.Color;
import android.graphics.Paint;
import android.graphics.RectF;
import android.hardware.camera2.CameraAccessException;
import android.hardware.camera2.CameraManager;
import android.os.Bundle;
import android.os.Handler;
import android.os.Looper;
import android.os.SystemClock;
import android.text.InputType;
import android.view.Surface;
import android.view.MotionEvent;
import android.view.KeyEvent;
import android.view.View;
import android.view.WindowManager;
import android.view.inputmethod.InputMethodManager;
import android.widget.AdapterView;
import android.widget.ArrayAdapter;
import android.widget.Button;
import android.widget.EditText;
import android.widget.LinearLayout;
import android.widget.ScrollView;
import android.widget.Spinner;
import android.widget.TextView;
import java.util.ArrayList;
import java.util.List;
import java.util.Locale;
import local.quietdesk.mobile.AppLanguage;
import local.quietdesk.mobile.MobileUi;
import local.quietdesk.mobile.core.NativeBridge;
import local.quietdesk.mobile.qr.QrScannerActivity;
import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;

public final class FieldCameraActivity extends Activity {
    private static final int SCAN = 1;
    private static final int CAMERA_PERMISSION = 2;
    private static final int MICROPHONE_PERMISSION = 3;
    private static final String PERMISSION_LOST = "相机访问已关闭或画面中断，共享已停止";
    private final Handler main = new Handler(Looper.getMainLooper());
    private final Runnable pollTask = this::poll;
    private long handle;
    private long lastSample;
    private String technician;
    private String pendingConsent;
    private boolean admitted;
    private boolean frozen;
    private boolean ready;
    private boolean resetting;
    private FieldCameraCapture capture;
    private FieldCameraCapture.Lens activeLens;
    private int activeRotation;
    private List<FieldCameraCapture.Lens> lenses;
    private TextView status;
    private TextView invitation;
    private LinearLayout entry;
    private LinearLayout approval;
    private Spinner lensChoice;
    private Button approve;
    private Button deny;
    private Button stop;
    private Button freeze;
    private Button voiceToggle;
    private Button talk;
    private TextView voiceStatus;
    private SessionAudio audio;
    private long pendingMicrophone;
    private long playbackEpoch;
    private boolean permissionWasGranted;
    private EditText code;
    private Preview preview;

    @Override protected void attachBaseContext(Context base) {
        super.attachBaseContext(AppLanguage.wrap(base));
    }

    @Override protected void onCreate(Bundle state) {
        super.onCreate(state);
        getWindow().addFlags(WindowManager.LayoutParams.FLAG_SECURE | WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON);
        MobileUi ui = new MobileUi(this);
        LinearLayout root = ui.vertical();
        root.setBackgroundColor(ui.page);
        ui.applySystemInsets(root, ui.page, ui.page);
        ScrollView scroll = new ScrollView(this);
        LinearLayout body = ui.vertical();
        body.setPadding(ui.dp(16), ui.dp(8), ui.dp(16), ui.dp(16));
        scroll.addView(body);
        root.addView(scroll, new LinearLayout.LayoutParams(-1, 0, 1));
        TextView title = ui.text("现场摄像协助", 22, ui.text, true);
        title.setAccessibilityHeading(true);
        body.addView(title);
        status = ui.text("输入或扫描技术员提供的协助码，或生成新的邀请。", 16, ui.text, false);
        status.setAccessibilityLiveRegion(View.ACCESSIBILITY_LIVE_REGION_POLITE);
        body.addView(status);
        invitation = ui.text("", 19, ui.text, true);
        invitation.setVisibility(View.GONE);
        body.addView(invitation);

        entry = ui.vertical();
        body.addView(entry);
        code = ui.input("协助码", "", InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_FLAG_CAP_CHARACTERS
                | InputType.TYPE_TEXT_FLAG_NO_SUGGESTIONS);
        code.setSingleLine(true);
        code.setSaveEnabled(false);
        code.setImportantForAutofill(View.IMPORTANT_FOR_AUTOFILL_NO);
        entry.addView(code);
        Button enter = ui.button("使用协助码", true);
        enter.setOnClickListener(v -> start(code.getText().toString()));
        entry.addView(enter);
        Button scan = ui.button("扫描协助码", false);
        scan.setOnClickListener(v -> startActivityForResult(new Intent(this, QrScannerActivity.class)
                .putExtra(QrScannerActivity.EXTRA_FIELD_ASSISTANCE, true), SCAN));
        entry.addView(scan);
        Button create = ui.button("生成协助码", false);
        create.setOnClickListener(v -> start(null));
        entry.addView(create);

        TextView label = ui.text("后置镜头", 15, ui.text, true);
        body.addView(label);
        lensChoice = new Spinner(this);
        lensChoice.setId(View.generateViewId());
        lensChoice.setSaveEnabled(false);
        lensChoice.setMinimumHeight(ui.dp(48));
        label.setLabelFor(lensChoice.getId());
        body.addView(lensChoice);
        try {
            lenses = FieldCameraCapture.lenses(getSystemService(CameraManager.class));
        } catch (CameraAccessException error) {
            lenses = List.of();
        }
        List<String> lensLabels = new ArrayList<>();
        for (int i = 0; i < lenses.size(); i++) lensLabels.add("后置镜头 " + (i + 1));
        ArrayAdapter<String> options = new ArrayAdapter<>(this, android.R.layout.simple_spinner_item, lensLabels);
        options.setDropDownViewResource(android.R.layout.simple_spinner_dropdown_item);
        lensChoice.setAdapter(options);
        lensChoice.setOnItemSelectedListener(new AdapterView.OnItemSelectedListener() {
            @Override public void onItemSelected(AdapterView<?> parent, View view, int position, long id) {
                if (admitted && !lenses.get(position).equals(activeLens)) changeLens();
            }
            @Override public void onNothingSelected(AdapterView<?> parent) {}
        });
        if (lenses.isEmpty()) {
            status.setText("设备没有可用的后置摄像头。");
            enter.setEnabled(false);
            scan.setEnabled(false);
            create.setEnabled(false);
        }

        approval = ui.vertical();
        approval.setVisibility(View.GONE);
        body.addView(approval);
        approve = ui.button("同意并开始共享后置摄像头", true);
        approve.setOnClickListener(v -> requestConsent());
        approval.addView(approve);
        deny = ui.button("拒绝邀请", false);
        deny.setOnClickListener(v -> decide(false, technician));
        approval.addView(deny);

        preview = new Preview();
        preview.setContentDescription("共享画面");
        preview.setVisibility(View.GONE);
        body.addView(preview, new LinearLayout.LayoutParams(-1, ui.dp(260)));
        freeze = ui.button("冻结画面", false);
        freeze.setVisibility(View.GONE);
        freeze.setOnClickListener(v -> resetStream(!frozen));
        body.addView(freeze);
        audio = new SessionAudio(this, () -> handle, null,
                active -> talk.setText(active ? "正在说话" : "按住说话"),
                () -> disableVoice("音频设备或焦点已变化，可重新开启语音。"), true);
        voiceToggle = ui.button("开启双向语音", false);
        voiceToggle.setVisibility(View.GONE);
        voiceToggle.setOnClickListener(v -> {
            if (audio.isListening()) {
                disableVoice("");
            } else if (audio.setListening(true)) {
                permissionWasGranted = microphoneAllowed();
                voiceStatus.setText("");
                updateVoice();
            } else {
                voiceStatus.setText("音频暂不可用，可继续摄像协助。");
            }
        });
        body.addView(voiceToggle);
        talk = ui.button("按住说话", false);
        talk.setVisibility(View.GONE);
        talk.setOnTouchListener((v, event) -> {
            switch (event.getActionMasked()) {
                case MotionEvent.ACTION_DOWN -> {
                    v.getParent().requestDisallowInterceptTouchEvent(true);
                    v.setPressed(true);
                    beginTalk();
                }
                case MotionEvent.ACTION_UP, MotionEvent.ACTION_CANCEL, MotionEvent.ACTION_POINTER_DOWN -> {
                    v.setPressed(false);
                    audio.stopTalking();
                }
                case MotionEvent.ACTION_MOVE -> {
                    if (event.getX() < 0 || event.getY() < 0
                            || event.getX() >= v.getWidth() || event.getY() >= v.getHeight()) {
                        v.setPressed(false);
                        audio.stopTalking();
                    }
                }
            }
            return true;
        });
        talk.setOnKeyListener((v, key, event) -> {
            if (key != KeyEvent.KEYCODE_SPACE && key != KeyEvent.KEYCODE_ENTER && key != KeyEvent.KEYCODE_DPAD_CENTER)
                return false;
            if (event.getAction() == KeyEvent.ACTION_DOWN && event.getRepeatCount() == 0) beginTalk();
            if (event.getAction() == KeyEvent.ACTION_UP) audio.stopTalking();
            return true;
        });
        talk.setOnFocusChangeListener((v, focused) -> { if (!focused) audio.stopTalking(); });
        body.addView(talk);
        voiceStatus = ui.text("", 14, ui.text, false);
        voiceStatus.setAccessibilityLiveRegion(View.ACCESSIBILITY_LIVE_REGION_POLITE);
        body.addView(voiceStatus);
        stop = ui.button("关闭", false);
        stop.setOnClickListener(v -> {
            if (handle == 0) finish();
            else stop("摄像协助已停止");
        });
        LinearLayout.LayoutParams stopLayout = new LinearLayout.LayoutParams(-1, -2);
        stopLayout.setMargins(ui.dp(16), ui.dp(8), ui.dp(16), ui.dp(8));
        root.addView(stop, stopLayout);
        setContentView(root);
    }

    private void start(String input) {
        if (handle != 0 || lenses.isEmpty()) return;
        String normalized = input == null ? "" : input.trim().toUpperCase(Locale.ROOT);
        if (input != null && !normalized.matches("[23456789ABCDEFGHJKLMNPQRSTUVWXYZ]{16}")) {
            status.setText("请输入有效的 16 位协助码。");
            return;
        }
        handle = NativeBridge.fieldCameraStart(normalized);
        if (handle == 0) {
            status.setText("请登录已启用临时协助的账号服务器。");
            return;
        }
        getSystemService(InputMethodManager.class).hideSoftInputFromWindow(code.getWindowToken(), 0);
        code.setText("");
        entry.setVisibility(View.GONE);
        status.setText("正在联系协助服务…");
        stop.setText("停止");
        main.post(pollTask);
    }

    @Override protected void onActivityResult(int request, int result, Intent data) {
        super.onActivityResult(request, result, data);
        if (request == SCAN && result == RESULT_OK && data != null) {
            String value = data.getStringExtra(QrScannerActivity.EXTRA_CODE);
            if (value != null) start(value);
        }
    }

    private void requestConsent() {
        if (technician == null || pendingConsent != null) return;
        if (cameraAllowed()) {
            decide(true, technician);
        } else {
            pendingConsent = technician;
            approve.setEnabled(false);
            deny.setEnabled(false);
            requestPermissions(new String[] {Manifest.permission.CAMERA}, CAMERA_PERMISSION);
        }
    }

    @Override public void onRequestPermissionsResult(int request, String[] permissions, int[] results) {
        super.onRequestPermissionsResult(request, permissions, results);
        if (request == MICROPHONE_PERMISSION) {
            boolean current = pendingMicrophone != 0 && pendingMicrophone == handle;
            pendingMicrophone = 0;
            if (current && audio.isListening()) {
                permissionWasGranted = microphoneAllowed();
                if (permissionWasGranted) voiceStatus.setText("麦克风已授权，请重新按住说话。");
                else disableVoice("麦克风未获准，可继续摄像协助。");
            }
            return;
        }
        if (request != CAMERA_PERMISSION || pendingConsent == null || handle == 0) return;
        String shown = pendingConsent;
        pendingConsent = null;
        if (!cameraAllowed()) {
            stop("应用的相机权限未获准，共享未启动");
        } else if (!shown.equals(technician)) {
            stop("技术员已更换，请重新发起邀请");
        } else {
            decide(true, shown);
        }
    }

    private void decide(boolean allow, String shown) {
        if (shown == null || !NativeBridge.fieldCameraDecision(handle, allow, shown)) {
            stop("摄像协助连接已结束");
            return;
        }
        technician = null;
        approval.setVisibility(View.GONE);
        status.setText(allow ? "正在连接技术员…" : "正在拒绝邀请…");
    }

    private boolean cameraAllowed() {
        return checkSelfPermission(Manifest.permission.CAMERA) == PackageManager.PERMISSION_GRANTED;
    }

    private boolean microphoneAllowed() {
        return checkSelfPermission(Manifest.permission.RECORD_AUDIO) == PackageManager.PERMISSION_GRANTED;
    }

    private void beginTalk() {
        if (!admitted || !audio.isListening() || !hasWindowFocus() || pendingMicrophone != 0) return;
        if (!microphoneAllowed()) {
            pendingMicrophone = handle;
            requestPermissions(new String[] {Manifest.permission.RECORD_AUDIO}, MICROPHONE_PERMISSION);
        } else if (!audio.startTalking(0)) {
            voiceStatus.setText("语音暂不可用，请重新按住说话。");
        } else {
            permissionWasGranted = true;
            voiceStatus.setText("");
        }
    }

    private void disableVoice(String status) {
        audio.suspend();
        playbackEpoch = 0;
        permissionWasGranted = false;
        voiceStatus.setText(status);
        updateVoice();
    }

    private void updateVoice() {
        boolean enabled = audio.isListening();
        voiceToggle.setText(enabled ? "关闭双向语音" : "开启双向语音");
        talk.setVisibility(enabled ? View.VISIBLE : View.GONE);
        if (!enabled) talk.setPressed(false);
    }

    @Override public void onWindowFocusChanged(boolean focused) {
        super.onWindowFocusChanged(focused);
        if (!focused && audio != null) {
            audio.stopTalking();
            if (talk != null) talk.setPressed(false);
        }
    }

    private void poll() {
        if (handle == 0) return;
        if (admitted && (!cameraAllowed() || SystemClock.elapsedRealtime() - lastSample > 4000)) {
            stop(PERMISSION_LOST);
            return;
        }
        try {
            JSONArray events = new JSONArray(NativeBridge.fieldCameraPoll(handle));
            for (int i = 0; i < events.length(); i++) {
                JSONObject event = events.getJSONObject(i);
                switch (event.getString("event")) {
                    case "waiting" -> {
                        status.setText("等待技术员领取邀请");
                        String displayCode = event.getString("code");
                        invitation.setText("发给技术员的协助码\n" + displayCode);
                        invitation.setVisibility(View.VISIBLE);
                    }
                    case "confirm" -> {
                        technician = event.getString("technician");
                        String displayName = technician.replaceAll("[\\p{Cc}\\p{Cf}]", " ");
                        status.setText("请核对技术员身份\n" + displayName);
                        approval.setVisibility(View.VISIBLE);
                        approve.setEnabled(pendingConsent == null);
                        deny.setEnabled(pendingConsent == null);
                        invitation.setVisibility(View.GONE);
                    }
                    case "connecting" -> status.setText("正在建立加密连接…");
                    case "admitted" -> {
                        admitted = true;
                        voiceToggle.setVisibility(event.optBoolean("voice") ? View.VISIBLE : View.GONE);
                        status.setText("正在启动后置摄像头…");
                        preview.setVisibility(View.VISIBLE);
                        freeze.setVisibility(View.VISIBLE);
                        freeze.setEnabled(false);
                        openLens();
                    }
                    case "ready" -> ready = !resetting;
                    case "reset" -> {
                        frozen = event.getBoolean("frozen");
                        resetting = false;
                        updateFreeze();
                        preview.describe();
                    }
                    case "mark" -> {
                        if (frozen && !resetting) preview.addMarks(event.getJSONArray("points"));
                    }
                    case "clear" -> preview.clearMarks();
                    case "ended" -> {
                        stop(event.getString("message"));
                        return;
                    }
                }
            }
        } catch (JSONException error) {
            stop("摄像协助响应无效");
            return;
        }
        if (audio.isListening()) {
            if (permissionWasGranted && !microphoneAllowed()) {
                disableVoice("麦克风权限已撤回，可继续摄像协助。");
            } else {
                long epoch = NativeBridge.fieldCameraVoiceEpoch(handle);
                if (playbackEpoch != epoch) {
                    playbackEpoch = epoch;
                    audio.voiceEpoch(epoch);
                }
            }
        }
        if (admitted && !frozen && !resetting && activeRotation != displayDegrees()) changeLens();
        main.postDelayed(pollTask, 50);
    }

    private void openLens() {
        if (capture != null) capture.close();
        activeLens = lenses.get(lensChoice.getSelectedItemPosition());
        activeRotation = displayDegrees();
        lastSample = SystemClock.elapsedRealtime();
        capture = new FieldCameraCapture(getSystemService(CameraManager.class), activeLens, activeRotation, main,
                this::publishFrame, () -> stop(PERMISSION_LOST));
    }

    private int displayDegrees() {
        return switch (getDisplay().getRotation()) {
            case Surface.ROTATION_90 -> 90;
            case Surface.ROTATION_180 -> 180;
            case Surface.ROTATION_270 -> 270;
            default -> 0;
        };
    }

    private void publishFrame(FieldCameraCapture.Frame frame) {
        lastSample = SystemClock.elapsedRealtime();
        if (!cameraAllowed()) {
            stop(PERMISSION_LOST);
        } else if (admitted && ready && !frozen && !resetting) {
            ready = false;
            if (!NativeBridge.fieldCameraFrame(handle, frame.jpeg())) {
                stop("摄像协助连接已结束");
                return;
            }
            boolean first = preview.frame == null;
            preview.setFrame(frame.image());
            if (first) {
                status.setText("后置摄像头正在共享");
                updateFreeze();
            }
        }
    }

    private void changeLens() {
        if (resetStream(false)) openLens();
    }

    private boolean resetStream(boolean freezeFrame) {
        if (handle == 0) return false;
        if (!NativeBridge.fieldCameraReset(handle, freezeFrame)) {
            stop("摄像协助连接已结束");
            return false;
        }
        resetting = true;
        ready = false;
        freeze.setEnabled(false);
        lensChoice.setEnabled(false);
        preview.clearMarks();
        if (!freezeFrame) {
            preview.setFrame(null);
            status.setText("正在等待新的后置摄像头画面…");
        } else {
            status.setText("画面已冻结，技术员可以在画面上标记");
        }
        return true;
    }

    private void updateFreeze() {
        freeze.setText(frozen ? "恢复实时画面" : "冻结画面");
        freeze.setEnabled(!resetting && preview.frame != null);
        lensChoice.setEnabled(!resetting);
    }

    private void stop(String reason) {
        if (handle == 0) return;
        disableVoice("");
        pendingMicrophone = 0;
        voiceToggle.setVisibility(View.GONE);
        if (capture != null) capture.close();
        capture = null;
        NativeBridge.fieldCameraStop(handle);
        handle = 0;
        admitted = frozen = ready = resetting = false;
        technician = pendingConsent = null;
        main.removeCallbacks(pollTask);
        preview.setFrame(null);
        preview.clearMarks();
        preview.setVisibility(View.GONE);
        freeze.setVisibility(View.GONE);
        invitation.setText("");
        invitation.setVisibility(View.GONE);
        approval.setVisibility(View.GONE);
        entry.setVisibility(View.VISIBLE);
        lensChoice.setEnabled(true);
        stop.setText("关闭");
        status.setText(reason);
    }

    @Override protected void onPause() {
        audio.stopTalking();
        if (pendingConsent == null && pendingMicrophone == 0) stop("已离开现场摄像页面。重新共享须发起邀请并再次同意。");
        super.onPause();
    }

    @Override protected void onStop() {
        stop("已离开现场摄像页面。重新共享须发起邀请并再次同意。");
        super.onStop();
    }

    private final class Preview extends View {
        private final Paint paint = new Paint(Paint.ANTI_ALIAS_FLAG | Paint.FILTER_BITMAP_FLAG);
        private final RectF area = new RectF();
        private final List<android.graphics.PointF> marks = new ArrayList<>();
        private Bitmap frame;

        Preview() {
            super(FieldCameraActivity.this);
            setBackgroundColor(Color.BLACK);
        }

        void setFrame(Bitmap frame) {
            this.frame = frame;
            invalidate();
        }

        void addMarks(JSONArray points) throws JSONException {
            for (int i = 0; i < points.length(); i++) {
                JSONObject point = points.getJSONObject(i);
                marks.add(new android.graphics.PointF(point.getInt("x") / 10000f, point.getInt("y") / 10000f));
            }
            describe();
            invalidate();
        }

        void clearMarks() {
            marks.clear();
            describe();
            invalidate();
        }

        void describe() {
            setContentDescription(frozen && !resetting ? "冻结画面，" + marks.size() + " 个标记" : "共享画面");
        }

        @Override protected void onDraw(Canvas canvas) {
            if (frame == null) return;
            float scale = Math.min((float) getWidth() / frame.getWidth(), (float) getHeight() / frame.getHeight());
            float width = scale * frame.getWidth();
            float height = scale * frame.getHeight();
            area.set((getWidth() - width) / 2, (getHeight() - height) / 2,
                    (getWidth() + width) / 2, (getHeight() + height) / 2);
            canvas.drawBitmap(frame, null, area, paint);
            canvas.save();
            canvas.clipRect(area);
            float radius = 7 * getResources().getDisplayMetrics().density;
            for (android.graphics.PointF mark : marks) {
                float x = area.left + mark.x * width;
                float y = area.top + mark.y * height;
                paint.setColor(Color.WHITE);
                canvas.drawCircle(x, y, radius, paint);
                paint.setColor(0xffffb020);
                canvas.drawCircle(x, y, radius * 0.7f, paint);
            }
            canvas.restore();
        }
    }
}
