import SwiftUI
import PreenKit

/// What each app of a clean goes through, said once per app: what goes to the
/// Trash and what stays behind. Nothing runs until the person says so here.
struct AppPlanView: View {
    let model: ModuleModel
    let preview: AppPlanPreview

    var body: some View {
        DialogOverlay(width: 680) {
            VStack(alignment: .leading, spacing: Gap.m) {
                Text(preview.sheetTitle)
                    .font(Typo.dialogTitle).foregroundStyle(Palette.text)
                    .fixedSize(horizontal: false, vertical: true)
                ForEach(Array(preview.introLines.enumerated()), id: \.offset) { i, line in
                    Text(line).font(i == 0 && preview.isPermanentRun ? Typo.heading : Typo.body)
                        .foregroundStyle(i == 0 && preview.isPermanentRun ? Palette.warn : Palette.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                }
                Scroller {
                    VStack(alignment: .leading, spacing: Gap.s) {
                        ForEach(preview.apps) { AppPlanCard(model: model, app: $0) }
                        ForEach(preview.shared) { SharedPartLine(part: $0) }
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
                .frame(maxHeight: 420)
                HStack(spacing: Gap.s) {
                    Button("Back") { model.backFromPlan() }.buttonStyle(PillButtonStyle(prominent: false)).keyboardShortcut(.cancelAction)
                        .dialogFirstFocus()
                        .recordFrame("plan-back")
                    Spacer()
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

    private var leftoverLine: String {
        let n = Format.count(preview.leftoverCount, "item", "items"), b = Format.size(preview.leftoverBytes)
        guard preview.permanent != nil else { return "Leftovers: \(n), \(b), go to the Trash" }
        let good = preview.leftoverGoodCount
        if good == 0 { return "Leftovers: \(n), \(b), go to the Trash" }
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
                VStack(alignment: .leading, spacing: 2) {
                    Text(app.headline).font(Typo.heading)
                        .foregroundStyle(app.mode == .staysInstalled ? Palette.warn : Palette.text)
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
                stays
            }
        }
        .padding(Gap.m).frame(maxWidth: .infinity, alignment: .leading).tile()
        .accessibilityElement(children: .contain)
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
            if app.mode == .uninstall {
                Text("Nothing of it is left.").font(Typo.caption).foregroundStyle(Palette.secondary)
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
    var body: some View {
        VStack(alignment: .leading, spacing: Gap.xs) {
            Text(part.label.shownName).font(Typo.rowFigure).foregroundStyle(Palette.text)
            Text("\(part.part), \(Format.size(part.bytes))").font(Typo.caption).foregroundStyle(Palette.secondary)
            Text(part.path.shownPath).font(Typo.path).textSelection(.enabled).foregroundStyle(Palette.secondary)
                .lineLimit(1).truncationMode(.middle)
            if let r = part.refusal {
                ReasonLine(text: r.text, tier: .note)
            } else if part.accepted {
                Text("Goes to the Trash.").font(Typo.caption).foregroundStyle(Palette.secondary)
            }
        }
        .padding(Gap.m).frame(maxWidth: .infinity, alignment: .leading).tile()
    }
}

/// A part that stays, with the path and the reason in words.
struct StayLine: View {
    let part: StayPart
    var body: some View {
        VStack(alignment: .leading, spacing: 1) {
            Text(part.part).font(Typo.buttonSmall).foregroundStyle(Palette.text)
            Text(part.path.shownPath).font(Typo.path).textSelection(.enabled).foregroundStyle(Palette.secondary)
                .lineLimit(1).truncationMode(.middle)
            ReasonLine(text: part.text, tier: .note)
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
                                Image(systemName: a.done ? "checkmark.circle.fill" : "exclamationmark.triangle.fill")
                                    .font(Typo.body).foregroundStyle(a.done ? Palette.good : Palette.warn)
                                    .accessibilityHidden(true)
                                Text(a.headline).font(Typo.rowTitle)
                                    .foregroundStyle(a.done ? Palette.good : Palette.warn)
                                    .fixedSize(horizontal: false, vertical: true)
                            }
                            if a.showsIdentity { Identity(appID: a.appID, path: a.path) }
                        }
                        Spacer(minLength: 0)
                    }
                    if !a.done && !a.reasonText.isEmpty {
                        ReasonLine(text: a.reasonText)
                    }
                    if !a.stays.isEmpty || a.notSelectedCount > 0 {
                        Text("Left behind").font(Typo.captionStrong).foregroundStyle(Palette.secondary)
                        ForEach(a.stays) { StayLine(part: $0) }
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
