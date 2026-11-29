package local.quietdesk.mobile.update;

import android.app.Activity;
import android.app.AlertDialog;
import android.app.PendingIntent;
import android.content.Context;
import android.content.Intent;
import android.content.SharedPreferences;
import android.content.pm.PackageInfo;
import android.content.pm.PackageInstaller;
import android.content.pm.PackageManager;
import android.graphics.Color;
import android.net.Uri;
import android.os.Build;
import android.os.SystemClock;
import android.provider.Settings;
import android.util.TypedValue;
import android.widget.Button;
import android.widget.CheckBox;
import android.widget.LinearLayout;
import android.widget.ScrollView;
import android.widget.TextView;
import android.widget.Toast;
import java.io.ByteArrayOutputStream;
import java.io.File;
import java.io.FileInputStream;
import java.io.FileOutputStream;
import java.io.InputStream;
import java.io.OutputStream;
import java.net.HttpURLConnection;
import java.net.URL;
import java.nio.charset.StandardCharsets;
import java.util.Locale;
import javax.net.ssl.HttpsURLConnection;
import local.quietdesk.mobile.core.NativeBridge;
import local.quietdesk.mobile.host.HostCaptureService;
import local.quietdesk.mobile.session.SessionActivity;
import org.json.JSONObject;

/**
 * Ed25519-verified in-app updater for QuietDesk Android (`QuietDesk-android-update.json`).
 * Verifies domain-separated signatures and exact SHA-256 digests via `quietdesk-core`, and
 * stages upgrades through `PackageInstaller.Session` strictly when no remote session is active.
 */
public final class AndroidUpdater {
    private static final String PREFS = "quietdesk_updater_prefs";
    private static final String KEY_AUTO_CHECK = "auto_check_enabled";
    private static final String KEY_LAST_CHECK_MS = "last_check_epoch_ms";
    private static final String KEY_LAST_FAIL_MS = "last_fail_epoch_ms";
    private static final String KEY_SKIPPED_VERSION = "skipped_version";

    private static final String FEED_URL =
            "https://github.com/nXiaoK/QuietDesk/releases/latest/download/QuietDesk-android-update.json";
    private static final int MAX_ENVELOPE_BYTES = 64 * 1024;
    private static final long MAX_APK_BYTES = 64L * 1024L * 1024L;
    private static final long DAILY_MS = 24L * 60L * 60L * 1000L;
    private static final long FAIL_RETRY_MS = 60L * 60L * 1000L;
    private static final long POST_SESSION_COOLDOWN_MS = 10_000L;

    private static final long PROCESS_LAUNCH_ELAPSED_MS = SystemClock.elapsedRealtime();

    private AndroidUpdater() {}

    public static void maybeAutoCheckWhenIdle(Activity activity) {
        if (!isIdleForUpdate()) {
            return;
        }
        if (SystemClock.elapsedRealtime() - PROCESS_LAUNCH_ELAPSED_MS < 120_000L) {
            return;
        }
        SharedPreferences prefs = activity.getSharedPreferences(PREFS, Context.MODE_PRIVATE);
        if (!prefs.getBoolean(KEY_AUTO_CHECK, true)) {
            return;
        }
        long now = System.currentTimeMillis();
        long lastFail = prefs.getLong(KEY_LAST_FAIL_MS, 0L);
        if (lastFail > 0 && (now - lastFail) < FAIL_RETRY_MS) {
            return;
        }
        long lastCheck = prefs.getLong(KEY_LAST_CHECK_MS, 0L);
        if (lastCheck > 0 && (now - lastCheck) < DAILY_MS) {
            return;
        }
        new Thread(() -> checkInternal(activity, false, null)).start();
    }

    public static void showUpdateDialog(Activity activity) {
        SharedPreferences prefs = activity.getSharedPreferences(PREFS, Context.MODE_PRIVATE);
        String[] verAndBuild = readInstalledVersion(activity);

        ScrollView scroll = new ScrollView(activity);
        LinearLayout root = new LinearLayout(activity);
        root.setOrientation(LinearLayout.VERTICAL);
        int pad = dp(activity, 16);
        root.setPadding(pad, pad, pad, pad);

        TextView currentView = new TextView(activity);
        currentView.setText("当前已安装版本：" + verAndBuild[0] + " (Build " + verAndBuild[1] + " · ABI " + primaryAbi() + ")");
        currentView.setTextSize(TypedValue.COMPLEX_UNIT_SP, 14);
        root.addView(currentView);

        CheckBox autoCheck = new CheckBox(activity);
        autoCheck.setText("空闲时每日自动检查新版（远控进行中绝不弹窗或下载）");
        autoCheck.setChecked(prefs.getBoolean(KEY_AUTO_CHECK, true));
        autoCheck.setOnCheckedChangeListener((b, on) -> prefs.edit().putBoolean(KEY_AUTO_CHECK, on).apply());
        root.addView(autoCheck);

        TextView statusView = new TextView(activity);
        statusView.setText("点击「立即检查」获取 GitHub Releases 最新签名更新清单。");
        statusView.setTextColor(Color.parseColor("#5B6B82"));
        statusView.setPadding(0, dp(activity, 10), 0, dp(activity, 8));
        root.addView(statusView);

        LinearLayout actionBox = new LinearLayout(activity);
        actionBox.setOrientation(LinearLayout.VERTICAL);
        root.addView(actionBox);

        scroll.addView(root);
        AlertDialog dialog = new AlertDialog.Builder(activity)
                .setTitle("检查软件更新")
                .setView(scroll)
                .setNeutralButton("立即检查", null)
                .setPositiveButton("关闭", null)
                .create();

        dialog.setOnShowListener(d -> {
            Button checkBtn = dialog.getButton(AlertDialog.BUTTON_NEUTRAL);
            if (checkBtn != null) {
                checkBtn.setOnClickListener(v -> {
                    statusView.setText("正在连接 GitHub 并校验 Ed25519 签名清单…");
                    actionBox.removeAllViews();
                    new Thread(() -> checkInternal(activity, true, new UiSink() {
                        @Override
                        public void onStatus(String message, int color) {
                            activity.runOnUiThread(() -> {
                                statusView.setText(message);
                                statusView.setTextColor(color);
                            });
                        }

                        @Override
                        public void onAvailable(JSONObject info) {
                            activity.runOnUiThread(() -> renderAvailableActions(activity, prefs, statusView, actionBox, info));
                        }
                    })).start();
                });
            }
        });
        dialog.show();
    }

    private interface UiSink {
        void onStatus(String message, int color);

        void onAvailable(JSONObject verifiedInfo);
    }

    private static void checkInternal(Activity activity, boolean manual, UiSink sink) {
        SharedPreferences prefs = activity.getSharedPreferences(PREFS, Context.MODE_PRIVATE);
        String[] verAndBuild = readInstalledVersion(activity);
        try {
            byte[] rawEnvelope = httpsDownloadBounded(FEED_URL, MAX_ENVELOPE_BYTES, null);
            JSONObject verifyReq = new JSONObject();
            verifyReq.put("envelopeJson", new String(rawEnvelope, StandardCharsets.UTF_8));
            verifyReq.put("currentVersion", verAndBuild[0]);
            verifyReq.put("currentBuild", Long.parseLong(verAndBuild[1]));
            verifyReq.put("sdkInt", Build.VERSION.SDK_INT);
            verifyReq.put("abi", primaryAbi());
            verifyReq.put("packageName", activity.getPackageName());

            JSONObject res = new JSONObject(NativeBridge.verifyAndroidUpdate(verifyReq.toString()));
            if (!res.optBoolean("ok", false)) {
                prefs.edit().putLong(KEY_LAST_FAIL_MS, System.currentTimeMillis()).apply();
                if (sink != null) {
                    sink.onStatus("更新校验失败：" + res.optString("error", "未知错误"), Color.parseColor("#C92A2A"));
                }
                return;
            }
            prefs.edit()
                    .putLong(KEY_LAST_CHECK_MS, System.currentTimeMillis())
                    .putLong(KEY_LAST_FAIL_MS, 0L)
                    .apply();

            String availability = res.optString("availability", "upToDate");
            if ("upToDate".equals(availability)) {
                if (sink != null) {
                    sink.onStatus("当前已是最新版本（" + verAndBuild[0] + "）", Color.parseColor("#1B873F"));
                }
                return;
            }
            if ("requiresNewerAndroid".equals(availability)) {
                if (sink != null) {
                    sink.onStatus(
                            "新版本需要 Android API " + res.optInt("minimumSdkInt", 29) + " 或更高系统",
                            Color.parseColor("#C26B00"));
                }
                return;
            }
            if ("manualRequired".equals(availability)) {
                String notesUrl = res.optString("releaseNotesURL", "");
                if (sink != null) {
                    sink.onStatus("发现新版格式清单，请前往 GitHub 发布页手动下载升级", Color.parseColor("#C26B00"));
                } else if (manual && !notesUrl.isEmpty()) {
                    activity.runOnUiThread(() -> activity.startActivity(new Intent(Intent.ACTION_VIEW, Uri.parse(notesUrl))));
                }
                return;
            }

            String newVer = res.optString("version", "");
            String skipped = prefs.getString(KEY_SKIPPED_VERSION, "");
            if (!manual && newVer.equals(skipped)) {
                return;
            }
            if (sink != null) {
                sink.onAvailable(res);
            } else if (isIdleForUpdate()) {
                activity.runOnUiThread(() -> promptIdleUpdateFound(activity, prefs, res));
            }
        } catch (Exception e) {
            prefs.edit().putLong(KEY_LAST_FAIL_MS, System.currentTimeMillis()).apply();
            if (sink != null) {
                sink.onStatus("检查更新失败：" + e.getMessage(), Color.parseColor("#C92A2A"));
            }
        }
    }

    private static void renderAvailableActions(
            Activity activity,
            SharedPreferences prefs,
            TextView statusView,
            LinearLayout actionBox,
            JSONObject info) {
        String ver = info.optString("version");
        long build = info.optLong("build");
        long size = info.optLong("size");
        String sha256 = info.optString("sha256");
        String notes = info.optString("notes", "");
        String url = info.optString("url");
        String notesUrl = info.optString("releaseNotesURL");

        String summary = String.format(
                Locale.US,
                "发现新版本 %s (Build %d · %.2f MiB)\nSHA-256: %s%s",
                ver,
                build,
                size / (1024.0 * 1024.0),
                sha256,
                notes.isEmpty() ? "" : ("\n\n" + notes));
        statusView.setText(summary);
        statusView.setTextColor(Color.parseColor("#182232"));

        actionBox.removeAllViews();
        Button installBtn = new Button(activity);
        installBtn.setText("下载校验并安装更新");
        installBtn.setOnClickListener(v -> downloadAndInstallApk(activity, url, size, sha256, statusView, installBtn));
        actionBox.addView(installBtn);

        if (!notesUrl.isEmpty()) {
            Button webBtn = new Button(activity);
            webBtn.setText("查看 GitHub 发布页");
            webBtn.setOnClickListener(v -> activity.startActivity(new Intent(Intent.ACTION_VIEW, Uri.parse(notesUrl))));
            actionBox.addView(webBtn);
        }

        Button skipBtn = new Button(activity);
        skipBtn.setText("跳过此版本");
        skipBtn.setOnClickListener(v -> {
            prefs.edit().putString(KEY_SKIPPED_VERSION, ver).apply();
            Toast.makeText(activity, "已跳过版本 " + ver, Toast.LENGTH_SHORT).show();
        });
        actionBox.addView(skipBtn);
    }

    private static void promptIdleUpdateFound(Activity activity, SharedPreferences prefs, JSONObject info) {
        if (activity.isFinishing() || !isIdleForUpdate()) {
            return;
        }
        String ver = info.optString("version");
        String notes = info.optString("notes", "");
        new AlertDialog.Builder(activity)
                .setTitle("发现 QuietDesk 新版本 " + ver)
                .setMessage(notes.isEmpty() ? "已通过内置 Ed25519 签名验证，是否打开更新面板下载升级？" : notes)
                .setNegativeButton("跳过此版", (d, w) -> prefs.edit().putString(KEY_SKIPPED_VERSION, ver).apply())
                .setNeutralButton("稍后", null)
                .setPositiveButton("查看更新", (d, w) -> showUpdateDialog(activity))
                .show();
    }

    private static void downloadAndInstallApk(
            Activity activity,
            String apkUrl,
            long expectedSize,
            String expectedSha256,
            TextView statusView,
            Button triggerBtn) {
        if (!isIdleForUpdate()) {
            Toast.makeText(activity, "当前远程会话正在运行或刚结束，请稍后再升级", Toast.LENGTH_LONG).show();
            return;
        }
        if (!activity.getPackageManager().canRequestPackageInstalls()) {
            Intent permIntent = new Intent(
                    Settings.ACTION_MANAGE_UNKNOWN_APP_SOURCES,
                    Uri.parse("package:" + activity.getPackageName()));
            Toast.makeText(activity, "请先授予「允许安装应用内更新」权限后再点击升级", Toast.LENGTH_LONG).show();
            activity.startActivity(permIntent);
            return;
        }

        triggerBtn.setEnabled(false);
        statusView.setText("正在通过 HTTPS 下载新版 APK…");
        new Thread(() -> {
            File dir = new File(activity.getCacheDir(), "updates");
            //noinspection ResultOfMethodCallIgnored
            dir.mkdirs();
            File stagedApk = new File(dir, "QuietDesk-verified.apk");
            try {
                httpsDownloadToFile(apkUrl, stagedApk, expectedSize, downloaded -> {
                    int pct = expectedSize > 0 ? (int) ((downloaded * 100L) / expectedSize) : 0;
                    activity.runOnUiThread(() -> statusView.setText("正在下载 APK：" + pct + "%"));
                });

                JSONObject verifyFileReq = new JSONObject();
                verifyFileReq.put("filePath", stagedApk.getAbsolutePath());
                verifyFileReq.put("expectedSize", expectedSize);
                verifyFileReq.put("expectedSha256", expectedSha256);
                JSONObject verifyRes = new JSONObject(NativeBridge.verifyApkFile(verifyFileReq.toString()));
                if (!verifyRes.optBoolean("ok", false)) {
                    //noinspection ResultOfMethodCallIgnored
                    stagedApk.delete();
                    throw new IllegalStateException(verifyRes.optString("error", "APK SHA-256 校验失败"));
                }

                if (!isIdleForUpdate()) {
                    throw new IllegalStateException("检测到远程控制会话已启动，已暂缓安装更新");
                }
                commitPackageInstallerSession(activity, stagedApk, expectedSize);
                activity.runOnUiThread(() -> {
                    statusView.setText("SHA-256 校验通过，已拉起系统安装器确认升级。");
                    triggerBtn.setEnabled(true);
                });
            } catch (Exception e) {
                //noinspection ResultOfMethodCallIgnored
                stagedApk.delete();
                activity.runOnUiThread(() -> {
                    statusView.setText("更新下载或校验失败：" + e.getMessage());
                    statusView.setTextColor(Color.parseColor("#C92A2A"));
                    triggerBtn.setEnabled(true);
                });
            }
        }).start();
    }

    private static void commitPackageInstallerSession(Context context, File verifiedApk, long exactBytes) throws Exception {
        PackageInstaller installer = context.getPackageManager().getPackageInstaller();
        PackageInstaller.SessionParams params =
                new PackageInstaller.SessionParams(PackageInstaller.SessionParams.MODE_FULL_INSTALL);
        params.setAppPackageName(context.getPackageName());
        params.setSize(exactBytes);

        int sessionId = installer.createSession(params);
        try (PackageInstaller.Session session = installer.openSession(sessionId)) {
            try (InputStream in = new FileInputStream(verifiedApk);
                 OutputStream out = session.openWrite("QuietDesk-base.apk", 0, exactBytes)) {
                byte[] buf = new byte[64 * 1024];
                int n;
                while ((n = in.read(buf)) > 0) {
                    out.write(buf, 0, n);
                }
                session.fsync(out);
            }
            Intent callbackIntent = new Intent(context, UpdateInstallReceiver.class);
            callbackIntent.setPackage(context.getPackageName());
            int flags = PendingIntent.FLAG_UPDATE_CURRENT;
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.S) {
                flags |= PendingIntent.FLAG_MUTABLE;
            }
            PendingIntent pi = PendingIntent.getBroadcast(context, sessionId, callbackIntent, flags);
            session.commit(pi.getIntentSender());
        } catch (Exception e) {
            try {
                installer.abandonSession(sessionId);
            } catch (Exception ignored) {
            }
            throw e;
        }
    }

    private interface ProgressListener {
        void onProgress(long bytesRead);
    }

    private static byte[] httpsDownloadBounded(String rawUrl, int maxBytes, ProgressListener listener) throws Exception {
        HttpURLConnection conn = openSafeHttpsWithRedirects(rawUrl);
        try (InputStream in = conn.getInputStream();
             ByteArrayOutputStream out = new ByteArrayOutputStream()) {
            byte[] buf = new byte[8192];
            int total = 0;
            int n;
            while ((n = in.read(buf)) != -1) {
                total += n;
                if (total > maxBytes) {
                    throw new IllegalStateException("响应超过安全大小上限");
                }
                out.write(buf, 0, n);
                if (listener != null) listener.onProgress(total);
            }
            return out.toByteArray();
        } finally {
            conn.disconnect();
        }
    }

    private static void httpsDownloadToFile(String rawUrl, File dst, long expectedBytes, ProgressListener listener) throws Exception {
        if (expectedBytes <= 0 || expectedBytes > MAX_APK_BYTES) {
            throw new IllegalArgumentException("期望 APK 大小超出安全范围");
        }
        HttpURLConnection conn = openSafeHttpsWithRedirects(rawUrl);
        try (InputStream in = conn.getInputStream();
             FileOutputStream out = new FileOutputStream(dst)) {
            byte[] buf = new byte[64 * 1024];
            long total = 0;
            int n;
            while ((n = in.read(buf)) != -1) {
                total += n;
                if (total > expectedBytes) {
                    throw new IllegalStateException("下载数据超出签名清单声明的大小");
                }
                out.write(buf, 0, n);
                if (listener != null) listener.onProgress(total);
            }
            out.getFD().sync();
        } finally {
            conn.disconnect();
        }
    }

    private static HttpURLConnection openSafeHttpsWithRedirects(String startUrl) throws Exception {
        String current = startUrl;
        for (int hop = 0; hop < 6; hop++) {
            URL url = new URL(current);
            if (!"https".equalsIgnoreCase(url.getProtocol())
                    || url.getUserInfo() != null
                    || (url.getPort() != -1 && url.getPort() != 443)) {
                throw new SecurityException("拒绝非 HTTPS 或携带凭据的更新地址");
            }
            String host = url.getHost() == null ? "" : url.getHost().toLowerCase(Locale.US);
            boolean allowedHost = host.equals("github.com")
                    || host.endsWith(".githubusercontent.com");
            if (!allowedHost) {
                throw new SecurityException("拒绝跳转到非 GitHub 官方域名的更新地址：" + host);
            }
            HttpsURLConnection conn = (HttpsURLConnection) url.openConnection();
            conn.setInstanceFollowRedirects(false);
            conn.setConnectTimeout(12_000);
            conn.setReadTimeout(25_000);
            conn.setUseCaches(false);
            int code = conn.getResponseCode();
            if (code == 301 || code == 302 || code == 303 || code == 307 || code == 308) {
                String loc = conn.getHeaderField("Location");
                conn.disconnect();
                if (loc == null || loc.isEmpty()) {
                    throw new IllegalStateException("重定向缺少 Location");
                }
                current = new URL(url, loc).toString();
                continue;
            }
            if (code < 200 || code >= 300) {
                conn.disconnect();
                throw new IllegalStateException("HTTP 状态异常：" + code);
            }
            return conn;
        }
        throw new IllegalStateException("更新地址重定向次数过多");
    }

    private static boolean isIdleForUpdate() {
        if (SessionActivity.isAnySessionActive() || HostCaptureService.isSharingActive()) {
            return false;
        }
        long lastEnd = SessionActivity.lastSessionEndedElapsedMs();
        return lastEnd == 0L || (SystemClock.elapsedRealtime() - lastEnd) >= POST_SESSION_COOLDOWN_MS;
    }

    @SuppressWarnings("deprecation")
    private static String[] readInstalledVersion(Context context) {
        try {
            PackageInfo info = context.getPackageManager().getPackageInfo(context.getPackageName(), 0);
            String ver = info.versionName != null ? info.versionName : "0.7.3";
            long build = Build.VERSION.SDK_INT >= Build.VERSION_CODES.P
                    ? info.getLongVersionCode()
                    : info.versionCode;
            return new String[]{ver, String.valueOf(Math.max(1L, build))};
        } catch (PackageManager.NameNotFoundException e) {
            return new String[]{"0.7.3", "25"};
        }
    }

    private static String primaryAbi() {
        String[] abis = Build.SUPPORTED_ABIS;
        if (abis != null && abis.length > 0 && abis[0] != null && !abis[0].isEmpty()) {
            return abis[0];
        }
        return "universal";
    }

    private static int dp(Context ctx, int val) {
        return Math.round(TypedValue.applyDimension(
                TypedValue.COMPLEX_UNIT_DIP, val, ctx.getResources().getDisplayMetrics()));
    }
}
