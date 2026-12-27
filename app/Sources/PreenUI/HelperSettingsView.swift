import SwiftUI
import PreenKit

/// The "Administrator helper" section of Settings: the words and the one button
/// of the helper's state. It reads the state when the window
/// opens. Nothing here installs by itself: only the buttons do.
struct HelperSettingsView: View {
    let helper: HelperModel
    /// In developer mode every line on what the helper can open is shown.
    var developer = false
    @Environment(\.staticRender) private var staticRender
    @State private var confirmingRemove = false

    var body: some View {
        let row = helper.row
        let access = developer ? helper.accessLines : []
        SettingsSection(HelperText.sectionTitle) {
            VStack(alignment: .leading, spacing: Gap.sm) {
                HStack(spacing: Gap.s) {
                    if row.spinning { Spinner().scaleEffect(0.4).frame(width: 20, height: 20) }
                    line(row.text, Palette.text)
                }
                if helper.updatedNote, helper.state == .ready { line(HelperText.updated, Palette.secondary) }
                if let message = helper.message { line(message, Palette.text) }
                if !row.actions.isEmpty || helper.state == .wrongPlace {
                    HStack(spacing: Gap.s) {
                        if helper.state == .wrongPlace {
                            Button(HelperText.showPreen) { FinderReveal.show(path: Bundle.main.bundlePath) }
                                .buttonStyle(ChipButtonStyle())
                                .recordFrame("helper-show-in-finder")
                        }
                        ForEach(row.actions, id: \.title) { button($0) }
                    }
                    .disabled(helper.busy)
                }
            }
            .padding(.vertical, Gap.s)
            .settingsRowRoom()
            if let plain = helper.plainAccess {
                SettingsRow(plain) {
                    if helper.needsAccess {
                        Button(SettingsText.openSystemSettings) { PrivacySettings.open("full-disk-access") }
                            .buttonStyle(ChipButtonStyle())
                            .recordFrame("helper-open-access")
                    }
                }
            }
            if !access.isEmpty {
                VStack(alignment: .leading, spacing: Gap.xxs) {
                    ForEach(access, id: \.self) { text in
                        Text(text).font(Typo.caption).foregroundStyle(Palette.secondary)
                            .textSelection(.enabled)
                    }
                }
                .padding(.vertical, Gap.xxs)
                .settingsRowRoom()
            }
        }
        .task {
            // A picture shows the state as it is and reads nothing.
            guard !staticRender else { return }
            await helper.refresh()
            await helper.lookForExtension?()
        }
        .confirmationDialog(HelperText.removeTitle, isPresented: $confirmingRemove, titleVisibility: .visible) {
            Button(HelperText.removeButton, role: .destructive) { Task { await helper.removeHelper() } }
            Button("Cancel", role: .cancel) {}
        } message: {
            Text(helper.removeMessage)
        }
    }

    private func line(_ text: String, _ colour: Color) -> some View {
        Text(text).font(Typo.body).foregroundStyle(colour).fixedSize(horizontal: false, vertical: true)
    }

    /// Removing the helper has the look of a removal. No other button is the main one: Settings has none.
    @ViewBuilder private func button(_ action: HelperAction) -> some View {
        if action == .remove {
            Button(action.title) { run(action) }.buttonStyle(DestructiveButtonStyle())
                .accessibilityLabel(action.title)
        } else {
            Button(action.title) { run(action) }.buttonStyle(ChipButtonStyle())
                .accessibilityLabel(action.title)
        }
    }

    private func run(_ action: HelperAction) {
        switch action {
        case .install: Task { await helper.installHelper() }
        case .openLoginItems: LoginItemsSettings.openPage()
        case .reinstall: Task { await helper.reinstallHelper() }
        case .remove: confirmingRemove = true
        }
    }
}
