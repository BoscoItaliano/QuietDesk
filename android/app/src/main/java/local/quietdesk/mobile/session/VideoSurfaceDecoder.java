package local.quietdesk.mobile.session;

import android.media.MediaCodec;
import android.media.MediaFormat;
import android.os.Build;
import android.view.Surface;
import java.nio.ByteBuffer;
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
        int activeCodecType = -1;
        MediaCodec.BufferInfo bufferInfo = new MediaCodec.BufferInfo();

        try {
            while (running.get() && !Thread.currentThread().isInterrupted()) {
                byte[] packet = NativeBridge.viewerPopVideoFrame(sessionHandle);
                if (packet == null) {
                    if (codec != null) {
                        drainOutput(codec, bufferInfo, 4_000);
                    } else {
                        Thread.sleep(4);
                    }
                    continue;
                }
                if (packet.length <= 16) {
                    continue;
                }

                int sequence = readBeInt(packet, 0);
                int codecId = readBeInt(packet, 4); // 0 = H.264, 1 = HEVC
                int isKeyFrame = readBeInt(packet, 8);

                if (codec == null || codecId != activeCodecType) {
                    if (codec != null) {
                        safeRelease(codec);
                        codec = null;
                    }
                    codec = createConfiguredDecoder(codecId, streamWidth, streamHeight);
                    if (codec == null) {
                        Thread.sleep(10);
                        continue;
                    }
                    activeCodecType = codecId;
                    configuredCodec = codecId;
                }

                try {
                    int inIndex = codec.dequeueInputBuffer(10_000);
                    if (inIndex >= 0) {
                        ByteBuffer inputBuffer = codec.getInputBuffer(inIndex);
                        if (inputBuffer != null) {
                            inputBuffer.clear();
                            int annexBLen = packet.length - 16;
                            inputBuffer.put(packet, 16, annexBLen);
                            int flags = isKeyFrame != 0 ? MediaCodec.BUFFER_FLAG_KEY_FRAME : 0;
                            long ptsUs = sequence & 0xFFFF_FFFFL;
                            codec.queueInputBuffer(inIndex, 0, annexBLen, ptsUs, flags);
                        }
                    }
                    drainOutput(codec, bufferInfo, 2_000);
                } catch (IllegalStateException resetNeeded) {
                    safeRelease(codec);
                    codec = null;
                    activeCodecType = -1;
                }
            }
        } catch (InterruptedException ignored) {
            Thread.currentThread().interrupt();
        } finally {
            if (codec != null) {
                safeRelease(codec);
            }
        }
    }

    private void drainOutput(MediaCodec codec, MediaCodec.BufferInfo info, long timeoutUs) {
        while (running.get()) {
            int outIndex = codec.dequeueOutputBuffer(info, timeoutUs);
            timeoutUs = 0; // Only wait on the first poll per cycle.
            if (outIndex >= 0) {
                int seq = (int) info.presentationTimeUs;
                codec.releaseOutputBuffer(outIndex, true);
                NativeBridge.viewerDecoded(sessionHandle, seq);
                if (!renderedOnce) {
                    renderedOnce = true;
                    if (onFirstFrameRendered != null) {
                        onFirstFrameRendered.run();
                    }
                }
            } else if (outIndex == MediaCodec.INFO_OUTPUT_FORMAT_CHANGED) {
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

    private MediaCodec createConfiguredDecoder(int codecId, int width, int height) {
        String mime = codecId == 1 ? MediaFormat.MIMETYPE_VIDEO_HEVC : MediaFormat.MIMETYPE_VIDEO_AVC;
        try {
            MediaCodec decoder = MediaCodec.createDecoderByType(mime);
            MediaFormat format = MediaFormat.createVideoFormat(mime, Math.max(2, width), Math.max(2, height));
            format.setInteger(MediaFormat.KEY_PRIORITY, 0);
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) {
                format.setInteger(MediaFormat.KEY_LOW_LATENCY, 1);
            }
            decoder.configure(format, surface, null, 0);
            decoder.start();
            return decoder;
        } catch (Exception ignored) {
            return null;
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
