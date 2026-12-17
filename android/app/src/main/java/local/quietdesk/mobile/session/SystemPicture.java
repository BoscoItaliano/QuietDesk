package local.quietdesk.mobile.session;

import android.app.Activity;
import android.app.AlertDialog;
import android.app.AppOpsManager;
import android.app.PictureInPictureParams;
import android.content.Intent;
import android.content.pm.PackageManager;
import android.net.Uri;
import android.os.Process;
import android.provider.Settings;
import android.util.Rational;
import android.widget.Toast;

/** One explicit Android picture-in-picture handoff. No overlay service, background launch or new session. */
final class SystemPicture {
    interface Viewer {
        boolean available();
        void showVideoOnly(boolean enabled);
        int videoWidth();
        int videoHeight();
    }

    private static SystemPicture owner;
    private final Activity activity;
    private final Viewer viewer;
    private final AppOpsManager ops;
    private AlertDialog dialog;
    private boolean fromSettings;
    private boolean watching;
    private final AppOpsManager.OnOpChangedListener policy = (op, pkg) -> checkPolicy();

    SystemPicture(Activity activity, Viewer viewer) {
        this.activity = activity;
        this.viewer = viewer;
        ops = activity.getSystemService(AppOpsManager.class);
    }

    boolean supported() {
        return activity.getPackageManager().hasSystemFeature(PackageManager.FEATURE_PICTURE_IN_PICTURE);
    }

    static boolean occupied() { return owner != null; }
    boolean active() { return owner == this; }

    private boolean allowed() {
        if (!supported() || ops == null) return false;
        try {
            return ops.unsafeCheckOpNoThrow(AppOpsManager.OPSTR_PICTURE_IN_PICTURE, Process.myUid(),
                    activity.getPackageName()) == AppOpsManager.MODE_ALLOWED;
        } catch (SecurityException | IllegalArgumentException unavailable) {
            return false;
        }
    }

    void explain() {
        if (occupied() || !viewer.available() || dialog != null || !supported()) return;
        boolean canEnter = allowed();
        dialog = new AlertDialog.Builder(activity)
                .setTitle("跨应用画中画")
                .setMessage("远端画面将显示在其他应用上方，请注意保护屏幕内容。画中画仅供观看，关闭系统小窗会结束本次远控。"
                        + (canEnter ? "" : "\n\n请在系统设置中允许 QuietDesk 使用画中画，返回后可再次点击进入。"))
                .setNegativeButton("知道了", null)
                .setPositiveButton(canEnter ? "进入画中画" : "去设置", (d, button) -> {
                    if (!viewer.available() || occupied()) return;
                    if (canEnter) enter();
                    else openSettings();
                }).create();
        dialog.setOnDismissListener(d -> dialog = null);
        dialog.show();
    }

    private void openSettings() {
        Uri application = Uri.parse("package:" + activity.getPackageName());
        for (String action : new String[]{"android.settings.PICTURE_IN_PICTURE_SETTINGS",
                Settings.ACTION_APPLICATION_DETAILS_SETTINGS}) {
            try {
                fromSettings = true;
                activity.startActivity(new Intent(action, application));
                return;
            } catch (android.content.ActivityNotFoundException | SecurityException error) {
                fromSettings = false;
            }
        }
        message("系统设置不可用，已保留应用内小窗。");
    }

    static Rational ratio(int width, int height) {
        int percent = (int) Math.round(100 * Math.max(.5, Math.min(2.2, width / (double) Math.max(1, height))));
        return new Rational(percent, 100);
    }

    private void enter() {
        if (!allowed()) {
            message("系统没有允许画中画，已保留应用内小窗。");
            return;
        }
        owner = this;
        viewer.showVideoOnly(true);
        // Wait for the original surface to fill the activity before the OS captures its bounds.
        activity.getWindow().getDecorView().postOnAnimation(() -> {
            if (!active() || activity.isFinishing()) return;
            if (viewer.available() && allowed()) {
                try {
                    PictureInPictureParams params = new PictureInPictureParams.Builder()
                            .setAspectRatio(ratio(viewer.videoWidth(), viewer.videoHeight())).build();
                    if (activity.enterPictureInPictureMode(params)) {
                        if (active()) watchPolicy();
                        return;
                    }
                } catch (IllegalStateException | SecurityException | IllegalArgumentException unavailable) {
                    // The system can change policy between the dialog and the handoff.
                }
            }
            restore();
            message("暂时无法进入画中画，已返回应用内小窗。");
        });
    }

    /** The user left the app while watching the in-app small window. Must run inside onUserLeaveHint. */
    void leaving() {
        if (occupied() || dialog != null || fromSettings || !viewer.available() || !allowed()) return;
        owner = this;
        viewer.showVideoOnly(true);
        try {
            PictureInPictureParams params = new PictureInPictureParams.Builder()
                    .setAspectRatio(ratio(viewer.videoWidth(), viewer.videoHeight())).build();
            if (activity.enterPictureInPictureMode(params)) {
                if (active()) watchPolicy();
                return;
            }
        } catch (IllegalStateException | SecurityException | IllegalArgumentException unavailable) {
            // The in-app small window stays.
        }
        restore();
    }

    private void watchPolicy() {
        try {
            ops.startWatchingMode(AppOpsManager.OPSTR_PICTURE_IN_PICTURE, activity.getPackageName(), policy);
            watching = true;
        } catch (SecurityException ignored) {
            // Mode and foreground callbacks still recheck the actual system state.
        }
        checkPolicy();
    }

    private void checkPolicy() {
        activity.runOnUiThread(() -> {
            if (active() && !allowed()) {
                if (activity.isInPictureInPictureMode()) activity.finish();
                else restore();
            }
        });
    }

    void resume() {
        if (fromSettings) {
            fromSettings = false;
            if (viewer.available()) message(allowed()
                    ? "已允许画中画，再次点击即可进入。"
                    : "未开启画中画，已保留应用内小窗。");
        }
        if (active() && !activity.isInPictureInPictureMode()) restore();
    }

    void modeChanged(boolean inSystemWindow) {
        if (inSystemWindow) {
            if (!active() || !viewer.available() || !allowed()) activity.finish();
        } else if (active()) {
            restore();
        }
    }

    private void restore() {
        if (!active()) return;
        close();
        if (!activity.isFinishing() && viewer.available()) viewer.showVideoOnly(false);
    }

    void disconnected() {
        boolean wasFloating = active();
        close();
        if (wasFloating) activity.finish();
    }

    void close() {
        if (active()) owner = null;
        if (dialog != null) dialog.dismiss();
        fromSettings = false;
        if (watching) {
            watching = false;
            ops.stopWatchingMode(policy);
        }
    }

    private void message(String text) {
        Toast.makeText(activity, text, Toast.LENGTH_SHORT).show();
    }
}
