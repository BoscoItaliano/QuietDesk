package local.quietdesk.mobile.update;

import android.content.BroadcastReceiver;
import android.content.Context;
import android.content.Intent;
import android.content.pm.PackageInstaller;
import android.widget.Toast;
import java.io.File;

/**
 * Receives `PackageInstaller.Session.commit()` status callbacks and launches the Android
 * system install confirmation dialog when `STATUS_PENDING_USER_ACTION` is reported.
 */
public final class UpdateInstallReceiver extends BroadcastReceiver {
    @Override
    @SuppressWarnings("deprecation")
    public void onReceive(Context context, Intent intent) {
        if (intent == null) {
            return;
        }
        int status = intent.getIntExtra(PackageInstaller.EXTRA_STATUS, PackageInstaller.STATUS_FAILURE);
        if (status == PackageInstaller.STATUS_PENDING_USER_ACTION) {
            Intent confirm = intent.getParcelableExtra(Intent.EXTRA_INTENT);
            if (confirm != null) {
                confirm.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK);
                context.startActivity(confirm);
            }
            return;
        }
        // Clean up cached APK once installation finishes or aborts.
        File staged = new File(new File(context.getCacheDir(), "updates"), "QuietDesk-verified.apk");
        if (staged.exists()) {
            //noinspection ResultOfMethodCallIgnored
            staged.delete();
        }
        if (status == PackageInstaller.STATUS_SUCCESS) {
            Toast.makeText(context, "QuietDesk 更新安装完成", Toast.LENGTH_SHORT).show();
        } else {
            String msg = intent.getStringExtra(PackageInstaller.EXTRA_STATUS_MESSAGE);
            Toast.makeText(
                    context,
                    "取消或无法完成更新安装" + (msg != null && !msg.isEmpty() ? ("：" + msg) : ""),
                    Toast.LENGTH_LONG)
                    .show();
        }
    }
}
