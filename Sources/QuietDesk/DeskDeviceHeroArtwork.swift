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
                .init(color: .clear, location: 0.40),
                .init(color: .black.opacity(0.25), location: 0.66),
                .init(color: .black.opacity(0.68), location: 1)
            ], startPoint: .top, endPoint: .bottom)
        }
        .overlay(alignment: .topLeading) {
            Text(QuietDeskText.text(previewImage == nil ? "设备示意" : "桌面快照", locale: locale))
                .font(.system(size: 10.5, weight: .medium))
                .foregroundStyle(.white)
                .padding(.horizontal, 8)
                .padding(.vertical, 4)
                .background(.black.opacity(0.62), in: Capsule())
                .padding(12)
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
                    .aspectRatio(2.5, contentMode: .fit)
                    .frame(maxWidth: .infinity, minHeight: 182, maxHeight: 310)
                    .overlay {
                        DeskDeviceHeroArtwork(previewImage: offline ? nil : image)
                            .saturation(offline ? 0.12 : 1)
                    }
                    .overlay(alignment: .bottom) {
                        HStack(spacing: 10) {
                            Text(title)
                            Image(systemName: offline ? "moon.zzz" : "arrow.right")
                                .font(.system(size: 14, weight: .medium))
                                .accessibilityHidden(true)
                        }
                        .font(.system(size: 16, weight: .medium))
                        .foregroundStyle(.white)
                        .shadow(color: .black.opacity(0.6), radius: 3, y: 1)
                        .padding(.horizontal, 16)
                        .padding(.vertical, 7)
                        .background(.black.opacity(contrast == .increased ? 0.84 : 0.27), in: Capsule())
                        .padding(.bottom, 18)
                    }
                    .contentShape(Rectangle())
            }
            .buttonStyle(DeskDeviceButtonStyle(preview: true))
            .disabled(!enabled)
            .accessibilityLabel(title)
            .accessibilityValue(QuietDeskText.text(image == nil || offline ? "设备示意" : "桌面快照"))

            HStack(spacing: 0) { actions() }
                .buttonStyle(DeskDeviceButtonStyle())
                .frame(minHeight: 48)
                .background(DeskPalette.cardBackground)
        }
        .clipShape(RoundedRectangle(cornerRadius: 6, style: .continuous))
        .overlay {
            RoundedRectangle(cornerRadius: 6, style: .continuous)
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
            .padding(.horizontal, 8)
            .frame(height: 21)
            .background(Color(white: 0.12), in: Capsule())
            .overlay { Capsule().strokeBorder(.white.opacity(0.25), lineWidth: 0.5) }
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
