package local.quietdesk.mobile.account;

import android.app.Activity;
import android.content.Context;
import android.content.Intent;
import android.graphics.Color;
import android.graphics.drawable.GradientDrawable;
import android.os.Bundle;
import android.view.Gravity;
import android.view.View;
import android.widget.Button;
import android.widget.LinearLayout;
import android.widget.ScrollView;
import android.widget.TextView;
import android.widget.Toast;
import java.util.Locale;
import local.quietdesk.mobile.AppLanguage;
import local.quietdesk.mobile.MobileUi;
import local.quietdesk.mobile.MobileUi.Icon;
import local.quietdesk.mobile.R;
import local.quietdesk.mobile.files.AccountFilesActivity;
import local.quietdesk.mobile.session.SessionActivity;
import org.json.JSONObject;

/** Keeps the native activity back stack intact while a desktop or file session is open. */
public final class DeviceDetailsActivity extends Activity {
    private MobileUi ui;
    private LinearLayout content;
    private TextView heading;
    private DeviceRoute route;
    private String savedRecord;
    private boolean more;
    private boolean applicationOnly;
    private DeviceDirectory directory;
    private SiteWake wake;
    private WindowsBootCheck boot;
    private final Runnable expiry = this::render;
    private boolean resumed;
    private final AccountManager.Listener updates = (state, error) -> {
        directory.reconcile(state);
        wake.reconcile(state);
        render();
    };

    public static void open(Activity activity, DeviceRoute route, String record, boolean applicationOnly) {
        Intent intent = route.put(new Intent(activity, DeviceDetailsActivity.class));
        intent.putExtra(SessionActivity.EXTRA_RECORD_ID, record);
        intent.putExtra(SessionActivity.EXTRA_APPLICATION_ONLY, applicationOnly);
        activity.startActivity(intent);
        activity.overridePendingTransition(R.anim.qd_route_in, R.anim.qd_route_hold);
    }

    @Override protected void attachBaseContext(Context base) {
        super.attachBaseContext(AppLanguage.wrap(base));
    }

    @Override protected void onCreate(Bundle state) {
        super.onCreate(state);
        ui = new MobileUi(this);
        route = DeviceRoute.read(getIntent());
        more = getIntent().getBooleanExtra("more", false);
        applicationOnly = state == null ? getIntent().getBooleanExtra(SessionActivity.EXTRA_APPLICATION_ONLY, false)
                : state.getBoolean(SessionActivity.EXTRA_APPLICATION_ONLY);
        savedRecord = getIntent().getStringExtra(SessionActivity.EXTRA_RECORD_ID);
        directory = new DeviceDirectory(this, this::render);
        wake = new SiteWake(this);
        boot = new WindowsBootCheck(route, AccountManager.get(this), this::render);
        LinearLayout root = ui.vertical();
        root.setBackgroundColor(ui.page);
        LinearLayout header = ui.horizontal();
        View back = ui.iconButton(Icon.BACK, "返回");
        back.setOnClickListener(v -> finish());
        header.addView(back, new LinearLayout.LayoutParams(ui.dp(52), ui.dp(52)));
        heading = ui.text("", 20, ui.text, true);
        heading.setAccessibilityHeading(true);
        heading.setMaxLines(2);
        heading.setEllipsize(android.text.TextUtils.TruncateAt.END);
        header.addView(heading, new LinearLayout.LayoutParams(0, -2, 1));
        header.addView(ui.applicationOnlySwitch(applicationOnly, enabled -> {
            applicationOnly = enabled;
            render();
        }));
        root.addView(header);
        ScrollView scroll = new ScrollView(this);
        content = ui.vertical();
        int side = Math.max(ui.dp(16), (getResources().getDisplayMetrics().widthPixels - ui.dp(610)) / 2);
        content.setPadding(side, ui.dp(10), side, ui.dp(24));
        scroll.addView(content);
        root.addView(scroll, new LinearLayout.LayoutParams(-1, 0, 1));
        setContentView(root);
        ui.applySystemInsets(root, ui.page, ui.page);
    }

    @Override protected void onSaveInstanceState(Bundle state) {
        super.onSaveInstanceState(state);
        state.putBoolean(SessionActivity.EXTRA_APPLICATION_ONLY, applicationOnly);
    }

    @Override protected void onStart() {
        super.onStart();
        AccountManager.get(this).addListener(updates);
    }

    @Override protected void onResume() {
        super.onResume();
        resumed = true;
        wake.resume(AccountManager.get(this).state());
        render();
    }

    @Override protected void onPause() {
        resumed = false;
        content.removeCallbacks(expiry);
        boot.stop();
        wake.stop();
        super.onPause();
    }

    @Override protected void onStop() {
        AccountManager.get(this).removeListener(updates);
        directory.stop();
        super.onStop();
    }

    private JSONObject current() {
        return route.resolve(AccountManager.get(this).state());
    }

    private String name(JSONObject peer) {
        return directory.title(route.uuid(), peer.optString("name"));
    }

    private void render() {
        if (isFinishing() || !resumed) return;
        content.removeCallbacks(expiry);
        WindowsBootCheck.Status service = boot.reconcile();
        JSONObject peer = current();
        content.removeAllViews();
        heading.setText(more ? "更多工具" : peer == null ? "设备详情" : name(peer));
        if (peer == null) {
            content.addView(ui.text("设备目录已更新，请返回列表重新选择设备。", 15, ui.muted, false));
            return;
        }
        boolean available = DeviceRoute.available(peer);
        boolean online = peer.optBoolean("online");
        String status = (online ? "● 在线  ·  " : "○ ") + AccountActivity.deviceStatus(peer);
        long now = System.currentTimeMillis();
        long expires = WindowsBootCheck.expires(peer, now / 1000);
        if (expires > 0) {
            status = online ? status + "  ·  开机服务在线" : "开机服务在线  ·  桌面离线";
            content.postDelayed(expiry, Math.max(1, expires * 1000 - now));
        }
        content.addView(ui.text(status, 15, online ? ui.success : ui.muted, true));
        String connectTitle = applicationOnly ? getString(R.string.remote_apps_choose) : "进入桌面";
        if (!more) {
            Button desktop = ui.button(available ? connectTitle + "  ›" : AccountActivity.deviceStatus(peer), true);
            desktop.setTextSize(18);
            desktop.setCompoundDrawablesWithIntrinsicBounds(null, ui.icon(Icon.MONITOR, 62, Color.WHITE), null, null);
            desktop.setCompoundDrawablePadding(ui.dp(14));
            GradientDrawable cover = new GradientDrawable(GradientDrawable.Orientation.TL_BR,
                    new int[] {0xFF358DB8, MobileUi.BLUE, 0xFF172956});
            cover.setCornerRadius(ui.dp(18));
            desktop.setBackground(new android.graphics.drawable.RippleDrawable(
                    android.content.res.ColorStateList.valueOf(0x55FFFFFF), cover, null));
            desktop.setMinimumHeight(ui.dp(192));
            desktop.setEnabled(available);
            desktop.setAlpha(available ? 1 : .66f);
            desktop.setOnClickListener(v -> startDesktop(false));
            add(desktop);
            LinearLayout tools = getResources().getConfiguration().fontScale > 1.3f ? ui.vertical() : ui.horizontal();
            tools.setBackground(ui.background(ui.surface, 16, ui.line));
            tool(tools, "文件传输", Icon.SHARE, available, this::openFiles);
            tool(tools, "观看模式", Icon.EYE, available, () -> startDesktop(true));
            tool(tools, "更多", Icon.MORE, true, () -> {
                startActivity(new Intent(getIntent()).putExtra("more", true)
                        .putExtra(SessionActivity.EXTRA_APPLICATION_ONLY, applicationOnly));
                overridePendingTransition(R.anim.qd_route_in, R.anim.qd_route_hold);
            });
            add(tools);
            LinearLayout facts = ui.vertical();
            facts.setBackground(ui.background(ui.surface, 16, ui.line));
            facts.setPadding(ui.dp(16), ui.dp(10), ui.dp(16), ui.dp(10));
            fact(facts, "设备 ID", AccountActivity.formatDeviceId(route.nid()));
            fact(facts, "平台", platform(peer));
            fact(facts, "型号", peer.optString("model"));
            fact(facts, "版本", peer.optString("appVersion"));
            fact(facts, "地址簿", directory.details("personal", route.uuid()));
            add(facts);
        } else {
            action(connectTitle, available, () -> startDesktop(false));
            action("观看模式", available, () -> startDesktop(true));
            action("文件传输", available, this::openFiles);
            if (service != null) {
                action(service == WindowsBootCheck.Status.WAITING ? "正在检查开机服务… 取消等待" : "检查开机服务", true, boot::toggle);
                String result = switch (service) {
                    case WAITING -> "正在等待 Windows 服务签名回应，最多 45 秒。此检查不会开启共享。";
                    case RESPONDED -> "开机服务已响应。进入桌面仍需可用的屏幕共享和单独授权。";
                    case FAILED -> "未确认开机服务响应。请检查 Windows 受管版和账号连接。";
                    default -> "";
                };
                if (!result.isEmpty()) add(ui.text(result, 14, ui.muted, false));
            }
            if (wake.available(peer)) action("唤醒与站点", true, () -> {
                JSONObject live = current();
                if (live != null) wake.open(ui, live);
            });
            if (directory.available()) action("编辑设备资料", true, () -> {
                JSONObject live = current();
                if (live != null) directory.openDevice(ui, live, null);
            });
        }
    }

    public static String platform(JSONObject peer) {
        return switch (peer.optString("platform").toLowerCase(Locale.ROOT)) {
            case "macos", "darwin" -> "macOS";
            case "windows" -> "Windows";
            case "android" -> "Android";
            case "ios" -> "iOS";
            default -> peer.optString("platform");
        };
    }

    private void startDesktop(boolean viewOnly) {
        JSONObject peer = current();
        if (!DeviceRoute.available(peer)) { unavailable(); return; }
        SessionActivity.launchDevice(this, route, name(peer), savedRecord, viewOnly, applicationOnly);
    }

    private void openFiles() {
        JSONObject peer = current();
        if (!DeviceRoute.available(peer)) { unavailable(); return; }
        AccountFilesActivity.open(this, route, name(peer));
    }

    private void unavailable() {
        Toast.makeText(this, "设备状态已变化，请刷新后重试。", Toast.LENGTH_SHORT).show();
        render();
    }

    private void add(View view) {
        LinearLayout.LayoutParams params = new LinearLayout.LayoutParams(-1, -2);
        params.topMargin = ui.dp(14);
        content.addView(view, params);
    }

    private void fact(LinearLayout parent, String label, String value) {
        if (value.isEmpty()) return;
        LinearLayout row = ui.horizontal();
        row.setPadding(0, ui.dp(6), 0, ui.dp(6));
        row.addView(ui.text(label, 14, ui.muted, false));
        TextView detail = ui.text(value, 14, ui.text, true);
        detail.setGravity(Gravity.END);
        detail.setPadding(ui.dp(12), 0, 0, 0);
        row.addView(detail, new LinearLayout.LayoutParams(0, -2, 1));
        parent.addView(row);
    }

    private void action(String label, boolean enabled, Runnable click) {
        Button button = ui.button(label, false);
        button.setEnabled(enabled);
        button.setAlpha(enabled ? 1 : .5f);
        button.setOnClickListener(v -> click.run());
        add(button);
    }

    private void tool(LinearLayout row, String label, Icon icon, boolean enabled, Runnable click) {
        Button button = ui.button(label, false);
        button.setBackground(ui.ripple(Color.TRANSPARENT, 14, Color.TRANSPARENT));
        button.setCompoundDrawablesWithIntrinsicBounds(null, ui.icon(icon, 22, ui.brand), null, null);
        button.setCompoundDrawablePadding(ui.dp(7));
        button.setMinimumHeight(ui.dp(78));
        button.setEnabled(enabled);
        button.setAlpha(enabled ? 1 : .5f);
        button.setOnClickListener(v -> click.run());
        row.addView(button, row.getOrientation() == LinearLayout.VERTICAL ? new LinearLayout.LayoutParams(-1, -2)
                : new LinearLayout.LayoutParams(0, -2, 1));
    }
}
