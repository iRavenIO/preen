import SwiftUI
import PreenKit

/// The "Administrator helper" section of Settings: the words and the one button
/// of the helper's state (design section 11). It reads the state when the window
/// opens. Nothing here installs by itself: only the buttons do.
struct HelperSettingsView: View {
    let helper: HelperModel
    @State private var confirmingRemove = false

    var body: some View {
        let row = helper.row
        VStack(alignment: .leading, spacing: Gap.s) {
            Text(HelperText.sectionTitle).font(Typo.captionStrong).foregroundStyle(.secondary)
            HStack(alignment: .top, spacing: Gap.s) {
                if row.spinning { ProgressView().controlSize(.small) }
                Text(row.text)
                    .font(Typo.caption).foregroundStyle(.secondary)
                    .fixedSize(horizontal: false, vertical: true)
            }
            if helper.updatedNote, helper.state == .ready {
                Text(HelperText.updating)
                    .font(Typo.caption).foregroundStyle(.secondary)
                    .fixedSize(horizontal: false, vertical: true)
            }
            if let message = helper.message {
                Text(message)
                    .font(Typo.caption).foregroundStyle(.primary)
                    .fixedSize(horizontal: false, vertical: true)
            }
            if !row.actions.isEmpty {
                HStack(spacing: Gap.s) {
                    ForEach(row.actions, id: \.title) { action in
                        Button(action.title) { run(action) }
                            .disabled(helper.busy)
                            .accessibilityLabel(action.title)
                    }
                }
            }
            ForEach(helper.accessLines, id: \.self) { line in
                Text(line)
                    .font(Typo.caption).foregroundStyle(.secondary)
                    .textSelection(.enabled)
            }
        }
        .task { await helper.refresh() }
        .confirmationDialog(HelperText.removeTitle, isPresented: $confirmingRemove, titleVisibility: .visible) {
            Button(HelperText.removeButton, role: .destructive) { Task { await helper.removeHelper() } }
            Button("Cancel", role: .cancel) {}
        } message: {
            Text(HelperText.removeMessage)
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
