import AppKit
import SwiftUI

enum DeskWorkspaceSection: String, CaseIterable, Identifiable {
    case connect
    case sharing
    case network
    case benchmark
    case preferences
    case account

    var id: String { rawValue }

    var title: String {
        switch self {
        case .connect: return "全部设备"
        case .sharing: return "本机共享"
        case .network: return "网络与线路"
        case .benchmark: return "网络与线路"
        case .preferences: return "设置"
        case .account: return "账号"
        }
    }

    var symbol: String {
        switch self {
        case .connect: return "square.grid.2x2"
        case .sharing: return "square.and.arrow.up"
        case .network: return "point.3.connected.trianglepath.dotted"
        case .benchmark: return "speedometer"
        case .preferences: return "gearshape"
        case .account: return "person.crop.circle"
        }
    }
}

enum DeskPalette {
    static let accent = adaptive(0x0965C9, 0x83BEFF, contrast: 0x153F93, darkContrast: 0xD4E4FF)
    static let actionFill = adaptive(0x0965C9, 0x095FC0, contrast: 0x153F93, darkContrast: 0x17498F)
    static let ink = adaptive(0x1D1D1F, 0xF5F5F7, contrast: 0x0E1318)
    static let secondary = adaptive(0x53555B, 0xC0C2C8, contrast: 0x333D47)
    static let muted = adaptive(0x65686F, 0xABAEB6, contrast: 0x46505B)
    static let canvasBackground = adaptive(0xFFFFFF, 0x1E1E20, contrast: 0xFFFFFF, darkContrast: 0x151626)
    static let cardBackground = adaptive(0xFFFFFF, 0x262628, contrast: 0xFFFFFF, darkContrast: 0x222439)
    static let sidebarBackground = adaptive(0xF5F5F6, 0x242426, contrast: 0xE5E7F0, darkContrast: 0x1C1E31)
    static let insetBackground = adaptive(0xF7F7F8, 0x212123, contrast: 0xECEEF5, darkContrast: 0x181A2B)
    static let subtleFill = adaptive(0xECECEE, 0x343437, contrast: 0xDDE1F0, darkContrast: 0x383D5B)
    static let selection = adaptive(0xEBF4FF, 0x193A60, contrast: 0xCEDFFF, darkContrast: 0x365884)
    static let hairline = adaptive(0xE5E5E7, 0x38383C, contrast: 0x98A0BB, darkContrast: 0x7883A6)
    static let sidebarSelection = adaptive(0xE5E5E7, 0x3A3A3D, contrast: 0xC7C7CC, darkContrast: 0x57575B)
    static let toolbarBackground = adaptive(0xECECED, 0x2C2C2E, contrast: 0xDADDE0, darkContrast: 0x1B1B1D)
    static let onlinePillBackground = adaptive(0x1D1D1F, 0x111113, contrast: 0x000000, darkContrast: 0x000000)
    static let keycapBackground = adaptive(0xE8F1FC, 0x1E3554, contrast: 0xD3E5FF, darkContrast: 0x274772)
    static let statusLight = adaptive(0x28C65C, 0x38D977, contrast: 0x007A30)
    static let emerald = adaptive(0x067448, 0x82E1BD, contrast: 0x0B5E3C)
    static let amber = adaptive(0x805311, 0xFFCE89, contrast: 0x753F05)
    static let coral = adaptive(0xD93025, 0xFF6961, contrast: 0xB31412, darkContrast: 0xFF9DAB)

    private static func adaptive(
        _ light: UInt32, _ dark: UInt32, contrast: UInt32? = nil, darkContrast: UInt32? = nil
    ) -> Color {
        Color(nsColor: NSColor(name: nil) { appearance in
            let match = appearance.bestMatch(from: [
                .accessibilityHighContrastDarkAqua, .accessibilityHighContrastAqua, .darkAqua, .aqua
            ])
            let hex: UInt32
            switch match {
            case .accessibilityHighContrastDarkAqua: hex = darkContrast ?? dark
            case .accessibilityHighContrastAqua: hex = contrast ?? light
            case .darkAqua: hex = dark
            default: hex = light
            }
            return NSColor(
                srgbRed: CGFloat((hex >> 16) & 255) / 255,
                green: CGFloat((hex >> 8) & 255) / 255,
                blue: CGFloat(hex & 255) / 255,
                alpha: 1
            )
        })
    }
}

extension View {
    func deskSurface() -> some View {
        background(DeskPalette.canvasBackground)
            .foregroundStyle(DeskPalette.ink)
            .tint(DeskPalette.accent)
    }

    func deskInputBox(focused: Bool = false, cornerRadius: CGFloat = 8, minHeight: CGFloat = 35) -> some View {
        textFieldStyle(.plain)
            .padding(.horizontal, 11)
            .padding(.vertical, 6)
            .frame(minHeight: minHeight)
            .background(DeskPalette.cardBackground, in: RoundedRectangle(cornerRadius: cornerRadius, style: .continuous))
            .overlay {
                RoundedRectangle(cornerRadius: cornerRadius, style: .continuous)
                    .strokeBorder(focused ? DeskPalette.accent : DeskPalette.hairline, lineWidth: focused ? 1.8 : 1)
            }
    }
}

struct DeskSearchField: View {
    let placeholder: String
    @Binding var text: String
    var accessibilityTitle: String = "搜索"
    @FocusState private var isFocused: Bool

    var body: some View {
        HStack(spacing: 8) {
            Image(systemName: "magnifyingglass")
                .font(.system(size: 12.5, weight: .medium))
                .foregroundStyle(DeskPalette.muted)
                .accessibilityHidden(true)
            TextField(placeholder, text: $text)
                .textFieldStyle(.plain)
                .font(.system(size: 13))
                .focused($isFocused)
                .accessibilityLabel(accessibilityTitle)
            if !text.isEmpty {
                Button {
                    text = ""
                } label: {
                    Image(systemName: "xmark.circle.fill")
                        .font(.system(size: 12.5))
                        .foregroundStyle(DeskPalette.muted)
                }
                .buttonStyle(.plain)
                .help("清除搜索")
                .accessibilityLabel("清除搜索")
            }
        }
        .padding(.horizontal, 11)
        .frame(minHeight: 35)
        .background(DeskPalette.cardBackground, in: RoundedRectangle(cornerRadius: 8, style: .continuous))
        .overlay {
            RoundedRectangle(cornerRadius: 8, style: .continuous)
                .strokeBorder(isFocused ? DeskPalette.accent : DeskPalette.hairline, lineWidth: isFocused ? 1.8 : 1)
        }
    }
}

struct DeskButtonStyle: ButtonStyle {
    enum Kind { case primary, secondary, danger, quiet }

    var kind: Kind
    var compact: Bool

    init(_ kind: Kind, compact: Bool = false) {
        self.kind = kind
        self.compact = compact
    }

    func makeBody(configuration: Configuration) -> some View {
        StyledLabel(configuration: configuration, kind: kind, compact: compact)
    }

    private struct StyledLabel: View {
        let configuration: Configuration
        let kind: Kind
        let compact: Bool
        @Environment(\.isEnabled) private var isEnabled
        @Environment(\.isFocused) private var isFocused
        @State private var hovering = false

        var body: some View {
            let shape = RoundedRectangle(cornerRadius: compact ? 5 : 6, style: .continuous)
            configuration.label
                .font(.system(size: compact ? 12 : 12.5, weight: kind == .primary ? .semibold : .medium))
                .foregroundStyle(foreground)
                .padding(.horizontal, kind == .quiet ? 9 : (compact ? 10 : 13))
                .frame(minHeight: (kind == .quiet || compact) ? 28 : 31)
                .background(background, in: shape)
                .overlay {
                    shape.strokeBorder(isFocused ? DeskPalette.accent : border, lineWidth: isFocused ? 2 : 1)
                }
                .contentShape(shape)
                .opacity(isEnabled ? 1 : 0.46)
                .onHover { hovering = $0 }
        }

        private var foreground: Color {
            switch kind {
            case .primary: return .white
            case .secondary: return DeskPalette.ink
            case .danger: return DeskPalette.coral
            case .quiet: return hovering && isEnabled ? DeskPalette.ink : DeskPalette.accent
            }
        }

        private var background: Color {
            switch kind {
            case .primary:
                if configuration.isPressed { return DeskPalette.actionFill.opacity(0.84) }
                if hovering && isEnabled { return DeskPalette.actionFill.opacity(0.93) }
                return DeskPalette.actionFill
            case .danger:
                if isEnabled && (configuration.isPressed || hovering) { return DeskPalette.coral.opacity(0.09) }
                return DeskPalette.coral.opacity(0.075)
            case .secondary:
                if isEnabled && (configuration.isPressed || hovering) { return DeskPalette.subtleFill }
                return DeskPalette.insetBackground
            case .quiet:
                if isEnabled && (configuration.isPressed || hovering) { return DeskPalette.subtleFill }
                return .clear
            }
        }

        private var border: Color {
            switch kind {
            case .primary, .quiet: return .clear
            case .danger: return DeskPalette.coral.opacity(0.36)
            case .secondary: return DeskPalette.hairline
            }
        }
    }
}

struct DeskSectionHeading: View {
    let title: String
    var symbol: String? = nil
    var detail: String? = nil

    var body: some View {
        VStack(alignment: .leading, spacing: 5) {
            HStack(spacing: 8) {
                if let symbol {
                    Image(systemName: symbol)
                        .font(.system(size: 14, weight: .medium))
                        .foregroundStyle(DeskPalette.secondary)
                        .accessibilityHidden(true)
                }
                Text(title)
                    .font(.system(size: 17, weight: .semibold))
                    .foregroundStyle(DeskPalette.ink)
                    .accessibilityAddTraits(.isHeader)
            }
            if let detail {
                Text(detail)
                    .font(.system(size: 12.5))
                    .foregroundStyle(DeskPalette.secondary)
                    .fixedSize(horizontal: false, vertical: true)
            }
        }
    }
}

struct DeskSurfaceCard<Content: View>: View {
    var padding: CGFloat = 16
    var cornerRadius: CGFloat = 8
    var highlightColor: Color? = nil
    @ViewBuilder let content: () -> Content

    var body: some View {
        let shape = RoundedRectangle(cornerRadius: cornerRadius, style: .continuous)
        content()
            .padding(padding)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(DeskPalette.cardBackground, in: shape)
            .overlay {
                shape.strokeBorder(
                    highlightColor.map { $0.opacity(0.42) } ?? DeskPalette.hairline,
                    lineWidth: 1
                )
            }
    }
}

struct DeskCalloutBox<Actions: View>: View {
    enum Tone { case info, warning, danger, success }

    let title: String?
    let message: String
    var symbol: String? = "info.circle"
    var tone: Tone = .info
    @ViewBuilder var actions: () -> Actions

    init(
        title: String? = nil,
        message: String,
        symbol: String? = "info.circle",
        tone: Tone = .info,
        @ViewBuilder actions: @escaping () -> Actions
    ) {
        self.title = title
        self.message = message
        self.symbol = symbol
        self.tone = tone
        self.actions = actions
    }

    init(
        title: String? = nil,
        message: String,
        symbol: String? = "info.circle",
        tone: Tone = .info
    ) where Actions == EmptyView {
        self.init(title: title, message: message, symbol: symbol, tone: tone) {
            EmptyView()
        }
    }

    private var tint: Color {
        switch tone {
        case .info: return DeskPalette.secondary
        case .warning: return DeskPalette.amber
        case .danger: return DeskPalette.coral
        case .success: return DeskPalette.emerald
        }
    }

    private var backgroundFill: Color {
        switch tone {
        case .info: return DeskPalette.subtleFill.opacity(0.72)
        case .warning: return DeskPalette.amber.opacity(0.09)
        case .danger: return DeskPalette.coral.opacity(0.09)
        case .success: return DeskPalette.emerald.opacity(0.09)
        }
    }

    private var borderFill: Color {
        switch tone {
        case .info: return DeskPalette.hairline
        case .warning: return DeskPalette.amber.opacity(0.26)
        case .danger: return DeskPalette.coral.opacity(0.28)
        case .success: return DeskPalette.emerald.opacity(0.26)
        }
    }

    var body: some View {
        let shape = RoundedRectangle(cornerRadius: 9, style: .continuous)
        HStack(alignment: title == nil ? .center : .top, spacing: 10) {
            if let symbol {
                Image(systemName: symbol)
                    .font(.system(size: 13, weight: .medium))
                    .foregroundStyle(tint)
                    .padding(.top, title == nil ? 0 : 2)
                    .accessibilityHidden(true)
            }
            VStack(alignment: .leading, spacing: 3) {
                if let title, !title.isEmpty {
                    Text(title)
                        .font(.system(size: 12.5, weight: .semibold))
                        .foregroundStyle(tone == .info ? DeskPalette.ink : tint)
                }
                Text(message)
                    .font(.system(size: 12))
                    .foregroundStyle(tone == .danger ? tint : DeskPalette.secondary)
                    .textSelection(.enabled)
                    .fixedSize(horizontal: false, vertical: true)
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            actions()
        }
        .padding(.horizontal, 13)
        .padding(.vertical, 10)
        .background(backgroundFill, in: shape)
        .overlay { shape.strokeBorder(borderFill, lineWidth: 1) }
    }
}

struct DeskPillBadge: View {
    let text: String
    var symbol: String? = nil
    var tint: Color = .secondary
    var monospaced: Bool = false

    var body: some View {
        HStack(spacing: 5) {
            if let symbol {
                if symbol == "circle.fill" {
                    Circle()
                        .fill(tint)
                        .frame(width: 6.5, height: 6.5)
                        .accessibilityHidden(true)
                } else {
                    Image(systemName: symbol)
                        .font(.system(size: 9.5, weight: .semibold))
                        .accessibilityHidden(true)
                }
            }
            Text(text)
                .font(.system(size: 11, weight: .semibold, design: monospaced ? .monospaced : .default))
                .monospacedDigit()
                .lineLimit(1)
        }
        .foregroundStyle(tint)
        .padding(.horizontal, 9)
        .padding(.vertical, 4)
        .background(tint.opacity(0.12), in: Capsule())
    }
}

struct DeskInfoPopoverButton: View {
    let title: String
    let lines: [String]
    var label: String? = nil
    @State private var isPresented = false

    var body: some View {
        Button {
            isPresented.toggle()
        } label: {
            if let label {
                HStack(spacing: 4) {
                    Text(label)
                    Image(systemName: "info.circle")
                }
                .font(.caption.weight(.medium))
                .foregroundStyle(DeskPalette.accent)
                .padding(.horizontal, 5)
                .frame(minHeight: 26)
                .contentShape(Rectangle())
            } else {
                Image(systemName: "info.circle")
                    .font(.system(size: 12.5))
                    .foregroundStyle(DeskPalette.secondary)
                    .frame(width: 28, height: 26)
                    .contentShape(Rectangle())
            }
        }
        .buttonStyle(.plain)
        .help(title)
        .accessibilityLabel(label ?? title)
        .popover(isPresented: $isPresented, arrowEdge: .bottom) {
            VStack(alignment: .leading, spacing: 8) {
                Text(title)
                    .font(.subheadline.weight(.semibold))
                    .foregroundStyle(DeskPalette.ink)
                ForEach(Array(lines.enumerated()), id: \.offset) { _, line in
                    Text(line)
                        .font(.caption)
                        .foregroundStyle(DeskPalette.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                        .textSelection(.enabled)
                }
            }
            .padding(15)
            .frame(width: 340, alignment: .leading)
            .background(DeskPalette.cardBackground)
        }
    }
}

struct DeskSegmentedTabs<Tab: Hashable>: View {
    let tabs: [(id: Tab, title: String)]
    @Binding var selection: Tab

    var body: some View {
        HStack(spacing: 3) {
            ForEach(tabs, id: \.id) { item in
                let isSelected = selection == item.id
                Button {
                    selection = item.id
                } label: {
                    Text(item.title)
                        .font(.system(size: 12.5, weight: isSelected ? .semibold : .medium))
                        .foregroundStyle(isSelected ? DeskPalette.accent : DeskPalette.secondary)
                        .padding(.horizontal, 12)
                        .padding(.vertical, 6)
                        .frame(maxWidth: .infinity)
                        .background(
                            isSelected ? DeskPalette.cardBackground : Color.clear,
                            in: RoundedRectangle(cornerRadius: 7, style: .continuous)
                        )
                        .overlay {
                            if isSelected {
                                RoundedRectangle(cornerRadius: 7, style: .continuous)
                                    .strokeBorder(DeskPalette.hairline, lineWidth: 0.8)
                            }
                        }
                        .contentShape(RoundedRectangle(cornerRadius: 7, style: .continuous))
                }
                .buttonStyle(.plain)
                .accessibilityAddTraits(isSelected ? .isSelected : [])
            }
        }
        .padding(3)
        .background(DeskPalette.subtleFill, in: RoundedRectangle(cornerRadius: 9, style: .continuous))
    }
}

struct DeskSettingsGroup<Content: View>: View {
    let title: String
    var trailing: String? = nil
    @ViewBuilder let content: () -> Content

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            if !title.isEmpty || trailing != nil {
                HStack(alignment: .firstTextBaseline) {
                    if !title.isEmpty {
                        Text(title)
                            .font(.system(size: 12.5, weight: .medium))
                            .foregroundStyle(DeskPalette.secondary)
                            .accessibilityAddTraits(.isHeader)
                    }
                    Spacer(minLength: 0)
                    if let trailing {
                        Text(trailing)
                            .font(.caption)
                            .foregroundStyle(DeskPalette.muted)
                    }
                }
            }
            DeskSurfaceCard(padding: 0, cornerRadius: 7) {
                VStack(alignment: .leading, spacing: 0, content: content)
                    .padding(.horizontal, 12)
            }
        }
    }
}

struct DeskSettingsRow<Value: View>: View {
    let title: String
    var detail: String? = nil
    @ViewBuilder let value: () -> Value

    var body: some View {
        HStack(spacing: 14) {
            VStack(alignment: .leading, spacing: 3) {
                Text(title)
                    .font(.system(size: 13.5))
                    .foregroundStyle(DeskPalette.ink)
                if let detail, !detail.isEmpty {
                    Text(detail)
                        .font(.system(size: 11.5))
                        .foregroundStyle(DeskPalette.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                }
            }
            Spacer(minLength: 8)
            value()
        }
        .padding(.vertical, 7)
        .frame(minHeight: 38)
    }
}

struct DeskKeycapTokens: View {
    let tokens: [String]

    var body: some View {
        HStack(spacing: 4) {
            ForEach(Array(tokens.enumerated()), id: \.offset) { _, token in
                Text(token)
                    .font(.system(size: 11.5, weight: .medium, design: .rounded))
                    .foregroundStyle(DeskPalette.accent)
                    .padding(.horizontal, 7)
                    .frame(minWidth: 24, minHeight: 22)
                    .background(DeskPalette.keycapBackground, in: RoundedRectangle(cornerRadius: 5, style: .continuous))
            }
        }
    }
}

struct DeskTopBarIconButton: View {
    let title: String
    let symbol: String
    var badgeCount: Int = 0
    var active: Bool = false
    let action: () -> Void
    @State private var hovered = false

    var body: some View {
        Button(action: action) {
            Image(systemName: symbol)
                .font(.system(size: 14, weight: .regular))
                .foregroundStyle(active ? DeskPalette.accent : DeskPalette.secondary)
                .frame(width: 30, height: 28)
                .background(
                    hovered ? DeskPalette.subtleFill.opacity(0.85) : Color.clear,
                    in: RoundedRectangle(cornerRadius: 6, style: .continuous)
                )
                .contentShape(Rectangle())
                .overlay(alignment: .topTrailing) {
                    if badgeCount > 0 {
                        Text(badgeCount > 9 ? "9+" : String(badgeCount))
                            .font(.system(size: 8.5, weight: .semibold))
                            .foregroundStyle(.white)
                            .padding(.horizontal, 3.5)
                            .frame(minWidth: 13, minHeight: 13)
                            .background(DeskPalette.actionFill, in: Capsule())
                            .offset(x: 2, y: -1)
                            .allowsHitTesting(false)
                    }
                }
        }
        .buttonStyle(.plain)
        .onHover { hovered = $0 }
        .help(title)
        .accessibilityLabel(title)
    }
}

struct DeskControlledBanner: View {
    let badge: String
    let summary: String
    let detail: String?
    let actionTitle: String
    let action: () -> Void
    @State private var expanded = false

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            HStack(spacing: 10) {
                HStack(spacing: 6) {
                    Image(systemName: "desktopcomputer")
                        .font(.system(size: 12.5, weight: .semibold))
                    Text(badge)
                        .font(.system(size: 12.5, weight: .semibold))
                }
                .foregroundStyle(DeskPalette.accent)
                Text("·")
                    .foregroundStyle(DeskPalette.accent.opacity(0.55))
                Text(summary)
                    .font(.system(size: 12.5, weight: .medium))
                    .foregroundStyle(DeskPalette.ink)
                    .lineLimit(1)
                Spacer(minLength: 8)
                Button(actionTitle, action: action)
                    .font(.system(size: 12, weight: .medium))
                    .foregroundStyle(DeskPalette.ink)
                    .padding(.horizontal, 12)
                    .frame(height: 26)
                    .background(DeskPalette.cardBackground, in: RoundedRectangle(cornerRadius: 6, style: .continuous))
                    .overlay {
                        RoundedRectangle(cornerRadius: 6, style: .continuous)
                            .strokeBorder(DeskPalette.hairline, lineWidth: 0.9)
                    }
                    .buttonStyle(.plain)
                if detail != nil {
                    Button {
                        withAnimation(.snappy(duration: 0.16)) { expanded.toggle() }
                    } label: {
                        Image(systemName: expanded ? "chevron.up" : "chevron.down")
                            .font(.system(size: 11, weight: .semibold))
                            .foregroundStyle(DeskPalette.secondary)
                            .frame(width: 24, height: 24)
                            .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                    .help(expanded ? "收起详情" : "展开详情")
                    .accessibilityLabel(expanded ? "收起详情" : "展开详情")
                }
            }
            .padding(.horizontal, 18)
            .padding(.vertical, 9)

            if expanded, let detail {
                Divider().overlay(DeskPalette.accent.opacity(0.14))
                Text(detail)
                    .font(.system(size: 12))
                    .foregroundStyle(DeskPalette.secondary)
                    .padding(.horizontal, 18)
                    .padding(.vertical, 8)
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(DeskPalette.selection)
        .overlay(alignment: .bottom) {
            Rectangle().fill(DeskPalette.accent.opacity(0.16)).frame(height: 1)
        }
    }
}
