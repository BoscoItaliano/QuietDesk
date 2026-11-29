package local.quietdesk.mobile.qr;

import android.Manifest;
import android.app.Activity;
import android.content.Context;
import android.content.Intent;
import android.content.pm.PackageManager;
import android.graphics.Bitmap;
import android.graphics.BitmapFactory;
import android.graphics.Color;
import android.graphics.ImageFormat;
import android.graphics.SurfaceTexture;
import android.graphics.Typeface;
import android.graphics.drawable.GradientDrawable;
import android.hardware.camera2.CameraCharacteristics;
import android.hardware.camera2.CameraCaptureSession;
import android.hardware.camera2.CameraDevice;
import android.hardware.camera2.CameraManager;
import android.hardware.camera2.CaptureRequest;
import android.media.Image;
import android.media.ImageReader;
import android.net.Uri;
import android.os.Bundle;
import android.os.Handler;
import android.os.HandlerThread;
import android.os.VibrationEffect;
import android.os.Vibrator;
import android.util.TypedValue;
import android.view.Gravity;
import android.view.Surface;
import android.view.TextureView;
import android.view.View;
import android.widget.Button;
import android.widget.FrameLayout;
import android.widget.LinearLayout;
import android.widget.TextView;
import java.io.InputStream;
import java.nio.ByteBuffer;
import java.util.Arrays;
import java.util.Collections;
import java.util.concurrent.atomic.AtomicBoolean;
import local.quietdesk.mobile.core.NativeBridge;
import org.json.JSONObject;

/**
 * Offline QR scanner using Android Camera2 YUV_420_888 Y-plane and gallery image import,
 * decoded locally via Rust `qr_decode` with zero Google Play Services or cloud dependencies.
 */
public final class QrScannerActivity extends Activity {
    public static final String EXTRA_ADDRESS = "address";
    public static final String EXTRA_PORT = "port";
    public static final String EXTRA_CODE = "code";
    public static final String EXTRA_INVITATION = "invitation";

    private static final int REQ_CAMERA = 1001;
    private static final int REQ_GALLERY = 1002;

    private TextureView textureView;
    private TextView statusLabel;
    private HandlerThread cameraThread;
    private Handler cameraHandler;
    private CameraDevice cameraDevice;
    private CameraCaptureSession captureSession;
    private ImageReader imageReader;
    private final AtomicBoolean delivered = new AtomicBoolean(false);
    private final AtomicBoolean decodingFrame = new AtomicBoolean(false);

    @Override
    protected void onCreate(Bundle savedInstanceState) {
        super.onCreate(savedInstanceState);

        LinearLayout root = new LinearLayout(this);
        root.setOrientation(LinearLayout.VERTICAL);
        root.setBackgroundColor(Color.parseColor("#10151E"));
        int pad = dp(18);
        root.setPadding(pad, dp(28), pad, pad);

        LinearLayout header = new LinearLayout(this);
        header.setOrientation(LinearLayout.HORIZONTAL);
        header.setGravity(Gravity.CENTER_VERTICAL);

        TextView title = new TextView(this);
        title.setText("扫描连接二维码");
        title.setTextColor(Color.WHITE);
        title.setTextSize(TypedValue.COMPLEX_UNIT_SP, 20);
        title.setTypeface(Typeface.DEFAULT_BOLD);
        LinearLayout.LayoutParams titleLp = new LinearLayout.LayoutParams(0, LinearLayout.LayoutParams.WRAP_CONTENT, 1f);
        header.addView(title, titleLp);

        Button cancelBtn = new Button(this);
        cancelBtn.setText("取消");
        cancelBtn.setOnClickListener(v -> finish());
        header.addView(cancelBtn);
        root.addView(header);

        FrameLayout previewBox = new FrameLayout(this);
        LinearLayout.LayoutParams boxLp = new LinearLayout.LayoutParams(
                LinearLayout.LayoutParams.MATCH_PARENT, 0, 1f);
        boxLp.topMargin = dp(16);
        boxLp.bottomMargin = dp(16);

        textureView = new TextureView(this);
        previewBox.addView(textureView, new FrameLayout.LayoutParams(
                FrameLayout.LayoutParams.MATCH_PARENT, FrameLayout.LayoutParams.MATCH_PARENT));

        View reticle = new View(this);
        GradientDrawable border = new GradientDrawable();
        border.setColor(Color.TRANSPARENT);
        border.setCornerRadius(dp(16));
        border.setStroke(dp(2), Color.argb(190, 255, 255, 255));
        reticle.setBackground(border);
        FrameLayout.LayoutParams reticleLp = new FrameLayout.LayoutParams(dp(230), dp(230), Gravity.CENTER);
        previewBox.addView(reticle, reticleLp);

        statusLabel = new TextView(this);
        statusLabel.setTextColor(Color.WHITE);
        statusLabel.setTextSize(TypedValue.COMPLEX_UNIT_SP, 13);
        statusLabel.setGravity(Gravity.CENTER);
        statusLabel.setPadding(dp(14), dp(10), dp(14), dp(10));
        statusLabel.setBackgroundColor(Color.argb(175, 0, 0, 0));
        FrameLayout.LayoutParams statusLp = new FrameLayout.LayoutParams(
                FrameLayout.LayoutParams.MATCH_PARENT, FrameLayout.LayoutParams.WRAP_CONTENT, Gravity.BOTTOM);
        statusLabel.setText("对准桌面端「连接二维码」即可离线填入地址与配对码");
        previewBox.addView(statusLabel, statusLp);

        root.addView(previewBox, boxLp);

        Button galleryBtn = new Button(this);
        galleryBtn.setText("从相册选择二维码图片");
        galleryBtn.setOnClickListener(v -> openGalleryPicker());
        root.addView(galleryBtn, new LinearLayout.LayoutParams(
                LinearLayout.LayoutParams.MATCH_PARENT, LinearLayout.LayoutParams.WRAP_CONTENT));

        setContentView(root);
    }

    @Override
    protected void onResume() {
        super.onResume();
        startCameraThread();
        if (textureView.isAvailable()) {
            ensurePermissionAndOpenCamera();
        } else {
            textureView.setSurfaceTextureListener(new TextureView.SurfaceTextureListener() {
                @Override
                public void onSurfaceTextureAvailable(SurfaceTexture surface, int width, int height) {
                    ensurePermissionAndOpenCamera();
                }

                @Override
                public void onSurfaceTextureSizeChanged(SurfaceTexture surface, int width, int height) {}

                @Override
                public boolean onSurfaceTextureDestroyed(SurfaceTexture surface) {
                    return true;
                }

                @Override
                public void onSurfaceTextureUpdated(SurfaceTexture surface) {}
            });
        }
    }

    @Override
    protected void onPause() {
        closeCamera();
        stopCameraThread();
        super.onPause();
    }

    private void ensurePermissionAndOpenCamera() {
        if (checkSelfPermission(Manifest.permission.CAMERA) == PackageManager.PERMISSION_GRANTED) {
            openBackCamera();
        } else {
            requestPermissions(new String[] {Manifest.permission.CAMERA}, REQ_CAMERA);
        }
    }

    @Override
    public void onRequestPermissionsResult(int requestCode, String[] permissions, int[] grantResults) {
        super.onRequestPermissionsResult(requestCode, permissions, grantResults);
        if (requestCode == REQ_CAMERA) {
            if (grantResults.length > 0 && grantResults[0] == PackageManager.PERMISSION_GRANTED) {
                openBackCamera();
            } else {
                statusLabel.setText("未授予相机权限，可在系统设置开启或点击下方从相册导入二维码");
            }
        }
    }

    @SuppressWarnings("deprecation")
    private void openGalleryPicker() {
        Intent intent = new Intent(Intent.ACTION_OPEN_DOCUMENT);
        intent.addCategory(Intent.CATEGORY_OPENABLE);
        intent.setType("image/*");
        startActivityForResult(intent, REQ_GALLERY);
    }

    @Override
    protected void onActivityResult(int requestCode, int resultCode, Intent data) {
        super.onActivityResult(requestCode, resultCode, data);
        if (requestCode == REQ_GALLERY && resultCode == RESULT_OK && data != null && data.getData() != null) {
            final Uri uri = data.getData();
            statusLabel.setText("正在离线识别所选图片…");
            new Thread(() -> decodeGalleryUri(uri), "quietdesk-qr-gallery").start();
        }
    }

    private void decodeGalleryUri(Uri uri) {
        try {
            BitmapFactory.Options bounds = new BitmapFactory.Options();
            bounds.inJustDecodeBounds = true;
            try (InputStream in = getContentResolver().openInputStream(uri)) {
                BitmapFactory.decodeStream(in, null, bounds);
            }
            int sample = 1;
            int maxDim = Math.max(bounds.outWidth, bounds.outHeight);
            while (maxDim / sample > 1400) {
                sample *= 2;
            }
            BitmapFactory.Options decodeOpts = new BitmapFactory.Options();
            decodeOpts.inSampleSize = sample;
            decodeOpts.inPreferredConfig = Bitmap.Config.ARGB_8888;
            Bitmap bmp;
            try (InputStream in = getContentResolver().openInputStream(uri)) {
                bmp = BitmapFactory.decodeStream(in, null, decodeOpts);
            }
            if (bmp == null) {
                runOnUiThread(() -> statusLabel.setText("无法解码所选图片"));
                return;
            }
            int w = bmp.getWidth();
            int h = bmp.getHeight();
            int[] pixels = new int[w * h];
            bmp.getPixels(pixels, 0, w, 0, 0, w, h);
            bmp.recycle();

            byte[] yPlane = new byte[w * h];
            for (int i = 0; i < pixels.length; i++) {
                int c = pixels[i];
                int r = (c >> 16) & 0xFF;
                int g = (c >> 8) & 0xFF;
                int b = c & 0xFF;
                yPlane[i] = (byte) ((77 * r + 150 * g + 29 * b) >> 8);
            }

            if (!tryDeliverLuminance(yPlane, w, h, w)) {
                runOnUiThread(() -> statusLabel.setText("未在图片中识别到有效的 QuietDesk 连接二维码"));
            }
        } catch (Exception e) {
            runOnUiThread(() -> statusLabel.setText("读取图片失败：" + e.getMessage()));
        }
    }

    private void openBackCamera() {
        if (checkSelfPermission(Manifest.permission.CAMERA) != PackageManager.PERMISSION_GRANTED) {
            return;
        }
        CameraManager mgr = (CameraManager) getSystemService(Context.CAMERA_SERVICE);
        if (mgr == null) {
            statusLabel.setText("无法访问相机服务");
            return;
        }
        try {
            String selectedId = null;
            for (String id : mgr.getCameraIdList()) {
                CameraCharacteristics chars = mgr.getCameraCharacteristics(id);
                Integer facing = chars.get(CameraCharacteristics.LENS_FACING);
                if (facing != null && facing == CameraCharacteristics.LENS_FACING_BACK) {
                    selectedId = id;
                    break;
                }
                if (selectedId == null) {
                    selectedId = id;
                }
            }
            if (selectedId == null) {
                statusLabel.setText("当前设备未检测到可用摄像头，请从相册导入二维码图片");
                return;
            }

            imageReader = ImageReader.newInstance(640, 480, ImageFormat.YUV_420_888, 2);
            imageReader.setOnImageAvailableListener(this::onCameraImageAvailable, cameraHandler);

            mgr.openCamera(selectedId, new CameraDevice.StateCallback() {
                @Override
                public void onOpened(CameraDevice camera) {
                    cameraDevice = camera;
                    startPreviewSession(camera);
                }

                @Override
                public void onDisconnected(CameraDevice camera) {
                    camera.close();
                    cameraDevice = null;
                }

                @Override
                public void onError(CameraDevice camera, int error) {
                    camera.close();
                    cameraDevice = null;
                    runOnUiThread(() -> statusLabel.setText("摄像头打开失败（错误码 " + error + "），可从相册导入"));
                }
            }, cameraHandler);
        } catch (Exception e) {
            statusLabel.setText("摄像头初始化失败：" + e.getMessage());
        }
    }

    @SuppressWarnings("deprecation")
    private void startPreviewSession(CameraDevice camera) {
        SurfaceTexture st = textureView.getSurfaceTexture();
        if (st == null || imageReader == null) {
            return;
        }
        st.setDefaultBufferSize(640, 480);
        Surface previewSurface = new Surface(st);
        Surface analysisSurface = imageReader.getSurface();
        try {
            final CaptureRequest.Builder builder = camera.createCaptureRequest(CameraDevice.TEMPLATE_PREVIEW);
            builder.addTarget(previewSurface);
            builder.addTarget(analysisSurface);
            builder.set(CaptureRequest.CONTROL_AF_MODE, CaptureRequest.CONTROL_AF_MODE_CONTINUOUS_PICTURE);

            camera.createCaptureSession(
                    Arrays.asList(previewSurface, analysisSurface),
                    new CameraCaptureSession.StateCallback() {
                        @Override
                        public void onConfigured(CameraCaptureSession session) {
                            if (cameraDevice == null) {
                                return;
                            }
                            captureSession = session;
                            try {
                                session.setRepeatingRequest(builder.build(), null, cameraHandler);
                            } catch (Exception ignored) {
                            }
                        }

                        @Override
                        public void onConfigureFailed(CameraCaptureSession session) {
                            runOnUiThread(() -> statusLabel.setText("相机预览配置失败"));
                        }
                    },
                    cameraHandler);
        } catch (Exception ignored) {
        }
    }

    private void onCameraImageAvailable(ImageReader reader) {
        Image image = reader.acquireLatestImage();
        if (image == null) {
            return;
        }
        try {
            if (delivered.get() || !decodingFrame.compareAndSet(false, true)) {
                return;
            }
            try {
                Image.Plane yPlane = image.getPlanes()[0];
                ByteBuffer buf = yPlane.getBuffer();
                int w = image.getWidth();
                int h = image.getHeight();
                int rowStride = yPlane.getRowStride();
                int pixelStride = yPlane.getPixelStride();

                byte[] luminance;
                int effectiveStride;
                if (pixelStride == 1) {
                    luminance = new byte[buf.remaining()];
                    buf.get(luminance);
                    effectiveStride = rowStride;
                } else {
                    luminance = new byte[w * h];
                    byte[] rowBuf = new byte[rowStride];
                    for (int y = 0; y < h; y++) {
                        buf.position(y * rowStride);
                        int toRead = Math.min(rowStride, buf.remaining());
                        buf.get(rowBuf, 0, toRead);
                        for (int x = 0; x < w; x++) {
                            luminance[y * w + x] = rowBuf[x * pixelStride];
                        }
                    }
                    effectiveStride = w;
                }
                tryDeliverLuminance(luminance, w, h, effectiveStride);
            } finally {
                decodingFrame.set(false);
            }
        } finally {
            image.close();
        }
    }

    private boolean tryDeliverLuminance(byte[] yPlane, int width, int height, int rowStride) {
        if (delivered.get()) {
            return true;
        }
        try {
            JSONObject qrRes = new JSONObject(NativeBridge.decodeQrLuminance(yPlane, width, height, rowStride));
            if (!qrRes.optBoolean("ok")) {
                return false;
            }
            String decodedText = qrRes.optString("text", "");
            JSONObject inv = new JSONObject(NativeBridge.parseInvitation(decodedText));
            if (!inv.optBoolean("ok")) {
                return false;
            }
            if (!delivered.compareAndSet(false, true)) {
                return true;
            }
            final String address = inv.getString("address");
            final int port = inv.getInt("port");
            final String code = inv.getString("code");
            final String fullText = inv.optString("text", decodedText);

            runOnUiThread(() -> {
                vibrateBrief();
                Intent result = new Intent();
                result.putExtra(EXTRA_ADDRESS, address);
                result.putExtra(EXTRA_PORT, port);
                result.putExtra(EXTRA_CODE, code);
                result.putExtra(EXTRA_INVITATION, fullText);
                setResult(RESULT_OK, result);
                finish();
            });
            return true;
        } catch (Exception ignored) {
            return false;
        }
    }

    @SuppressWarnings("deprecation")
    private void vibrateBrief() {
        try {
            Vibrator vib = (Vibrator) getSystemService(Context.VIBRATOR_SERVICE);
            if (vib != null && vib.hasVibrator()) {
                vib.vibrate(VibrationEffect.createOneShot(35, VibrationEffect.DEFAULT_AMPLITUDE));
            }
        } catch (Exception ignored) {
        }
    }

    private void closeCamera() {
        if (captureSession != null) {
            try {
                captureSession.close();
            } catch (Exception ignored) {
            }
            captureSession = null;
        }
        if (cameraDevice != null) {
            try {
                cameraDevice.close();
            } catch (Exception ignored) {
            }
            cameraDevice = null;
        }
        if (imageReader != null) {
            try {
                imageReader.close();
            } catch (Exception ignored) {
            }
            imageReader = null;
        }
    }

    private void startCameraThread() {
        cameraThread = new HandlerThread("quietdesk-camera2");
        cameraThread.start();
        cameraHandler = new Handler(cameraThread.getLooper());
    }

    private void stopCameraThread() {
        if (cameraThread != null) {
            cameraThread.quitSafely();
            try {
                cameraThread.join(500);
            } catch (InterruptedException ignored) {
                Thread.currentThread().interrupt();
            }
            cameraThread = null;
            cameraHandler = null;
        }
    }

    private int dp(int value) {
        return Math.round(TypedValue.applyDimension(
                TypedValue.COMPLEX_UNIT_DIP, value, getResources().getDisplayMetrics()));
    }
}
