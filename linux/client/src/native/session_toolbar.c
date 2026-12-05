#include <SDL.h>
#include <pango/pangocairo.h>

#define TOOLBAR_HEIGHT 117
#define BUTTON_TOP 73
#define BUTTON_HEIGHT 32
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
    {"Fit / Actual", 2, 0},
    {"Remote audio", 3, TOOLBAR_AUDIO},
    {"Audio output", 6, TOOLBAR_AUDIO},
    {"Send text", 4, TOOLBAR_CLIPBOARD},
    {"Get text", 5, TOOLBAR_CLIPBOARD},
    {"Microphone", 7, TOOLBAR_MICROPHONE},
    {"Mute mic", 8, TOOLBAR_MIC_MUTE},
    {"Shortcuts", 1, 0},
    {"Disconnect", 9, 0},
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
                 int x, int y, int width, int lines, gboolean centered) {
    PangoLayout *layout = pango_cairo_create_layout(cr);
    PangoFontDescription *description = pango_font_description_from_string(font);
    pango_layout_set_font_description(layout, description);
    pango_font_description_free(description);
    pango_layout_set_text(layout, value, -1);
    pango_layout_set_width(layout, width * PANGO_SCALE);
    pango_layout_set_height(layout, -lines);
    pango_layout_set_wrap(layout, PANGO_WRAP_WORD_CHAR);
    pango_layout_set_ellipsize(layout, PANGO_ELLIPSIZE_END);
    pango_layout_set_alignment(layout, centered ? PANGO_ALIGN_CENTER : PANGO_ALIGN_LEFT);
    color(cr, rgb);
    cairo_move_to(cr, x, y);
    pango_cairo_show_layout(cr, layout);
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
        return SDL_SetError("Cannot allocate session toolbar");
    }
    cairo_t *cr = cairo_create(surface);
    cairo_scale(cr, (double)output_width / width, (double)pixels / TOOLBAR_HEIGHT);
    color(cr, 0xf5f7fb);
    cairo_paint(cr);
    color(cr, 0xe2e9f2);
    cairo_rectangle(cr, 0, TOOLBAR_HEIGHT - 1, width, 1);
    cairo_fill(cr);
    text(cr, heading, "Sans Bold 10", 0x17253a, EDGE, 4, width - 2 * EDGE, 2, FALSE);
    text(cr, status, "Sans 9", 0x52647e, EDGE, 40, width - 2 * EDGE, 2, FALSE);
    for (unsigned i = 0; i < SDL_arraysize(buttons); ++i) {
        SDL_Rect rect = button_rect(width, i);
        gboolean enabled = (buttons[i].required & capabilities) == buttons[i].required;
        gboolean end = buttons[i].action == 9;
        rounded(cr, rect);
        color(cr, end ? 0xfff0f2 : enabled ? 0xffffff : 0xeef0f8);
        cairo_fill_preserve(cr);
        color(cr, end ? 0xf2c4cb : 0xe2e9f2);
        cairo_stroke(cr);
        text(cr, buttons[i].title, "Sans 9", end ? 0xa8273c : enabled ? 0x17253a : 0x606c80,
             rect.x + 2, rect.y + 8, rect.w - 4, 1, TRUE);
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
