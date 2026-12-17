#pragma once

#include <gtk/gtk.h>

static GtkWidget *desk_style(GtkWidget *widget, const char *name) {
    gtk_style_context_add_class(gtk_widget_get_style_context(widget), name);
    return widget;
}

// Keep the user's GTK palette, font scaling and focus indicators. All selectors
// are scoped to the QuietDesk window, including when another GTK dialog is open.
static void desk_install_theme(GtkWidget *window, const char *extra) {
    static const char base[] =
        "@define-color qd_canvas mix(@theme_base_color,@theme_fg_color,0.012);"
        "@define-color qd_side mix(@theme_base_color,@theme_fg_color,0.048);"
        "@define-color qd_rule mix(@theme_base_color,@theme_fg_color,0.13);"
        "@define-color qd_muted mix(@theme_base_color,@theme_fg_color,0.68);"
        "@define-color qd_hot mix(@theme_base_color,@theme_fg_color,0.085);"
        "@define-color qd_selected mix(@theme_base_color,@theme_fg_color,0.15);"
        "window.qd-desk { background: @qd_canvas; color: @theme_fg_color; }"
        ".qd-desk .muted { color: @qd_muted; }"
        ".qd-desk .page-title { font-weight: bold; font-size: 1.12em; }"
        ".qd-desk .card-title { font-weight: bold; font-size: 1.04em; }"
        ".qd-desk .card { padding: 15px; background: @theme_base_color;"
        "    border: 1px solid @qd_rule; border-radius: 10px; }"
        ".qd-desk .topbar { background: @theme_base_color; padding: 8px 24px;"
        "    border-bottom: 1px solid @qd_rule; min-height: 34px; }"
        ".qd-desk button:not(checkbutton) { background: @theme_base_color; box-shadow: none;"
        "    color: @theme_fg_color; text-shadow: none; border: 1px solid @qd_rule;"
        "    border-radius: 7px; padding: 5px 13px; min-height: 21px; }"
        ".qd-desk button:hover { background: @qd_hot; }"
        ".qd-desk button:active { background: @qd_selected; }"
        ".qd-desk button.primary { color: white; background: #0965c9; border-color: #0965c9; }"
        ".qd-desk button.primary:hover { background: #0755aa; }"
        ".qd-desk button:disabled { opacity: 0.6; }"
        ".qd-desk entry { border-radius: 7px; min-height: 32px; }"
        ".qd-desk separator { background: @qd_rule; }";
    desk_style(window, "qd-desk");
    g_autoptr(GtkCssProvider) provider = gtk_css_provider_new();
    g_autofree char *sheet = g_strconcat(base, extra, NULL);
    g_autoptr(GError) error = NULL;
    if (!gtk_css_provider_load_from_data(provider, sheet, -1, &error)) {
        g_warning("QuietDesk GTK theme: %s", error->message);
        return;
    }
    gtk_style_context_add_provider_for_screen(gtk_widget_get_screen(window),
        GTK_STYLE_PROVIDER(provider), GTK_STYLE_PROVIDER_PRIORITY_APPLICATION);
}
