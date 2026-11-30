package local.quietdesk.mobile;

import android.app.Activity;
import android.app.AlertDialog;
import android.content.ClipData;
import android.content.ClipboardManager;
import android.content.Context;
import android.content.Intent;
import android.content.SharedPreferences;
import android.content.res.ColorStateList;
import android.net.Uri;
import android.os.Bundle;
import android.text.InputType;
import android.view.ContextThemeWrapper;
import android.view.View;
import android.view.ViewGroup;
import android.widget.ArrayAdapter;
import android.widget.Button;
import android.widget.CheckBox;
import android.widget.EditText;
import android.widget.LinearLayout;
import android.widget.ScrollView;
import android.widget.Spinner;
import android.widget.TextView;
import android.widget.Toast;
import java.io.File;
import java.util.ArrayList;
import java.util.List;
import java.util.UUID;
import local.quietdesk.mobile.account.AccountManager;
import local.quietdesk.mobile.core.NativeBridge;
import local.quietdesk.mobile.storage.DeviceRecord;
import local.quietdesk.mobile.storage.DeviceRecordStore;
import local.quietdesk.mobile.storage.RelayNodeStore;
import org.json.JSONArray;
import org.json.JSONObject;

public final class NetworkTunnelDialogs {
    private static final String PREFS_NAME = "quietdesk_tailnet_prefs";
    private static final String KEY_OFFICIAL_ENABLED = "official_enabled";
    private static final String KEY_CUSTOM_ENABLED = "custom_enabled";
    private static final String KEY_CUSTOM_URL = "custom_control_url";
    private static final String KEY_PORT_RULES = "port_mapping_rules_json";

    public interface PeerAddressCallback {
        void onSelectPeer(String peerAddress);
    }

    private NetworkTunnelDialogs() {}

    public static String enabledManualHeadscaleControlUrl(Context context) {
        SharedPreferences prefs = context.getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE);
        return prefs.getBoolean(KEY_CUSTOM_ENABLED, false) ? prefs.getString(KEY_CUSTOM_URL, "") : "";
    }

    public static void restoreEnabledNodesIfNeeded(Context ctx) {
        SharedPreferences prefs = ctx.getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE);
        boolean offEnabled = prefs.getBoolean(KEY_OFFICIAL_ENABLED, false);
        boolean cusEnabled = prefs.getBoolean(KEY_CUSTOM_ENABLED, false);
        String cusUrl = prefs.getString(KEY_CUSTOM_URL, "");
        if (!offEnabled && !cusEnabled) {
            return;
        }
        File stateDir = new File(ctx.getFilesDir(), "tailnet-state");
        final String statePath = stateDir.getAbsolutePath();
        new Thread(() -> {
            try {
                if (offEnabled) {
                    JSONObject cmd = new JSONObject();
                    cmd.put("op", "configure");
                    cmd.put("source", "official");
                    cmd.put("enabled", true);
                    cmd.put("stateDir", statePath);
                    NativeBridge.tailnetCommand(cmd.toString());
                }
                if (cusEnabled && cusUrl != null && !cusUrl.trim().isEmpty()) {
                    JSONObject cmd = new JSONObject();
                    cmd.put("op", "configure");
                    cmd.put("source", "custom");
                    cmd.put("enabled", true);
                    cmd.put("stateDir", statePath);
                    cmd.put("controlURL", cusUrl.trim());
                    NativeBridge.tailnetCommand(cmd.toString());
                }
            } catch (Exception ignored) {
            }
        }).start();
    }

    public static void showTailnetDialog(Activity activity, PeerAddressCallback onPeerSelected) {
        SharedPreferences prefs = activity.getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE);
        String statePath = new File(activity.getFilesDir(), "tailnet-state").getAbsolutePath();

        MobileUi ui = new MobileUi(activity);
        ScrollView scroll = new ScrollView(activity);
        LinearLayout root = ui.vertical();
        int pad = ui.dp(16);
        root.setPadding(pad, ui.dp(8), pad, pad);

        TextView note = ui.text("官方 Tailscale 与自建 Headscale 可同时在线，由 QuietDesk 自动选路。", 13, ui.muted, false);
        root.addView(note);

        LinearLayout official = surfaceCard(ui);
        addSpaced(ui, root, official, 12);
        official.addView(ui.text("官方 Tailscale", 16, ui.text, true));
        CheckBox offCheck = nodeSwitch(ui, activity, prefs.getBoolean(KEY_OFFICIAL_ENABLED, false));
        addSpaced(ui, official, offCheck, 3);

        TextView offStatus = ui.text("正在读取状态…", 13, ui.muted, false);
        offStatus.setAccessibilityLiveRegion(View.ACCESSIBILITY_LIVE_REGION_POLITE);
        addSpaced(ui, official, offStatus, 5);

        Button offLoginBtn = ui.button("网页登录", true);
        Button offLogoutBtn = ui.button("退出账号", false);
        addSpaced(ui, official, buttonRow(ui, offLoginBtn, offLogoutBtn), 12);
        LinearLayout offPeersBox = ui.vertical();
        official.addView(offPeersBox);

        LinearLayout custom = surfaceCard(ui);
        addSpaced(ui, root, custom, 10);
        custom.addView(ui.text("自建 Headscale", 16, ui.text, true));

        addSpaced(ui, custom, ui.text("控制服务器", 12, ui.muted, false), 10);
        EditText hsUrlInput = ui.input("https://headscale.example.com", prefs.getString(KEY_CUSTOM_URL, ""),
                InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_VARIATION_URI);
        addSpaced(ui, custom, hsUrlInput, 5);

        CheckBox cusCheck = nodeSwitch(ui, activity, prefs.getBoolean(KEY_CUSTOM_ENABLED, false));
        addSpaced(ui, custom, cusCheck, 3);
        TextView cusStatus = ui.text("正在读取状态…", 13, ui.muted, false);
        cusStatus.setAccessibilityLiveRegion(View.ACCESSIBILITY_LIVE_REGION_POLITE);
        addSpaced(ui, custom, cusStatus, 5);

        Button cusLoginBtn = ui.button("保存并网页登录", true);
        Button cusLogoutBtn = ui.button("退出账号", false);
        addSpaced(ui, custom, buttonRow(ui, cusLoginBtn, cusLogoutBtn), 12);
        LinearLayout cusPeersBox = ui.vertical();
        custom.addView(cusPeersBox);

        scroll.addView(root);
        AlertDialog dialog = ui.alert()
                .setTitle("Tailscale / Headscale")
                .setView(scroll)
                .setNeutralButton("刷新状态", null)
                .setPositiveButton("完成", null)
                .create();

        Runnable refreshUi = () -> new Thread(() -> {
            try {
                JSONObject stObj = new JSONObject(NativeBridge.tailnetCommand("{\"op\":\"status\"}"));
                JSONObject offSt = stObj.optJSONObject("official");
                JSONObject cusSt = stObj.optJSONObject("custom");
                JSONObject offPeers = new JSONObject(NativeBridge.tailnetCommand("{\"op\":\"peers\",\"source\":\"official\"}"));
                JSONObject cusPeers = new JSONObject(NativeBridge.tailnetCommand("{\"op\":\"peers\",\"source\":\"custom\"}"));
                activity.runOnUiThread(() -> {
                    offStatus.setText("状态：" + formatNodeStatus(offSt));
                    cusStatus.setText("状态：" + formatNodeStatus(cusSt));
                    populatePeers(ui, offPeersBox, offPeers.optJSONArray("peers"), "tailscale:", dialog, onPeerSelected);
                    populatePeers(ui, cusPeersBox, cusPeers.optJSONArray("peers"), "headscale:", dialog, onPeerSelected);
                });
            } catch (Exception ignored) {
            }
        }).start();

        offCheck.setOnCheckedChangeListener((btn, checked) -> {
            prefs.edit().putBoolean(KEY_OFFICIAL_ENABLED, checked).apply();
            new Thread(() -> {
                try {
                    JSONObject cmd = new JSONObject();
                    cmd.put("op", "configure");
                    cmd.put("source", "official");
                    cmd.put("enabled", checked);
                    cmd.put("stateDir", statePath);
                    NativeBridge.tailnetCommand(cmd.toString());
                    refreshUi.run();
                } catch (Exception ignored) {
                }
            }).start();
        });

        cusCheck.setOnCheckedChangeListener((btn, checked) -> {
            String url = hsUrlInput.getText().toString().trim();
            prefs.edit().putBoolean(KEY_CUSTOM_ENABLED, checked).putString(KEY_CUSTOM_URL, url).apply();
            new Thread(() -> {
                try {
                    JSONObject cmd = new JSONObject();
                    cmd.put("op", "configure");
                    cmd.put("source", "custom");
                    cmd.put("enabled", checked);
                    cmd.put("stateDir", statePath);
                    cmd.put("controlURL", url);
                    JSONObject res = new JSONObject(NativeBridge.tailnetCommand(cmd.toString()));
                    if (!res.optBoolean("ok", true)) {
                        String err = res.optString("error", "启用失败");
                        activity.runOnUiThread(() -> Toast.makeText(activity, err, Toast.LENGTH_LONG).show());
                    }
                    refreshUi.run();
                } catch (Exception ignored) {
                }
            }).start();
        });

        offLoginBtn.setOnClickListener(v -> {
            prefs.edit().putBoolean(KEY_OFFICIAL_ENABLED, true).apply();
            offCheck.setChecked(true);
            triggerLogin(activity, "official", statePath, "", refreshUi);
        });

        cusLoginBtn.setOnClickListener(v -> {
            String url = hsUrlInput.getText().toString().trim();
            prefs.edit().putBoolean(KEY_CUSTOM_ENABLED, true).putString(KEY_CUSTOM_URL, url).apply();
            cusCheck.setChecked(true);
            triggerLogin(activity, "custom", statePath, url, refreshUi);
        });

        offLogoutBtn.setOnClickListener(v -> new Thread(() -> {
            NativeBridge.tailnetCommand("{\"op\":\"logout\",\"source\":\"official\"}");
            refreshUi.run();
        }).start());

        cusLogoutBtn.setOnClickListener(v -> new Thread(() -> {
            NativeBridge.tailnetCommand("{\"op\":\"logout\",\"source\":\"custom\"}");
            refreshUi.run();
        }).start());

        dialog.setOnShowListener(d -> {
            Button refreshBtn = dialog.getButton(AlertDialog.BUTTON_NEUTRAL);
            if (refreshBtn != null) {
                refreshBtn.setOnClickListener(v -> refreshUi.run());
            }
            refreshUi.run();
        });
        dialog.show();
    }

    private static void triggerLogin(Activity activity, String source, String statePath, String controlUrl, Runnable refreshUi) {
        new Thread(() -> {
            try {
                JSONObject cmd = new JSONObject();
                cmd.put("op", "login");
                cmd.put("source", source);
                cmd.put("stateDir", statePath);
                if (!controlUrl.isEmpty()) {
                    cmd.put("controlURL", controlUrl);
                }
                JSONObject res = new JSONObject(NativeBridge.tailnetCommand(cmd.toString()));
                if (!res.optBoolean("ok", false)) {
                    String err = res.optString("error", "无法发起登录");
                    activity.runOnUiThread(() -> Toast.makeText(activity, err, Toast.LENGTH_LONG).show());
                    return;
                }
                JSONObject st = res.optJSONObject("status");
                String authUrl = st != null ? st.optString("authURL", "") : "";
                activity.runOnUiThread(() -> {
                    if (!authUrl.isEmpty()) {
                        openCustomTabOrBrowser(activity, authUrl);
                    }
                    refreshUi.run();
                });
            } catch (Exception e) {
                activity.runOnUiThread(() -> Toast.makeText(activity, e.getMessage(), Toast.LENGTH_LONG).show());
            }
        }).start();
    }

    private static void openCustomTabOrBrowser(Activity activity, String url) {
        Intent intent = new Intent(Intent.ACTION_VIEW, Uri.parse(url));
        Bundle extras = new Bundle();
        extras.putBinder("android.support.customtabs.extra.SESSION", null);
        intent.putExtras(extras);
        try {
            activity.startActivity(intent);
        } catch (Exception e) {
            Toast.makeText(activity, "请在浏览器打开：" + url, Toast.LENGTH_LONG).show();
        }
    }

    private static String formatNodeStatus(JSONObject st) {
        if (st == null || !st.optBoolean("enabled", false)) {
            return "未开启";
        }
        String err = st.optString("error", "");
        if (!err.isEmpty()) {
            return err;
        }
        String state = st.optString("state", "Stopped");
        String ip = st.optString("ip", "");
        String path = st.optString("peerPath", "");
        String relay = st.optString("peerRelay", "");
        if ("Running".equals(state)) {
            String base = ip.isEmpty() ? "已连接" : ("在线 · " + ip);
            if ("direct".equals(path)) {
                return base + "（P2P 直连）";
            } else if ("derp".equals(path)) {
                return base + (relay.isEmpty() ? "（DERP 中继）" : ("（DERP " + relay + "）"));
            }
            return base;
        }
        if ("NeedsLogin".equals(state)) {
            return "待网页登录授权";
        }
        return state;
    }

    private static void populatePeers(
            MobileUi ui,
            LinearLayout container,
            JSONArray peers,
            String prefix,
            AlertDialog parentDialog,
            PeerAddressCallback callback) {
        container.removeAllViews();
        if (peers == null || peers.length() == 0) {
            return;
        }
        for (int i = 0; i < peers.length(); i++) {
            JSONObject p = peers.optJSONObject(i);
            if (p == null) continue;
            String ip = p.optString("ip", "");
            if (ip.isEmpty()) continue;
            String hostName = p.optString("hostName", ip);
            boolean online = p.optBoolean("online", false);
            String path = p.optString("path", "");
            String badge = !online ? "离线" : ("direct".equals(path) ? "P2P" : ("derp".equals(path) ? "DERP" : "在线"));
            Button item = ui.button(hostName + " (" + prefix + ip + ") · " + badge, false);
            item.setOnClickListener(v -> {
                parentDialog.dismiss();
                if (callback != null) {
                    callback.onSelectPeer(prefix + ip);
                }
            });
            addSpaced(ui, container, item, 7);
        }
    }

    // MARK: - TCP Port Mapping Dialog

    public static void showPortMappingDialog(Activity activity, DeviceRecordStore deviceStore) {
        SharedPreferences prefs = activity.getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE);
        RelayNodeStore relayStore = deviceStore.relays;

        MobileUi ui = new MobileUi(activity);
        ScrollView scroll = new ScrollView(activity);
        LinearLayout root = ui.vertical();
        int pad = ui.dp(16);
        root.setPadding(pad, ui.dp(8), pad, pad);

        root.addView(ui.text("将远端电脑的本地服务加密映射到这台设备的 127.0.0.1 端口。", 13, ui.muted, false));
        LinearLayout listContainer = ui.vertical();
        addSpaced(ui, root, listContainer, 12);

        scroll.addView(root);
        AlertDialog dialog = ui.alert()
                .setTitle("TCP 端口映射")
                .setView(scroll)
                .setNeutralButton("+ 新建映射", null)
                .setNegativeButton("刷新", null)
                .setPositiveButton("关闭", null)
                .create();

        Runnable renderRules = new Runnable() {
            @Override
            public void run() {
                listContainer.removeAllViews();
                JSONArray rules = loadRules(prefs);
                JSONObject liveMap = fetchLiveMappings();
                List<DeviceRecord> records = mappingDevices(activity, deviceStore);

                if (rules.length() == 0) {
                    LinearLayout empty = surfaceCard(ui);
                    empty.addView(ui.text("暂无端口映射", 15, ui.text, true));
                    addSpaced(ui, empty, ui.text("新建时先选择已保存设备，再填写本地与远端端口。", 13, ui.muted, false), 5);
                    listContainer.addView(empty);
                    return;
                }

                for (int i = 0; i < rules.length(); i++) {
                    JSONObject r = rules.optJSONObject(i);
                    if (r == null) continue;
                    final String ruleId = r.optString("id");
                    final String recordId = r.optString("recordId");
                    final String tHost = r.optString("targetHost", "127.0.0.1");
                    final int tPort = r.optInt("targetPort", 3000);
                    final int lPort = r.optInt("localPort", 0);

                    DeviceRecord matchedRec = null;
                    for (DeviceRecord rec : records) {
                        if (rec.id.equals(recordId)) {
                            matchedRec = rec;
                            break;
                        }
                    }
                    final DeviceRecord targetRecord = matchedRec;
                    String devName = targetRecord != null ? targetRecord.displayTitle() : "未知设备";

                    JSONObject live = liveMap.optJSONObject(ruleId);
                    String state = live != null ? live.optString("state", "stopped") : "stopped";
                    int boundPort = live != null ? live.optInt("boundPort", 0) : 0;
                    int conns = live != null ? live.optInt("connections", 0) : 0;
                    String reason = live != null ? live.optString("reason", "") : "";

                    LinearLayout card = surfaceCard(ui);
                    card.addView(ui.text(devName + " → " + tHost + ":" + tPort, 15, ui.text, true));

                    TextView statusView = ui.text("", 13, ui.muted, false);
                    if ("listening".equals(state)) {
                        statusView.setText("已就绪 · 127.0.0.1:" + boundPort + "（活动连接 " + conns + "）");
                        statusView.setTextColor(ui.success);
                    } else if ("authorizing".equals(state)) {
                        statusView.setText("正在请求被控端授权…");
                        statusView.setTextColor(ui.dark ? 0xFFF9C977 : 0xFF835414);
                    } else if ("failed".equals(state) || "targetFailed".equals(state)) {
                        statusView.setText("失败：" + reason);
                        statusView.setTextColor(ui.danger);
                    } else {
                        statusView.setText(lPort == 0 ? "未启用（自动分配端口）" : ("未启用（预设 127.0.0.1:" + lPort + "）"));
                        statusView.setTextColor(ui.muted);
                    }
                    addSpaced(ui, card, statusView, 5);

                    LinearLayout rowBtns = ui.horizontal();
                    boolean active = "listening".equals(state) || "authorizing".equals(state) || "targetFailed".equals(state);
                    Button toggleBtn = ui.button(active ? "停止" : "启动", !active);
                    final Runnable selfRun = this;
                    toggleBtn.setOnClickListener(v -> {
                        if (active) {
                            try {
                                JSONObject stopCmd = new JSONObject();
                                stopCmd.put("op", "stop");
                                stopCmd.put("id", ruleId);
                                NativeBridge.portMappingCommand(stopCmd.toString());
                            } catch (Exception ignored) {
                            }
                            selfRun.run();
                        } else {
                            startPortMappingRule(activity, deviceStore, relayStore, ruleId, targetRecord, tHost, tPort, lPort, selfRun);
                        }
                    });
                    addWeightedButton(ui, rowBtns, toggleBtn);

                    if (boundPort > 0) {
                        final int copyPort = boundPort;
                        Button copyBtn = ui.button("复制地址", false);
                        copyBtn.setOnClickListener(v -> {
                            ClipboardManager cm = (ClipboardManager) activity.getSystemService(Context.CLIPBOARD_SERVICE);
                            if (cm != null) {
                                cm.setPrimaryClip(ClipData.newPlainText("port-mapping", "127.0.0.1:" + copyPort));
                                Toast.makeText(activity, "已复制 127.0.0.1:" + copyPort, Toast.LENGTH_SHORT).show();
                            }
                        });
                        addWeightedButton(ui, rowBtns, copyBtn);
                    }

                    Button delBtn = ui.button("删除", false);
                    delBtn.setTextColor(ui.danger);
                    delBtn.setOnClickListener(v -> {
                        try {
                            JSONObject stopCmd = new JSONObject();
                            stopCmd.put("op", "stop");
                            stopCmd.put("id", ruleId);
                            NativeBridge.portMappingCommand(stopCmd.toString());
                        } catch (Exception ignored) {
                        }
                        deleteRule(prefs, ruleId);
                        selfRun.run();
                    });
                    addWeightedButton(ui, rowBtns, delBtn);

                    addSpaced(ui, card, rowBtns, 12);
                    addSpaced(ui, listContainer, card, listContainer.getChildCount() == 0 ? 0 : 8);
                }
            }
        };

        dialog.setOnShowListener(d -> {
            Button addBtn = dialog.getButton(AlertDialog.BUTTON_NEUTRAL);
            if (addBtn != null) {
                addBtn.setOnClickListener(v -> showAddMappingEditor(activity, prefs, deviceStore, relayStore, renderRules));
            }
            Button refBtn = dialog.getButton(AlertDialog.BUTTON_NEGATIVE);
            if (refBtn != null) {
                refBtn.setOnClickListener(v -> renderRules.run());
            }
            renderRules.run();
        });
        dialog.show();
    }

    private static List<DeviceRecord> mappingDevices(Activity activity, DeviceRecordStore store) {
        List<DeviceRecord> result = new ArrayList<>();
        for (DeviceRecord record : store.list()) {
            if (!record.address.startsWith("qd:")) result.add(record);
        }
        JSONObject state = AccountManager.get(activity).state();
        JSONObject account = state.optJSONObject("account");
        JSONArray devices = state.optJSONArray("devices");
        if (!"loggedIn".equals(state.optString("phase")) || account == null || devices == null) return result;
        String owner = account.optString("id");
        if (owner.isEmpty()) return result;
        for (int i = 0; i < devices.length(); i++) {
            JSONObject device = devices.optJSONObject(i);
            if (device == null || device.optBoolean("self") || "viewerOnly".equals(device.optString("status"))) continue;
            String uuid = device.optString("uuid");
            int nid = device.optInt("nid");
            if (uuid.isEmpty() || nid < 100000000 || nid > 999999999) continue;
            result.add(new DeviceRecord("account:" + owner + ":" + uuid, device.optString("name"),
                    "qd:" + nid, 5908, uuid, false, 1920, 60, 12, "", "direct", "", "", 0));
        }
        return result;
    }

    private static void showAddMappingEditor(
            Activity activity,
            SharedPreferences prefs,
            DeviceRecordStore deviceStore,
            RelayNodeStore relayStore,
            Runnable onSaved) {
        List<DeviceRecord> records = mappingDevices(activity, deviceStore);
        if (records.isEmpty()) {
            Toast.makeText(activity, "请先添加至少一台远端设备", Toast.LENGTH_SHORT).show();
            return;
        }
        MobileUi ui = new MobileUi(activity);
        LinearLayout form = ui.vertical();
        int pad = ui.dp(16);
        form.setPadding(pad, ui.dp(8), pad, pad);

        List<String> labels = new ArrayList<>();
        for (DeviceRecord r : records) {
            labels.add(r.displayTitle());
        }
        int theme = ui.dark ? android.R.style.Theme_DeviceDefault : android.R.style.Theme_DeviceDefault_Light;
        Spinner spinner = new Spinner(new ContextThemeWrapper(activity, theme));
        spinner.setAdapter(new ArrayAdapter<>(spinner.getContext(), android.R.layout.simple_spinner_dropdown_item, labels));
        spinner.setMinimumHeight(ui.dp(48));
        form.addView(ui.text("远端设备", 13, ui.muted, true));
        addSpaced(ui, form, spinner, 5);

        EditText targetHostInput = ui.input("127.0.0.1", "127.0.0.1",
                InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_VARIATION_URI);
        addLabeledInput(ui, form, "远端目标地址", targetHostInput);
        EditText targetPortInput = ui.input("1–65535", "3000", InputType.TYPE_CLASS_NUMBER);
        addLabeledInput(ui, form, "远端目标端口", targetPortInput);
        EditText localPortInput = ui.input("0 自动分配", "0", InputType.TYPE_CLASS_NUMBER);
        addLabeledInput(ui, form, "本机回环端口（0 自动分配）", localPortInput);

        ScrollView scroll = new ScrollView(activity);
        scroll.addView(form);
        ui.alert()
                .setTitle("新建 TCP 端口映射")
                .setView(scroll)
                .setNegativeButton("取消", null)
                .setPositiveButton("保存并启动", (d, w) -> {
                    int idx = spinner.getSelectedItemPosition();
                    if (idx < 0 || idx >= records.size()) return;
                    DeviceRecord rec = records.get(idx);
                    String tHost = targetHostInput.getText().toString().trim();
                    int tPort;
                    int lPort;
                    try {
                        tPort = Integer.parseInt(targetPortInput.getText().toString().trim());
                        lPort = Integer.parseInt(localPortInput.getText().toString().trim());
                    } catch (NumberFormatException e) {
                        Toast.makeText(activity, "端口号格式无效", Toast.LENGTH_SHORT).show();
                        return;
                    }
                    String ruleId = UUID.randomUUID().toString();
                    try {
                        JSONArray arr = loadRules(prefs);
                        JSONObject item = new JSONObject();
                        item.put("id", ruleId);
                        item.put("recordId", rec.id);
                        item.put("targetHost", tHost);
                        item.put("targetPort", tPort);
                        item.put("localPort", lPort);
                        arr.put(item);
                        prefs.edit().putString(KEY_PORT_RULES, arr.toString()).apply();
                    } catch (Exception ignored) {
                    }
                    startPortMappingRule(activity, deviceStore, relayStore, ruleId, rec, tHost, tPort, lPort, onSaved);
                })
                .show();
    }

    private static void startPortMappingRule(
            Activity activity,
            DeviceRecordStore deviceStore,
            RelayNodeStore relayStore,
            String ruleId,
            DeviceRecord rec,
            String targetHost,
            int targetPort,
            int localPort,
            Runnable refresh) {
        if (rec == null) {
            Toast.makeText(activity, "未找到关联的远端设备", Toast.LENGTH_SHORT).show();
            return;
        }
        boolean accountDevice = rec.address.startsWith("qd:") && rec.id.startsWith("account:");
        String code = accountDevice ? "" : deviceStore.secrets.loadPairingCode(rec.id);
        if (!accountDevice && (code == null || code.isEmpty())) {
            Toast.makeText(activity, "缺少该设备的配对码", Toast.LENGTH_SHORT).show();
            return;
        }
        new Thread(() -> {
            try {
                JSONObject cmd = new JSONObject();
                cmd.put("op", "start");
                cmd.put("id", ruleId);
                cmd.put("host", rec.address);
                cmd.put("port", rec.port);
                cmd.put("code", code);
                cmd.put("targetHost", targetHost);
                cmd.put("targetPort", targetPort);
                cmd.put("localPort", localPort);
                JSONObject own = accountDevice ? AccountManager.get(activity).state().optJSONObject("device") : null;
                cmd.put("deviceId", own == null ? deviceStore.viewerDeviceId() : own.optString("uuid"));
                cmd.put("relayStrategy", rec.relayStrategy);
                if (!"direct".equals(rec.relayStrategy) && !rec.relayEndpoint.isEmpty()) {
                    cmd.put("relayEndpoint", rec.relayEndpoint);
                    cmd.put("relayDeviceId", rec.relayDeviceId);
                    String ak = relayStore.loadAccessKey(rec.relayEndpoint);
                    if (ak != null) cmd.put("relayAccessKey", ak);
                    RelayNodeStore.RelayNode node = relayStore.find(rec.relayEndpoint);
                    if (node != null && !node.pinnedCertBase64.isEmpty()) {
                        cmd.put("relayPinnedCert", node.pinnedCertBase64);
                    }
                }
                JSONObject res = new JSONObject(NativeBridge.portMappingCommand(cmd.toString()));
                activity.runOnUiThread(() -> {
                    if (!res.optBoolean("ok", false)) {
                        Toast.makeText(activity, res.optString("error", "启动映射失败"), Toast.LENGTH_LONG).show();
                    }
                    refresh.run();
                });
                Thread.sleep(500);
                activity.runOnUiThread(refresh);
            } catch (Exception e) {
                activity.runOnUiThread(() -> Toast.makeText(activity, e.getMessage(), Toast.LENGTH_LONG).show());
            }
        }).start();
    }

    private static JSONArray loadRules(SharedPreferences prefs) {
        try {
            return new JSONArray(prefs.getString(KEY_PORT_RULES, "[]"));
        } catch (Exception e) {
            return new JSONArray();
        }
    }

    private static void deleteRule(SharedPreferences prefs, String ruleId) {
        JSONArray src = loadRules(prefs);
        JSONArray next = new JSONArray();
        for (int i = 0; i < src.length(); i++) {
            JSONObject obj = src.optJSONObject(i);
            if (obj != null && !ruleId.equals(obj.optString("id"))) {
                next.put(obj);
            }
        }
        prefs.edit().putString(KEY_PORT_RULES, next.toString()).apply();
    }

    private static JSONObject fetchLiveMappings() {
        JSONObject byId = new JSONObject();
        try {
            JSONObject res = new JSONObject(NativeBridge.portMappingCommand("{\"op\":\"status\"}"));
            JSONArray list = res.optJSONArray("mappings");
            if (list != null) {
                for (int i = 0; i < list.length(); i++) {
                    JSONObject m = list.optJSONObject(i);
                    if (m != null) {
                        byId.put(m.optString("id"), m);
                    }
                }
            }
        } catch (Exception ignored) {
        }
        return byId;
    }

    private static LinearLayout surfaceCard(MobileUi ui) {
        LinearLayout card = ui.vertical();
        card.setBackground(ui.background(ui.page, 16, ui.line));
        int pad = ui.dp(12);
        card.setPadding(pad, pad, pad, pad);
        return card;
    }

    private static void addLabeledInput(MobileUi ui, LinearLayout parent, String label, EditText input) {
        TextView caption = ui.text(label, 13, ui.muted, true);
        input.setId(View.generateViewId());
        caption.setLabelFor(input.getId());
        addSpaced(ui, parent, caption, 10);
        addSpaced(ui, parent, input, 5);
    }

    private static CheckBox nodeSwitch(MobileUi ui, Activity activity, boolean enabled) {
        CheckBox check = new CheckBox(activity);
        check.setText("启用节点");
        check.setTextColor(ui.text);
        check.setButtonTintList(new ColorStateList(new int[][]{{android.R.attr.state_checked}, {}},
                new int[]{ui.brand, ui.muted}));
        check.setChecked(enabled);
        check.setMinHeight(ui.dp(48));
        return check;
    }

    private static LinearLayout buttonRow(MobileUi ui, Button first, Button second) {
        LinearLayout row = ui.horizontal();
        addWeightedButton(ui, row, first);
        addWeightedButton(ui, row, second);
        return row;
    }

    private static void addWeightedButton(MobileUi ui, LinearLayout row, Button button) {
        LinearLayout.LayoutParams spacing = new LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f);
        if (row.getChildCount() > 0) spacing.setMarginStart(ui.dp(6));
        row.addView(button, spacing);
    }

    private static void addSpaced(MobileUi ui, LinearLayout parent, View child, int top) {
        LinearLayout.LayoutParams spacing = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        spacing.topMargin = ui.dp(top);
        parent.addView(child, spacing);
    }
}
