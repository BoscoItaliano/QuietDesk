package local.quietdesk.mobile;

import android.app.Activity;
import android.app.AlertDialog;
import android.content.Intent;
import android.graphics.Color;
import android.graphics.Typeface;
import android.graphics.drawable.GradientDrawable;
import android.os.Bundle;
import android.text.Editable;
import android.text.InputType;
import android.text.TextWatcher;
import android.util.TypedValue;
import android.view.Gravity;
import android.view.View;
import android.widget.Button;
import android.widget.CheckBox;
import android.widget.EditText;
import android.widget.LinearLayout;
import android.widget.ScrollView;
import android.widget.TextView;
import android.widget.Toast;
import java.util.ArrayList;
import java.util.List;
import local.quietdesk.mobile.core.NativeBridge;
import local.quietdesk.mobile.host.HostCaptureService;
import local.quietdesk.mobile.host.HostSharingActivity;
import local.quietdesk.mobile.net.LanDiscovery;
import local.quietdesk.mobile.net.WakeOnLan;
import local.quietdesk.mobile.qr.QrScannerActivity;
import local.quietdesk.mobile.session.SessionActivity;
import local.quietdesk.mobile.storage.DeviceRecord;
import local.quietdesk.mobile.storage.DeviceRecordStore;
import local.quietdesk.mobile.storage.RelayNodeStore;
import local.quietdesk.mobile.update.AndroidUpdater;
import org.json.JSONArray;
import org.json.JSONObject;

public final class MainActivity extends Activity {
    private static final int REQ_QR_SCAN = 2001;

    private DeviceRecordStore store;
    private LanDiscovery lanDiscovery;
    private List<LanDiscovery.DiscoveredHost> discoveredHosts = new ArrayList<>();
    private String searchQuery = "";

    private LinearLayout discoveredSection;
    private LinearLayout savedSection;
    private Button shareThisDeviceBtn;

    @Override
    protected void onCreate(Bundle savedInstanceState) {
        super.onCreate(savedInstanceState);
        store = new DeviceRecordStore(this);
        NetworkTunnelDialogs.restoreEnabledNodesIfNeeded(this);
        lanDiscovery = new LanDiscovery(this, hosts -> {
            discoveredHosts = hosts;
            renderLists();
        });
        buildHomeUi();
    }

    @Override
    protected void onStart() {
        super.onStart();
        if (shareThisDeviceBtn != null) {
            shareThisDeviceBtn.setText(
                    HostCaptureService.isSharingActive()
                            ? "● 正在共享本机屏幕（点击管理被控端）"
                            : "共享此安卓屏幕（作为被控端）");
        }
        lanDiscovery.start();
        renderLists();
        AndroidUpdater.maybeAutoCheckWhenIdle(this);
    }

    @Override
    protected void onStop() {
        lanDiscovery.stop();
        super.onStop();
    }

    private void buildHomeUi() {
        ScrollView scroll = new ScrollView(this);
        scroll.setFillViewport(true);
        scroll.setBackgroundColor(Color.parseColor("#F5F7FB"));

        LinearLayout root = new LinearLayout(this);
        root.setOrientation(LinearLayout.VERTICAL);
        int pad = dp(18);
        root.setPadding(pad, dp(28), pad, pad);

        // Header
        TextView title = new TextView(this);
        title.setText("QuietDesk");
        title.setTextColor(Color.parseColor("#182232"));
        title.setTextSize(TypedValue.COMPLEX_UNIT_SP, 26);
        title.setTypeface(Typeface.DEFAULT_BOLD);
        root.addView(title);

        TextView subtitle = new TextView(this);
        subtitle.setText("远程控制 Mac 与 Windows · 原生加密直连");
        subtitle.setTextColor(Color.parseColor("#5B6B82"));
        subtitle.setTextSize(TypedValue.COMPLEX_UNIT_SP, 13);
        subtitle.setPadding(0, dp(4), 0, dp(14));
        root.addView(subtitle);

        // Action row: QR Scan + New Connection + Relay Nodes
        LinearLayout actions = new LinearLayout(this);
        actions.setOrientation(LinearLayout.HORIZONTAL);

        Button scanBtn = new Button(this);
        scanBtn.setText("扫码连接");
        scanBtn.setOnClickListener(v -> startQrScan());
        LinearLayout.LayoutParams btnLp1 = new LinearLayout.LayoutParams(0, LinearLayout.LayoutParams.WRAP_CONTENT, 1f);
        btnLp1.rightMargin = dp(6);
        actions.addView(scanBtn, btnLp1);

        Button addBtn = new Button(this);
        addBtn.setText("+ 新建连接");
        addBtn.setOnClickListener(v -> showConnectionEditor(null, "", "", 5908, "", false, "", "", "direct", "", ""));
        LinearLayout.LayoutParams btnLp2 = new LinearLayout.LayoutParams(0, LinearLayout.LayoutParams.WRAP_CONTENT, 1f);
        btnLp2.rightMargin = dp(6);
        actions.addView(addBtn, btnLp2);

        Button relayBtn = new Button(this);
        relayBtn.setText("中继节点");
        relayBtn.setOnClickListener(v -> showRelayNodesManagerDialog());
        LinearLayout.LayoutParams btnLp3 = new LinearLayout.LayoutParams(0, LinearLayout.LayoutParams.WRAP_CONTENT, 1f);
        actions.addView(relayBtn, btnLp3);

        root.addView(actions);

        // Secondary tunnel row: Tailscale / Headscale + TCP Port Mapping
        LinearLayout tunnelActions = new LinearLayout(this);
        tunnelActions.setOrientation(LinearLayout.HORIZONTAL);
        LinearLayout.LayoutParams tunnelRowLp = new LinearLayout.LayoutParams(
                LinearLayout.LayoutParams.MATCH_PARENT, LinearLayout.LayoutParams.WRAP_CONTENT);
        tunnelRowLp.topMargin = dp(6);

        Button tailnetBtn = new Button(this);
        tailnetBtn.setText("Tailscale / Headscale");
        tailnetBtn.setAllCaps(false);
        tailnetBtn.setOnClickListener(v -> NetworkTunnelDialogs.showTailnetDialog(
                this, peerAddr -> showConnectionEditor(null, peerAddr, peerAddr, 5908, "", false, "", "", "direct", "", "")));
        LinearLayout.LayoutParams tnLp1 = new LinearLayout.LayoutParams(0, LinearLayout.LayoutParams.WRAP_CONTENT, 1f);
        tnLp1.rightMargin = dp(6);
        tunnelActions.addView(tailnetBtn, tnLp1);

        Button mappingBtn = new Button(this);
        mappingBtn.setText("TCP 端口映射");
        mappingBtn.setAllCaps(false);
        mappingBtn.setOnClickListener(v -> NetworkTunnelDialogs.showPortMappingDialog(this, store));
        LinearLayout.LayoutParams tnLp2 = new LinearLayout.LayoutParams(0, LinearLayout.LayoutParams.WRAP_CONTENT, 1f);
        tnLp2.rightMargin = dp(6);
        tunnelActions.addView(mappingBtn, tnLp2);

        Button updateBtn = new Button(this);
        updateBtn.setText("检查更新");
        updateBtn.setAllCaps(false);
        updateBtn.setOnClickListener(v -> AndroidUpdater.showUpdateDialog(this));
        LinearLayout.LayoutParams tnLp3 = new LinearLayout.LayoutParams(0, LinearLayout.LayoutParams.WRAP_CONTENT, 0.85f);
        tunnelActions.addView(updateBtn, tnLp3);

        root.addView(tunnelActions, tunnelRowLp);

        // Host Mode row: Share this Android device screen
        shareThisDeviceBtn = new Button(this);
        shareThisDeviceBtn.setAllCaps(false);
        shareThisDeviceBtn.setText(
                HostCaptureService.isSharingActive()
                        ? "● 正在共享本机屏幕（点击管理被控端）"
                        : "共享此安卓屏幕（作为被控端）");
        shareThisDeviceBtn.setOnClickListener(
                v -> startActivity(new Intent(this, HostSharingActivity.class)));
        LinearLayout.LayoutParams hostRowLp = new LinearLayout.LayoutParams(
                LinearLayout.LayoutParams.MATCH_PARENT, LinearLayout.LayoutParams.WRAP_CONTENT);
        hostRowLp.topMargin = dp(6);
        root.addView(shareThisDeviceBtn, hostRowLp);

        // Search input
        EditText searchInput = new EditText(this);
        searchInput.setHint("搜索设备名称或地址");
        searchInput.setSingleLine(true);
        searchInput.setBackground(cardBackground("#FFFFFF", dp(10)));
        searchInput.setPadding(dp(12), dp(10), dp(12), dp(10));
        LinearLayout.LayoutParams searchLp = new LinearLayout.LayoutParams(
                LinearLayout.LayoutParams.MATCH_PARENT, LinearLayout.LayoutParams.WRAP_CONTENT);
        searchLp.topMargin = dp(12);
        searchLp.bottomMargin = dp(14);
        searchInput.addTextChangedListener(new TextWatcher() {
            @Override
            public void beforeTextChanged(CharSequence s, int start, int count, int after) {}

            @Override
            public void onTextChanged(CharSequence s, int start, int before, int count) {}

            @Override
            public void afterTextChanged(Editable s) {
                searchQuery = s.toString().trim().toLowerCase();
                renderLists();
            }
        });
        root.addView(searchInput, searchLp);

        discoveredSection = new LinearLayout(this);
        discoveredSection.setOrientation(LinearLayout.VERTICAL);
        root.addView(discoveredSection);

        savedSection = new LinearLayout(this);
        savedSection.setOrientation(LinearLayout.VERTICAL);
        root.addView(savedSection);

        scroll.addView(root);
        setContentView(scroll);
    }

    @SuppressWarnings("deprecation")
    private void startQrScan() {
        Intent intent = new Intent(this, QrScannerActivity.class);
        startActivityForResult(intent, REQ_QR_SCAN);
    }

    @Override
    protected void onActivityResult(int requestCode, int resultCode, Intent data) {
        super.onActivityResult(requestCode, resultCode, data);
        if (requestCode == REQ_QR_SCAN && resultCode == RESULT_OK && data != null) {
            String address = data.getStringExtra(QrScannerActivity.EXTRA_ADDRESS);
            int port = data.getIntExtra(QrScannerActivity.EXTRA_PORT, 5908);
            String code = data.getStringExtra(QrScannerActivity.EXTRA_CODE);
            showConnectionEditor(null, address, address, port, code, false, "", "", "direct", "", "");
        }
    }

    private void renderLists() {
        discoveredSection.removeAllViews();
        if (!discoveredHosts.isEmpty()) {
            discoveredSection.addView(sectionHeader("局域网在线设备"));
            for (LanDiscovery.DiscoveredHost host : discoveredHosts) {
                DeviceRecord matched = store.matchDiscovered(host);
                discoveredSection.addView(buildDiscoveredCard(host, matched));
            }
        }

        savedSection.removeAllViews();
        savedSection.addView(sectionHeader("已保存的设备"));
        List<DeviceRecord> records = store.list();
        int shown = 0;
        for (DeviceRecord rec : records) {
            if (!searchQuery.isEmpty()
                    && !rec.displayTitle().toLowerCase().contains(searchQuery)
                    && !rec.address.toLowerCase().contains(searchQuery)) {
                continue;
            }
            savedSection.addView(buildSavedCard(rec));
            shown++;
        }
        if (shown == 0) {
            TextView empty = new TextView(this);
            empty.setText("暂无远程设备。点击上方「扫码连接」或「+ 新建连接」即可开始。");
            empty.setTextColor(Color.parseColor("#6E7D92"));
            empty.setTextSize(TypedValue.COMPLEX_UNIT_SP, 13);
            empty.setPadding(dp(4), dp(12), dp(4), dp(20));
            savedSection.addView(empty);
        }
    }

    private View buildDiscoveredCard(LanDiscovery.DiscoveredHost host, DeviceRecord matched) {
        LinearLayout card = new LinearLayout(this);
        card.setOrientation(LinearLayout.HORIZONTAL);
        card.setGravity(Gravity.CENTER_VERTICAL);
        card.setBackground(cardBackground("#FFFFFF", dp(12)));
        int p = dp(14);
        card.setPadding(p, p, p, p);
        LinearLayout.LayoutParams lp = new LinearLayout.LayoutParams(
                LinearLayout.LayoutParams.MATCH_PARENT, LinearLayout.LayoutParams.WRAP_CONTENT);
        lp.bottomMargin = dp(8);
        card.setLayoutParams(lp);

        LinearLayout info = new LinearLayout(this);
        info.setOrientation(LinearLayout.VERTICAL);

        TextView name = new TextView(this);
        name.setText(host.serviceName);
        name.setTextColor(Color.parseColor("#182232"));
        name.setTextSize(TypedValue.COMPLEX_UNIT_SP, 15);
        name.setTypeface(Typeface.DEFAULT_BOLD);
        info.addView(name);

        TextView ep = new TextView(this);
        ep.setText(host.endpointLabel());
        ep.setTextColor(Color.parseColor("#64748B"));
        ep.setTextSize(TypedValue.COMPLEX_UNIT_SP, 12);
        info.addView(ep);

        card.addView(info, new LinearLayout.LayoutParams(0, LinearLayout.LayoutParams.WRAP_CONTENT, 1f));

        Button action = new Button(this);
        action.setText(matched != null ? "直连" : "配对");
        action.setOnClickListener(v -> {
            if (matched != null) {
                store.updateEndpoint(matched.id, host.host, host.port);
                launchSession(matched);
            } else {
                showConnectionEditor(null, host.serviceName, host.host, host.port, "", false, "", host.deviceId, "direct", "", host.deviceId);
            }
        });
        card.addView(action);
        return card;
    }

    private View buildSavedCard(DeviceRecord rec) {
        LinearLayout card = new LinearLayout(this);
        card.setOrientation(LinearLayout.VERTICAL);
        card.setBackground(cardBackground("#FFFFFF", dp(12)));
        int p = dp(14);
        card.setPadding(p, p, p, p);
        LinearLayout.LayoutParams lp = new LinearLayout.LayoutParams(
                LinearLayout.LayoutParams.MATCH_PARENT, LinearLayout.LayoutParams.WRAP_CONTENT);
        lp.bottomMargin = dp(10);
        card.setLayoutParams(lp);

        LinearLayout topRow = new LinearLayout(this);
        topRow.setOrientation(LinearLayout.HORIZONTAL);
        topRow.setGravity(Gravity.CENTER_VERTICAL);

        LinearLayout info = new LinearLayout(this);
        info.setOrientation(LinearLayout.VERTICAL);

        TextView title = new TextView(this);
        title.setText(rec.displayTitle());
        title.setTextColor(Color.parseColor("#182232"));
        title.setTextSize(TypedValue.COMPLEX_UNIT_SP, 16);
        title.setTypeface(Typeface.DEFAULT_BOLD);
        info.addView(title);

        String sub = rec.endpointLabel() + (rec.tcpOnly ? " · 仅 TCP" : "");
        TextView endpoint = new TextView(this);
        endpoint.setText(sub);
        endpoint.setTextColor(Color.parseColor("#64748B"));
        endpoint.setTextSize(TypedValue.COMPLEX_UNIT_SP, 12);
        info.addView(endpoint);

        topRow.addView(info, new LinearLayout.LayoutParams(0, LinearLayout.LayoutParams.WRAP_CONTENT, 1f));

        Button connectBtn = new Button(this);
        connectBtn.setText("连接");
        connectBtn.setOnClickListener(v -> launchSession(rec));
        topRow.addView(connectBtn);

        card.addView(topRow);

        LinearLayout actions = new LinearLayout(this);
        actions.setOrientation(LinearLayout.HORIZONTAL);
        actions.setPadding(0, dp(8), 0, 0);

        if (!rec.wolMac.isEmpty()) {
            Button wolBtn = new Button(this);
            wolBtn.setText("网络唤醒");
            wolBtn.setTextSize(TypedValue.COMPLEX_UNIT_SP, 12);
            wolBtn.setOnClickListener(v -> triggerWakeOnLan(rec));
            actions.addView(wolBtn);
        }

        Button editBtn = new Button(this);
        editBtn.setText("编辑");
        editBtn.setTextSize(TypedValue.COMPLEX_UNIT_SP, 12);
        editBtn.setOnClickListener(v -> {
            String existingCode = store.secrets.loadPairingCode(rec.id);
            showConnectionEditor(
                    rec.id,
                    rec.name,
                    rec.address,
                    rec.port,
                    existingCode == null ? "" : existingCode,
                    rec.tcpOnly,
                    rec.wolMac,
                    rec.remoteDeviceId,
                    rec.relayStrategy,
                    rec.relayEndpoint,
                    rec.relayDeviceId.isEmpty() ? rec.remoteDeviceId : rec.relayDeviceId);
        });
        actions.addView(editBtn);

        Button delBtn = new Button(this);
        delBtn.setText("删除");
        delBtn.setTextSize(TypedValue.COMPLEX_UNIT_SP, 12);
        delBtn.setOnClickListener(v -> confirmDelete(rec));
        actions.addView(delBtn);

        card.addView(actions);
        return card;
    }

    private void launchSession(DeviceRecord rec) {
        String code = store.secrets.loadPairingCode(rec.id);
        if (code == null || code.isEmpty()) {
            Toast.makeText(this, "未找到安全配对码，请点击「编辑」重新填入或扫码导入", Toast.LENGTH_LONG).show();
            return;
        }
        Intent intent = new Intent(this, SessionActivity.class);
        intent.putExtra(SessionActivity.EXTRA_RECORD_ID, rec.id);
        startActivity(intent);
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
        new AlertDialog.Builder(this)
                .setTitle("删除设备")
                .setMessage("确认移除「" + rec.displayTitle() + "」及其安全存储中的配对码？")
                .setPositiveButton("删除", (d, w) -> {
                    store.remove(rec.id);
                    renderLists();
                })
                .setNegativeButton("取消", null)
                .show();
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
        ScrollView formScroll = new ScrollView(this);
        LinearLayout form = new LinearLayout(this);
        form.setOrientation(LinearLayout.VERTICAL);
        int pad = dp(18);
        form.setPadding(pad, dp(12), pad, dp(8));

        final EditText inviteField = new EditText(this);
        inviteField.setHint("粘贴 quietdesk:// 邀请串自动识别");
        inviteField.setSingleLine(true);
        form.addView(inviteField);

        final EditText nameField = new EditText(this);
        nameField.setHint("备注名称（选填）");
        nameField.setSingleLine(true);
        nameField.setText(initialName == null ? "" : initialName);
        form.addView(nameField);

        final EditText addressField = new EditText(this);
        addressField.setHint("IP / 域名 / tailscale:IP（仅中继可留空）");
        addressField.setSingleLine(true);
        addressField.setText(initialAddress == null ? "" : initialAddress);
        form.addView(addressField);

        final EditText portField = new EditText(this);
        portField.setHint("端口（默认 5908）");
        portField.setInputType(InputType.TYPE_CLASS_NUMBER);
        portField.setSingleLine(true);
        portField.setText(String.valueOf(initialPort > 0 ? initialPort : 5908));
        form.addView(portField);

        final EditText codeField = new EditText(this);
        codeField.setHint("64 位十六进制配对码");
        codeField.setInputType(InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_VARIATION_PASSWORD);
        codeField.setSingleLine(true);
        codeField.setText(initialCode == null ? "" : initialCode);
        form.addView(codeField);

        CheckBox showCodeBox = new CheckBox(this);
        showCodeBox.setText("显示配对码明文");
        showCodeBox.setOnCheckedChangeListener((btn, checked) -> codeField.setInputType(
                checked
                        ? (InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_VARIATION_VISIBLE_PASSWORD)
                        : (InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_VARIATION_PASSWORD)));
        form.addView(showCodeBox);

        final CheckBox tcpOnlyBox = new CheckBox(this);
        tcpOnlyBox.setText("仅使用 TCP（禁用 UDP 低延迟通道）");
        tcpOnlyBox.setChecked(initialTcpOnly);
        form.addView(tcpOnlyBox);

        // Self-hosted Relay & NAT hole-punching section
        final String[] strategies = new String[] {"direct", "automatic", "relay"};
        final String[] strategyLabels = new String[] {"选路：仅直连", "选路：自动（直连优先+中继回退）", "选路：仅中继（含打洞）"};
        final int[] selectedStrategyIdx = new int[] {
            "automatic".equals(initialRelayStrategy) ? 1 : ("relay".equals(initialRelayStrategy) ? 2 : 0)
        };
        final Button strategyBtn = new Button(this);
        strategyBtn.setText(strategyLabels[selectedStrategyIdx[0]]);
        form.addView(strategyBtn);

        final List<RelayNodeStore.RelayNode> configuredNodes = store.relays.list();
        String defaultRelayEp = (initialRelayEndpoint != null && !initialRelayEndpoint.isEmpty())
                ? initialRelayEndpoint
                : (configuredNodes.isEmpty() ? "" : configuredNodes.get(0).endpoint);
        final EditText relayEndpointField = new EditText(this);
        relayEndpointField.setHint("自建中继地址（tls://IP或域名:端口）");
        relayEndpointField.setSingleLine(true);
        relayEndpointField.setText(defaultRelayEp);
        form.addView(relayEndpointField);

        final Button pickRelayNodeBtn = new Button(this);
        pickRelayNodeBtn.setText("从已保存的中继节点选择…");
        pickRelayNodeBtn.setVisibility(configuredNodes.isEmpty() ? View.GONE : View.VISIBLE);
        pickRelayNodeBtn.setOnClickListener(v -> {
            String[] items = new String[configuredNodes.size()];
            for (int i = 0; i < configuredNodes.size(); i++) {
                items[i] = configuredNodes.get(i).displayTitle();
            }
            new AlertDialog.Builder(this)
                    .setTitle("选择中继节点")
                    .setItems(items, (d, which) -> relayEndpointField.setText(configuredNodes.get(which).endpoint))
                    .show();
        });
        form.addView(pickRelayNodeBtn);

        final EditText relayDeviceField = new EditText(this);
        relayDeviceField.setHint("远端中继设备 UUID（36 位）");
        relayDeviceField.setSingleLine(true);
        relayDeviceField.setText(initialRelayDeviceId == null ? "" : initialRelayDeviceId);
        form.addView(relayDeviceField);

        final Runnable syncRelayVisibility = () -> {
            boolean showRelay = selectedStrategyIdx[0] != 0;
            relayEndpointField.setVisibility(showRelay ? View.VISIBLE : View.GONE);
            pickRelayNodeBtn.setVisibility(showRelay && !configuredNodes.isEmpty() ? View.VISIBLE : View.GONE);
            relayDeviceField.setVisibility(showRelay ? View.VISIBLE : View.GONE);
        };
        syncRelayVisibility.run();

        strategyBtn.setOnClickListener(v -> new AlertDialog.Builder(this)
                .setTitle("选择连接选路方式")
                .setSingleChoiceItems(strategyLabels, selectedStrategyIdx[0], (d, which) -> {
                    selectedStrategyIdx[0] = which;
                    strategyBtn.setText(strategyLabels[which]);
                    syncRelayVisibility.run();
                    d.dismiss();
                })
                .show());

        final EditText wolField = new EditText(this);
        wolField.setHint("局域网唤醒网卡 MAC（选填，如 AA:BB:CC:DD:EE:FF）");
        wolField.setSingleLine(true);
        wolField.setText(initialWolMac == null ? "" : initialWolMac);
        form.addView(wolField);

        inviteField.addTextChangedListener(new TextWatcher() {
            @Override
            public void beforeTextChanged(CharSequence s, int start, int count, int after) {}

            @Override
            public void onTextChanged(CharSequence s, int start, int before, int count) {}

            @Override
            public void afterTextChanged(Editable s) {
                try {
                    JSONObject parsed = new JSONObject(NativeBridge.parseInvitation(s.toString()));
                    if (parsed.optBoolean("ok")) {
                        String addr = parsed.getString("address");
                        addressField.setText(addr);
                        portField.setText(String.valueOf(parsed.getInt("port")));
                        codeField.setText(parsed.getString("code"));
                        if (nameField.getText().toString().trim().isEmpty()) {
                            nameField.setText(addr);
                        }
                    }
                } catch (Exception ignored) {
                }
            }
        });

        formScroll.addView(form);

        AlertDialog dialog = new AlertDialog.Builder(this)
                .setTitle(editingId == null ? "新建远程连接" : "编辑远程连接")
                .setView(formScroll)
                .setPositiveButton("保存并连接", null)
                .setNegativeButton("取消", null)
                .create();

        dialog.setOnShowListener(d -> dialog.getButton(AlertDialog.BUTTON_POSITIVE).setOnClickListener(v -> {
            try {
                String rawPort = portField.getText().toString().trim();
                int parsedPort = rawPort.isEmpty() ? 5908 : Integer.parseInt(rawPort);
                DeviceRecord saved = store.upsert(
                        editingId,
                        nameField.getText().toString(),
                        addressField.getText().toString(),
                        parsedPort,
                        codeField.getText().toString(),
                        tcpOnlyBox.isChecked(),
                        wolField.getText().toString(),
                        remoteDeviceId,
                        strategies[selectedStrategyIdx[0]],
                        relayEndpointField.getText().toString(),
                        relayDeviceField.getText().toString());
                dialog.dismiss();
                renderLists();
                launchSession(saved);
            } catch (NumberFormatException nfe) {
                Toast.makeText(this, "端口号格式无效", Toast.LENGTH_SHORT).show();
            } catch (Exception e) {
                Toast.makeText(this, e.getMessage(), Toast.LENGTH_LONG).show();
            }
        }));
        dialog.show();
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

        new AlertDialog.Builder(this)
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
        String[] ops = new String[] {"测速与鉴权验活", "编辑节点与证书固定", "删除该中继节点"};
        new AlertDialog.Builder(this)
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
                .setNegativeButton("返回", null)
                .show();
    }

    private void inspectRelayNodeAsync(final RelayNodeStore.RelayNode node) {
        final String ak = store.relays.loadAccessKey(node.endpoint);
        if (ak == null || ak.isEmpty()) {
            Toast.makeText(this, "未找到该中继节点的接入密钥", Toast.LENGTH_SHORT).show();
            return;
        }
        Toast.makeText(this, "正在检测中继节点…", Toast.LENGTH_SHORT).show();
        new Thread(() -> {
            try {
                JSONObject req = new JSONObject();
                req.put("endpoint", node.endpoint);
                req.put("accessKey", ak);
                if (!node.pinnedCertBase64.isEmpty()) {
                    req.put("pinnedCert", node.pinnedCertBase64);
                }
                JSONObject res = new JSONObject(NativeBridge.relayInspectNode(req.toString()));
                if (res.optBoolean("ok")) {
                    double ms = res.optDouble("latencyMs", 0.0);
                    String ver = res.optString("serverVersion", "旧版");
                    JSONArray caps = res.optJSONArray("capabilities");
                    String capStr = caps != null ? caps.toString() : "[]";
                    runOnUiThread(() -> new AlertDialog.Builder(this)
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
        assistBtn.setOnClickListener(v -> new AlertDialog.Builder(this)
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
                        runOnUiThread(() -> new AlertDialog.Builder(this)
                                .setTitle("核对并固定节点证书")
                                .setMessage("请与服务端证书指纹核对：\n\n" + fp)
                                .setPositiveButton("确认信任此证书", (d2, w2) -> {
                                    pinnedDerB64[0] = der;
                                    pinnedFp[0] = fp;
                                    fingerprintView.setText("已固定叶证书 SHA-256：\n" + fp);
                                })
                                .setNegativeButton("取消", null)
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

        AlertDialog dialog = new AlertDialog.Builder(this)
                .setTitle(existing == null ? "添加中继节点" : "编辑中继节点")
                .setView(scroll)
                .setPositiveButton("保存", null)
                .setNegativeButton("取消", null)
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

    private TextView sectionHeader(String text) {
        TextView tv = new TextView(this);
        tv.setText(text);
        tv.setTextColor(Color.parseColor("#475569"));
        tv.setTextSize(TypedValue.COMPLEX_UNIT_SP, 13);
        tv.setTypeface(Typeface.DEFAULT_BOLD);
        tv.setPadding(dp(2), dp(8), dp(2), dp(8));
        return tv;
    }

    private GradientDrawable cardBackground(String hexColor, int radiusPx) {
        GradientDrawable d = new GradientDrawable();
        d.setColor(Color.parseColor(hexColor));
        d.setCornerRadius(radiusPx);
        d.setStroke(dp(1), Color.parseColor("#E2E8F0"));
        return d;
    }

    private int dp(int value) {
        return Math.round(TypedValue.applyDimension(
                TypedValue.COMPLEX_UNIT_DIP, value, getResources().getDisplayMetrics()));
    }
}
