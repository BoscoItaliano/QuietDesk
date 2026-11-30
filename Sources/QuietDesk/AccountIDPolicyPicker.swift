import QuietDeskCore
import SwiftUI

struct AccountIDPolicyPicker<Option: Hashable & RawRepresentable>: View where Option.RawValue == String {
    let title: String
    let selected: Option
    let state: AccountIDConnectState
    let field: AccountIDRestriction.Field
    let values: [Option]
    let label: (Option) -> String
    let select: (Option) -> Void
    @State private var open = false

    var body: some View {
        DeskSettingsRow(title: title) {
            Button {
                open = true
            } label: {
                HStack(spacing: 8) {
                    Text(label(selected))
                    Image(systemName: "chevron.up.chevron.down").font(.system(size: 10))
                }
            }
            .buttonStyle(DeskButtonStyle(.secondary))
            .accessibilityLabel("\(title) · \(label(selected))")
            .popover(isPresented: $open, arrowEdge: .bottom) {
                AccountIDPolicyChoices(title: title, selected: selected, state: state, field: field, values: values,
                                       label: label) { option in
                    open = false
                    select(option)
                }
            }
        }
    }
}

struct AccountIDPolicyChoices<Option: Hashable & RawRepresentable>: View where Option.RawValue == String {
    let title: String
    let selected: Option
    let state: AccountIDConnectState
    let field: AccountIDRestriction.Field
    let values: [Option]
    let label: (Option) -> String
    let select: (Option) -> Void

    func restriction(for option: Option) -> AccountIDRestriction? {
        state.restriction(field, option.rawValue)
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            Text(title).font(.headline).accessibilityAddTraits(.isHeader)
            ForEach(values, id: \.self) { option in
                let restriction = restriction(for: option)
                VStack(alignment: .leading, spacing: 3) {
                    Button {
                        select(option)
                    } label: {
                        HStack {
                            Text(label(option))
                            Spacer()
                            if selected == option { Image(systemName: "checkmark") }
                        }
                    }
                    .buttonStyle(DeskButtonStyle(.secondary))
                    .disabled(restriction != nil)
                    if let restriction {
                        Text(restriction.reason)
                            .font(.caption)
                            .foregroundStyle(DeskPalette.secondary)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                }
            }
        }
        .padding(14)
        .frame(width: 286, alignment: .leading)
    }
}

extension AccountIDConnectState.Verify {
    var title: String {
        switch self {
        case .temp: "仅临时验证码"
        case .fixed: "仅固定密码"
        case .both: "两者皆可"
        }
    }
}

extension AccountIDConnectState.CodeStyle {
    var title: String {
        switch self {
        case .digits6: "6 位数字"
        case .alnum6: "6 位字母数字"
        case .alnum8: "8 位字母数字"
        }
    }
}

extension AccountIDConnectState.Rotate {
    var title: String {
        switch self {
        case .manual: "手动"
        case .afterSession: "每次远控结束后"
        case .hourly: "每小时"
        case .twelveHours: "每 12 小时"
        case .daily: "每日"
        }
    }
}
