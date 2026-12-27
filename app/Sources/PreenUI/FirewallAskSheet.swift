import SwiftUI
import PreenKit

/// What Ask is about to be turned on for: the settings key, the name shown in the title and the category that picks
/// the words.
struct FirewallAskRequest: Equatable, Identifiable {
    var key: String
    var name: String
    var category: String
    var id: String { key }
}

/// The confirmation before Ask is turned on outside Content, in the calm look. Turning Ask off never
/// asks. "Turn On" only writes the setting: an allow still needs the owner check.
struct FirewallAskSheet: View {
    let model: FirewallModel
    let request: FirewallAskRequest
    let close: () -> Void

    var body: some View {
        let title = FirewallAsk.warningTitle(request.name)
        let text = FirewallAsk.warningText(category: request.category)
        DialogOverlay(width: 460) {
            VStack(alignment: .leading, spacing: Gap.m) {
                Text(title).font(Typo.dialogTitle).foregroundStyle(Palette.text)
                    .accessibilityAddTraits(.isHeader)
                    .fixedSize(horizontal: false, vertical: true)
                Text(text).font(Typo.body).foregroundStyle(Palette.secondary)
                    .fixedSize(horizontal: false, vertical: true)
                DialogButtons {
                    Button(FirewallText.cancel) { close() }
                        .buttonStyle(PillButtonStyle(prominent: false))
                        .keyboardShortcut(.cancelAction)
                        .dialogFirstFocus()
                        .returnKeyDoes { close() }
                        .recordFrame("fw-ask-cancel")
                } main: {
                    Button {
                        model.setAsk(request.key, on: true)
                        close()
                    } label: { Text(FirewallAsk.turnOn) }
                        .buttonStyle(PillButtonStyle(prominent: false))
                        .recordFrame("fw-ask-confirm")
                }
            }
        }
        .testMark("fw-ask-warning", "\(title)|\(text)")
    }
}
