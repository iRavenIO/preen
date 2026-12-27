import SwiftUI
import PreenKit

// The parts of the Settings window: a group of settings as one card, one setting as one row, and its control.

/// A group of settings: its name, one quiet line where the whole group needs it, and one card with a hairline between
/// two rows. Each row draws the hairline above itself; that of the first row is cut off, so a row can come and go.
struct SettingsSection<Rows: View>: View {
    let title: String
    var note: String?
    @ViewBuilder var rows: Rows

    init(_ title: String, note: String? = nil, @ViewBuilder rows: () -> Rows) {
        self.title = title; self.note = note; self.rows = rows()
    }

    var body: some View {
        VStack(alignment: .leading, spacing: Gap.s) {
            VStack(alignment: .leading, spacing: Gap.xxs) {
                Text(title).font(Typo.rowTitle).foregroundStyle(Palette.text)
                    .accessibilityAddTraits(.isHeader)
                if let note {
                    Text(note).font(Typo.caption).foregroundStyle(Palette.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                }
            }
            VStack(alignment: .leading, spacing: 0) { rows }
                .padding(.top, -1)
                .clipped()
                .frame(maxWidth: .infinity, alignment: .leading)
                .tile()
        }
    }
}

/// One setting: its name, its sentence below it, and its control at the right.
struct SettingsRow<Control: View>: View {
    let title: String
    var detail: String?
    /// A second quiet line, as when a scan last ran.
    var status: String?
    @ViewBuilder var control: Control

    init(_ title: String, detail: String? = nil, status: String? = nil, @ViewBuilder control: () -> Control) {
        self.title = title; self.detail = detail; self.status = status; self.control = control()
    }

    var body: some View {
        HStack(spacing: Gap.m) {
            VStack(alignment: .leading, spacing: Gap.xxs) {
                Text(title).font(Typo.body).foregroundStyle(Palette.text)
                    .fixedSize(horizontal: false, vertical: true)
                if let detail { quiet(detail) }
                if let status { quiet(status) }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            // The words wrap before a button is cut.
            control.layoutPriority(1)
        }
        .settingsRowRoom()
    }

    private func quiet(_ text: String) -> some View {
        Text(text).font(Typo.caption).foregroundStyle(Palette.secondary)
            .fixedSize(horizontal: false, vertical: true)
    }
}

extension View {
    /// The room of a row in a card of settings, with the hairline above it.
    func settingsRowRoom() -> some View {
        padding(.horizontal, Gap.m).padding(.vertical, Gap.s)
            .frame(maxWidth: .infinity, minHeight: Metrics.rowTwo, alignment: .leading)
            .overlay(alignment: .top) {
                Rectangle().fill(Palette.hairline).frame(height: 1).padding(.horizontal, Gap.m)
            }
    }
}

/// The switch of a setting. Its name is the name of the setting, for the screen reader.
struct SettingsSwitch: View {
    let title: String
    @Binding var isOn: Bool
    @Environment(\.isEnabled) private var enabled

    init(_ title: String, isOn: Binding<Bool>) { self.title = title; self._isOn = isOn }

    var body: some View {
        Button { isOn.toggle() } label: { ToggleCapsule(on: isOn) }
            .buttonStyle(PressableStyle(ringed: true))
            .opacity(enabled ? 1 : PartSize.off)
            .accessibilityLabel(title)
            .accessibilityValue(isOn ? "On" : "Off")
            .accessibilityAddTraits(.isToggle)
            .recordFrame("setting:\(title)")
    }
}

/// One of a few values, chosen from a menu. A picture draws the button alone.
struct SettingsChoice<Value: Hashable>: View {
    let title: String
    let choices: [Value]
    @Binding var chosen: Value
    let name: (Value) -> String
    @Environment(\.staticRender) private var staticRender
    @Environment(\.isEnabled) private var enabled

    init(_ title: String, choices: [Value], chosen: Binding<Value>, name: @escaping (Value) -> String) {
        self.title = title; self.choices = choices; self._chosen = chosen; self.name = name
    }

    var body: some View {
        Group {
            if staticRender {
                face
            } else {
                Menu {
                    Picker(title, selection: $chosen) {
                        ForEach(choices, id: \.self) { Text(name($0)).tag($0) }
                    }
                    .pickerStyle(.inline).labelsHidden()
                } label: { face }
                .menuStyle(.button).buttonStyle(PressableStyle(ringed: true)).menuIndicator(.hidden)
            }
        }
        .fixedSize()
        .opacity(enabled ? 1 : PartSize.off)
        // The menu keeps its own press. Its name is on the element around it, as macOS drops a name on the menu itself.
        .accessibilityElement(children: .contain)
        .accessibilityLabel(title)
        .accessibilityValue(name(chosen))
        .recordFrame("setting:\(title)")
    }

    private var face: some View {
        HStack(spacing: Gap.s) {
            Text(name(chosen)).foregroundStyle(Palette.text)
            Image(systemName: "chevron.up.chevron.down").font(Typo.icon(.s)).foregroundStyle(Palette.secondary)
                .accessibilityHidden(true)
        }
        .font(Typo.buttonSmall).lineLimit(1)
        .padding(.horizontal, PartSize.buttonPadding)
        .frame(height: Metrics.control)
        .background(Capsule().fill(Palette.chip))
        .overlay(Capsule().strokeBorder(Palette.hairline, lineWidth: 1))
        .contentShape(Capsule())
    }
}
