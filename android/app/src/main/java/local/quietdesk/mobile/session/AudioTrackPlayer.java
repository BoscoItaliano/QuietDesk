package local.quietdesk.mobile.session;

import android.media.AudioAttributes;
import android.media.AudioFormat;
import android.media.AudioTrack;
import java.util.function.Supplier;

/** One device queue per decoded audio lane. The session owns focus for all lanes. */
final class AudioTrackPlayer {
    private final int usage;
    private final Supplier<float[]> pop;
    private volatile boolean running;
    private Thread worker;

    AudioTrackPlayer(int usage, Supplier<float[]> pop) {
        this.usage = usage;
        this.pop = pop;
    }

    void start() {
        running = true;
        worker = new Thread(this::playLoop, "quietdesk-audiotrack");
        worker.start();
    }

    void stop() {
        running = false;
        worker.interrupt();
        try {
            worker.join(100);
        } catch (InterruptedException e) {
            Thread.currentThread().interrupt();
        }
    }

    private void playLoop() {
        AudioTrack track = null;
        try {
            int minBuffer = AudioTrack.getMinBufferSize(48_000, AudioFormat.CHANNEL_OUT_STEREO,
                    AudioFormat.ENCODING_PCM_FLOAT);
            track = new AudioTrack.Builder()
                    .setAudioAttributes(new AudioAttributes.Builder().setUsage(usage).build())
                    .setAudioFormat(new AudioFormat.Builder().setSampleRate(48_000)
                            .setChannelMask(AudioFormat.CHANNEL_OUT_STEREO)
                            .setEncoding(AudioFormat.ENCODING_PCM_FLOAT).build())
                    .setBufferSizeInBytes(Math.max(minBuffer, 960 * 2 * 4 * 2))
                    .setTransferMode(AudioTrack.MODE_STREAM)
                    .setPerformanceMode(AudioTrack.PERFORMANCE_MODE_LOW_LATENCY)
                    .build();
            track.play();
            float[] pcm = null;
            int offset = 0;
            while (running) {
                if (pcm == null) {
                    pcm = pop.get();
                    offset = 0;
                }
                if (pcm == null) {
                    Thread.sleep(5);
                    continue;
                }
                int count = track.write(pcm, offset, pcm.length - offset, AudioTrack.WRITE_NON_BLOCKING);
                if (count < 0) break;
                offset += count;
                if (offset == pcm.length) pcm = null;
                else Thread.sleep(5);
            }
        } catch (InterruptedException e) {
            Thread.currentThread().interrupt();
        } catch (RuntimeException failure) {
            android.util.Log.w("QuietDeskAudio", "Unable to play session audio", failure);
        } finally {
            if (track != null) {
                try {
                    track.pause();
                    track.flush();
                } catch (IllegalStateException ignored) {
                }
                track.release();
            }
        }
    }
}
