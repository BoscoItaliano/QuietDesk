package local.quietdesk.mobile.host;

import android.hardware.display.DisplayManager;
import android.hardware.display.VirtualDisplay;
import android.media.MediaCodec;
import android.media.MediaCodecInfo;
import android.media.MediaFormat;
import android.media.projection.MediaProjection;
import android.os.Build;
import android.os.Bundle;
import android.os.SystemClock;
import android.view.Surface;
import java.nio.ByteBuffer;
import java.util.concurrent.atomic.AtomicBoolean;
import local.quietdesk.mobile.core.NativeBridge;

/**
 * Hardware H.264 surface encoder fed directly by a MediaProjection VirtualDisplay.
 */
final class ScreenSurfaceEncoder {
    private static final long CREDIT_GRACE_MS = 50;
    private final MediaProjection projection;
    private final long hostHandle;
    private final int densityDpi;

    private MediaCodec codec;
    private Surface inputSurface;
    private VirtualDisplay virtualDisplay;
    private Thread drainThread;
    private final AtomicBoolean running = new AtomicBoolean(false);
    private int currentWidth = 0;
    private int currentHeight = 0;
    private int currentFps = 0;

    ScreenSurfaceEncoder(MediaProjection projection, long hostHandle, int densityDpi) {
        this.projection = projection;
        this.hostHandle = hostHandle;
        this.densityDpi = Math.max(120, densityDpi);
    }

    synchronized void configure(int width, int height, int fps, int megabits) throws Exception {
        int evenW = Math.max(240, (width / 2) * 2);
        int evenH = Math.max(240, (height / 2) * 2);
        int clampedFps = Math.max(15, Math.min(60, fps));
        int bitrateBps = Math.max(500_000, Math.min(25_000_000, megabits * 1_000_000));

        if (running.get() && codec != null && evenW == currentWidth && evenH == currentHeight
                && clampedFps == currentFps) {
            setBitrate(megabits);
            requestKeyFrame();
            return;
        }

        stopEncoderOnly();

        MediaFormat format = MediaFormat.createVideoFormat(MediaFormat.MIMETYPE_VIDEO_AVC, evenW, evenH);
        format.setInteger(
                MediaFormat.KEY_COLOR_FORMAT,
                MediaCodecInfo.CodecCapabilities.COLOR_FormatSurface);
        format.setInteger(MediaFormat.KEY_BIT_RATE, bitrateBps);
        format.setInteger(MediaFormat.KEY_FRAME_RATE, clampedFps);
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q) {
            // Surface input may arrive at the display's 90/120 Hz refresh rate.
            format.setFloat(MediaFormat.KEY_MAX_FPS_TO_ENCODER, clampedFps);
        }
        format.setInteger(MediaFormat.KEY_I_FRAME_INTERVAL, 120);
        format.setLong(MediaFormat.KEY_REPEAT_PREVIOUS_FRAME_AFTER, 100_000L);
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) {
            format.setInteger(MediaFormat.KEY_LOW_LATENCY, 1);
        }

        MediaCodec encoder = MediaCodec.createEncoderByType(MediaFormat.MIMETYPE_VIDEO_AVC);
        encoder.configure(format, null, null, MediaCodec.CONFIGURE_FLAG_ENCODE);
        Surface surface = encoder.createInputSurface();
        encoder.start();

        if (virtualDisplay == null) {
            virtualDisplay = projection.createVirtualDisplay(
                    "QuietDeskHostDisplay",
                    evenW,
                    evenH,
                    densityDpi,
                    DisplayManager.VIRTUAL_DISPLAY_FLAG_AUTO_MIRROR,
                    surface,
                    null,
                    null);
        } else {
            virtualDisplay.resize(evenW, evenH, densityDpi);
            virtualDisplay.setSurface(surface);
        }

        this.codec = encoder;
        this.inputSurface = surface;
        this.currentWidth = evenW;
        this.currentHeight = evenH;
        this.currentFps = clampedFps;
        this.running.set(true);

        Thread worker = new Thread(() -> drainLoop(encoder), "qd-host-avc");
        worker.setDaemon(true);
        this.drainThread = worker;
        worker.start();
    }

    synchronized void setBitrate(int megabits) {
        if (codec == null || !running.get()) {
            return;
        }
        try {
            Bundle params = new Bundle();
            params.putInt(
                    MediaCodec.PARAMETER_KEY_VIDEO_BITRATE,
                    Math.max(500_000, Math.min(25_000_000, megabits * 1_000_000)));
            codec.setParameters(params);
        } catch (Exception ignored) {
        }
    }

    synchronized void requestKeyFrame() {
        if (codec == null || !running.get()) {
            return;
        }
        try {
            Bundle params = new Bundle();
            params.putInt(MediaCodec.PARAMETER_KEY_REQUEST_SYNC_FRAME, 0);
            codec.setParameters(params);
        } catch (Exception ignored) {
        }
    }

    private void drainLoop(MediaCodec activeCodec) {
        MediaCodec.BufferInfo info = new MediaCodec.BufferInfo();
        boolean previousPictureQueued = false;
        while (running.get()) {
            try {
                int outIndex = activeCodec.dequeueOutputBuffer(info, 20_000L);
                if (outIndex == MediaCodec.INFO_OUTPUT_FORMAT_CHANGED) {
                    MediaFormat outFmt = activeCodec.getOutputFormat();
                    submitFormatParameterSets(outFmt);
                } else if (outIndex >= 0) {
                    try {
                        ByteBuffer buf = activeCodec.getOutputBuffer(outIndex);
                        if (buf != null && info.size > 0) {
                            boolean isConfig =
                                    (info.flags & MediaCodec.BUFFER_FLAG_CODEC_CONFIG) != 0;
                            if (!isConfig && !NativeBridge.hostHasFrameCredit(hostHandle)) {
                                if (previousPictureQueued) {
                                    // Give a delayed acknowledgement time to free a slot.
                                    long deadline = SystemClock.elapsedRealtime() + CREDIT_GRACE_MS;
                                    while (running.get() && SystemClock.elapsedRealtime() < deadline
                                            && !NativeBridge.hostHasFrameCredit(hostHandle)) {
                                        SystemClock.sleep(3);
                                    }
                                } else if ((info.flags & MediaCodec.BUFFER_FLAG_KEY_FRAME) == 0) {
                                    // Rust already knows the reference chain has stopped.
                                    continue;
                                }
                            }
                            if (!running.get()) {
                                return;
                            }
                            byte[] annexB = new byte[info.size];
                            buf.position(info.offset);
                            buf.limit(info.offset + info.size);
                            buf.get(annexB);
                            int result = NativeBridge.hostSubmitH264AnnexB(hostHandle, annexB);
                            if (result != 0) {
                                previousPictureQueued = result == 1;
                            }
                        }
                    } finally {
                        activeCodec.releaseOutputBuffer(outIndex, false);
                    }
                }
            } catch (Exception e) {
                break;
            }
        }
    }

    private void submitFormatParameterSets(MediaFormat fmt) {
        if (fmt == null) {
            return;
        }
        ByteBuffer csd0 = fmt.getByteBuffer("csd-0");
        ByteBuffer csd1 = fmt.getByteBuffer("csd-1");
        int total = (csd0 != null ? csd0.remaining() : 0) + (csd1 != null ? csd1.remaining() : 0);
        if (total <= 0) {
            return;
        }
        byte[] combined = new byte[total];
        int pos = 0;
        if (csd0 != null) {
            ByteBuffer dup = csd0.duplicate();
            int n = dup.remaining();
            dup.get(combined, pos, n);
            pos += n;
        }
        if (csd1 != null) {
            ByteBuffer dup = csd1.duplicate();
            int n = dup.remaining();
            dup.get(combined, pos, n);
        }
        NativeBridge.hostSubmitH264AnnexB(hostHandle, combined);
    }

    private synchronized void stopEncoderOnly() {
        running.set(false);
        Thread t = drainThread;
        drainThread = null;
        if (t != null) {
            try {
                t.join(350L);
            } catch (InterruptedException ignored) {
                Thread.currentThread().interrupt();
            }
        }
        if (virtualDisplay != null) {
            try {
                virtualDisplay.setSurface(null);
            } catch (Exception ignored) {
            }
        }
        if (codec != null) {
            try {
                codec.stop();
            } catch (Exception ignored) {
            }
            try {
                codec.release();
            } catch (Exception ignored) {
            }
            codec = null;
        }
        if (inputSurface != null) {
            try {
                inputSurface.release();
            } catch (Exception ignored) {
            }
            inputSurface = null;
        }
    }

    synchronized void releaseAll() {
        stopEncoderOnly();
        if (virtualDisplay != null) {
            try {
                virtualDisplay.release();
            } catch (Exception ignored) {
            }
            virtualDisplay = null;
        }
    }
}
