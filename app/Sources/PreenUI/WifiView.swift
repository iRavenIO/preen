import SwiftUI
import PreenKit

/// "Wi-Fi networks" on the Privacy page: an action of its own, never part of a clean. Every choice is made by
/// `WifiModel`.
struct WifiCard: View {
    let model: WifiModel
    @State private var query: String
    @State private var sort: WifiSort
    /// A list longer than this has a search and a sort.
    static let longList = 8

    init(model: WifiModel, query: String = "", sort: WifiSort = .listed) {
        self.model = model
        _query = State(initialValue: query)
        _sort = State(initialValue: sort)
    }

    private var shown: [WifiNetwork] {
        let q = query.trimmingCharacters(in: .whitespaces)
        let found = q.isEmpty ? model.networks : model.networks.filter { $0.name.localizedCaseInsensitiveContains(q) }
        return sort == .listed ? found
            : found.sorted { $0.name.localizedStandardCompare($1.name) == .orderedAscending }
    }

    var body: some View {
        VStack(alignment: .leading, spacing: Gap.s) {
            Text(WifiText.title).font(Typo.heading).foregroundStyle(Palette.text)
                .accessibilityAddTraits(.isHeader)
            line(WifiText.intro)
            content
        }
        .padding(Gap.m)
        .frame(maxWidth: .infinity, alignment: .leading)
        .tile()
        .accessibilityElement(children: .contain)
        .recordFrame("wifi-card")
        // A list on screen grows old: the picks are dropped when the engine would no longer take them.
        .task(id: model.state == .list && !model.stale) {
            guard model.state == .list, !model.stale else { return }
            try? await Task.sleep(for: .seconds(model.secondsLeft + 0.1))
            model.refreshAge()
        }
    }

    @ViewBuilder private var content: some View {
        switch model.state {
        case .notLoaded:
            button(WifiText.show, frame: "wifi-show") { await model.load() }
        case .loading:
            busy(WifiText.reading)
        case .noWifi:
            line(model.note)
        case .list, .confirm, .forgetting:
            list
        case .done(let rows):
            report(rows)
        case .failed(let message):
            ReasonLine(text: message, tier: .failed)
            button(WifiText.listAgain, frame: "wifi-again") { await model.load() }
        }
    }

    @ViewBuilder private var list: some View {
        if !model.note.isEmpty { line(model.note) }
        if model.networks.isEmpty {
            line(WifiText.none)
        } else {
            line(WifiText.limit)
            if model.networks.count > Self.longList {
                ListTools {
                    EmptyView()
                } sort: {
                    SortChoice(choices: WifiSort.allCases, chosen: $sort)
                } search: {
                    SearchField(prompt: WifiText.searchPrompt, text: $query)
                }
            }
            if shown.isEmpty { line(WifiText.noMatch(query)).testMark("wifi-no-match", "shown") }
            // Lazy: the engine may list a thousand.
            ListCard(shown, bare: true, lazy: true) { WifiRow(model: model, network: $0) }
                .padding(.horizontal, -Gap.s)
        }
        if model.stale {
            line(WifiText.tooOld)
            button(WifiText.listAgain, frame: "wifi-again") { await model.load() }
        }
        if let l = model.line { ReasonLine(text: l) }
        if !model.helperReady {
            HelperNeeded(text: WifiText.needsHelper, frame: "wifi-helper", helper: model.helperModel())
        }
        if model.state == .forgetting {
            busy(WifiText.forgetting)
            Button { Task { await model.cancel() } } label: { Text(WifiText.stop) }
                .buttonStyle(ChipButtonStyle())
                .disabled(model.stopping)
                .recordFrame("wifi-stop")
        } else if !model.networks.isEmpty {
            Button { model.ask() } label: {
                Text(model.picked.isEmpty ? "Forget Networks" : WifiText.forgetButton(model.picked.count))
            }
            .buttonStyle(PillButtonStyle(prominent: false))
            .disabled(!model.canForget)
            .recordFrame("wifi-forget")
        }
    }

    @ViewBuilder private func report(_ rows: [WifiForgetDone.Row]) -> some View {
        Text(WifiText.summary(gone: rows.filter { $0.state == .gone }.count, of: rows.count))
            .font(Typo.bodyMedium).foregroundStyle(Palette.text)
        if rows.contains(where: { $0.state == .unknown }) { line(WifiText.someUnknown) }
        LazyVStack(alignment: .leading, spacing: Gap.xs) {
            ForEach(rows) { r in
                ResultRow(tier: r.state == .gone ? .done : r.state == .stillThere ? .failed : .note,
                          name: r.name, line: WifiText.result(r))
            }
        }
        button(WifiText.backToList, frame: "wifi-back") { await model.closeReport() }
    }

    private func line(_ text: String) -> some View {
        Text(text).font(Typo.caption).foregroundStyle(Palette.secondary).fixedSize(horizontal: false, vertical: true)
    }


    private func busy(_ text: String) -> some View {
        HStack(spacing: Gap.s) {
            Spinner().scaleEffect(0.4).frame(width: 20, height: 20).accessibilityHidden(true)
            line(text)
        }
    }

    private func button(_ title: String, frame: String, action: @escaping @MainActor () async -> Void) -> some View {
        Button { Task { await action() } } label: { Text(title) }
            .buttonStyle(ChipButtonStyle()).recordFrame(frame)
    }
}

/// The order of the Wi-Fi list: as macOS lists it, or by name.
enum WifiSort: String, CaseIterable {
    case listed = "As listed", name = "Name"
}

private struct WifiRow: View {
    let model: WifiModel
    let network: WifiNetwork

    var body: some View {
        let on = model.picked.contains(network.id)
        let reason = WifiText.reason(network)
        let enabled = network.selectable && !model.stale && model.state == .list
        return HStack(alignment: .center, spacing: Gap.s) {
            TickButton(state: on ? .on : .off,
                       enabled: enabled,
                       label: reason.map { "\(network.name). \($0)" } ?? network.name,
                       value: on ? "selected" : "not selected") { model.toggle(network.id) }
            VStack(alignment: .leading, spacing: 0) {
                Text(network.name).font(Typo.body).foregroundStyle(Palette.text)
                    .fixedSize(horizontal: false, vertical: true)
                if let reason {
                    Text(reason).font(Typo.caption).foregroundStyle(Palette.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                }
            }
            .accessibilityHidden(true)
            Spacer(minLength: 0)
        }
        .padding(.horizontal, Gap.s).padding(.vertical, Gap.xs)
        .rowCard(interactive: enabled)
        .rowTap(enabled: enabled) { model.toggle(network.id) }
    }
}

/// Without a ready helper: what to do about it, with the buttons of Settings.
struct HelperNeeded: View {
    let text: String
    let frame: String
    let helper: HelperModel?
    @Environment(\.openSettings) private var openSettings

    var body: some View {
        Text(text).font(Typo.caption).foregroundStyle(Palette.secondary)
            .fixedSize(horizontal: false, vertical: true)
        if let helper {
            let row = HelperText.row(helper.state, canRemove: false)
            if helper.state != .notInstalled, helper.state != .ready {
                Text(row.text).font(Typo.caption).foregroundStyle(Palette.secondary)
                    .fixedSize(horizontal: false, vertical: true)
            }
            if let message = helper.message {
                Text(message).font(Typo.caption).foregroundStyle(Palette.secondary)
                    .fixedSize(horizontal: false, vertical: true)
            }
            if row.actions.contains(.install) {
                action(HelperText.installButton) { await helper.installHelper() }
            } else if row.actions.contains(.openLoginItems) {
                action(HelperText.openLoginItemsButton) { LoginItemsSettings.openPage() }
            } else if row.actions.contains(.reinstall) {
                action(HelperText.reinstallButton) { await helper.reinstallHelper() }
            }
        } else {
            Button { openSettings() } label: { Text("Set Up the Helper") }.buttonStyle(ChipButtonStyle())
        }
    }

    private func action(_ title: String, _ run: @escaping @MainActor () async -> Void) -> some View {
        Button { Task { await run() } } label: { Text(title) }
            .buttonStyle(ChipButtonStyle()).recordFrame(frame)
    }
}

/// The question before networks are forgotten: the names, what cannot be had back, and the one button.
struct WifiConfirmView: View {
    let model: WifiModel

    var body: some View {
        let picked = model.pickedNetworks
        DialogOverlay(width: 560) {
            VStack(alignment: .leading, spacing: Gap.m) {
                Text(WifiText.confirmTitle(picked.count)).font(Typo.dialogTitle).foregroundStyle(Palette.text).accessibilityAddTraits(.isHeader)
                    .fixedSize(horizontal: false, vertical: true)
                VStack(alignment: .leading, spacing: Gap.xxs) {
                    ForEach(picked) { n in
                        Text(n.name).font(Typo.bodyMedium).foregroundStyle(Palette.text)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                }
                line(WifiText.noUndo, Palette.text)
                line(WifiText.keychain, Palette.secondary)
                // The network in use may be among them. Nothing is lost for good, so it is a quiet note.
                if model.unknownInUse, !model.note.isEmpty { Banner(kind: .note, text: model.note) }
                DialogButtons {
                    // Back is the cancel key. There is no default key: Return answers nothing here.
                    Button("Back") { model.back() }
                        .buttonStyle(PillButtonStyle(prominent: false)).keyboardShortcut(.cancelAction)
                        .disabled(model.asking)
                        .dialogFirstFocus()
                        .recordFrame("wifi-confirm-back")
                } main: {
                    Button { Task { await model.forget() } } label: { Text(WifiText.forgetButton(picked.count)) }
                        .buttonStyle(DestructiveButtonStyle())
                        .disabled(!model.armed || model.asking)
                        .accessibilityHint(model.armed ? "" : "Available in a moment")
                        .recordFrame("wifi-confirm")
                }
            }
        }
        .task {
            try? await Task.sleep(for: .milliseconds(Int(ModuleModel.armAfter * 1000) + 20))
            model.refreshArming()
        }
    }

    private func line(_ text: String, _ color: Color) -> some View {
        Text(text).font(Typo.body).foregroundStyle(color).fixedSize(horizontal: false, vertical: true)
    }
}
