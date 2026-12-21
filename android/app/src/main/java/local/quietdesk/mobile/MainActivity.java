package local.quietdesk.mobile;

import android.app.Activity;
import android.app.AlertDialog;
import android.app.Dialog;
import android.content.Intent;
import android.content.res.Configuration;
import android.content.res.ColorStateList;
import android.graphics.Canvas;
import android.graphics.Color;
import android.graphics.Paint;
import android.graphics.drawable.Drawable;
import android.graphics.drawable.GradientDrawable;
import android.os.Bundle;
import android.text.Editable;
import android.text.InputType;
import android.text.TextWatcher;
import android.text.method.PasswordTransformationMethod;
import android.util.TypedValue;
import android.view.Gravity;
import android.view.ViewGroup;
import android.view.Window;
import android.view.WindowManager;
import android.view.accessibility.AccessibilityNodeInfo;
import android.view.inputmethod.InputMethodManager;
import android.view.View;
import android.widget.Button;
import android.widget.CheckBox;
import android.widget.EditText;
import android.widget.FrameLayout;
import android.widget.ImageView;
import android.widget.LinearLayout;
import android.widget.ScrollView;
import android.widget.TextView;
import android.widget.Toast;
import java.util.ArrayList;
import java.util.HashSet;
import java.util.List;
import java.util.Locale;
import java.util.Set;
import java.util.function.Consumer;
import local.quietdesk.mobile.MobileUi.Icon;
import local.quietdesk.mobile.core.NativeBridge;
import local.quietdesk.mobile.host.HostCaptureService;
import local.quietdesk.mobile.host.HostSharingActivity;
import local.quietdesk.mobile.net.LanDiscovery;
import local.quietdesk.mobile.net.WakeOnLan;
import local.quietdesk.mobile.account.AccountActivity;
import local.quietdesk.mobile.account.AccountLinesDialog;
import local.quietdesk.mobile.account.AccountAddress;
import local.quietdesk.mobile.account.AccountManager;
import local.quietdesk.mobile.account.DeviceDirectory;
import local.quietdesk.mobile.account.SiteWake;
import local.quietdesk.mobile.account.TeamDirectory;
import local.quietdesk.mobile.files.AccountFilesActivity;
import local.quietdesk.mobile.account.DeviceDetailsActivity;
import local.quietdesk.mobile.account.DeviceRoute;
import local.quietdesk.mobile.qr.QrScannerActivity;
import local.quietdesk.mobile.session.SessionActivity;
import local.quietdesk.mobile.storage.DeviceRecord;
import local.quietdesk.mobile.storage.DeviceRecordStore;
import local.quietdesk.mobile.storage.RelayNodeStore;
import local.quietdesk.mobile.update.AndroidUpdater;
import org.json.JSONArray;
import org.json.JSONObject;

public final class MainActivity extends Activity {
    public static final String EXTRA_PAGE = "local.quietdesk.mobile.PAGE";
    private final DiagnosticReport.Export diagnosticExport = new DiagnosticReport.Export();
    private static final int REQ_QR_SCAN = 2001;
    private static final String CONNECT = "connect";
    private static final String DEVICES = "devices";
    private static final String SHARE = "share";
    private static final String SETTINGS = "settings";
    private static final int MATCH = ViewGroup.LayoutParams.MATCH_PARENT;
    private static final int WRAP = ViewGroup.LayoutParams.WRAP_CONTENT;

    private DeviceRecordStore store;
    private LanDiscovery lanDiscovery;
    private List<LanDiscovery.DiscoveredHost> discoveredHosts = new ArrayList<>();
    private String searchQuery = "";
    private String page = CONNECT;
    private boolean showNearby;
    private boolean applicationOnly;
    private android.widget.Switch applicationMode;

    private MobileUi ui;
    private ScrollView scroll;
    private FrameLayout navigation;
    private LinearLayout deviceSection;
    private LinearLayout accountSection;
    private Button idConnectEntry;
    private TextView idConnectReason;
    private TextView devicesHeading;
    private View accountLineSettings;
    private DeviceDirectory directory;
    private SiteWake siteWake;
    private TeamDirectory teamDirectory;
    private final AccountManager.Listener accountListener = (state, error) -> {
        if (accountLineSettings != null) {
            accountLineSettings.setVisibility("loggedIn".equals(state.optString("phase")) ? View.VISIBLE : View.GONE);
        }
        directory.reconcile(state);
        siteWake.reconcile(state);
        teamDirectory.reconcile(state);
        renderLists();
    };
    private LinearLayout bottomBar;
    private final HostCaptureService.SnapshotListener sharingListener =
            snapshot -> runOnUiThread(this::refreshSharingStatus);

    @Override
    protected void attachBaseContext(android.content.Context base) {
        super.attachBaseContext(AppLanguage.wrap(base));
    }

    @Override
    protected void onCreate(Bundle savedInstanceState) {
        super.onCreate(savedInstanceState);
        diagnosticExport.restore(savedInstanceState);
        if (savedInstanceState != null) {
            page = pageFrom(savedInstanceState.getString(EXTRA_PAGE));
            showNearby = savedInstanceState.getBoolean("nearby");
            applicationOnly = savedInstanceState.getBoolean(SessionActivity.EXTRA_APPLICATION_ONLY);
            searchQuery = savedInstanceState.getString("search", "");
        } else {
            page = pageFrom(getIntent().getStringExtra(EXTRA_PAGE));
        }
        store = new DeviceRecordStore(this);
        NetworkTunnelDialogs.restoreEnabledNodesIfNeeded(this);
        lanDiscovery = new LanDiscovery(this, hosts -> {
            discoveredHosts = hosts;
            renderLists();
        });
        buildHomeUi();
    }

    @Override
    protected void onNewIntent(Intent intent) {
        super.onNewIntent(intent);
        setIntent(intent);
        String destination = intent.getStringExtra(EXTRA_PAGE);
        if (destination != null) selectPage(pageFrom(destination));
    }

    @Override
    protected void onSaveInstanceState(Bundle out) {
        super.onSaveInstanceState(out);
        diagnosticExport.saveState(out);
        out.putString(EXTRA_PAGE, page);
        out.putBoolean("nearby", showNearby);
        out.putBoolean(SessionActivity.EXTRA_APPLICATION_ONLY, applicationOnly);
        out.putString("search", searchQuery);
    }

    @Override
    public void onConfigurationChanged(Configuration configuration) {
        super.onConfigurationChanged(configuration);
        buildHomeUi();
    }

    @Override
    protected void onStart() {
        super.onStart();
        if (directory == null) directory = new DeviceDirectory(this, this::renderLists);
        if (siteWake == null) siteWake = new SiteWake(this);
        if (teamDirectory == null) teamDirectory = new TeamDirectory(this);
        lanDiscovery.start();
        AccountManager.get(this).addListener(accountListener);
        renderLists();
        HostCaptureService.addListener(sharingListener);
        AndroidUpdater.maybeAutoCheckWhenIdle(this);
    }

    @Override
    protected void onResume() {
        super.onResume();
        siteWake.resume(AccountManager.get(this).state());
        renderLists();
    }

    @Override
    protected void onPause() {
        siteWake.stop();
        super.onPause();
    }

    @Override
    protected void onStop() {
        HostCaptureService.removeListener(sharingListener);
        AccountManager.get(this).removeListener(accountListener);
        directory.stop();
        teamDirectory.close();
        lanDiscovery.stop();
        discoveredHosts = new ArrayList<>();
        super.onStop();
    }

    @SuppressWarnings("deprecation")
    @Override
    public void onBackPressed() {
        if (!CONNECT.equals(page)) {
            selectPage(CONNECT);
        } else {
            super.onBackPressed();
        }
    }

    private String pageFrom(String key) {
        if (DEVICES.equals(key) || SETTINGS.equals(key)) return key;
        return CONNECT;
    }

    private void buildHomeUi() {
        ui = new MobileUi(this);
        LinearLayout root = ui.vertical();
        root.setBackgroundColor(ui.page);

        scroll = new ScrollView(this);
        scroll.setFillViewport(true);
        scroll.setClipToPadding(false);
        scroll.setVerticalScrollBarEnabled(false);
        root.addView(scroll, new LinearLayout.LayoutParams(MATCH, 0, 1f));

        View separator = new View(this);
        separator.setBackgroundColor(ui.line);
        root.addView(separator, new LinearLayout.LayoutParams(MATCH, dp(1)));
        navigation = new FrameLayout(this);
        root.addView(navigation, new LinearLayout.LayoutParams(MATCH, WRAP));
        ui.applySystemInsets(root, ui.page, ui.surface);
        setContentView(root);
        renderPage();
    }

    private void selectPage(String key) {
        if (key.equals(page)) return;
        InputMethodManager keyboard = getSystemService(InputMethodManager.class);
        if (keyboard != null) keyboard.hideSoftInputFromWindow(scroll.getWindowToken(), 0);
        if (SHARE.equals(key)) {
            startActivity(new Intent(this, HostSharingActivity.class));
        } else {
            page = key;
            renderPage();
        }
    }

    private void setApplicationOnly(boolean enabled) {
        applicationOnly = enabled;
        if (applicationMode != null) applicationMode.setChecked(enabled);
    }

    private void renderPage() {
        scroll.removeAllViews();
        navigation.removeAllViews();
        deviceSection = null;
        accountSection = null;
        idConnectEntry = null;
        idConnectReason = null;
        devicesHeading = null;

        LinearLayout content = ui.vertical();
        content.setPadding(dp(20), 0, dp(20), dp(22));
        content.setFocusableInTouchMode(true);
        int screenWidth = getResources().getConfiguration().screenWidthDp;
        scroll.addView(content, new ScrollView.LayoutParams(screenWidth > 640 ? dp(640) : MATCH,
                WRAP, Gravity.CENTER_HORIZONTAL));

        LinearLayout header = ui.brandHeader();
        applicationMode = null;
        if (CONNECT.equals(page) || DEVICES.equals(page)) {
            applicationMode = ui.applicationOnlySwitch(applicationOnly, this::setApplicationOnly);
            header.addView(applicationMode);
        }
        if (CONNECT.equals(page)) {
            ImageView help = ui.iconButton(Icon.HELP, getString(R.string.connect_help));
            help.setOnClickListener(view -> ui.alert()
                    .setTitle(getString(R.string.how_connect))
                    .setMessage(getString(R.string.connect_instructions))
                    .setPositiveButton(getString(R.string.done), null)
                    .show());
            header.addView(help, new LinearLayout.LayoutParams(dp(48), dp(48)));
            content.addView(header);
            buildConnectPage(content);
        } else if (DEVICES.equals(page)) {
            ImageView add = ui.iconButton(Icon.PLUS, getString(R.string.new_connection));
            add.setOnClickListener(view -> openManualEditor());
            header.addView(add, new LinearLayout.LayoutParams(dp(48), dp(48)));
            content.addView(header);
            buildDevicesPage(content);
        } else {
            content.addView(header);
            buildSettingsPage(content);
        }

        bottomBar = ui.bar(page, this::selectPage);
        navigation.addView(bottomBar, new FrameLayout.LayoutParams(MATCH, WRAP));
        refreshSharingStatus();
        renderLists();
        content.requestFocus();
        scroll.scrollTo(0, 0);
    }

    private void refreshSharingStatus() {
        if (bottomBar != null) ui.showSharingStatus(bottomBar, HostCaptureService.isSharingActive());
    }

    private void buildConnectPage(LinearLayout content) {
        addSpaced(content, pageHeading(getString(R.string.connect_device)), 10);
        addSpaced(content, scanBanner(), 12);

        LinearLayout alternatives = ui.horizontal();
        LinearLayout paste = smallAction(Icon.CLIPBOARD, getString(R.string.paste_invite));
        paste.setOnClickListener(view -> showInvitationDialog(invitation -> showImportedConnection(invitation, "邀请")));
        LinearLayout.LayoutParams first = new LinearLayout.LayoutParams(0, WRAP, 1f);
        first.setMarginEnd(dp(8));
        alternatives.addView(paste, first);

        LinearLayout manual = smallAction(Icon.EDIT, getString(R.string.manual_entry));
        manual.setOnClickListener(view -> openManualEditor());
        alternatives.addView(manual, new LinearLayout.LayoutParams(0, WRAP, 1f));
        addSpaced(content, alternatives, 10);

        idConnectEntry = ui.button(getString(R.string.connect_id), false);
        idConnectEntry.setGravity(Gravity.CENTER_VERTICAL | Gravity.START);
        idConnectEntry.setCompoundDrawablesRelativeWithIntrinsicBounds(
                null, null, ui.icon(Icon.CHEVRON, 16, ui.brand), null);
        idConnectEntry.setOnClickListener(view -> showIDConnect(0, null));
        addSpaced(content, idConnectEntry, 8);
        idConnectReason = ui.text("", 12, ui.muted, false);
        addSpaced(content, idConnectReason, 4);

        LinearLayout title = ui.horizontal();
        title.addView(sectionTitle(getString(R.string.frequent_devices)), new LinearLayout.LayoutParams(0, WRAP, 1f));
        Button seeAll = inlineButton(getString(R.string.all_devices), Icon.CHEVRON);
        seeAll.setOnClickListener(view -> selectPage(DEVICES));
        title.addView(seeAll, new LinearLayout.LayoutParams(WRAP, WRAP));
        addSpaced(content, title, 12);

        deviceSection = ui.vertical();
        content.addView(deviceSection);
    }

    private View scanBanner() {
        FrameLayout banner = new FrameLayout(this);
        banner.setMinimumHeight(dp(116));
        banner.setBackground(new GradientDrawable(GradientDrawable.Orientation.LEFT_RIGHT,
                new int[]{0xFF234B9D, 0xFF3565BD}));
        GradientDrawable blue = (GradientDrawable) banner.getBackground();
        blue.setCornerRadius(dp(20));
        banner.setClipToOutline(true);
        banner.setForeground(new android.graphics.drawable.RippleDrawable(
                ColorStateList.valueOf(0x35FFFFFF), null, ui.background(Color.WHITE, 22, Color.TRANSPARENT)));

        if (getResources().getConfiguration().fontScale <= 1.3f) {
            View illustration = new ScanIllustration();
            illustration.setImportantForAccessibility(View.IMPORTANT_FOR_ACCESSIBILITY_NO);
            FrameLayout.LayoutParams mark = new FrameLayout.LayoutParams(dp(64), dp(64), Gravity.END | Gravity.CENTER_VERTICAL);
            mark.setMarginEnd(dp(16));
            banner.addView(illustration, mark);
        }

        LinearLayout labels = ui.vertical();
        labels.setGravity(Gravity.CENTER_VERTICAL);
        int endReserve = getResources().getConfiguration().fontScale > 1.3f ? 16 : 92;
        labels.setPaddingRelative(dp(16), dp(16), dp(endReserve), dp(16));
        labels.addView(ui.text(getString(R.string.scan_connect), 22, Color.WHITE, true), new LinearLayout.LayoutParams(MATCH, WRAP));
        addSpaced(labels, ui.text(getString(R.string.show_qr), 12, 0xFFF0F5FF, false), 6);
        banner.addView(labels, new FrameLayout.LayoutParams(MATCH, WRAP, Gravity.CENTER_VERTICAL));

        makeButton(banner, getString(R.string.scan_accessible));
        banner.setOnClickListener(view -> startQrScan());
        return banner;
    }

    private void buildDevicesPage(LinearLayout content) {
        devicesHeading = pageHeading(getString(R.string.devices));
        addSpaced(content, devicesHeading, 10);
        accountSection = ui.vertical();
        accountSection.setVisibility(View.GONE);
        content.addView(accountSection);
        LinearLayout search = ui.horizontal();
        search.setMinimumHeight(dp(48));
        search.setBackground(ui.background(ui.surface, 13, ui.line));
        search.setPaddingRelative(dp(12), 0, dp(9), 0);
        search.addView(ui.iconView(Icon.SEARCH, 19, ui.muted), new LinearLayout.LayoutParams(dp(22), dp(24)));
        EditText query = ui.input(getString(R.string.search_devices), searchQuery, InputType.TYPE_CLASS_TEXT);
        query.setBackground(null);
        query.setPaddingRelative(dp(7), dp(9), 0, dp(9));
        query.addTextChangedListener(onTextChanged(() -> {
            searchQuery = query.getText().toString();
            renderLists();
        }));
        search.addView(query, new LinearLayout.LayoutParams(0, WRAP, 1f));
        addSpaced(content, search, 15);

        LinearLayout filter = ui.horizontal();
        filter.setBackground(ui.background(ui.tint, 13, Color.TRANSPARENT));
        filter.setPadding(dp(3), dp(3), dp(3), dp(3));
        Button saved = filterButton(getString(R.string.saved_devices), !showNearby);
        Button nearby = filterButton(getString(R.string.nearby_devices), showNearby);
        filter.addView(saved, new LinearLayout.LayoutParams(0, WRAP, 1f));
        filter.addView(nearby, new LinearLayout.LayoutParams(0, WRAP, 1f));
        saved.setOnClickListener(view -> changeSource(false, saved, nearby));
        nearby.setOnClickListener(view -> changeSource(true, saved, nearby));
        addSpaced(content, filter, 11);

        deviceSection = ui.vertical();
        addSpaced(content, deviceSection, 14);
    }

    private Button filterButton(String title, boolean active) {
        Button result = ui.button(title, false);
        result.setMinHeight(dp(48));
        applyFilterStyle(result, active);
        return result;
    }

    private void applyFilterStyle(Button button, boolean active) {
        button.setSelected(active);
        button.setTextColor(active ? ui.brand : ui.muted);
        button.setBackground(ui.ripple(active ? ui.surface : Color.TRANSPARENT, 10, Color.TRANSPARENT));
    }

    private void changeSource(boolean nearbySelected, Button saved, Button nearby) {
        showNearby = nearbySelected;
        applyFilterStyle(saved, !showNearby);
        applyFilterStyle(nearby, showNearby);
        renderLists();
    }

    private void buildSettingsPage(LinearLayout content) {
        addSpaced(content, pageHeading(getString(R.string.settings)), 10);
        addSpaced(content, sectionTitle(getString(R.string.network_settings)), 16);

        LinearLayout network = group();
        addRow(network, detailRow(Icon.NETWORK, "Tailscale / Headscale", getString(R.string.settings_tailnet_hint),
                ui.muted, Icon.CHEVRON, v -> NetworkTunnelDialogs.showTailnetDialog(this,
                    peer -> showConnectionEditor(null, peer, peer, 5908, "", false, "", "", "direct", "", ""))));
        addRow(network, detailRow(Icon.SERVER, getString(R.string.settings_relay), getString(R.string.settings_relay_hint),
                ui.muted, Icon.CHEVRON, v -> showRelayNodesManagerDialog()));
        addRow(network, detailRow(Icon.NETWORK, getString(R.string.settings_proxy), getString(R.string.settings_proxy_hint),
                ui.muted, Icon.CHEVRON, v -> local.quietdesk.mobile.storage.OutboundProxySettings.show(this)));
        addRow(network, detailRow(Icon.MAPPING, getString(R.string.settings_mapping), getString(R.string.settings_mapping_hint),
                ui.muted, Icon.CHEVRON, v -> NetworkTunnelDialogs.showPortMappingDialog(this, store)));
        addSpaced(content, network, 8);

        LinearLayout lines = group();
        addRow(lines, detailRow(Icon.NETWORK, getString(R.string.settings_account_routes), null, ui.muted, Icon.CHEVRON,
                v -> AccountLinesDialog.show(this)));
        accountLineSettings = lines;
        lines.setVisibility(AccountManager.get(this).signedIn() ? View.VISIBLE : View.GONE);
        addSpaced(content, lines, 8);

        addSpaced(content, sectionTitle(getString(R.string.application)), 18);
        LinearLayout app = group();
        addRow(app, detailRow(Icon.SETTINGS, getString(R.string.language), null, ui.muted, Icon.CHEVRON,
                v -> showLanguageOptions()));
        addRow(app, detailRow(Icon.MONITOR, getString(R.string.settings_account), null, ui.muted, Icon.CHEVRON,
                v -> startActivity(new Intent(this, AccountActivity.class))));
        addRow(app, detailRow(Icon.UPDATE, getString(R.string.settings_update), null,
                ui.muted, Icon.CHEVRON, v -> AndroidUpdater.showUpdateDialog(this)));
        addRow(app, detailRow(Icon.HELP, getString(R.string.settings_diagnostics), null, ui.muted, Icon.CHEVRON,
                v -> diagnosticExport.preview(this)));
        addSpaced(content, app, 8);
    }

    @SuppressWarnings("deprecation")
    private void showLanguageOptions() {
        String[] tags = {"", "zh-CN", "en"};
        String selected = AppLanguage.choice(this);
        int checked = java.util.Arrays.asList(tags).indexOf(selected);
        ui.alert().setTitle(R.string.language)
                .setSingleChoiceItems(new String[]{getString(R.string.system_language), "简体中文", "English"},
                        checked, (dialog, position) -> {
                            dialog.dismiss();
                            if (!tags[position].equals(selected)) {
                                AppLanguage.set(this, tags[position]);
                                if (android.os.Build.VERSION.SDK_INT < 33) recreate();
                            }
                        }).setNegativeButton(R.string.cancel, null).show();
    }

    private void startQrScan() {
        startActivityForResult(new Intent(this, QrScannerActivity.class), REQ_QR_SCAN);
    }

    @Override
    protected void onActivityResult(int requestCode, int resultCode, Intent data) {
        super.onActivityResult(requestCode, resultCode, data);
        if (diagnosticExport.result(this, requestCode, resultCode, data) || requestCode != REQ_QR_SCAN) return;
        if (resultCode == QrScannerActivity.RESULT_MANUAL_ENTRY) {
            openManualEditor();
        } else if (resultCode == RESULT_OK && data != null) {
            String accountLink = data.getStringExtra(QrScannerActivity.EXTRA_ACCOUNT_LINK);
            if (accountLink != null) {
                startActivity(new Intent(this, AccountActivity.class).putExtra(AccountActivity.EXTRA_LOGIN_LINK, accountLink));
                return;
            }
            showImportedConnection(new Invitation(
                    data.getStringExtra(QrScannerActivity.EXTRA_ADDRESS),
                    data.getIntExtra(QrScannerActivity.EXTRA_PORT, 5908),
                    data.getStringExtra(QrScannerActivity.EXTRA_CODE)), "二维码");
        }
    }

    private void renderLists() {
        if (idConnectEntry != null) {
            String reason = idConnectUnavailable();
            idConnectEntry.setEnabled(reason.isEmpty());
            idConnectEntry.setAlpha(reason.isEmpty() ? 1f : .55f);
            idConnectReason.setText(reason);
            idConnectReason.setVisibility(reason.isEmpty() ? View.GONE : View.VISIBLE);
        }
        if (deviceSection == null) return;
        deviceSection.removeAllViews();
        LinearLayout rows = group();
        String query = searchQuery.trim().toLowerCase(Locale.ROOT);
        Set<String> mergedAccountDevices = renderAccountDevices(query);

        Set<String> discoveredRecordIds = new HashSet<>();
        if (CONNECT.equals(page) || !showNearby) {
            for (LanDiscovery.DiscoveredHost host : discoveredHosts) {
                DeviceRecord match = store.matchDiscovered(host);
                if (match != null) discoveredRecordIds.add(match.id);
            }
        }
        if (CONNECT.equals(page)) {
            List<DeviceRecord> records = store.list();
            for (DeviceRecord record : records.subList(0, Math.min(records.size(), 2))) {
                addRow(rows, savedRow(record, false, discoveredRecordIds.contains(record.id)));
            }
            showRows(rows, Icon.MONITOR, getString(R.string.home_devices_empty), getString(R.string.home_devices_empty_hint));
        } else if (showNearby) {
            for (LanDiscovery.DiscoveredHost host : discoveredHosts) {
                if (!matches(query, host.serviceName, host.host)) continue;
                addRow(rows, discoveredRow(host, store.matchDiscovered(host)));
            }
            showRows(rows, Icon.NETWORK, query.isEmpty() ? "暂未发现局域网设备" : "未找到设备",
                    query.isEmpty() ? "请确认手机和远端设备处于同一局域网。" : "试试其他设备名称或地址。");
        } else {
            for (DeviceRecord record : store.list()) {
                if (mergedAccountDevices.contains(record.id)) continue;
                if (matches(query, record.displayTitle(), record.address)
                        || matches(query, record.displayTitle(), record.relayEndpoint)) {
                    addRow(rows, savedRow(record, true, discoveredRecordIds.contains(record.id)));
                }
            }
            showRows(rows, Icon.MONITOR, query.isEmpty() ? "暂无保存设备" : "未找到设备",
                    query.isEmpty() ? "从连接页扫码、粘贴邀请或手动添加。" : "试试其他设备名称或地址。");
        }
    }

    private Set<String> renderAccountDevices(String query) {
        Set<String> merged = new HashSet<>();
        if (accountSection == null) return merged;
        accountSection.removeAllViews();
        JSONObject state = AccountManager.get(this).state();
        boolean active = "loggedIn".equals(state.optString("phase"));
        accountSection.setVisibility(active ? View.VISIBLE : View.GONE);
        if (devicesHeading != null) devicesHeading.setText(active ? getString(R.string.devices) : "我的设备");
        if (!active || directory == null) return merged;
        addSpaced(accountSection, sectionTitle("我的设备 · 个人空间"), 14);
        Button teams = ui.button("团队设备", false);
        teams.setOnClickListener(view -> teamDirectory.show());
        addSpaced(accountSection, teams, 6);
        LinearLayout onlineRows = group(), offlineRows = group();
        int online = 0, offline = 0;
        JSONArray devices = state.optJSONArray("devices");
        if (directory.available()) {
            Button groups = ui.button("地址簿与分组", false);
            groups.setOnClickListener(view -> directory.openGroups(ui, devices));
            addSpaced(accountSection, groups, 6);
        }
        if (!directory.issue().isEmpty()) addSpaced(accountSection, ui.text(directory.issue(), 13, ui.muted, false), 6);
        List<DeviceRecord> saved = store.list();
        List<JSONObject> peers = new ArrayList<>();
        if (devices != null) for (int i = 0; i < devices.length(); i++) {
            JSONObject peer = devices.optJSONObject(i);
            if (peer != null) peers.add(peer);
        }
        peers.sort((a, b) -> Boolean.compare(directory.pinned(b.optString("uuid")), directory.pinned(a.optString("uuid"))));
        for (JSONObject device : peers) {
            if (device == null || device.optBoolean("self")) continue;
            String name = device.optString("name");
            String uuid = device.optString("uuid").toLowerCase(Locale.ROOT);
            String nativeDeviceID = device.optString("nativeDeviceID");
            int nid = device.optInt("nid");
            String formatted = AccountActivity.formatDeviceId(nid);
            if (formatted.isEmpty() || uuid.isEmpty()) continue;
            DeviceRecord retained = null;
            for (DeviceRecord record : saved) {
                if (uuid.equalsIgnoreCase(record.remoteDeviceId)
                        || (!nativeDeviceID.isEmpty() && nativeDeviceID.equalsIgnoreCase(record.remoteDeviceId))) {
                    retained = record;
                    break;
                }
            }
            if (!device.optString("representedBy").isEmpty()) {
                if (retained != null) merged.add(retained.id);
                continue;
            }
            String title = directory.title(uuid, retained == null ? name : retained.displayTitle());
            String labels = directory.details("personal", uuid);
            JSONObject machine = device.optJSONObject("managedMachine");
            String managed = machine == null ? "" : directory.details("machine", machine.optString("id"));
            if (!matches(query, name, formatted) && !matches(query, title, labels) && !matches(query, managed, "")) continue;
            if (retained != null) merged.add(retained.id);
            final DeviceRecord savedRecord = retained;
            String status = AccountActivity.deviceStatus(device);
            DeviceRoute route = DeviceRoute.of(state, device);
            boolean connectable = DeviceRoute.available(device);
            String recordId = savedRecord != null && AccountAddress.deviceId(savedRecord.address) == nid ? savedRecord.id : null;
            String platform = DeviceDetailsActivity.platform(device);
            String subtitle = (name.equals(title) ? "" : name + " · ") + formatted + " · "
                    + (platform.isEmpty() ? "" : platform + " · ") + status
                    + (labels.isEmpty() ? "" : " · " + labels) + (managed.isEmpty() ? "" : " · 受管机器 " + managed);
            View row = detailRow(Icon.MONITOR, title, subtitle,
                    connectable ? ui.success : ui.muted, Icon.CHEVRON, v -> {
                        JSONObject live = route.resolve(AccountManager.get(this).state());
                        if (DeviceRoute.available(live)) {
                            SessionActivity.launchDevice(this, route, title, recordId, false, applicationOnly);
                        } else {
                            DeviceDetailsActivity.open(this, route, recordId, applicationOnly);
                        }
                    });
            if (savedRecord != null) {
                row.setOnLongClickListener(v -> { showDeviceActions(savedRecord); return true; });
            }
            LinearLayout item = ui.horizontal();
            item.setGravity(Gravity.CENTER_VERTICAL);
            item.addView(row, new LinearLayout.LayoutParams(0, WRAP, 1));
            Button files = ui.button("文件", false);
            files.setEnabled(connectable);
            files.setContentDescription("管理「" + title + "」的文件");
            files.setOnClickListener(view -> {
                if (DeviceRoute.available(route.resolve(AccountManager.get(this).state()))) {
                    AccountFilesActivity.open(this, route, title);
                } else {
                    Toast.makeText(this, "设备状态已变化，请刷新后重试。", Toast.LENGTH_SHORT).show();
                }
            });
            if (connectable) item.addView(files, new LinearLayout.LayoutParams(WRAP, WRAP));
            ImageView details = ui.iconButton(Icon.MORE, title + "的设备详情");
            details.setOnClickListener(view -> DeviceDetailsActivity.open(this, route, recordId, applicationOnly));
            if (directory.available() || siteWake.available(device)) {
                details.setOnLongClickListener(view -> {
                    JSONObject live = route.resolve(AccountManager.get(this).state());
                    if (live == null) return true;
                    if (directory.available()) {
                        directory.openDevice(ui, live, siteWake.available(live) ? () -> siteWake.open(ui, live) : null);
                    } else if (siteWake.available(live)) siteWake.open(ui, live);
                    return true;
                });
            }
            item.addView(details, new LinearLayout.LayoutParams(dp(48), dp(48)));
            if (device.optBoolean("online")) {
                addRow(onlineRows, item);
                online++;
            } else {
                addRow(offlineRows, item);
                offline++;
            }
        }
        if (online > 0) {
            addSpaced(accountSection, sectionTitle("在线（" + online + "）"), 12);
            addSpaced(accountSection, onlineRows, 6);
        }
        if (offline > 0) {
            addSpaced(accountSection, sectionTitle("离线（" + offline + "）"), 12);
            addSpaced(accountSection, offlineRows, 6);
        }
        if (online + offline == 0) addSpaced(accountSection, ui.text(query.isEmpty() ? "还没有其他账号设备" : "未找到匹配的账号设备",
                14, ui.muted, false), 10);
        return merged;
    }

    private static boolean matches(String query, String name, String address) {
        return name.toLowerCase(Locale.ROOT).contains(query) || address.toLowerCase(Locale.ROOT).contains(query);
    }

    private void showRows(LinearLayout rows, Icon icon, String title, String detail) {
        if (rows.getChildCount() > 0) {
            deviceSection.addView(rows);
            return;
        }
        LinearLayout empty = ui.vertical();
        GradientDrawable boundary = ui.background(ui.page, 17, Color.TRANSPARENT);
        boundary.setStroke(dp(1), ui.line, dp(4), dp(3));
        empty.setBackground(boundary);
        empty.setPadding(dp(16), dp(17), dp(16), dp(17));
        empty.addView(ui.iconView(icon, 22, ui.brand), new LinearLayout.LayoutParams(dp(24), dp(24)));
        addSpaced(empty, ui.text(title, 15, ui.text, true), 8);
        addSpaced(empty, ui.text(detail, 13, ui.muted, false), 5);
        deviceSection.addView(empty);
    }

    private View discoveredRow(LanDiscovery.DiscoveredHost host, DeviceRecord matched) {
        String subtitle = (matched == null ? "局域网已发现 · 待配对" : "局域网已发现")
                + " · " + host.endpointLabel();
        return detailRow(Icon.MONITOR, host.serviceName, subtitle, ui.success, Icon.CHEVRON, view -> {
            if (matched != null) {
                store.updateEndpoint(matched.id, host.host, host.port);
                launchSession(matched);
            } else {
                showConnectionEditor(null, host.serviceName, host.host, host.port, "", false, "",
                        host.deviceId, "direct", "", host.deviceId);
            }
        });
    }

    private View savedRow(DeviceRecord record, boolean showMenu, boolean found) {
        String summary = found ? "局域网已发现" : "已保存";
        if (!found && "relay".equals(record.relayStrategy)) summary += " · 仅中继";
        if (showMenu) summary = (found ? "局域网已发现 · " : "") + record.endpointLabel();
        if (record.tcpOnly) summary += " · 仅 TCP";

        LinearLayout row = ui.horizontal();
        View primary = detailRow(Icon.MONITOR, record.displayTitle(), summary, found ? ui.success : ui.muted,
                showMenu ? null : Icon.EXTERNAL, view -> launchSession(record));
        row.addView(primary, new LinearLayout.LayoutParams(0, WRAP, 1f));
        if (showMenu) {
            ImageView more = ui.iconButton(Icon.MORE, record.displayTitle() + "的更多操作");
            more.setOnClickListener(view -> showDeviceActions(record));
            row.addView(more, new LinearLayout.LayoutParams(dp(48), dp(48)));
        }
        return row;
    }

    private void showDeviceActions(DeviceRecord record) {
        List<String> labels = new ArrayList<>();
        List<Runnable> actions = new ArrayList<>();
        labels.add(getString(R.string.edit_connection));
        actions.add(() -> {
            String code = store.secrets.loadPairingCode(record.id);
            showConnectionEditor(record.id, record.name, record.address, record.port, code, record.tcpOnly,
                    record.wolMac, record.remoteDeviceId, record.relayStrategy, record.relayEndpoint,
                    record.relayDeviceId.isEmpty() ? record.remoteDeviceId : record.relayDeviceId);
        });
        if (!record.wolMac.isEmpty()) {
            labels.add("网络唤醒");
            actions.add(() -> triggerWakeOnLan(record));
        }
        labels.add("删除设备");
        actions.add(() -> confirmDelete(record));
        ui.alert().setTitle(record.displayTitle()).setItems(labels.toArray(new String[0]),
                (dialog, which) -> actions.get(which).run()).setNegativeButton("关闭", null).show();
    }

    private LinearLayout detailRow(Icon icon, String title, String subtitle, int subtitleColor,
                                   Icon tail, View.OnClickListener action) {
        LinearLayout row = ui.horizontal();
        row.setMinimumHeight(dp(66));
        row.setPaddingRelative(dp(12), dp(10), dp(12), dp(10));
        row.setBackground(ui.ripple(Color.TRANSPARENT, 0, Color.TRANSPARENT));
        if (icon != null) {
            ImageView mark = ui.iconView(icon, 20, ui.brand);
            mark.setBackground(ui.background(ui.tint, 10, Color.TRANSPARENT));
            LinearLayout.LayoutParams box = new LinearLayout.LayoutParams(dp(38), dp(38));
            box.setMarginEnd(dp(11));
            row.addView(mark, box);
        }
        LinearLayout copy = ui.vertical();
        copy.addView(ui.text(title, 15, ui.text, true), new LinearLayout.LayoutParams(MATCH, WRAP));
        if (subtitle != null) addSpaced(copy, ui.text(subtitle, 12, subtitleColor, false), 4);
        row.addView(copy, new LinearLayout.LayoutParams(0, WRAP, 1f));
        if (tail != null) {
            LinearLayout.LayoutParams tailParams = new LinearLayout.LayoutParams(dp(18), dp(18));
            tailParams.setMarginStart(dp(5));
            row.addView(ui.iconView(tail, 17, ui.muted), tailParams);
        }
        makeButton(row, subtitle == null ? title : title + "，" + subtitle);
        row.setOnClickListener(action);
        return row;
    }

    private LinearLayout smallAction(Icon icon, String title) {
        LinearLayout action = ui.horizontal();
        action.setGravity(Gravity.CENTER);
        action.setMinimumHeight(dp(50));
        action.setPadding(dp(7), dp(8), dp(7), dp(8));
        action.setBackground(ui.ripple(ui.surface, 14, ui.line));
        LinearLayout.LayoutParams mark = new LinearLayout.LayoutParams(dp(18), dp(18));
        mark.setMarginEnd(dp(6));
        action.addView(ui.iconView(icon, 18, ui.brand), mark);
        TextView label = ui.text(title, 14, ui.text, true);
        action.addView(label, new LinearLayout.LayoutParams(WRAP, WRAP));
        makeButton(action, title);
        return action;
    }

    private void makeButton(View view, String label) {
        view.setFocusable(true);
        view.setContentDescription(label);
        view.setAccessibilityDelegate(new View.AccessibilityDelegate() {
            @Override
            public void onInitializeAccessibilityNodeInfo(View host, AccessibilityNodeInfo info) {
                super.onInitializeAccessibilityNodeInfo(host, info);
                info.setClassName(Button.class.getName());
            }
        });
    }

    private TextView pageHeading(String value) {
        TextView title = ui.text(value, 32, ui.text, true);
        title.setAccessibilityHeading(true);
        return title;
    }

    private TextView sectionTitle(String value) {
        TextView title = ui.text(value, 17, ui.text, true);
        title.setPaddingRelative(dp(4), 0, 0, 0);
        title.setAccessibilityHeading(true);
        return title;
    }

    private Button inlineButton(String label, Icon icon) {
        Button result = ui.button(label, false);
        result.setTextColor(ui.brand);
        result.setTextSize(13);
        result.setBackground(ui.ripple(Color.TRANSPARENT, 10, Color.TRANSPARENT));
        if (icon != null) {
            result.setCompoundDrawablesRelativeWithIntrinsicBounds(null, null, ui.icon(icon, 14, ui.brand), null);
            result.setCompoundDrawablePadding(dp(4));
        }
        return result;
    }

    private LinearLayout group() {
        LinearLayout result = ui.vertical();
        result.setBackground(ui.background(ui.surface, 17, ui.line));
        result.setClipToOutline(true);
        return result;
    }

    private void addRow(LinearLayout group, View row) {
        if (group.getChildCount() != 0) {
            View divider = new View(this);
            divider.setBackgroundColor(ui.line);
            group.addView(divider, new LinearLayout.LayoutParams(MATCH, dp(1)));
        }
        group.addView(row, new LinearLayout.LayoutParams(MATCH, WRAP));
    }

    private void addSpaced(LinearLayout parent, View view, int margin) {
        LinearLayout.LayoutParams params = new LinearLayout.LayoutParams(MATCH, WRAP);
        params.topMargin = dp(margin);
        parent.addView(view, params);
    }

    private static TextWatcher onTextChanged(Runnable listener) {
        return new TextWatcher() {
            @Override public void beforeTextChanged(CharSequence s, int start, int count, int after) {}
            @Override public void onTextChanged(CharSequence s, int start, int before, int count) {}
            @Override public void afterTextChanged(Editable text) { listener.run(); }
        };
    }

    private final class ScanIllustration extends View {
        private final Paint paint = new Paint(Paint.ANTI_ALIAS_FLAG);
        private final Drawable mark = ui.icon(Icon.SCAN, 42, 0xFFF0F5FF);

        ScanIllustration() {
            super(MainActivity.this);
        }

        @Override
        protected void onDraw(Canvas canvas) {
            super.onDraw(canvas);
            canvas.save();
            canvas.translate(getWidth() * .5f, getHeight() * .5f);
            canvas.scale(getResources().getDisplayMetrics().density, getResources().getDisplayMetrics().density);
            paint.setStyle(Paint.Style.FILL);
            paint.setColor(0x30F0F5FF);
            canvas.drawRoundRect(-31, -31, 31, 31, 19, 19, paint);
            paint.setStyle(Paint.Style.STROKE);
            paint.setColor(0x77FFFFFF);
            canvas.drawRoundRect(-31, -31, 31, 31, 19, 19, paint);
            mark.setBounds(-17, -17, 17, 17);
            mark.draw(canvas);
            canvas.restore();
        }
    }

    private void launchSession(DeviceRecord rec) {
        if (AccountAddress.hasPrefix(rec.address)) {
            try {
                int nid = AccountAddress.deviceId(rec.address);
                if (accountDevice(nid) != null) {
                    requireConnectableAccountDevice(nid);
                    launchAccountSession(nid, rec.displayTitle(), rec.id);
                } else {
                    launchSavedID(rec, nid);
                }
            } catch (IllegalArgumentException error) {
                Toast.makeText(this, error.getMessage(), Toast.LENGTH_LONG).show();
            }
            return;
        }
        if (!rec.requestApproval && store.secrets.loadPairingCode(rec.id) == null) {
            Toast.makeText(this, "未找到安全配对码，请编辑设备重新填入，或扫码导入", Toast.LENGTH_LONG).show();
            return;
        }
        Intent intent = new Intent(this, SessionActivity.class);
        intent.putExtra(SessionActivity.EXTRA_RECORD_ID, rec.id);
        intent.putExtra(SessionActivity.EXTRA_APPLICATION_ONLY, applicationOnly);
        startActivity(intent);
        overridePendingTransition(R.anim.qd_sheet_in, R.anim.qd_route_hold);
    }

    private void launchAccountSession(int nid, String name, String recordId) {
        SessionActivity.launchAccount(this, nid, name, recordId, null, applicationOnly);
    }

    private JSONObject accountDevice(int nid) {
        JSONObject state = AccountManager.get(this).state();
        JSONArray devices = state.optJSONArray("devices");
        if (devices != null) for (int index = 0; index < devices.length(); index++) {
            JSONObject peer = devices.optJSONObject(index);
            if (peer != null && !peer.optBoolean("self") && peer.optInt("nid") == nid) return peer;
        }
        return null;
    }

    private JSONObject requireConnectableAccountDevice(int nid) {
        if (!AccountManager.get(this).signedIn()) throw new IllegalArgumentException("请先登录 QuietDesk 账号");
        JSONObject peer = accountDevice(nid);
        if (peer == null) throw new IllegalArgumentException("请通过设备 ID 连接入口输入验证码");
        String status = peer.optString("status");
        if ("connectable".equals(status)) return peer;
        throw new IllegalArgumentException("needsUpgrade".equals(status)
                ? "对端需升级，可改用配对码连接。" : AccountActivity.deviceStatus(peer));
    }

    private String idConnectUnavailable() {
        AccountManager account = AccountManager.get(this);
        if (!account.signedIn()) return "请先登录 QuietDesk 账号";
        JSONObject server = account.state().optJSONObject("server");
        JSONObject features = server == null ? null : server.optJSONObject("features");
        return features != null && features.optBoolean("idConnect") ? "" : "账号服务暂未提供设备 ID 连接";
    }

    private void launchSavedID(DeviceRecord record, int nid) {
        String unavailable = idConnectUnavailable();
        if (!unavailable.isEmpty()) throw new IllegalArgumentException(unavailable);
        JSONObject owner = AccountManager.get(this).state().optJSONObject("account");
        if (owner != null && store.secrets.loadIDApproval(record.id, nid, owner.optString("id")) != null) {
            launchAccountSession(nid, record.displayTitle(), record.id);
        } else {
            showIDConnect(nid, record);
        }
    }

    private void showIDConnect(int initialNid, DeviceRecord record) {
        LinearLayout content = ui.vertical();
        content.setPadding(dp(24), dp(12), dp(24), dp(8));
        EditText nid = ui.input("9 位设备 ID", initialNid == 0 ? "" : String.valueOf(initialNid), InputType.TYPE_CLASS_PHONE);
        EditText secret = ui.input("验证码或固定密码", "", InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_VARIATION_PASSWORD);
        secret.setSaveEnabled(false);
        if (android.os.Build.VERSION.SDK_INT >= 26) secret.setImportantForAutofill(View.IMPORTANT_FOR_AUTOFILL_NO);
        content.addView(field("设备 ID", nid));
        addSpaced(content, field("验证码", secret), 8);
        addSpaced(content, ui.applicationOnlySwitch(applicationOnly, this::setApplicationOnly), 8);
        CheckBox save = new CheckBox(this);
        save.setText("保存为设备记录");
        save.setChecked(record != null);
        addSpaced(content, save, 8);
        AlertDialog dialog = new AlertDialog.Builder(this).setTitle(getString(R.string.connect_id)).setView(content)
                .setNegativeButton(getString(R.string.cancel), null).setPositiveButton(getString(R.string.connect), null).create();
        dialog.setOnDismissListener(ignored -> secret.getText().clear());
        dialog.setOnShowListener(ignored -> dialog.getButton(AlertDialog.BUTTON_POSITIVE).setOnClickListener(view -> {
            String unavailable = idConnectUnavailable();
            if (!unavailable.isEmpty()) {
                nid.setError(unavailable);
                return;
            }
            int parsed = AccountAddress.deviceId("qd:" + nid.getText().toString().trim());
            if (parsed == 0) {
                nid.setError("请输入 9 位设备 ID");
                return;
            }
            String input = secret.getText().toString();
            if (input.trim().isEmpty() && accountDevice(parsed) == null) {
                secret.setError("请输入对方提供的验证码");
                return;
            }
            try {
                String name = record == null ? "qd:" + parsed : record.displayTitle();
                String recordId = null;
                if (save.isChecked()) recordId = store.saveAccount(record == null ? null : record.id, parsed, name, record != null && record.tcpOnly).id;
                dialog.dismiss();
                SessionActivity.launchAccount(this, parsed, name, recordId, input.isEmpty() ? null : input, applicationOnly);
                renderLists();
            } catch (Exception error) {
                nid.setError("无法保存设备记录");
            }
        }));
        dialog.show();
    }

    private void triggerWakeOnLan(DeviceRecord rec) {
        new Thread(() -> {
            try {
                List<String> sent = WakeOnLan.send(rec.wolMac, 9);
                runOnUiThread(() -> Toast.makeText(
                        this,
                        "已向 " + String.join("、", sent) + " 发送唤醒魔术包",
                        Toast.LENGTH_LONG).show());
            } catch (Exception e) {
                runOnUiThread(() -> Toast.makeText(
                        this,
                        "唤醒发送失败：" + e.getMessage(),
                        Toast.LENGTH_LONG).show());
            }
        }, "quietdesk-wol").start();
    }

    private void confirmDelete(DeviceRecord rec) {
        ui.alert()
                .setTitle("删除设备")
                .setMessage("确认移除「" + rec.displayTitle() + "」及其安全存储中的配对码？")
                .setPositiveButton("删除", (d, w) -> {
                    store.remove(rec.id);
                    renderLists();
                })
                .setNegativeButton(getString(R.string.cancel), null)
                .show();
    }

    private void openManualEditor() {
        showConnectionEditor(null, "", "", 5908, "", false, "", "", "direct", "", "");
    }

    private void showImportedConnection(Invitation invitation, String source) {
        showConnectionEditor(null, invitation.address, invitation.address, invitation.port, invitation.code,
                false, "", "", "direct", "", "", source);
    }

    private void showInvitationDialog(Consumer<Invitation> onImport) {
        LinearLayout form = ui.vertical();
        form.setPadding(dp(20), dp(8), dp(20), dp(12));
        EditText input = ui.input("quietdesk://…", "", InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_VARIATION_URI
                | InputType.TYPE_TEXT_FLAG_NO_SUGGESTIONS);
        input.setSaveEnabled(false);
        input.setImportantForAutofill(View.IMPORTANT_FOR_AUTOFILL_NO);
        addSpaced(form, field(getString(R.string.invite_contents), input), 6);

        Button paste = inlineButton(getString(R.string.paste_clipboard), Icon.CLIPBOARD);
        paste.setOnClickListener(view -> {
            android.content.ClipboardManager clipboard = getSystemService(android.content.ClipboardManager.class);
            android.content.ClipData clip = clipboard == null ? null : clipboard.getPrimaryClip();
            CharSequence text = clip == null || clip.getItemCount() == 0 ? null : clip.getItemAt(0).getText();
            if (text == null || text.length() == 0) {
                input.setError(getString(R.string.clipboard_empty));
            } else {
                input.setText(text);
                input.setSelection(input.length());
            }
        });
        addSpaced(form, paste, 3);

        AlertDialog dialog = ui.alert()
                .setTitle(getString(R.string.paste_connection_invite))
                .setView(form)
                .setPositiveButton(getString(R.string.import_action), null)
                .setNegativeButton(getString(R.string.cancel), null)
                .create();
        dialog.setOnShowListener(ignored -> dialog.getButton(AlertDialog.BUTTON_POSITIVE).setOnClickListener(view -> {
            Invitation invitation;
            try {
                JSONObject parsed = new JSONObject(NativeBridge.parseInvitation(input.getText().toString()));
                if (!parsed.optBoolean("ok")) {
                    input.setError(getString(R.string.invite_invalid));
                    return;
                }
                invitation = new Invitation(parsed.getString("address"), parsed.getInt("port"), parsed.getString("code"));
            } catch (Exception error) {
                input.setError(getString(R.string.invite_unreadable));
                return;
            }
            dialog.dismiss();
            onImport.accept(invitation);
        }));
        dialog.show();
    }

    private void showConnectionEditor(
            String editingId,
            String initialName,
            String initialAddress,
            int initialPort,
            String initialCode,
            boolean initialTcpOnly,
            String initialWolMac,
            String remoteDeviceId,
            String initialRelayStrategy,
            String initialRelayEndpoint,
            String initialRelayDeviceId) {
        showConnectionEditor(editingId, initialName, initialAddress, initialPort, initialCode, initialTcpOnly,
                initialWolMac, remoteDeviceId, initialRelayStrategy, initialRelayEndpoint, initialRelayDeviceId, null);
    }

    private void showConnectionEditor(
            String editingId,
            String initialName,
            String initialAddress,
            int initialPort,
            String initialCode,
            boolean initialTcpOnly,
            String initialWolMac,
            String remoteDeviceId,
            String initialRelayStrategy,
            String initialRelayEndpoint,
            String initialRelayDeviceId,
            String importedFrom) {
        int theme = ui.dark ? android.R.style.Theme_DeviceDefault_NoActionBar : android.R.style.Theme_DeviceDefault_Light_NoActionBar;
        Dialog dialog = new Dialog(this, theme);
        dialog.requestWindowFeature(Window.FEATURE_NO_TITLE);

        LinearLayout root = ui.vertical();
        root.setBackgroundColor(ui.page);
        root.setFocusableInTouchMode(true);
        LinearLayout toolbar = ui.horizontal();
        toolbar.setPadding(dp(12), 0, dp(12), 0);
        toolbar.setMinimumHeight(dp(54));
        ImageView back = ui.iconButton(Icon.BACK, getString(R.string.return_action));
        back.setOnClickListener(view -> dialog.dismiss());
        toolbar.addView(back, new LinearLayout.LayoutParams(dp(48), dp(48)));
        toolbar.addView(new View(this), new LinearLayout.LayoutParams(0, 0, 1f));
        toolbar.addView(ui.applicationOnlySwitch(applicationOnly, this::setApplicationOnly));
        ImageView importInvite = ui.iconButton(Icon.CLIPBOARD, getString(R.string.import_invite));
        toolbar.addView(importInvite, new LinearLayout.LayoutParams(dp(48), dp(48)));
        root.addView(toolbar, new LinearLayout.LayoutParams(MATCH, WRAP));

        ScrollView formScroll = new ScrollView(this);
        formScroll.setVerticalScrollBarEnabled(false);
        formScroll.setFillViewport(true);
        LinearLayout form = ui.vertical();
        form.setPadding(dp(20), dp(9), dp(20), dp(20));
        int screenWidth = getResources().getConfiguration().screenWidthDp;
        formScroll.addView(form, new ScrollView.LayoutParams(screenWidth > 580 ? dp(580) : MATCH,
                WRAP, Gravity.CENTER_HORIZONTAL));
        root.addView(formScroll, new LinearLayout.LayoutParams(MATCH, 0, 1f));

        String title = importedFrom != null ? getString(R.string.confirm_connection) : editingId == null ? getString(R.string.new_connection) : getString(R.string.edit_connection);
        form.addView(pageHeading(title), new LinearLayout.LayoutParams(MATCH, WRAP));
        if (importedFrom != null) {
            LinearLayout imported = ui.horizontal();
            LinearLayout.LayoutParams mark = new LinearLayout.LayoutParams(dp(17), dp(17));
            mark.setMarginEnd(dp(7));
            imported.addView(ui.iconView(Icon.CHECK, 17, ui.success), mark);
            imported.addView(ui.text("已填入" + importedFrom + "中的连接信息", 13, ui.success, false));
            addSpaced(form, imported, 14);
        }

        EditText name = ui.input(getString(R.string.device_name_example), orEmpty(initialName),
                InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_FLAG_CAP_SENTENCES);
        addSpaced(form, field(getString(R.string.device_name_optional), name), 19);

        EditText address = ui.input(getString(R.string.address_hint), orEmpty(initialAddress),
                InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_VARIATION_URI);
        EditText port = ui.input("5908", String.valueOf(initialPort > 0 ? initialPort : 5908), InputType.TYPE_CLASS_NUMBER);

        boolean stackAddress = getResources().getConfiguration().fontScale > 1.3f;
        LinearLayout target = stackAddress ? ui.vertical() : ui.horizontal();
        target.setGravity(Gravity.TOP);
        View addressField = field(getString(R.string.host_address), address);
        View portField = field(getString(R.string.port), port);
        if (stackAddress) {
            target.addView(addressField, new LinearLayout.LayoutParams(MATCH, WRAP));
            addSpaced(target, portField, 8);
        } else {
            LinearLayout.LayoutParams addressWidth = new LinearLayout.LayoutParams(0, WRAP, 1f);
            addressWidth.setMarginEnd(dp(8));
            target.addView(addressField, addressWidth);
            target.addView(portField, new LinearLayout.LayoutParams(dp(84), WRAP));
        }
        addSpaced(form, target, 12);

        EditText code = ui.input(getString(R.string.code_hint), orEmpty(initialCode),
                InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_VARIATION_PASSWORD);
        code.setSaveEnabled(false);
        code.setImportantForAutofill(View.IMPORTANT_FOR_AUTOFILL_NO);
        code.setPaddingRelative(dp(12), dp(9), dp(50), dp(9));

        FrameLayout codeRow = new FrameLayout(this);
        codeRow.addView(code, new FrameLayout.LayoutParams(MATCH, WRAP));
        ImageView reveal = ui.iconButton(Icon.EYE, getString(R.string.show_pairing_code));
        reveal.setOnClickListener(view -> {
            boolean hidden = code.getTransformationMethod() instanceof PasswordTransformationMethod;
            int selection = code.getSelectionEnd();
            code.setTransformationMethod(hidden ? null : PasswordTransformationMethod.getInstance());
            if (selection >= 0) code.setSelection(selection);
            reveal.setContentDescription(hidden ? getString(R.string.hide_pairing_code) : getString(R.string.show_pairing_code));
            reveal.setImageDrawable(ui.icon(hidden ? Icon.EYE_OFF : Icon.EYE, 20, ui.brand));
        });
        codeRow.addView(reveal, new FrameLayout.LayoutParams(dp(48), dp(48), Gravity.END | Gravity.CENTER_VERTICAL));
        View codeField = field(getString(R.string.pairing_code_optional), code, codeRow);
        View codeHint = ui.text(getString(R.string.approval_hint), 12, ui.muted, false);
        View accountHint = ui.text(getString(R.string.account_route_hint), 12, ui.muted, false);
        addSpaced(form, codeField, 12);
        addSpaced(form, codeHint, 4);
        addSpaced(form, accountHint, 4);
        CheckBox resetApproval = new CheckBox(this);
        if (editingId != null && store.secrets.loadApprovedConnection(editingId) != null) {
            resetApproval.setText(getString(R.string.renew_approval));
            resetApproval.setTextColor(ui.text);
            addSpaced(form, resetApproval, 5);
        }

        importInvite.setOnClickListener(view -> showInvitationDialog(invitation -> {
            address.setText(invitation.address);
            port.setText(String.valueOf(invitation.port));
            code.setText(invitation.code);
            code.setTransformationMethod(PasswordTransformationMethod.getInstance());
            reveal.setContentDescription(getString(R.string.show_pairing_code));
            reveal.setImageDrawable(ui.icon(Icon.EYE, 20, ui.brand));
            if (name.getText().toString().trim().isEmpty()) name.setText(invitation.address);
        }));

        String[] strategies = {"direct", "automatic", "relay"};
        String[] strategyLabels = {"仅直连", "自动（直连优先）", "仅中继"};
        int[] selectedStrategy = {"automatic".equals(initialRelayStrategy) ? 1
                : "relay".equals(initialRelayStrategy) ? 2 : 0};

        LinearLayout advanced = ui.vertical();
        boolean[] advancedOpen = {selectedStrategy[0] != 0};
        LinearLayout advancedGroup = group();
        LinearLayout advancedHeader = detailRow(null, "高级连接选项", "中继 · 仅 TCP · 局域网唤醒",
                ui.muted, null, view -> {});
        ImageView disclosure = ui.iconView(Icon.CHEVRON, 16, ui.muted);
        advancedHeader.addView(disclosure, new LinearLayout.LayoutParams(dp(22), dp(22)));
        advancedHeader.setSelected(advancedOpen[0]);
        disclosure.setRotation(advancedOpen[0] ? -90 : 90);
        advancedHeader.setOnClickListener(view -> {
            boolean open = advancedOpen[0] = !advancedOpen[0];
            advanced.setVisibility(open ? View.VISIBLE : View.GONE);
            disclosure.setRotation(open ? -90 : 90);
            view.setSelected(open);
        });
        addRow(advancedGroup, advancedHeader);
        addSpaced(form, advancedGroup, 15);
        form.addView(advanced, new LinearLayout.LayoutParams(MATCH, WRAP));

        Button strategy = ui.button(strategyLabels[selectedStrategy[0]], false);
        strategy.setGravity(Gravity.START | Gravity.CENTER_VERTICAL);
        strategy.setCompoundDrawablesRelativeWithIntrinsicBounds(null, null, ui.icon(Icon.CHEVRON, 16, ui.muted), null);
        addSpaced(advanced, labeledControl("连接策略", strategy), 13);

        List<RelayNodeStore.RelayNode> nodes = store.relays.list();
        String relayAddress = orEmpty(initialRelayEndpoint);
        if (relayAddress.isEmpty() && !nodes.isEmpty()) relayAddress = nodes.get(0).endpoint;

        LinearLayout relay = ui.vertical();
        EditText relayEndpoint = ui.input("tls://IP 或域名:端口", relayAddress,
                InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_VARIATION_URI);
        addSpaced(relay, field("自建中继地址", relayEndpoint), 12);
        if (!nodes.isEmpty()) {
            Button chooseNode = inlineButton("从已保存的节点选择", Icon.CHEVRON);
            chooseNode.setOnClickListener(view -> {
                String[] items = new String[nodes.size()];
                for (int index = 0; index < nodes.size(); index++) items[index] = nodes.get(index).displayTitle();
                ui.alert().setTitle("选择中继节点").setItems(items,
                        (ignored, which) -> relayEndpoint.setText(nodes.get(which).endpoint)).show();
            });
            addSpaced(relay, chooseNode, 3);
        }
        EditText relayDevice = ui.input("36 位设备 ID", orEmpty(initialRelayDeviceId),
                InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_FLAG_NO_SUGGESTIONS);
        addSpaced(relay, field("远端设备 UUID", relayDevice), 8);
        advanced.addView(relay, new LinearLayout.LayoutParams(MATCH, WRAP));

        Runnable showRouteFields = () -> {
            boolean accountAddress = AccountAddress.hasPrefix(address.getText().toString());
            relay.setVisibility(selectedStrategy[0] == 0 ? View.GONE : View.VISIBLE);
            target.setVisibility(!accountAddress && selectedStrategy[0] == 2 ? View.GONE : View.VISIBLE);
            portField.setVisibility(accountAddress ? View.GONE : View.VISIBLE);
            codeField.setVisibility(accountAddress ? View.GONE : View.VISIBLE);
            codeHint.setVisibility(accountAddress ? View.GONE : View.VISIBLE);
            resetApproval.setVisibility(accountAddress ? View.GONE : View.VISIBLE);
            accountHint.setVisibility(accountAddress ? View.VISIBLE : View.GONE);
            advancedGroup.setVisibility(accountAddress ? View.GONE : View.VISIBLE);
            advanced.setVisibility(!accountAddress && advancedOpen[0] ? View.VISIBLE : View.GONE);
        };
        showRouteFields.run();
        address.addTextChangedListener(onTextChanged(showRouteFields));
        strategy.setOnClickListener(view -> ui.alert().setTitle("连接策略")
                .setSingleChoiceItems(strategyLabels, selectedStrategy[0], (choice, which) -> {
                    selectedStrategy[0] = which;
                    strategy.setText(strategyLabels[which]);
                    showRouteFields.run();
                    choice.dismiss();
                }).show());

        LinearLayout tcpGroup = group();
        CheckBox tcpOnly = new CheckBox(this);
        tcpOnly.setText("仅使用 TCP");
        tcpOnly.setTextColor(ui.text);
        tcpOnly.setButtonTintList(new ColorStateList(new int[][]{{android.R.attr.state_checked}, {}},
                new int[]{ui.brand, ui.muted}));
        tcpOnly.setChecked(initialTcpOnly);
        tcpOnly.setMinHeight(dp(48));
        tcpOnly.setPaddingRelative(dp(8), 0, dp(8), 0);
        tcpGroup.addView(tcpOnly, new LinearLayout.LayoutParams(MATCH, WRAP));
        addSpaced(advanced, tcpGroup, 12);

        EditText wol = ui.input("AA:BB:CC:DD:EE:FF", orEmpty(initialWolMac),
                InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_FLAG_NO_SUGGESTIONS);
        addSpaced(advanced, field("局域网唤醒地址（选填）", wol), 12);
        TextView error = ui.text("", 13, ui.danger, true);
        error.setAccessibilityLiveRegion(View.ACCESSIBILITY_LIVE_REGION_POLITE);
        error.setVisibility(View.GONE);
        addSpaced(form, error, 12);

        LinearLayout footer = ui.vertical();
        footer.setBackgroundColor(ui.page);
        footer.setPadding(dp(20), dp(8), dp(20), dp(15));
        Button save = ui.button(getString(R.string.save_connect), true);
        footer.addView(save, new LinearLayout.LayoutParams(MATCH, WRAP));
        root.addView(footer, new LinearLayout.LayoutParams(MATCH, WRAP));
        save.setOnClickListener(view -> {
            error.setVisibility(View.GONE);
            try {
                String targetAddress = address.getText().toString();
                if (AccountAddress.hasPrefix(targetAddress)) {
                    int nid = AccountAddress.deviceId(targetAddress);
                    if (nid == 0) throw new IllegalArgumentException("请输入 9 位设备 ID");
                    JSONObject peer = accountDevice(nid);
                    if (peer != null) requireConnectableAccountDevice(nid);
                    else if (!idConnectUnavailable().isEmpty()) throw new IllegalArgumentException(idConnectUnavailable());
                    String requestedName = name.getText().toString().trim();
                    DeviceRecord saved = store.saveAccount(editingId, nid,
                            requestedName.isEmpty() && peer != null ? peer.optString("name") : requestedName,
                            tcpOnly.isChecked());
                    dialog.dismiss();
                    renderLists();
                    launchSession(saved);
                    return;
                }
                String rawPort = port.getText().toString().trim();
                int parsedPort = rawPort.isEmpty() ? 5908 : Integer.parseInt(rawPort);
                DeviceRecord saved = store.upsert(editingId, name.getText().toString(), targetAddress,
                        parsedPort, code.getText().toString(), tcpOnly.isChecked(), wol.getText().toString(),
                        remoteDeviceId, strategies[selectedStrategy[0]], relayEndpoint.getText().toString(),
                        relayDevice.getText().toString(), resetApproval.isChecked());
                dialog.dismiss();
                renderLists();
                launchSession(saved);
                return;
            } catch (NumberFormatException invalidPort) {
                error.setText("端口号格式无效");
            } catch (Exception invalidRecord) {
                error.setText(invalidRecord.getMessage() == null ? getString(R.string.save_failed) : invalidRecord.getMessage());
            }
            error.setVisibility(View.VISIBLE);
            formScroll.post(() -> formScroll.smoothScrollTo(0, error.getBottom()));
        });

        dialog.setContentView(root);
        Window window = dialog.getWindow();
        if (window != null) {
            ui.applySystemInsets(root, window, ui.page, ui.page);
            window.setSoftInputMode(WindowManager.LayoutParams.SOFT_INPUT_STATE_ALWAYS_HIDDEN
                    | WindowManager.LayoutParams.SOFT_INPUT_ADJUST_RESIZE);
        }
        root.requestFocus();
        dialog.show();
        if (window != null) window.setLayout(MATCH, MATCH);
    }

    private LinearLayout field(String label, EditText input) {
        return field(label, input, input);
    }

    private LinearLayout field(String label, EditText input, View content) {
        input.setId(View.generateViewId());
        LinearLayout group = labeledControl(label, content);
        group.getChildAt(0).setLabelFor(input.getId());
        return group;
    }

    private LinearLayout labeledControl(String label, View control) {
        LinearLayout container = ui.vertical();
        container.addView(ui.text(label, 13, ui.text, true), new LinearLayout.LayoutParams(MATCH, WRAP));
        addSpaced(container, control, 6);
        return container;
    }

    private static String orEmpty(String value) {
        return value == null ? "" : value;
    }

    private static final class Invitation {
        final String address;
        final int port;
        final String code;

        Invitation(String address, int port, String code) {
            this.address = address;
            this.port = port;
            this.code = code;
        }
    }

    // MARK: - Self-Hosted Relay Node Manager

    private void showRelayNodesManagerDialog() {
        final List<RelayNodeStore.RelayNode> nodes = store.relays.list();
        String[] items = new String[nodes.size() + 1];
        for (int i = 0; i < nodes.size(); i++) {
            RelayNodeStore.RelayNode n = nodes.get(i);
            String pin = n.fingerprint.isEmpty() ? "系统根证书" : ("固定证书 " + n.fingerprint.substring(0, Math.min(14, n.fingerprint.length())) + "…");
            items[i] = n.displayTitle() + " · " + pin;
        }
        items[nodes.size()] = "+ 添加自建中继节点…";

        ui.alert()
                .setTitle("自建中继节点管理")
                .setItems(items, (d, which) -> {
                    if (which == nodes.size()) {
                        showRelayNodeEditorDialog(null);
                    } else {
                        showRelayNodeActionsDialog(nodes.get(which));
                    }
                })
                .setNegativeButton("关闭", null)
                .show();
    }

    private void showRelayNodeActionsDialog(final RelayNodeStore.RelayNode node) {
        String[] ops = node.accountRelayID.isEmpty()
                ? new String[] {"测速与鉴权验活", "编辑节点与证书固定", "删除该中继节点"}
                : new String[] {"测速与鉴权验活"};
        ui.alert()
                .setTitle(node.displayTitle())
                .setItems(ops, (d, which) -> {
                    if (which == 0) {
                        inspectRelayNodeAsync(node);
                    } else if (which == 1) {
                        showRelayNodeEditorDialog(node);
                    } else if (which == 2) {
                        store.relays.remove(node.endpoint);
                        Toast.makeText(this, "已删除中继节点", Toast.LENGTH_SHORT).show();
                    }
                })
                .setNegativeButton(getString(R.string.return_action), null)
                .show();
    }

    private void inspectRelayNodeAsync(final RelayNodeStore.RelayNode node) {
        Toast.makeText(this, "正在检测中继节点…", Toast.LENGTH_SHORT).show();
        new Thread(() -> {
            try {
                RelayNodeStore.Resolved relay = store.relays.resolve(node.endpoint, node.accountRelayID);
                if (relay == null) throw new IllegalArgumentException("中继节点未配置或已不可用");
                JSONObject req = new JSONObject();
                req.put("endpoint", node.endpoint);
                req.put("accessKey", relay.accessKey);
                if (relay.node != null && !relay.node.pinnedCertBase64.isEmpty()) {
                    req.put("pinnedCert", relay.node.pinnedCertBase64);
                }
                if (relay.node != null && !relay.node.accountRelayID.isEmpty() && !relay.node.fingerprint.isEmpty()) {
                    req.put("certSHA256", relay.node.fingerprint);
                }
                JSONObject res = new JSONObject(NativeBridge.relayInspectNode(req.toString()));
                if (res.optBoolean("ok")) {
                    double ms = res.optDouble("latencyMs", 0.0);
                    String ver = res.optString("serverVersion", "旧版");
                    JSONArray caps = res.optJSONArray("capabilities");
                    String capStr = caps != null ? caps.toString() : "[]";
                    runOnUiThread(() -> ui.alert()
                            .setTitle("中继节点在线")
                            .setMessage(String.format("延迟：%.1f ms\n版本：%s\n能力：%s", ms, ver, capStr))
                            .setPositiveButton("确定", null)
                            .show());
                } else {
                    String err = res.optString("error", "检测失败");
                    runOnUiThread(() -> Toast.makeText(this, "节点检测失败：" + err, Toast.LENGTH_LONG).show());
                }
            } catch (Exception e) {
                runOnUiThread(() -> Toast.makeText(this, "检测异常：" + e.getMessage(), Toast.LENGTH_LONG).show());
            }
        }, "quietdesk-relay-inspect").start();
    }

    private void showRelayNodeEditorDialog(final RelayNodeStore.RelayNode existing) {
        if (existing != null && !existing.accountRelayID.isEmpty()) return;
        ScrollView scroll = new ScrollView(this);
        LinearLayout form = new LinearLayout(this);
        form.setOrientation(LinearLayout.VERTICAL);
        int pad = dp(18);
        form.setPadding(pad, dp(12), pad, dp(8));

        final EditText nameField = new EditText(this);
        nameField.setHint("备注名称（选填，如 深圳轻量云）");
        nameField.setSingleLine(true);
        nameField.setText(existing == null ? "" : existing.name);
        form.addView(nameField);

        final EditText endpointField = new EditText(this);
        endpointField.setHint("节点地址（tls://IP或域名:端口）");
        endpointField.setSingleLine(true);
        endpointField.setText(existing == null ? "" : existing.endpoint);
        form.addView(endpointField);

        final EditText keyField = new EditText(this);
        keyField.setHint("64 位十六进制中继服务密钥");
        keyField.setInputType(InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_VARIATION_PASSWORD);
        keyField.setSingleLine(true);
        if (existing != null) {
            String ak = store.relays.loadAccessKey(existing.endpoint);
            if (ak != null) keyField.setText(ak);
        }
        form.addView(keyField);

        final String[] assistModes = new String[] {"automatic", "on", "off"};
        final String[] assistLabels = new String[] {"打洞策略：自动", "打洞策略：强制开启", "打洞策略：关闭（纯中继）"};
        final int[] assistIdx = new int[] {
            existing == null ? 0 : ("on".equals(existing.peerAssist) ? 1 : ("off".equals(existing.peerAssist) ? 2 : 0))
        };
        final Button assistBtn = new Button(this);
        assistBtn.setText(assistLabels[assistIdx[0]]);
        assistBtn.setOnClickListener(v -> ui.alert()
                .setTitle("QDP1 UDP 直连打洞策略")
                .setSingleChoiceItems(assistLabels, assistIdx[0], (d, w) -> {
                    assistIdx[0] = w;
                    assistBtn.setText(assistLabels[w]);
                    d.dismiss();
                })
                .show());
        form.addView(assistBtn);

        final TextView fingerprintView = new TextView(this);
        final String[] pinnedDerB64 = new String[] {existing == null ? "" : existing.pinnedCertBase64};
        final String[] pinnedFp = new String[] {existing == null ? "" : existing.fingerprint};
        fingerprintView.setText(pinnedFp[0].isEmpty()
                ? "当前未固定自签证书（公网域名使用系统 CA；IP 自建节点请点击下方探测固定）"
                : ("已固定叶证书 SHA-256：\n" + pinnedFp[0]));
        fingerprintView.setTextSize(TypedValue.COMPLEX_UNIT_SP, 11);
        fingerprintView.setPadding(dp(4), dp(8), dp(4), dp(6));
        form.addView(fingerprintView);

        Button probeCertBtn = new Button(this);
        probeCertBtn.setText("探测并固定节点叶证书指纹");
        probeCertBtn.setOnClickListener(v -> {
            final String ep = endpointField.getText().toString().trim();
            if (ep.isEmpty()) {
                Toast.makeText(this, "请先输入节点地址", Toast.LENGTH_SHORT).show();
                return;
            }
            new Thread(() -> {
                try {
                    JSONObject res = new JSONObject(NativeBridge.relayProbeCertificate(ep));
                    if (res.optBoolean("ok")) {
                        final String fp = res.getString("fingerprint");
                        final String der = res.getString("derBase64");
                        runOnUiThread(() -> ui.alert()
                                .setTitle("核对并固定节点证书")
                                .setMessage("请与服务端证书指纹核对：\n\n" + fp)
                                .setPositiveButton("确认信任此证书", (d2, w2) -> {
                                    pinnedDerB64[0] = der;
                                    pinnedFp[0] = fp;
                                    fingerprintView.setText("已固定叶证书 SHA-256：\n" + fp);
                                })
                                .setNegativeButton(getString(R.string.cancel), null)
                                .show());
                    } else {
                        final String err = res.optString("error", "证书探测失败");
                        runOnUiThread(() -> Toast.makeText(this, err, Toast.LENGTH_LONG).show());
                    }
                } catch (Exception e) {
                    runOnUiThread(() -> Toast.makeText(this, e.getMessage(), Toast.LENGTH_LONG).show());
                }
            }, "quietdesk-cert-probe").start();
        });
        form.addView(probeCertBtn);

        scroll.addView(form);

        AlertDialog dialog = ui.alert()
                .setTitle(existing == null ? "添加中继节点" : "编辑中继节点")
                .setView(scroll)
                .setPositiveButton("保存", null)
                .setNegativeButton(getString(R.string.cancel), null)
                .create();

        dialog.setOnShowListener(d -> dialog.getButton(AlertDialog.BUTTON_POSITIVE).setOnClickListener(v -> {
            try {
                store.relays.upsert(
                        endpointField.getText().toString(),
                        nameField.getText().toString(),
                        keyField.getText().toString(),
                        pinnedDerB64[0],
                        pinnedFp[0],
                        assistModes[assistIdx[0]]);
                dialog.dismiss();
                Toast.makeText(this, "中继节点已保存", Toast.LENGTH_SHORT).show();
            } catch (Exception e) {
                Toast.makeText(this, e.getMessage(), Toast.LENGTH_LONG).show();
            }
        }));
        dialog.show();
    }

    private int dp(int value) {
        return ui.dp(value);
    }
}
