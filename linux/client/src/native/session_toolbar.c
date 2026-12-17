#include <SDL.h>
#include <pango/pangocairo.h>

#define HEADER_HEIGHT 42
#define BUTTON_TOP (HEADER_HEIGHT + 4)
#define BUTTON_HEIGHT 36
#define TOOLBAR_HEIGHT (BUTTON_TOP + BUTTON_HEIGHT + 4)
#define EDGE 12
#define BUTTON_GAP 6

enum {
    TOOLBAR_AUDIO = 1,
    TOOLBAR_CLIPBOARD = 2,
    TOOLBAR_MICROPHONE = 4,
    TOOLBAR_MIC_MUTE = 8
};

typedef struct {
    const char *title;
    int action;
    int required;
} ToolbarButton;

static const ToolbarButton buttons[] = {
    {"显示比例", 2, 0},
    {"远端声音", 3, TOOLBAR_AUDIO},
    {"声音输出", 6, TOOLBAR_AUDIO},
    {"发送文本", 4, TOOLBAR_CLIPBOARD},
    {"获取文本", 5, TOOLBAR_CLIPBOARD},
    {"会话麦克风", 7, TOOLBAR_MICROPHONE},
    {"切换静音", 8, TOOLBAR_MIC_MUTE},
    {"快捷键", 1, 0},
    {"断开连接", 9, 0},
};

int qd_toolbar_height(void) { return TOOLBAR_HEIGHT; }

static SDL_Rect button_rect(int width, unsigned index) {
    int count = SDL_arraysize(buttons);
    int usable = width - 2 * EDGE + BUTTON_GAP;
    int left = EDGE + (int)index * usable / count;
    int right = EDGE + (int)(index + 1) * usable / count - BUTTON_GAP;
    return (SDL_Rect){left, BUTTON_TOP, right - left, BUTTON_HEIGHT};
}

int qd_toolbar_action_at(int width, int x, int y, int capabilities) {
    SDL_Point point = {x, y};
    for (unsigned i = 0; i < SDL_arraysize(buttons); ++i) {
        SDL_Rect rect = button_rect(width, i);
        if (SDL_PointInRect(&point, &rect) && (buttons[i].required & capabilities) == buttons[i].required)
            return buttons[i].action;
    }
    return 0;
}

static void color(cairo_t *cr, unsigned rgb) {
    cairo_set_source_rgb(cr, ((rgb >> 16) & 255) / 255.0, ((rgb >> 8) & 255) / 255.0, (rgb & 255) / 255.0);
}

static void rounded(cairo_t *cr, SDL_Rect rect) {
    double r = 6, x = rect.x, y = rect.y, w = rect.w, h = rect.h;
    const double pi = G_PI;
    cairo_new_sub_path(cr);
    cairo_arc(cr, x + w - r, y + r, r, -pi / 2, 0);
    cairo_arc(cr, x + w - r, y + h - r, r, 0, pi / 2);
    cairo_arc(cr, x + r, y + h - r, r, pi / 2, pi);
    cairo_arc(cr, x + r, y + r, r, pi, 3 * pi / 2);
    cairo_close_path(cr);
}

static void text(cairo_t *cr, const char *value, const char *font, unsigned rgb,
                 SDL_Rect rect, int lines, PangoAlignment alignment, PangoEllipsizeMode overflow) {
    if (rect.w <= 0 || rect.h <= 0) return;
    PangoLayout *layout = pango_cairo_create_layout(cr);
    PangoFontDescription *description = pango_font_description_from_string(font);
    pango_layout_set_font_description(layout, description);
    pango_font_description_free(description);
    pango_layout_set_text(layout, value, -1);
    pango_layout_set_width(layout, rect.w * PANGO_SCALE);
    pango_layout_set_height(layout, -lines);
    pango_layout_set_wrap(layout, PANGO_WRAP_WORD_CHAR);
    pango_layout_set_ellipsize(layout, overflow);
    pango_layout_set_alignment(layout, alignment);
    PangoRectangle logical;
    pango_layout_get_pixel_extents(layout, NULL, &logical);
    cairo_save(cr);
    cairo_rectangle(cr, rect.x, rect.y, rect.w, rect.h);
    cairo_clip(cr);
    color(cr, rgb);
    cairo_move_to(cr, rect.x, rect.y + (rect.h - logical.height) / 2 - logical.y);
    pango_cairo_show_layout(cr, layout);
    cairo_restore(cr);
    g_object_unref(layout);
}

int qd_toolbar_draw(SDL_Renderer *renderer, int width, int height, int output_width, int output_height,
                    const char *heading, const char *status, int capabilities) {
    if (width < 1 || height < 1 || output_width < 1 || output_height < 1) return 0;
    int pixels = TOOLBAR_HEIGHT * output_height / height;
    if (pixels < 1) return 0;
    cairo_surface_t *surface = cairo_image_surface_create(CAIRO_FORMAT_ARGB32, output_width, pixels);
    if (cairo_surface_status(surface) != CAIRO_STATUS_SUCCESS) {
        cairo_surface_destroy(surface);
        return SDL_SetError("无法分配会话工具栏所需内存");
    }
    cairo_t *cr = cairo_create(surface);
    cairo_scale(cr, (double)output_width / width, (double)pixels / TOOLBAR_HEIGHT);
    color(cr, 0xf5f5f6);
    cairo_paint(cr);
    color(cr, 0xe4e7ea);
    cairo_rectangle(cr, 0, 0, width, HEADER_HEIGHT);
    cairo_fill(cr);
    color(cr, 0xd1d3d6);
    cairo_rectangle(cr, 0, TOOLBAR_HEIGHT - 1, width, 1);
    cairo_fill(cr);
    int tab = MIN(width * 3 / 10, 304);
    rounded(cr, (SDL_Rect){EDGE, 5, tab, HEADER_HEIGHT - 10});
    color(cr, 0xffffff);
    cairo_fill(cr);
    // The heading ends with the actual control mode. Keep that suffix even
    // when a long computer name has to be abbreviated.
    text(cr, heading, "Sans Bold 10", 0x1d1d1f, (SDL_Rect){EDGE + 11, 0, tab - 22, HEADER_HEIGHT},
         1, PANGO_ALIGN_LEFT, PANGO_ELLIPSIZE_MIDDLE);
    text(cr, status, "Sans 9", 0x41454d, (SDL_Rect){2 * EDGE + tab, 0, width - tab - 3 * EDGE, HEADER_HEIGHT},
         2, PANGO_ALIGN_LEFT, PANGO_ELLIPSIZE_END);
    for (unsigned i = 0; i < SDL_arraysize(buttons); ++i) {
        SDL_Rect rect = button_rect(width, i);
        gboolean enabled = (buttons[i].required & capabilities) == buttons[i].required;
        gboolean end = buttons[i].action == 9;
        if (i && (end || buttons[i].required != buttons[i - 1].required)) {
            color(cr, 0xd1d3d6);
            cairo_rectangle(cr, rect.x - BUTTON_GAP / 2, rect.y + 9, 1, rect.h - 18);
            cairo_fill(cr);
        }
        if (end) {
            rounded(cr, rect);
            color(cr, 0xffe8ea);
            cairo_fill(cr);
        }
        text(cr, buttons[i].title, "Sans 9.5", end ? 0xa42230 : enabled ? 0x1d1d1f : 0x777981,
             rect, 1, PANGO_ALIGN_CENTER, PANGO_ELLIPSIZE_END);
    }
    cairo_destroy(cr);
    cairo_surface_flush(surface);
    SDL_Texture *texture = SDL_CreateTexture(renderer, SDL_PIXELFORMAT_ARGB8888, SDL_TEXTUREACCESS_STATIC,
                                             output_width, pixels);
    int result = -1;
    if (texture) {
        result = SDL_UpdateTexture(texture, NULL, cairo_image_surface_get_data(surface),
                                   cairo_image_surface_get_stride(surface));
        if (!result) {
            SDL_Rect destination = {0, 0, output_width, pixels};
            result = SDL_RenderCopy(renderer, texture, NULL, &destination);
        }
        SDL_DestroyTexture(texture);
    }
    cairo_surface_destroy(surface);
    return result;
}
