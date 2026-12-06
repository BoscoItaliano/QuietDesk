#include <libavcodec/avcodec.h>
#include <libavutil/opt.h>
#include <libswscale/swscale.h>
#include <systemd/sd-bus.h>
#include <systemd/sd-login.h>
#include <unistd.h>
#include <xcb/xcb.h>
#include <xcb/xtest.h>
#include <stdint.h>
#include <stdlib.h>
#include <string.h>

typedef struct {
    char *id, *path;
    sd_bus *bus;
    int interrupted;
} Login;

void qd_login_free(Login *login) {
    if (!login) return;
    sd_bus_unref(login->bus);
    free(login->path);
    free(login->id);
    free(login);
}

static int session_changed(sd_bus_message *message, void *data, sd_bus_error *error) {
    (void)error;
    Login *login = data;
    if (sd_bus_message_is_signal(message, "org.freedesktop.login1.Session", "Lock")) {
        login->interrupted = 3;
        return 0;
    }
    const char *interface;
    if (sd_bus_message_read(message, "s", &interface) <= 0 ||
        strcmp(interface, "org.freedesktop.login1.Session")) return 0;
    if (sd_bus_message_enter_container(message, 'a', "{sv}") <= 0) return 0;
    while (sd_bus_message_enter_container(message, 'e', "sv") > 0) {
        const char *key;
        int value;
        if (sd_bus_message_read(message, "s", &key) <= 0) break;
        if ((!strcmp(key, "Active") || !strcmp(key, "LockedHint")) &&
            sd_bus_message_enter_container(message, 'v', "b") > 0) {
            if (sd_bus_message_read(message, "b", &value) <= 0) break;
            if (!strcmp(key, "LockedHint") && value) login->interrupted = 3;
            if (!strcmp(key, "Active") && !value) login->interrupted = 2;
            if (sd_bus_message_exit_container(message) < 0) break;
        } else if (sd_bus_message_skip(message, "v") < 0) break;
        if (sd_bus_message_exit_container(message) < 0) break;
    }
    return 0;
}

// 0 = available, 1 = session gone, 2 = inactive, 3 = locked, 4 = cannot verify.
int qd_login_status(Login *login) {
    for (int i = 0; i < 32 && !login->interrupted; ++i) {
        int pending = sd_bus_process(login->bus, NULL);
        if (pending < 0) return 4;
        if (!pending) break;
    }
    if (login->interrupted) return login->interrupted;
    char *state = NULL;
    if (sd_session_get_state(login->id, &state) < 0) return 1;
    int available = !strcmp(state, "active") ? 0 : !strcmp(state, "closing") ? 1 : 2;
    free(state);
    if (available) return available;
    int locked;
    int rc = sd_bus_get_property_trivial(login->bus, "org.freedesktop.login1",
        login->path, "org.freedesktop.login1.Session", "LockedHint", NULL, 'b', &locked);
    if (rc < 0) return 4;
    return locked ? 3 : 0;
}

static int matches_display(const char *id, const char *display) {
    char *type = NULL, *registered = NULL;
    uid_t uid;
    int matches = sd_session_get_uid(id, &uid) >= 0 && uid == getuid()
        && sd_session_is_remote(id) == 0
        && sd_session_get_type(id, &type) >= 0
        && (display ? sd_session_is_active(id) > 0 && !strcmp(type, "x11")
            && sd_session_get_display(id, &registered) >= 0 && !strcmp(registered, display)
            : !strcmp(type, "wayland"));
    free(registered);
    free(type);
    return matches;
}

static char *login_for_display(const char *display) {
    char *id = NULL;
    if (display && sd_pid_get_session(0, &id) >= 0) {
        if (matches_display(id, display)) return id;
        free(id);
        return NULL;
    }

    // Launchers in the same user's systemd app scope may have no PID session.
    char **sessions = NULL;
    int count = sd_uid_get_sessions(getuid(), display != NULL, &sessions);
    int matches = 0;
    for (int i = 0; i < count; ++i) {
        if (matches_display(sessions[i], display) && ++matches == 1)
            id = strdup(sessions[i]);
        free(sessions[i]);
    }
    free(sessions);
    if (matches == 1) {
        char *process_session = NULL;
        int has_session = sd_pid_get_session(0, &process_session) >= 0;
        int expected = !has_session || !strcmp(process_session, id);
        free(process_session);
        if (expected) return id;
    }
    free(id);
    return NULL;
}

Login *qd_login_open(int wayland) {
    if (!getuid() || getuid() != geteuid()) return NULL;
    const char *display = wayland ? NULL : getenv("DISPLAY");
    if (!wayland && (!display || display[0] != ':' || !display[1] ||
        display[1 + strspn(display + 1, "0123456789")] != '\0')) return NULL;

    Login *login = calloc(1, sizeof(*login));
    if (!login) return NULL;
    sd_bus_message *reply = NULL;
    const char *path = NULL;
    login->id = login_for_display(display);
    int valid = login->id
        && sd_bus_new(&login->bus) >= 0
        && sd_bus_set_address(login->bus, "unix:path=/run/dbus/system_bus_socket") >= 0
        && sd_bus_set_bus_client(login->bus, 1) >= 0
        && sd_bus_start(login->bus) >= 0
        && sd_bus_set_method_call_timeout(login->bus, 250000) >= 0
        && sd_bus_call_method(login->bus, "org.freedesktop.login1", "/org/freedesktop/login1",
            "org.freedesktop.login1.Manager", "GetSession", NULL, &reply, "s", login->id) >= 0
        && sd_bus_message_read(reply, "o", &path) > 0
        && (login->path = strdup(path))
        && (!wayland || (sd_bus_match_signal(login->bus, NULL, "org.freedesktop.login1", path,
                "org.freedesktop.login1.Session", "Lock", session_changed, login) >= 0
            && sd_bus_match_signal(login->bus, NULL, "org.freedesktop.login1", path,
                "org.freedesktop.DBus.Properties", "PropertiesChanged", session_changed, login) >= 0))
        && qd_login_status(login) == 0;
    sd_bus_message_unref(reply);
    if (valid) return login;
    qd_login_free(login);
    return NULL;
}

typedef struct {
    xcb_connection_t *connection;
    xcb_window_t root;
    int control;
} Screen;

void qd_screen_free(Screen *screen) {
    if (!screen) return;
    xcb_disconnect(screen->connection);
    free(screen);
}

Screen *qd_screen_open(void) {
    Screen *screen = calloc(1, sizeof(*screen));
    if (!screen) return NULL;
    int number;
    screen->connection = xcb_connect(NULL, &number);
    if (xcb_connection_has_error(screen->connection)) goto fail;
    const xcb_setup_t *setup = xcb_get_setup(screen->connection);
    if (number != 0 || setup->image_byte_order != XCB_IMAGE_ORDER_LSB_FIRST) goto fail;
    const xcb_screen_t *root = xcb_setup_roots_iterator(setup).data;
    int supported = 0;
    for (xcb_format_iterator_t fmt = xcb_setup_pixmap_formats_iterator(setup);
         fmt.rem; xcb_format_next(&fmt)) {
        if (fmt.data->depth == root->root_depth && fmt.data->bits_per_pixel == 32)
            supported = 1;
    }
    if (!supported) goto fail;
    supported = 0;
    for (xcb_depth_iterator_t depth = xcb_screen_allowed_depths_iterator(root);
         depth.rem; xcb_depth_next(&depth)) {
        for (xcb_visualtype_iterator_t v = xcb_depth_visuals_iterator(depth.data);
             v.rem; xcb_visualtype_next(&v)) {
            if (v.data->visual_id == root->root_visual &&
                v.data->_class == XCB_VISUAL_CLASS_TRUE_COLOR &&
                v.data->red_mask == 0xff0000 && v.data->green_mask == 0xff00 &&
                v.data->blue_mask == 0xff) supported = 1;
        }
    }
    if (!supported) goto fail;
    screen->root = root->root;
    screen->control = xcb_get_extension_data(screen->connection, &xcb_test_id)->present;
    return screen;
fail:
    qd_screen_free(screen);
    return NULL;
}

int qd_screen_control(Screen *screen) { return screen->control; }

uint32_t qd_screen_size(Screen *screen) {
    xcb_get_geometry_reply_t *geometry = xcb_get_geometry_reply(screen->connection,
        xcb_get_geometry(screen->connection, screen->root), NULL);
    if (!geometry) return 0;
    uint32_t size = ((uint32_t)geometry->width << 16) | geometry->height;
    free(geometry);
    return size;
}

int qd_screen_input(Screen *screen, uint8_t type, uint8_t detail, int16_t x, int16_t y) {
    xcb_void_cookie_t cookie = xcb_test_fake_input_checked(screen->connection, type,
        detail, XCB_CURRENT_TIME, screen->root, x, y, 0);
    xcb_generic_error_t *error = xcb_request_check(screen->connection, cookie);
    int ok = !error && !xcb_connection_has_error(screen->connection);
    free(error);
    return ok;
}

typedef struct {
    Screen *screen;
    AVCodecContext *context;
    AVFrame *frame;
    AVPacket *packet;
    struct SwsContext *scale;
    uint32_t size;
    int64_t pts;
    xcb_get_image_reply_t *previous;
    int settle;
} Encoder;

void qd_encoder_free(Encoder *encoder) {
    if (!encoder) return;
    avcodec_free_context(&encoder->context);
    av_frame_free(&encoder->frame);
    av_packet_free(&encoder->packet);
    sws_freeContext(encoder->scale);
    free(encoder->previous);
    qd_screen_free(encoder->screen);
    free(encoder);
}

Encoder *qd_encoder_open(uint32_t size, int width, int height, int fps, int mbps, int portal) {
    const AVCodec *codec = avcodec_find_encoder_by_name("libx264");
    if (!codec) return NULL;
    Encoder *encoder = calloc(1, sizeof(*encoder));
    if (!encoder) return NULL;
    if (!portal) encoder->screen = qd_screen_open();
    encoder->context = avcodec_alloc_context3(codec);
    encoder->frame = av_frame_alloc();
    encoder->packet = av_packet_alloc();
    encoder->size = size;
    if ((!portal && !encoder->screen) || !encoder->context || !encoder->frame || !encoder->packet) goto fail;
    AVCodecContext *ctx = encoder->context;
    ctx->width = width;
    ctx->height = height;
    ctx->pix_fmt = AV_PIX_FMT_YUV420P;
    ctx->time_base = (AVRational){1, fps};
    ctx->framerate = (AVRational){fps, 1};
    ctx->bit_rate = (int64_t)mbps * 1000000;
    ctx->rc_max_rate = ctx->bit_rate;
    ctx->rc_buffer_size = ctx->bit_rate;
    ctx->thread_count = 2;
    ctx->gop_size = fps * 2;
    ctx->max_b_frames = 0;
    av_opt_set(ctx->priv_data, "preset", "ultrafast", 0);
    av_opt_set(ctx->priv_data, "tune", "zerolatency", 0);
    av_opt_set(ctx->priv_data, "profile", "baseline", 0);
    av_opt_set(ctx->priv_data, "x264-params", "annexb=1:repeat-headers=1", 0);
    if (avcodec_open2(ctx, codec, NULL) < 0) goto fail;
    encoder->frame->width = width;
    encoder->frame->height = height;
    encoder->frame->format = ctx->pix_fmt;
    if (av_frame_get_buffer(encoder->frame, 0) < 0) goto fail;
    encoder->scale = sws_getContext(size >> 16, size & 0xffff, AV_PIX_FMT_BGR0, width,
        height, ctx->pix_fmt, SWS_FAST_BILINEAR, NULL, NULL, NULL);
    if (encoder->scale) return encoder;
fail:
    qd_encoder_free(encoder);
    return NULL;
}

int qd_encoder_pixels(Encoder *encoder, int key, const uint8_t *pixels, int pitch,
                      const uint8_t **bytes) {
    const uint8_t *source[] = {pixels};
    int stride[] = {pitch};
    int height = encoder->size & 0xffff;
    if (av_frame_make_writable(encoder->frame) < 0 ||
        sws_scale(encoder->scale, source, stride, 0, height,
                  encoder->frame->data, encoder->frame->linesize) != encoder->frame->height) return -1;
    encoder->frame->pict_type = key ? AV_PICTURE_TYPE_I : AV_PICTURE_TYPE_NONE;
    encoder->frame->pts = encoder->pts++;
    av_packet_unref(encoder->packet);
    if (avcodec_send_frame(encoder->context, encoder->frame) < 0 ||
        avcodec_receive_packet(encoder->context, encoder->packet) < 0) return -1;
    *bytes = encoder->packet->data;
    return encoder->packet->size;
}

#define SETTLE_FRAMES 3

// A resize discards the frame and leaves the recovery transaction to the shared host.
int qd_encoder_frame(Encoder *encoder, int key, const uint8_t **bytes) {
    Screen *screen = encoder->screen;
    uint16_t width = encoder->size >> 16, height = encoder->size & 0xffff;
    uint32_t current = qd_screen_size(screen);
    if (!current) return -1;
    if (current != encoder->size) return 0;
    xcb_get_image_reply_t *image = xcb_get_image_reply(screen->connection,
        xcb_get_image(screen->connection, XCB_IMAGE_FORMAT_Z_PIXMAP, screen->root,
                      0, 0, width, height, UINT32_MAX), NULL);
    if (qd_screen_size(screen) != encoder->size) {
        free(image);
        return 0;
    }
    if (!image || xcb_get_image_data_length(image) != 4 * width * height) {
        free(image);
        return -1;
    }
    // An unchanged screen is not converted or encoded again. A few frames after the last change
    // are still sent so the encoder can finish refining the picture the viewer keeps looking at.
    size_t length = (size_t)4 * width * height;
    if (encoder->previous &&
        !memcmp(xcb_get_image_data(encoder->previous), xcb_get_image_data(image), length)) {
        if (!key && !encoder->settle) {
            free(image);
            return 0;
        }
        if (encoder->settle) encoder->settle--;
    } else {
        encoder->settle = SETTLE_FRAMES;
    }
    free(encoder->previous);
    encoder->previous = image;
    return qd_encoder_pixels(encoder, key, xcb_get_image_data(image), width * 4, bytes);
}
