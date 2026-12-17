import AppKit
import QuietDeskCore
import SwiftUI

/// A fallback illustration never represents a live frame. Only the authorized selection supplies a snapshot.
struct DeskDeviceHeroArtwork: View {
    var previewImage: CGImage?
    @Environment(\.locale) private var locale
    private static let coast = Bundle.main.url(forResource: "DeskCoast", withExtension: "jpg")
        .flatMap { NSImage(contentsOf: $0) }

    var body: some View {
        GeometryReader { proxy in
            Group {
                if let previewImage {
                    Image(decorative: previewImage, scale: 1).resizable().scaledToFill()
                } else if let coast = Self.coast {
                    Image(nsImage: coast).resizable().scaledToFill()
                } else {
                    LinearGradient(colors: [Color(red: 0.12, green: 0.44, blue: 0.46),
                                            Color(red: 0.06, green: 0.21, blue: 0.34)],
                                   startPoint: .topLeading, endPoint: .bottomTrailing)
                }
            }
            .frame(width: proxy.size.width, height: proxy.size.height)
            .clipped()
        }
        .overlay {
            LinearGradient(stops: [
                .init(color: .clear, location: 0.45),
                .init(color: .black.opacity(0.22), location: 0.72),
                .init(color: .black.opacity(0.58), location: 1)
            ], startPoint: .top, endPoint: .bottom)
        }
        .accessibilityHidden(true)
    }
}

struct DeskDeviceCard<Actions: View>: View {
    let image: CGImage?
    let title: String
    let enabled: Bool
    var offline = false
    let open: () -> Void
    @ViewBuilder let actions: () -> Actions
    @Environment(\.colorSchemeContrast) private var contrast

    var body: some View {
        VStack(spacing: 0) {
            Button(action: open) {
                Color.clear
                    .aspectRatio(2.35, contentMode: .fit)
                    .frame(maxWidth: .infinity, minHeight: 196, maxHeight: 320)
                    .overlay {
                        DeskDeviceHeroArtwork(previewImage: offline ? nil : image)
                            .saturation(offline ? 0.12 : 1)
                    }
                    .overlay(alignment: .bottom) {
                        HStack(spacing: 8) {
                            Text(title)
                            Image(systemName: offline ? "moon.zzz" : "arrow.right")
                                .font(.system(size: 13.5, weight: .medium))
                                .accessibilityHidden(true)
                        }
                        .font(.system(size: 15, weight: .medium))
                        .foregroundStyle(.white)
                        .shadow(color: .black.opacity(0.45), radius: 3, y: 1)
                        .padding(.horizontal, 18)
                        .padding(.vertical, 8)
                        .background(.black.opacity(contrast == .increased ? 0.84 : 0.34), in: Capsule())
                        .overlay {
                            Capsule().strokeBorder(.white.opacity(0.22), lineWidth: 0.6)
                        }
                        .padding(.bottom, 20)
                    }
                    .contentShape(Rectangle())
            }
            .buttonStyle(DeskDeviceButtonStyle(preview: true))
            .disabled(!enabled)
            .accessibilityLabel(title)
            .accessibilityValue(QuietDeskText.text(image == nil || offline ? "设备示意" : "桌面快照"))

            Rectangle()
                .fill(DeskPalette.hairline)
                .frame(height: 1)
                .allowsHitTesting(false)

            HStack(spacing: 0) { actions() }
                .buttonStyle(DeskDeviceButtonStyle())
                .frame(minHeight: 48)
                .background(DeskPalette.cardBackground)
        }
        .clipShape(RoundedRectangle(cornerRadius: 12, style: .continuous))
        .overlay {
            RoundedRectangle(cornerRadius: 12, style: .continuous)
                .strokeBorder(DeskPalette.hairline, lineWidth: 1)
                .allowsHitTesting(false)
        }
    }
}

struct DeskDeviceAction: View {
    let title: String
    let symbol: String
    let action: () -> Void

    var body: some View {
        Button(action: action) {
            ViewThatFits(in: .horizontal) {
                Label(title, systemImage: symbol)
                    .labelStyle(.titleAndIcon)
                    .fixedSize()
                    .padding(.horizontal, 7)
                Image(systemName: symbol)
            }
            .font(.system(size: 13.5))
            .frame(maxWidth: .infinity, minHeight: 48)
            .contentShape(Rectangle())
        }
        .help(title)
        .accessibilityLabel(title)
    }
}

struct DeskDeviceSeparator: View {
    var body: some View {
        Rectangle().fill(DeskPalette.hairline).frame(width: 1, height: 18).accessibilityHidden(true)
    }
}

private struct DeskDeviceButtonStyle: ButtonStyle {
    var preview = false

    func makeBody(configuration: Configuration) -> some View {
        StyledLabel(configuration: configuration, preview: preview)
    }

    private struct StyledLabel: View {
        let configuration: ButtonStyle.Configuration
        let preview: Bool
        @Environment(\.isEnabled) private var isEnabled
        @Environment(\.isFocused) private var focused
        @State private var hovered = false

        var body: some View {
            configuration.label
                .foregroundStyle(DeskPalette.ink)
                .background(hovered && isEnabled ? DeskPalette.insetBackground : .clear)
                .overlay {
                    if configuration.isPressed { Color.black.opacity(0.12).allowsHitTesting(false) }
                    if focused {
                        Rectangle().strokeBorder(preview ? .white : DeskPalette.accent, lineWidth: 2)
                            .allowsHitTesting(false)
                    }
                }
                .brightness(preview && isEnabled && hovered ? 0.04 : 0)
                .opacity(isEnabled ? 1 : preview ? 0.78 : 0.46)
                .onHover { hovered = $0 }
        }
    }
}

struct DeskDeviceIdentity: View {
    let name: String
    let status: String
    let active: Bool
    var pending = false

    var body: some View {
        HStack(spacing: 10) {
            HStack(spacing: 4) {
                Circle()
                    .fill(active ? DeskPalette.statusLight : pending ? Color.orange : Color(white: 0.73))
                    .frame(width: 7, height: 7)
                    .accessibilityHidden(true)
                Text(status)
                    .font(.system(size: 11, weight: .medium))
                    .foregroundStyle(.white)
                    .lineLimit(1)
            }
            .padding(.horizontal, 9)
            .frame(height: 22)
            .background(DeskPalette.onlinePillBackground, in: Capsule())
            .overlay { Capsule().strokeBorder(.white.opacity(0.18), lineWidth: 0.5) }
            .fixedSize()
            Text(name)
                .font(.system(size: 14.5, weight: .semibold))
                .foregroundStyle(DeskPalette.ink)
                .lineLimit(1)
                .truncationMode(.middle)
                .help(name)
                .accessibilityAddTraits(.isHeader)
        }
    }
}

struct DeskQuickLaunchSection: View {
    let enabled: Bool
    let subtitle: String?
    let addAction: () -> Void
    @State private var hovered = false

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            HStack(spacing: 8) {
                Text(QuietDeskText.text("应用快速启动"))
                    .font(.system(size: 13.5, weight: .semibold))
                    .foregroundStyle(DeskPalette.ink)
                    .accessibilityAddTraits(.isHeader)
                if let subtitle, !subtitle.isEmpty {
                    Text(subtitle)
                        .font(.system(size: 11.5))
                        .foregroundStyle(DeskPalette.muted)
                }
            }

            Button(action: addAction) {
                VStack(spacing: 8) {
                    ZStack {
                        Circle()
                            .fill(hovered && enabled ? DeskPalette.subtleFill : DeskPalette.insetBackground)
                            .frame(width: 34, height: 34)
                        Image(systemName: "plus")
                            .font(.system(size: 14, weight: .medium))
                            .foregroundStyle(DeskPalette.secondary)
                    }
                    Text(QuietDeskText.text("添加"))
                        .font(.system(size: 12.5, weight: .medium))
                        .foregroundStyle(DeskPalette.secondary)
                }
                .frame(maxWidth: .infinity, minHeight: 112)
                .background(DeskPalette.cardBackground, in: RoundedRectangle(cornerRadius: 10, style: .continuous))
                .overlay {
                    RoundedRectangle(cornerRadius: 10, style: .continuous)
                        .strokeBorder(
                            hovered && enabled ? DeskPalette.accent.opacity(0.45) : DeskPalette.hairline,
                            style: StrokeStyle(lineWidth: 1.1, dash: [5, 4])
                        )
                }
                .contentShape(RoundedRectangle(cornerRadius: 10, style: .continuous))
            }
            .buttonStyle(.plain)
            .disabled(!enabled)
            .opacity(enabled ? 1 : 0.55)
            .onHover { hovered = $0 }
            .help(QuietDeskText.text("以独立应用模式连接并选择远端应用"))
            .accessibilityLabel(QuietDeskText.text("添加应用快速启动"))
        }
    }
}
