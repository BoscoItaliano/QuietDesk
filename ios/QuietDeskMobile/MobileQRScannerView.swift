#if os(iOS)
import AVFoundation
import PhotosUI
import QuietDeskCore
import SwiftUI
import UIKit
import Vision

struct MobileQRScannerSheet: View {
    let onDetected: (ConnectionInvitation) -> Void
    @Environment(\.dismiss) private var dismiss
    @State private var cameraMessage: String?
    @State private var selectedPhoto: PhotosPickerItem?
    @State private var photoError: String?

    var body: some View {
        NavigationStack {
            VStack(spacing: 16) {
                ZStack {
                    CameraQRPreview(
                        onInvitation: { invitation in
                            onDetected(invitation)
                            dismiss()
                        },
                        onStatusMessage: { msg in
                            cameraMessage = msg
                        }
                    )
                    .clipShape(RoundedRectangle(cornerRadius: 16, style: .continuous))

                    RoundedRectangle(cornerRadius: 16, style: .continuous)
                        .strokeBorder(.white.opacity(0.65), lineWidth: 2)
                        .frame(width: 230, height: 230)
                        .allowsHitTesting(false)

                    if let cameraMessage {
                        Text(cameraMessage)
                            .font(.subheadline)
                            .foregroundStyle(.white)
                            .multilineTextAlignment(.center)
                            .padding(16)
                            .background(.black.opacity(0.72), in: RoundedRectangle(cornerRadius: 12))
                            .padding(24)
                    }
                }
                .frame(maxWidth: .infinity, maxHeight: 380)
                .padding(.horizontal, 16)

                Text("将框对准桌面端「本机共享 → 连接二维码」即可离线填入连接信息")
                    .font(.footnote)
                    .foregroundStyle(.secondary)
                    .multilineTextAlignment(.center)
                    .padding(.horizontal, 20)

                PhotosPicker(selection: $selectedPhoto, matching: .images) {
                    Label("从相册选择二维码图片", systemImage: "photo.on.rectangle")
                        .frame(maxWidth: .infinity)
                }
                .buttonStyle(.bordered)
                .padding(.horizontal, 20)
                .onChange(of: selectedPhoto) { _, item in
                    guard let item else { return }
                    Task { await scanPhotoItem(item) }
                }

                if let photoError {
                    Text(photoError)
                        .font(.caption)
                        .foregroundStyle(.red)
                        .padding(.horizontal, 20)
                }

                Spacer()
            }
            .padding(.top, 12)
            .navigationTitle("扫描连接二维码")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("取消") { dismiss() }
                }
            }
        }
    }

    @MainActor
    private func scanPhotoItem(_ item: PhotosPickerItem) async {
        photoError = nil
        guard let data = try? await item.loadTransferable(type: Data.self),
              let uiImage = UIImage(data: data),
              let cgImage = uiImage.cgImage else {
            photoError = "无法读取所选图片"
            return
        }
        let request = VNDetectBarcodesRequest()
        request.symbologies = [.qr]
        do {
            try VNImageRequestHandler(cgImage: cgImage, options: [:]).perform([request])
            for observation in request.results ?? [] {
                if let raw = observation.payloadStringValue,
                   let invitation = ConnectionInvitation(text: raw) {
                    onDetected(invitation)
                    dismiss()
                    return
                }
            }
            photoError = "未在图片中识别到有效的 QuietDesk 连接二维码"
        } catch {
            photoError = "离线识别失败：\(error.localizedDescription)"
        }
    }
}

private struct CameraQRPreview: UIViewControllerRepresentable {
    let onInvitation: (ConnectionInvitation) -> Void
    let onStatusMessage: (String?) -> Void

    func makeUIViewController(context: Context) -> ScannerViewController {
        let controller = ScannerViewController()
        controller.onInvitation = onInvitation
        controller.onStatusMessage = onStatusMessage
        return controller
    }

    func updateUIViewController(_ uiViewController: ScannerViewController, context: Context) {}
}

private final class ScannerViewController: UIViewController, AVCaptureMetadataOutputObjectsDelegate {
    var onInvitation: ((ConnectionInvitation) -> Void)?
    var onStatusMessage: ((String?) -> Void)?

    private let session = AVCaptureSession()
    private var previewLayer: AVCaptureVideoPreviewLayer?
    private var delivered = false

    override func viewDidLoad() {
        super.viewDidLoad()
        view.backgroundColor = .black
        checkPermissionAndConfigure()
    }

    override func viewDidLayoutSubviews() {
        super.viewDidLayoutSubviews()
        previewLayer?.frame = view.bounds
    }

    override func viewWillDisappear(_ animated: Bool) {
        super.viewWillDisappear(animated)
        let capture = session
        DispatchQueue.global(qos: .userInitiated).async {
            if capture.isRunning { capture.stopRunning() }
        }
    }

    private func checkPermissionAndConfigure() {
        switch AVCaptureDevice.authorizationStatus(for: .video) {
        case .authorized:
            configureSession()
        case .notDetermined:
            AVCaptureDevice.requestAccess(for: .video) { [weak self] granted in
                DispatchQueue.main.async {
                    if granted { self?.configureSession() }
                    else { self?.onStatusMessage?("未授予相机权限，可在系统设置中开启或改用相册导入") }
                }
            }
        default:
            onStatusMessage?("相机权限未开启，请在系统设置中授权相机或从相册导入")
        }
    }

    private func configureSession() {
        guard let device = AVCaptureDevice.default(for: .video),
              let input = try? AVCaptureDeviceInput(device: device),
              session.canAddInput(input) else {
            onStatusMessage?("当前设备没有可用的摄像头")
            return
        }
        session.addInput(input)

        let output = AVCaptureMetadataOutput()
        guard session.canAddOutput(output) else {
            onStatusMessage?("无法初始化离线二维码扫描器")
            return
        }
        session.addOutput(output)
        output.setMetadataObjectsDelegate(self, queue: .main)
        if output.availableMetadataObjectTypes.contains(.qr) {
            output.metadataObjectTypes = [.qr]
        }

        let layer = AVCaptureVideoPreviewLayer(session: session)
        layer.videoGravity = .resizeAspectFill
        layer.frame = view.bounds
        view.layer.addSublayer(layer)
        previewLayer = layer
        onStatusMessage?(nil)

        let capture = session
        DispatchQueue.global(qos: .userInitiated).async {
            capture.startRunning()
        }
    }

    func metadataOutput(
        _ output: AVCaptureMetadataOutput,
        didOutput metadataObjects: [AVMetadataObject],
        from connection: AVCaptureConnection
    ) {
        guard !delivered else { return }
        for obj in metadataObjects {
            guard let readable = obj as? AVMetadataMachineReadableCodeObject,
                  readable.type == .qr,
                  let text = readable.stringValue,
                  let invitation = ConnectionInvitation(text: text) else { continue }
            delivered = true
            UIImpactFeedbackGenerator(style: .medium).impactOccurred()
            onInvitation?(invitation)
            return
        }
    }
}
#endif
