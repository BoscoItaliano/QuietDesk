package local.quietdesk.mobile;

import android.app.Activity;
import android.app.AlertDialog;
import android.content.ClipData;
import android.content.ClipboardManager;
import android.content.Context;
import android.content.Intent;
import android.content.SharedPreferences;
import android.graphics.Color;
import android.graphics.Typeface;
import android.net.Uri;
import android.os.Bundle;
import android.text.InputType;
import android.util.TypedValue;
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

        ScrollView scroll = new ScrollView(activity);
        LinearLayout root = new LinearLayout(activity);
        root.setOrientation(LinearLayout.VERTICAL);
        int pad = dp(activity, 16);
        root.setPadding(pad, pad, pad, pad);

        TextView note = new TextView(activity);
        note.setText("进程内用户态节点（无需系统 VPN 权限，未开启时零后台驻留；支持官方 Tailscale 与自建 Headscale 同时在线并自动选路）");
        note.setTextColor(Color.parseColor("#5B6B82"));
        note.setTextSize(TypedValue.COMPLEX_UNIT_SP, 12);
        note.setPadding(0, 0, 0, dp(activity, 12));
        root.addView(note);

        // Official Tailscale section
        CheckBox offCheck = new CheckBox(activity);
        offCheck.setText("启用官方 Tailscale");
        offCheck.setChecked(prefs.getBoolean(KEY_OFFICIAL_ENABLED, false));
        root.addView(offCheck);

        TextView offStatus = new TextView(activity);
        offStatus.setText("状态：读取中…");
        offStatus.setTextSize(TypedValue.COMPLEX_UNIT_SP, 13);
        offStatus.setPadding(0, dp(activity, 4), 0, dp(activity, 6));
        root.addView(offStatus);

        LinearLayout offBtns = new LinearLayout(activity);
        offBtns.setOrientation(LinearLayout.HORIZONTAL);
        Button offLoginBtn = new Button(activity);
        offLoginBtn.setText("网页登录");
        Button offLogoutBtn = new Button(activity);
        offLogoutBtn.setText("退出账号");
        offBtns.addView(offLoginBtn);
        offBtns.addView(offLogoutBtn);
        root.addView(offBtns);

        LinearLayout offPeersBox = new LinearLayout(activity);
        offPeersBox.setOrientation(LinearLayout.VERTICAL);
        root.addView(offPeersBox);

        // Self-hosted Headscale section
        TextView hsHeader = new TextView(activity);
        hsHeader.setText("自建 Headscale 控制服务器");
        hsHeader.setTypeface(Typeface.DEFAULT_BOLD);
        hsHeader.setPadding(0, dp(activity, 14), 0, dp(activity, 4));
        root.addView(hsHeader);

        EditText hsUrlInput = new EditText(activity);
        hsUrlInput.setHint("https://headscale.example.com");
        hsUrlInput.setInputType(InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_VARIATION_URI);
        hsUrlInput.setSingleLine(true);
        hsUrlInput.setText(prefs.getString(KEY_CUSTOM_URL, ""));
        root.addView(hsUrlInput);

        CheckBox cusCheck = new CheckBox(activity);
        cusCheck.setText("启用自建 Headscale");
        cusCheck.setChecked(prefs.getBoolean(KEY_CUSTOM_ENABLED, false));
        root.addView(cusCheck);

        TextView cusStatus = new TextView(activity);
        cusStatus.setText("状态：读取中…");
        cusStatus.setTextSize(TypedValue.COMPLEX_UNIT_SP, 13);
        cusStatus.setPadding(0, dp(activity, 4), 0, dp(activity, 6));
        root.addView(cusStatus);

        LinearLayout cusBtns = new LinearLayout(activity);
        cusBtns.setOrientation(LinearLayout.HORIZONTAL);
        Button cusLoginBtn = new Button(activity);
        cusLoginBtn.setText("保存并网页登录");
        Button cusLogoutBtn = new Button(activity);
        cusLogoutBtn.setText("退出账号");
        cusBtns.addView(cusLoginBtn);
        cusBtns.addView(cusLogoutBtn);
        root.addView(cusBtns);

        LinearLayout cusPeersBox = new LinearLayout(activity);
        cusPeersBox.setOrientation(LinearLayout.VERTICAL);
        root.addView(cusPeersBox);

        scroll.addView(root);
        AlertDialog dialog = new AlertDialog.Builder(activity)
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
                    populatePeers(activity, offPeersBox, offPeers.optJSONArray("peers"), "tailscale:", dialog, onPeerSelected);
                    populatePeers(activity, cusPeersBox, cusPeers.optJSONArray("peers"), "headscale:", dialog, onPeerSelected);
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
            Activity activity,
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
            Button item = new Button(activity);
            item.setAllCaps(false);
            item.setText(hostName + " (" + prefix + ip + ") · " + badge);
            item.setOnClickListener(v -> {
                parentDialog.dismiss();
                if (callback != null) {
                    callback.onSelectPeer(prefix + ip);
                }
            });
            container.addView(item);
        }
    }

    // MARK: - TCP Port Mapping Dialog

    public static void showPortMappingDialog(Activity activity, DeviceRecordStore deviceStore) {
        SharedPreferences prefs = activity.getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE);
        RelayNodeStore relayStore = deviceStore.relays;

        ScrollView scroll = new ScrollView(activity);
        LinearLayout root = new LinearLayout(activity);
        root.setOrientation(LinearLayout.VERTICAL);
        int pad = dp(activity, 16);
        root.setPadding(pad, pad, pad, pad);

        TextView desc = new TextView(activity);
        desc.setText("将远端电脑上的回环或私有局域网服务（如 127.0.0.1:3000、SSH、Web 调试端口）通过 quietdesk-mapping/1 加密映射为本机 127.0.0.1 端口。");
        desc.setTextColor(Color.parseColor("#5B6B82"));
        desc.setTextSize(TypedValue.COMPLEX_UNIT_SP, 12);
        desc.setPadding(0, 0, 0, dp(activity, 10));
        root.addView(desc);

        LinearLayout listContainer = new LinearLayout(activity);
        listContainer.setOrientation(LinearLayout.VERTICAL);
        root.addView(listContainer);

        scroll.addView(root);
        AlertDialog dialog = new AlertDialog.Builder(activity)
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
                List<DeviceRecord> records = deviceStore.list();

                if (rules.length() == 0) {
                    TextView empty = new TextView(activity);
                    empty.setText("暂无端口映射规则，点击左下角「+ 新建映射」添加。");
                    empty.setPadding(0, dp(activity, 12), 0, dp(activity, 12));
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

                    LinearLayout card = new LinearLayout(activity);
                    card.setOrientation(LinearLayout.VERTICAL);
                    card.setPadding(0, dp(activity, 8), 0, dp(activity, 8));

                    TextView title = new TextView(activity);
                    title.setTypeface(Typeface.DEFAULT_BOLD);
                    title.setText(devName + " → " + tHost + ":" + tPort);
                    card.addView(title);

                    TextView statusView = new TextView(activity);
                    if ("listening".equals(state)) {
                        statusView.setText("已就绪 · 127.0.0.1:" + boundPort + "（活动连接 " + conns + "）");
                        statusView.setTextColor(Color.parseColor("#1B873F"));
                    } else if ("authorizing".equals(state)) {
                        statusView.setText("正在请求被控端授权…");
                        statusView.setTextColor(Color.parseColor("#C26B00"));
                    } else if ("failed".equals(state) || "targetFailed".equals(state)) {
                        statusView.setText("失败：" + reason);
                        statusView.setTextColor(Color.parseColor("#C92A2A"));
                    } else {
                        statusView.setText(lPort == 0 ? "未启用（自动分配端口）" : ("未启用（预设 127.0.0.1:" + lPort + "）"));
                        statusView.setTextColor(Color.parseColor("#5B6B82"));
                    }
                    card.addView(statusView);

                    LinearLayout rowBtns = new LinearLayout(activity);
                    rowBtns.setOrientation(LinearLayout.HORIZONTAL);
                    boolean active = "listening".equals(state) || "authorizing".equals(state) || "targetFailed".equals(state);
                    Button toggleBtn = new Button(activity);
                    toggleBtn.setText(active ? "停止" : "启动");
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
                    rowBtns.addView(toggleBtn);

                    if (boundPort > 0) {
                        final int copyPort = boundPort;
                        Button copyBtn = new Button(activity);
                        copyBtn.setText("复制地址");
                        copyBtn.setOnClickListener(v -> {
                            ClipboardManager cm = (ClipboardManager) activity.getSystemService(Context.CLIPBOARD_SERVICE);
                            if (cm != null) {
                                cm.setPrimaryClip(ClipData.newPlainText("port-mapping", "127.0.0.1:" + copyPort));
                                Toast.makeText(activity, "已复制 127.0.0.1:" + copyPort, Toast.LENGTH_SHORT).show();
                            }
                        });
                        rowBtns.addView(copyBtn);
                    }

                    Button delBtn = new Button(activity);
                    delBtn.setText("删除");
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
                    rowBtns.addView(delBtn);

                    card.addView(rowBtns);
                    listContainer.addView(card);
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

    private static void showAddMappingEditor(
            Activity activity,
            SharedPreferences prefs,
            DeviceRecordStore deviceStore,
            RelayNodeStore relayStore,
            Runnable onSaved) {
        List<DeviceRecord> records = deviceStore.list();
        if (records.isEmpty()) {
            Toast.makeText(activity, "请先添加至少一台远端设备", Toast.LENGTH_SHORT).show();
            return;
        }
        LinearLayout form = new LinearLayout(activity);
        form.setOrientation(LinearLayout.VERTICAL);
        int pad = dp(activity, 16);
        form.setPadding(pad, pad, pad, pad);

        List<String> labels = new ArrayList<>();
        for (DeviceRecord r : records) {
            labels.add(r.displayTitle());
        }
        Spinner spinner = new Spinner(activity);
        spinner.setAdapter(new ArrayAdapter<>(activity, android.R.layout.simple_spinner_dropdown_item, labels));
        form.addView(spinner);

        EditText targetHostInput = new EditText(activity);
        targetHostInput.setHint("远端目标 IP（如 127.0.0.1 或 192.168.1.2）");
        targetHostInput.setText("127.0.0.1");
        targetHostInput.setSingleLine(true);
        form.addView(targetHostInput);

        EditText targetPortInput = new EditText(activity);
        targetPortInput.setHint("远端目标端口（1-65535）");
        targetPortInput.setInputType(InputType.TYPE_CLASS_NUMBER);
        targetPortInput.setText("3000");
        form.addView(targetPortInput);

        EditText localPortInput = new EditText(activity);
        localPortInput.setHint("本机回环端口（0 自动分配）");
        localPortInput.setInputType(InputType.TYPE_CLASS_NUMBER);
        localPortInput.setText("0");
        form.addView(localPortInput);

        new AlertDialog.Builder(activity)
                .setTitle("新建 TCP 端口映射")
                .setView(form)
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
        String code = deviceStore.secrets.loadPairingCode(rec.id);
        if (code == null || code.isEmpty()) {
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
                cmd.put("deviceId", deviceStore.viewerDeviceId());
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

    private static int dp(Context ctx, int val) {
        return Math.round(TypedValue.applyDimension(
                TypedValue.COMPLEX_UNIT_DIP, val, ctx.getResources().getDisplayMetrics()));
    }
}
