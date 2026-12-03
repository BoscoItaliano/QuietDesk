#include <pipewire/pipewire.h>
#include <spa/param/audio/format-utils.h>
#include <stdlib.h>
#include <string.h>

#define PCM_LIMIT (1920 * 4)

typedef struct {
    struct pw_thread_loop *loop;
    struct pw_stream *stream;
    bool capture;
    bool published;
    size_t length;
    unsigned char pcm[PCM_LIMIT];
} Microphone;

static void append(Microphone *mic, const void *bytes, size_t count) {
    const unsigned char *samples = bytes;
    if (count > PCM_LIMIT) {
        samples += count - PCM_LIMIT;
        count = PCM_LIMIT;
    }
    if (mic->length + count > PCM_LIMIT) {
        size_t discard = mic->length + count - PCM_LIMIT;
        mic->length -= discard;
        memmove(mic->pcm, mic->pcm + discard, mic->length);
    }
    memcpy(mic->pcm + mic->length, samples, count);
    mic->length += count;
}

static void take(Microphone *mic, void *output, size_t count) {
    memcpy(output, mic->pcm, count);
    mic->length -= count;
    memmove(mic->pcm, mic->pcm + count, mic->length);
}

static void process(void *data) {
    Microphone *mic = data;
    struct pw_buffer *buffer = pw_stream_dequeue_buffer(mic->stream);
    if (!buffer) return;
    if (!buffer->buffer->n_datas) {
        pw_stream_queue_buffer(mic->stream, buffer);
        return;
    }
    struct spa_data *samples = &buffer->buffer->datas[0];
    if (samples->data && samples->maxsize && samples->chunk) {
        struct spa_chunk *chunk = samples->chunk;
        if (mic->capture) {
            size_t offset = chunk->offset % samples->maxsize;
            size_t count = SPA_MIN(chunk->size, samples->maxsize - offset) & ~(size_t)1;
            if (chunk->flags & SPA_CHUNK_FLAG_EMPTY) {
                static const unsigned char silence[PCM_LIMIT] = {0};
                append(mic, silence, SPA_MIN(count, sizeof(silence)));
            } else if (!(chunk->flags & SPA_CHUNK_FLAG_CORRUPTED)) {
                append(mic, (const unsigned char *)samples->data + offset, count);
            }
        } else {
            size_t capacity = samples->maxsize / 2;
            size_t frames = buffer->requested ? SPA_MIN(buffer->requested, capacity) : capacity;
            size_t bytes = frames * 2;
            size_t ready = SPA_MIN(mic->length, bytes);
            take(mic, samples->data, ready);
            memset((unsigned char *)samples->data + ready, 0, bytes - ready);
            chunk->offset = 0;
            chunk->stride = 2;
            chunk->size = bytes;
        }
    }
    pw_stream_queue_buffer(mic->stream, buffer);
}

static void state_changed(void *data, enum pw_stream_state previous,
                          enum pw_stream_state state, const char *error) {
    (void)previous;
    (void)error;
    Microphone *mic = data;
    if (state >= PW_STREAM_STATE_PAUSED) mic->published = true;
}

static const struct pw_stream_events events = {
    PW_VERSION_STREAM_EVENTS,
    .process = process,
    .state_changed = state_changed,
};

void qd_microphone_close(Microphone *mic) {
    pw_thread_loop_stop(mic->loop);
    pw_stream_destroy(mic->stream);
    pw_thread_loop_destroy(mic->loop);
    free(mic);
}

Microphone *qd_microphone_open(const char *source_serial, const char *virtual_name) {
    pw_init(NULL, NULL);
    Microphone *mic = calloc(1, sizeof(*mic));
    if (!mic) return NULL;
    mic->capture = source_serial != NULL;
    mic->loop = pw_thread_loop_new("quietdesk-microphone", NULL);
    if (!mic->loop) {
        free(mic);
        return NULL;
    }
    struct pw_properties *props = mic->capture
        ? pw_properties_new(PW_KEY_MEDIA_CLASS, "Stream/Input/Audio",
                            PW_KEY_TARGET_OBJECT, source_serial,
                            PW_KEY_NODE_DONT_RECONNECT, "true",
                            "node.dont-fallback", "true",
                            "node.dont-move", "true", NULL)
        : pw_properties_new(PW_KEY_MEDIA_CLASS, "Audio/Source",
                            PW_KEY_NODE_NAME, virtual_name,
                            PW_KEY_NODE_DESCRIPTION, "QuietDesk Session Microphone",
                            PW_KEY_NODE_VIRTUAL, "true",
                            PW_KEY_PRIORITY_SESSION, "0", NULL);
    if (props) {
        mic->stream = pw_stream_new_simple(pw_thread_loop_get_loop(mic->loop),
            "QuietDesk Session Microphone", props, &events, mic);
    }
    if (!mic->stream) {
        pw_thread_loop_destroy(mic->loop);
        free(mic);
        return NULL;
    }
    unsigned char pod[256];
    struct spa_pod_builder builder = SPA_POD_BUILDER_INIT(pod, sizeof(pod));
    const struct spa_pod *format = spa_format_audio_raw_build(&builder, SPA_PARAM_EnumFormat,
        &SPA_AUDIO_INFO_RAW_INIT(.format = SPA_AUDIO_FORMAT_S16_LE, .rate = 48000,
                                .channels = 1, .position = { SPA_AUDIO_CHANNEL_MONO }));
    enum pw_stream_flags flags = PW_STREAM_FLAG_MAP_BUFFERS;
    if (mic->capture) flags |= PW_STREAM_FLAG_AUTOCONNECT;
    if (pw_stream_connect(mic->stream, mic->capture ? PW_DIRECTION_INPUT : PW_DIRECTION_OUTPUT,
                          PW_ID_ANY, flags, &format, 1) < 0 ||
        pw_thread_loop_start(mic->loop) < 0) {
        qd_microphone_close(mic);
        return NULL;
    }
    return mic;
}

int qd_microphone_status(Microphone *mic) {
    pw_thread_loop_lock(mic->loop);
    enum pw_stream_state state = pw_stream_get_state(mic->stream, NULL);
    int status = state == PW_STREAM_STATE_ERROR ||
        (mic->published && state == PW_STREAM_STATE_UNCONNECTED) ? -1 :
        state >= PW_STREAM_STATE_PAUSED ? 1 : 0;
    pw_thread_loop_unlock(mic->loop);
    return status;
}

bool qd_microphone_read(Microphone *mic, void *bytes, size_t count) {
    pw_thread_loop_lock(mic->loop);
    bool available = mic->length >= count;
    if (available) take(mic, bytes, count);
    pw_thread_loop_unlock(mic->loop);
    return available;
}

void qd_microphone_write(Microphone *mic, const void *bytes, size_t count) {
    pw_thread_loop_lock(mic->loop);
    append(mic, bytes, count);
    pw_thread_loop_unlock(mic->loop);
}

void qd_microphone_clear(Microphone *mic) {
    pw_thread_loop_lock(mic->loop);
    mic->length = 0;
    pw_thread_loop_unlock(mic->loop);
}
