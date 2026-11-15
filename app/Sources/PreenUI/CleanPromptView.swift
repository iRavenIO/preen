import SwiftUI
import PreenKit

/// The question before a real clean of a module that lists paths: what will
/// be removed, how many items, how much, and where it goes. A modal card over
/// the window; the main button of the card is armed a moment after it shows.
struct CleanPromptView: View {
    let model: ModuleModel
    let prompt: CleanPrompt

    var body: some View {
        ZStack {
            Palette.scrim.contentShape(Rectangle()).onTapGesture {}
            VStack(alignment: .leading, spacing: Gap.m) {
                Text(prompt.title).font(.system(size: 22, weight: .semibold, design: .rounded))
                    .foregroundStyle(Palette.text)
                Text(prompt.summary).font(Typo.figure).foregroundStyle(Palette.text)
                VStack(alignment: .leading, spacing: Gap.s) {
                    ForEach(prompt.lines, id: \.self) { line in
                        Text(line).font(Typo.body).foregroundStyle(Palette.secondary)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                }
                HStack(spacing: Gap.s) {
                    Button("Cancel") { model.cancelCleanPrompt() }
                        .buttonStyle(PillButtonStyle(prominent: false)).keyboardShortcut(.cancelAction)
                        .recordFrame("clean-cancel")
                    Spacer()
                    Button { Task { await model.confirmClean() } } label: { Text(prompt.buttonLabel) }
                        .buttonStyle(PillButtonStyle())
                        .disabled(!model.canConfirmClean)
                        .accessibilityLabel(prompt.buttonLabel)
                        .recordFrame("clean-confirm")
                }
            }
            .dialogCard(width: 520)
        }
        .task {
            // The button works once the question has been on screen for a moment.
            try? await Task.sleep(for: .milliseconds(Int(ModuleModel.armAfter * 1000) + 20))
            model.refreshArming()
        }
    }
}
