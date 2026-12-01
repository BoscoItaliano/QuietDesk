package local.quietdesk.mobile.files;

import android.app.Activity;
import android.content.ContentResolver;
import android.content.Intent;
import android.database.Cursor;
import android.net.Uri;
import android.os.Bundle;
import android.os.Handler;
import android.os.Looper;
import android.provider.OpenableColumns;
import android.text.format.Formatter;
import android.view.View;
import android.view.ViewGroup;
import android.widget.BaseAdapter;
import android.widget.Button;
import android.widget.LinearLayout;
import android.widget.ListView;
import android.widget.TextView;
import android.widget.Toast;
import java.io.File;
import java.io.IOException;
import java.io.InputStream;
import java.io.OutputStream;
import java.nio.file.Files;
import java.util.ArrayList;
import java.util.List;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;
import local.quietdesk.mobile.MobileUi;
import local.quietdesk.mobile.core.NativeBridge;
import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;

public final class AccountFilesActivity extends Activity {
    public static final String EXTRA_PEER = "local.quietdesk.mobile.files.PEER";
    public static final String EXTRA_NAME = "local.quietdesk.mobile.files.NAME";
    private static final int OPEN = 6101;
    private static final int SAVE = 6102;

    private record Entry(String name, String path, String kind, long bytes) {}
    private record Download(File file, String name) {}

    private final Handler screen = new Handler(Looper.getMainLooper());
    private final ExecutorService storage = Executors.newSingleThreadExecutor();
    private final List<Entry> entries = new ArrayList<>();
    private volatile long handle;
    private long revision;
    private boolean ready;
    private boolean busy;
    private boolean saving;
    private String peer;
    private String path = "";
    private String parent;
    private File staging;
    private File upload;
    private Download download;
    private MobileUi ui;
    private TextView status;
    private Button up;
    private Button send;
    private Button retry;
    private EntryList items;

    private final Runnable poll = new Runnable() {
        @Override public void run() {
            if (handle == 0) return;
            JSONObject reply = command("state", "handle", handle, "since", revision);
            if (!reply.optBoolean("ok")) {
                fail(reply.optString("error", "文件连接已关闭"));
                return;
            }
            revision = reply.optLong("revision");
            JSONObject update = reply.optJSONObject("update");
            if (update != null) render(update);
            if (handle != 0) screen.postDelayed(this, 150);
        }
    };

    @Override protected void onCreate(Bundle saved) {
        super.onCreate(saved);
        peer = getIntent().getStringExtra(EXTRA_PEER);
        try {
            staging = Files.createTempDirectory(getCacheDir().toPath(), "account-files-").toFile();
        } catch (IOException error) {
            Toast.makeText(this, "无法准备本机文件暂存目录", Toast.LENGTH_SHORT).show();
            finish();
            return;
        }
        ui = new MobileUi(this);
        LinearLayout content = ui.vertical();
        content.setBackgroundColor(ui.page);
        int inset = ui.dp(16);
        content.setPadding(inset, inset, inset, inset);
        content.addView(ui.text(getIntent().getStringExtra(EXTRA_NAME), 22, ui.text, true));
        status = ui.text("", 14, ui.muted, false);
        status.setAccessibilityLiveRegion(View.ACCESSIBILITY_LIVE_REGION_POLITE);
        content.addView(status);

        LinearLayout tools = ui.horizontal();
        Button done = ui.button("关闭", false);
        done.setOnClickListener(view -> finish());
        tools.addView(done);
        up = ui.button("上一级", false);
        up.setOnClickListener(view -> sendOperation("list", "path", parent));
        tools.addView(up);
        send = ui.button("上传", true);
        send.setOnClickListener(view -> {
            Intent picker = new Intent(Intent.ACTION_OPEN_DOCUMENT)
                    .addCategory(Intent.CATEGORY_OPENABLE).setType("*/*");
            choose(picker, OPEN);
        });
        tools.addView(send);
        retry = ui.button("重新连接", false);
        retry.setOnClickListener(view -> connect());
        tools.addView(retry);
        content.addView(tools);

        ListView list = new ListView(this);
        items = new EntryList();
        list.setAdapter(items);
        list.setOnItemClickListener((view, item, position, id) -> {
            if (!ready || busy) return;
            Entry entry = entries.get(position);
            if ("file".equals(entry.kind())) {
                beginDownload(entry);
            } else {
                sendOperation("list", "path", entry.path());
            }
        });
        content.addView(list, new LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, 0, 1f));
        setContentView(content);
        ui.applySystemInsets(content, getWindow(), ui.page, ui.page);
        connect();
    }

    private void connect() {
        reset();
        updateButtons();
        status.setText("正在连接文件服务…");
        revision = 0;
        JSONObject opened = command("open", "peer", peer);
        handle = opened.optLong("handle");
        if (handle == 0) {
            fail(opened.optString("error", "无法连接文件服务"));
            return;
        }
        screen.post(poll);
    }

    private void render(JSONObject update) {
        switch (update.optString("status")) {
            case "listing" -> {
                releaseUpload();
                ready = true;
                busy = false;
                path = update.optString("path");
                parent = update.isNull("parent") ? null : update.optString("parent");
                replaceEntries(update.optJSONArray("entries"));
                String location = path.isEmpty() ? "共享目录" : path;
                if (update.optBoolean("truncated")) location += " · 仅显示部分条目";
                status.setText(location);
            }
            case "uploadCommitted" -> status.setText("上传已完成，正在刷新目录…");
            case "uploading", "downloading" -> status.setText(size(update.optLong("bytes")) + " / " + size(update.optLong("total")));
            case "downloaded" -> {
                if (download == null) return;
                Intent picker = new Intent(Intent.ACTION_CREATE_DOCUMENT)
                        .addCategory(Intent.CATEGORY_OPENABLE).setType("application/octet-stream")
                        .putExtra(Intent.EXTRA_TITLE, download.name());
                status.setText("请选择保存位置");
                choose(picker, SAVE);
            }
            case "failed" -> {
                fail(update.optString("error", "文件连接已断开"));
                return;
            }
            default -> { }
        }
        updateButtons();
    }

    private void replaceEntries(JSONArray values) {
        entries.clear();
        if (values != null) for (int i = 0; i < values.length(); i++) {
            JSONObject value = values.optJSONObject(i);
            if (value == null) continue;
            String kind = value.optString("kind");
            entries.add(new Entry(value.optString("name"), value.optString("path"), kind, value.optLong("size")));
        }
        items.notifyDataSetChanged();
    }

    private void beginDownload(Entry entry) {
        try {
            File location = Files.createTempDirectory(staging.toPath(), "download-").toFile();
            download = new Download(new File(location, "transferred"), entry.name());
            sendOperation("download", "path", entry.path(), "destination", download.file().getAbsolutePath());
        } catch (IOException error) {
            status.setText("无法准备下载文件");
        }
    }

    private void sendOperation(String kind, Object... values) {
        JSONObject operation = object(values);
        try {
            operation.put("kind", kind);
        } catch (JSONException error) {
            fail("无法读取文件操作");
            return;
        }
        busy = true;
        updateButtons();
        if (!command("operate", "handle", handle, "operation", operation).optBoolean("ok")) {
            fail("文件连接已不可用");
        }
    }

    private void choose(Intent picker, int request) {
        busy = true;
        updateButtons();
        try {
            startActivityForResult(picker, request);
        } catch (android.content.ActivityNotFoundException error) {
            finishLocal("系统文件选择器不可用");
        }
    }

    @Override protected void onActivityResult(int request, int result, Intent data) {
        super.onActivityResult(request, result, data);
        if ((request != OPEN && request != SAVE) || handle == 0) return;
        Uri uri = result == RESULT_OK && data != null ? data.getData() : null;
        if (uri == null || !ContentResolver.SCHEME_CONTENT.equals(uri.getScheme())) {
            finishLocal("已取消");
            return;
        }
        long session = handle;
        if (request == OPEN) {
            status.setText("正在准备上传…");
            storage.execute(() -> stageUpload(uri, session));
        } else if (download != null) {
            File file = download.file();
            status.setText("正在保存…");
            saving = true;
            storage.execute(() -> saveDownload(uri, file, session));
        }
    }

    private void stageUpload(Uri uri, long session) {
        File directory = null;
        try {
            String name = selectedName(uri);
            directory = Files.createTempDirectory(staging.toPath(), "upload-").toFile();
            File source = new File(directory, name);
            try (InputStream in = getContentResolver().openInputStream(uri);
                 OutputStream out = Files.newOutputStream(source.toPath())) {
                copy(in, out, session);
            }
            screen.post(() -> {
                if (handle != session) {
                    deleteOperationFiles(source);
                    return;
                }
                upload = source;
                sendOperation("upload", "source", source.getAbsolutePath(), "directory", path);
            });
        } catch (Exception error) {
            cleanup(directory);
            screen.post(() -> { if (handle == session) finishLocal("无法读取所选文件"); });
        }
    }

    private String selectedName(Uri uri) throws IOException {
        try (Cursor cursor = getContentResolver().query(uri, new String[]{OpenableColumns.DISPLAY_NAME}, null, null, null)) {
            if (cursor != null && cursor.moveToFirst()) {
                String name = cursor.getString(0);
                if (name != null && !name.isBlank() && !name.equals(".") && !name.equals("..")
                        && !name.contains("/") && !name.contains("\\")) return name;
            }
        }
        throw new IOException();
    }

    private void saveDownload(Uri uri, File file, long session) {
        String message = "文件已保存";
        try (InputStream in = Files.newInputStream(file.toPath());
             OutputStream out = getContentResolver().openOutputStream(uri, "w")) {
            copy(in, out, session);
        } catch (Exception error) {
            message = "保存未完成";
        }
        String result = message;
        screen.post(() -> { if (handle == session) finishLocal(result); });
    }

    private void copy(InputStream in, OutputStream out, long session) throws IOException {
        if (in == null || out == null) throw new IOException();
        byte[] chunk = new byte[64 * 1024];
        for (int length; (length = in.read(chunk)) != -1;) {
            if (handle != session) throw new IOException();
            out.write(chunk, 0, length);
        }
    }

    private void finishLocal(String message) {
        saving = false;
        releaseDownload();
        busy = false;
        status.setText(message);
        updateButtons();
    }

    private void fail(String message) {
        boolean savingFile = saving;
        reset();
        status.setText(savingFile ? message + "。本机文件可能只保存了一部分。" : message);
        updateButtons();
    }

    private void reset() {
        screen.removeCallbacks(poll);
        long previous = handle;
        handle = 0;
        if (previous != 0) command("close", "handle", previous);
        releaseUpload();
        releaseDownload();
        saving = false;
        ready = false;
        busy = false;
        entries.clear();
        items.notifyDataSetChanged();
    }

    private void updateButtons() {
        up.setEnabled(ready && !busy && parent != null);
        send.setEnabled(ready && !busy && !path.isEmpty());
        retry.setVisibility(handle == 0 && !ready ? View.VISIBLE : View.GONE);
    }

    private void releaseUpload() {
        if (upload != null) deleteOperationFiles(upload);
        upload = null;
    }

    private void releaseDownload() {
        if (download != null) deleteOperationFiles(download.file());
        download = null;
    }

    private static void deleteOperationFiles(File file) {
        cleanup(file.getParentFile());
    }

    private static void cleanup(File directory) {
        if (directory == null) return;
        File[] children = directory.listFiles();
        if (children != null) for (File child : children) child.delete();
        directory.delete();
    }

    private static JSONObject command(String op, Object... values) {
        try {
            JSONObject command = object(values).put("op", op);
            return new JSONObject(NativeBridge.accountFilesCommand(command.toString()));
        } catch (JSONException | LinkageError error) {
            return new JSONObject();
        }
    }

    private static JSONObject object(Object... values) {
        JSONObject object = new JSONObject();
        try {
            for (int i = 0; i < values.length; i += 2) object.put((String) values[i], values[i + 1]);
            return object;
        } catch (JSONException error) {
            throw new IllegalArgumentException(error);
        }
    }

    private String size(long bytes) {
        return Formatter.formatShortFileSize(this, bytes);
    }

    @Override protected void onDestroy() {
        if (staging != null) {
            reset();
            storage.execute(() -> cleanup(staging));
        }
        storage.shutdown();
        super.onDestroy();
    }

    private final class EntryList extends BaseAdapter {
        @Override public int getCount() { return entries.size(); }
        @Override public Entry getItem(int index) { return entries.get(index); }
        @Override public long getItemId(int index) { return index; }

        @Override public View getView(int index, View previous, ViewGroup container) {
            Entry entry = getItem(index);
            TextView row = previous instanceof TextView text ? text : ui.text("", 16, ui.text, false);
            int padding = ui.dp(12);
            row.setPadding(0, padding, 0, padding);
            boolean file = "file".equals(entry.kind());
            row.setText(file ? entry.name() + " · " + size(entry.bytes()) : entry.name() + " ›");
            row.setContentDescription((file ? "下载 " : "打开 ") + entry.name());
            return row;
        }
    }
}
