#pragma once

#include <gtk/gtk.h>

typedef enum {
    DESK_MARK, DESK_COMPUTER, DESK_LAPTOP, DESK_TERMINAL, DESK_PHONE, DESK_GRID, DESK_ADD,
    DESK_INVITE, DESK_SHARE, DESK_NETWORK, DESK_ACCOUNT, DESK_SETTINGS, DESK_REFRESH, DESK_NEXT
} DeskIcon;

// The GTK symbolic icon theme may be present without an SVG pixbuf loader.
// Draw at the GTK logical scale, using the current text color for contrast.
static gboolean desk_draw_icon(GtkWidget *widget, cairo_t *cr, gpointer data) {
    DeskIcon shape = GPOINTER_TO_INT(data);
    int w = gtk_widget_get_allocated_width(widget), h = gtk_widget_get_allocated_height(widget);
    int size = GPOINTER_TO_INT(g_object_get_data(G_OBJECT(widget), "icon-size"));
    GtkStyleContext *style = gtk_widget_get_style_context(widget);
    gtk_render_background(style, cr, 0, 0, w, h);
    GdkRGBA color;
    gtk_style_context_get_color(style, gtk_widget_get_state_flags(widget), &color);
    gdk_cairo_set_source_rgba(cr, &color);
    cairo_save(cr);
    cairo_translate(cr, (w - size) / 2., (h - size) / 2.);
    cairo_scale(cr, size / 16., size / 16.);
    cairo_set_line_width(cr, 1.35);
    cairo_set_line_cap(cr, CAIRO_LINE_CAP_ROUND);
    cairo_set_line_join(cr, CAIRO_LINE_JOIN_ROUND);
    switch (shape) {
        case DESK_MARK:
            cairo_set_line_width(cr, 1.6);
            cairo_move_to(cr, 4, 11); cairo_line_to(cr, 1, 11); cairo_line_to(cr, 1, 1);
            cairo_line_to(cr, 11, 1); cairo_line_to(cr, 11, 4);
            cairo_rectangle(cr, 6, 6, 9, 9);
            break;
        case DESK_COMPUTER:
        case DESK_LAPTOP:
        case DESK_TERMINAL:
            cairo_rectangle(cr, 1.5, 2.5, 13, 9);
            if (shape == DESK_TERMINAL) {
                cairo_move_to(cr, 4, 5); cairo_line_to(cr, 6, 7); cairo_line_to(cr, 4, 9);
                cairo_move_to(cr, 8, 9); cairo_line_to(cr, 11, 9);
            }
            if (shape == DESK_LAPTOP) {
                cairo_move_to(cr, 1, 14); cairo_line_to(cr, 15, 14);
            } else {
                cairo_move_to(cr, 8, 12); cairo_line_to(cr, 8, 14);
                cairo_move_to(cr, 5, 14); cairo_line_to(cr, 11, 14);
            }
            break;
        case DESK_PHONE:
            cairo_rectangle(cr, 4, 1, 8, 14);
            cairo_move_to(cr, 7, 12.5); cairo_line_to(cr, 9, 12.5);
            break;
        case DESK_GRID:
            for (int i = 0; i < 4; i++) cairo_rectangle(cr, 1.5 + i % 2 * 8, 1.5 + i / 2 * 8, 5, 5);
            break;
        case DESK_ADD:
            cairo_move_to(cr, 8, 2); cairo_line_to(cr, 8, 14);
            cairo_move_to(cr, 2, 8); cairo_line_to(cr, 14, 8);
            break;
        case DESK_INVITE:
            cairo_rectangle(cr, 1.5, 3, 13, 10);
            cairo_move_to(cr, 2, 4); cairo_line_to(cr, 8, 9); cairo_line_to(cr, 14, 4);
            break;
        case DESK_SHARE:
            cairo_move_to(cr, 5, 6); cairo_line_to(cr, 8, 3); cairo_line_to(cr, 11, 6);
            cairo_move_to(cr, 8, 3); cairo_line_to(cr, 8, 11);
            cairo_move_to(cr, 3, 9); cairo_line_to(cr, 3, 14);
            cairo_line_to(cr, 13, 14); cairo_line_to(cr, 13, 9);
            break;
        case DESK_NETWORK:
            cairo_rectangle(cr, 6, 1.5, 4, 3.5);
            cairo_rectangle(cr, 1.5, 11, 4, 3.5);
            cairo_rectangle(cr, 10.5, 11, 4, 3.5);
            cairo_move_to(cr, 8, 5); cairo_line_to(cr, 8, 8);
            cairo_move_to(cr, 3.5, 11); cairo_line_to(cr, 3.5, 8);
            cairo_line_to(cr, 12.5, 8); cairo_line_to(cr, 12.5, 11);
            break;
        case DESK_ACCOUNT:
            cairo_arc(cr, 8, 5, 3.2, 0, 2 * G_PI);
            cairo_new_sub_path(cr);
            cairo_arc(cr, 8, 15, 5.5, G_PI + 0.16, 2 * G_PI - 0.16);
            break;
        case DESK_SETTINGS:
            cairo_arc(cr, 8, 8, 2, 0, 2 * G_PI);
            cairo_new_sub_path(cr);
            cairo_arc(cr, 8, 8, 5, 0, 2 * G_PI);
            cairo_translate(cr, 8, 8);
            for (int i = 0; i < 8; i++) {
                cairo_move_to(cr, 5, 0); cairo_line_to(cr, 6.8, 0);
                cairo_rotate(cr, G_PI_4);
            }
            break;
        case DESK_REFRESH:
            cairo_arc(cr, 8, 8, 5.7, 0, G_PI * 1.78);
            cairo_move_to(cr, 12.7, 1.3); cairo_line_to(cr, 12.7, 5.3); cairo_line_to(cr, 8.7, 5.3);
            break;
        case DESK_NEXT:
            cairo_move_to(cr, 6, 3); cairo_line_to(cr, 11, 8); cairo_line_to(cr, 6, 13);
            break;
    }
    cairo_stroke(cr);
    cairo_restore(cr);
    return FALSE;
}

static GtkWidget *desk_icon(DeskIcon shape, int size) {
    GtkWidget *area = gtk_drawing_area_new();
    gtk_widget_set_has_window(area, FALSE);
    gtk_widget_set_size_request(area, size, size);
    g_object_set_data(G_OBJECT(area), "icon-size", GINT_TO_POINTER(size));
    g_signal_connect(area, "draw", G_CALLBACK(desk_draw_icon), GINT_TO_POINTER(shape));
    return area;
}
