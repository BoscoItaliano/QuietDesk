package local.quietdesk.mobile.session;

import android.content.Context;
import android.os.SystemClock;
import android.view.GestureDetector;
import android.view.HapticFeedbackConstants;
import android.view.InputDevice;
import android.view.MotionEvent;
import android.view.ScaleGestureDetector;
import android.view.View;
import local.quietdesk.mobile.core.NativeBridge;
import org.json.JSONObject;

/**
 * Translates mobile multi-touch gestures (Trackpad mode & Direct Touch mode), local pinch-zoom (1x..5x),
 * and physical Bluetooth/USB mouse events (including Android Pointer Capture) into `RemoteInput` commands.
 */
public final class TouchInputController {
    public static final int MODE_TRACKPAD = 0;
    public static final int MODE_DIRECT_TOUCH = 1;

    public interface Callback {
        long sessionHandle();

        boolean canInjectControl();

        long activeModifierFlags();

        void consumeOneShotModifiers();

        int remoteWidth();

        int remoteHeight();

        boolean supportsRelativeMouse();

        void onZoomChanged(float scale);
    }

    private final View stageView;
    private final View zoomContainer;
    private final CursorOverlayView cursorView;
    private final Callback callback;
    private final GestureDetector singleFingerDetector;
    private final ScaleGestureDetector scaleDetector;

    private int touchMode = MODE_TRACKPAD;
    private float zoomScale = 1.0f;
    private float panOffsetX = 0f;
    private float panOffsetY = 0f;

    private float lastTouchX;
    private float lastTouchY;
    private long lastTouchTimeMs;
    private boolean isTwoFingerGesture;
    private boolean isScrolling;
    private float twoFingerDownX;
    private float twoFingerDownY;
    private long twoFingerDownTimeMs;
    private boolean longPressDragging;
    private int mouseButtonsMask;
    private boolean pointerCaptured;

    public TouchInputController(Context context, View stageView, View zoomContainer, CursorOverlayView cursorView, Callback callback) {
        this.stageView = stageView;
        this.zoomContainer = zoomContainer;
        this.cursorView = cursorView;
        this.callback = callback;

        this.scaleDetector = new ScaleGestureDetector(context, new ScaleGestureDetector.SimpleOnScaleGestureListener() {
            @Override
            public boolean onScale(ScaleGestureDetector detector) {
                float next = Math.max(1.0f, Math.min(5.0f, zoomScale * detector.getScaleFactor()));
                if (Math.abs(next - zoomScale) > 0.002f) {
                    zoomScale = next;
                    if (zoomScale <= 1.01f) {
                        panOffsetX = 0f;
                        panOffsetY = 0f;
                    }
                    applyZoomTransform();
                    callback.onZoomChanged(zoomScale);
                }
                return true;
            }
        });

        this.singleFingerDetector = new GestureDetector(context, new GestureDetector.SimpleOnGestureListener() {
            @Override
            public boolean onSingleTapConfirmed(MotionEvent e) {
                if (!callback.canInjectControl() || isTwoFingerGesture) {
                    return false;
                }
                if (touchMode == MODE_DIRECT_TOUCH) {
                    double[] norm = viewToNormalized(e.getX(), e.getY());
                    cursorView.setCursorPosition(norm[0], norm[1]);
                }
                sendClick(0, 1);
                return true;
            }

            @Override
            public boolean onDoubleTap(MotionEvent e) {
                if (!callback.canInjectControl() || isTwoFingerGesture) {
                    return false;
                }
                if (touchMode == MODE_DIRECT_TOUCH) {
                    double[] norm = viewToNormalized(e.getX(), e.getY());
                    cursorView.setCursorPosition(norm[0], norm[1]);
                }
                sendClick(0, 2);
                return true;
            }

            @Override
            public void onLongPress(MotionEvent e) {
                if (!callback.canInjectControl() || isTwoFingerGesture) {
                    return;
                }
                stageView.performHapticFeedback(HapticFeedbackConstants.LONG_PRESS);
                if (touchMode == MODE_TRACKPAD) {
                    longPressDragging = true;
                    sendButton(true, 0, 1);
                } else {
                    double[] norm = viewToNormalized(e.getX(), e.getY());
                    cursorView.setCursorPosition(norm[0], norm[1]);
                    sendClick(1, 1);
                }
            }
        });

        stageView.setOnCapturedPointerListener((v, event) -> handleCapturedPointer(event));
    }

    public int getTouchMode() {
        return touchMode;
    }

    public void setTouchMode(int mode) {
        this.touchMode = mode;
        cursorView.setCursorVisible(callback.canInjectControl());
    }

    public float getZoomScale() {
        return zoomScale;
    }

    public void resetZoom() {
        zoomScale = 1.0f;
        panOffsetX = 0f;
        panOffsetY = 0f;
        applyZoomTransform();
        callback.onZoomChanged(1.0f);
    }

    public void releasePointerCaptureIfHeld() {
        if (pointerCaptured) {
            pointerCaptured = false;
            stageView.releasePointerCapture();
        }
    }

    public boolean onTouchEvent(MotionEvent event) {
        if (isMouseSource(event)) {
            return handleMouseTouchOrButton(event);
        }
        scaleDetector.onTouchEvent(event);

        int action = event.getActionMasked();
        int count = event.getPointerCount();

        if (action == MotionEvent.ACTION_DOWN) {
            isTwoFingerGesture = false;
            isScrolling = false;
            lastTouchX = event.getX(0);
            lastTouchY = event.getY(0);
            lastTouchTimeMs = SystemClock.uptimeMillis();
            if (touchMode == MODE_DIRECT_TOUCH && callback.canInjectControl()) {
                double[] norm = viewToNormalized(lastTouchX, lastTouchY);
                cursorView.setCursorPosition(norm[0], norm[1]);
            }
        } else if (action == MotionEvent.ACTION_POINTER_DOWN && count == 2) {
            isTwoFingerGesture = true;
            twoFingerDownX = (event.getX(0) + event.getX(1)) * 0.5f;
            twoFingerDownY = (event.getY(0) + event.getY(1)) * 0.5f;
            lastTouchX = twoFingerDownX;
            lastTouchY = twoFingerDownY;
            twoFingerDownTimeMs = SystemClock.uptimeMillis();
        } else if (action == MotionEvent.ACTION_MOVE) {
            if (count >= 2) {
                float midX = (event.getX(0) + event.getX(1)) * 0.5f;
                float midY = (event.getY(0) + event.getY(1)) * 0.5f;
                float dx = midX - lastTouchX;
                float dy = midY - lastTouchY;
                lastTouchX = midX;
                lastTouchY = midY;

                if (!scaleDetector.isInProgress() && Math.hypot(midX - twoFingerDownX, midY - twoFingerDownY) > 10f) {
                    if (zoomScale > 1.05f && touchMode == MODE_DIRECT_TOUCH) {
                        panOffsetX += dx;
                        panOffsetY += dy;
                        applyZoomTransform();
                    } else if (callback.canInjectControl()) {
                        if (!isScrolling) {
                            isScrolling = true;
                            sendScroll(0, 0, 1); // phase = began
                        }
                        sendScroll(dx * 1.6, dy * 1.6, 2); // phase = changed
                    }
                }
                return true;
            } else if (!isTwoFingerGesture && callback.canInjectControl()) {
                float x = event.getX(0);
                float y = event.getY(0);
                long now = SystemClock.uptimeMillis();
                double dt = Math.max(0.004, Math.min(0.1, (now - lastTouchTimeMs) / 1000.0));
                float dx = (x - lastTouchX) / zoomScale;
                float dy = (y - lastTouchY) / zoomScale;
                lastTouchX = x;
                lastTouchY = y;
                lastTouchTimeMs = now;

                if (Math.hypot(dx, dy) > 0.25f) {
                    if (touchMode == MODE_TRACKPAD) {
                        double density = Math.max(1.0, stageView.getResources().getDisplayMetrics().density);
                        double dxPts = dx / density;
                        double dyPts = dy / density;
                        double speed = Math.hypot(dxPts, dyPts) / dt;
                        double gain = Math.min(3.2, 1.05 + speed / 650.0);
                        double pxX = dxPts * gain * 1.45;
                        double pxY = dyPts * gain * 1.45;
                        double nx = cursorView.getNormX() + pxX / Math.max(320, callback.remoteWidth());
                        double ny = cursorView.getNormY() + pxY / Math.max(240, callback.remoteHeight());
                        cursorView.setCursorPosition(nx, ny);
                        sendPointerMotion(longPressDragging, pxX, pxY, false);
                    } else {
                        double[] norm = viewToNormalized(x, y);
                        cursorView.setCursorPosition(norm[0], norm[1]);
                        if (!longPressDragging) {
                            longPressDragging = true;
                            sendButton(true, 0, 1);
                        }
                        sendPointerMotion(true, 0, 0, false);
                    }
                }
            }
        } else if (action == MotionEvent.ACTION_POINTER_UP && count == 2) {
            long elapsed = SystemClock.uptimeMillis() - twoFingerDownTimeMs;
            float midX = (event.getX(0) + event.getX(1)) * 0.5f;
            float midY = (event.getY(0) + event.getY(1)) * 0.5f;
            if (!isScrolling && elapsed < 280 && Math.hypot(midX - twoFingerDownX, midY - twoFingerDownY) < 24f) {
                if (callback.canInjectControl()) {
                    stageView.performHapticFeedback(HapticFeedbackConstants.KEYBOARD_TAP);
                    if (touchMode == MODE_DIRECT_TOUCH) {
                        double[] norm = viewToNormalized(midX, midY);
                        cursorView.setCursorPosition(norm[0], norm[1]);
                    }
                    sendClick(1, 1);
                }
            }
        } else if (action == MotionEvent.ACTION_UP || action == MotionEvent.ACTION_CANCEL) {
            if (isScrolling) {
                isScrolling = false;
                sendScroll(0, 0, action == MotionEvent.ACTION_CANCEL ? 8 : 4);
            }
            if (longPressDragging) {
                longPressDragging = false;
                sendButton(false, 0, 1);
            }
        }

        if (!isTwoFingerGesture) {
            singleFingerDetector.onTouchEvent(event);
        }
        return true;
    }

    public boolean onGenericMotionEvent(MotionEvent event) {
        if (!isMouseSource(event) || !callback.canInjectControl()) {
            return false;
        }
        int action = event.getActionMasked();
        if (action == MotionEvent.ACTION_HOVER_MOVE) {
            double[] norm = viewToNormalized(event.getX(), event.getY());
            cursorView.setCursorPosition(norm[0], norm[1]);
            sendPointerMotion(false, 0, 0, false);
            return true;
        } else if (action == MotionEvent.ACTION_SCROLL) {
            float vScroll = event.getAxisValue(MotionEvent.AXIS_VSCROLL);
            float hScroll = event.getAxisValue(MotionEvent.AXIS_HSCROLL);
            sendWheelScroll(hScroll * 36.0, vScroll * 36.0, hScroll * 3.0, vScroll * 3.0);
            return true;
        }
        return false;
    }

    private boolean handleMouseTouchOrButton(MotionEvent event) {
        if (!callback.canInjectControl()) {
            return false;
        }
        if (callback.supportsRelativeMouse() && !pointerCaptured && stageView.hasWindowFocus()) {
            stageView.requestPointerCapture();
            pointerCaptured = true;
        }
        double[] norm = viewToNormalized(event.getX(), event.getY());
        cursorView.setCursorPosition(norm[0], norm[1]);

        int buttons = event.getButtonState();
        syncMouseButtons(buttons);
        if (event.getActionMasked() == MotionEvent.ACTION_MOVE) {
            sendPointerMotion(buttons != 0, 0, 0, false);
        }
        return true;
    }

    private boolean handleCapturedPointer(MotionEvent event) {
        if (!callback.canInjectControl()) {
            return false;
        }
        int action = event.getActionMasked();
        if (action == MotionEvent.ACTION_SCROLL) {
            float vScroll = event.getAxisValue(MotionEvent.AXIS_VSCROLL);
            float hScroll = event.getAxisValue(MotionEvent.AXIS_HSCROLL);
            sendWheelScroll(hScroll * 36.0, vScroll * 36.0, hScroll * 3.0, vScroll * 3.0);
            return true;
        }
        syncMouseButtons(event.getButtonState());
        float dx = event.getX();
        float dy = event.getY();
        if (dx != 0f || dy != 0f) {
            double nx = cursorView.getNormX() + dx / Math.max(320.0, callback.remoteWidth());
            double ny = cursorView.getNormY() + dy / Math.max(240.0, callback.remoteHeight());
            cursorView.setCursorPosition(nx, ny);
            sendPointerMotion(mouseButtonsMask != 0, dx, dy, callback.supportsRelativeMouse());
        }
        return true;
    }

    private void syncMouseButtons(int buttons) {
        int changed = buttons ^ mouseButtonsMask;
        mouseButtonsMask = buttons;
        if ((changed & MotionEvent.BUTTON_PRIMARY) != 0) {
            sendButton((buttons & MotionEvent.BUTTON_PRIMARY) != 0, 0, 1);
        }
        if ((changed & MotionEvent.BUTTON_SECONDARY) != 0) {
            sendButton((buttons & MotionEvent.BUTTON_SECONDARY) != 0, 1, 1);
        }
        if ((changed & MotionEvent.BUTTON_TERTIARY) != 0) {
            sendButton((buttons & MotionEvent.BUTTON_TERTIARY) != 0, 2, 1);
        }
    }

    private static boolean isMouseSource(MotionEvent event) {
        int src = event.getSource();
        return (src & InputDevice.SOURCE_MOUSE) == InputDevice.SOURCE_MOUSE
                || (src & InputDevice.SOURCE_MOUSE_RELATIVE) == InputDevice.SOURCE_MOUSE_RELATIVE;
    }

    private void applyZoomTransform() {
        float maxPanX = Math.max(0f, stageView.getWidth() * (zoomScale - 1f) * 0.5f);
        float maxPanY = Math.max(0f, stageView.getHeight() * (zoomScale - 1f) * 0.5f);
        panOffsetX = Math.max(-maxPanX, Math.min(maxPanX, panOffsetX));
        panOffsetY = Math.max(-maxPanY, Math.min(maxPanY, panOffsetY));
        zoomContainer.setScaleX(zoomScale);
        zoomContainer.setScaleY(zoomScale);
        zoomContainer.setTranslationX(panOffsetX);
        zoomContainer.setTranslationY(panOffsetY);
    }

    private double[] viewToNormalized(float viewX, float viewY) {
        float cx = stageView.getWidth() * 0.5f;
        float cy = stageView.getHeight() * 0.5f;
        float unzoomedX = (viewX - panOffsetX - cx) / zoomScale + cx;
        float unzoomedY = (viewY - panOffsetY - cy) / zoomScale + cy;

        int left = cursorView.getLeft();
        int top = cursorView.getTop();
        int w = Math.max(1, cursorView.getWidth());
        int h = Math.max(1, cursorView.getHeight());
        double nx = Math.max(0.0, Math.min(1.0, (unzoomedX - left) / w));
        double ny = Math.max(0.0, Math.min(1.0, (unzoomedY - top) / h));
        return new double[] {nx, ny};
    }

    private void sendPointerMotion(boolean dragging, double pointerDx, double pointerDy, boolean relative) {
        long handle = callback.sessionHandle();
        if (handle == 0) {
            return;
        }
        try {
            JSONObject inp = baseInput(dragging ? "drag" : "move");
            if (pointerDx != 0 || pointerDy != 0 || relative) {
                inp.put("pointerDeltaX", Math.max(-10000.0, Math.min(10000.0, pointerDx)));
                inp.put("pointerDeltaY", Math.max(-10000.0, Math.min(10000.0, pointerDy)));
            }
            if (relative) {
                inp.put("relativeMouse", true);
            }
            JSONObject cmd = new JSONObject();
            cmd.put("op", "input");
            cmd.put("input", inp);
            NativeBridge.viewerCommand(handle, cmd.toString());
        } catch (Exception ignored) {
        }
    }

    private void sendButton(boolean down, int button, int clicks) {
        long handle = callback.sessionHandle();
        if (handle == 0) {
            return;
        }
        try {
            JSONObject inp = baseInput(down ? "down" : "up");
            inp.put("button", button);
            inp.put("clicks", clicks);
            JSONObject cmd = new JSONObject();
            cmd.put("op", "flushPointer");
            cmd.put("input", inp);
            NativeBridge.viewerCommand(handle, cmd.toString());
            if (!down) {
                callback.consumeOneShotModifiers();
            }
        } catch (Exception ignored) {
        }
    }

    private void sendClick(int button, int clicks) {
        sendButton(true, button, clicks);
        sendButton(false, button, clicks);
    }

    private void sendScroll(double dx, double dy, int scrollPhase) {
        long handle = callback.sessionHandle();
        if (handle == 0) {
            return;
        }
        try {
            JSONObject inp = baseInput("scroll");
            inp.put("deltaX", Math.max(-3000.0, Math.min(3000.0, dx)));
            inp.put("deltaY", Math.max(-3000.0, Math.min(3000.0, dy)));
            inp.put("scrollPhase", scrollPhase);
            JSONObject cmd = new JSONObject();
            cmd.put("op", scrollPhase == 2 ? "input" : "flushPointer");
            cmd.put("input", inp);
            NativeBridge.viewerCommand(handle, cmd.toString());
        } catch (Exception ignored) {
        }
    }

    private void sendWheelScroll(double dx, double dy, double lineDx, double lineDy) {
        long handle = callback.sessionHandle();
        if (handle == 0) {
            return;
        }
        try {
            JSONObject inp = baseInput("scroll");
            inp.put("deltaX", Math.max(-3000.0, Math.min(3000.0, dx)));
            inp.put("deltaY", Math.max(-3000.0, Math.min(3000.0, dy)));
            inp.put("lineDeltaX", Math.max(-250.0, Math.min(250.0, lineDx)));
            inp.put("lineDeltaY", Math.max(-250.0, Math.min(250.0, lineDy)));
            JSONObject cmd = new JSONObject();
            cmd.put("op", "input");
            cmd.put("input", inp);
            NativeBridge.viewerCommand(handle, cmd.toString());
        } catch (Exception ignored) {
        }
    }

    private JSONObject baseInput(String kind) throws Exception {
        JSONObject inp = new JSONObject();
        inp.put("kind", kind);
        inp.put("x", cursorView.getNormX());
        inp.put("y", cursorView.getNormY());
        inp.put("button", 0);
        inp.put("keyCode", 0);
        inp.put("flags", callback.activeModifierFlags());
        inp.put("deltaX", 0.0);
        inp.put("deltaY", 0.0);
        inp.put("clicks", 1);
        inp.put("isRepeat", false);
        return inp;
    }
}
