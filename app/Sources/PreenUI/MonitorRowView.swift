import SwiftUI
import PreenKit

/// Real-time protection as one quiet row. It holds no decisions: `MonitorRow` says what shows, the model acts.
struct MonitorRowView: View {
    let monitor: MonitorModel
    var helper: HelperModel? = nil
    /// Opens the card: Turn On never acts from the row.
    let turnOn: () -> Void
    let scan: () -> Void
    @Environment(\.openSettings) private var openSettings

    private var row: MonitorRow {
        MonitorRow(state: monitor.state, busy: monitor.busy || (monitor.state == .needsHelper && helper?.busy == true))
    }

    /// The helper's own sentence says why installing it did not work.
    private var message: String? {
        monitor.message ?? (monitor.state == .needsHelper ? helper?.message : nil)
    }

    var body: some View {
        let row = row
        full(row)
        .testMark("monitor-line", row.line)
    }

    private func full(_ row: MonitorRow) -> some View {
        HStack(alignment: .center, spacing: Gap.m) {
            Image(systemName: row.warning ? "exclamationmark.shield" : "shield").font(Typo.icon(.xxl))
                .foregroundStyle(row.warning ? Palette.warn : Palette.secondary)
                .accessibilityHidden(true)
            VStack(alignment: .leading, spacing: 3) {
                VStack(alignment: .leading, spacing: 3) {
                    Text(MonitorRow.title).font(Typo.rowTitle).foregroundStyle(Palette.text)
                    Text(row.line).font(Typo.caption).foregroundStyle(row.warning ? Palette.warn : Palette.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                }
                .accessibilityElement(children: .combine)
                if let message {
                    Text(message).font(Typo.caption).foregroundStyle(Palette.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            ForEach(row.buttons, id: \.self) { button in
                Button { press(button) } label: { Text(button.title) }
                    .buttonStyle(ChipButtonStyle())
                    .fixedSize()
                    .disabled(!row.enabled)
                    .accessibilityLabel(button.label)
                    .recordFrame("monitor-\(button)")
            }
        }
        .padding(.horizontal, Gap.m).padding(.vertical, Gap.s)
        .frame(maxWidth: .infinity, minHeight: Metrics.rowTwo, alignment: .leading)
        .tile()
        .recordFrame("monitor-row")
    }

    private func press(_ button: MonitorButton) {
        switch button {
        case .turnOn: turnOn()
        case .turnOff: Task { await monitor.turnOff() }
        case .openExtensions: PrivacySettings.open("monitor-extension")
        case .openFullDiskAccess: FirstLaunchView.openSettings()
        case .scan: scan()
        case .installHelper:
            // As the Firewall page: turn the helper on from here, or send the person to Settings.
            if let helper {
                Task {
                    await helper.installHelper()
                    await monitor.refresh()
                }
            } else {
                openSettings()
            }
        }
    }
}

/// The card before Turn On.
struct MonitorTurnOnDialog: View {
    let cancel: () -> Void
    let confirm: () -> Void

    var body: some View {
        DialogOverlay(width: 480) {
            VStack(alignment: .leading, spacing: Gap.m) {
                Text(MonitorRow.title).font(Typo.dialogTitle).foregroundStyle(Palette.text)
                    .accessibilityAddTraits(.isHeader)
                Text(MonitorRow.cardText).font(Typo.body).foregroundStyle(Palette.secondary)
                    .fixedSize(horizontal: false, vertical: true)
                DialogButtons {
                    Button(MonitorRow.cancelTitle, action: cancel)
                        .buttonStyle(PillButtonStyle(prominent: false)).keyboardShortcut(.cancelAction)
                        .dialogFirstFocus()
                        .recordFrame("monitor-card-cancel")
                } main: {
                    Button(MonitorButton.turnOn.title, action: confirm)
                        .buttonStyle(PillButtonStyle())
                        .accessibilityLabel(MonitorButton.turnOn.label)
                        .recordFrame("monitor-card-confirm")
                }
            }
        }
    }
}
