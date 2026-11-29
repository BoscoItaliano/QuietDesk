package local.quietdesk.mobile.session;

import android.content.Context;
import android.graphics.Canvas;
import android.graphics.Paint;
import android.graphics.Path;
import android.graphics.Rect;
import android.graphics.RectF;
import android.os.Bundle;
import android.view.MotionEvent;
import android.view.View;
import android.view.ViewGroup;
import android.view.accessibility.AccessibilityNodeInfo;
import android.view.accessibility.AccessibilityNodeProvider;

final class VirtualMouseView extends View {
    interface Actions {
        float[] clamp(float x, float y);
        void move(float x, float y, boolean dragging);
        void button(int button, boolean down);
        void wheel(int lines);
        void close();
    }

    private final Actions actions;
    private final Paint paint = new Paint(Paint.ANTI_ALIAS_FLAG);
    private int pressed = -1;
    private int wheel;
    private boolean moving;
    private float downRawX;
    private float downRawY;
    private float downLeft;
    private float downTop;
    private final AccessibilityNodeProvider accessibility = new AccessibilityNodeProvider() {
        @Override public AccessibilityNodeInfo createAccessibilityNodeInfo(int id) {
            if (id == View.NO_ID) {
                AccessibilityNodeInfo root = AccessibilityNodeInfo.obtain(VirtualMouseView.this);
                onInitializeAccessibilityNodeInfo(root);
                for (int child = 1; child <= 6; child++) root.addChild(VirtualMouseView.this, child);
                return root;
            }
            if (id < 1 || id > 6) return null;
            String[] labels = {"", "虚拟鼠标左键", "虚拟鼠标右键", "虚拟鼠标中键", "滚轮向上", "滚轮向下", "收起虚拟鼠标"};
            int w = getWidth(), top = SessionWidgets.dp(getContext(), 48), h = getHeight() - top;
            Rect rect = switch (id) {
                case 1 -> new Rect(0, top, w / 2, top + Math.round(h * .56f));
                case 2 -> new Rect(w / 2, top, w, top + Math.round(h * .56f));
                case 3 -> new Rect(w * 3 / 8, top + h * 45 / 100, w * 5 / 8, top + h * 67 / 100);
                case 4 -> new Rect(w * 3 / 8, top + h * 6 / 100, w * 5 / 8, top + h * 20 / 100);
                case 5 -> new Rect(w * 3 / 8, top + h * 20 / 100, w * 5 / 8, top + h * 34 / 100);
                default -> new Rect(w - SessionWidgets.dp(getContext(), 48), 0, w, top);
            };
            AccessibilityNodeInfo node = AccessibilityNodeInfo.obtain();
            node.setSource(VirtualMouseView.this, id);
            node.setParent(VirtualMouseView.this);
            node.setPackageName(getContext().getPackageName());
            node.setClassName("android.widget.Button");
            node.setContentDescription(labels[id]);
            node.setBoundsInParent(rect);
            int[] location = new int[2];
            getLocationOnScreen(location);
            rect.offset(location[0], location[1]);
            node.setBoundsInScreen(rect);
            node.setVisibleToUser(isShown());
            node.setEnabled(true);
            node.setClickable(true);
            node.addAction(AccessibilityNodeInfo.AccessibilityAction.ACTION_CLICK);
            return node;
        }

        @Override public boolean performAction(int id, int action, Bundle arguments) {
            if (action != AccessibilityNodeInfo.ACTION_CLICK || id < 1 || id > 6) return false;
            if (id <= 3) {
                int button = id == 1 ? 0 : id == 2 ? 1 : 2;
                actions.button(button, true);
                actions.button(button, false);
            } else if (id <= 5) {
                actions.wheel(id == 4 ? 3 : -3);
            } else {
                actions.close();
            }
            return true;
        }
    };
    private final Runnable repeat = new Runnable() {
        @Override public void run() {
            if (wheel != 0) {
                actions.wheel(wheel);
                postDelayed(this, 90);
            }
        }
    };

    VirtualMouseView(Context context, Actions actions) {
        super(context);
        this.actions = actions;
        setContentDescription("虚拟鼠标");
        setFocusable(true);
    }

    @Override public AccessibilityNodeProvider getAccessibilityNodeProvider() {
        return accessibility;
    }

    @Override protected void onDraw(Canvas canvas) {
        super.onDraw(canvas);
        float top = SessionWidgets.dp(getContext(), 48);
        float w = getWidth(), h = getHeight() - top;
        paint.setStyle(Paint.Style.FILL);
        paint.setColor(SessionPalette.LABEL);
        paint.setTextSize(SessionWidgets.dp(getContext(), 22));
        paint.setTextAlign(Paint.Align.CENTER);
        canvas.drawText("×", w - SessionWidgets.dp(getContext(), 12), top - SessionWidgets.dp(getContext(), 2), paint);
        canvas.save();
        canvas.translate(0, top);
        float divider = h * .56f;
        float stroke = SessionWidgets.dp(getContext(), 2);
        paint.setColor(SessionPalette.MOUSE_FILL);
        paint.setStyle(Paint.Style.FILL);
        Path body = new Path();
        body.addRoundRect(new RectF(stroke, stroke, w - stroke, h - stroke),
                new float[] {w * .37f, w * .37f, w * .37f, w * .37f,
                        w * .43f, w * .43f, w * .43f, w * .43f}, Path.Direction.CW);
        canvas.drawPath(body, paint);
        paint.setColor(SessionPalette.MOUSE_LINE);
        paint.setStyle(Paint.Style.STROKE);
        paint.setStrokeWidth(stroke);
        canvas.drawPath(body, paint);
        canvas.drawLine(stroke, divider, w - stroke, divider, paint);
        canvas.drawLine(w / 2, stroke, w / 2, divider, paint);
        drawButton(canvas, w / 2, h * .20f, w * .24f, h * .29f);
        drawButton(canvas, w / 2, divider, w * .24f, w * .24f);
        paint.setColor(SessionPalette.MOUSE_LINE);
        paint.setStyle(Paint.Style.FILL);
        SessionWidgets.triangle(getContext(), canvas, paint, w / 2, h * .20f - SessionWidgets.dp(getContext(), 7), true);
        SessionWidgets.triangle(getContext(), canvas, paint, w / 2, h * .20f + SessionWidgets.dp(getContext(), 7), false);
        paint.setStyle(Paint.Style.STROKE);
        for (int i = -1; i <= 1; i++) {
            float y = divider + i * SessionWidgets.dp(getContext(), 4);
            canvas.drawLine(w / 2 - SessionWidgets.dp(getContext(), 6), y, w / 2 + SessionWidgets.dp(getContext(), 6), y, paint);
        }
        canvas.restore();
    }

    private void drawButton(Canvas canvas, float cx, float cy, float width, float height) {
        RectF rect = new RectF(cx - width / 2, cy - height / 2, cx + width / 2, cy + height / 2);
        paint.setColor(SessionPalette.MOUSE_FILL);
        paint.setStyle(Paint.Style.FILL);
        canvas.drawRoundRect(rect, SessionWidgets.dp(getContext(), 8), SessionWidgets.dp(getContext(), 8), paint);
        paint.setStyle(Paint.Style.STROKE);
        paint.setColor(SessionPalette.MOUSE_LINE);
        canvas.drawRoundRect(rect, SessionWidgets.dp(getContext(), 8), SessionWidgets.dp(getContext(), 8), paint);
    }

    void positionPointer() {
        int top = SessionWidgets.dp(getContext(), 48);
        float[] point = actions.clamp(getX(), getY() + top);
        setX(point[0]);
        setY(point[1] - top);
        actions.move(point[0], point[1], false);
    }

    void cancel() {
        wheel = 0;
        removeCallbacks(repeat);
        if (pressed >= 0) actions.button(pressed, false);
        pressed = -1;
        moving = false;
    }

    @Override public boolean onTouchEvent(MotionEvent event) {
        float top = SessionWidgets.dp(getContext(), 48);
        float x = event.getX(), y = event.getY() - top;
        float w = getWidth(), h = getHeight() - top, divider = h * .56f;
        switch (event.getActionMasked()) {
            case MotionEvent.ACTION_DOWN:
                if (y < 0 && x <= w - SessionWidgets.dp(getContext(), 48)) return false;
                downRawX = event.getRawX();
                downRawY = event.getRawY();
                downLeft = getX();
                downTop = getY();
                if (x > w - SessionWidgets.dp(getContext(), 48) && y < 0) {
                    actions.close();
                } else if (Math.abs(x - w / 2) < w * .12f && y > h * .06f && y < h * .34f) {
                    wheel = y < h * .20f ? 3 : -3;
                    repeat.run();
                } else if (Math.abs(x - w / 2) < w * .12f && Math.abs(y - divider) < w * .12f) {
                    pressed = 2;
                    actions.button(pressed, true);
                } else if (y < divider) {
                    pressed = x < w / 2 ? 0 : 1;
                    actions.button(pressed, true);
                    moving = true;
                } else {
                    moving = true;
                }
                return true;
            case MotionEvent.ACTION_MOVE:
                if (moving && getParent() instanceof ViewGroup parent) {
                    float visible = SessionWidgets.dp(getContext(), 36);
                    float targetX = downLeft + event.getRawX() - downRawX;
                    float targetY = downTop + event.getRawY() - downRawY + top;
                    float[] point = actions.clamp(targetX, targetY);
                    setX(Math.max(0, Math.min(parent.getWidth() - visible, point[0])));
                    setY(Math.max(0, Math.min(parent.getHeight() - visible, point[1])) - top);
                    actions.move(point[0], point[1], pressed >= 0);
                }
                return true;
            case MotionEvent.ACTION_UP:
            case MotionEvent.ACTION_CANCEL:
                cancel();
                return true;
            default:
                return true;
        }
    }
}
