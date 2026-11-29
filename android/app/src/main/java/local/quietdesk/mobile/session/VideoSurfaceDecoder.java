package local.quietdesk.mobile.session;

import android.media.MediaCodec;
import android.media.MediaFormat;
import android.media.MediaCodecInfo;
import android.os.Build;
import android.os.SystemClock;
import android.util.Log;
import android.view.Surface;
import java.nio.ByteBuffer;
import java.util.LinkedHashMap;
import java.util.concurrent.atomic.AtomicBoolean;
import local.quietdesk.mobile.core.NativeBridge;

/**
 * Low-latency hardware H.264 / HEVC decoder rendering directly onto a SurfaceView Surface
 * and reporting frame decode acknowledgements back to `quietdesk-core`.
 */
public final class VideoSurfaceDecoder {
    private final long sessionHandle;
    private final Surface surface;
    private final Runnable onFirstFrameRendered;
    private final AtomicBoolean running = new AtomicBoolean(false);
    private static final int HEADER_BYTES = 16;
    private static final int KEY_FRAME = 1;
    private static final int NEW_STREAM = 2;
    private static final long CODEC_STALL_MS = 1_000;
    private final LinkedHashMap<Long, Long> submittedAt = new LinkedHashMap<>();
    private Thread workerThread;
    private volatile int configuredCodec = -1;
    private volatile int streamWidth = 1920;
    private volatile int streamHeight = 1080;
    private volatile boolean renderedOnce;

    public VideoSurfaceDecoder(long sessionHandle, Surface surface, int initialWidth, int initialHeight, Runnable onFirstFrameRendered) {
        this.sessionHandle = sessionHandle;
        this.surface = surface;
        this.streamWidth = Math.max(2, initialWidth);
        this.streamHeight = Math.max(2, initialHeight);
        this.onFirstFrameRendered = onFirstFrameRendered;
    }

    public void updateDimensions(int width, int height) {
        if (width >= 2 && height >= 2) {
            this.streamWidth = width;
            this.streamHeight = height;
        }
    }

    public int currentCodec() {
        return configuredCodec;
    }

    public void start() {
        if (!running.compareAndSet(false, true)) {
            return;
        }
        workerThread = new Thread(this::decodeLoop, "quietdesk-mediacodec");
        workerThread.setPriority(Thread.MAX_PRIORITY);
        workerThread.start();
    }

    public void stop() {
        running.set(false);
        Thread t = workerThread;
        workerThread = null;
        if (t != null) {
            t.interrupt();
            try {
                t.join(600);
            } catch (InterruptedException ignored) {
                Thread.currentThread().interrupt();
            }
        }
    }

    private void decodeLoop() {
        MediaCodec codec = null;
        MediaCodec.BufferInfo info = new MediaCodec.BufferInfo();
        byte[] pending = null;
        long tag = 0;
        long pendingSince = 0;
        int minimumInputBytes = 0;
        boolean recoveryRequested = false;

        try {
            while (running.get() && !Thread.currentThread().isInterrupted()) {
                try {
                    if (pending == null) {
                        pending = NativeBridge.viewerPopVideoFrame(sessionHandle);
                        if (pending != null) {
                            pendingSince = SystemClock.elapsedRealtime();
                            tag = ((long) readBeInt(pending, 0) << 32)
                                    | Integer.toUnsignedLong(readBeInt(pending, 4));
                            int codecId = readBeInt(pending, 8);
                            int flags = readBeInt(pending, 12);
                            if ((flags & NEW_STREAM) != 0 || codecId != configuredCodec) {
                                if (codec != null) {
                                    safeRelease(codec);
                                    codec = null;
                                }
                                // A legacy picture can still be pending as negotiated media takes over.
                                // Release its local receipt without acknowledging an output that never arrived.
                                for (long unfinished : submittedAt.keySet()) {
                                    NativeBridge.viewerFinishVideoFrame(sessionHandle, unfinished, false);
                                }
                                submittedAt.clear();
                                configuredCodec = -1;
                            }
                            if (codec == null) {
                                if ((flags & KEY_FRAME) == 0) {
                                    if (!recoveryRequested) {
                                        recoveryRequested = NativeBridge.viewerFinishVideoFrame(sessionHandle, tag, false);
                                    }
                                    pending = null;
                                    continue;
                                }
                                recoveryRequested = false;
                                codec = createConfiguredDecoder(codecId,
                                        Math.max(minimumInputBytes, pending.length - HEADER_BYTES));
                                configuredCodec = codecId;
                            }
                        }
                    }

                    if (codec == null) {
                        Thread.sleep(4);
                        continue;
                    }
                    drainOutput(codec, info, pending == null ? 4_000 : 0);
                    long now = SystemClock.elapsedRealtime();
                    if (!submittedAt.isEmpty() && now - submittedAt.values().iterator().next() >= CODEC_STALL_MS) {
                        throw new IllegalStateException("decoder produced no output");
                    }
                    if (pending == null) {
                        continue;
                    }
                    int index = codec.dequeueInputBuffer(4_000);
                    if (index < 0) {
                        if (now - pendingSince >= CODEC_STALL_MS) {
                            throw new IllegalStateException("decoder has no input buffer");
                        }
                        // Backpressure: hold exactly this compressed picture until the codec accepts it.
                        continue;
                    }
                    ByteBuffer input = codec.getInputBuffer(index);
                    int bytes = pending.length - HEADER_BYTES;
                    if (input == null || input.capacity() < bytes) {
                        minimumInputBytes = Math.max(minimumInputBytes, bytes);
                        throw new IllegalStateException("decoder input buffer is too small");
                    }
                    input.clear();
                    input.put(pending, HEADER_BYTES, bytes);
                    int flags = (readBeInt(pending, 12) & KEY_FRAME) != 0 ? MediaCodec.BUFFER_FLAG_KEY_FRAME : 0;
                    codec.queueInputBuffer(index, 0, bytes, tag, flags);
                    submittedAt.put(tag, now);
                    pending = null;
                } catch (Exception failure) {
                    if (failure instanceof InterruptedException) {
                        Thread.currentThread().interrupt();
                        break;
                    }
                    Log.w("QuietDeskVideo", "Resetting the video decoder", failure);
                    if (!recoveryRequested && running.get()) {
                        long failedTag = pending != null ? tag
                                : submittedAt.isEmpty() ? 0 : submittedAt.keySet().iterator().next();
                        if (failedTag != 0) {
                            recoveryRequested = NativeBridge.viewerFinishVideoFrame(sessionHandle, failedTag, false);
                        }
                    }
                    if (codec != null) {
                        safeRelease(codec);
                        codec = null;
                    }
                    configuredCodec = -1;
                    submittedAt.clear();
                    pending = null;
                }
            }
        } finally {
            if (codec != null) {
                safeRelease(codec);
            }
            // Surface destruction may leave the final submitted frame with no output callback.
            long unfinished = pending != null ? tag : submittedAt.isEmpty() ? 0 : submittedAt.keySet().iterator().next();
            if (!recoveryRequested && unfinished != 0) {
                NativeBridge.viewerFinishVideoFrame(sessionHandle, unfinished, false);
            }
            submittedAt.clear();
        }
    }

    private void drainOutput(MediaCodec codec, MediaCodec.BufferInfo info, long timeoutUs) {
        while (running.get()) {
            int index = codec.dequeueOutputBuffer(info, timeoutUs);
            timeoutUs = 0;
            if (index >= 0) {
                long tag = info.presentationTimeUs;
                boolean picture = (info.flags & (MediaCodec.BUFFER_FLAG_CODEC_CONFIG | MediaCodec.BUFFER_FLAG_END_OF_STREAM)) == 0
                        && submittedAt.remove(tag) != null;
                // A network epoch may have retired this exact submission while MediaCodec was working.
                boolean render = picture && NativeBridge.viewerFinishVideoFrame(sessionHandle, tag, true);
                codec.releaseOutputBuffer(index, render);
                if (render && !renderedOnce) {
                    renderedOnce = true;
                    if (onFirstFrameRendered != null) {
                        onFirstFrameRendered.run();
                    }
                }
            } else if (index == MediaCodec.INFO_OUTPUT_FORMAT_CHANGED) {
                MediaFormat fmt = codec.getOutputFormat();
                if (fmt.containsKey(MediaFormat.KEY_WIDTH) && fmt.containsKey(MediaFormat.KEY_HEIGHT)) {
                    streamWidth = fmt.getInteger(MediaFormat.KEY_WIDTH);
                    streamHeight = fmt.getInteger(MediaFormat.KEY_HEIGHT);
                }
            } else {
                break;
            }
        }
    }

    private MediaCodec createConfiguredDecoder(int codecId, int minimumInputBytes) throws Exception {
        String mime = codecId == 1 ? MediaFormat.MIMETYPE_VIDEO_HEVC : MediaFormat.MIMETYPE_VIDEO_AVC;
        MediaCodec decoder = MediaCodec.createDecoderByType(mime);
        try {
            MediaFormat format = MediaFormat.createVideoFormat(mime, streamWidth, streamHeight);
            format.setInteger(MediaFormat.KEY_PRIORITY, 0);
            // Some codecs otherwise choose an input buffer smaller than a detailed desktop IDR.
            format.setInteger(MediaFormat.KEY_MAX_INPUT_SIZE, Math.max(minimumInputBytes, streamWidth * streamHeight * 3 / 4));
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R
                    && decoder.getCodecInfo().getCapabilitiesForType(mime)
                            .isFeatureSupported(MediaCodecInfo.CodecCapabilities.FEATURE_LowLatency)) {
                format.setInteger(MediaFormat.KEY_LOW_LATENCY, 1);
            }
            decoder.configure(format, surface, null, 0);
            decoder.start();
            return decoder;
        } catch (Exception failure) {
            safeRelease(decoder);
            throw failure;
        }
    }

    private static void safeRelease(MediaCodec codec) {
        try {
            codec.stop();
        } catch (Exception ignored) {
        }
        try {
            codec.release();
        } catch (Exception ignored) {
        }
    }

    private static int readBeInt(byte[] buf, int offset) {
        return ((buf[offset] & 0xFF) << 24)
                | ((buf[offset + 1] & 0xFF) << 16)
                | ((buf[offset + 2] & 0xFF) << 8)
                | (buf[offset + 3] & 0xFF);
    }
}
