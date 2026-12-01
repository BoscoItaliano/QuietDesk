import AppKit
import SwiftUI

struct DeskDeviceHeroArtwork: View {
    static let secondary = Color(red: 0.85, green: 0.87, blue: 0.98)
    static let connected = Color(red: 0.62, green: 0.91, blue: 0.78)
    static let pending = Color(red: 0.99, green: 0.83, blue: 0.59)
    static let controlFill = Color(red: 0.15, green: 0.17, blue: 0.31)
    static let controlBorder = Color(red: 0.43, green: 0.45, blue: 0.62)
    private static let navy = Color(red: 0.075, green: 0.09, blue: 0.19)
    private static let illustration = Bundle.main.url(forResource: "DeskDeviceIllustration", withExtension: "jpg")
        .flatMap { NSImage(contentsOf: $0) }

    var body: some View {
        GeometryReader { proxy in
            ZStack(alignment: .trailing) {
                Self.navy
                if let image = Self.illustration {
                    Image(nsImage: image)
                        .resizable()
                        .scaledToFill()
                        .frame(width: min(proxy.size.width, proxy.size.height * 2), height: proxy.size.height, alignment: .trailing)
                        .clipped()
                        .mask {
                            LinearGradient(
                                stops: [.init(color: .clear, location: 0), .init(color: .black, location: 0.28)],
                                startPoint: .leading, endPoint: .trailing
                            )
                        }
                } else {
                    Image(systemName: "desktopcomputer")
                        .font(.system(size: 134, weight: .ultraLight))
                        .foregroundStyle(Self.secondary.opacity(0.22))
                        .padding(.trailing, 42)
                }
                LinearGradient(
                    stops: [
                        .init(color: Self.navy, location: 0),
                        .init(color: Self.navy.opacity(0.91), location: 0.34),
                        .init(color: Self.navy.opacity(0.61), location: 0.60),
                        .init(color: Self.navy.opacity(0.10), location: 1)
                    ],
                    startPoint: .leading, endPoint: .trailing
                )
            }
            .overlay(alignment: .bottomTrailing) {
                Text("设备示意")
                    .font(.system(size: 11, weight: .medium))
                    .foregroundStyle(Color.white)
                    .padding(.horizontal, 7)
                    .padding(.vertical, 4)
                    .background(Self.navy, in: RoundedRectangle(cornerRadius: 5))
                    .padding(13)
            }
        }
        .accessibilityHidden(true)
    }
}

struct DeskDeviceHeroButtonStyle: ButtonStyle {
    enum Tone { case primary, secondary }

    let tone: Tone

    init(_ tone: Tone) {
        self.tone = tone
    }

    func makeBody(configuration: Configuration) -> some View {
        Appearance(configuration: configuration, tone: tone)
    }

    private struct Appearance: View {
        let configuration: ButtonStyle.Configuration
        let tone: Tone
        @Environment(\.isEnabled) private var isEnabled
        @Environment(\.isFocused) private var isFocused
        @State private var hovering = false

        var body: some View {
            let shape = RoundedRectangle(cornerRadius: 9, style: .continuous)
            configuration.label
                .font(.system(size: 13, weight: .semibold))
                .foregroundStyle(tone == .primary ? Color(red: 0.11, green: 0.09, blue: 0.30) : .white)
                .padding(.horizontal, 13)
                .frame(minHeight: 40)
                .background(fill, in: shape)
                .overlay {
                    shape.strokeBorder(
                        isFocused ? .white : tone == .secondary ? DeskDeviceHeroArtwork.controlBorder : .clear,
                        lineWidth: isFocused ? 2 : 1
                    )
                }
                .opacity(isEnabled ? 1 : 0.50)
                .onHover { hovering = $0 }
        }

        private var fill: Color {
            let emphasized = isEnabled && (configuration.isPressed || hovering)
            switch tone {
            case .primary:
                return emphasized ? Color(red: 0.77, green: 0.75, blue: 1) : Color(red: 0.68, green: 0.66, blue: 1)
            case .secondary:
                return emphasized ? Color(red: 0.23, green: 0.25, blue: 0.42) : DeskDeviceHeroArtwork.controlFill
            }
        }
    }
}
