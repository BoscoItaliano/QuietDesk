#include <gtk/gtk.h>
#include <stdlib.h>
#include <signal.h>

typedef struct {
    GtkWidget *window, *title, *details, *start, *view, *control, *downgrade, *end;
    GtkWidget *mic_label, *mic_buttons, *mic_allow, *mic_stop;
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
    gtk_widget_set_size_request(widget, -1, 44);
    gtk_box_pack_start(GTK_BOX(box), widget, TRUE, TRUE, 0);
    g_object_set_data(G_OBJECT(widget), "action", GINT_TO_POINTER(action));
    g_signal_connect(widget, "clicked", G_CALLBACK(choose), panel);
    return widget;
}

void qd_panel_state(Panel *panel, int state, const char *details, int can_control) {
    const char *titles[] = {"Share this desktop", "Waiting for a viewer",
        "Approve screen sharing?", "Sharing screen · View only", "Sharing screen · Keyboard and mouse enabled",
        "Sharing stopped", "Waiting for desktop permission"};
    gtk_label_set_text(GTK_LABEL(panel->title), titles[state]);
    gtk_label_set_text(GTK_LABEL(panel->details), details);
    const char *end_labels[] = {"Close", "Stop waiting", "Deny", "Stop sharing", "Stop sharing", "Close", "Cancel"};
    gtk_button_set_label(GTK_BUTTON(panel->end), end_labels[state]);
    gtk_widget_set_visible(panel->start, state == 0);
    gtk_widget_set_visible(panel->view, state == 2);
    gtk_widget_set_visible(panel->control, state == 2 && can_control);
    gtk_widget_set_visible(panel->downgrade, state == 4);
}

void qd_panel_microphone(Panel *panel, const char *label, int approve, int stop_mic) {
    gtk_label_set_text(GTK_LABEL(panel->mic_label), label);
    gtk_widget_set_visible(panel->mic_label, *label != '\0');
    gtk_widget_set_visible(panel->mic_allow, approve);
    gtk_widget_set_visible(panel->mic_buttons, approve || stop_mic);
    gtk_button_set_label(GTK_BUTTON(panel->mic_stop), approve ? "Decline microphone" : "Stop microphone");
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
    gtk_window_set_title(GTK_WINDOW(panel->window), "QuietDesk Screen Sharing");
    gtk_window_set_keep_above(GTK_WINDOW(panel->window), TRUE);
    gtk_window_stick(GTK_WINDOW(panel->window));
    gtk_window_set_default_size(GTK_WINDOW(panel->window), 540, -1);
    gtk_window_set_resizable(GTK_WINDOW(panel->window), FALSE);
    gtk_container_set_border_width(GTK_CONTAINER(panel->window), 16);
    g_signal_connect(panel->window, "delete-event", G_CALLBACK(close_panel), panel);
    g_signal_connect(panel->window, "unmap", G_CALLBACK(stop), panel);
    g_signal_connect(panel->window, "window-state-event", G_CALLBACK(window_state), panel);
    GtkWidget *layout = gtk_box_new(GTK_ORIENTATION_VERTICAL, 12);
    gtk_container_add(GTK_CONTAINER(panel->window), layout);
    panel->title = gtk_label_new(NULL);
    gtk_label_set_xalign(GTK_LABEL(panel->title), 0);
    gtk_box_pack_start(GTK_BOX(layout), panel->title, FALSE, FALSE, 0);
    panel->details = gtk_label_new(NULL);
    gtk_label_set_xalign(GTK_LABEL(panel->details), 0);
    gtk_label_set_line_wrap(GTK_LABEL(panel->details), TRUE);
    gtk_label_set_selectable(GTK_LABEL(panel->details), TRUE);
    gtk_box_pack_start(GTK_BOX(layout), panel->details, FALSE, FALSE, 0);
    GtkWidget *buttons = gtk_box_new(GTK_ORIENTATION_HORIZONTAL, 8);
    gtk_box_pack_start(GTK_BOX(layout), buttons, FALSE, FALSE, 0);
    panel->end = button(panel, buttons, "Close", 5);
    gtk_style_context_add_class(gtk_widget_get_style_context(panel->end), "destructive-action");
    panel->start = button(panel, buttons, "Start sharing", 1);
    panel->view = button(panel, buttons, "Allow view only", 2);
    panel->control = button(panel, buttons, "Allow view and control", 3);
    panel->downgrade = button(panel, buttons, "Switch to view only", 4);
    panel->mic_label = gtk_label_new(NULL);
    gtk_label_set_xalign(GTK_LABEL(panel->mic_label), 0);
    gtk_label_set_line_wrap(GTK_LABEL(panel->mic_label), TRUE);
    gtk_box_pack_start(GTK_BOX(layout), panel->mic_label, FALSE, FALSE, 0);
    panel->mic_buttons = gtk_box_new(GTK_ORIENTATION_HORIZONTAL, 8);
    gtk_box_pack_start(GTK_BOX(layout), panel->mic_buttons, FALSE, FALSE, 0);
    panel->mic_allow = button(panel, panel->mic_buttons, "Allow microphone", 6);
    panel->mic_stop = button(panel, panel->mic_buttons, "Stop microphone", 7);
    gtk_widget_show_all(layout);
    qd_panel_microphone(panel, "", 0, 0);
    qd_panel_state(panel, 0, "Start to generate a one-time pairing code. You will approve the viewer separately.", 0);
    gtk_widget_show(panel->window);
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
