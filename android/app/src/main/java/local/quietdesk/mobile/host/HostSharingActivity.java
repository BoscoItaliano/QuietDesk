package local.quietdesk.mobile.host;

import local.quietdesk.mobile.AppLanguage;

import android.Manifest;
import android.app.Activity;
import android.app.AlertDialog;
import android.content.ClipData;
import android.content.ClipboardManager;
import android.content.Context;
import android.content.res.Configuration;
import android.content.Intent;
import android.content.pm.PackageManager;
import android.graphics.Bitmap;
import android.graphics.Color;
import android.graphics.Typeface;
import android.media.projection.MediaProjectionManager;
import android.net.Uri;
import android.os.Build;
import android.os.Bundle;
import android.os.PersistableBundle;
import android.provider.Settings;
import android.text.InputType;
import android.util.TypedValue;
import android.view.Gravity;
import android.view.View;
import android.widget.AdapterView;
import android.widget.ArrayAdapter;
import android.widget.Button;
import android.widget.EditText;
import android.widget.FrameLayout;
import android.widget.Switch;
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
import local.quietdesk.mobile.MainActivity;
import local.quietdesk.mobile.MobileUi;
import local.quietdesk.mobile.R;
import local.quietdesk.mobile.account.AccountManager;
import local.quietdesk.mobile.account.SessionNotesScope;
import local.quietdesk.mobile.core.NativeBridge;
import local.quietdesk.mobile.storage.AccountHostTrustStore;
import local.quietdesk.mobile.storage.DeviceRecordStore;
import org.json.JSONArray;
import org.json.JSONObject;

/**
 * Android Host Mode (`M-WP8`) configuration, permission verification, offline QR invitation
 * rendering, and live session status screen.
 */
public final class HostSharingActivity extends Activity implements HostCaptureService.SnapshotListener {
    public static final String EXTRA_PERSONAL_ASSISTANCE = "personal_assistance";
    private static final int REQ_MEDIA_PROJECTION = 4101;
    private static final int REQ_RECORD_AUDIO = 4102;
    private static final int REQ_POST_NOTIFICATIONS = 4103;

    private DeviceRecordStore store;
    private AccountManager account;
    private AlertDialog trustedDevices;
    private AlertDialog revokeTrust;
    private AccountHostTrustStore.Owner trustedOwner;
    private final AccountManager.Listener accountListener = (state, failure) -> {
        updateManualCode();
        renderAccountSettings();
        refreshIDPolicyDialog(state.optJSONObject("idConnect"));
        if (trustedDevices != null && !trustedOwner.equals(AccountHostTrustStore.Owner.fromState(state))) {
            dismissTrustDialogs();
        }
        renderSnapshot(HostCaptureService.currentSnapshot());
    };
    private MobileUi ui;
    private String pairingCode = "";
    private boolean codeRevealed = false;
    private boolean desiredAllowControl = true;
    private boolean desiredAudioEnabled = false;

    private TextView statusBadge;
    private TextView sharingTitle;
    private TextView viewerBanner;
    private Button disconnectViewerBtn;
    private Button summaryPermissionBtn;
    private Button sessionNoteBtn;
    private HostCaptureService.SessionNoteConsent pendingNoteConsent;
    private Button sessionChatBtn;
    private Button sessionRecordingBtn;
    private Button toggleShareBtn;

    private TextView a11yStatusText;
    private TextView audioStatusText;
    private Switch shareAudioSwitch;
    private boolean refreshingAudioSwitch;

    private TextView addressSummaryText;
    private TextView relaySummaryText;
    private TextView deviceUuidText;
    private TextView pairingCodeText;
    private Button revealCodeButton;
    private Button copyInviteButton;
    private Button qrButton;
    private Button rotateCodeButton;
    private LinearLayout accountPanel;
    private LinearLayout idPanel;
    private TextView idNumber;
    private TextView idCode;
    private TextView idStatus;
    private Button idReveal;
    private Button idCopy;
    private boolean idCodeVisible;
    private Switch accountDirectSwitch;
    private Switch confirmAccountDirectSwitch;
    private boolean renderingAccountSettings;
    private boolean updatingAccountSettings;
    private boolean resumed;
    private boolean pendingAccountSharing;
    private boolean pendingAssistControl;
    private String approvalId;
    private AlertDialog accountApprovalDialog;
    private AlertDialog pairingApprovalDialog;
    private String pairingApprovalId;
    private AlertDialog manualTrustDialog;
    private AlertDialog mappingApprovalDialog;
    private String mappingApprovalId;
    private AlertDialog idSettingsDialog;
    private HostIDListsDialog idListsDialog;
    private String visibleIDPolicy = "";

    private AlertDialog activeQrDialog;
    private AlertDialog connectionInfoDialog;

    @Override
    protected void attachBaseContext(android.content.Context base) {
        super.attachBaseContext(AppLanguage.wrap(base));
    }

    @Override
    protected void onCreate(Bundle savedInstanceState) {
        super.onCreate(savedInstanceState);
        store = new DeviceRecordStore(this);
        account = AccountManager.get(this);
        pendingAccountSharing = savedInstanceState != null
                && savedInstanceState.getBoolean(HostCaptureService.EXTRA_ACCOUNT_SHARING);
        pendingAssistControl = savedInstanceState != null
                && savedInstanceState.getBoolean(HostCaptureService.EXTRA_ALLOW_CONTROL);
        pairingCode = HostCaptureService.readPersistedPairingCode(store);
        updateManualCode();
        HostCaptureService.HostSnapshot snap = HostCaptureService.currentSnapshot();
        desiredAllowControl = snap.allowControl;
        desiredAudioEnabled = snap.audioEnabled;
        buildUi();
    }

    @Override
    protected void onStart() {
        super.onStart();
        HostCaptureService.addListener(this);
        account.addListener(accountListener);
        if (account.willRestore()) account.ensureStarted();
        refreshPermissionAndAddressState();
    }

    @Override
    protected void onResume() {
        super.onResume();
        resumed = true;
        renderSnapshot(HostCaptureService.currentSnapshot());
    }

    @Override
    public void onConfigurationChanged(Configuration newConfig) {
        int oldBackground = ui.page;
        super.onConfigurationChanged(newConfig);
        if (oldBackground != new MobileUi(this).page) {
            buildUi();
        }
    }

    @Override
    protected void onPause() {
        resumed = false;
        dismissApprovalDialog();
        dismissPairingApproval();
        if (manualTrustDialog != null) manualTrustDialog.dismiss();
        dismissMappingApproval();
        if (idSettingsDialog != null) idSettingsDialog.dismiss();
        dismissTrustDialogs();
        if (idListsDialog != null) {
            idListsDialog.close();
            idListsDialog = null;
        }
        // Anti-snooping: immediately dismiss any visible offline QR code when leaving foreground.
        dismissQrDialog();
        if (connectionInfoDialog != null) {
            connectionInfoDialog.dismiss();
        }
        super.onPause();
    }

    @Override
    protected void onStop() {
        HostCaptureService.closeSessionChat();
        HostCaptureService.removeListener(this);
        account.removeListener(accountListener);
        super.onStop();
    }

    @Override
    protected void onSaveInstanceState(Bundle state) {
        super.onSaveInstanceState(state);
        state.putBoolean(HostCaptureService.EXTRA_ACCOUNT_SHARING, pendingAccountSharing);
        state.putBoolean(HostCaptureService.EXTRA_ALLOW_CONTROL, pendingAssistControl);
    }

    @Override
    public void onSnapshot(HostCaptureService.HostSnapshot snap) {
        if (snap.sharing) {
            pairingCode = snap.pairingCode;
        } else {
            updateManualCode();
        }
        renderSnapshot(snap);
    }

    private void buildUi() {
        ui = new MobileUi(this);
        LinearLayout root = ui.vertical();
        root.setBackgroundColor(ui.page);

        ScrollView scroll = new ScrollView(this);
        scroll.setClipToPadding(false);
        scroll.setFillViewport(true);
        scroll.setVerticalScrollBarEnabled(false);
        LinearLayout content = ui.vertical();
        content.setPadding(dp(20), 0, dp(20), dp(22));
        content.addView(ui.brandHeader());

        TextView heading = ui.text(getString(R.string.share_screen), 32, ui.text, true);
        heading.setAccessibilityHeading(true);
        content.addView(heading, spaced(8));

        LinearLayout sharingCard = card(19, 15);
        statusBadge = ui.text("", 12, ui.muted, true);
        statusBadge.setPadding(dp(9), dp(4), dp(9), dp(4));
        sharingCard.addView(statusBadge, new LinearLayout.LayoutParams(
                LinearLayout.LayoutParams.WRAP_CONTENT, LinearLayout.LayoutParams.WRAP_CONTENT));

        sharingTitle = ui.text("", 20, ui.text, true);
        sharingCard.addView(sharingTitle, spaced(10));

        viewerBanner = ui.text("", 13, ui.muted, false);
        viewerBanner.setAccessibilityLiveRegion(View.ACCESSIBILITY_LIVE_REGION_POLITE);
        sharingCard.addView(viewerBanner, spaced(3));

        LinearLayout actions = new LinearLayout(this);
        actions.setGravity(Gravity.CENTER_VERTICAL);
        toggleShareBtn = button(getString(R.string.start_sharing), true);
        toggleShareBtn.setOnClickListener(v -> {
            if (HostCaptureService.isSharingActive()) {
                stopSharingService();
            } else {
                if (personalAssistance()) showPersonalConsent();
                else requestStartSharing();
            }
        });
        actions.addView(toggleShareBtn, new LinearLayout.LayoutParams(0, -2, 1f));

        disconnectViewerBtn = button(getString(R.string.disconnect_device), false);
        disconnectViewerBtn.setVisibility(View.GONE);
        disconnectViewerBtn.setOnClickListener(v -> HostCaptureService.disconnectCurrentViewer());
        LinearLayout.LayoutParams disconnectParams = new LinearLayout.LayoutParams(0, -2, 1f);
        disconnectParams.setMarginStart(dp(8));
        actions.addView(disconnectViewerBtn, disconnectParams);
        summaryPermissionBtn = button(getString(R.string.allow_summary), false);
        summaryPermissionBtn.setVisibility(View.GONE);
        summaryPermissionBtn.setOnClickListener(v -> {
            HostCaptureService.SummaryPermission permission = HostCaptureService.currentSummaryPermission();
            if (permission != null) HostCaptureService.setSummaryPermission(permission, !permission.allowed());
        });
        sharingCard.addView(actions, spaced(12));
        sharingCard.addView(summaryPermissionBtn, spaced(8));
        sessionNoteBtn = button("允许本次会话结束后接收一条留言", false);
        sessionNoteBtn.setVisibility(View.GONE);
        sessionNoteBtn.setOnClickListener(v -> allowSessionNote());
        sharingCard.addView(sessionNoteBtn, spaced(8));
        sessionChatBtn = button("会话聊天", false);
        sessionChatBtn.setVisibility(View.GONE);
        sessionChatBtn.setOnClickListener(v -> HostCaptureService.showSessionChat(this));
        sharingCard.addView(sessionChatBtn, spaced(8));
        sessionRecordingBtn = button(getString(R.string.view_recording_request), false);
        sessionRecordingBtn.setVisibility(View.GONE);
        sessionRecordingBtn.setOnClickListener(v -> showRecordingNotice());
        sharingCard.addView(sessionRecordingBtn, spaced(8));
        content.addView(sharingCard, spaced(16));

        accountPanel = ui.vertical();
        addSectionTitle(accountPanel, "账号直连");
        LinearLayout accountOptions = card(17, 12);
        accountOptions.setOrientation(LinearLayout.VERTICAL);
        accountDirectSwitch = accountSwitch("允许本账号设备直接连接", "accountDirect");
        confirmAccountDirectSwitch = accountSwitch("每次连接仍需本机确认", "confirmAccountDirect");
        accountOptions.addView(accountDirectSwitch);
        accountOptions.addView(confirmAccountDirectSwitch);
        accountPanel.addView(accountOptions);
        content.addView(accountPanel, spaced(12));
        content.addView(buildIDPanel(), spaced(12));
        renderAccountSettings();

        addSectionTitle(content, getString(R.string.sharing_permissions));
        LinearLayout permissions = card(17, 0);
        LinearLayout controlRow = actionRow();
        LinearLayout controlText = ui.vertical();
        controlText.addView(ui.text(getString(R.string.remote_control), 15, ui.text, true));
        a11yStatusText = ui.text("", 12, ui.muted, false);
        controlText.addView(a11yStatusText, spaced(2));
        controlRow.addView(controlText, new LinearLayout.LayoutParams(0, -2, 1f));
        addChevron(controlRow);
        controlRow.setOnClickListener(v -> showControlSettings());
        permissions.addView(controlRow);
        View divider = new View(this);
        divider.setBackgroundColor(ui.line);
        permissions.addView(divider, new LinearLayout.LayoutParams(-1, dp(1)));

        LinearLayout audioRow = new LinearLayout(this);
        audioRow.setGravity(Gravity.CENTER_VERTICAL);
        audioRow.setPadding(dp(12), dp(3), dp(12), dp(3));
        LinearLayout audioText = ui.vertical();
        audioText.addView(ui.text(getString(R.string.share_audio), 15, ui.text, true));
        audioStatusText = ui.text("", 12, ui.muted, false);
        audioText.addView(audioStatusText, spaced(2));
        audioRow.addView(audioText, new LinearLayout.LayoutParams(0, -2, 1f));
        shareAudioSwitch = new Switch(this);
        shareAudioSwitch.setContentDescription(getString(R.string.share_audio));
        shareAudioSwitch.setMinHeight(dp(48));
        shareAudioSwitch.setMinWidth(dp(48));
        shareAudioSwitch.setChecked(desiredAudioEnabled);
        shareAudioSwitch.setOnCheckedChangeListener((button, checked) -> {
            if (refreshingAudioSwitch) {
                return;
            }
            if (checked && checkSelfPermission(Manifest.permission.RECORD_AUDIO)
                    != PackageManager.PERMISSION_GRANTED) {
                updateAudioStatus(HostCaptureService.currentSnapshot());
                requestPermissions(new String[]{Manifest.permission.RECORD_AUDIO}, REQ_RECORD_AUDIO);
                return;
            }
            desiredAudioEnabled = checked;
            updateAudioStatus(HostCaptureService.currentSnapshot());
        });
        audioRow.addView(shareAudioSwitch);
        permissions.addView(audioRow);
        content.addView(permissions, spaced(8));

        addSectionTitle(content, getString(R.string.connection_details));
        LinearLayout connection = card(17, 0);
        LinearLayout connectionRow = actionRow();
        ImageView qrIcon = new ImageView(this);
        qrIcon.setImageResource(R.drawable.qd_share_qr);
        qrIcon.setColorFilter(ui.brand);
        qrIcon.setBackground(ui.background(ui.tint, 10, 0));
        qrIcon.setPadding(dp(8), dp(8), dp(8), dp(8));
        connectionRow.addView(qrIcon, new LinearLayout.LayoutParams(dp(36), dp(36)));
        TextView connectionLabel = ui.text(getString(R.string.address_qr), 15, ui.text, true);
        LinearLayout.LayoutParams connectionLabelParams = new LinearLayout.LayoutParams(0, -2, 1f);
        connectionLabelParams.setMarginStart(dp(10));
        connectionRow.addView(connectionLabel, connectionLabelParams);
        addChevron(connectionRow);
        connectionRow.setOnClickListener(v -> showConnectionInfo());
        connection.addView(connectionRow);
        content.addView(connection, spaced(8));

        int screenWidth = getResources().getConfiguration().screenWidthDp;
        scroll.addView(content, new FrameLayout.LayoutParams(
                screenWidth > 640 ? dp(640) : -1, -2, Gravity.CENTER_HORIZONTAL));
        root.addView(scroll, new LinearLayout.LayoutParams(-1, 0, 1f));

        View separator = new View(this);
        separator.setBackgroundColor(ui.line);
        root.addView(separator, new LinearLayout.LayoutParams(-1, dp(1)));
        root.addView(ui.bar("share", this::openTab));
        ui.applySystemInsets(root, ui.page, ui.surface);
        setContentView(root);
        renderSnapshot(HostCaptureService.currentSnapshot());
    }

    private void openTab(String page) {
        if ("share".equals(page)) {
            return;
        }
        Intent intent = new Intent(this, MainActivity.class)
                .addFlags(Intent.FLAG_ACTIVITY_CLEAR_TOP | Intent.FLAG_ACTIVITY_SINGLE_TOP)
                .putExtra(MainActivity.EXTRA_PAGE, page);
        startActivity(intent);
        finish();
    }

    private void showControlSettings() {
        LinearLayout content = dialogContent();
        boolean settingOn = QuietDeskAccessibilityService.isSettingChecked(this);
        boolean serviceLive = QuietDeskAccessibilityService.isServiceConnected();
        String message;
        if (serviceLive) {
            message = getString(R.string.accessibility_connected_help);
        } else if (settingOn) {
            message = getString(R.string.accessibility_disconnected_help);
        } else {
            message = getString(R.string.view_only_help);
        }
        content.addView(ui.text(message, 14, ui.muted, false));

        Switch allow = new Switch(this);
        allow.setText(getString(R.string.allow_control));
        allow.setTextColor(ui.text);
        allow.setMinHeight(dp(48));
        allow.setChecked(desiredAllowControl);
        allow.setOnCheckedChangeListener((button, checked) -> {
            desiredAllowControl = checked;
            HostCaptureService.setAllowControlLive(checked);
            refreshPermissionAndAddressState();
        });
        content.addView(allow, spaced(8));
        Button settings = button(getString(R.string.accessibility_settings), true);
        content.addView(settings, spaced(8));
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU) {
            Button guide = button(getString(R.string.restricted_guide), false);
            guide.setOnClickListener(v -> showRestrictedSettingsGuide());
            content.addView(guide, spaced(8));
        }
        AlertDialog dialog = showDetails(getString(R.string.remote_control), content);
        settings.setOnClickListener(v -> {
            dialog.dismiss();
            openAccessibilitySettings();
        });
    }

    private void openAccessibilitySettings() {
        try {
            startActivity(new Intent(Settings.ACTION_ACCESSIBILITY_SETTINGS));
        } catch (Exception e) {
            Toast.makeText(this, "无法打开无障碍设置", Toast.LENGTH_SHORT).show();
        }
    }

    private void showConnectionInfo() {
        LinearLayout content = dialogContent();
        addressSummaryText = ui.text("", 14, ui.text, false);
        content.addView(addressSummaryText);
        relaySummaryText = ui.text("", 13, ui.muted, false);
        content.addView(relaySummaryText, spaced(8));
        deviceUuidText = ui.text("", 13, ui.muted, false);
        content.addView(deviceUuidText, spaced(8));
        pairingCodeText = ui.text("", 13, ui.text, false);
        pairingCodeText.setTypeface(Typeface.MONOSPACE);
        pairingCodeText.setPadding(dp(10), dp(9), dp(10), dp(9));
        pairingCodeText.setBackground(ui.background(ui.page, 10, ui.line));
        content.addView(pairingCodeText, spaced(12));

        Button reveal = revealCodeButton = button(getString(R.string.show_pairing_code), false);
        reveal.setOnClickListener(v -> {
            codeRevealed = !codeRevealed;
            updatePairingCodeDisplay();
            reveal.setText(codeRevealed ? getString(R.string.hide_pairing_code) : getString(R.string.show_pairing_code));
        });
        Button rotate = rotateCodeButton = button("更换配对码", false);
        rotate.setOnClickListener(v -> {
            dismissQrDialog();
            String previous = pairingCode;
            String next = rotateCodeAndPersist();
            if (next.isEmpty() || next.equals(previous)) {
                Toast.makeText(this, "无法设置配对码，请重试", Toast.LENGTH_SHORT).show();
                return;
            }
            pairingCode = next;
            codeRevealed = false;
            reveal.setText(getString(R.string.show_pairing_code));
            updatePairingCodeDisplay();
            renderSnapshot(HostCaptureService.currentSnapshot());
            Toast.makeText(this, previous.isEmpty() ? "已设置配对码"
                    : "已更换配对码，旧连接信息已失效", Toast.LENGTH_SHORT).show();
        });
        LinearLayout codeActions = new LinearLayout(this);
        codeActions.addView(reveal, new LinearLayout.LayoutParams(0, -2, 1f));
        LinearLayout.LayoutParams rotateParams = new LinearLayout.LayoutParams(0, -2, 1f);
        rotateParams.setMarginStart(dp(8));
        codeActions.addView(rotate, rotateParams);
        content.addView(codeActions, spaced(8));

        Button manualTrust = button("管理传统连接授权", false);
        manualTrust.setOnClickListener(v -> showManualTrust());
        content.addView(manualTrust, spaced(8));

        Button copyInvite = copyInviteButton = button(getString(R.string.copy_invitation), false);
        copyInvite.setOnClickListener(v -> copyFirstInvitationToClipboard());
        content.addView(copyInvite, spaced(8));
        Button showQr = qrButton = button(getString(R.string.show_offline_qr), true);
        showQr.setOnClickListener(v -> showOfflineQrDialog());
        content.addView(showQr, spaced(8));
        codeRevealed = false;

        connectionInfoDialog = showDetails(getString(R.string.connection_details), content);
        connectionInfoDialog.setOnDismissListener(dialog -> {
            codeRevealed = false;
            connectionInfoDialog = null;
            addressSummaryText = null;
            relaySummaryText = null;
            deviceUuidText = null;
            pairingCodeText = null;
            revealCodeButton = copyInviteButton = qrButton = rotateCodeButton = null;
        });
        renderSnapshot(HostCaptureService.currentSnapshot());
    }

    private AlertDialog showDetails(String title, LinearLayout content) {
        ScrollView scroll = new ScrollView(this);
        scroll.addView(content);
        return ui.alert()
                .setTitle(title)
                .setView(scroll)
                .setPositiveButton(getString(R.string.done), null)
                .show();
    }

    private LinearLayout dialogContent() {
        LinearLayout content = ui.vertical();
        content.setPadding(dp(20), dp(6), dp(20), dp(9));
        return content;
    }

    private LinearLayout card(int radius, int padding) {
        LinearLayout card = ui.vertical();
        card.setBackground(ui.background(ui.surface, radius, ui.line));
        card.setClipToOutline(true);
        card.setPadding(dp(padding), dp(padding), dp(padding), dp(padding));
        return card;
    }

    private LinearLayout actionRow() {
        LinearLayout row = new LinearLayout(this);
        row.setGravity(Gravity.CENTER_VERTICAL);
        row.setPadding(dp(12), dp(9), dp(12), dp(9));
        row.setMinimumHeight(dp(58));
        row.setBackground(ui.ripple(Color.TRANSPARENT, 0, 0));
        row.setFocusable(true);
        row.setScreenReaderFocusable(true);
        return row;
    }

    private void addChevron(LinearLayout row) {
        ImageView chevron = new ImageView(this);
        chevron.setImageResource(R.drawable.qd_share_chevron);
        chevron.setColorFilter(ui.muted);
        chevron.setImportantForAccessibility(View.IMPORTANT_FOR_ACCESSIBILITY_NO);
        row.addView(chevron, new LinearLayout.LayoutParams(dp(17), dp(17)));
    }

    private void addSectionTitle(LinearLayout parent, String title) {
        TextView heading = ui.text(title, 16, ui.text, true);
        heading.setAccessibilityHeading(true);
        parent.addView(heading, spaced(17));
    }

    private LinearLayout.LayoutParams spaced(int top) {
        LinearLayout.LayoutParams params = new LinearLayout.LayoutParams(-1, -2);
        params.topMargin = dp(top);
        return params;
    }

    private Button button(String label, boolean primary) {
        Button button = ui.button(label, primary);
        button.setMinWidth(0);
        button.setMinimumWidth(0);
        return button;
    }

    private void styleButton(Button button, int foreground, int background, int stroke) {
        button.setTextColor(foreground);
        button.setBackground(ui.ripple(background, 14, stroke));
    }

    private void updateManualCode() {
        if (HostCaptureService.isSharingActive() || !pairingCode.isEmpty() || account.signedIn()) return;
        if (!account.willRestore() || "loggedOut".equals(account.state().optString("phase"))) {
            pairingCode = HostCaptureService.loadOrGeneratePersistedPairingCode(store);
        }
    }

    private Switch accountSwitch(String title, String setting) {
        Switch toggle = new Switch(this);
        toggle.setText(title);
        toggle.setTextColor(ui.text);
        toggle.setMinHeight(dp(48));
        toggle.setOnCheckedChangeListener((button, value) -> {
            if (renderingAccountSettings || updatingAccountSettings) return;
            try {
                updatingAccountSettings = true;
                accountDirectSwitch.setEnabled(false);
                confirmAccountDirectSwitch.setEnabled(false);
                account.call("account.settings.set", new JSONObject().put(setting, value), (result, error) -> {
                    updatingAccountSettings = false;
                    if (isDestroyed()) return;
                    renderAccountSettings(result == null ? account.state().optJSONObject("settings") : result);
                    if (!error.isEmpty()) {
                        Toast.makeText(this, error, Toast.LENGTH_LONG).show();
                    }
                });
            } catch (org.json.JSONException impossible) {
                updatingAccountSettings = false;
                renderAccountSettings();
            }
        });
        return toggle;
    }

    private void renderAccountSettings() {
        renderAccountSettings(account.state().optJSONObject("settings"));
    }

    private void renderAccountSettings(JSONObject settings) {
        if (accountPanel == null) return;
        accountPanel.setVisibility(account.signedIn() ? View.VISIBLE : View.GONE);
        renderIDPanel();
        if (settings == null || updatingAccountSettings) return;
        boolean direct = settings.optBoolean("accountDirect");
        renderingAccountSettings = true;
        accountDirectSwitch.setChecked(direct);
        confirmAccountDirectSwitch.setChecked(settings.optBoolean("confirmAccountDirect"));
        accountDirectSwitch.setEnabled(true);
        confirmAccountDirectSwitch.setEnabled(direct);
        renderingAccountSettings = false;
    }

    private LinearLayout buildIDPanel() {
        idPanel = card(16, 12);
        idPanel.addView(ui.text("设备 ID 与验证码", 17, ui.text, true));
        idNumber = ui.text("", 17, ui.text, true);
        idPanel.addView(idNumber, spaced(8));
        Button copyNumber = button("复制设备 ID", false);
        copyNumber.setOnClickListener(view -> {
            JSONObject device = account.state().optJSONObject("device");
            if (device != null && device.optLong("nid") > 0) copyIDValue("设备 ID", String.valueOf(device.optLong("nid")), false);
        });
        idPanel.addView(copyNumber, spaced(4));
        idCode = ui.text("", 18, ui.text, true);
        idCode.setTypeface(Typeface.MONOSPACE);
        idPanel.addView(idCode, spaced(8));
        idReveal = button("显示验证码", false);
        idReveal.setOnClickListener(view -> {
            idCodeVisible = !idCodeVisible;
            renderIDPanel();
        });
        idCopy = button("复制验证码", false);
        idCopy.setOnClickListener(view -> {
            JSONObject state = account.state().optJSONObject("idConnect");
            if (state != null && !state.optString("code").isEmpty()) copyIDValue("验证码", state.optString("code"), true);
        });
        LinearLayout actions = ui.horizontal();
        actions.addView(idReveal, new LinearLayout.LayoutParams(0, -2, 1f));
        actions.addView(idCopy, new LinearLayout.LayoutParams(0, -2, 1f));
        idPanel.addView(actions, spaced(4));
        Button refresh = button("刷新验证码", false);
        refresh.setOnClickListener(view -> account.call("idconnect.refreshCode", new JSONObject(), this::handleIDSetting));
        idPanel.addView(refresh, spaced(4));
        idStatus = ui.text("", 13, ui.muted, false);
        idPanel.addView(idStatus, spaced(6));
        Button settings = button("ID 连接设置", false);
        settings.setOnClickListener(view -> showIDSettings());
        idPanel.addView(settings, spaced(5));
        return idPanel;
    }

    private void renderIDPanel() {
        if (idPanel == null) return;
        JSONObject state = account.state().optJSONObject("idConnect");
        JSONObject device = account.state().optJSONObject("device");
        if (state == null || device == null || !account.signedIn()) {
            idCodeVisible = false;
            idCode.setText("");
            idPanel.setVisibility(View.GONE);
            return;
        }
        idPanel.setVisibility(View.VISIBLE);
        long nid = device.optLong("nid");
        idNumber.setText(nid > 0 ? groupedID(nid) : "设备 ID 暂不可用");
        String code = state.optString("code");
        idCode.setText(code.isEmpty() ? "验证码准备中" : idCodeVisible ? code : "••••••");
        idReveal.setText(idCodeVisible ? "隐藏验证码" : "显示验证码");
        idReveal.setEnabled(!code.isEmpty());
        idCopy.setEnabled(!code.isEmpty());
        long seconds = state.optLong("lockedUntil") - System.currentTimeMillis() / 1000;
        String info = seconds > 0 ? "暂时锁定 · 约 " + ((seconds + 59) / 60) + " 分钟后可重试"
                : state.optBoolean("available") ? "" : state.optString("reason");
        idStatus.setText(info);
        idStatus.setVisibility(info.isEmpty() ? View.GONE : View.VISIBLE);
    }

    private static String groupedID(long nid) {
        String id = String.format(java.util.Locale.ROOT, "%09d", nid);
        return id.substring(0, 3) + " " + id.substring(3, 6) + " " + id.substring(6);
    }

    private void copyIDValue(String label, String value, boolean sensitive) {
        ClipboardManager clipboard = getSystemService(ClipboardManager.class);
        if (clipboard == null) return;
        ClipData clip = ClipData.newPlainText(label, value);
        if (sensitive && Build.VERSION.SDK_INT >= 24) {
            PersistableBundle extras = new PersistableBundle();
            extras.putBoolean("android.content.extra.IS_SENSITIVE", true);
            clip.getDescription().setExtras(extras);
        }
        clipboard.setPrimaryClip(clip);
        Toast.makeText(this, "已复制" + label, Toast.LENGTH_SHORT).show();
    }

    private void showIDSettings() {
        JSONObject state = account.state().optJSONObject("idConnect");
        if (state == null) return;
        LinearLayout content = dialogContent();
        addIDChoice(content, state, "谁可以连接本机", "permission",
                new String[]{"其他人凭 ID + 验证码", "验证后仍需本机确认", "仅同账号", "全部禁止"},
                new String[]{"all", "confirm", "accountOnly", "none"});
        addIDChoice(content, state, "验证方式", "verify",
                new String[]{"仅临时验证码", "仅固定密码", "两者皆可"}, new String[]{"temp", "fixed", "both"});
        addIDChoice(content, state, "验证码形态", "codeStyle",
                new String[]{"6 位数字", "6 位字母数字", "8 位字母数字"}, new String[]{"digits6", "alnum6", "alnum8"});
        addIDChoice(content, state, "验证码更新", "rotate",
                new String[]{"手动", "每次远控结束后", "每小时", "每 12 小时", "每天"},
                new String[]{"manual", "afterSession", "hourly", "12h", "daily"});
        int minimum = state.optInt("minFixedPassword", 8);
        boolean canEditPassword = state.optBoolean("allowsFixedPassword", true);
        String fixedReason = HostIDListsDialog.restriction(state, "verify", "fixed");
        Button password = button(state.optBoolean("hasPassword") ? "更新固定密码" : "设置固定密码", false);
        password.setEnabled(canEditPassword);
        password.setOnClickListener(view -> showFixedPassword(state.optBoolean("hasPassword"), minimum));
        content.addView(password, spaced(8));
        if (!canEditPassword) content.addView(ui.text(fixedReason.isEmpty() ? "服务策略禁止固定密码" : fixedReason, 13, ui.muted, false), spaced(4));
        if (state.has("listMode")) {
            Button lists = button("管理黑白名单与来访", false);
            lists.setOnClickListener(view -> newIDListsDialog().open());
            content.addView(lists, spaced(8));
        }
        Button trusted = button("管理受信任的设备", false);
        trusted.setOnClickListener(view -> showAccountTrust());
        content.addView(trusted, spaced(8));
        if (QuietDeskAccessibilityService.canLockScreen()) {
            Switch lock = new Switch(this);
            lock.setText("非同账号会话结束后自动锁屏");
            lock.setTextColor(ui.text);
            lock.setChecked(state.optBoolean("lockAfterSession"));
            lock.setOnCheckedChangeListener((button, checked) -> setIDValue("lockAfterSession", checked));
            content.addView(lock, spaced(8));
        }
        visibleIDPolicy = idPolicyKey(state);
        AlertDialog dialog = showDetails("ID 连接设置", content);
        idSettingsDialog = dialog;
        dialog.setOnDismissListener(ignored -> {
            if (idSettingsDialog == dialog) idSettingsDialog = null;
        });
    }

    private static String idPolicyKey(JSONObject state) {
        return state.optString("restrictions") + "|" + state.optInt("minFixedPassword", 8) + "|" +
                state.optBoolean("allowsFixedPassword", true);
    }

    private void refreshIDPolicyDialog(JSONObject state) {
        if (idSettingsDialog == null || !idSettingsDialog.isShowing()) return;
        if (state == null || !visibleIDPolicy.equals(idPolicyKey(state))) {
            idSettingsDialog.dismiss();
            if (state != null && resumed) showIDSettings();
        }
    }

    private HostIDListsDialog newIDListsDialog() {
        if (idListsDialog != null) idListsDialog.close();
        idListsDialog = new HostIDListsDialog(this, ui, account);
        return idListsDialog;
    }

    private void addIDChoice(LinearLayout content, JSONObject state, String title, String field, String[] labels, String[] values) {
        int current = java.util.Arrays.asList(values).indexOf(state.optString(field));
        Button button = button(title + (current >= 0 ? " · " + labels[current] : ""), false);
        button.setOnClickListener(view -> {
            JSONObject latest = account.state().optJSONObject("idConnect");
            if (latest == null) return;
            String[] options = labels.clone();
            boolean[] allowed = new boolean[values.length];
            for (int i = 0; i < values.length; i++) {
                String reason = HostIDListsDialog.restriction(latest, field, values[i]);
                allowed[i] = reason.isEmpty();
                if (!allowed[i]) options[i] += "\n" + reason;
            }
            ArrayAdapter<String> choices = new ArrayAdapter<>(this, android.R.layout.select_dialog_singlechoice, options) {
                @Override public boolean areAllItemsEnabled() { return false; }
                @Override public boolean isEnabled(int position) { return allowed[position]; }
                @Override public View getView(int position, View convertView, android.view.ViewGroup parent) {
                    View item = super.getView(position, convertView, parent);
                    item.setEnabled(allowed[position]);
                    if (item instanceof TextView text) text.setTextColor(allowed[position] ? ui.text : ui.muted);
                    return item;
                }
            };
            int selected = java.util.Arrays.asList(values).indexOf(latest.optString(field));
            ui.alert().setTitle(title).setSingleChoiceItems(choices, selected, (dialog, option) -> {
                if (!allowed[option]) return;
                dialog.dismiss();
                setIDValue(field, values[option]);
                if (idSettingsDialog != null) idSettingsDialog.dismiss();
            }).setNegativeButton(getString(R.string.cancel), null).show();
        });
        content.addView(button, spaced(7));
    }

    private void setIDValue(String field, Object value) {
        try {
            account.call("idconnect.set", new JSONObject().put(field, value), this::handleIDSetting);
        } catch (org.json.JSONException e) {
            Toast.makeText(this, "无法更新 ID 连接设置", Toast.LENGTH_SHORT).show();
        }
    }

    private void handleIDSetting(JSONObject result, String error) {
        if (!isDestroyed() && !error.isEmpty()) Toast.makeText(this, error, Toast.LENGTH_LONG).show();
    }

    private void showFixedPassword(boolean exists, int minimum) {
        LinearLayout content = dialogContent();
        EditText password = ui.input(minimum + " 至 64 个字符", "", InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_VARIATION_PASSWORD);
        password.setSaveEnabled(false);
        if (Build.VERSION.SDK_INT >= 26) password.setImportantForAutofill(View.IMPORTANT_FOR_AUTOFILL_NO);
        content.addView(password);
        AlertDialog.Builder builder = new AlertDialog.Builder(this).setTitle("固定密码").setView(content)
                .setNegativeButton(getString(R.string.cancel), null).setPositiveButton("保存", null);
        if (exists) builder.setNeutralButton("清除", (dialog, which) -> setFixedPassword(""));
        AlertDialog dialog = builder.create();
        dialog.setOnDismissListener(ignored -> password.getText().clear());
        dialog.setOnShowListener(ignored -> dialog.getButton(AlertDialog.BUTTON_POSITIVE).setOnClickListener(view -> {
            String value = password.getText().toString();
            if (value.trim().isEmpty()) { password.setError("请输入固定密码"); return; }
            dialog.dismiss();
            setFixedPassword(value);
        }));
        dialog.show();
    }

    private void setFixedPassword(String value) {
        try {
            account.call("idconnect.setPassword", new JSONObject().put("password", value), this::handleIDSetting);
        } catch (org.json.JSONException e) {
            Toast.makeText(this, "无法更新固定密码", Toast.LENGTH_SHORT).show();
        }
    }
    private void showAccountTrust() {
        AccountHostTrustStore store = new AccountHostTrustStore(this);
        AccountHostTrustStore.Owner owner = AccountHostTrustStore.Owner.fromState(account.state());
        if (owner == null) {
            Toast.makeText(this, "请先登录账号", Toast.LENGTH_SHORT).show();
            return;
        }
        LinearLayout content = dialogContent();
        List<AccountHostTrustStore.Viewer> viewers = store.viewers(owner);
        if (viewers.isEmpty()) {
            content.addView(ui.text("暂无受信任的设备", 14, ui.muted, false), spaced(8));
        }
        for (AccountHostTrustStore.Viewer viewer : viewers) {
            String label = viewer.name() + "（" + groupedID(viewer.nid()) + "）";
            Button revoke = button("撤销 " + label, false);
            revoke.setOnClickListener(view -> revokeTrust = ui.alert()
                    .setTitle("撤销设备信任？")
                    .setMessage("撤销后，" + label + "需要重新获得你的许可。使用此凭据的会话也会断开。")
                    .setNegativeButton(getString(R.string.cancel), null)
                    .setPositiveButton("撤销信任", (dialog, which) -> {
                        AccountHostTrustStore.Owner current = AccountHostTrustStore.Owner.fromState(account.state());
                        if (!owner.equals(current) || !HostCaptureService.revokeAccountTrust(store, owner, viewer.id())) {
                            Toast.makeText(this, "无法撤销设备信任", Toast.LENGTH_SHORT).show();
                            return;
                        }
                        dismissTrustDialogs();
                        showAccountTrust();
                    }).show());
            content.addView(revoke, spaced(8));
        }
        trustedOwner = owner;
        trustedDevices = showDetails("受信任的设备", content);
    }

    private void dismissTrustDialogs() {
        if (revokeTrust != null) revokeTrust.dismiss();
        if (trustedDevices != null) trustedDevices.dismiss();
        revokeTrust = null;
        trustedDevices = null;
        trustedOwner = null;
    }

    private void showManualTrust() {
        AccountHostTrustStore credentials = new AccountHostTrustStore(this);
        LinearLayout content = new LinearLayout(this);
        content.setOrientation(LinearLayout.VERTICAL);
        List<AccountHostTrustStore.ManualViewer> viewers = credentials.manualViewers();
        if (viewers.isEmpty()) content.addView(ui.text("暂无传统连接授权", 14, ui.muted, false));
        for (AccountHostTrustStore.ManualViewer viewer : viewers) {
            String label = viewer.name() + " · " + viewer.id().split("-", 2)[0];
            Button revoke = button("撤销 " + label, false);
            revoke.setOnClickListener(view -> {
                manualTrustDialog.dismiss();
                manualTrustDialog = ui.alert().setTitle("撤销传统连接授权？")
                        .setMessage(label + "\n撤销后，当前连接会结束，此设备需要重新申请。")
                        .setPositiveButton("撤销", (dialog, which) -> {
                            if (!HostCaptureService.revokePairing(credentials, viewer.id())) {
                                Toast.makeText(this, "无法撤销授权", Toast.LENGTH_SHORT).show();
                            }
                            showManualTrust();
                        })
                        .setNegativeButton(getString(R.string.cancel), null).show();
            });
            content.addView(revoke, spaced(8));
        }
        manualTrustDialog = showDetails("传统连接授权", content);
    }

    private void showPairingApproval(HostCaptureService.HostSnapshot snap) {
        HostCaptureService.PairingApproval next = snap.pairingApproval;
        if (!resumed || next == null || !snap.accountApprovals.isEmpty()) {
            dismissPairingApproval();
            return;
        }
        if (next.id().equals(pairingApprovalId)) return;
        dismissPairingApproval();
        pairingApprovalId = next.id();
        pairingApprovalDialog = ui.alert().setTitle(getString(R.string.confirm_pairing))
                .setMessage(getString(R.string.pairing_request, next.name(), next.code()))
                .setPositiveButton(getString(R.string.approve_trust), (dialog, which) -> decidePairing(next.id(), true))
                .setNegativeButton(getString(R.string.deny), (dialog, which) -> decidePairing(next.id(), false))
                .setOnCancelListener(dialog -> decidePairing(next.id(), false))
                .show();
    }

    private void decidePairing(String id, boolean allow) {
        pairingApprovalDialog = null;
        if (!HostCaptureService.decidePairing(id, allow)) {
            Toast.makeText(this, getString(R.string.request_ended), Toast.LENGTH_SHORT).show();
        }
    }

    private void dismissPairingApproval() {
        if (pairingApprovalDialog != null) pairingApprovalDialog.dismiss();
        pairingApprovalDialog = null;
        pairingApprovalId = null;
    }

    private void showPendingApproval(HostCaptureService.HostSnapshot snap) {
        HostCaptureService.AccountApproval next = snap.accountApprovals.isEmpty()
                ? null : snap.accountApprovals.get(0);
        if (!resumed || next == null) {
            dismissApprovalDialog();
            return;
        }
        if (next.id().equals(approvalId)) return;
        dismissApprovalDialog();
        approvalId = next.id();
        String deviceId = groupedID(next.deviceId());
        boolean code = "code".equals(next.mode());
        boolean organization = "organization".equals(next.mode());
        AlertDialog.Builder builder = new AlertDialog.Builder(this)
                .setTitle(organization ? getString(R.string.team_request) : code ? getString(R.string.verify_id) : getString(R.string.same_account_request))
                .setMessage(organization
                        ? getString(next.viewOnly() ? R.string.team_view_request : R.string.team_control_request,
                                next.deviceName(), deviceId)
                        : code ? getString(R.string.code_request, next.deviceName(), next.accountName(), deviceId)
                        : getString(R.string.account_request, next.deviceName(), deviceId))
                .setPositiveButton(next.canTrust() ? getString(R.string.allow_once) : (code ? getString(R.string.approve) : getString(R.string.allow)),
                        (dialog, which) -> decideAccountViewer(next.id(), true, false))
                .setNegativeButton(getString(R.string.deny), (dialog, which) -> decideAccountViewer(next.id(), false, false))
                .setOnCancelListener(dialog -> decideAccountViewer(next.id(), false, false));
        if (next.canTrust()) {
            LinearLayout choice = new LinearLayout(this);
            choice.setOrientation(LinearLayout.VERTICAL);
            int padding = dp(20);
            choice.setPadding(padding, 0, padding, 0);
            Button trust = button(getString(R.string.trust_device), false);
            trust.setOnClickListener(view -> decideAccountViewer(next.id(), true, true));
            choice.addView(trust, spaced(8));
            choice.addView(ui.text(getString(R.string.trust_help), 13, ui.muted, false),
                    spaced(4));
            builder.setView(choice);
        }
        JSONObject idConnect = account.state().optJSONObject("idConnect");
        boolean canHandleVisitor = code && next.visitor() != null && idConnect != null && idConnect.has("listMode");
        if (canHandleVisitor) builder.setNeutralButton(getString(R.string.more_actions), null);
        AlertDialog dialog = builder.create();
        accountApprovalDialog = dialog;
        dialog.setOnShowListener(ignored -> {
            if (!canHandleVisitor) return;
            dialog.getButton(AlertDialog.BUTTON_NEUTRAL).setOnClickListener(view ->
                    newIDListsDialog().showVisitActions(next.visitor().session(), next.deviceName(), () -> {
                        if (next.id().equals(approvalId)) decideAccountViewer(next.id(), false, false);
                    }));
        });
        dialog.show();
    }

    private void decideAccountViewer(String id, boolean allow, boolean trust) {
        dismissApprovalDialog();
        if (!HostCaptureService.decideAccountViewer(id, allow, trust)) {
            Toast.makeText(this, getString(R.string.request_ended), Toast.LENGTH_SHORT).show();
        }
    }

    private void dismissApprovalDialog() {
        if (accountApprovalDialog != null) accountApprovalDialog.dismiss();
        accountApprovalDialog = null;
        approvalId = null;
    }

    private void showMappingApproval(HostCaptureService.HostSnapshot snap) {
        HostCaptureService.MappingApproval next = snap.mappingApprovals.isEmpty() ? null : snap.mappingApprovals.get(0);
        if (!resumed || !snap.sharing || next == null || (!snap.accountApprovals.isEmpty() || snap.pairingApproval != null)) {
            dismissMappingApproval();
            return;
        }
        if (next.id().equals(mappingApprovalId)) return;
        dismissMappingApproval();
        mappingApprovalId = next.id();
        mappingApprovalDialog = ui.alert().setTitle(getString(R.string.allow_mapping))
                .setMessage(getString(R.string.mapping_request, next.address()))
                .setPositiveButton(getString(R.string.allow), (dialog, which) -> decideMapping(next.id(), true))
                .setNegativeButton(getString(R.string.deny), (dialog, which) -> decideMapping(next.id(), false))
                .setOnCancelListener(dialog -> decideMapping(next.id(), false)).show();
    }

    private void decideMapping(String id, boolean allow) {
        dismissMappingApproval();
        if (!HostCaptureService.decideMapping(id, allow)) {
            Toast.makeText(this, getString(R.string.request_ended), Toast.LENGTH_SHORT).show();
        }
    }

    private void dismissMappingApproval() {
        if (mappingApprovalDialog != null) mappingApprovalDialog.dismiss();
        mappingApprovalDialog = null;
        mappingApprovalId = null;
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

    private boolean personalAssistance() {
        return getIntent().getBooleanExtra(EXTRA_PERSONAL_ASSISTANCE, false);
    }

    private void showPersonalConsent() {
        AlertDialog.Builder dialog = new AlertDialog.Builder(this)
                .setTitle(R.string.assist_share_personal)
                .setMessage(R.string.assist_share_personal_detail)
                .setNegativeButton(android.R.string.cancel, null)
                .setPositiveButton(R.string.assist_view_only, (d, w) -> startPersonalSharing(false));
        if (QuietDeskAccessibilityService.isServiceConnected()) {
            dialog.setNeutralButton(R.string.assist_share_with_control, (d, w) -> startPersonalSharing(true));
        }
        dialog.show();
    }

    private void startPersonalSharing(boolean control) {
        pendingAssistControl = control;
        requestStartSharing();
    }

    private void requestStartSharing() {
        if (pairingCode.isEmpty() && account.willRestore() && account.state().optString("phase").isEmpty()) {
            Toast.makeText(this, "正在加载账号，请稍后重试，或先设置配对码", Toast.LENGTH_LONG).show();
            return;
        }
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU
                && checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS)
                        != PackageManager.PERMISSION_GRANTED) {
            requestPermissions(
                    new String[]{Manifest.permission.POST_NOTIFICATIONS}, REQ_POST_NOTIFICATIONS);
            return;
        }
        requestMediaProjection();
    }

    private void requestMediaProjection() {
        MediaProjectionManager mgr =
                (MediaProjectionManager) getSystemService(Context.MEDIA_PROJECTION_SERVICE);
        if (mgr == null) {
            Toast.makeText(this, getString(R.string.projection_unavailable), Toast.LENGTH_LONG).show();
            return;
        }
        pendingAccountSharing = account.signedIn();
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
            if (resultCode == RESULT_OK && data != null && !HostCaptureService.isSharingActive()) {
                Intent svc = new Intent(this, HostCaptureService.class);
                svc.setAction(HostCaptureService.ACTION_START);
                svc.putExtra(HostCaptureService.EXTRA_RESULT_CODE, resultCode);
                svc.putExtra(HostCaptureService.EXTRA_RESULT_DATA, data);
                boolean personal = personalAssistance();
                if (personal) desiredAllowControl = pendingAssistControl;
                svc.putExtra(EXTRA_PERSONAL_ASSISTANCE, personal);
                svc.putExtra(HostCaptureService.EXTRA_ALLOW_CONTROL, desiredAllowControl);
                svc.putExtra(HostCaptureService.EXTRA_AUDIO_ENABLED, desiredAudioEnabled);
                svc.putExtra(HostCaptureService.EXTRA_PAIRING_CODE, pairingCode);
                svc.putExtra(HostCaptureService.EXTRA_ACCOUNT_SHARING, pendingAccountSharing);
                if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
                    startForegroundService(svc);
                } else {
                    startService(svc);
                }
            } else {
                Toast.makeText(this, getString(R.string.projection_denied), Toast.LENGTH_SHORT).show();
            }
            pendingAccountSharing = false;
            pendingAssistControl = false;
        }
    }

    @Override
    public void onRequestPermissionsResult(
            int requestCode, String[] permissions, int[] grantResults) {
        super.onRequestPermissionsResult(requestCode, permissions, grantResults);
        if (requestCode == REQ_POST_NOTIFICATIONS) {
            // MediaProjection presents a separate system prompt and has its own stop affordance.
            if (!isFinishing() && !HostCaptureService.isSharingActive()) requestMediaProjection();
        }
        if (requestCode == REQ_RECORD_AUDIO) {
            boolean granted = grantResults.length > 0
                    && grantResults[0] == PackageManager.PERMISSION_GRANTED;
            desiredAudioEnabled = granted;
            updateAudioStatus(HostCaptureService.currentSnapshot());
            if (!granted) {
                Toast.makeText(
                        this,
                        getString(R.string.audio_denied),
                        Toast.LENGTH_SHORT)
                        .show();
            }
        }
    }

    private void showRecordingNotice() {
        HostCaptureService.RecordingNotice notice = HostCaptureService.currentRecordingNotice();
        if (notice == null) return;
        if (notice.approved()) {
            HostCaptureService.answerRecording(notice, false);
            return;
        }
        new AlertDialog.Builder(this).setTitle(getString(R.string.recording_title))
                .setMessage(getString(R.string.recording_detail))
                .setNegativeButton(getString(R.string.deny), (d, w) -> HostCaptureService.answerRecording(notice, false))
                .setPositiveButton(getString(R.string.allow_recording), (d, w) -> HostCaptureService.answerRecording(notice, true))
                .show();
    }

    private boolean canAllowNote(SessionNotesScope scope, HostCaptureService.SessionNoteConsent consent) {
        return !personalAssistance() && scope != null && consent != null
                && scope.epoch() == consent.epoch() && scope.account().equals(consent.account())
                && scope.online(account.state());
    }

    private void allowSessionNote() {
        SessionNotesScope scope = SessionNotesScope.from(account.state());
        HostCaptureService.SessionNoteConsent consent = HostCaptureService.currentSessionNoteConsent();
        if (!canAllowNote(scope, consent) || consent.equals(pendingNoteConsent) || HostCaptureService.noteDecision(consent) != null) return;
        pendingNoteConsent = consent;
        renderSnapshot(HostCaptureService.currentSnapshot());
        scope.call(account, "allow", consent.session(), null, (reply, error) -> {
            if (error.isEmpty()) {
                HostCaptureService.recordNoteDecision(scope, consent.session(), HostCaptureService.SessionNoteDecision.APPROVED);
            }
            if (!consent.equals(pendingNoteConsent)) return;
            pendingNoteConsent = null;
            if (isFinishing() || isDestroyed() || !scope.online(account.state())) return;
            Toast.makeText(this, error.isEmpty() ? "已授权，可在账号的会后留言中撤销。" : error, Toast.LENGTH_SHORT).show();
            renderSnapshot(HostCaptureService.currentSnapshot());
        });
    }

    private void renderSnapshot(HostCaptureService.HostSnapshot snap) {
        statusBadge.setText(snap.sharing ? getString(R.string.sharing_now) : getString(R.string.not_sharing));
        statusBadge.setTextColor(snap.sharing ? ui.success : ui.muted);
        int activeBackground = ui.dark ? 0xFF234635 : 0xFFE4F4ED;
        statusBadge.setBackground(ui.background(snap.sharing ? activeBackground : ui.page, 16, 0));
        toggleShareBtn.setText(snap.sharing ? getString(R.string.stop_sharing) : getString(R.string.start_sharing));
        if (snap.sharing) {
            styleButton(toggleShareBtn, ui.danger, ui.surface, ui.danger);
        } else {
            styleButton(toggleShareBtn, Color.WHITE, MobileUi.BLUE, 0);
        }

        boolean hasViewer = snap.sharing && snap.viewerConnected;
        disconnectViewerBtn.setVisibility(hasViewer ? View.VISIBLE : View.GONE);
        HostCaptureService.SessionNoteConsent note = HostCaptureService.currentSessionNoteConsent();
        boolean offerNote = hasViewer && canAllowNote(SessionNotesScope.from(account.state()), note);
        sessionNoteBtn.setVisibility(offerNote ? View.VISIBLE : View.GONE);
        HostCaptureService.SessionNoteDecision decision = HostCaptureService.noteDecision(note);
        String noteAction = "允许本次会话结束后接收一条留言";
        if (decision == HostCaptureService.SessionNoteDecision.APPROVED) noteAction = "已提交本次留言授权";
        if (decision == HostCaptureService.SessionNoteDecision.REVOKED) noteAction = "本次会后留言授权已撤销";
        sessionNoteBtn.setText(noteAction);
        sessionNoteBtn.setEnabled(offerNote && decision == null && !note.equals(pendingNoteConsent));
        sessionChatBtn.setVisibility(hasViewer && HostCaptureService.hasSessionChat() ? View.VISIBLE : View.GONE);
        HostCaptureService.RecordingNotice recording = HostCaptureService.currentRecordingNotice();
        sessionRecordingBtn.setVisibility(hasViewer && recording != null ? View.VISIBLE : View.GONE);
        if (recording != null) sessionRecordingBtn.setText(recording.approved() ? getString(R.string.stop_remote_recording) : getString(R.string.view_recording_request));
        HostCaptureService.SummaryPermission summary = HostCaptureService.currentSummaryPermission();
        summaryPermissionBtn.setVisibility(hasViewer && summary != null ? View.VISIBLE : View.GONE);
        if (summary != null) {
            summaryPermissionBtn.setText(summary.allowed() ? getString(R.string.revoke_summary) : getString(R.string.allow_summary));
        }
        if (hasViewer) {
            String name = snap.viewerName == null ? "" : snap.viewerName.trim();
            sharingTitle.setText(name.isEmpty() ? getString(R.string.remote_connected) : getString(R.string.device_connected, name));
            boolean controlLive = HostCaptureService.isRemoteControlAllowed();
            String detail = controlLive ? getString(R.string.session_control) : getString(R.string.session_view);
            if (recording != null) {
                detail += recording.approved() ? "\n已允许对方录制视频" : "\n对方正在请求录制";
            }
            if (snap.streamSummary != null && !snap.streamSummary.isEmpty()) {
                detail += "\n" + snap.streamSummary;
            }
            viewerBanner.setText(detail);
        } else {
            sharingTitle.setText(snap.sharing ? getString(R.string.wait_remote) : getString(R.string.share_this_device));
            if (snap.lastError != null && !snap.lastError.isEmpty()) {
                viewerBanner.setText(snap.lastError);
            } else if (account.signedIn() && pairingCode.isEmpty()) {
                JSONObject settings = account.state().optJSONObject("settings");
                JSONObject id = account.state().optJSONObject("idConnect");
                JSONObject server = account.state().optJSONObject("server");
                JSONObject features = server == null ? null : server.optJSONObject("features");
                String permission = id == null ? "" : id.optString("permission");
                if (features != null && features.optBoolean("idConnect")
                        && ("all".equals(permission) || "confirm".equals(permission))) {
                    viewerBanner.setText("其他设备可按 ID 连接设置请求远程。手动配对码尚未设置。");
                } else {
                    viewerBanner.setText(settings != null && !settings.optBoolean("accountDirect")
                            ? "账号直连已关闭。启用后，本账号设备可以连接。"
                            : "仅本账号设备和已信任设备可以连接。如需让其他设备用配对码连接，请先设置配对码。");
                }
            } else {
                viewerBanner.setText(snap.sharing
                        ? "使用下方连接信息从另一台设备接入。"
                        : "启动后，其他设备可通过连接信息查看此屏幕。");
            }
        }

        if (relaySummaryText != null) {
            relaySummaryText.setText("自建中继：" + snap.relaySummary);
            String uuid = (snap.deviceId != null && !snap.deviceId.isEmpty())
                    ? snap.deviceId
                    : store.viewerDeviceId();
            deviceUuidText.setText("本机设备 ID：" + uuid);
        }
        refreshPermissionAndAddressState();
        updatePairingCodeDisplay();
        showMappingApproval(snap);
        showPairingApproval(snap);
        showPendingApproval(snap);
    }

    private void refreshPermissionAndAddressState() {
        HostCaptureService.HostSnapshot snap = HostCaptureService.currentSnapshot();
        boolean settingOn = QuietDeskAccessibilityService.isSettingChecked(this);
        boolean serviceLive = QuietDeskAccessibilityService.isServiceConnected();
        if (!serviceLive) {
            a11yStatusText.setText(settingOn ? getString(R.string.accessibility_pending) : getString(R.string.accessibility_off));
        } else if (!(snap.sharing ? snap.allowControl : desiredAllowControl)) {
            a11yStatusText.setText(getString(R.string.view_only));
        } else if (snap.sharing && !HostCaptureService.isRemoteControlAllowed()) {
            a11yStatusText.setText(getString(R.string.control_paused));
        } else {
            a11yStatusText.setText(snap.sharing ? getString(R.string.control_live) : getString(R.string.accessibility_connected));
        }
        boolean controlLive = snap.sharing && HostCaptureService.isRemoteControlAllowed();
        a11yStatusText.setTextColor(controlLive ? ui.success : ui.muted);
        updateAudioStatus(snap);
        if (addressSummaryText == null) {
            return;
        }

        List<String> candidates = collectShareableAddresses();
        int port = snap.sharing ? snap.localPort : 5908;
        if (candidates.isEmpty()) {
            addressSummaryText.setText("暂未发现可用的局域网或组网地址");
        } else {
            StringBuilder addresses = new StringBuilder("可用直连地址");
            for (String address : candidates) {
                addresses.append("\n").append(address).append(":").append(port);
            }
            addressSummaryText.setText(addresses.toString());
        }
    }

    private void updateAudioStatus(HostCaptureService.HostSnapshot snap) {
        boolean granted = checkSelfPermission(Manifest.permission.RECORD_AUDIO)
                == PackageManager.PERMISSION_GRANTED;
        refreshingAudioSwitch = true;
        shareAudioSwitch.setChecked(desiredAudioEnabled && granted);
        refreshingAudioSwitch = false;
        if (snap.sharing) {
            boolean audioAvailable = granted && snap.audioEnabled;
            String summary = audioAvailable ? "本次共享允许传送声音" : "本次共享未启用声音";
            if ((desiredAudioEnabled && granted) != audioAvailable) {
                summary += " · 更改在下次共享时生效";
            }
            audioStatusText.setText(summary);
        } else {
            audioStatusText.setText(granted ? "" : getString(R.string.audio_permission_required));
        }
        audioStatusText.setVisibility(audioStatusText.length() == 0 ? View.GONE : View.VISIBLE);
    }

    private void updatePairingCodeDisplay() {
        if (pairingCodeText == null) {
            return;
        }
        if (pairingCode == null || pairingCode.isEmpty()) {
            pairingCodeText.setText("配对码待配置");
        } else {
            pairingCodeText.setText(codeRevealed ? "配对码：" + pairingCode : "配对码：••••••••");
        }
        boolean configured = pairingCode != null && !pairingCode.isEmpty();
        revealCodeButton.setEnabled(configured);
        copyInviteButton.setEnabled(configured);
        qrButton.setEnabled(configured);
        rotateCodeButton.setText(configured ? "更换配对码" : "设置配对码");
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
        for (String address : snap.publishedTailnetAddresses) {
            if (!list.contains(address)) list.add(address);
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
        caption.setTextColor(ui.muted);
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

        activeQrDialog = ui.alert()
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
        ui.alert()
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

    private int dp(int value) {
        return ui.dp(value);
    }
}
