import SwiftUI
import PreenKit

/// The part "Network filter" of the Firewall screen. It holds no decisions: the model says what shows and acts.
struct FilterRowView: View {
    let filter: FilterModel
    /// Some rule that is on names an app: only then does a fault of the filter cost the person something.
    let hasAppRules: Bool
    /// Holds strict mode's choice; its part shows only when the helper has it.
    var firewall: FirewallModel? = nil
    @Environment(\.staticRender) private var staticRender

    static func warning(_ state: FilterState, hasAppRules: Bool) -> Bool {
        hasAppRules && (state == .fault || state == .noRules || state == .older)
    }

    var body: some View {
        let state = filter.state
        let warning = Self.warning(state, hasAppRules: hasAppRules)
        Group {
            // A copy without the filter has nothing to offer: one quiet line.
            if state == .notBundled {
                Text(filter.line).font(Typo.caption).foregroundStyle(Palette.secondary)
                    .fixedSize(horizontal: false, vertical: true)
            } else {
                let strict = firewall?.current?.strict != nil
                ListCard(strict ? ["filter", "strict"] : ["filter"], id: \.self) { part in
                    if part == "filter" {
                        row(state, warning)
                    } else if let firewall, let s = firewall.current, let strict = s.strict {
                        strictRow(firewall, strict: strict, filterOn: state == .on, firewallOn: s.enabled)
                    }
                }
            }
        }
        .testMark("filter-line", filter.line)
        // A still picture reads nothing.
        .task { if !staticRender { await filter.watch() } }
    }

    private func strictRow(_ firewall: FirewallModel, strict: Bool, filterOn: Bool, firewallOn: Bool) -> some View {
        let lines = StrictText.lines(strict: strict, filterOn: filterOn, firewallOn: firewallOn)
        let enabled = (filterOn || strict) && !firewall.busy
        return HStack(alignment: .center, spacing: Gap.m) {
            VStack(alignment: .leading, spacing: Gap.xxs) {
                Text(StrictText.title).font(Typo.rowTitle).foregroundStyle(Palette.text)
                ForEach(lines, id: \.self) { line in
                    Text(line).font(Typo.caption).foregroundStyle(Palette.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            FirewallSwitch(on: strict, enabled: enabled, label: StrictText.title) { on in
                Task { await firewall.setStrict(on) }
            }
            .recordFrame("strict-switch")
        }
        .padding(.horizontal, Gap.m).padding(.vertical, Gap.s)
        .frame(maxWidth: .infinity, alignment: .leading)
        .rowCard(interactive: false)
        .testMark("strict-switch-on", strict ? "on" : "off")
        .testMark("strict-switch-enabled", enabled ? "yes" : "no")
        .testMark("strict-lines", lines.joined(separator: "|"))
    }

    private func row(_ state: FilterState, _ warning: Bool) -> some View {
        HStack(alignment: .center, spacing: Gap.m) {
            VStack(alignment: .leading, spacing: Gap.xxs) {
                Text(FilterText.title).font(Typo.rowTitle).foregroundStyle(Palette.text)
                Text(filter.line).font(Typo.caption).foregroundStyle(warning ? Palette.warn : Palette.secondary)
                    .fixedSize(horizontal: false, vertical: true)
                if let message = filter.message, message != filter.line {
                    Text(message).font(Typo.caption).foregroundStyle(Palette.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                        .testMark("filter-message", message)
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            if state.opensSettings {
                Button { PrivacySettings.open("filter-extension") } label: { Text(FilterText.openSettings) }
                    .buttonStyle(ChipButtonStyle()).fixedSize()
                    .recordFrame("filter-settings")
            } else if state == .older {
                Button { Task { await filter.turnOn() } } label: { Text(FilterText.update) }
                    .buttonStyle(ChipButtonStyle()).fixedSize()
                    .disabled(filter.busy)
                    .recordFrame("filter-update")
            }
            FirewallSwitch(on: filter.switchOn, enabled: filter.switchEnabled, label: FilterText.title) { on in
                Task { if on { await filter.turnOn() } else { await filter.turnOff() } }
            }
            .recordFrame("filter-switch")
        }
        .padding(.horizontal, Gap.m).padding(.vertical, Gap.s)
        .frame(maxWidth: .infinity, alignment: .leading)
        .rowCard(interactive: false)
        .testMark("filter-switch-on", filter.switchOn ? "on" : "off")
    }
}
