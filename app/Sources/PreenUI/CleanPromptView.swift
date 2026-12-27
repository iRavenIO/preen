import SwiftUI
import PreenKit

/// The one question before a clean: what will be removed, how many items, how
/// much, and where it goes. The items that ask first are listed in it, each
/// with its own switch, off at the start; the count, the size and the button
/// follow the switches. A modal card over the window; the main button of the
/// card is armed a moment after it shows.
struct CleanPromptView: View {
    let model: ModuleModel
    let prompt: CleanPrompt

    var body: some View {
        DialogOverlay(width: 560) {
            VStack(alignment: .leading, spacing: Gap.m) {
                Text(prompt.title.shownName).font(Typo.dialogTitle)
                    .foregroundStyle(Palette.text)
                if prompt.count > 0 {
                    if prompt.mode != .real {
                        Text(prompt.summary).font(Typo.figure).foregroundStyle(Palette.text)
                    }
                }
                VStack(alignment: .leading, spacing: Gap.s) {
                    ForEach(prompt.lines, id: \.self) { line in
                        Text(line).font(Typo.body).foregroundStyle(Palette.secondary)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                }
                if !prompt.ask.isEmpty {
                    AskSwitchList(items: prompt.ask, isOn: { model.isAskOn($0) },
                                  goes: { AskText.goes($0, dryRun: prompt.mode == .dry, permanent: prompt.mode == .permanent) },
                                  set: { model.setAsk($0, on: $1) })
                    // The line has its place even when no item is left off, so the buttons never move.
                    Text(prompt.askedOff.count == 1 ? "1 item left off is not cleaned." : "\(prompt.askedOff.count) items left off are not cleaned.")
                        .font(Typo.caption).foregroundStyle(Palette.secondary)
                        .opacity(prompt.askedOff.isEmpty ? 0 : 1)
                        .accessibilityHidden(prompt.askedOff.isEmpty)
                }
                DialogButtons {
                    Button("Cancel") { model.cancelCleanPrompt() }
                        .buttonStyle(PillButtonStyle(prominent: false)).keyboardShortcut(.cancelAction)
                        .dialogFirstFocus()
                        .recordFrame("clean-cancel")
                } main: {
                    Button { Task { await model.confirmClean() } } label: { Text(prompt.buttonLabel) }
                        .buttonStyle(PillButtonStyle())
                        .disabled(!model.canConfirmClean)
                        .accessibilityLabel(prompt.buttonLabel)
                        .accessibilityHint(model.promptIsArmed ? "" : "Available in a moment")
                        .recordFrame("clean-confirm")
                }
            }
        }
        .task {
            // The button works once the question has been on screen for a moment.
            try? await Task.sleep(for: .milliseconds(Int(ModuleModel.armAfter * 1000) + 20))
            model.refreshArming()
        }
    }
}
