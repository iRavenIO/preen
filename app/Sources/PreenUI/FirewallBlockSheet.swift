import SwiftUI
import PreenKit

/// The Block sheet of a Network line: what to block, the first choice picked. The rule goes to the firewall
/// through the owner check. On success the sheet closes; on a refusal it stays and says why.
struct FirewallBlockSheet: View {
    @Environment(ServerModel.self) private var server: ServerModel?
    private var signedIn: Bool { server?.account?.user != nil }
    let model: FirewallModel
    /// What can be blocked for every app.
    let all: [FirewallChoice]
    /// The app of the line; nil when it cannot be named in a rule.
    let app: FwApp?
    /// Told what to say after a rule was made; nil when none was.
    let close: (_ done: String?) -> Void
    @State private var picked: String?
    @State private var refusal: String?
    @State private var onlyApp: Bool

    init(model: FirewallModel, choices: [FirewallChoice], app: FwApp? = nil, onlyApp: Bool = false,
         close: @escaping (_ done: String?) -> Void) {
        self.model = model; self.all = choices; self.app = app; self.close = close
        _picked = State(initialValue: choices.first?.id)
        _onlyApp = State(initialValue: onlyApp)
    }

    /// The app the rule is limited to; nil for every app. It stays when the filter stops while the sheet is open: a
    /// choice for one app never becomes one for every app.
    private var limit: FwApp? { onlyApp ? app : nil }
    private var canLimit: Bool { model.current?.canLimitToApp == true }
    private var offered: FwApp? { canLimit || onlyApp ? app : nil }
    private var limitGone: Bool { limit != nil && !canLimit }
    private var choices: [FirewallChoice] { limit.map { FirewallMath.choices(all, only: $0) } ?? all }

    /// False while nothing may be sent.
    var canSubmit: Bool { picked != nil && !model.busy && !limitGone }

    private func scope(_ only: Bool) {
        onlyApp = only
        refusal = nil
        if !choices.contains(where: { $0.id == picked }) { picked = choices.first?.id }
    }

    var body: some View {
        DialogOverlay(width: 520) {
            VStack(alignment: .leading, spacing: Gap.m) {
                Text(FirewallText.blockTitle).font(Typo.dialogTitle).foregroundStyle(Palette.text)
                    .accessibilityAddTraits(.isHeader)
                if let offered {
                    HStack(spacing: Gap.xs) {
                        ChipChoice(title: FirewallText.everyApp, chosen: !onlyApp) { scope(false) }
                            .recordFrame("firewall-block-every")
                        ChipChoice(title: FirewallText.onlyApp(offered.name.shownName), chosen: onlyApp) { scope(true) }
                            .recordFrame("firewall-block-only")
                    }
                    .testMark("fw-block-scope", limit?.bundleID ?? "")
                }
                VStack(alignment: .leading, spacing: Gap.cozy) {
                    ForEach(choices) { c in choiceRow(c) }
                }
                .testMark("fw-block-choices", choices.map(\.id).joined(separator: "|"))
                .testMark("fw-block-picked", picked ?? "")
                if limitGone {
                    Text(FirewallText.onlyAppGone).font(Typo.body).foregroundStyle(Palette.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                        .testMark("fw-block-gone", "shown")
                } else if limit != nil, picked == "host" || picked == "domain" {
                    Text(FirewallText.appNameNote).font(Typo.caption).foregroundStyle(Palette.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                }
                if picked == "country", model.countriesWait {
                    Text(FirewallText.ruleWaits(signedIn: signedIn)).font(Typo.caption).foregroundStyle(Palette.secondary)
                        .testMark("fw-block-waits", "shown")
                }
                if !model.isOn, model.current != nil {
                    Text(FirewallText.offSaved).font(Typo.caption).foregroundStyle(Palette.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                }
                if let refusal {
                    Text(refusal).font(Typo.body).foregroundStyle(Palette.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                        .accessibilityIdentifier("firewall-block-refusal")
                }
                DialogButtons {
                    Button(FirewallText.cancel) { close(nil) }
                        .buttonStyle(PillButtonStyle(prominent: false)).keyboardShortcut(.cancelAction)
                        .dialogFirstFocus()
                        .disabled(model.busy)
                        .recordFrame("firewall-block-cancel")
                } main: {
                    Button { Task { await submit() } } label: { Text(FirewallText.block) }
                        .buttonStyle(PillButtonStyle())
                        .disabled(!canSubmit)
                        .recordFrame("firewall-block-confirm")
                }
            }
        }
        // The filter can have been turned on or off since the last read.
        .task { await model.screenAppeared() }
    }

    private func choiceRow(_ c: FirewallChoice) -> some View {
        let chosen = picked == c.id
        return Button { picked = c.id } label: {
            HStack(alignment: .firstTextBaseline, spacing: Gap.s) {
                RadioMark(chosen: chosen).alignmentGuide(.firstTextBaseline) { $0[VerticalAlignment.center] + 5 }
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
        guard canSubmit, let id = picked, let c = choices.first(where: { $0.id == id }) else { return }
        switch await model.add(c.rule) {
        case .done: close(c.rule.app == nil ? FirewallText.blocked : FirewallText.appRuleAdded)
        case .busy: break
        case .badRequest(let words), .notApproved(let words), .failed(let words): refusal = words
        }
    }
}
