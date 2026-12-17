#include "desk_theme.h"
#include "desk_icons.h"
#include <string.h>

typedef struct {
    const char *exe;
    GtkWidget *window, *pages, *nav, *devices, *sidebar_devices, *account_state, *connect_method, *connect_fields;
    GtkWidget *host, *port, *code, *invite, *server, *pin, *user, *password, *totp;
    GtkWidget *probe_host, *probe_port, *probe_code, *listen, *mic, *software;
    GtkWidget *feedback, *empty_devices, *device_title, *platform, *badge, *status, *dot, *enter, *add;
    gboolean account_busy, viewer_busy, share_busy;
} Workbench;

typedef struct {
    Workbench *bench;
    const char *success;
    gboolean account, viewer, share, snapshot, refresh;
} Job;

static void refresh(Workbench *bench);

static void feedback(GtkWidget *label, const char *text);

static void notice(Workbench *bench, const char *text) {
    feedback(bench->feedback, text);
    gtk_widget_set_visible(bench->feedback, *text != 0);
}

static void feedback(GtkWidget *label, const char *text) {
    char *valid = g_utf8_make_valid(text, -1);
    gtk_label_set_text(GTK_LABEL(label), valid);
    g_free(valid);
}

static void navigate(GtkListBox *box, GtkListBoxRow *row, Workbench *bench) {
    (void)box;
    if (!row) return;
    gtk_list_box_unselect_all(GTK_LIST_BOX(bench->sidebar_devices));
    const char *page = g_object_get_data(G_OBJECT(row), "page");
    gtk_stack_set_visible_child_name(GTK_STACK(bench->pages), page);
    notice(bench, "");
}

static void select_page(Workbench *bench, int index) {
    gtk_list_box_select_row(GTK_LIST_BOX(bench->nav),
                            gtk_list_box_get_row_at_index(GTK_LIST_BOX(bench->nav), index));
}

static GtkWidget *label(const char *text, const char *style) {
    GtkWidget *widget = gtk_label_new(text);
    gtk_label_set_xalign(GTK_LABEL(widget), 0);
    gtk_label_set_line_wrap(GTK_LABEL(widget), TRUE);
    gtk_label_set_line_wrap_mode(GTK_LABEL(widget), PANGO_WRAP_WORD_CHAR);
    if (style) gtk_style_context_add_class(gtk_widget_get_style_context(widget), style);
    return widget;
}

static void pack(GtkWidget *box, GtkWidget *child) {
    gtk_box_pack_start(GTK_BOX(box), child, FALSE, FALSE, 0);
}

static void new_connection(GtkButton *button, Workbench *bench);
static void launch(Workbench *bench, const char *const *argv, const char *input, const char *title, Job job);

static GtkWidget *button(const char *title, const char *style, GCallback callback, Workbench *bench) {
    GtkWidget *widget = gtk_button_new_with_label(title);
    if (style) gtk_style_context_add_class(gtk_widget_get_style_context(widget), style);
    g_signal_connect(widget, "clicked", callback, bench);
    return widget;
}

static GtkWidget *icon_button(DeskIcon shape, const char *title, GCallback callback, Workbench *bench) {
    GtkWidget *widget = desk_style(gtk_button_new(), "icon-action");
    gtk_container_add(GTK_CONTAINER(widget), desk_icon(shape, 16));
    gtk_widget_set_tooltip_text(widget, title);
    atk_object_set_name(gtk_widget_get_accessible(widget), title);
    g_signal_connect(widget, "clicked", callback, bench);
    return widget;
}

static GtkWidget *single_line(const char *text, const char *style) {
    GtkWidget *widget = label(text, style);
    gtk_label_set_line_wrap(GTK_LABEL(widget), FALSE);
    gtk_label_set_ellipsize(GTK_LABEL(widget), PANGO_ELLIPSIZE_END);
    gtk_label_set_max_width_chars(GTK_LABEL(widget), 1);
    return widget;
}

static void connect_device(Workbench *bench, const char *id) {
    if (!id || !g_uuid_string_is_valid(id)) return;
    const char *argv[] = {bench->exe, "view", "account", id, NULL};
    launch(bench, argv, NULL, "正在打开远程桌面…", (Job){.account = TRUE, .viewer = TRUE, .success = "远程会话已关闭。"});
}

static void click_connect_device(GtkButton *button, Workbench *bench) {
    connect_device(bench, g_object_get_data(G_OBJECT(button), "device"));
}

static GtkListBoxRow *selected_device(Workbench *bench) {
    return gtk_list_box_get_selected_row(GTK_LIST_BOX(bench->sidebar_devices));
}

// Track changes to the viewport, not changes to the scroll position. Users
// can still scroll away from their selection to look for another computer.
static void reveal_selected(GtkAdjustment *adjustment, GtkListBox *list) {
    GtkListBoxRow *row = gtk_list_box_get_selected_row(list);
    if (!row || !gtk_widget_get_mapped(GTK_WIDGET(row))) return;
    GtkAllocation frame;
    gtk_widget_get_allocation(GTK_WIDGET(row), &frame);
    gtk_adjustment_clamp_page(adjustment, frame.y, frame.y + frame.height);
}

static void open_preview(GtkButton *button, Workbench *bench) {
    GtkListBoxRow *row = selected_device(bench);
    if (row) connect_device(bench, g_object_get_data(G_OBJECT(row), "device"));
    else new_connection(button, bench);
}

static void activate_device(GtkListBox *list, GtkListBoxRow *row, Workbench *bench) {
    (void)list;
    connect_device(bench, g_object_get_data(G_OBJECT(row), "device"));
}

static void show_device(GtkListBox *list, GtkListBoxRow *row, Workbench *bench) {
    if (row) {
        gtk_list_box_unselect_all(GTK_LIST_BOX(bench->nav));
        gtk_stack_set_visible_child_name(GTK_STACK(bench->pages), "devices");
        notice(bench, "");
        GtkAdjustment *adjustment = gtk_list_box_get_adjustment(list);
        if (adjustment) reveal_selected(adjustment, list);
    }
    const char *name = row ? g_object_get_data(G_OBJECT(row), "name") : "全部设备";
    const char *status = row ? g_object_get_data(G_OBJECT(row), "status") : "";
    const char *platform = row ? g_object_get_data(G_OBJECT(row), "platform") : "";
    gtk_label_set_text(GTK_LABEL(bench->device_title), name);
    gtk_widget_set_tooltip_text(bench->device_title, name);
    gtk_label_set_text(GTK_LABEL(bench->platform), platform);
    gtk_widget_set_visible(bench->platform, *platform != 0);
    gtk_label_set_text(GTK_LABEL(bench->status), status);
    gtk_widget_set_visible(bench->badge, row != NULL);
    gtk_widget_set_visible(bench->dot, row && g_object_get_data(G_OBJECT(row), "online"));
    gboolean ready = row && g_object_get_data(G_OBJECT(row), "ready");
    gtk_button_set_label(GTK_BUTTON(bench->enter), !row ? "新建连接  →" : ready ? "进入桌面  →" : "尝试连接  →");
}

static const char *device_status(const char *value, gboolean *online) {
    *online = TRUE;
    if (g_str_equal(value, "connectable")) return "可连接";
    if (g_str_equal(value, "notSharing")) return "未开启共享";
    if (g_str_equal(value, "viewerOnly")) return "仅主控设备";
    if (g_str_equal(value, "needsUpgrade")) return "对端需升级";
    if (g_str_equal(value, "online")) return "在线";
    *online = FALSE;
    return g_str_equal(value, "offline") ? "离线" : "状态未知";
}

static GtkWidget *device_line(const char *name, const char *platform, gboolean online) {
    gboolean phone = g_str_equal(platform, "Android") || g_str_equal(platform, "iOS");
    GtkWidget *line = gtk_box_new(GTK_ORIENTATION_HORIZONTAL, 8);
    DeskIcon shape = phone ? DESK_PHONE : g_str_equal(platform, "macOS") ? DESK_LAPTOP :
                     g_str_equal(platform, "Linux") ? DESK_TERMINAL : DESK_COMPUTER;
    GtkWidget *tile = desk_icon(shape, 15);
    gtk_widget_set_size_request(tile, 21, 21);
    gtk_widget_set_valign(tile, GTK_ALIGN_CENTER);
    desk_style(tile, online ? "online-tile" : "device-tile");
    pack(line, label(online ? "●" : " ", "presence"));
    pack(line, tile);
    gtk_box_pack_start(GTK_BOX(line), single_line(name, NULL), TRUE, TRUE, 0);
    return line;
}

static void clear_list(GtkWidget *list) {
    GList *children = gtk_container_get_children(GTK_CONTAINER(list));
    g_list_free_full(children, (GDestroyNotify)gtk_widget_destroy);
}

static void render_devices(Workbench *bench, const char *out) {
    g_auto(GStrv) lines = g_strsplit(out, "\n", -1);
    gboolean signed_in = g_strcmp0(lines[0], "logged-in") == 0;
    gboolean signed_out = g_strcmp0(lines[0], "logged-out") == 0;
    GtkListBoxRow *old = selected_device(bench);
    g_autofree char *previous = old ? g_strdup(g_object_get_data(G_OBJECT(old), "device")) : NULL;
    GtkListBoxRow *restore = NULL;
    clear_list(bench->devices);
    clear_list(bench->sidebar_devices);
    gtk_label_set_text(GTK_LABEL(bench->account_state), signed_in ? "已登录" : signed_out ? "未登录" : "账号状态未知");
    gboolean has_devices = FALSE;
    if (signed_in) {
        for (char **line = lines + 1; *line; ++line) {
            g_auto(GStrv) fields = g_strsplit(*line, "\t", 4);
            guint count = g_strv_length(fields);
            if (count < 2 || !g_uuid_string_is_valid(fields[0])) continue;
            const char *id = fields[0], *name = *fields[1] ? fields[1] : id;
            const char *platform = count >= 3 ? fields[2] : "";
            gboolean online;
            const char *status = device_status(count >= 4 ? fields[3] : "", &online);
            g_autofree char *description = g_strjoin(" · ", name, status, *platform ? platform : NULL, NULL);

            GtkWidget *row = gtk_list_box_row_new();
            g_object_set_data_full(G_OBJECT(row), "device", g_strdup(id), g_free);
            g_object_set_data_full(G_OBJECT(row), "name", g_strdup(name), g_free);
            g_object_set_data_full(G_OBJECT(row), "platform", g_strdup(platform), g_free);
            g_object_set_data(G_OBJECT(row), "status", (gpointer)status);
            g_object_set_data(G_OBJECT(row), "online", GINT_TO_POINTER(online));
            g_object_set_data(G_OBJECT(row), "ready", GINT_TO_POINTER(count >= 4 && g_str_equal(fields[3], "connectable")));
            gtk_container_add(GTK_CONTAINER(row), device_line(name, platform, online));
            atk_object_set_name(gtk_widget_get_accessible(row), description);
            gtk_widget_set_tooltip_text(row, description);
            gtk_container_add(GTK_CONTAINER(bench->sidebar_devices), row);
            if (g_strcmp0(id, previous) == 0) restore = GTK_LIST_BOX_ROW(row);

            GtkWidget *quick = desk_style(gtk_button_new(), "quick-device");
            GtkWidget *line_box = device_line(name, platform, online);
            if (*platform) pack(line_box, label(platform, "muted"));
            pack(line_box, label(status, "muted"));
            pack(line_box, desk_icon(DESK_NEXT, 14));
            gtk_container_add(GTK_CONTAINER(quick), line_box);
            g_object_set_data_full(G_OBJECT(quick), "device", g_strdup(id), g_free);
            g_signal_connect(quick, "clicked", G_CALLBACK(click_connect_device), bench);
            g_autofree char *title = g_strconcat("连接 ", description, NULL);
            atk_object_set_name(gtk_widget_get_accessible(quick), title);
            gtk_widget_set_tooltip_text(quick, title);
            pack(bench->devices, quick);
            has_devices = TRUE;
        }
    }
    const char *empty = signed_in ? "暂无同账号设备" : signed_out ? "登录后可查看同账号设备" : "暂时无法读取账号状态";
    gtk_label_set_text(GTK_LABEL(bench->empty_devices), empty);
    gtk_widget_show_all(bench->sidebar_devices);
    gtk_widget_show_all(bench->devices);
    gtk_widget_set_visible(bench->devices, has_devices);
    gtk_widget_set_visible(bench->add, !has_devices);
    gtk_button_set_label(GTK_BUTTON(bench->add), signed_out ? "登录账号" : "新建连接");
    g_object_set_data(G_OBJECT(bench->add), "login", GINT_TO_POINTER(signed_out));
    if (restore) gtk_list_box_select_row(GTK_LIST_BOX(bench->sidebar_devices), restore);
    else if (previous) select_page(bench, 0);
}

static void complete(GObject *object, GAsyncResult *result, gpointer data) {
    Job *job = data;
    Workbench *bench = job->bench;
    g_autofree char *out = NULL;
    g_autofree char *err = NULL;
    g_autoptr(GError) error = NULL;
    gboolean communicated = g_subprocess_communicate_utf8_finish(
        G_SUBPROCESS(object), result, &out, &err, &error);
    if (job->account) bench->account_busy = FALSE;
    if (job->viewer) bench->viewer_busy = FALSE;
    if (job->share) bench->share_busy = FALSE;
    if (job->snapshot && (!communicated || !g_subprocess_get_successful(G_SUBPROCESS(object))))
        render_devices(bench, "");
    if (!communicated) {
        notice(bench, error->message);
    } else if (!g_subprocess_get_successful(G_SUBPROCESS(object))) {
        notice(bench, err && *err ? g_strstrip(err) : "操作未完成。");
    } else {
        if (job->snapshot) {
            render_devices(bench, out ? out : "");
        } else notice(bench, job->success ? job->success : out ? g_strstrip(out) : "");
        if (job->refresh) refresh(bench);
    }
    g_free(job);
}

static void launch(Workbench *bench, const char *const *argv, const char *input, const char *title, Job job) {
    if (job.account && bench->account_busy) {
        notice(bench, "账号正在使用中，请先结束相关操作或同账号会话。");
        return;
    }
    if (job.viewer && bench->viewer_busy) {
        notice(bench, "远程会话窗口已打开。");
        return;
    }
    if (job.share && bench->share_busy) {
        notice(bench, "共享面板已打开。");
        return;
    }
    g_autoptr(GError) error = NULL;
    g_autoptr(GSubprocessLauncher) launcher = g_subprocess_launcher_new(
        G_SUBPROCESS_FLAGS_STDIN_PIPE | G_SUBPROCESS_FLAGS_STDOUT_PIPE | G_SUBPROCESS_FLAGS_STDERR_PIPE);
    if (job.viewer) {
        if (gtk_toggle_button_get_active(GTK_TOGGLE_BUTTON(bench->software)))
            g_subprocess_launcher_setenv(launcher, "QUIETDESK_SOFTWARE_DECODE", "1", TRUE);
        else
            g_subprocess_launcher_unsetenv(launcher, "QUIETDESK_SOFTWARE_DECODE");
    }
    g_autoptr(GSubprocess) process = g_subprocess_launcher_spawnv(launcher, argv, &error);
    if (!process) {
        if (job.snapshot) render_devices(bench, "");
        notice(bench, error->message);
        return;
    }
    if (job.account) bench->account_busy = TRUE;
    if (job.viewer) bench->viewer_busy = TRUE;
    if (job.share) bench->share_busy = TRUE;
    Job *pending = g_new(Job, 1);
    *pending = job;
    pending->bench = bench;
    if (title) notice(bench, title);
    g_subprocess_communicate_utf8_async(process, input ? input : "", NULL, complete, pending);
}

static void refresh(Workbench *bench) {
    const char *argv[] = {bench->exe, "workbench-account-state", NULL};
    launch(bench, argv, NULL, NULL, (Job){.account = TRUE, .snapshot = TRUE});
}

static void click_refresh(GtkButton *button, Workbench *bench) {
    (void)button;
    notice(bench, "");
    refresh(bench);
}

static const char *entry_value(GtkWidget *entry) {
    return gtk_entry_get_text(GTK_ENTRY(entry));
}

static void connect_or_probe(Workbench *bench, gboolean probe) {
    gboolean invite = !probe && gtk_combo_box_get_active(GTK_COMBO_BOX(bench->connect_method)) == 1;
    GtkWidget *secret = probe ? bench->probe_code : invite ? bench->invite : bench->code;
    const char *host = entry_value(probe ? bench->probe_host : bench->host);
    const char *port = entry_value(probe ? bench->probe_port : bench->port);
    if (!*entry_value(secret) || (!invite && (!*host || !*port))) {
        notice(bench, invite ? "请填写配对邀请。" : "请填写地址、端口及配对码。");
        return;
    }
    g_autofree char *input = g_strconcat(entry_value(secret), "\n", NULL);
    const char *argv[] = {bench->exe, probe ? "lan" : "view",
                         probe ? "probe" : invite ? "invite" : "address",
                         invite ? NULL : host, invite ? NULL : port, NULL};
    launch(bench, argv, input, probe ? "正在验证加密连接…" : "正在打开远程桌面…",
           (Job){.viewer = !probe, .success = probe ? "配对认证通过，已收到被控端信息。" : "远程会话已关闭。"});
    gtk_entry_set_text(GTK_ENTRY(secret), "");
}

static void click_connect(GtkButton *button, Workbench *bench) {
    (void)button;
    connect_or_probe(bench, FALSE);
}

static void click_probe(GtkButton *button, Workbench *bench) {
    (void)button;
    connect_or_probe(bench, TRUE);
}

static void change_method(GtkComboBox *combo, Workbench *bench) {
    gtk_stack_set_visible_child_name(GTK_STACK(bench->connect_fields),
                                    gtk_combo_box_get_active(combo) == 1 ? "invite" : "address");
}

static void click_share(GtkButton *button, Workbench *bench) {
    (void)button;
    const char *listen = entry_value(bench->listen);
    gboolean mic = gtk_toggle_button_get_active(GTK_TOGGLE_BUTTON(bench->mic));
    const char *argv[] = {bench->exe, "share", mic ? "--session-microphone" : *listen ? listen : NULL,
                         mic && *listen ? listen : NULL, NULL};
    launch(bench, argv, NULL, "请在共享面板中确认共享。", (Job){.share = TRUE, .success = "共享面板已关闭。"});
}

static void click_server(GtkButton *button, Workbench *bench) {
    (void)button;
    const char *url = entry_value(bench->server);
    const char *pin = entry_value(bench->pin);
    if (!*url) {
        notice(bench, "请填写账号服务器地址。");
        return;
    }
    const char *argv[] = {bench->exe, "account", "server", url, *pin ? pin : NULL, NULL};
    launch(bench, argv, NULL, "正在验证服务器…",
           (Job){.account = TRUE, .refresh = TRUE, .success = "账号服务器已保存。"});
}

static void click_login(GtkButton *button, Workbench *bench) {
    (void)button;
    const char *user = entry_value(bench->user);
    const char *password = entry_value(bench->password);
    if (!*user || !*password) {
        notice(bench, "请填写用户名和密码。");
        return;
    }
    const char *argv[] = {bench->exe, "account", "login", user, NULL};
    g_autofree char *input = g_strjoin("\n", password, entry_value(bench->totp), "", NULL);
    launch(bench, argv, input, "正在登录；如果需要批准，请在受信任设备上确认…",
           (Job){.account = TRUE, .refresh = TRUE, .success = "登录成功。"});
    gtk_entry_set_text(GTK_ENTRY(bench->password), "");
    gtk_entry_set_text(GTK_ENTRY(bench->totp), "");
}

static void click_logout(GtkButton *button, Workbench *bench) {
    (void)button;
    const char *argv[] = {bench->exe, "account", "logout", NULL};
    launch(bench, argv, NULL, "正在退出账号…", (Job){.account = TRUE, .refresh = TRUE, .success = "已退出账号。"});
}

static GtkWidget *entry(GtkWidget *card, const char *field, const char *hint, gboolean secret) {
    pack(card, label(field, NULL));
    GtkWidget *widget = gtk_entry_new();
    gtk_entry_set_placeholder_text(GTK_ENTRY(widget), hint);
    if (secret) gtk_entry_set_visibility(GTK_ENTRY(widget), FALSE);
    pack(card, widget);
    return widget;
}

static GtkWidget *page(Workbench *bench, const char *name, const char *title, const char *summary) {
    GtkWidget *layout = gtk_box_new(GTK_ORIENTATION_VERTICAL, 0);
    GtkWidget *header = desk_style(gtk_box_new(GTK_ORIENTATION_HORIZONTAL, 9), "topbar");
    pack(header, label(title, "page-title"));
    pack(layout, header);
    GtkWidget *scroll = gtk_scrolled_window_new(NULL, NULL);
    gtk_scrolled_window_set_policy(GTK_SCROLLED_WINDOW(scroll), GTK_POLICY_NEVER, GTK_POLICY_AUTOMATIC);
    gtk_box_pack_start(GTK_BOX(layout), scroll, TRUE, TRUE, 0);
    GtkWidget *content = gtk_box_new(GTK_ORIENTATION_VERTICAL, 14);
    gtk_container_set_border_width(GTK_CONTAINER(content), 24);
    gtk_container_add(GTK_CONTAINER(scroll), content);
    pack(content, label(summary, "muted"));
    gtk_stack_add_named(GTK_STACK(bench->pages), layout, name);
    return content;
}

static GtkWidget *card(GtkWidget *page, const char *title) {
    GtkWidget *box = gtk_box_new(GTK_ORIENTATION_VERTICAL, 9);
    gtk_style_context_add_class(gtk_widget_get_style_context(box), "card");
    pack(box, label(title, "card-title"));
    pack(page, box);
    return box;
}

static GtkWidget *actions(GtkWidget *parent) {
    GtkWidget *box = gtk_box_new(GTK_ORIENTATION_HORIZONTAL, 8);
    pack(parent, box);
    return box;
}

static void new_connection(GtkButton *button, Workbench *bench) {
    (void)button;
    select_page(bench, 1);
    gboolean invite = gtk_combo_box_get_active(GTK_COMBO_BOX(bench->connect_method)) == 1;
    gtk_widget_grab_focus(invite ? bench->invite : bench->host);
}

static GdkPixbuf *load_illustration(const guint8 *data, gsize size) {
    g_autoptr(GdkPixbufLoader) loader = gdk_pixbuf_loader_new_with_type("jpeg", NULL);
    if (!loader) return NULL;
    gboolean loaded = gdk_pixbuf_loader_write(loader, data, size, NULL);
    if (!gdk_pixbuf_loader_close(loader, NULL) || !loaded) return NULL;
    GdkPixbuf *image = gdk_pixbuf_loader_get_pixbuf(loader);
    return image ? g_object_ref(image) : NULL;
}

static gboolean draw_cover(GtkWidget *widget, cairo_t *cr, GdkPixbuf *image) {
    double w = gtk_widget_get_allocated_width(widget), h = gtk_widget_get_allocated_height(widget);
    if (!image || w < 20 || h < 20) {
        gtk_render_background(gtk_widget_get_style_context(widget), cr, 0, 0, w, h);
        return FALSE;
    }
    double iw = gdk_pixbuf_get_width(image), ih = gdk_pixbuf_get_height(image);
    double scale = MAX(w / iw, h / ih);
    cairo_save(cr);
    cairo_arc(cr, 9, 9, 9, G_PI, 1.5 * G_PI);
    cairo_arc(cr, w - 9, 9, 9, -G_PI_2, 0);
    cairo_line_to(cr, w, h);
    cairo_line_to(cr, 0, h);
    cairo_close_path(cr);
    cairo_clip(cr);
    cairo_save(cr);
    cairo_translate(cr, (w - iw * scale) / 2, (h - ih * scale) / 2);
    cairo_scale(cr, scale, scale);
    gdk_cairo_set_source_pixbuf(cr, image, 0, 0);
    cairo_pattern_set_extend(cairo_get_source(cr), CAIRO_EXTEND_PAD);
    cairo_paint(cr);
    cairo_restore(cr);
    cairo_pattern_t *shade = cairo_pattern_create_linear(0, h * 0.4, 0, h);
    cairo_pattern_add_color_stop_rgba(shade, 0, 0, 0, 0, 0);
    cairo_pattern_add_color_stop_rgba(shade, 1, 0, 0, 0, 0.34);
    cairo_set_source(cr, shade);
    cairo_paint(cr);
    cairo_pattern_destroy(shade);
    cairo_restore(cr);
    return FALSE;
}

// GTK coalesces resize requests made inside size-allocate. Apply the new
// height after the parent and its scroller have received their final sizes.
static gboolean fit_cover(gpointer data) {
    GtkWidget *art = GTK_WIDGET(data);
    if (!gtk_widget_get_mapped(art)) return G_SOURCE_REMOVE;
    int width = gtk_widget_get_allocated_width(art);
    int available = gtk_widget_get_allocated_height(gtk_widget_get_toplevel(art)) - 340;
    int height = CLAMP(width * 2 / 5, 156, CLAMP(available, 156, 328));
    int previous;
    gtk_widget_get_size_request(art, NULL, &previous);
    if (height != previous) gtk_widget_set_size_request(art, -1, height);
    return G_SOURCE_REMOVE;
}

static void size_cover(GtkWidget *layout, GtkAllocation *bounds, GtkWidget *art) {
    (void)layout;
    (void)bounds;
    g_idle_add_full(G_PRIORITY_DEFAULT_IDLE, fit_cover, g_object_ref(art), g_object_unref);
}

static void open_page(GtkButton *button, Workbench *bench) {
    select_page(bench, GPOINTER_TO_INT(g_object_get_data(G_OBJECT(button), "index")));
}

static void quick_add(GtkButton *button, Workbench *bench) {
    if (g_object_get_data(G_OBJECT(button), "login")) select_page(bench, 4);
    else new_connection(button, bench);
}

static void choose_method(GtkButton *button, Workbench *bench) {
    gtk_combo_box_set_active(GTK_COMBO_BOX(bench->connect_method),
                             GPOINTER_TO_INT(g_object_get_data(G_OBJECT(button), "index")));
    new_connection(button, bench);
}

static void create_device_page(Workbench *bench, const guint8 *illustration, gsize size) {
    GtkWidget *layout = gtk_box_new(GTK_ORIENTATION_VERTICAL, 0);
    gtk_stack_add_named(GTK_STACK(bench->pages), layout, "devices");
    GtkWidget *header = desk_style(gtk_box_new(GTK_ORIENTATION_HORIZONTAL, 9), "topbar");
    pack(layout, header);
    bench->badge = desk_style(gtk_box_new(GTK_ORIENTATION_HORIZONTAL, 5), "presence-badge");
    gtk_widget_set_valign(bench->badge, GTK_ALIGN_CENTER);
    bench->dot = label("●", "presence");
    bench->status = label("", NULL);
    pack(bench->badge, bench->dot);
    pack(bench->badge, bench->status);
    pack(header, bench->badge);
    bench->device_title = single_line("全部设备", "page-title");
    gtk_box_pack_start(GTK_BOX(header), bench->device_title, TRUE, TRUE, 0);
    bench->platform = label("", "muted");
    pack(header, bench->platform);
    pack(header, icon_button(DESK_REFRESH, "刷新设备", G_CALLBACK(click_refresh), bench));
    GtkWidget *account = icon_button(DESK_ACCOUNT, "账号", G_CALLBACK(open_page), bench);
    g_object_set_data(G_OBJECT(account), "index", GINT_TO_POINTER(4));
    pack(header, account);
    GtkWidget *settings = icon_button(DESK_SETTINGS, "设置", G_CALLBACK(open_page), bench);
    g_object_set_data(G_OBJECT(settings), "index", GINT_TO_POINTER(5));
    pack(header, settings);

    GtkWidget *scroll = gtk_scrolled_window_new(NULL, NULL);
    gtk_scrolled_window_set_policy(GTK_SCROLLED_WINDOW(scroll), GTK_POLICY_NEVER, GTK_POLICY_AUTOMATIC);
    gtk_box_pack_start(GTK_BOX(layout), scroll, TRUE, TRUE, 0);
    GtkWidget *content = gtk_box_new(GTK_ORIENTATION_VERTICAL, 0);
    gtk_container_set_border_width(GTK_CONTAINER(content), 26);
    gtk_container_add(GTK_CONTAINER(scroll), content);
    GtkWidget *overlay = gtk_overlay_new();
    pack(content, overlay);
    GtkWidget *art = desk_style(gtk_drawing_area_new(), "device-cover");
    gtk_widget_set_size_request(art, -1, 180);
    gtk_container_add(GTK_CONTAINER(overlay), art);
    GdkPixbuf *image = load_illustration(illustration, size);
    if (image) {
        g_object_set_data_full(G_OBJECT(art), "image", image, g_object_unref);
        GtkWidget *chip = label("设备示意", "art-caption");
        gtk_widget_set_halign(chip, GTK_ALIGN_START);
        gtk_widget_set_valign(chip, GTK_ALIGN_START);
        gtk_overlay_add_overlay(GTK_OVERLAY(overlay), chip);
        gtk_overlay_set_overlay_pass_through(GTK_OVERLAY(overlay), chip, TRUE);
    }
    g_signal_connect(art, "draw", G_CALLBACK(draw_cover), image);
    g_signal_connect(layout, "size-allocate", G_CALLBACK(size_cover), art);
    bench->enter = button("新建连接  →", "enter", G_CALLBACK(open_preview), bench);
    gtk_widget_set_halign(bench->enter, GTK_ALIGN_CENTER);
    gtk_widget_set_valign(bench->enter, GTK_ALIGN_END);
    gtk_widget_set_margin_bottom(bench->enter, 20);
    gtk_overlay_add_overlay(GTK_OVERLAY(overlay), bench->enter);

    GtkWidget *strip = desk_style(gtk_box_new(GTK_ORIENTATION_HORIZONTAL, 0), "action-strip");
    pack(content, strip);
    const char *titles[] = {"地址连接", "配对邀请", "本机共享", "网络与线路"};
    const DeskIcon icons[] = {DESK_COMPUTER, DESK_INVITE, DESK_SHARE, DESK_NETWORK};
    for (guint i = 0; i < G_N_ELEMENTS(titles); i++) {
        if (i) pack(strip, gtk_separator_new(GTK_ORIENTATION_VERTICAL));
        GCallback action = i < 2 ? G_CALLBACK(choose_method) : G_CALLBACK(open_page);
        GtkWidget *tool = button(titles[i], "strip-tool", action, bench);
        g_object_set_data(G_OBJECT(tool), "index", GINT_TO_POINTER(i));
        gtk_button_set_image(GTK_BUTTON(tool), desk_icon(icons[i], 15));
        gtk_button_set_always_show_image(GTK_BUTTON(tool), TRUE);
        gtk_box_pack_start(GTK_BOX(strip), tool, TRUE, TRUE, 0);
    }
    GtkWidget *quick = label("快速启动", "card-title");
    gtk_widget_set_margin_top(quick, 24);
    gtk_widget_set_margin_bottom(quick, 12);
    pack(content, quick);
    bench->devices = gtk_box_new(GTK_ORIENTATION_VERTICAL, 5);
    pack(bench->devices, label("正在读取账号状态…", "muted"));
    pack(content, bench->devices);
    bench->add = button("新建连接", "quick-add", G_CALLBACK(quick_add), bench);
    gtk_button_set_image(GTK_BUTTON(bench->add), desk_icon(DESK_ADD, 24));
    gtk_button_set_image_position(GTK_BUTTON(bench->add), GTK_POS_TOP);
    gtk_button_set_always_show_image(GTK_BUTTON(bench->add), TRUE);
    pack(content, bench->add);
}

static void create_pages(Workbench *bench, const char *version) {
    GtkWidget *panel;
    GtkWidget *content = page(bench, "connect", "新建连接", "使用被控端提供的配对码或 QuietDesk 邀请。");
    panel = card(content, "连接信息");
    bench->connect_method = gtk_combo_box_text_new();
    gtk_combo_box_text_append_text(GTK_COMBO_BOX_TEXT(bench->connect_method), "地址与配对码");
    gtk_combo_box_text_append_text(GTK_COMBO_BOX_TEXT(bench->connect_method), "配对邀请");
    gtk_combo_box_set_active(GTK_COMBO_BOX(bench->connect_method), 0);
    pack(panel, bench->connect_method);
    bench->connect_fields = gtk_stack_new();
    pack(panel, bench->connect_fields);
    GtkWidget *fields = gtk_box_new(GTK_ORIENTATION_VERTICAL, 9);
    gtk_stack_add_named(GTK_STACK(bench->connect_fields), fields, "address");
    bench->host = entry(fields, "地址", "IP 地址或主机名", FALSE);
    bench->port = entry(fields, "共享端口", "例如 5908 或 9999", FALSE);
    bench->code = entry(fields, "配对码", "被控端显示的完整配对码", TRUE);
    fields = gtk_box_new(GTK_ORIENTATION_VERTICAL, 9);
    gtk_stack_add_named(GTK_STACK(bench->connect_fields), fields, "invite");
    bench->invite = entry(fields, "配对邀请", "quietdesk://…", TRUE);
    g_signal_connect(bench->connect_method, "changed", G_CALLBACK(change_method), bench);
    pack(actions(panel), button("连接设备", "primary", G_CALLBACK(click_connect), bench));

    content = page(bench, "share", "本机共享", "仅在活动的本地图形会话中共享，需要本机用户批准。");
    panel = card(content, "连接信息");
    bench->listen = entry(panel, "监听地址与端口（可选）", "默认使用 TCP 9999", FALSE);
    bench->mic = gtk_check_button_new_with_label("允许会话麦克风请求（仍需单独批准）");
    pack(panel, bench->mic);
    pack(actions(panel), button("打开共享面板", "primary", G_CALLBACK(click_share), bench));
    pack(card(content, "共享授权"), label("配对码、共享状态和观看／控制授权由共享面板显示。", "muted"));

    content = page(bench, "network", "网络与线路", "直接连接使用系统路由；同账号连接可使用账号已发布的线路。");
    panel = card(content, "线路诊断 · 配对检查");
    pack(panel, label("在不启动远程画面的情况下验证地址、端口及配对码。", "muted"));
    bench->probe_host = entry(panel, "地址", "IP 地址或主机名", FALSE);
    bench->probe_port = entry(panel, "共享端口", "例如 5908 或 9999", FALSE);
    bench->probe_code = entry(panel, "配对码", "被控端显示的完整配对码", TRUE);
    pack(actions(panel), button("验证连接", "primary", G_CALLBACK(click_probe), bench));

    content = page(bench, "account", "账号", "使用 QuietDesk 账号查看设备并建立同账号连接。");
    panel = card(content, "账号服务器");
    bench->server = entry(panel, "服务器地址", "https://…", FALSE);
    bench->pin = entry(panel, "SHA-256 证书指纹（私有证书）", "请先向管理员独立核验指纹", FALSE);
    pack(actions(panel), button("保存服务器", NULL, G_CALLBACK(click_server), bench));
    panel = card(content, "登录");
    bench->account_state = label("正在读取账号状态…", "muted");
    pack(panel, bench->account_state);
    bench->user = entry(panel, "用户名", NULL, FALSE);
    bench->password = entry(panel, "密码", NULL, TRUE);
    bench->totp = entry(panel, "动态验证码（可选）", NULL, TRUE);
    GtkWidget *buttons = actions(panel);
    pack(buttons, button("登录", "primary", G_CALLBACK(click_login), bench));
    pack(buttons, button("退出账号", NULL, G_CALLBACK(click_logout), bench));

    content = page(bench, "settings", "设置", "这些选项适用于从本工作台打开的远程会话。");
    panel = card(content, "远程画面");
    bench->software = gtk_check_button_new_with_label("强制使用软件解码");
    gtk_toggle_button_set_active(GTK_TOGGLE_BUTTON(bench->software),
                                 g_getenv("QUIETDESK_SOFTWARE_DECODE") != NULL);
    pack(panel, bench->software);
    pack(panel, label("默认优先使用可用的硬件解码；硬件不可用时会使用软件解码。", "muted"));
    panel = card(content, "关于 QuietDesk");
    pack(panel, label(version, "muted"));
}

static void destroy(GtkWidget *window, gpointer data) {
    (void)window;
    (void)data;
    gtk_main_quit();
}

static const char workbench_style[] =
    ".qd-desk .rail { padding: 11px 9px; margin: 7px 0 7px 7px; background: @qd_side;"
    "    border-radius: 14px; }"
    ".qd-desk .rail list, .qd-desk .rail viewport { background: transparent; }"
    ".qd-desk .rail row { padding: 6px 9px; min-height: 22px; border-radius: 6px; color: @theme_fg_color; }"
    ".qd-desk .rail row:hover { background: @qd_hot; }"
    ".qd-desk .rail row:selected { background: @qd_selected; color: @theme_fg_color; }"
    ".qd-desk .rail row:selected label { color: @theme_fg_color; }"
    ".qd-desk .rail .brand { padding: 4px 8px; font-weight: bold; font-size: 1.10em; }"
    ".qd-desk .rail .brand-mark { color: #1375e8; }"
    ".qd-desk .rail .side-section { margin-left: 9px; font-size: 0.95em; }"
    ".qd-desk .rail .empty { color: @qd_muted; margin: 6px 9px; }"
    ".qd-desk .device-tile, .qd-desk .online-tile { background: #777a82; border-radius: 5px; color: white; }"
    ".qd-desk .online-tile { background: #1878ee; }"
    ".qd-desk .presence-badge { background: #202124; color: white; font-weight: bold;"
    "    border-radius: 14px; padding: 3px 9px; font-size: 0.86em; }"
    ".qd-desk .presence, .qd-desk .rail row:selected label.presence { min-width: 7px; font-size: 8px; color: #28b85f; }"
    ".qd-desk button.icon-action { background: transparent; border: none; padding: 4px; min-width: 22px; }"
    ".qd-desk button.icon-action:hover { background: @qd_hot; }"
    ".qd-desk .device-cover { background: @qd_selected; border-radius: 9px 9px 0 0; }"
    ".qd-desk .art-caption { color: white; background: rgba(12,17,24,0.7); margin: 12px; padding: 3px 9px;"
    "    border-radius: 12px; font-size: 0.88em; }"
    ".qd-desk button.enter { background: rgba(24,26,30,0.84); border-radius: 22px; color: white; padding: 8px 24px;"
    "    font-weight: bold; font-size: 1.12em; border: 1px solid rgba(255,255,255,0.25); }"
    ".qd-desk button.enter:hover { background: #1168cc; }"
    ".qd-desk .action-strip { background: @theme_base_color; padding: 4px; border: 1px solid @qd_rule;"
    "    border-top: 0; border-radius: 0 0 9px 9px; }"
    ".qd-desk .action-strip separator { margin: 10px 1px; }"
    ".qd-desk button.strip-tool { padding: 8px 3px; border: none; }"
    ".qd-desk button.quick-add { padding: 26px; border-style: dashed; color: @qd_muted; }"
    ".qd-desk button.quick-device { padding: 9px 13px; }"
    ".qd-desk .feedback { background: mix(@theme_base_color,#2686ed,0.13); padding: 9px 24px; }";

static void build_workbench(Workbench *bench, const char *version, const guint8 *illustration, gsize size) {
    bench->window = gtk_window_new(GTK_WINDOW_TOPLEVEL);
    gtk_window_set_title(GTK_WINDOW(bench->window), "QuietDesk");
    gtk_window_set_default_size(GTK_WINDOW(bench->window), 1100, 760);
    gtk_widget_set_size_request(bench->window, 700, 500);
    gtk_window_set_position(GTK_WINDOW(bench->window), GTK_WIN_POS_CENTER);
    desk_install_theme(bench->window, workbench_style);
    GtkWidget *shell = gtk_box_new(GTK_ORIENTATION_HORIZONTAL, 0);
    gtk_container_add(GTK_CONTAINER(bench->window), shell);
    GtkWidget *sidebar = desk_style(gtk_box_new(GTK_ORIENTATION_VERTICAL, 9), "rail");
    gtk_widget_set_size_request(sidebar, 224, -1);
    gtk_widget_set_hexpand(sidebar, FALSE);
    pack(shell, sidebar);
    GtkWidget *brand = desk_style(gtk_box_new(GTK_ORIENTATION_HORIZONTAL, 9), "brand");
    pack(brand, desk_style(desk_icon(DESK_MARK, 20), "brand-mark"));
    pack(brand, label("QuietDesk", NULL));
    pack(sidebar, brand);
    GtkWidget *section = desk_style(actions(sidebar), "side-section");
    gtk_box_pack_start(GTK_BOX(section), label("我的设备", "muted"), TRUE, TRUE, 0);
    pack(section, icon_button(DESK_ADD, "新建连接", G_CALLBACK(new_connection), bench));
    GtkWidget *device_scroll = gtk_scrolled_window_new(NULL, NULL);
    gtk_scrolled_window_set_policy(GTK_SCROLLED_WINDOW(device_scroll), GTK_POLICY_NEVER, GTK_POLICY_AUTOMATIC);
    bench->sidebar_devices = gtk_list_box_new();
    gtk_list_box_set_activate_on_single_click(GTK_LIST_BOX(bench->sidebar_devices), FALSE);
    bench->empty_devices = label("正在读取账号状态…", "empty");
    gtk_list_box_set_placeholder(GTK_LIST_BOX(bench->sidebar_devices), bench->empty_devices);
    gtk_widget_show(bench->empty_devices);
    gtk_container_add(GTK_CONTAINER(device_scroll), bench->sidebar_devices);
    GtkAdjustment *adjustment = gtk_scrolled_window_get_vadjustment(GTK_SCROLLED_WINDOW(device_scroll));
    gtk_list_box_set_adjustment(GTK_LIST_BOX(bench->sidebar_devices), adjustment);
    g_signal_connect_object(adjustment, "changed", G_CALLBACK(reveal_selected), bench->sidebar_devices, 0);
    gtk_box_pack_start(GTK_BOX(sidebar), device_scroll, TRUE, TRUE, 0);
    pack(sidebar, gtk_separator_new(GTK_ORIENTATION_HORIZONTAL));
    bench->nav = gtk_list_box_new();
    pack(sidebar, bench->nav);
    const char *names[] = {"devices", "connect", "share", "network", "account", "settings"};
    const char *titles[] = {"全部设备", "新建连接", "本机共享", "网络与线路", "账号", "设置"};
    const DeskIcon icons[] = {DESK_GRID, DESK_ADD, DESK_SHARE,
                           DESK_NETWORK, DESK_ACCOUNT, DESK_SETTINGS};
    for (guint index = 0; index < G_N_ELEMENTS(names); index++) {
        GtkWidget *row = gtk_list_box_row_new();
        GtkWidget *line = gtk_box_new(GTK_ORIENTATION_HORIZONTAL, 10);
        pack(line, desk_icon(icons[index], 16));
        pack(line, label(titles[index], NULL));
        gtk_container_add(GTK_CONTAINER(row), line);
        g_object_set_data(G_OBJECT(row), "page", (gpointer)names[index]);
        gtk_container_add(GTK_CONTAINER(bench->nav), row);
    }
    GtkWidget *body = gtk_box_new(GTK_ORIENTATION_VERTICAL, 0);
    gtk_box_pack_start(GTK_BOX(shell), body, TRUE, TRUE, 0);
    bench->pages = gtk_stack_new();
    gtk_stack_set_homogeneous(GTK_STACK(bench->pages), FALSE);
    bench->feedback = label("", "feedback");
    gtk_label_set_selectable(GTK_LABEL(bench->feedback), TRUE);
    pack(body, bench->feedback);
    gtk_box_pack_start(GTK_BOX(body), bench->pages, TRUE, TRUE, 0);
    create_device_page(bench, illustration, size);
    create_pages(bench, version);
    g_signal_connect(bench->nav, "row-selected", G_CALLBACK(navigate), bench);
    g_signal_connect(bench->sidebar_devices, "row-selected", G_CALLBACK(show_device), bench);
    g_signal_connect(bench->sidebar_devices, "row-activated", G_CALLBACK(activate_device), bench);
    gtk_widget_show_all(bench->window);
    gtk_widget_hide(bench->add);
    show_device(NULL, NULL, bench);
    select_page(bench, 0);
}

int qd_workbench(const char *executable, const char *version, const guint8 *illustration, gsize size) {
    if (!gtk_init_check(NULL, NULL)) return 1;
    g_set_application_name("QuietDesk");
    Workbench bench = {.exe = executable};
    build_workbench(&bench, version, illustration, size);
    g_signal_connect(bench.window, "destroy", G_CALLBACK(destroy), NULL);
    refresh(&bench);
    gtk_main();
    return 0;
}
