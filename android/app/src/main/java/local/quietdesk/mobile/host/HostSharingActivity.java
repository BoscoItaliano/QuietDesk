package local.quietdesk.mobile.host;

import android.Manifest;
import android.app.Activity;
import android.app.AlertDialog;
import android.content.ClipData;
import android.content.ClipboardManager;
import android.content.Context;
import android.content.Intent;
import android.content.pm.PackageManager;
import android.graphics.Bitmap;
import android.graphics.Color;
import android.graphics.Typeface;
import android.graphics.drawable.GradientDrawable;
import android.media.projection.MediaProjectionManager;
import android.net.Uri;
import android.os.Build;
import android.os.Bundle;
import android.provider.Settings;
import android.util.TypedValue;
import android.view.Gravity;
import android.view.View;
import android.widget.AdapterView;
import android.widget.ArrayAdapter;
import android.widget.Button;
import android.widget.CheckBox;
import android.widget.ImageView;
import android.widget.LinearLayout;
import android.widget.ScrollView;
import android.widget.Spinner;
import android.widget.TextView;
import android.widget.Toast;
import java.net.Inet4Address;
import java.net.InetAddress;
import java.net.NetworkInterface;
import java.util.ArrayList;
import java.util.Collections;
import java.util.List;
import local.quietdesk.mobile.core.NativeBridge;
import local.quietdesk.mobile.storage.DeviceRecordStore;
import org.json.JSONArray;
import org.json.JSONObject;

/**
 * Android Host Mode (`M-WP8`) configuration, permission verification, offline QR invitation
 * rendering, and live session status screen.
 */
public final class HostSharingActivity extends Activity implements HostCaptureService.SnapshotListener {
    private static final int REQ_MEDIA_PROJECTION = 4101;
    private static final int REQ_RECORD_AUDIO = 4102;
    private static final int REQ_POST_NOTIFICATIONS = 4103;

    private DeviceRecordStore store;
    private String pairingCode = "";
    private boolean codeRevealed = false;
    private boolean desiredAllowControl = true;
    private boolean desiredAudioEnabled = false;

    private TextView statusBadge;
    private TextView viewerBanner;
    private Button disconnectViewerBtn;
    private Button toggleShareBtn;

    private TextView a11yStatusText;
    private CheckBox allowControlCheck;
    private CheckBox shareAudioCheck;

    private TextView addressSummaryText;
    private TextView relaySummaryText;
    private TextView deviceUuidText;
    private TextView pairingCodeText;

    private AlertDialog activeQrDialog = null;
    private final List<String> cachedTailnetAddresses = new ArrayList<>();

    @Override
    protected void onCreate(Bundle savedInstanceState) {
        super.onCreate(savedInstanceState);
        store = new DeviceRecordStore(this);
        pairingCode = HostCaptureService.loadOrGeneratePersistedPairingCode(store);
        HostCaptureService.HostSnapshot snap = HostCaptureService.currentSnapshot();
        desiredAllowControl = snap.allowControl;
        desiredAudioEnabled = snap.audioEnabled;
        buildUi();
        refreshTailnetAddressesAsync();
    }

    @Override
    protected void onStart() {
        super.onStart();
        HostCaptureService.addListener(this);
        refreshPermissionAndAddressState();
        refreshTailnetAddressesAsync();
    }

    @Override
    protected void onResume() {
        super.onResume();
        refreshPermissionAndAddressState();
    }

    @Override
    protected void onPause() {
        // Anti-snooping: immediately dismiss any visible offline QR code when leaving foreground.
        dismissQrDialog();
        super.onPause();
    }

    @Override
    protected void onStop() {
        HostCaptureService.removeListener(this);
        super.onStop();
    }

    @Override
    public void onSnapshot(HostCaptureService.HostSnapshot snap) {
        if (snap.pairingCode != null && !snap.pairingCode.isEmpty()) {
            pairingCode = snap.pairingCode;
        }
        renderSnapshot(snap);
    }

    private void buildUi() {
        ScrollView scroll = new ScrollView(this);
        scroll.setFillViewport(true);
        scroll.setBackgroundColor(Color.parseColor("#F5F7FB"));

        LinearLayout root = new LinearLayout(this);
        root.setOrientation(LinearLayout.VERTICAL);
        int pad = dp(18);
        root.setPadding(pad, dp(24), pad, pad);

        // Top header row
        LinearLayout topRow = new LinearLayout(this);
        topRow.setOrientation(LinearLayout.HORIZONTAL);
        topRow.setGravity(Gravity.CENTER_VERTICAL);

        Button backBtn = new Button(this);
        backBtn.setText("← 返回");
        backBtn.setAllCaps(false);
        backBtn.setOnClickListener(v -> finish());
        topRow.addView(backBtn);

        TextView header = new TextView(this);
        header.setText("共享此安卓屏幕（被控端）");
        header.setTextColor(Color.parseColor("#182232"));
        header.setTextSize(TypedValue.COMPLEX_UNIT_SP, 20);
        header.setTypeface(Typeface.DEFAULT_BOLD);
        header.setPadding(dp(10), 0, 0, 0);
        topRow.addView(header);
        root.addView(topRow);

        // Card 1: Sharing State + Start/Stop
        LinearLayout stateCard = createCard();
        statusBadge = new TextView(this);
        statusBadge.setTextSize(TypedValue.COMPLEX_UNIT_SP, 15);
        statusBadge.setTypeface(Typeface.DEFAULT_BOLD);
        stateCard.addView(statusBadge);

        viewerBanner = new TextView(this);
        viewerBanner.setTextSize(TypedValue.COMPLEX_UNIT_SP, 13);
        viewerBanner.setTextColor(Color.parseColor("#334155"));
        viewerBanner.setPadding(0, dp(6), 0, dp(8));
        stateCard.addView(viewerBanner);

        disconnectViewerBtn = new Button(this);
        disconnectViewerBtn.setText("立即断开当前远端设备");
        disconnectViewerBtn.setAllCaps(false);
        disconnectViewerBtn.setVisibility(View.GONE);
        disconnectViewerBtn.setOnClickListener(v -> HostCaptureService.disconnectCurrentViewer());
        stateCard.addView(disconnectViewerBtn);

        toggleShareBtn = new Button(this);
        toggleShareBtn.setAllCaps(false);
        toggleShareBtn.setOnClickListener(v -> {
            if (HostCaptureService.isSharingActive()) {
                stopSharingService();
            } else {
                requestStartSharing();
            }
        });
        stateCard.addView(toggleShareBtn);
        root.addView(stateCard, cardLayoutParams());

        // Card 2: Real Permission & Control Gate Status
        LinearLayout permCard = createCard();
        TextView permTitle = sectionTitle("控制与声音采集权限（真实生效状态）");
        permCard.addView(permTitle);

        a11yStatusText = new TextView(this);
        a11yStatusText.setTextSize(TypedValue.COMPLEX_UNIT_SP, 13);
        a11yStatusText.setPadding(0, dp(6), 0, dp(8));
        permCard.addView(a11yStatusText);

        LinearLayout a11yBtnRow = new LinearLayout(this);
        a11yBtnRow.setOrientation(LinearLayout.HORIZONTAL);

        Button openA11yBtn = new Button(this);
        openA11yBtn.setText("前往无障碍设置");
        openA11yBtn.setAllCaps(false);
        openA11yBtn.setOnClickListener(v -> {
            try {
                startActivity(new Intent(Settings.ACTION_ACCESSIBILITY_SETTINGS));
            } catch (Exception e) {
                Toast.makeText(this, "无法打开无障碍设置", Toast.LENGTH_SHORT).show();
            }
        });
        LinearLayout.LayoutParams b1 =
                new LinearLayout.LayoutParams(0, LinearLayout.LayoutParams.WRAP_CONTENT, 1f);
        b1.rightMargin = dp(6);
        a11yBtnRow.addView(openA11yBtn, b1);

        Button restrictedGuideBtn = new Button(this);
        restrictedGuideBtn.setText("Android 13+ 受限设置指引");
        restrictedGuideBtn.setAllCaps(false);
        restrictedGuideBtn.setOnClickListener(v -> showRestrictedSettingsGuide());
        LinearLayout.LayoutParams b2 =
                new LinearLayout.LayoutParams(0, LinearLayout.LayoutParams.WRAP_CONTENT, 1f);
        a11yBtnRow.addView(restrictedGuideBtn, b2);
        permCard.addView(a11yBtnRow);

        allowControlCheck = new CheckBox(this);
        allowControlCheck.setText("允许远端控制（点击、拖拽、滚动、全局返回与焦点输入）");
        allowControlCheck.setChecked(desiredAllowControl);
        allowControlCheck.setOnCheckedChangeListener((btn, checked) -> {
            desiredAllowControl = checked;
            HostCaptureService.setAllowControlLive(checked);
            refreshPermissionAndAddressState();
        });
        permCard.addView(allowControlCheck);

        shareAudioCheck = new CheckBox(this);
        shareAudioCheck.setText("共享系统内部播放声音（Android 10+ Opus 48kHz）");
        shareAudioCheck.setChecked(desiredAudioEnabled);
        shareAudioCheck.setOnCheckedChangeListener((btn, checked) -> {
            if (checked && checkSelfPermission(Manifest.permission.RECORD_AUDIO)
                    != PackageManager.PERMISSION_GRANTED) {
                requestPermissions(new String[]{Manifest.permission.RECORD_AUDIO}, REQ_RECORD_AUDIO);
                return;
            }
            desiredAudioEnabled = checked;
        });
        permCard.addView(shareAudioCheck);
        root.addView(permCard, cardLayoutParams());

        // Card 3: Connection Addresses, Pairing Code & Offline QR
        LinearLayout credCard = createCard();
        credCard.addView(sectionTitle("连接信息与离线二维码"));

        addressSummaryText = new TextView(this);
        addressSummaryText.setTextSize(TypedValue.COMPLEX_UNIT_SP, 13);
        addressSummaryText.setTextColor(Color.parseColor("#1E293B"));
        addressSummaryText.setPadding(0, dp(6), 0, dp(4));
        credCard.addView(addressSummaryText);

        relaySummaryText = new TextView(this);
        relaySummaryText.setTextSize(TypedValue.COMPLEX_UNIT_SP, 12);
        relaySummaryText.setTextColor(Color.parseColor("#475569"));
        credCard.addView(relaySummaryText);

        deviceUuidText = new TextView(this);
        deviceUuidText.setTextSize(TypedValue.COMPLEX_UNIT_SP, 12);
        deviceUuidText.setTextColor(Color.parseColor("#475569"));
        deviceUuidText.setPadding(0, dp(2), 0, dp(8));
        credCard.addView(deviceUuidText);

        pairingCodeText = new TextView(this);
        pairingCodeText.setTypeface(Typeface.MONOSPACE);
        pairingCodeText.setTextSize(TypedValue.COMPLEX_UNIT_SP, 13);
        pairingCodeText.setTextColor(Color.parseColor("#0F172A"));
        pairingCodeText.setPadding(dp(10), dp(8), dp(10), dp(8));
        pairingCodeText.setBackground(roundedBox("#EEF2F8", dp(8)));
        credCard.addView(pairingCodeText);

        LinearLayout credRow1 = new LinearLayout(this);
        credRow1.setOrientation(LinearLayout.HORIZONTAL);
        credRow1.setPadding(0, dp(8), 0, 0);

        Button revealBtn = new Button(this);
        revealBtn.setText("显示/隐藏配对码");
        revealBtn.setAllCaps(false);
        revealBtn.setOnClickListener(v -> {
            codeRevealed = !codeRevealed;
            updatePairingCodeDisplay();
        });
        LinearLayout.LayoutParams c1 =
                new LinearLayout.LayoutParams(0, LinearLayout.LayoutParams.WRAP_CONTENT, 1f);
        c1.rightMargin = dp(6);
        credRow1.addView(revealBtn, c1);

        Button rotateBtn = new Button(this);
        rotateBtn.setText("更换配对码");
        rotateBtn.setAllCaps(false);
        rotateBtn.setOnClickListener(v -> {
            dismissQrDialog();
            pairingCode = rotateCodeAndPersist();
            updatePairingCodeDisplay();
            Toast.makeText(this, "已更换 256-bit 配对码，旧连接已失效", Toast.LENGTH_SHORT).show();
        });
        LinearLayout.LayoutParams c2 =
                new LinearLayout.LayoutParams(0, LinearLayout.LayoutParams.WRAP_CONTENT, 1f);
        credRow1.addView(rotateBtn, c2);
        credCard.addView(credRow1);

        LinearLayout credRow2 = new LinearLayout(this);
        credRow2.setOrientation(LinearLayout.HORIZONTAL);
        credRow2.setPadding(0, dp(6), 0, 0);

        Button copyInviteBtn = new Button(this);
        copyInviteBtn.setText("复制连接信息");
        copyInviteBtn.setAllCaps(false);
        copyInviteBtn.setOnClickListener(v -> copyFirstInvitationToClipboard());
        LinearLayout.LayoutParams c3 =
                new LinearLayout.LayoutParams(0, LinearLayout.LayoutParams.WRAP_CONTENT, 1f);
        c3.rightMargin = dp(6);
        credRow2.addView(copyInviteBtn, c3);

        Button showQrBtn = new Button(this);
        showQrBtn.setText("显示离线二维码");
        showQrBtn.setAllCaps(false);
        showQrBtn.setOnClickListener(v -> showOfflineQrDialog());
        LinearLayout.LayoutParams c4 =
                new LinearLayout.LayoutParams(0, LinearLayout.LayoutParams.WRAP_CONTENT, 1f);
        credRow2.addView(showQrBtn, c4);
        credCard.addView(credRow2);

        root.addView(credCard, cardLayoutParams());

        scroll.addView(root);
        setContentView(scroll);
        renderSnapshot(HostCaptureService.currentSnapshot());
    }

    private String rotateCodeAndPersist() {
        if (HostCaptureService.isSharingActive()) {
            return HostCaptureService.rotatePairingCodeLive(this);
        }
        byte[] rnd = new byte[32];
        new java.security.SecureRandom().nextBytes(rnd);
        StringBuilder hex = new StringBuilder(64);
        for (byte b : rnd) {
            hex.append(String.format("%02x", b));
        }
        String normalized = NativeBridge.normalizePairingCode(hex.toString());
        try {
            store.secrets.savePairingCode("__android_local_host__", normalized);
        } catch (Exception ignored) {
        }
        return normalized;
    }

    private void requestStartSharing() {
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU
                && checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS)
                        != PackageManager.PERMISSION_GRANTED) {
            requestPermissions(
                    new String[]{Manifest.permission.POST_NOTIFICATIONS}, REQ_POST_NOTIFICATIONS);
        }
        MediaProjectionManager mgr =
                (MediaProjectionManager) getSystemService(Context.MEDIA_PROJECTION_SERVICE);
        if (mgr == null) {
            Toast.makeText(this, "当前设备不支持屏幕共享（MediaProjection）", Toast.LENGTH_LONG).show();
            return;
        }
        startActivityForResult(mgr.createScreenCaptureIntent(), REQ_MEDIA_PROJECTION);
    }

    private void stopSharingService() {
        Intent stop = new Intent(this, HostCaptureService.class);
        stop.setAction(HostCaptureService.ACTION_STOP);
        startService(stop);
    }

    @Override
    protected void onActivityResult(int requestCode, int resultCode, Intent data) {
        super.onActivityResult(requestCode, resultCode, data);
        if (requestCode == REQ_MEDIA_PROJECTION) {
            if (resultCode == RESULT_OK && data != null) {
                Intent svc = new Intent(this, HostCaptureService.class);
                svc.setAction(HostCaptureService.ACTION_START);
                svc.putExtra(HostCaptureService.EXTRA_RESULT_CODE, resultCode);
                svc.putExtra(HostCaptureService.EXTRA_RESULT_DATA, data);
                svc.putExtra(HostCaptureService.EXTRA_ALLOW_CONTROL, desiredAllowControl);
                svc.putExtra(HostCaptureService.EXTRA_AUDIO_ENABLED, desiredAudioEnabled);
                svc.putExtra(HostCaptureService.EXTRA_PAIRING_CODE, pairingCode);
                if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
                    startForegroundService(svc);
                } else {
                    startService(svc);
                }
            } else {
                Toast.makeText(this, "未授予屏幕录制权限，未开始共享", Toast.LENGTH_SHORT).show();
            }
        }
    }

    @Override
    public void onRequestPermissionsResult(
            int requestCode, String[] permissions, int[] grantResults) {
        super.onRequestPermissionsResult(requestCode, permissions, grantResults);
        if (requestCode == REQ_RECORD_AUDIO) {
            boolean granted = grantResults.length > 0
                    && grantResults[0] == PackageManager.PERMISSION_GRANTED;
            desiredAudioEnabled = granted;
            shareAudioCheck.setChecked(granted);
            if (!granted) {
                Toast.makeText(
                        this,
                        "未授予录音权限，将继续仅共享屏幕画面（不含系统声音）",
                        Toast.LENGTH_SHORT)
                        .show();
            }
        }
    }

    private void renderSnapshot(HostCaptureService.HostSnapshot snap) {
        if (snap.sharing) {
            statusBadge.setText("● 正在共享本机屏幕（监听端口 " + snap.localPort + "）");
            statusBadge.setTextColor(Color.parseColor("#15803D"));
            toggleShareBtn.setText("停止共享本机屏幕");
        } else {
            statusBadge.setText("○ 当前未共享屏幕");
            statusBadge.setTextColor(Color.parseColor("#475569"));
            toggleShareBtn.setText("开始共享本机屏幕");
        }

        if (snap.sharing && snap.viewerConnected) {
            String detail = "已连接控制端：" + snap.viewerName;
            if (snap.streamSummary != null && !snap.streamSummary.isEmpty()) {
                detail += "\n实时流参数：" + snap.streamSummary;
            }
            viewerBanner.setText(detail);
            disconnectViewerBtn.setVisibility(View.VISIBLE);
        } else if (snap.lastError != null && !snap.lastError.isEmpty()) {
            viewerBanner.setText("最近提示：" + snap.lastError);
            disconnectViewerBtn.setVisibility(View.GONE);
        } else {
            viewerBanner.setText(
                    snap.sharing
                            ? "等待 Mac / Windows / iOS / Android 控制端输入配对码或扫码连接…"
                            : "点击下方按钮并确认系统录屏授权后，其他设备即可远程查看或控制此安卓设备。");
            disconnectViewerBtn.setVisibility(View.GONE);
        }

        relaySummaryText.setText("自建中继状态：" + snap.relaySummary);
        String uuid = (snap.deviceId != null && !snap.deviceId.isEmpty())
                ? snap.deviceId
                : store.viewerDeviceId();
        deviceUuidText.setText("本机设备 UUID（中继直连用）：" + uuid);
        refreshPermissionAndAddressState();
        updatePairingCodeDisplay();
    }

    private void refreshPermissionAndAddressState() {
        boolean settingOn = QuietDeskAccessibilityService.isSettingChecked(this);
        boolean serviceLive = QuietDeskAccessibilityService.isServiceConnected();
        if (serviceLive) {
            a11yStatusText.setText("无障碍控制服务：已连接并实际生效（仅在共享开启且勾选允许控制时响应手势）");
            a11yStatusText.setTextColor(Color.parseColor("#15803D"));
        } else if (settingOn) {
            a11yStatusText.setText("无障碍控制服务：系统设置已勾选，但服务尚未实际连接（请在系统无障碍设置中重新开关一次）");
            a11yStatusText.setTextColor(Color.parseColor("#B45309"));
        } else {
            a11yStatusText.setText("无障碍控制服务：未开启（当前仅支持远端观看屏幕画面，无法注入触控或返回键）");
            a11yStatusText.setTextColor(Color.parseColor("#64748B"));
        }

        List<String> candidates = collectShareableAddresses();
        int port = HostCaptureService.currentSnapshot().sharing
                ? HostCaptureService.currentSnapshot().localPort
                : 5908;
        if (candidates.isEmpty()) {
            addressSummaryText.setText("可用直连地址：暂未检测到局域网或 Tailscale IPv4（仍可通过自建中继连接）");
        } else {
            StringBuilder sb = new StringBuilder("可用直连地址（端口 ").append(port).append("）：");
            for (String addr : candidates) {
                sb.append("\n  • ").append(addr).append(":").append(port);
            }
            addressSummaryText.setText(sb.toString());
        }
    }

    private void updatePairingCodeDisplay() {
        if (pairingCode == null || pairingCode.isEmpty()) {
            pairingCodeText.setText("配对码未生成");
            return;
        }
        if (codeRevealed) {
            pairingCodeText.setText("配对码：" + pairingCode);
        } else {
            String prefix = pairingCode.length() >= 8 ? pairingCode.substring(0, 8) : pairingCode;
            pairingCodeText.setText("配对码：" + prefix + "••••••••••••••••••••••••（已隐藏）");
        }
    }

    private List<String> collectShareableAddresses() {
        List<String> list = new ArrayList<>();
        HostCaptureService.HostSnapshot snap = HostCaptureService.currentSnapshot();
        for (String ip : snap.lanAddresses) {
            if (!list.contains(ip)) {
                list.add(ip);
            }
        }
        if (list.isEmpty()) {
            for (String ip : queryLocalLanIpv4s()) {
                if (!list.contains(ip)) {
                    list.add(ip);
                }
            }
        }
        synchronized (cachedTailnetAddresses) {
            for (String tn : cachedTailnetAddresses) {
                if (!list.contains(tn)) {
                    list.add(tn);
                }
            }
        }
        return list;
    }

    private static List<String> queryLocalLanIpv4s() {
        List<String> out = new ArrayList<>();
        try {
            for (NetworkInterface nif : Collections.list(NetworkInterface.getNetworkInterfaces())) {
                if (!nif.isUp() || nif.isLoopback()) {
                    continue;
                }
                for (InetAddress addr : Collections.list(nif.getInetAddresses())) {
                    if (addr instanceof Inet4Address && !addr.isLoopbackAddress()) {
                        String host = addr.getHostAddress();
                        if (host != null && !host.startsWith("169.254.") && !out.contains(host)) {
                            out.add(host);
                        }
                    }
                }
            }
        } catch (Exception ignored) {
        }
        return out;
    }

    private void refreshTailnetAddressesAsync() {
        new Thread(
                        () -> {
                            List<String> found = new ArrayList<>();
                            try {
                                String raw = NativeBridge.tailnetCommand("{\"op\":\"status\"}");
                                JSONObject obj = new JSONObject(raw);
                                JSONObject off = obj.optJSONObject("official");
                                if (off != null
                                        && "Running".equalsIgnoreCase(off.optString("state", ""))
                                        && !off.optString("ip", "").isEmpty()) {
                                    found.add("tailscale:" + off.optString("ip", ""));
                                }
                                JSONObject cus = obj.optJSONObject("custom");
                                if (cus != null
                                        && "Running".equalsIgnoreCase(cus.optString("state", ""))
                                        && !cus.optString("ip", "").isEmpty()) {
                                    found.add("headscale:" + cus.optString("ip", ""));
                                }
                            } catch (Exception ignored) {
                            }
                            synchronized (cachedTailnetAddresses) {
                                cachedTailnetAddresses.clear();
                                cachedTailnetAddresses.addAll(found);
                            }
                            runOnUiThread(this::refreshPermissionAndAddressState);
                        },
                        "qd-host-tailnet-ip")
                .start();
    }

    private void copyFirstInvitationToClipboard() {
        List<String> addrs = collectShareableAddresses();
        int port = HostCaptureService.currentSnapshot().sharing
                ? HostCaptureService.currentSnapshot().localPort
                : 5908;
        ClipboardManager cm = (ClipboardManager) getSystemService(Context.CLIPBOARD_SERVICE);
        if (cm == null) {
            return;
        }
        if (!addrs.isEmpty()) {
            String inv = NativeBridge.formatInvitation(addrs.get(0), port, pairingCode);
            if (inv != null && !inv.isEmpty()) {
                cm.setPrimaryClip(ClipData.newPlainText("QuietDesk Invitation", inv));
                Toast.makeText(this, "已复制 quietdesk:// 连接邀请串", Toast.LENGTH_SHORT).show();
                return;
            }
        }
        cm.setPrimaryClip(ClipData.newPlainText("QuietDesk Pairing Code", pairingCode));
        Toast.makeText(this, "已复制本机 256-bit 配对码", Toast.LENGTH_SHORT).show();
    }

    private void showOfflineQrDialog() {
        dismissQrDialog();
        List<String> addrs = collectShareableAddresses();
        if (addrs.isEmpty()) {
            Toast.makeText(this, "当前暂无可用局域网或 Tailscale/Headscale 地址生成直连二维码", Toast.LENGTH_LONG)
                    .show();
            return;
        }
        int port = HostCaptureService.currentSnapshot().sharing
                ? HostCaptureService.currentSnapshot().localPort
                : 5908;

        LinearLayout box = new LinearLayout(this);
        box.setOrientation(LinearLayout.VERTICAL);
        box.setGravity(Gravity.CENTER_HORIZONTAL);
        int pad = dp(18);
        box.setPadding(pad, pad, pad, pad);

        Spinner addrSpinner = new Spinner(this);
        ArrayAdapter<String> adapter =
                new ArrayAdapter<>(this, android.R.layout.simple_spinner_dropdown_item, addrs);
        addrSpinner.setAdapter(adapter);
        box.addView(addrSpinner);

        ImageView qrImage = new ImageView(this);
        int qrPx = dp(240);
        LinearLayout.LayoutParams imgLp = new LinearLayout.LayoutParams(qrPx, qrPx);
        imgLp.topMargin = dp(12);
        imgLp.bottomMargin = dp(10);
        box.addView(qrImage, imgLp);

        TextView caption = new TextView(this);
        caption.setText("使用手机端 QuietDesk「扫码连接」扫描直连（切至后台或更换配对码时自动关闭防窥）");
        caption.setTextSize(TypedValue.COMPLEX_UNIT_SP, 12);
        caption.setTextColor(Color.parseColor("#5B6B82"));
        caption.setGravity(Gravity.CENTER);
        box.addView(caption);

        Runnable renderSelected = () -> {
            int idx = addrSpinner.getSelectedItemPosition();
            if (idx < 0 || idx >= addrs.size()) {
                idx = 0;
            }
            String invitation = NativeBridge.formatInvitation(addrs.get(idx), port, pairingCode);
            Bitmap bmp = buildOfflineQrBitmap(invitation, qrPx);
            if (bmp != null) {
                qrImage.setImageBitmap(bmp);
            }
        };

        addrSpinner.setOnItemSelectedListener(new AdapterView.OnItemSelectedListener() {
            @Override
            public void onItemSelected(AdapterView<?> parent, View view, int position, long id) {
                renderSelected.run();
            }

            @Override
            public void onNothingSelected(AdapterView<?> parent) {}
        });
        renderSelected.run();

        activeQrDialog = new AlertDialog.Builder(this)
                .setTitle("离线连接二维码")
                .setView(box)
                .setPositiveButton("关闭", (d, w) -> activeQrDialog = null)
                .create();
        activeQrDialog.setOnDismissListener(d -> activeQrDialog = null);
        activeQrDialog.show();
    }

    private void dismissQrDialog() {
        if (activeQrDialog != null) {
            try {
                activeQrDialog.dismiss();
            } catch (Exception ignored) {
            }
            activeQrDialog = null;
        }
    }

    private static Bitmap buildOfflineQrBitmap(String text, int targetPx) {
        if (text == null || text.isEmpty()) {
            return null;
        }
        try {
            JSONObject obj = new JSONObject(NativeBridge.encodeQr(text));
            if (!obj.optBoolean("ok", false)) {
                return null;
            }
            int size = obj.getInt("size");
            JSONArray rows = obj.getJSONArray("rows");
            int quiet = 4;
            int total = size + quiet * 2;
            int scale = Math.max(4, targetPx / Math.max(1, total));
            int outDim = total * scale;
            int[] pixels = new int[outDim * outDim];
            java.util.Arrays.fill(pixels, Color.WHITE);
            for (int y = 0; y < size; y++) {
                String row = rows.getString(y);
                for (int x = 0; x < size && x < row.length(); x++) {
                    if (row.charAt(x) == '1') {
                        int startY = (y + quiet) * scale;
                        int startX = (x + quiet) * scale;
                        for (int dy = 0; dy < scale; dy++) {
                            int base = (startY + dy) * outDim + startX;
                            for (int dx = 0; dx < scale; dx++) {
                                pixels[base + dx] = Color.BLACK;
                            }
                        }
                    }
                }
            }
            return Bitmap.createBitmap(pixels, outDim, outDim, Bitmap.Config.ARGB_8888);
        } catch (Exception e) {
            return null;
        }
    }

    private void showRestrictedSettingsGuide() {
        String guide =
                "在 Android 13 及更高版本上，通过 GitHub Releases APK 直接安装的软件开启无障碍服务时，系统可能提示「受限制的设置（Restricted settings）」。开启步骤如下：\n\n"
                        + "1. 点击下方「打开本应用详情页」进入系统设置 → 应用 → QuietDesk；\n"
                        + "2. 点击页面右上角「⋮」更多菜单（部分国产系统位于页面底部），选择「允许受限制的设置」并验证锁屏密码/指纹；\n"
                        + "3. 返回「无障碍设置」，即可正常开启「QuietDesk 远端控制辅助服务」。\n\n"
                        + "安全说明：该服务仅在您主动开启屏幕共享且勾选「允许远端控制」期间工作，断开后立即停止。";
        new AlertDialog.Builder(this)
                .setTitle("Android 13+ 侧载无障碍开启指引")
                .setMessage(guide)
                .setNeutralButton(
                        "打开本应用详情页",
                        (d, w) -> {
                            try {
                                Intent info = new Intent(
                                        Settings.ACTION_APPLICATION_DETAILS_SETTINGS,
                                        Uri.fromParts("package", getPackageName(), null));
                                startActivity(info);
                            } catch (Exception ignored) {
                            }
                        })
                .setPositiveButton("我知道了", null)
                .show();
    }

    private LinearLayout createCard() {
        LinearLayout card = new LinearLayout(this);
        card.setOrientation(LinearLayout.VERTICAL);
        int pad = dp(14);
        card.setPadding(pad, pad, pad, pad);
        card.setBackground(roundedBox("#FFFFFF", dp(12)));
        return card;
    }

    private LinearLayout.LayoutParams cardLayoutParams() {
        LinearLayout.LayoutParams lp = new LinearLayout.LayoutParams(
                LinearLayout.LayoutParams.MATCH_PARENT, LinearLayout.LayoutParams.WRAP_CONTENT);
        lp.topMargin = dp(12);
        return lp;
    }

    private TextView sectionTitle(String text) {
        TextView tv = new TextView(this);
        tv.setText(text);
        tv.setTextSize(TypedValue.COMPLEX_UNIT_SP, 15);
        tv.setTypeface(Typeface.DEFAULT_BOLD);
        tv.setTextColor(Color.parseColor("#182232"));
        return tv;
    }

    private static GradientDrawable roundedBox(String hexColor, int radiusPx) {
        GradientDrawable gd = new GradientDrawable();
        gd.setColor(Color.parseColor(hexColor));
        gd.setCornerRadius(radiusPx);
        return gd;
    }

    private int dp(int val) {
        return Math.round(
                TypedValue.applyDimension(
                        TypedValue.COMPLEX_UNIT_DIP, val, getResources().getDisplayMetrics()));
    }
}
