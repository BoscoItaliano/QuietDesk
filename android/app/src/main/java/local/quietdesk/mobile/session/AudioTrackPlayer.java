package local.quietdesk.mobile.session;

import android.content.Context;
import android.media.AudioAttributes;
import android.media.AudioFocusRequest;
import android.media.AudioFormat;
import android.media.AudioManager;
import android.media.AudioTrack;
import java.util.concurrent.atomic.AtomicBoolean;
import local.quietdesk.mobile.core.NativeBridge;

/**
 * Low-latency 48 kHz stereo Float32 PCM output player draining Opus-decoded chunks
 * from `NativeBridge.viewerPopAudioPcm` with proper AudioFocus handling.
 */
public final class AudioTrackPlayer {
    private static final int SAMPLE_RATE = 48_000;

    private final Context appContext;
    private final long sessionHandle;
    private final AtomicBoolean running = new AtomicBoolean(false);
    private volatile boolean focusPaused = false;
    private Thread playThread;
    private AudioManager audioManager;
    private AudioFocusRequest focusRequest;

    public AudioTrackPlayer(Context context, long sessionHandle) {
        this.appContext = context.getApplicationContext();
        this.sessionHandle = sessionHandle;
    }

    public void start() {
        if (!running.compareAndSet(false, true)) {
            return;
        }
        requestAudioFocus();
        playThread = new Thread(this::playLoop, "quietdesk-audiotrack");
        playThread.setPriority(Thread.MAX_PRIORITY);
        playThread.start();
    }

    public void stop() {
        running.set(false);
        Thread t = playThread;
        playThread = null;
        if (t != null) {
            t.interrupt();
            try {
                t.join(400);
            } catch (InterruptedException ignored) {
                Thread.currentThread().interrupt();
            }
        }
        abandonAudioFocus();
    }

    private void requestAudioFocus() {
        audioManager = (AudioManager) appContext.getSystemService(Context.AUDIO_SERVICE);
        if (audioManager == null) {
            return;
        }
        AudioAttributes attrs = new AudioAttributes.Builder()
                .setUsage(AudioAttributes.USAGE_MEDIA)
                .setContentType(AudioAttributes.CONTENT_TYPE_MUSIC)
                .build();
        focusRequest = new AudioFocusRequest.Builder(AudioManager.AUDIOFOCUS_GAIN)
                .setAudioAttributes(attrs)
                .setWillPauseWhenDucked(false)
                .setOnAudioFocusChangeListener(change -> {
                    focusPaused = (change == AudioManager.AUDIOFOCUS_LOSS
                            || change == AudioManager.AUDIOFOCUS_LOSS_TRANSIENT);
                })
                .build();
        audioManager.requestAudioFocus(focusRequest);
    }

    private void abandonAudioFocus() {
        if (audioManager != null && focusRequest != null) {
            try {
                audioManager.abandonAudioFocusRequest(focusRequest);
            } catch (Exception ignored) {
            }
            focusRequest = null;
        }
    }

    private void playLoop() {
        AudioTrack track = null;
        try {
            int minBuf = AudioTrack.getMinBufferSize(
                    SAMPLE_RATE,
                    AudioFormat.CHANNEL_OUT_STEREO,
                    AudioFormat.ENCODING_PCM_FLOAT);
            int targetBuf = Math.max(minBuf, 960 * 2 * 4 * 3); // >= 60 ms stereo float

            AudioAttributes attrs = new AudioAttributes.Builder()
                    .setUsage(AudioAttributes.USAGE_MEDIA)
                    .setContentType(AudioAttributes.CONTENT_TYPE_MUSIC)
                    .build();
            AudioFormat fmt = new AudioFormat.Builder()
                    .setSampleRate(SAMPLE_RATE)
                    .setChannelMask(AudioFormat.CHANNEL_OUT_STEREO)
                    .setEncoding(AudioFormat.ENCODING_PCM_FLOAT)
                    .build();
            track = new AudioTrack.Builder()
                    .setAudioAttributes(attrs)
                    .setAudioFormat(fmt)
                    .setBufferSizeInBytes(targetBuf)
                    .setTransferMode(AudioTrack.MODE_STREAM)
                    .setPerformanceMode(AudioTrack.PERFORMANCE_MODE_LOW_LATENCY)
                    .build();
            track.play();

            while (running.get() && !Thread.currentThread().isInterrupted()) {
                float[] pcm = NativeBridge.viewerPopAudioPcm(sessionHandle);
                if (pcm == null || pcm.length == 0) {
                    Thread.sleep(5);
                    continue;
                }
                if (!focusPaused) {
                    track.write(pcm, 0, pcm.length, AudioTrack.WRITE_BLOCKING);
                }
            }
        } catch (InterruptedException ignored) {
            Thread.currentThread().interrupt();
        } catch (Exception ignored) {
        } finally {
            if (track != null) {
                try {
                    track.stop();
                } catch (Exception ignored) {
                }
                try {
                    track.release();
                } catch (Exception ignored) {
                }
            }
        }
    }
}
