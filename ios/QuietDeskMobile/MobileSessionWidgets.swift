#if os(iOS)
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
    @ScaledMetric(relativeTo: .body) private var labelSize: CGFloat = 17
    @ScaledMetric(relativeTo: .footnote) private var valueSize: CGFloat = 14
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
                Image(systemName: symbol).font(.system(size: 24))
                    .frame(width: 24).accessibilityHidden(true)
            }
            Text(title).font(.system(size: labelSize)).frame(maxWidth: .infinity, alignment: .leading)
            if let value {
                Text(value).font(.system(size: valueSize)).foregroundStyle(MobilePalette.Session.secondary)
            }
            if chevron {
                Image(systemName: "chevron.right")
                    .foregroundStyle(MobilePalette.Session.chevron)
                    .accessibilityHidden(true)
            }
        }
        .padding(.horizontal, 20)
        .frame(minHeight: 56)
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
    @ScaledMetric(relativeTo: .footnote) private var labelSize: CGFloat = 14
    let title: String
    let symbol: String
    var selected = false
    let action: () -> Void

    var body: some View {
        Button(action: action) {
            VStack(spacing: 6) {
                Image(systemName: symbol).font(.system(size: 27))
                Text(title).font(.system(size: labelSize))
            }
            .frame(width: 88, height: 88)
            .background(selected ? MobilePalette.Session.accent : MobilePalette.Session.card,
                        in: RoundedRectangle(cornerRadius: 12))
        }
        .buttonStyle(.plain)
        .accessibilityIdentifier(title)
        .accessibilityAddTraits(selected ? .isSelected : [])
    }
}

struct SessionSegments: View {
    @ScaledMetric(relativeTo: .body) private var labelSize: CGFloat = 17
    @ScaledMetric(relativeTo: .footnote) private var detailSize: CGFloat = 13
    let labels: [String]
    let selected: Int
    var height: CGFloat = 46
    let choose: (Int) -> Void

    var body: some View {
        HStack(spacing: 0) {
            ForEach(labels.indices, id: \.self) { index in
                Button { choose(index) } label: {
                    VStack(spacing: 3) {
                        let parts = labels[index].split(separator: "\n", maxSplits: 1)
                        Text(parts.first.map(String.init) ?? "")
                            .font(.system(size: labelSize)).lineLimit(1).minimumScaleFactor(0.7)
                        if parts.count > 1 {
                            Text(String(parts[1])).font(.system(size: detailSize))
                        }
                        if index == selected {
                            Capsule().fill(.white).frame(width: 12, height: 3)
                        }
                    }
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
                    .foregroundStyle(index == selected ? MobilePalette.Session.label : MobilePalette.Session.segmentIdle)
                    .background(index == selected ? MobilePalette.Session.accent : .clear,
                                in: RoundedRectangle(cornerRadius: 8))
                    .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .accessibilityIdentifier(labels[index])
                .accessibilityAddTraits(index == selected ? .isSelected : [])
            }
        }
        .padding(3)
        .frame(height: height)
        .background(MobilePalette.Session.segmentTrack, in: RoundedRectangle(cornerRadius: 8))
    }
}

struct SessionSwitchRow: View {
    @ScaledMetric(relativeTo: .body) private var labelSize: CGFloat = 17
    let title: String
    @Binding var value: Bool

    var body: some View {
        HStack {
            Text(title).font(.system(size: labelSize))
            Spacer()
            Button { value.toggle() } label: {
                Capsule().fill(value ? MobilePalette.Session.accent : MobilePalette.Session.switchOff)
                    .frame(width: 40, height: 24)
                    .overlay(alignment: value ? .trailing : .leading) {
                        Circle().fill(.white).frame(width: 18, height: 18).padding(3)
                    }
                    .frame(width: 44, height: 44)
                    .contentShape(Rectangle())
            }
                .buttonStyle(.plain)
                .accessibilityLabel(title)
                .accessibilityValue(value ? "开启" : "关闭")
                .accessibilityIdentifier(title)
                .accessibilityAddTraits(value ? .isSelected : [])
        }
        .padding(.horizontal, 20)
        .frame(minHeight: 56)
    }
}

struct SessionRadioRow: View {
    @ScaledMetric(relativeTo: .body) private var labelSize: CGFloat = 17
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
                .frame(width: 22, height: 22)
                Text(title).font(.system(size: labelSize)).frame(maxWidth: .infinity, alignment: .leading)
            }
            .padding(.horizontal, 20)
            .frame(minHeight: 56)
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
        .accessibilityLabel("自定义码率")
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
