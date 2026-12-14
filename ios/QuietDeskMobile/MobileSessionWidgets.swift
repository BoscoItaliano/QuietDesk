#if os(iOS)
import QuietDeskCore
import SwiftUI

struct SessionCard<Content: View>: View {
    @ViewBuilder var content: Content

    var body: some View {
        VStack(spacing: 0) { content }
            .frame(maxWidth: .infinity)
            .background(MobilePalette.Session.card, in: RoundedRectangle(cornerRadius: 12))
    }
}

struct SessionRow: View {
    @ScaledMetric(relativeTo: .body) private var labelSize: CGFloat = 15
    @ScaledMetric(relativeTo: .footnote) private var valueSize: CGFloat = 12
    @Environment(\.dynamicTypeSize) private var dynamicTypeSize
    let title: String
    var symbol: String? = nil
    var value: String? = nil
    var chevron = false
    var action: (() -> Void)? = nil

    var body: some View {
        Group {
            if let action {
                Button(action: action) { content }
                    .buttonStyle(.plain)
            } else {
                content
            }
        }
    }

    private var content: some View {
        HStack(spacing: 16) {
            if let symbol {
                Image(systemName: symbol).font(.system(size: 19))
                    .frame(width: 20).accessibilityHidden(true)
            }
            let layout = dynamicTypeSize.isAccessibilitySize
                ? AnyLayout(VStackLayout(alignment: .leading, spacing: 4))
                : AnyLayout(HStackLayout(spacing: 12))
            layout {
                Text(QuietDeskText.text(title)).font(.system(size: labelSize))
                    .frame(maxWidth: .infinity, alignment: .leading)
                if let value {
                    Text(QuietDeskText.text(value)).font(.system(size: valueSize))
                        .foregroundStyle(MobilePalette.Session.secondary)
                }
            }
            .fixedSize(horizontal: false, vertical: true)
            .accessibilityElement(children: .combine)
            if chevron {
                Image(systemName: "chevron.right")
                    .foregroundStyle(MobilePalette.Session.chevron)
                    .accessibilityHidden(true)
            }
        }
        .padding(.horizontal, 14)
        .frame(minHeight: 44)
        .contentShape(Rectangle())
    }
}

struct SessionDivider: View {
    @Environment(\.displayScale) private var scale

    var body: some View {
        MobilePalette.Session.divider.frame(height: 1 / scale).padding(.horizontal, 18)
    }
}

struct SessionTile: View {
    @ScaledMetric(relativeTo: .footnote) private var labelSize: CGFloat = 12
    let title: String
    let symbol: String
    var selected = false
    let action: () -> Void

    var body: some View {
        Button(action: action) {
            VStack(spacing: 6) {
                Image(systemName: symbol).font(.system(size: 21)).accessibilityHidden(true)
                Text(QuietDeskText.text(title)).font(.system(size: labelSize))
                    .multilineTextAlignment(.center)
                    .fixedSize(horizontal: false, vertical: true)
            }
            .padding(8)
            .frame(width: max(72, labelSize * 5))
            .frame(minHeight: 70)
            .background(selected ? MobilePalette.Session.accent : MobilePalette.Session.card,
                        in: RoundedRectangle(cornerRadius: 12))
        }
        .buttonStyle(.plain)
        .accessibilityIdentifier(title)
        .accessibilityAddTraits(selected ? .isSelected : [])
    }
}

struct SessionSegments: View {
    @Namespace private var indicator
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @ScaledMetric(relativeTo: .body) private var labelSize: CGFloat = 15
    @ScaledMetric(relativeTo: .footnote) private var detailSize: CGFloat = 11
    @Environment(\.dynamicTypeSize) private var dynamicTypeSize
    let labels: [String]
    let selected: Int
    var height: CGFloat = 46
    let choose: (Int) -> Void

    var body: some View {
        let layout = dynamicTypeSize.isAccessibilitySize
            ? AnyLayout(VStackLayout(spacing: 3)) : AnyLayout(HStackLayout(spacing: 0))
        layout {
            ForEach(labels.indices, id: \.self) { index in
                Button { choose(index) } label: {
                    VStack(spacing: 3) {
                        let parts = QuietDeskText.text(labels[index]).split(separator: "\n", maxSplits: 1)
                        Text(parts.first.map(String.init) ?? "")
                            .font(.system(size: labelSize)).fixedSize(horizontal: false, vertical: true)
                        if parts.count > 1 {
                            Text(String(parts[1])).font(.system(size: detailSize))
                        }
                        Color.clear.frame(width: 12, height: 3).accessibilityHidden(true)
                    }
                    .multilineTextAlignment(.center)
                    .padding(.vertical, 4)
                    .frame(maxWidth: .infinity, minHeight: height)
                    .foregroundStyle(index == selected ? MobilePalette.Session.label : MobilePalette.Session.segmentIdle)
                    .background {
                        if index == selected {
                            RoundedRectangle(cornerRadius: 8).fill(MobilePalette.Session.accent)
                                .overlay(alignment: .bottom) {
                                    Capsule().fill(.white).frame(width: 12, height: 3)
                                        .padding(.bottom, 5)
                                }
                                .matchedGeometryEffect(id: "selection", in: indicator)
                                .accessibilityHidden(true)
                        }
                    }
                    .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .accessibilityIdentifier(labels[index])
                .accessibilityAddTraits(index == selected ? .isSelected : [])
            }
        }
        .padding(3)
        .background(MobilePalette.Session.segmentTrack, in: RoundedRectangle(cornerRadius: 8))
        .animation(reduceMotion ? nil : .easeInOut(duration: 0.24), value: selected)
    }
}

struct SessionSwitchRow: View {
    @ScaledMetric(relativeTo: .body) private var labelSize: CGFloat = 15
    @ScaledMetric(relativeTo: .footnote) private var subtitleSize: CGFloat = 12
    let title: String
    var subtitle: String? = nil
    @Binding var value: Bool
    var disabled = false

    var body: some View {
        Toggle(isOn: $value) {
            VStack(alignment: .leading, spacing: 2) {
                Text(QuietDeskText.text(title)).font(.system(size: labelSize))
                    .foregroundStyle(disabled ? MobilePalette.Session.secondary : MobilePalette.Session.label)
                    .fixedSize(horizontal: false, vertical: true)
                if let subtitle {
                    Text(QuietDeskText.text(subtitle)).font(.system(size: subtitleSize))
                        .foregroundStyle(MobilePalette.Session.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                }
            }
        }
        .toggleStyle(.switch)
        .tint(MobilePalette.Session.accent)
        .disabled(disabled)
        .opacity(disabled ? 0.65 : 1)
        .accessibilityIdentifier(title)
        .padding(.horizontal, 14)
        .padding(.vertical, subtitle == nil ? 0 : 8)
        .frame(minHeight: 44)
    }
}

struct SessionRadioRow: View {
    @ScaledMetric(relativeTo: .body) private var labelSize: CGFloat = 15
    let title: String
    let selected: Bool
    let action: () -> Void

    var body: some View {
        Button(action: action) {
            HStack(spacing: 14) {
                ZStack {
                    Circle().stroke(selected ? MobilePalette.Session.accent : MobilePalette.Session.chevron, lineWidth: 2)
                    if selected { Circle().fill(MobilePalette.Session.accent).padding(5) }
                }
                .frame(width: 22, height: 22).accessibilityHidden(true)
                Text(QuietDeskText.text(title)).font(.system(size: labelSize)).frame(maxWidth: .infinity, alignment: .leading)
            }
            .padding(.horizontal, 14)
            .frame(minHeight: 44)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityIdentifier(title)
        .accessibilityAddTraits(selected ? .isSelected : [])
    }
}

struct SessionBitrateSlider: View {
    let values: [Int]
    let current: Int
    @Binding var index: Double
    @Binding var editing: Bool
    let choose: (Int) -> Void
    @GestureState private var interacting = false

    var body: some View {
        GeometryReader { geometry in
            let width = max(1, geometry.size.width - 20)
            let x = width * CGFloat(index / Double(values.count - 1))
            ZStack(alignment: .leading) {
                Capsule().fill(MobilePalette.Session.switchOff).frame(height: 4)
                Capsule().fill(MobilePalette.Session.accent).frame(width: x + 10, height: 4)
                Circle().fill(MobilePalette.Session.accent).frame(width: 20, height: 20).offset(x: x)
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity)
            .contentShape(Rectangle())
            .gesture(DragGesture(minimumDistance: 0)
                .updating($interacting) { _, value, _ in value = true }
                .onChanged { gesture in
                    editing = true
                    let fraction = min(1, max(0, (gesture.location.x - 10) / width))
                    index = (Double(fraction) * Double(values.count - 1)).rounded()
                }
                .onEnded { _ in
                    editing = false
                    choose(values[Int(index)])
                })
        }
        .frame(height: 44)
        .onChange(of: interacting) { _, active in if !active { editing = false } }
        .accessibilityLabel(QuietDeskText.text("自定义码率"))
        .accessibilityValue("\(editing ? values[Int(index)] : current) Mbps")
        .accessibilityIdentifier("自定义码率")
        .accessibilityAdjustableAction { direction in
            switch direction {
            case .increment: index = min(Double(values.count - 1), index + 1)
            case .decrement: index = max(0, index - 1)
            @unknown default: return
            }
            choose(values[Int(index)])
        }
    }
}

struct SessionNotices {
    enum Kind: Int { case cellular, privacy, message }
    struct Notice: Identifiable {
        let id = UUID()
        let kind: Kind
        let text: String
        let color: Color
        let seconds: Double
    }
    private(set) var pending: [Notice] = []
    var current: Notice? { pending.first }

    mutating func add(_ kind: Kind, text: String, color: Color = MobilePalette.Session.label, seconds: Double) {
        guard !pending.contains(where: { $0.kind == kind && $0.text == text }) else { return }
        let insertion = pending.firstIndex { $0.kind.rawValue < kind.rawValue } ?? pending.count
        pending.insert(Notice(kind: kind, text: text, color: color, seconds: seconds), at: insertion)
        if pending.count > 8 { pending.removeLast() }
    }
    mutating func remove(_ kind: Kind) { pending.removeAll { $0.kind == kind } }
    mutating func finish(_ id: UUID) { if current?.id == id { pending.removeFirst() } }
}

struct SessionMessage: View {
    @ScaledMetric(relativeTo: .body) private var labelSize: CGFloat = 15
    let text: String
    let color: Color

    var body: some View {
        Text(text).font(.system(size: labelSize)).foregroundStyle(color)
            .multilineTextAlignment(.center)
            .padding(.horizontal, 14).padding(.vertical, 10)
            .background(MobilePalette.Session.message, in: RoundedRectangle(cornerRadius: 10))
            .padding(.horizontal, 24)
            .accessibilityIdentifier("sessionMessage")
    }
}
#endif
