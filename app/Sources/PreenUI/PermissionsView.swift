import SwiftUI
import PreenKit

/// The colour of the state of one permission. It only helps: the word is always shown.
private func stateTint(_ s: String) -> Color {
    switch s {
    case "allowed": Palette.info
    default: Palette.secondary
    }
}

/// The picture of the state of one permission, beside its word.
private func stateSymbol(_ s: String) -> String {
    switch s {
    case "allowed": "checkmark.circle"
    case "denied": "nosign"
    case "limited": "circle.lefthalf.filled"
    case "unknown": "questionmark.circle"
    default: "info.circle"
    }
}

/// One state, in a word.
struct PermissionStateChip: View {
    let state: String
    var body: some View {
        StatusChip(text: PermissionsText.state(state), symbol: stateSymbol(state), tint: stateTint(state))
    }
}

/// The button that opens the page of System Settings for a pane key.
struct PaneButton: View {
    let pane: String
    var about = ""
    var frameName: String
    var body: some View {
        Button(PrivacySettings.buttonTitle(for: pane)) { PrivacySettings.open(pane) }
            .buttonStyle(ChipButtonStyle())
            .fixedSize()
            .recordFrame(frameName)
            .accessibilityLabel(about.isEmpty ? "Open in System Settings" : "Open \(about) in System Settings")
    }
}

/// The banner of a reading that could not read the privacy lists.
struct FullDiskBanner: View {
    /// The sentence of the reason, and whether Full Disk Access is its remedy.
    var sentence: String = PermissionsText.unknownSentence(reasons: [])
    var offersAccess = true
    var body: some View {
        VStack(alignment: .leading, spacing: Gap.s) {
            Banner(kind: .note, text: "Preen cannot read which apps hold some permissions, so they are shown as unknown, not as none. \(sentence)")
            if offersAccess {
                Button("Allow Access") { FirstLaunchView.openSettings() }.buttonStyle(ChipButtonStyle())
                    .recordFrame("permissions-allow-access")
            }
        }
    }
}

/// The Permissions filter of the applications module: which apps hold each
/// permission, sorted by permission.
struct PermissionsView: View {
    let model: PermissionsModel
    @Environment(\.renderNow) private var renderNow

    var body: some View {
        VStack(spacing: 0) {
            Scroller {
                RowStack {
                    topLines
                    ForEach(model.sections) { PermissionSectionView(model: model, section: $0) }
                    LeftoverGroupsView(model: model)
                    if !model.goneRows.isEmpty {
                        UnlistedSection(model: model, title: "Apps no longer installed",
                                        detail: "These apps are gone, but macOS still lists a permission for them.", rows: model.goneRows)
                    }
                    if !model.untiedRows.isEmpty {
                        UnlistedSection(model: model, title: "Not tied to an app",
                                        detail: "Preen could not tell which one app these belong to.", rows: model.untiedRows)
                    }
                    ForEach(Array(model.notes.enumerated()), id: \.offset) { _, n in
                        Text(n).font(Typo.caption).foregroundStyle(Palette.secondary).fixedSize(horizontal: false, vertical: true)
                    }
                    if model.snapshot != nil, model.sections.isEmpty, model.goneRows.isEmpty, model.untiedRows.isEmpty,
                       model.unreadSources.isEmpty, !model.showsLeftovers {
                        Text("No app holds a permission that Preen can see.").font(Typo.lead).foregroundStyle(Palette.secondary)
                            .frame(maxWidth: .infinity).padding(Gap.xl)
                    }
                }
                .padding(.horizontal, Metrics.pageEdge).padding(.vertical, Gap.s)
            }
        }
        .task { await model.loadIfNeeded() }
    }

    @ViewBuilder private var topLines: some View {
        HStack(spacing: Gap.s) {
            Text(model.phase == .reading ? "Reading the permissions\u{2026}" : PermissionsText.age(since: model.takenAt, now: renderNow ?? Date()))
                .font(Typo.caption).foregroundStyle(Palette.secondary)
            if model.mayBeBehind { Text(PermissionsText.mayBeBehind).font(Typo.caption).foregroundStyle(Palette.tertiary) }
            Spacer()
            Button("Refresh") { Task { await model.refresh() } }.buttonStyle(ChipButtonStyle())
                .disabled(model.phase == .reading).recordFrame("permissions-refresh")
        }
        if case .failed(let text) = model.phase { Banner(kind: .bad, text: text) }
        if model.fullDiskAccessNeeded { FullDiskBanner(sentence: model.unknownSentence, offersAccess: model.fullDiskAccessHelps) }
        // The banner above already asks for Full Disk Access: the two privacy lists do not ask again.
        let asked = model.fullDiskAccessNeeded && model.fullDiskAccessHelps
        let unread = model.unreadSources.filter { !(asked && ["tcc-person", "tcc-system"].contains($0.name) && $0.reason == "no-access") }
        ForEach(Array(unread.enumerated()), id: \.offset) { _, s in
            ReasonLine(text: PermissionsText.sourceLine(s), tier: .caution)
        }
    }
}

struct PermissionSectionView: View {
    let model: PermissionsModel
    let section: PermissionSection
    var body: some View {
        VStack(alignment: .leading, spacing: Gap.xs) {
            HStack(spacing: Gap.s) {
                Text(PermissionsText.shown(section.title).shownName).font(Typo.heading).foregroundStyle(Palette.text)
                Text(PermissionsText.apps(section.appCount)).font(Typo.caption).foregroundStyle(Palette.secondary)
            }
            .padding(.top, Gap.s)
            .accessibilityAddTraits(.isHeader)
            ListCard(section.rows) { r in
                HStack(alignment: .center, spacing: Gap.m) {
                    AppIcon(path: model.appPath(key: r.appKey), name: r.app, size: Metrics.appIconSmall)
                    VStack(alignment: .leading, spacing: Gap.xxs) {
                        Text(r.app.isEmpty ? r.client.shownName : r.app.shownName).font(Typo.rowTitle).foregroundStyle(Palette.text)
                        if PermissionsText.name(r) != PermissionsText.shown(section.title) {
                            Text(PermissionsText.name(r)).font(Typo.caption).foregroundStyle(Palette.secondary)
                        }
                        if let a = model.resetApp(of: r) {
                            Button(PermissionsText.resetButton) { Task { await model.beginReset(bundleID: a.id, path: a.path) } }
                                .buttonStyle(ChipButtonStyle())
                                .disabled(model.reset != nil)
                                .recordFrame("perm-reset:\(r.id)")
                                .accessibilityLabel("Reset the permissions of \(a.name.shownName)")
                        } else {
                            Text(PermissionsText.removal(r)).font(Typo.small).foregroundStyle(Palette.tertiary)
                        }
                    }
                    Spacer(minLength: Gap.s)
                    if r.state != "has-settings" || !PermissionsText.hasPane(r) { PermissionStateChip(state: r.state) }
                    if PermissionsText.hasPane(r) {
                        PaneButton(pane: r.pane.isEmpty ? "privacy" : r.pane, about: r.plain.shownName, frameName: "perm-pane:\(r.id)")
                    }
                }
                .padding(.horizontal, Gap.m).padding(.vertical, Gap.cozy)
                .rowCard(interactive: false)
                .recordFrame("perm-row:\(r.id)")
            }
        }
    }
}

struct UnlistedSection: View {
    let model: PermissionsModel
    let title: String
    let detail: String
    let rows: [PermRowBody]
    var body: some View {
        VStack(alignment: .leading, spacing: Gap.xs) {
            SectionTitle(title: title, count: rows.count, detail: detail).padding(.top, Gap.m)
            ListCard(rows) { r in
                HStack(spacing: Gap.m) {
                    VStack(alignment: .leading, spacing: Gap.xxs) {
                        Text(r.client.shownName).font(Typo.rowTitle).foregroundStyle(Palette.text).lineLimit(1)
                        Text(PermissionsText.name(r)).font(Typo.caption).foregroundStyle(Palette.secondary)
                    }
                    Spacer(minLength: Gap.s)
                    if r.state != "has-settings" { PermissionStateChip(state: r.state) }
                    PaneButton(pane: r.pane.isEmpty ? "privacy" : r.pane, about: r.plain.shownName, frameName: "perm-pane:\(r.id)")
                }
                .padding(.horizontal, Gap.m).padding(.vertical, Gap.cozy)
                .rowCard(interactive: false)
            }
        }
    }
}

/// The "Permissions and Settings" part of an opened app row.
struct AppPermissionsSection: View {
    let model: ModuleModel
    let row: AppRow
    let permissions: PermissionsModel

    var body: some View {
        let path = row.bundle?.path ?? ""
        let rows = permissions.rows(forBundleID: row.bundleID, path: path)
        let unknown = permissions.isUnknown(bundleID: row.bundleID, path: path)
        VStack(alignment: .leading, spacing: Gap.xs) {
            Divider().overlay(Palette.hairline).padding(.vertical, Gap.xs)
            HStack {
                Text(PermissionsText.sectionTitle).font(Typo.captionStrong).foregroundStyle(Palette.secondary)
                Spacer()
                if !permissions.resettable(bundleID: row.bundleID, path: path).isEmpty {
                    Button(PermissionsText.resetButton) { Task { await permissions.beginReset(bundleID: row.bundleID, path: path) } }
                        .buttonStyle(ChipButtonStyle())
                        .disabled(permissions.reset != nil)
                        .recordFrame("reset-permissions:\(row.name.shownName)")
                        .accessibilityLabel("Reset the permissions of \(row.name)")
                }
            }
            switch permissions.phase {
            case .reading where permissions.snapshot == nil:
                Text("Reading the permissions\u{2026}").font(Typo.caption).foregroundStyle(Palette.secondary)
            case .failed(let text) where permissions.snapshot == nil:
                ReasonLine(text: text, tier: .caution)
            default:
                if unknown {
                    ReasonLine(text: "Unknown. \(permissions.unknownSentence)", tier: .caution)
                    if permissions.fullDiskAccessHelps {
                        Button("Allow Access") { FirstLaunchView.openSettings() }.buttonStyle(ChipButtonStyle())
                            .recordFrame("app-allow-access:\(row.name)")
                    }
                }
                if rows.isEmpty, !unknown, permissions.snapshot != nil {
                    Text("No permission or setting of this app was found.").font(Typo.caption).foregroundStyle(Palette.secondary)
                }
                ForEach(rows) { r in
                    HStack(alignment: .firstTextBaseline, spacing: Gap.s) {
                        VStack(alignment: .leading, spacing: Gap.xxs) {
                            Text(PermissionsText.name(r)).font(Typo.bodyMedium).foregroundStyle(Palette.text)
                            Text(PermissionsText.removal(r)).font(Typo.small).foregroundStyle(Palette.tertiary)
                        }
                        Spacer(minLength: Gap.s)
                        if r.state != "has-settings" || !PermissionsText.hasPane(r) { PermissionStateChip(state: r.state) }
                        if PermissionsText.hasPane(r) {
                            PaneButton(pane: r.pane.isEmpty ? "privacy" : r.pane, about: r.plain.shownName, frameName: "app-pane:\(r.id)")
                        }
                    }
                    .padding(.vertical, Gap.xxs)
                }
                if permissions.mayBeBehind { Text(PermissionsText.mayBeBehind).font(Typo.small).foregroundStyle(Palette.tertiary) }
            }
        }
        .accessibilityElement(children: .contain)
        .task { await permissions.loadIfNeeded() }
    }
}

/// The confirmation of Reset Permissions, and what comes of it. The dry run is
/// already answered when it shows; the yes sends one real request for exactly
/// what it lists. Escape cancels; Return does nothing.
struct ResetPermissionsDialog: View {
    let model: PermissionsModel
    let state: PermissionsModel.Reset

    var body: some View {
        DialogOverlay(width: 560) {
            VStack(alignment: .leading, spacing: Gap.m) {
                content
            }
        }
        // The arming time runs from the moment the confirmation shows, which
        // is when the dry run answers, not from when the dialog first appeared.
        .task(id: phaseKey) {
            guard phaseKey == "confirm" else { return }
            try? await Task.sleep(for: .milliseconds(Int(ModuleModel.armAfter * 1000) + 20))
            model.refreshArming()
        }
    }

    private var phaseKey: String {
        switch state {
        case .asking: "asking"
        case .confirm: "confirm"
        case .running: "running"
        case .done: "done"
        case .failed: "failed"
        }
    }

    @ViewBuilder private var content: some View {
        switch state {
        case .asking(_, let name):
            Text(PermissionsText.resetTitle(name.shownName)).font(Typo.dialogTitle).foregroundStyle(Palette.text).accessibilityAddTraits(.isHeader)
            Text("Checking what can be reset\u{2026}").font(Typo.body).foregroundStyle(Palette.secondary)
            HStack { Spacer(); Button("Cancel") { model.cancelReset() }.buttonStyle(PillButtonStyle(prominent: false))
                .keyboardShortcut(.cancelAction).dialogFirstFocus().recordFrame("reset-cancel") }
        case .confirm(let p):
            Text(PermissionsText.resetTitle(p.appName.shownName)).font(Typo.dialogTitle).foregroundStyle(Palette.text).accessibilityAddTraits(.isHeader)
                .fixedSize(horizontal: false, vertical: true)
            if p.wouldReset.isEmpty {
                Text(PermissionsText.resetNothing).font(Typo.body).foregroundStyle(Palette.secondary)
            } else {
                Text(PermissionsText.resetAsk(p.appName.shownName)).font(Typo.body).foregroundStyle(Palette.secondary)
                    .fixedSize(horizontal: false, vertical: true)
                VStack(alignment: .leading, spacing: Gap.xs) {
                    Text("Preen will reset").font(Typo.captionStrong).foregroundStyle(Palette.secondary)
                    ForEach(Array(p.wouldReset.enumerated()), id: \.offset) { _, w in
                        Text(w.plain.shownName).font(Typo.rowTitle).foregroundStyle(Palette.text)
                    }
                }
                .dialogWell()
            }
            if !p.refused.isEmpty {
                VStack(alignment: .leading, spacing: Gap.xs) {
                    Text("Preen will not reset").font(Typo.captionStrong).foregroundStyle(Palette.secondary)
                    ForEach(Array(p.refused.enumerated()), id: \.offset) { _, r in ReasonLine(text: r.shownName, tier: .note) }
                }
            }
            DialogButtons {
                Button("Cancel") { model.cancelReset() }.buttonStyle(PillButtonStyle(prominent: false))
                    .keyboardShortcut(.cancelAction).dialogFirstFocus().recordFrame("reset-cancel")
            } main: {
                Button { Task { await model.confirmReset() } } label: { Text(PermissionsText.resetConfirm) }
                    .buttonStyle(PillButtonStyle())
                    .disabled(p.wouldReset.isEmpty || !model.canConfirmReset)
                    .recordFrame("reset-confirm")
                    .accessibilityHint(model.canConfirmReset ? "" : "Available in a moment")
            }
        case .running(let name):
            Text(PermissionsText.resetTitle(name.shownName)).font(Typo.dialogTitle).foregroundStyle(Palette.text).accessibilityAddTraits(.isHeader)
            Text("Resetting\u{2026}").font(Typo.body).foregroundStyle(Palette.secondary)
        case .done(let r):
            Text(PermissionsText.resetDoneTitle(r.appName.shownName, allGone: r.allGone)).font(Typo.dialogTitle).foregroundStyle(Palette.text).accessibilityAddTraits(.isHeader)
                .fixedSize(horizontal: false, vertical: true)
            VStack(alignment: .leading, spacing: Gap.xs) {
                ForEach(Array(r.lines.enumerated()), id: \.offset) { i, l in
                    let worked = r.worked.indices.contains(i) ? r.worked[i] : nil
                    ReasonLine(text: l.shownName, tier: worked == true ? .done : worked == false ? .failed : .note)
                }
                ForEach(r.stillThere) { s in
                    PaneButton(pane: s.pane.isEmpty ? "privacy" : s.pane, about: s.plain.shownName, frameName: "reset-pane:\(s.service)")
                }
            }
            .dialogWell()
            HStack { Spacer(); Button("Done") { model.closeResult() }.buttonStyle(PillButtonStyle())
                .keyboardShortcut(.cancelAction).dialogFirstFocus().recordFrame("reset-done") }
        case .failed(let name, let text):
            Text(PermissionsText.resetTitle(name.shownName)).font(Typo.dialogTitle).foregroundStyle(Palette.text).accessibilityAddTraits(.isHeader)
            Banner(kind: .bad, text: text)
            HStack {
                Spacer()
                Button("Close") { model.closeResult() }.buttonStyle(PillButtonStyle(prominent: false))
                    .keyboardShortcut(.cancelAction).dialogFirstFocus().recordFrame("reset-close")
                // The words ask for a new reading, so its button is here.
                if text.contains("Refresh") {
                    Button("Refresh") { model.closeResult(); Task { await model.refresh() } }
                        .buttonStyle(PillButtonStyle()).recordFrame("reset-refresh")
                }
            }
        }
    }
}
