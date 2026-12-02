package local.quietdesk.mobile.session;

import android.content.Context;
import android.graphics.SurfaceTexture;
import android.media.MediaCodec;
import android.media.MediaCodecInfo;
import android.media.MediaFormat;
import android.os.SystemClock;
import android.util.Log;
import android.view.Surface;
import java.io.ByteArrayOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.nio.ByteBuffer;
import local.quietdesk.mobile.R;
import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;

final class ViewerVideoCapabilities {
    private static final String TAG = "QuietDeskVideo";
    private static final int MAX_RENDER_FRAME_RATE = 60;
    private static final int MAX_STREAM_MEGABITS = 100;

    private ViewerVideoCapabilities() {}

    static JSONArray detectDecoders(Context context) {
        JSONArray decoders = new JSONArray();
        JSONObject avc = detect(context, MediaFormat.MIMETYPE_VIDEO_AVC, "h264", false);
        // An unavailable platform report keeps the established AVC path.
        if (avc == null) avc = limits("h264", MAX_RENDER_FRAME_RATE, MAX_STREAM_MEGABITS);
        decoders.put(avc);
        JSONObject hevc = detect(context, MediaFormat.MIMETYPE_VIDEO_HEVC, "hevc", true);
        if (hevc != null) decoders.put(hevc);
        return decoders;
    }

    private static JSONObject detect(Context context, String mime, String codec, boolean hevc) {
        MediaCodec decoder = null;
        try {
            decoder = MediaCodec.createDecoderByType(mime);
            MediaCodecInfo.VideoCapabilities caps = decoder.getCodecInfo().getCapabilitiesForType(mime).getVideoCapabilities();
            int fps = Math.min(MAX_RENDER_FRAME_RATE, caps.getSupportedFrameRates().getUpper());
            int mbps = Math.min(MAX_STREAM_MEGABITS, caps.getBitrateRange().getUpper() / 1_000_000);
            if (hevc && !decodesHevcSample(context, decoder)) return null;
            Log.i(TAG, "Viewer decoder " + codec + " via " + decoder.getName() + ", limit " + fps + " fps / " + mbps + " Mbps");
            return limits(codec, fps, mbps);
        } catch (IOException | RuntimeException failure) {
            Log.i(TAG, "Viewer decoder capability unavailable for " + codec, failure);
            return null;
        } finally {
            if (decoder != null) {
                try {
                    decoder.release();
                } catch (RuntimeException failure) {
                    Log.w(TAG, "Could not release viewer capability decoder", failure);
                }
            }
        }
    }

    private static boolean decodesHevcSample(Context context, MediaCodec decoder) throws IOException {
        byte[] sample;
        try (InputStream input = context.getResources().openRawResource(R.raw.viewer_hevc_probe)) {
            ByteArrayOutputStream bytes = new ByteArrayOutputStream();
            byte[] block = new byte[1024];
            for (int count; (count = input.read(block)) != -1;) bytes.write(block, 0, count);
            sample = bytes.toByteArray();
        }
        MediaFormat format = MediaFormat.createVideoFormat(MediaFormat.MIMETYPE_VIDEO_HEVC, 128, 128);
        int picture = VideoCodecConfig.configure(format, true, sample, 0);
        SurfaceTexture texture = new SurfaceTexture(false);
        Surface surface = new Surface(texture);
        try {
            decoder.configure(format, surface, null, 0);
            decoder.start();
            try {
                int input = decoder.dequeueInputBuffer(100_000);
                if (input < 0) return false;
                ByteBuffer buffer = decoder.getInputBuffer(input);
                if (buffer == null || buffer.remaining() < sample.length - picture) return false;
                buffer.put(sample, picture, sample.length - picture);
                decoder.queueInputBuffer(input, 0, sample.length - picture, 1, MediaCodec.BUFFER_FLAG_END_OF_STREAM);
                MediaCodec.BufferInfo info = new MediaCodec.BufferInfo();
                long deadline = SystemClock.elapsedRealtime() + 400;
                while (!Thread.currentThread().isInterrupted() && SystemClock.elapsedRealtime() < deadline) {
                    int output = decoder.dequeueOutputBuffer(info, 20_000);
                    if (output < 0) continue;
                    boolean decoded = info.size > 0 && info.presentationTimeUs == 1
                            && (info.flags & MediaCodec.BUFFER_FLAG_CODEC_CONFIG) == 0;
                    decoder.releaseOutputBuffer(output, false);
                    if (decoded) return true;
                    if ((info.flags & MediaCodec.BUFFER_FLAG_END_OF_STREAM) != 0) return false;
                }
                Log.i(TAG, "HEVC capability probe produced no picture");
                return false;
            } finally {
                decoder.stop();
            }
        } finally {
            surface.release();
            texture.release();
        }
    }

    private static JSONObject limits(String codec, int fps, int mbps) {
        try {
            return new JSONObject().put("codec", codec).put("maximumFrameRate", fps).put("maximumMegabits", mbps);
        } catch (JSONException impossible) {
            throw new AssertionError(impossible);
        }
    }
}
