#include "desk_theme.h"
#include "desk_icons.h"
#include <stdlib.h>
#include <signal.h>

typedef struct {
    GtkWidget *window, *title, *details, *start, *view, *control, *downgrade, *end;
    GtkWidget *mic_group, *mic_label, *mic_buttons, *mic_allow, *mic_stop;
    int action;
} Panel;

static volatile sig_atomic_t stop_requested;

static void request_stop(int signal_number) {
    (void)signal_number;
    stop_requested = 1;
}

static void choose(GtkButton *button, gpointer data) {
    Panel *panel = data;
    if (panel->action != 5)
        panel->action = GPOINTER_TO_INT(g_object_get_data(G_OBJECT(button), "action"));
}

static void stop(GtkWidget *widget, gpointer data) {
    (void)widget;
    ((Panel *)data)->action = 5;
}

static gboolean close_panel(GtkWidget *widget, GdkEvent *event, gpointer data) {
    (void)event;
    stop(widget, data);
    return TRUE;
}

static gboolean window_state(GtkWidget *widget, GdkEventWindowState *event, gpointer data) {
    if (event->new_window_state & GDK_WINDOW_STATE_ICONIFIED) stop(widget, data);
    return FALSE;
}

static GtkWidget *button(Panel *panel, GtkWidget *box, const char *label, int action) {
    GtkWidget *widget = gtk_button_new_with_label(label);
    gtk_widget_set_size_request(widget, -1, 40);
    gtk_box_pack_start(GTK_BOX(box), widget, TRUE, TRUE, 0);
    g_object_set_data(G_OBJECT(widget), "action", GINT_TO_POINTER(action));
    g_signal_connect(widget, "clicked", G_CALLBACK(choose), panel);
    return widget;
}

void qd_panel_state(Panel *panel, int state, const char *details, int can_control) {
    const char *titles[] = {"共享本机桌面", "正在等待主控端",
        "允许共享屏幕？", "正在共享 · 仅观看", "正在共享 · 可控制键鼠",
        "共享已停止", "正在等待系统授权"};
    gtk_label_set_text(GTK_LABEL(panel->title), titles[state]);
    gtk_label_set_text(GTK_LABEL(panel->details), details);
    const char *end_labels[] = {"关闭", "停止等待", "拒绝", "停止共享", "停止共享", "关闭", "取消"};
    gtk_button_set_label(GTK_BUTTON(panel->end), end_labels[state]);
    if (state >= 1 && state <= 4) desk_style(panel->end, "destructive-action");
    else gtk_style_context_remove_class(gtk_widget_get_style_context(panel->end), "destructive-action");
    gtk_widget_set_visible(panel->start, state == 0);
    gtk_widget_set_visible(panel->view, state == 2);
    gtk_widget_set_visible(panel->control, state == 2 && can_control);
    gtk_widget_set_visible(panel->downgrade, state == 4);
}

void qd_panel_microphone(Panel *panel, const char *label, int approve, int stop_mic) {
    gtk_widget_set_visible(panel->mic_group, *label || approve || stop_mic);
    gtk_label_set_text(GTK_LABEL(panel->mic_label), label);
    gtk_widget_set_visible(panel->mic_label, *label != '\0');
    gtk_widget_set_visible(panel->mic_allow, approve);
    gtk_widget_set_visible(panel->mic_buttons, approve || stop_mic);
    gtk_button_set_label(GTK_BUTTON(panel->mic_stop), approve ? "拒绝麦克风" : "停止麦克风");
    gtk_widget_set_visible(panel->mic_stop, stop_mic);
}

Panel *qd_panel_open(int wayland) {
    struct sigaction action = {0};
    action.sa_handler = request_stop;
    sigemptyset(&action.sa_mask);
    if (sigaction(SIGTERM, &action, NULL) || sigaction(SIGINT, &action, NULL) ||
        sigaction(SIGHUP, &action, NULL)) return NULL;
    gdk_set_allowed_backends(wayland ? "wayland" : "x11");
    if (!gtk_init_check(NULL, NULL)) return NULL;
    Panel *panel = calloc(1, sizeof(*panel));
    if (!panel) return NULL;
    panel->window = gtk_window_new(GTK_WINDOW_TOPLEVEL);
    gtk_window_set_title(GTK_WINDOW(panel->window), "QuietDesk 本机共享");
    gtk_window_set_keep_above(GTK_WINDOW(panel->window), TRUE);
    gtk_window_stick(GTK_WINDOW(panel->window));
    gtk_window_set_default_size(GTK_WINDOW(panel->window), 540, -1);
    gtk_window_set_resizable(GTK_WINDOW(panel->window), FALSE);
    desk_install_theme(panel->window,
        ".qd-desk .topbar { padding: 8px 18px; }"
        ".qd-desk .share-mark { color: #1976e4; }"
        ".qd-desk .share-details { padding: 14px 16px; border-radius: 9px; background: @qd_side; }"
        ".qd-desk button.destructive-action { color: white; background: #b12834; border-color: #b12834; }"
        ".qd-desk button.destructive-action:hover { background: #961923; }"
        ".qd-desk .mic-group { background: @theme_base_color; padding: 13px;"
        "    border-radius: 9px; border: 1px solid @qd_rule; }");
    g_signal_connect(panel->window, "delete-event", G_CALLBACK(close_panel), panel);
    g_signal_connect(panel->window, "unmap", G_CALLBACK(stop), panel);
    g_signal_connect(panel->window, "window-state-event", G_CALLBACK(window_state), panel);
    GtkWidget *shell = gtk_box_new(GTK_ORIENTATION_VERTICAL, 0);
    gtk_container_add(GTK_CONTAINER(panel->window), shell);
    GtkWidget *header = desk_style(gtk_box_new(GTK_ORIENTATION_HORIZONTAL, 10), "topbar");
    gtk_box_pack_start(GTK_BOX(shell), header, FALSE, FALSE, 0);
    gtk_box_pack_start(GTK_BOX(header), desk_style(desk_icon(DESK_SHARE, 19), "share-mark"), FALSE, FALSE, 0);
    panel->title = desk_style(gtk_label_new(NULL), "page-title");
    gtk_label_set_xalign(GTK_LABEL(panel->title), 0);
    gtk_box_pack_start(GTK_BOX(header), panel->title, TRUE, TRUE, 0);
    GtkWidget *layout = gtk_box_new(GTK_ORIENTATION_VERTICAL, 13);
    gtk_container_set_border_width(GTK_CONTAINER(layout), 18);
    gtk_box_pack_start(GTK_BOX(shell), layout, FALSE, FALSE, 0);
    panel->details = desk_style(gtk_label_new(NULL), "share-details");
    gtk_label_set_xalign(GTK_LABEL(panel->details), 0);
    gtk_label_set_line_wrap(GTK_LABEL(panel->details), TRUE);
    gtk_label_set_line_wrap_mode(GTK_LABEL(panel->details), PANGO_WRAP_WORD_CHAR);
    gtk_label_set_max_width_chars(GTK_LABEL(panel->details), 44);
    gtk_label_set_selectable(GTK_LABEL(panel->details), TRUE);
    gtk_box_pack_start(GTK_BOX(layout), panel->details, FALSE, FALSE, 0);
    GtkWidget *buttons = gtk_box_new(GTK_ORIENTATION_HORIZONTAL, 8);
    gtk_box_set_homogeneous(GTK_BOX(buttons), TRUE);
    gtk_box_pack_start(GTK_BOX(layout), buttons, FALSE, FALSE, 0);
    panel->end = button(panel, buttons, "关闭", 5);
    panel->start = desk_style(button(panel, buttons, "开启共享", 1), "primary");
    panel->view = button(panel, buttons, "允许仅观看", 2);
    panel->control = button(panel, buttons, "允许观看与控制", 3);
    panel->downgrade = button(panel, buttons, "切换为仅观看", 4);
    panel->mic_group = desk_style(gtk_box_new(GTK_ORIENTATION_VERTICAL, 10), "mic-group");
    gtk_box_pack_start(GTK_BOX(layout), panel->mic_group, FALSE, FALSE, 0);
    panel->mic_label = gtk_label_new(NULL);
    gtk_label_set_xalign(GTK_LABEL(panel->mic_label), 0);
    gtk_label_set_line_wrap(GTK_LABEL(panel->mic_label), TRUE);
    gtk_label_set_line_wrap_mode(GTK_LABEL(panel->mic_label), PANGO_WRAP_WORD_CHAR);
    gtk_label_set_max_width_chars(GTK_LABEL(panel->mic_label), 44);
    gtk_box_pack_start(GTK_BOX(panel->mic_group), panel->mic_label, FALSE, FALSE, 0);
    panel->mic_buttons = gtk_box_new(GTK_ORIENTATION_HORIZONTAL, 8);
    gtk_box_set_homogeneous(GTK_BOX(panel->mic_buttons), TRUE);
    gtk_box_pack_start(GTK_BOX(panel->mic_group), panel->mic_buttons, FALSE, FALSE, 0);
    panel->mic_allow = button(panel, panel->mic_buttons, "允许麦克风", 6);
    panel->mic_stop = button(panel, panel->mic_buttons, "停止麦克风", 7);
    gtk_widget_show_all(shell);
    qd_panel_microphone(panel, "", 0, 0);
    qd_panel_state(panel, 0, "开启共享后会生成配对码，停止共享时失效。每次连接都需要你确认。", 0);
    gtk_widget_show(panel->window);
    gtk_label_select_region(GTK_LABEL(panel->details), 0, 0);
    return panel;
}

int qd_panel_poll(Panel *panel) {
    for (int i = 0; i < 32 && g_main_context_iteration(NULL, FALSE); i++) {}
    int action = stop_requested ? 5 : panel->action;
    if (action != 5) panel->action = 0;
    return action;
}

void qd_panel_free(Panel *panel) {
    gtk_widget_destroy(panel->window);
    free(panel);
}

// These run on the thread that polls the panel, which owns the GTK main context.
char *qd_panel_clipboard_read(void) {
    return gtk_clipboard_wait_for_text(gtk_clipboard_get(GDK_SELECTION_CLIPBOARD));
}

void qd_panel_clipboard_write(const char *text) {
    gtk_clipboard_set_text(gtk_clipboard_get(GDK_SELECTION_CLIPBOARD), text, -1);
}

void qd_panel_string_free(char *text) { g_free(text); }
