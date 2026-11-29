package local.quietdesk.mobile.session;

import android.media.MediaCodec;
import android.media.MediaCodecInfo;
import android.media.MediaCodecList;
import android.media.MediaFormat;
import android.os.Build;
import android.os.SystemClock;
import android.util.Log;
import android.view.Surface;
import java.io.IOException;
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
    private String decoderComponent;
    private boolean standardLowLatency;
    private int unexpectedResets;
    private long lastOutputMs = -1;
    private long lastInputToOutputMs;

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

    public synchronized String diagnosticSummary() {
        String component = decoderComponent == null ? "等待创建" : decoderComponent;
        return "最近启动的解码组件 " + component
                + "\n启动时的标准低延迟模式 " + (decoderComponent == null ? "等待创建" : standardLowLatency ? "已启用" : "未启用")
                + "\n送入至解码输出 " + (lastOutputMs < 0 ? "暂无样本" : lastInputToOutputMs + " 毫秒")
                + "\n距最近解码输出 " + (lastOutputMs < 0 ? "暂无样本" : (SystemClock.elapsedRealtime() - lastOutputMs) + " 毫秒")
                + "\n解码异常重置 " + unexpectedResets + " 次";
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
        int inputOffset = HEADER_BYTES;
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
                            inputOffset = HEADER_BYTES;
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
                                boolean hevc = codecId == 1;
                                String mime = hevc ? MediaFormat.MIMETYPE_VIDEO_HEVC : MediaFormat.MIMETYPE_VIDEO_AVC;
                                MediaFormat format = MediaFormat.createVideoFormat(mime, streamWidth, streamHeight);
                                inputOffset = VideoCodecConfig.configure(format, hevc, pending, HEADER_BYTES);
                                codec = createConfiguredDecoder(mime, format,
                                        Math.max(minimumInputBytes, pending.length - inputOffset));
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
                    int bytes = pending.length - inputOffset;
                    if (input == null || input.capacity() < bytes) {
                        minimumInputBytes = Math.max(minimumInputBytes, bytes);
                        throw new IllegalStateException("decoder input buffer is too small");
                    }
                    input.clear();
                    input.put(pending, inputOffset, bytes);
                    int flags = (readBeInt(pending, 12) & KEY_FRAME) != 0 ? MediaCodec.BUFFER_FLAG_KEY_FRAME : 0;
                    codec.queueInputBuffer(index, 0, bytes, tag, flags);
                    submittedAt.put(tag, SystemClock.elapsedRealtime());
                    pending = null;
                } catch (Exception failure) {
                    if (!running.get()) {
                        break;
                    }
                    if (failure instanceof InterruptedException) {
                        Thread.currentThread().interrupt();
                        break;
                    }
                    synchronized (this) {
                        unexpectedResets++;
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
        int newest = -1;
        while (running.get()) {
            int index = codec.dequeueOutputBuffer(info, timeoutUs);
            timeoutUs = 0;
            if (index >= 0) {
                long tag = info.presentationTimeUs;
                boolean picture = (info.flags & (MediaCodec.BUFFER_FLAG_CODEC_CONFIG | MediaCodec.BUFFER_FLAG_END_OF_STREAM)) == 0;
                Long submitted = picture ? submittedAt.remove(tag) : null;
                // ACK all actual decoder outputs, including those superseded before presentation.
                if (submitted != null && NativeBridge.viewerFinishVideoFrame(sessionHandle, tag, true)) {
                    synchronized (this) {
                        lastOutputMs = SystemClock.elapsedRealtime();
                        lastInputToOutputMs = lastOutputMs - submitted;
                    }
                    int previous = newest;
                    newest = index;
                    index = previous;
                }
                if (index >= 0) {
                    codec.releaseOutputBuffer(index, false);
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
        // decodeLoop releases the whole codec (and all owned slots) on errors during draining.
        if (newest < 0) {
            return;
        }
        if (!running.get()) {
            codec.releaseOutputBuffer(newest, false);
            return;
        }
        // Input PTS is a receipt tag. SurfaceView needs a timestamp in its monotonic clock domain
        // so it can present or replace this image at the next vsync.
        codec.releaseOutputBuffer(newest, System.nanoTime());
        if (!renderedOnce) {
            renderedOnce = true;
            if (onFirstFrameRendered != null) {
                onFirstFrameRendered.run();
            }
        }
    }

    private MediaCodec createConfiguredDecoder(String mime, MediaFormat format, int minimumInputBytes) throws IOException {
        format.setInteger(MediaFormat.KEY_PRIORITY, 0);
        // Some codecs otherwise choose an input buffer smaller than a detailed desktop IDR.
        format.setInteger(MediaFormat.KEY_MAX_INPUT_SIZE, Math.max(minimumInputBytes, streamWidth * streamHeight * 3 / 4));
        MediaCodec decoder = MediaCodec.createDecoderByType(mime);
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) {
            String lowLatencyName = lowLatencyComponent(decoder, mime, format);
            if (lowLatencyName != null) {
                try {
                    if (!lowLatencyName.equals(decoder.getName())) {
                        safeRelease(decoder);
                        decoder = MediaCodec.createByCodecName(lowLatencyName);
                    }
                    return startDecoder(decoder, format, true);
                } catch (IOException | RuntimeException failure) {
                    Log.w("QuietDeskVideo", "Low latency unavailable on " + lowLatencyName + ", retrying the default decoder", failure);
                    decoder = MediaCodec.createDecoderByType(mime);
                }
            }
        }
        return startDecoder(decoder, format, false);
    }

    private static String lowLatencyComponent(MediaCodec decoder, String mime, MediaFormat format) {
        try {
            MediaCodecInfo preferred = decoder.getCodecInfo();
            if (supportsLowLatency(preferred, mime, format)) {
                return decoder.getName();
            }
            for (MediaCodecInfo info : new MediaCodecList(MediaCodecList.REGULAR_CODECS).getCodecInfos()) {
                if (!info.isEncoder() && !info.isAlias() && info.isHardwareAccelerated()
                        && !info.getCanonicalName().equals(preferred.getCanonicalName())
                        && supportsLowLatency(info, mime, format)) {
                    return info.getName();
                }
            }
        } catch (RuntimeException failure) {
            Log.w("QuietDeskVideo", "Unable to query low-latency decoder capabilities", failure);
        }
        return null;
    }

    private static boolean supportsLowLatency(MediaCodecInfo info, String mime, MediaFormat format) {
        try {
            MediaCodecInfo.CodecCapabilities caps = info.getCapabilitiesForType(mime);
            return caps.isFeatureSupported(MediaCodecInfo.CodecCapabilities.FEATURE_LowLatency)
                    && caps.isFormatSupported(format);
        } catch (IllegalArgumentException unsupportedType) {
            return false;
        }
    }

    private MediaCodec startDecoder(MediaCodec decoder, MediaFormat format, boolean lowLatency) {
        try {
            if (lowLatency) {
                format = new MediaFormat(format);
                format.setInteger(MediaFormat.KEY_LOW_LATENCY, 1);
            }
            decoder.configure(format, surface, null, 0);
            decoder.start();
            synchronized (this) {
                decoderComponent = decoder.getName();
                standardLowLatency = lowLatency;
            }
            return decoder;
        } catch (RuntimeException failure) {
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
