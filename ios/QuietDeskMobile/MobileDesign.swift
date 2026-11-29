#if os(iOS)
import SwiftUI
import UIKit

enum MobilePalette {
    static let brand = adaptive(0x285DD6, 0x9BB8FF)
    static let action = Color(uiColor: rgb(0x285DD6))
    static let page = adaptive(0xF4F6FB, 0x141B2A)
    static let surface = adaptive(0xFFFFFF, 0x1C2639)
    static let ink = adaptive(0x14213B, 0xEDF2FF)
    static let muted = adaptive(0x505F79, 0xA8B4CE)
    static let line = adaptive(0xDCE4F1, 0x36415A)
    static let tint = adaptive(0xE9F0FF, 0x293A60)
    static let success = adaptive(0x11684C, 0x92E3C5)
    static let danger = adaptive(0xAE283D, 0xFF9DA9)
    static let session = Color(uiColor: sessionBackground)
    static let sessionSurface = Color(uiColor: rgb(0x232D43))
    static let sessionMuted = Color(uiColor: rgb(0xAEBBD2))

    static let sessionBackground = rgb(0x111623)

    private static func adaptive(_ light: UInt32, _ dark: UInt32) -> Color {
        let lightColor = rgb(light)
        let darkColor = rgb(dark)
        return Color(uiColor: UIColor { $0.userInterfaceStyle == .dark ? darkColor : lightColor })
    }

    private static func rgb(_ hex: UInt32) -> UIColor {
        UIColor(
            red: CGFloat((hex >> 16) & 0xFF) / 255,
            green: CGFloat((hex >> 8) & 0xFF) / 255,
            blue: CGFloat(hex & 0xFF) / 255,
            alpha: 1
        )
    }
}

extension View {
    func mobileCard(radius: CGFloat = 17) -> some View {
        let shape = RoundedRectangle(cornerRadius: radius, style: .continuous)
        return background(MobilePalette.surface, in: shape)
            .overlay { shape.strokeBorder(MobilePalette.line, lineWidth: 1).allowsHitTesting(false) }
    }
}

struct MobilePageTitle: View {
    let title: LocalizedStringKey

    var body: some View {
        Text(title)
            .font(.largeTitle.weight(.bold))
            .tracking(-0.8)
            .foregroundStyle(MobilePalette.ink)
            .frame(maxWidth: .infinity, alignment: .leading)
            .accessibilityAddTraits(.isHeader)
    }
}

struct MobileEntryRow: View {
    let title: String
    var subtitle: String? = nil
    let symbol: String
    var available = false
    var accessory = "chevron.right"

    var body: some View {
        HStack(spacing: 11) {
            Image(systemName: symbol)
                .font(.system(size: 16, weight: .medium))
                .foregroundStyle(MobilePalette.brand)
                .frame(width: 38, height: 38)
                .background(MobilePalette.tint, in: RoundedRectangle(cornerRadius: 11))
                .accessibilityHidden(true)
            VStack(alignment: .leading, spacing: 3) {
                Text(title).font(.subheadline.weight(.semibold)).foregroundStyle(MobilePalette.ink)
                if let subtitle {
                    Text(subtitle)
                        .font(.caption)
                        .foregroundStyle(available ? MobilePalette.success : MobilePalette.muted)
                }
            }
            Spacer(minLength: 4)
            if !accessory.isEmpty {
                Image(systemName: accessory)
                    .font(.caption.weight(.semibold))
                    .foregroundStyle(MobilePalette.muted)
                    .accessibilityHidden(true)
            }
        }
        .frame(minHeight: 64)
        .padding(.horizontal, 12)
        .contentShape(Rectangle())
        .accessibilityElement(children: .combine)
    }
}

struct MobileEmptyState: View {
    let title: LocalizedStringKey
    let message: LocalizedStringKey
    let symbol: String

    var body: some View {
        VStack(alignment: .leading, spacing: 7) {
            Image(systemName: symbol)
                .font(.title3)
                .foregroundStyle(MobilePalette.brand)
                .accessibilityHidden(true)
            Text(title)
                .font(.subheadline.weight(.semibold))
                .foregroundStyle(MobilePalette.ink)
            Text(message).font(.footnote).foregroundStyle(MobilePalette.muted)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(16)
        .overlay {
            RoundedRectangle(cornerRadius: 17)
                .strokeBorder(MobilePalette.line, style: StrokeStyle(lineWidth: 1, dash: [4, 4]))
                .allowsHitTesting(false)
        }
        .accessibilityElement(children: .combine)
    }
}

struct MobileActionStyle: ButtonStyle {
    var prominent = false

    func makeBody(configuration: Configuration) -> some View {
        configuration.label
            .font(.subheadline.weight(.semibold))
            .multilineTextAlignment(.center)
            .foregroundStyle(prominent ? .white : MobilePalette.ink)
            .frame(maxWidth: .infinity, minHeight: 50)
            .padding(.horizontal, 9)
            .padding(.vertical, 2)
            .background(
                prominent ? MobilePalette.action : MobilePalette.surface,
                in: RoundedRectangle(cornerRadius: 14)
            )
            .overlay {
                if !prominent {
                    RoundedRectangle(cornerRadius: 14)
                        .strokeBorder(MobilePalette.line, lineWidth: 1)
                        .allowsHitTesting(false)
                }
            }
            .opacity(configuration.isPressed ? 0.76 : 1)
    }
}

struct MobileField<Content: View>: View {
    let label: LocalizedStringKey
    @ViewBuilder let content: () -> Content

    var body: some View {
        VStack(alignment: .leading, spacing: 5) {
            Text(label)
                .font(.footnote.weight(.semibold))
                .foregroundStyle(MobilePalette.ink)
                .accessibilityHidden(true)
            content()
                .frame(minHeight: 46)
                .padding(.horizontal, 11)
                .foregroundStyle(MobilePalette.ink)
                .mobileCard(radius: 11)
        }
    }
}
#endif
