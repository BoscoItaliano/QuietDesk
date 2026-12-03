package local.quietdesk.mobile.session;

import android.app.Activity;
import android.content.Intent;
import android.graphics.Bitmap;
import android.net.Uri;
import android.os.Handler;
import android.os.SystemClock;
import android.provider.DocumentsContract;
import android.view.PixelCopy;
import android.widget.Toast;
import java.io.ByteArrayOutputStream;
import java.io.IOException;
import java.io.OutputStream;
import java.util.UUID;
import java.util.function.Consumer;
import local.quietdesk.mobile.R;
import local.quietdesk.mobile.core.NativeBridge;

final class RemoteScreenshot {
    private static final int CHANGED = R.string.remote_screenshot_changed;
    private static final int FAILED = R.string.remote_screenshot_failed;

    private final Activity activity;
    private final Handler handler;
    private final int requestCode;
    private final Consumer<Boolean> pickerVisibility;
    private volatile boolean foreground;
    private volatile Capture pending;
    private boolean picking;
    private boolean pickerSurfaceHeld;

    private static final class Capture {
        final long handle, token;
        final VideoSurfaceDecoder.Presented frame;
        byte[] png;
        Uri destination;

        Capture(long handle, long token, VideoSurfaceDecoder.Presented frame) {
            this.handle = handle;
            this.token = token;
            this.frame = frame;
        }

        boolean authorized() {
            return token == token(handle, frame);
        }
    }

    RemoteScreenshot(Activity activity, Handler handler, int requestCode, Consumer<Boolean> pickerVisibility) {
        this.activity = activity;
        this.handler = handler;
        this.requestCode = requestCode;
        this.pickerVisibility = pickerVisibility;
    }

    private static long token(long handle, VideoSurfaceDecoder.Presented frame) {
        if (frame == null || frame.stream() == null) return 0;
        var stream = frame.stream();
        return NativeBridge.viewerScreenshotToken(handle, stream.sessionID().getMostSignificantBits(),
                stream.sessionID().getLeastSignificantBits(), stream.transportEpoch(), stream.codecEpoch(),
                frame.width(), frame.height());
    }

    void begin(long handle, VideoSurfaceDecoder decoder) {
        if (pending != null || picking) return;
        var frame = decoder == null ? null : decoder.screenshotFrame();
        long token = token(handle, frame);
        if (!foreground || token == 0) {
            message(R.string.remote_screenshot_unavailable);
            return;
        }
        Capture capture = new Capture(handle, token, frame);
        pending = capture;
        try {
            Bitmap bitmap = Bitmap.createBitmap(frame.width(), frame.height(), Bitmap.Config.ARGB_8888);
            copy(decoder, capture, bitmap, SystemClock.uptimeMillis() + 750);
        } catch (IllegalArgumentException | OutOfMemoryError failure) {
            finish(capture, FAILED);
        }
    }

    private void copy(VideoSurfaceDecoder decoder, Capture capture, Bitmap bitmap, long deadline) {
        if (!current(capture) || SystemClock.uptimeMillis() >= deadline) {
            bitmap.recycle();
            finish(capture, CHANGED);
            return;
        }
        try {
            if (decoder.copyPresented(capture.frame, bitmap, handler, result -> {
                if (result == PixelCopy.SUCCESS && current(capture)) {
                    encode(capture, bitmap);
                } else if (result == PixelCopy.ERROR_SOURCE_NO_DATA) {
                    copy(decoder, capture, bitmap, deadline);
                } else {
                    bitmap.recycle();
                    finish(capture, result == PixelCopy.SUCCESS ? CHANGED : FAILED);
                }
            })) return;
            handler.postDelayed(() -> copy(decoder, capture, bitmap, deadline), 8);
        } catch (RuntimeException failure) {
            bitmap.recycle();
            finish(capture, FAILED);
        }
    }

    private void encode(Capture capture, Bitmap bitmap) {
        new Thread(() -> {
            byte[] png = null;
            try {
                var output = new ByteArrayOutputStream();
                if (bitmap.compress(Bitmap.CompressFormat.PNG, 100, output)) png = output.toByteArray();
            } catch (RuntimeException | OutOfMemoryError ignored) {
            } finally {
                bitmap.recycle();
            }
            byte[] result = png;
            handler.post(() -> chooseDestination(capture, result));
        }, "quietdesk-screenshot-encode").start();
    }

    private void chooseDestination(Capture capture, byte[] png) {
        if (!current(capture) || png == null) {
            finish(capture, png == null ? FAILED : CHANGED);
            return;
        }
        capture.png = png;
        Intent intent = new Intent(Intent.ACTION_CREATE_DOCUMENT)
                .addCategory(Intent.CATEGORY_OPENABLE)
                .addFlags(Intent.FLAG_ACTIVITY_NO_USER_ACTION)
                .setType("image/png")
                .putExtra(Intent.EXTRA_TITLE, "QuietDesk-" + UUID.randomUUID() + ".png");
        try {
            picking = true;
            pickerVisibility.accept(true);
            pickerSurfaceHeld = true;
            activity.startActivityForResult(intent, requestCode);
        } catch (RuntimeException failure) {
            picking = false;
            releasePickerSurface();
            finish(capture, FAILED);
        }
    }

    boolean picking() {
        return picking;
    }

    void pickerResult(int resultCode, Intent data) {
        picking = false;
        releasePickerSurface();
        Capture capture = pending;
        if (capture == null) return;
        if (resultCode != Activity.RESULT_OK || data == null || data.getData() == null) {
            invalidate();
            return;
        }
        Uri uri = data.getData();
        if (!DocumentsContract.isDocumentUri(activity, uri)) {
            finish(capture, FAILED);
            return;
        }
        capture.destination = uri;
        saveWhenFocused();
    }

    void foreground(boolean value) {
        foreground = value;
        if (value) {
            releasePickerSurface();
            saveWhenFocused();
        } else if (!picking) {
            invalidate();
        }
    }

    private void releasePickerSurface() {
        if (!picking && foreground && pickerSurfaceHeld) {
            pickerSurfaceHeld = false;
            pickerVisibility.accept(false);
        }
    }

    void invalidate() {
        pending = null;
    }

    void scopeChanged() {
        Capture capture = pending;
        if (capture != null && !capture.authorized()) finish(capture, CHANGED);
    }

    private boolean current(Capture capture) {
        return pending == capture && foreground && capture.authorized();
    }

    private void saveWhenFocused() {
        Capture capture = pending;
        if (!foreground || capture == null || capture.destination == null) return;
        if (!current(capture)) {
            finish(capture, CHANGED);
            return;
        }
        Uri uri = capture.destination;
        capture.destination = null;
        new Thread(() -> write(capture, uri), "quietdesk-screenshot-write").start();
    }

    private void write(Capture capture, Uri uri) {
        int outcome = CHANGED;
        boolean wrote = false;
        try {
            if (current(capture)) {
                try (OutputStream output = activity.getContentResolver().openOutputStream(uri, "wt")) {
                    if (output == null) throw new IOException("No document output");
                    for (int offset = 0; offset < capture.png.length && current(capture); offset += 65_536) {
                        wrote = true;
                        output.write(capture.png, offset, Math.min(65_536, capture.png.length - offset));
                    }
                }
                if (current(capture)) outcome = R.string.remote_screenshot_saved;
            }
        } catch (IOException | RuntimeException failure) {
            outcome = FAILED;
        }
        if (wrote && (!current(capture) || outcome == FAILED)) {
            // SAF has no atomic replace. Clear an incomplete write where the provider allows it.
            try (OutputStream ignored = activity.getContentResolver().openOutputStream(uri, "wt")) {
            } catch (IOException | RuntimeException ignored) {
            }
        }
        int result = outcome;
        handler.post(() -> finish(capture, result));
    }

    private void finish(Capture capture, int text) {
        if (pending != capture) return;
        pending = null;
        message(text);
    }

    private void message(int text) {
        if (!activity.isFinishing() && !activity.isDestroyed()) {
            Toast.makeText(activity, text, Toast.LENGTH_SHORT).show();
        }
    }
}
