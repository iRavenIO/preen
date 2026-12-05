import SwiftUI
import PreenKit

/// The Block sheet of a Network line: what to block, the first choice picked. The rule goes to the firewall
/// through the owner check. On success the sheet closes; on a refusal it stays and says why.
struct FirewallBlockSheet: View {
    let model: FirewallModel
    let choices: [FirewallChoice]
    let close: (_ blocked: Bool) -> Void
    @State private var picked: String?
    @State private var refusal: String?

    init(model: FirewallModel, choices: [FirewallChoice], close: @escaping (_ blocked: Bool) -> Void) {
        self.model = model; self.choices = choices; self.close = close
        _picked = State(initialValue: choices.first?.id)
    }

    var body: some View {
        DialogOverlay(width: 520) {
            VStack(alignment: .leading, spacing: Gap.m) {
                Text(FirewallText.blockTitle).font(Typo.dialogTitle).foregroundStyle(Palette.text)
                VStack(alignment: .leading, spacing: Gap.xs) {
                    ForEach(choices) { c in choiceRow(c) }
                }
                .testMark("fw-block-choices", choices.map(\.id).joined(separator: "|"))
                .testMark("fw-block-picked", picked ?? "")
                VStack(alignment: .leading, spacing: Gap.xxs) {
                    Text(FirewallText.appliedByPf)
                    if !model.isOn, model.current != nil { Text(FirewallText.offSaved) }
                }
                .font(Typo.caption).foregroundStyle(Palette.secondary)
                .fixedSize(horizontal: false, vertical: true)
                if let refusal {
                    Text(refusal).font(Typo.body).foregroundStyle(Palette.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                        .accessibilityIdentifier("firewall-block-refusal")
                }
                HStack(spacing: Gap.s) {
                    Spacer()
                    Button(FirewallText.cancel) { close(false) }
                        .buttonStyle(PillButtonStyle(prominent: false)).keyboardShortcut(.cancelAction)
                        .dialogFirstFocus()
                        .recordFrame("firewall-block-cancel")
                    Button { Task { await submit() } } label: { Text(FirewallText.block) }
                        .buttonStyle(PillButtonStyle())
                        .disabled(picked == nil || model.busy)
                        .recordFrame("firewall-block-confirm")
                }
            }
        }
        .task { if model.current == nil { await model.screenAppeared() } }
    }

    private func choiceRow(_ c: FirewallChoice) -> some View {
        let chosen = picked == c.id
        return Button { picked = c.id } label: {
            HStack(alignment: .firstTextBaseline, spacing: Gap.s) {
                Image(systemName: chosen ? "largecircle.fill.circle" : "circle")
                    .foregroundStyle(chosen ? Palette.purple : Palette.secondary)
                VStack(alignment: .leading, spacing: 2) {
                    Text(c.title).font(Typo.body).foregroundStyle(Palette.text)
                        .lineLimit(2).fixedSize(horizontal: false, vertical: true)
                    if let note = c.note {
                        Text(note).font(Typo.caption).foregroundStyle(Palette.secondary)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                }
                Spacer(minLength: 0)
            }
            .contentShape(Rectangle())
        }
        .buttonStyle(PressableStyle())
        .accessibilityAddTraits(chosen ? .isSelected : [])
        .recordFrame("firewall-choice:\(c.id)")
    }

    private func submit() async {
        guard let id = picked, let c = choices.first(where: { $0.id == id }) else { return }
        switch await model.add(c.rule) {
        case .done: close(true)
        case .busy: break
        case .badRequest(let words), .notApproved(let words), .failed(let words): refusal = words
        }
    }
}
