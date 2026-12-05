#include <gtk/gtk.h>
#include <string.h>

typedef struct {
    const char *exe;
    GtkWidget *window, *pages, *nav, *devices, *sidebar_devices, *account_state, *connect_method, *connect_fields;
    GtkWidget *host, *port, *code, *invite, *server, *pin, *user, *password, *totp;
    GtkWidget *probe_host, *probe_port, *probe_code, *listen, *mic, *software;
    GtkWidget *feedback;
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
}

static void feedback(GtkWidget *label, const char *text) {
    char *valid = g_utf8_make_valid(text, -1);
    gtk_label_set_text(GTK_LABEL(label), valid);
    g_free(valid);
}

static void navigate(GtkListBox *box, GtkListBoxRow *row, Workbench *bench) {
    (void)box;
    if (!row) return;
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
    if (style) gtk_style_context_add_class(gtk_widget_get_style_context(widget), style);
    return widget;
}

static void pack(GtkWidget *box, GtkWidget *child) {
    gtk_box_pack_start(GTK_BOX(box), child, FALSE, FALSE, 0);
}

static void click_connect_device(GtkButton *button, Workbench *bench);

static GtkWidget *button(const char *title, const char *style, GCallback callback, Workbench *bench) {
    GtkWidget *widget = gtk_button_new_with_label(title);
    if (style) gtk_style_context_add_class(gtk_widget_get_style_context(widget), style);
    g_signal_connect(widget, "clicked", callback, bench);
    return widget;
}

static void render_devices(Workbench *bench, GtkWidget *list, const char *out) {
    g_auto(GStrv) lines = g_strsplit(out, "\n", -1);
    gboolean signed_in = g_strcmp0(lines[0], "logged-in") == 0;
    GList *children = gtk_container_get_children(GTK_CONTAINER(list));
    g_list_free_full(children, (GDestroyNotify)gtk_widget_destroy);
    gboolean has_devices = FALSE;
    if (signed_in) {
        for (char **line = lines + 1; *line; ++line) {
            char *tab = strchr(*line, '\t');
            if (!tab) continue;
            char *id = g_strndup(*line, tab - *line);
            GtkWidget *row = button(tab[1] ? tab + 1 : id, NULL, G_CALLBACK(click_connect_device), bench);
            g_object_set_data_full(G_OBJECT(row), "device", id, g_free);
            GtkLabel *name = GTK_LABEL(gtk_bin_get_child(GTK_BIN(row)));
            gtk_label_set_max_width_chars(name, 25);
            gtk_label_set_ellipsize(name, PANGO_ELLIPSIZE_END);
            gtk_widget_set_halign(row, GTK_ALIGN_START);
            pack(list, row);
            has_devices = TRUE;
        }
    }
    if (!has_devices)
        pack(list, label(signed_in ? "暂无同账号设备" : "登录后可查看同账号设备。", "muted"));
    gtk_widget_show_all(list);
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
    if (!communicated) {
        notice(bench, error->message);
    } else if (!g_subprocess_get_successful(G_SUBPROCESS(object))) {
        notice(bench, err && *err ? g_strstrip(err) : "操作未完成。");
    } else {
        if (job->snapshot) {
            const char *state = out ? out : "";
            feedback(bench->account_state, g_str_has_prefix(state, "logged-in\n") ? "已登录" : "未登录");
            render_devices(bench, bench->devices, state);
            render_devices(bench, bench->sidebar_devices, state);
        }
        else notice(bench, job->success ? job->success : out ? g_strstrip(out) : "");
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
    refresh(bench);
}

static void click_connect_device(GtkButton *button, Workbench *bench) {
    const char *id = g_object_get_data(G_OBJECT(button), "device");
    const char *argv[] = {bench->exe, "view", "account", id, NULL};
    launch(bench, argv, NULL, "正在打开远程桌面…", (Job){.account = TRUE, .viewer = TRUE, .success = "远程会话已关闭。"});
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
    GtkWidget *scroll = gtk_scrolled_window_new(NULL, NULL);
    GtkWidget *content = gtk_box_new(GTK_ORIENTATION_VERTICAL, 14);
    gtk_container_set_border_width(GTK_CONTAINER(content), 24);
    gtk_container_add(GTK_CONTAINER(scroll), content);
    pack(content, label(title, "page-title"));
    pack(content, label(summary, "muted"));
    gtk_stack_add_named(GTK_STACK(bench->pages), scroll, name);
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
    gtk_widget_grab_focus(bench->host);
}

static void create_pages(Workbench *bench, const char *version) {
    GtkWidget *content = page(bench, "devices", "全部设备", "打开已登录账号中的设备，或新建一个配对连接。");
    GtkWidget *panel = card(content, "我的设备 · 个人空间");
    bench->devices = gtk_box_new(GTK_ORIENTATION_VERTICAL, 8);
    pack(bench->devices, label("正在读取账号状态…", "muted"));
    pack(panel, bench->devices);
    pack(actions(panel), button("刷新设备", NULL, G_CALLBACK(click_refresh), bench));
    panel = card(content, "远程桌面");
    pack(panel, label("连接后将在独立窗口显示远程桌面。", "preview"));
    pack(actions(panel), button("新建连接", "primary", G_CALLBACK(new_connection), bench));

    content = page(bench, "connect", "新建连接", "使用被控端提供的配对码或 QuietDesk 邀请。");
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

int qd_workbench(const char *executable, const char *version) {
    if (!gtk_init_check(NULL, NULL)) return 1;
    g_set_application_name("QuietDesk");
    Workbench bench = {.exe = executable};
    bench.window = gtk_window_new(GTK_WINDOW_TOPLEVEL);
    gtk_window_set_title(GTK_WINDOW(bench.window), "QuietDesk");
    gtk_window_set_default_size(GTK_WINDOW(bench.window), 1100, 760);
    gtk_widget_set_size_request(bench.window, 700, 500);
    gtk_window_set_position(GTK_WINDOW(bench.window), GTK_WIN_POS_CENTER);
    g_signal_connect(bench.window, "destroy", G_CALLBACK(destroy), NULL);

    GtkCssProvider *css = gtk_css_provider_new();
    gtk_css_provider_load_from_data(css,
        "window { background: #f5f7fb; color: #17253a; }"
        "label { color: #17253a; }"
        ".sidebar, .sidebar list { background: #f1f5fb; }"
        ".sidebar { padding: 12px; border-right: 1px solid #e2e9f2; }"
        ".sidebar row { padding: 9px; border-radius: 7px; }"
        ".sidebar row:selected { background: #e6efff; }"
        ".sidebar row:selected label { color: #1d5aca; }"
        ".brand { font-size: 18px; font-weight: bold; }"
        ".page-title { font-size: 25px; font-weight: bold; }"
        ".muted, .feedback { color: #52647e; }"
        ".card { padding: 14px; background: #fff; border: 1px solid #e2e9f2; border-radius: 9px; }"
        ".card-title { font-size: 16px; font-weight: bold; }"
        ".preview { padding: 68px 12px; background: #f2f4fa; border-radius: 7px; color: #52647e; }"
        "button { background-image: none; background-color: #fff; border: 1px solid #e2e9f2; border-radius: 7px; color: #17253a; }"
        "button:hover { background-color: #e6efff; }"
        "button.primary { background-color: #1d5aca; border-color: #1d5aca; }"
        "button.primary:hover { background-color: #153f93; }"
        "button.primary label { color: #fff; }"
        ".feedback { background: #fff; border-top: 1px solid #e2e9f2; padding: 8px 24px; }",
        -1, NULL);
    gtk_style_context_add_provider_for_screen(gtk_widget_get_screen(bench.window),
        GTK_STYLE_PROVIDER(css), GTK_STYLE_PROVIDER_PRIORITY_APPLICATION);
    g_object_unref(css);

    GtkWidget *shell = gtk_box_new(GTK_ORIENTATION_HORIZONTAL, 0);
    gtk_container_add(GTK_CONTAINER(bench.window), shell);
    GtkWidget *sidebar = gtk_box_new(GTK_ORIENTATION_VERTICAL, 10);
    gtk_widget_set_size_request(sidebar, 194, -1);
    gtk_style_context_add_class(gtk_widget_get_style_context(sidebar), "sidebar");
    pack(shell, sidebar);
    pack(sidebar, label("▣  QuietDesk", "brand"));
    pack(sidebar, button("＋ 新建连接", NULL, G_CALLBACK(new_connection), &bench));
    bench.nav = gtk_list_box_new();
    pack(sidebar, bench.nav);
    const char *names[] = {"devices", "connect", "share", "network", "account", "settings"};
    const char *titles[] = {"▦  全部设备", "＋  新建连接", "⇧  本机共享", "◇  网络与线路", "◉  账号", "⚙  设置"};
    for (guint index = 0; index < G_N_ELEMENTS(names); index++) {
        GtkWidget *row = gtk_list_box_row_new();
        gtk_container_add(GTK_CONTAINER(row), label(titles[index], NULL));
        g_object_set_data(G_OBJECT(row), "page", (gpointer)names[index]);
        gtk_container_add(GTK_CONTAINER(bench.nav), row);
    }
    pack(sidebar, gtk_separator_new(GTK_ORIENTATION_HORIZONTAL));
    pack(sidebar, label("我的设备", "card-title"));
    GtkWidget *device_scroll = gtk_scrolled_window_new(NULL, NULL);
    gtk_scrolled_window_set_policy(GTK_SCROLLED_WINDOW(device_scroll), GTK_POLICY_NEVER, GTK_POLICY_AUTOMATIC);
    bench.sidebar_devices = gtk_box_new(GTK_ORIENTATION_VERTICAL, 6);
    gtk_container_add(GTK_CONTAINER(device_scroll), bench.sidebar_devices);
    gtk_box_pack_start(GTK_BOX(sidebar), device_scroll, TRUE, TRUE, 0);

    GtkWidget *body = gtk_box_new(GTK_ORIENTATION_VERTICAL, 0);
    gtk_box_pack_start(GTK_BOX(shell), body, TRUE, TRUE, 0);
    bench.pages = gtk_stack_new();
    gtk_stack_set_homogeneous(GTK_STACK(bench.pages), FALSE);
    gtk_box_pack_start(GTK_BOX(body), bench.pages, TRUE, TRUE, 0);
    bench.feedback = label("", "feedback");
    gtk_label_set_selectable(GTK_LABEL(bench.feedback), TRUE);
    pack(body, bench.feedback);
    create_pages(&bench, version);
    g_signal_connect(bench.nav, "row-selected", G_CALLBACK(navigate), &bench);
    gtk_widget_show_all(bench.window);
    select_page(&bench, 0);
    refresh(&bench);
    gtk_main();
    return 0;
}
