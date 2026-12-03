package local.quietdesk.mobile;

import android.app.Activity;
import android.app.AlertDialog;
import android.content.Intent;
import android.net.Uri;
import android.os.Bundle;
import android.os.SystemClock;
import android.provider.DocumentsContract;
import android.widget.Toast;

import org.json.JSONException;
import org.json.JSONObject;

import java.io.IOException;
import java.io.OutputStream;
import java.nio.charset.StandardCharsets;

public final class DiagnosticReport {
    public enum Route { direct, relay, tailnet }
    public enum Failure { connectionFailed, interrupted }
    private enum State { connecting, connected, reconnecting, ended }

    private static final int SAVE_REQUEST = 2033;
    private static final String NAME = "QuietDesk-Diagnostics.json";
    private static DiagnosticReport latest = new DiagnosticReport();
    private final long startedAt = SystemClock.elapsedRealtime();
    private State state;
    private Failure failure;
    private Route controlRoute;
    private String routeSelectionReason;
    private Long connectedMs;
    private Long firstFrameMs;
    private Double rttMs;
    private Boolean canControl;
    private Boolean liveSettings;
    private Boolean remoteAudio;
    private Integer width;
    private Integer height;
    private String codec;

    public static DiagnosticReport begin() {
        latest = new DiagnosticReport();
        latest.state = State.connecting;
        return latest;
    }

    public void connected(boolean control, boolean settings, boolean audio) {
        state = State.connected;
        if (connectedMs == null) connectedMs = elapsed();
        canControl = control;
        liveSettings = settings;
        remoteAudio = audio;
    }

    public void frame(int width, int height, int codec) {
        if (firstFrameMs == null) firstFrameMs = elapsed();
        this.width = width;
        this.height = height;
        this.codec = switch (codec) { case 0 -> "h264"; case 1 -> "hevc"; case 2 -> "av1"; default -> null; };
    }

    public void route(Route route) { controlRoute = route; }
    public void accountRoute(Route route, String reason) {
        controlRoute = route;
        routeSelectionReason = reason;
    }
    public void roundTrip(double milliseconds) {
        if (Double.isFinite(milliseconds) && milliseconds >= 0) rttMs = milliseconds;
    }
    public void reconnecting() {
        failure = connectedMs == null ? Failure.connectionFailed : Failure.interrupted;
        state = State.reconnecting;
    }
    public void end(boolean failed) {
        if (failed && failure == null) {
            failure = connectedMs == null ? Failure.connectionFailed : Failure.interrupted;
        }
        state = State.ended;
    }

    private long elapsed() { return SystemClock.elapsedRealtime() - startedAt; }

    private String json() throws JSONException {
        return new JSONObject()
                .put("schemaVersion", 1).put("platform", "android").put("environment", "unknown")
                .put("state", state == null ? null : state.name())
                .put("failure", failure == null ? null : failure.name())
                .put("controlRoute", controlRoute == null ? null : controlRoute.name())
                .put("routeSelectionReason", routeSelectionReason)
                .put("connectedMilliseconds", connectedMs).put("firstFrameMilliseconds", firstFrameMs)
                .put("roundTripMilliseconds", rttMs).put("gpuUtilization", "unknown")
                .put("width", width).put("height", height).put("codec", codec)
                .put("canControl", canControl).put("liveSettings", liveSettings).put("remoteAudio", remoteAudio)
                .toString(2);
    }

    static final class Export {
        private String pending;

        void restore(Bundle saved) {
            if (saved != null) pending = saved.getString("diagnosticExportPending");
        }
        void saveState(Bundle out) { out.putString("diagnosticExportPending", pending); }

        void preview(Activity activity) {
            try {
                String report = latest.json();
                new AlertDialog.Builder(activity).setTitle("匿名诊断报告")
                        .setMessage("最近一次主控连接。未采集的字段留空，GPU 使用率为未知。可在「文件」中长按已保存的报告并删除。\n\n" + report)
                        .setNegativeButton("取消", null)
                        .setPositiveButton("选择保存位置…", (dialog, which) -> {
                            pending = report;
                            Intent intent = new Intent(Intent.ACTION_CREATE_DOCUMENT)
                                    .addCategory(Intent.CATEGORY_OPENABLE).setType("application/json")
                                    .putExtra(Intent.EXTRA_TITLE, NAME);
                            try {
                                activity.startActivityForResult(intent, SAVE_REQUEST);
                            } catch (android.content.ActivityNotFoundException error) {
                                pending = null;
                                message(activity, "找不到系统文件选择器。");
                            }
                        }).show();
            } catch (JSONException error) {
                message(activity, "无法生成诊断报告。");
            }
        }

        boolean result(Activity activity, int request, int status, Intent result) {
            if (request != SAVE_REQUEST) return false;
            String report = pending;
            pending = null;
            if (status != Activity.RESULT_OK || result == null || result.getData() == null || report == null) return true;
            Uri target = result.getData();
            try (OutputStream stream = activity.getContentResolver().openOutputStream(target, "wt")) {
                if (stream == null) throw new IOException();
                stream.write(report.getBytes(StandardCharsets.UTF_8));
            } catch (IOException | SecurityException error) {
                boolean removed = false;
                try {
                    removed = DocumentsContract.deleteDocument(activity.getContentResolver(), target);
                } catch (IOException | RuntimeException ignored) {}
                message(activity, removed ? "报告未保存。请检查位置和可用空间。" : "报告未保存。请在「文件」中检查并删除未完成的报告。");
                return true;
            }
            new AlertDialog.Builder(activity).setTitle("报告已保存")
                    .setMessage("可在「文件」中长按该报告并删除。")
                    .setNegativeButton("关闭", null)
                    .setNeutralButton("删除此报告", (dialog, which) -> {
                        try {
                            if (DocumentsContract.deleteDocument(activity.getContentResolver(), target)) {
                                message(activity, "报告已删除。");
                                return;
                            }
                        } catch (IOException | RuntimeException ignored) {}
                        message(activity, "请在「文件」中删除此报告。");
                    }).show();
            return true;
        }

        private void message(Activity activity, String text) {
            Toast.makeText(activity, text, Toast.LENGTH_LONG).show();
        }
    }
}
