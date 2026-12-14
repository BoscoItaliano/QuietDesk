package local.quietdesk.mobile.files;

import android.graphics.Color;
import android.text.format.Formatter;
import android.view.Gravity;
import android.view.View;
import android.widget.Button;
import android.widget.LinearLayout;
import android.widget.ProgressBar;
import android.widget.TextView;
import java.util.EnumSet;
import local.quietdesk.mobile.MobileUi;
import local.quietdesk.mobile.files.TransferHistory.Group;
import local.quietdesk.mobile.files.TransferHistory.Item;

final class TransferPanel extends LinearLayout {
    private final MobileUi ui;
    private final TransferHistory history;
    private boolean cancelling;
    private boolean cancellable = true;
    private final EnumSet<Group> expanded = EnumSet.noneOf(Group.class);
    private final TextView activeName;
    private final TextView progress;
    private final ProgressBar meter;
    private final Button stop;

    TransferPanel(android.content.Context context, MobileUi ui, TransferHistory history, Runnable cancel) {
        super(context);
        this.ui = ui;
        this.history = history;
        setOrientation(VERTICAL);
        setBackground(ui.background(ui.surface, 16, Color.TRANSPARENT));
        setPadding(ui.dp(14), ui.dp(4), ui.dp(14), ui.dp(10));
        activeName = ui.text("", 15, ui.text, true);
        activeName.setMaxLines(2);
        progress = ui.text("", 13, ui.muted, false);
        meter = new ProgressBar(context, null, android.R.attr.progressBarStyleHorizontal);
        meter.setMax(1000);
        stop = ui.button("取消传输", false);
        stop.setTextColor(ui.danger);
        stop.setOnClickListener(v -> cancel.run());
        refresh();
    }

    void refresh() {
        removeAllViews();
        for (Group group : Group.values()) {
            int count = 0;
            for (Item row : history.items()) if (row.group() == group) count++;
            if (count == 0 && group == Group.INCOMPLETE) continue;
            boolean open = expanded.contains(group);
            boolean canOpen = count > 0 && group != Group.ACTIVE;
            String label = group.title + "（" + count + "）";
            TextView header = ui.text(label + (canOpen ? open ? "  ▾" : "  ›" : ""), 15, ui.text, true);
            header.setGravity(Gravity.CENTER_VERTICAL);
            header.setMinimumHeight(ui.dp(46));
            header.setAccessibilityHeading(true);
            if (canOpen) {
                header.setBackground(ui.ripple(Color.TRANSPARENT, 10, Color.TRANSPARENT));
                header.setContentDescription((open ? "收起" : "展开") + label);
                header.setOnClickListener(v -> {
                    if (!expanded.remove(group)) expanded.add(group);
                    refresh();
                });
            }
            addView(header);
            if (group == Group.ACTIVE && count > 0) {
                addView(activeName);
                addView(progress);
                addView(meter);
                addView(stop);
                progress(cancelling, cancellable);
            } else if (open) {
                for (Item row : history.items()) if (row.group() == group) {
                    TextView item = ui.text((row.sending() ? "↑  " : "↓  ") + row.name(), 14, ui.text, true);
                    item.setMaxLines(2);
                    addView(item);
                    TextView detail = ui.text(row.detail() + (row.total() < 0 ? "" : "  ·  " + size(row.bytes())), 13, ui.muted, false);
                    detail.setPadding(0, ui.dp(4), 0, ui.dp(12));
                    addView(detail);
                }
            }
        }
        addView(ui.text("仅显示本次打开文件页期间的最近 100 项。", 12, ui.muted, false));
    }

    void progress(boolean cancelling, boolean cancellable) {
        this.cancelling = cancelling;
        this.cancellable = cancellable;
        Item row = history.active();
        if (row == null) return;
        activeName.setText((row.sending() ? "↑  " : "↓  ") + row.name());
        progress.setText(row.detail() + (row.total() < 0 ? "" : "  " + size(row.bytes()) + " / " + size(row.total())));
        meter.setIndeterminate(row.total() <= 0);
        if (row.total() > 0) meter.setProgress((int) (1000d * row.bytes() / row.total()));
        stop.setVisibility(cancellable ? View.VISIBLE : View.GONE);
        stop.setText(cancelling ? "正在取消…" : "取消传输");
        stop.setEnabled(!cancelling && cancellable);
    }

    private String size(long bytes) { return Formatter.formatShortFileSize(getContext(), bytes); }
}
