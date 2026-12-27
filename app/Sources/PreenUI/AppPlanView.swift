import SwiftUI
import PreenKit

/// What each app of a clean goes through, said once per app: what goes to the
/// Trash and what stays behind. Nothing runs until the person says so here.
struct AppPlanView: View {
    let model: ModuleModel
    let preview: AppPlanPreview

    var body: some View {
        // The list inside the card takes what the window leaves: at the smallest window it is shorter and scrolls.
        GeometryReader { g in card(listLimit: max(140, min(420, g.size.height - 400))) }
    }

    private func card(listLimit: CGFloat) -> some View {
        DialogOverlay(width: 680) {
            VStack(alignment: .leading, spacing: Gap.m) {
                Text(preview.sheetTitle)
                    .font(Typo.dialogTitle).foregroundStyle(Palette.text)
                    .fixedSize(horizontal: false, vertical: true)
                if let total = preview.totalsLine {
                    Text(total).font(Typo.body).foregroundStyle(Palette.text).fixedSize(horizontal: false, vertical: true)
                }
                ForEach(Array(preview.introLines.enumerated()), id: \.offset) { i, line in
                    Text(line).font(i == 0 && preview.isPermanentRun ? Typo.heading : Typo.body)
                        .foregroundStyle(i == 0 && preview.isPermanentRun ? Palette.warn : Palette.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                }
                // As tall as its content up to 420 points, and a scroller beyond that.
                HeightCap(limit: listLimit) {
                    ViewThatFits(in: .vertical) {
                        planContent
                        Scroller { planContent }
                    }
                }
                .recordFrame("plan-content")
                DialogButtons {
                    Button("Back") { model.backFromPlan() }.buttonStyle(PillButtonStyle(prominent: false)).keyboardShortcut(.cancelAction)
                        .dialogFirstFocus()
                        .recordFrame("plan-back")
                } main: {
                    Button { Task { await model.confirmPlan() } } label: { Text(actionLabel) }
                        .buttonStyle(PermanentAwareStyle(warning: preview.isPermanentRun && (preview.permanent?.count ?? 0) > 0))
                        .recordFrame("plan-confirm")
                        .disabled(!preview.canRun || !model.canConfirmPlan)
                        .accessibilityLabel(actionLabel)
                        .accessibilityHint(model.canConfirmPlan ? "" : "Available in a moment")
                }
            }
        }
        .task {
            // Run works once the confirmation has been on screen for a moment.
            try? await Task.sleep(for: .milliseconds(Int(ModuleModel.armAfter * 1000) + 20))
            model.refreshArming()
        }
    }

    private var actionLabel: String { preview.actionLabel }

    private var planContent: some View {
        VStack(alignment: .leading, spacing: Gap.s) {
            ForEach(preview.apps) { AppPlanCard(model: model, app: $0) }
            ForEach(preview.shared) { SharedPartLine(part: $0, dryRun: preview.dryRun) }
            if preview.leftoverCount > 0 {
                Text(leftoverLine)
                    .font(Typo.rowTitle).foregroundStyle(Palette.text)
                    .padding(Gap.m).frame(maxWidth: .infinity, alignment: .leading).tile()
            }
            if !preview.otherRefused.isEmpty {
                VStack(alignment: .leading, spacing: Gap.xs) {
                    Text("Left alone").font(Typo.rowFigure)
                        .foregroundStyle(Palette.text)
                    ForEach(preview.otherRefused) { StayLine(part: $0) }
                }
                .padding(Gap.m).frame(maxWidth: .infinity, alignment: .leading).tile()
            }
        }
    }

    private var leftoverLine: String {
        let n = Format.count(preview.leftoverCount, "item", "items"), b = Format.size(preview.leftoverBytes)
        let go = preview.dryRun ? "would go" : "go"
        guard preview.permanent != nil else { return "Leftovers: \(n), \(b), \(go) to the Trash" }
        let good = preview.leftoverGoodCount
        if good == 0 { return "Leftovers: \(n), \(b), \(go) to the Trash" }
        if good == preview.leftoverCount { return "Leftovers: \(n), \(b), \(preview.dryRun ? "would be " : "")deleted permanently" }
        return "Leftovers: \(n), \(b). \(Format.count(good, "item", "items")), \(Format.size(preview.leftoverGoodBytes)), \(preview.dryRun ? "would be " : "")deleted permanently, the rest to the Trash"
    }
}

/// One app in the confirmation: its line, and what stays behind.
struct AppPlanCard: View {
    let model: ModuleModel
    let app: AppPlanApp

    var body: some View {
        VStack(alignment: .leading, spacing: Gap.xs) {
            HStack(alignment: .center, spacing: Gap.m) {
                AppIcon(path: app.path, name: app.name, size: Metrics.appIcon)
                VStack(alignment: .leading, spacing: Gap.s) {
                    Text(app.headline).font(Typo.heading)
                        .foregroundStyle(Palette.text)
                        .fixedSize(horizontal: false, vertical: true)
                    if app.showsIdentity { Identity(appID: app.appID, path: app.path) }
                }
                Spacer(minLength: 0)
            }
            ForEach(app.permanentLines, id: \.self) { line in
                Text(line).font(Typo.caption).foregroundStyle(Palette.secondary).fixedSize(horizontal: false, vertical: true)
            }
            if app.mode == .staysInstalled {
                if let r = app.bundleRefusal {
                    ReasonLine(text: r.text, tier: .caution)
                }
                if app.resetPossible {
                    Text("You can go back, or reset it: only its data is removed and the app stays.")
                        .font(Typo.caption).foregroundStyle(Palette.secondary).fixedSize(horizontal: false, vertical: true)
                    Button("Reset \(app.name) Instead") { Task { await model.chooseResetAfterPlan(appKey: app.id) } }
                        .buttonStyle(ChipButtonStyle()).padding(.top, Gap.xs)
                        .accessibilityLabel("Reset \(app.name) instead")
                } else {
                    Text("No part of it can be reset either. Go back.")
                        .font(Typo.caption).foregroundStyle(Palette.secondary).fixedSize(horizontal: false, vertical: true)
                }
            } else {
                if let root = app.root { AppRootLines(root: root, appName: app.name) }
                stays
                UninstallPlanLines(model: model, app: app)
            }
        }
        .padding(Gap.m).frame(maxWidth: .infinity, alignment: .leading).tile()
        .accessibilityElement(children: .contain)
        .recordFrame("plan-card:\(app.name)")
    }

    @ViewBuilder private var stays: some View {
        if app.bundleDeclined, let t = app.declinedPermanentText {
            ReasonLine(text: t, tier: .note)
        } else if app.bundleDeclined {
            ReasonLine(text: "You left the app itself off, so it stays installed. Only the parts you selected go to the Trash. This is a reset.", tier: .note)
        } else if app.mode == .reset {
            Text("The app itself stays installed.").font(Typo.caption).foregroundStyle(Palette.secondary)
        }
        if app.refused.isEmpty && app.notSelectedCount == 0 {
            if let line = app.nothingLeftLine {
                Text(line).font(Typo.caption).foregroundStyle(Palette.secondary)
            }
        } else {
            Text("Left behind").font(Typo.captionStrong).foregroundStyle(Palette.secondary)
                .padding(.top, Gap.xs)
            ForEach(app.refused) { StayLine(part: $0) }
            if app.notSelectedCount > 0 {
                Text("\(Format.count(app.notSelectedCount, "other part", "other parts")) not selected, \(Format.size(app.notSelectedBytes))")
                    .font(Typo.caption).foregroundStyle(Palette.secondary)
            }
        }
    }
}

/// What the administrator's helper does for one app, in the one confirmation: the person's own files,
/// the app and its files as administrator, the jobs stopped first, whether Restore can put each item back, and the
/// helper's own remarks. The steps of its dry run are under "What will happen".
struct AppRootLines: View {
    let root: AppRootPart
    let appName: String
    @State private var open = false
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    /// A test hook: shows the steps open in a picture, where a click cannot open them.
    @Environment(\.rootStepsOpen) private var stepsOpenForPicture

    var body: some View {
        VStack(alignment: .leading, spacing: Gap.xs) {
            if let own = root.personLine {
                Text(own).font(Typo.caption).foregroundStyle(Palette.text).fixedSize(horizontal: false, vertical: true)
            }
            Text(root.adminLine).font(Typo.caption).foregroundStyle(Palette.text).fixedSize(horizontal: false, vertical: true)
            if let stops = root.stopsLine {
                Text(stops).font(Typo.caption).foregroundStyle(Palette.secondary).fixedSize(horizontal: false, vertical: true)
                    .padding(.leading, Gap.m)
            }
            ForEach(root.restoreLines, id: \.self) { line in
                Text(line).font(Typo.caption).foregroundStyle(Palette.secondary).fixedSize(horizontal: false, vertical: true)
                    .padding(.leading, Gap.m)
            }
            ForEach(root.notes, id: \.self) { n in
                ReasonLine(text: ResultText.sentence(fromDetail: AppText.visible(n)), tier: .note)
            }
            if !root.steps.isEmpty { steps }
        }
        .accessibilityElement(children: .contain)
        .recordFrame("plan-root:\(appName)")
    }

    private var steps: some View {
        VStack(alignment: .leading, spacing: Gap.xs) {
            Button {
                withMotion(.snappy, reduce: reduceMotion) { open.toggle() }
            } label: {
                HStack(spacing: Gap.xs) {
                    Image(systemName: "chevron.right").font(Typo.icon(.xs)).rotationEffect(.degrees(open ? 90 : 0))
                    Text(SystemText.disclosure)
                }
                .font(Typo.buttonSmall).foregroundStyle(Palette.secondary)
                .contentShape(Rectangle())
            }
            .buttonStyle(PressableStyle())
            .accessibilityValue(open || stepsOpenForPicture ? "Open" : "Closed")
            .recordFrame("plan-root-steps:\(appName)")
            if open || stepsOpenForPicture {
                VStack(alignment: .leading, spacing: Gap.xs) {
                    ForEach(root.steps.prefix(12)) { s in
                        // The path, and under it where it goes: neither is cut in the middle of the other.
                        VStack(alignment: .leading, spacing: 0) {
                            Text(s.path.shownPath).font(Typo.path).foregroundStyle(Palette.secondary)
                                .lineLimit(1).truncationMode(.middle)
                            if !s.to.isEmpty {
                                Text("\u{2192}  \(s.to.shownPath)").font(Typo.path).foregroundStyle(Palette.secondary)
                                    .lineLimit(1).truncationMode(.middle).padding(.leading, Gap.s)
                            }
                        }
                        .frame(maxWidth: .infinity, alignment: .leading)
                    }
                    if root.steps.count > 12 {
                        Text("and \(root.steps.count - 12) more").font(Typo.caption).foregroundStyle(Palette.secondary)
                    }
                }
                .padding(.leading, Gap.m)
            }
        }
        .padding(.top, Gap.xs)
    }
}

/// The id and path of an app, shown when two apps have the same name.
struct Identity: View {
    let appID: String
    let path: String
    var body: some View {
        VStack(alignment: .leading, spacing: 1) {
            Text(appID.isEmpty ? "No app ID" : appID).font(Typo.path)
                .foregroundStyle(Palette.secondary)
            Text(path.shownPath).font(Typo.path).foregroundStyle(Palette.secondary)
                .lineLimit(1).truncationMode(.middle)
        }
    }
}

/// A ticked part that several apps claim, on a line of its own.
struct SharedPartLine: View {
    let part: SharedPart
    var dryRun = false
    var body: some View {
        VStack(alignment: .leading, spacing: Gap.xs) {
            Text(part.label.shownName).font(Typo.rowFigure).foregroundStyle(Palette.text)
            Text("\(part.part), \(Format.size(part.bytes))").font(Typo.caption).foregroundStyle(Palette.secondary)
            Text(part.path.shownPath).font(Typo.path).textSelection(.enabled).foregroundStyle(Palette.secondary)
                .lineLimit(1).truncationMode(.middle)
            if let r = part.refusal {
                ReasonLine(text: r.text, tier: .note)
            } else if part.accepted {
                Text(dryRun ? "Would go to the Trash." : "Goes to the Trash.").font(Typo.caption).foregroundStyle(Palette.secondary)
            }
        }
        .padding(Gap.m).frame(maxWidth: .infinity, alignment: .leading).tile()
    }
}

/// A part that stays, with the path and the reason in words.
struct StayLine: View {
    let part: StayPart
    /// True on the result screen, where the card tells the cause once and the part gets the short reason.
    var short = false
    var body: some View {
        VStack(alignment: .leading, spacing: 1) {
            Text(part.part).font(Typo.buttonSmall).foregroundStyle(Palette.text)
            Text(part.path.shownPath).font(Typo.path).textSelection(.enabled).foregroundStyle(Palette.secondary)
                .lineLimit(1).truncationMode(.middle)
            ReasonLine(text: short ? part.resultText : part.text, tier: .note)
        }
    }
}

/// What a run did for each app: uninstalled, reset, or not uninstalled with
/// the files that are in the Trash and the reason.
struct AppOutcomesView: View {
    let apps: [AppOutcome]
    var body: some View {
        VStack(alignment: .leading, spacing: Gap.s) {
            SectionTitle(title: "Apps", count: apps.count)
            ForEach(apps) { a in
                VStack(alignment: .leading, spacing: Gap.xs) {
                    HStack(alignment: .center, spacing: Gap.m) {
                        AppIcon(path: a.path, name: a.name, size: Metrics.appIconSmall)
                        VStack(alignment: .leading, spacing: 2) {
                            HStack(alignment: .firstTextBaseline, spacing: Gap.tight) {
                                Image(systemName: a.done ? "checkmark.circle" : (a.isUnknown ? "questionmark.circle" : (a.quiet ? "info.circle" : "exclamationmark.triangle")))
                                    .font(Typo.body).foregroundStyle(a.done ? Palette.good : (a.isUnknown || a.quiet ? Palette.secondary : Palette.warn))
                                    .accessibilityHidden(true)
                                Text(a.headline).font(Typo.rowTitle)
                                    .foregroundStyle(a.done ? Palette.good : Palette.text)
                                    .fixedSize(horizontal: false, vertical: true)
                            }
                            if a.showsIdentity { Identity(appID: a.appID, path: a.path) }
                        }
                        Spacer(minLength: 0)
                    }
                    if a.byAdministrator {
                        StatusChip(text: "Administrator", symbol: "person.badge.key", tint: Palette.secondary)
                    }
                    // The cause, once: the engine's own sentence when it sent one, else the sentence of the reason.
                    if !a.cause.isEmpty {
                        ReasonLine(text: a.cause, tier: a.quiet ? .note : .caution)
                    }
                    // What stayed on this Mac after the app was uninstalled, once, as a quiet list.
                    if !a.leftOnMac.isEmpty {
                        Text("Left on this Mac").font(Typo.captionStrong).foregroundStyle(Palette.secondary)
                        ForEach(a.leftOnMac, id: \.self) { p in
                            Text(p.shownPath).font(Typo.path).textSelection(.enabled).foregroundStyle(Palette.secondary)
                                .lineLimit(1).truncationMode(.middle)
                        }
                    }
                    // What was done anyway: the state of its files and the jobs that were stopped.
                    if !a.afterLine.isEmpty {
                        ReasonLine(text: a.afterLine, tier: .note)
                    }
                    if let key = a.paneKey {
                        Button(a.paneTitle) { PrivacySettings.open(key) }
                            .buttonStyle(ChipButtonStyle())
                            .recordFrame("done-app-pane:\(a.name)")
                            .accessibilityLabel("\(a.paneTitle) in System Settings")
                    }
                    ForEach(a.lines) { l in OutcomeLineView(appName: a.name, line: l) }
                    if !a.stays.isEmpty || a.notSelectedCount > 0 {
                        Text("Left behind").font(Typo.captionStrong).foregroundStyle(Palette.secondary)
                        ForEach(a.stays) { StayLine(part: $0, short: true) }
                        if a.notSelectedCount > 0 {
                            Text("\(Format.count(a.notSelectedCount, "other part", "other parts")) not selected, \(Format.size(a.notSelectedBytes))")
                                .font(Typo.caption).foregroundStyle(Palette.secondary)
                        }
                    }
                }
                .padding(Gap.m).frame(maxWidth: .infinity, alignment: .leading).tile()
            }
        }
    }
}

/// What the confirmation says about an app that is open, its login items and
/// its permissions, with the tick that turns the permissions part off, and the
/// pages of System Settings for what Preen leaves to the person.
struct UninstallPlanLines: View {
    let model: ModuleModel
    let app: AppPlanApp
    var body: some View {
        if app.settingsTickable || !app.planLines.isEmpty {
            VStack(alignment: .leading, spacing: Gap.xs) {
                if app.settingsTickable {
                    HStack(alignment: .center, spacing: Gap.s) {
                        TickButton(state: app.settingsOn ? .on : .off, label: "\(UninstallText.settingsTick) of \(app.name)",
                                   value: app.settingsOn ? "On" : "Off") {
                            Task { await model.setSettings(!app.settingsOn, appKey: app.id) }
                        }
                        .recordFrame("settings-tick:\(app.name)")
                        VStack(alignment: .leading, spacing: 1) {
                            Text(UninstallText.settingsTick).font(Typo.bodyMedium).foregroundStyle(Palette.text)
                            Text(UninstallText.settingsTickDetail).font(Typo.caption).foregroundStyle(Palette.secondary)
                        }
                    }
                    .padding(.top, Gap.xs)
                }
                ForEach(app.planLines) { l in ReasonLine(text: l.text, tier: l.tier == .warn ? .caution : .note) }
                if !app.leftPanes.isEmpty {
                    Text(UninstallText.leftHelp).font(Typo.small).foregroundStyle(Palette.tertiary)
                    FlowLayout(spacing: Gap.s, lineSpacing: Gap.s) {
                        ForEach(Array(app.leftPanes.enumerated()), id: \.offset) { i, l in
                            Button("Open \(l.plain.shownName)") { PrivacySettings.open(l.pane.isEmpty ? "privacy" : l.pane) }
                                .buttonStyle(ChipButtonStyle())
                                .recordFrame("plan-pane:\(app.name):\(i)")
                                .accessibilityLabel("Open \(l.plain.shownName) in System Settings")
                        }
                    }
                }
            }
        }
    }
}

/// One line of what a run did about an app's quit, login items or permissions,
/// with a button to the page of System Settings when the line has one.
struct OutcomeLineView: View {
    let appName: String
    let line: UninstallLine
    var body: some View {
        HStack(alignment: .firstTextBaseline, spacing: Gap.s) {
            Image(systemName: symbol).font(Typo.icon(.s)).foregroundStyle(tint).accessibilityHidden(true)
            Text(line.text).font(Typo.caption).foregroundStyle(Palette.text).fixedSize(horizontal: false, vertical: true)
            Spacer(minLength: Gap.s)
            if let pane = line.pane {
                PaneButton(pane: pane, about: appName, frameName: "done-pane:\(line.id)")
            }
        }
        .accessibilityElement(children: .combine)
    }
    private var symbol: String {
        switch line.tier { case .good: "checkmark.circle"; case .warn: "exclamationmark.triangle"; case .note: "info.circle" }
    }
    private var tint: Color {
        switch line.tier { case .good: Palette.good; case .warn: Palette.warn; case .note: Palette.secondary }
    }
}

/// Offers its one child at most `limit` points of height and takes the size the
/// child answers with. (`frame(maxHeight:)` would take the whole limit.)
struct HeightCap: Layout {
    var limit: CGFloat
    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        guard let child = subviews.first else { return .zero }
        return child.sizeThatFits(ProposedViewSize(width: proposal.width, height: min(proposal.height ?? limit, limit)))
    }
    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        subviews.first?.place(at: bounds.origin, anchor: .topLeading, proposal: ProposedViewSize(width: bounds.width, height: bounds.height))
    }
}
