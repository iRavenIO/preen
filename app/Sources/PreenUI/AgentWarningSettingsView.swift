import SwiftUI
import PreenKit

/// The part "Agents" of the Settings window: whether and how Preen tells of a dangerous action, and what the
/// person does not want to be asked about.
struct AgentWarningSettingsView: View {
    @Bindable var warnings: AgentWarningModel

    var body: some View {
        SettingsSection(AgentWarningText.section) {
            SettingsRow(AgentWarningText.ask) { SettingsSwitch(AgentWarningText.ask, isOn: $warnings.settings.ask) }
            SettingsRow(AgentWarningText.showAs) {
                SegmentedGroup {
                    choice(AgentWarningText.asMessage, .message)
                    choice(AgentWarningText.asNotification, .notification)
                }
                .fixedSize()
                .accessibilityElement(children: .contain)
                .accessibilityLabel(AgentWarningText.showAs)
            }
            .disabled(!warnings.settings.ask)
            SettingsRow(AgentWarningText.pauseAtOnce, detail: AgentWarningText.pauseAtOnceDetail) {
                SettingsSwitch(AgentWarningText.pauseAtOnce, isOn: $warnings.settings.pauseAtOnce)
            }
            if !warnings.settings.muted.isEmpty { muted }
        }
        .testMark("settings:agents-muted", warnings.settings.muted.map(\.name).joined(separator: ","))
    }

    private func choice(_ title: String, _ value: AgentWarningShow) -> some View {
        ChipChoice(title: title, chosen: warnings.settings.showAs == value) { warnings.settings.showAs = value }
    }

    @ViewBuilder private var muted: some View {
        SettingsRow(AgentWarningText.notAsked) {
            Button(AgentWarningText.askAgainAll) { warnings.askAgainForAll() }
                .buttonStyle(ChipButtonStyle())
                .recordFrame("settings:ask-again-all")
        }
        ForEach(warnings.settings.muted) { mute in
            HStack(spacing: Gap.m) {
                VStack(alignment: .leading, spacing: Gap.xxs) {
                    Text(verbatim: mute.name).font(Typo.body).foregroundStyle(Palette.text)
                        .lineLimit(1).truncationMode(.middle).help(Text(verbatim: mute.name))
                    Text(verbatim: AgentWarningText.listed(rule: mute.rule))
                        .font(Typo.caption).foregroundStyle(Palette.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                Button(AgentWarningText.askAgain) { warnings.askAgain(mute) }
                    .buttonStyle(ChipButtonStyle())
                    .accessibilityLabel("\(AgentWarningText.askAgain), \(mute.name)")
                    .recordFrame("settings:ask-again-\(mute.name)")
            }
            .settingsRowRoom()
        }
    }
}
