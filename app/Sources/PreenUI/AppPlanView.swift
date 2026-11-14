import SwiftUI
import PreenKit

/// What each app of a clean goes through, said once per app: what goes to the
/// Trash and what stays behind. Nothing runs until the person says so here.
struct AppPlanView: View {
    let model: ModuleModel
    let preview: AppPlanPreview

    var body: some View {
        ZStack {
            Palette.scrim.contentShape(Rectangle()).onTapGesture {}
            VStack(alignment: .leading, spacing: Gap.m) {
                Text(preview.canRun ? "Move these to the Trash?" : "Some apps would stay installed")
                    .font(.system(size: 22, weight: .semibold, design: .rounded)).foregroundStyle(Palette.text)
                Text(intro).font(.system(size: 13)).foregroundStyle(Palette.secondary)
                    .fixedSize(horizontal: false, vertical: true)
                Scroller {
                    VStack(alignment: .leading, spacing: Gap.s) {
                        ForEach(preview.apps) { AppPlanCard(model: model, app: $0) }
                        ForEach(preview.shared) { SharedPartLine(part: $0) }
                        if preview.leftoverCount > 0 {
                            Text("Leftovers and other items: \(Format.count(preview.leftoverCount, "item", "items")), \(Format.size(preview.leftoverBytes)), to the Trash")
                                .font(.system(size: 14, weight: .semibold, design: .rounded)).foregroundStyle(Palette.text)
                                .padding(Gap.m).frame(maxWidth: .infinity, alignment: .leading).tile()
                        }
                        if !preview.otherRefused.isEmpty {
                            VStack(alignment: .leading, spacing: Gap.xs) {
                                Text("Not accepted").font(.system(size: 14, weight: .semibold, design: .rounded))
                                    .foregroundStyle(Palette.text)
                                ForEach(preview.otherRefused) { StayLine(part: $0) }
                            }
                            .padding(Gap.m).frame(maxWidth: .infinity, alignment: .leading).tile()
                        }
                    }
                }
                .frame(maxHeight: 420)
                if !preview.canRun {
                    Banner(kind: .warning, text: "Nothing runs while an app would stay installed. Choose Reset for it, or go back. Its data is never moved as if the app were uninstalled.")
                }
                HStack(spacing: Gap.s) {
                    Button("Back") { model.backFromPlan() }.buttonStyle(ChipButtonStyle()).keyboardShortcut(.cancelAction)
                    Spacer()
                    Button { Task { await model.confirmPlan() } } label: { Text(actionLabel) }
                        .buttonStyle(PillButtonStyle())
                        .disabled(!preview.canRun || !model.canConfirmPlan)
                        .accessibilityLabel(actionLabel)
                }
            }
            .padding(Gap.l)
            .frame(width: 680)
            .background(RoundedRectangle(cornerRadius: Radius.tile, style: .continuous).fill(Palette.sidebarFallback))
            .overlay(RoundedRectangle(cornerRadius: Radius.tile, style: .continuous)
                .strokeBorder(Palette.tileStroke, lineWidth: 1))
            .accessibilityElement(children: .contain)
            .accessibilityAddTraits(.isModal)
        }
        .task {
            // Run works once the confirmation has been on screen for a moment.
            try? await Task.sleep(for: .milliseconds(Int(ModuleModel.armAfter * 1000) + 20))
            model.refreshArming()
        }
    }

    private var intro: String {
        preview.dryRun
            ? "Dry run: nothing will be moved. This is what a real clean would do. Everything goes to the Trash, never deleted."
            : "Everything goes to the Trash, so you can put it back from there."
    }

    private var actionLabel: String {
        if preview.dryRun { return "Run the dry run" }
        return "Move \(Format.count(preview.totalCount, "item", "items")) (\(Format.size(preview.totalBytes))) to the Trash"
    }
}

/// One app in the confirmation: its line, and what stays behind.
struct AppPlanCard: View {
    let model: ModuleModel
    let app: AppPlanApp

    var body: some View {
        VStack(alignment: .leading, spacing: Gap.xs) {
            Text(app.headline).font(.system(size: 15, weight: .semibold, design: .rounded))
                .foregroundStyle(app.mode == .staysInstalled ? Palette.warn : Palette.text)
                .fixedSize(horizontal: false, vertical: true)
            if app.showsIdentity { Identity(appID: app.appID, path: app.path) }
            if app.mode == .staysInstalled {
                if let r = app.bundleRefusal {
                    Text(r.text).font(.system(size: 12)).foregroundStyle(Palette.warn)
                        .fixedSize(horizontal: false, vertical: true)
                }
                if app.resetPossible {
                    Text("Nothing of it runs as an uninstall. You can go back, or reset it: only its data goes to the Trash and the app stays.")
                        .font(.system(size: 12)).foregroundStyle(Palette.secondary).fixedSize(horizontal: false, vertical: true)
                    Button("Reset \(app.name) instead") { Task { await model.chooseResetAfterPlan(appKey: app.id) } }
                        .buttonStyle(ChipButtonStyle()).padding(.top, Gap.xs)
                        .accessibilityLabel("Reset \(app.name) instead")
                } else {
                    Text("Nothing of it runs as an uninstall, and no part of it would be accepted for a reset. Go back.")
                        .font(.system(size: 12)).foregroundStyle(Palette.secondary).fixedSize(horizontal: false, vertical: true)
                }
            } else {
                stays
            }
        }
        .padding(Gap.m).frame(maxWidth: .infinity, alignment: .leading).tile()
        .accessibilityElement(children: .contain)
    }

    @ViewBuilder private var stays: some View {
        if app.bundleDeclined {
            Text("You said no to moving the app itself, so it stays installed. Only the parts you ticked go to the Trash, which is a reset.")
                .font(.system(size: 12, weight: .medium)).foregroundStyle(Palette.warn)
                .fixedSize(horizontal: false, vertical: true)
        } else if app.mode == .reset {
            Text("The app itself stays installed.").font(.system(size: 12)).foregroundStyle(Palette.secondary)
        }
        if app.refused.isEmpty && app.notSelectedCount == 0 {
            if app.mode == .uninstall {
                Text("Nothing else Preen found for it stays behind.").font(.system(size: 12)).foregroundStyle(Palette.secondary)
            }
        } else {
            Text("Stays behind").font(.system(size: 12, weight: .semibold)).foregroundStyle(Palette.secondary)
                .padding(.top, Gap.xs)
            ForEach(app.refused) { StayLine(part: $0) }
            if app.notSelectedCount > 0 {
                Text("\(Format.count(app.notSelectedCount, "other part", "other parts")) not selected, \(Format.size(app.notSelectedBytes))")
                    .font(.system(size: 12)).foregroundStyle(Palette.secondary)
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
            Text(appID.isEmpty ? "No bundle id" : appID).font(.system(size: 11, design: .monospaced))
                .foregroundStyle(Palette.secondary)
            Text(path).font(.system(size: 11, design: .monospaced)).foregroundStyle(Palette.secondary)
                .lineLimit(1).truncationMode(.middle)
        }
    }
}

/// A ticked part that several apps claim, on a line of its own.
struct SharedPartLine: View {
    let part: SharedPart
    var body: some View {
        VStack(alignment: .leading, spacing: Gap.xs) {
            Text(part.label).font(.system(size: 14, weight: .semibold, design: .rounded)).foregroundStyle(Palette.text)
            Text("\(part.part), \(Format.size(part.bytes))").font(.system(size: 12)).foregroundStyle(Palette.secondary)
            Text(part.path).font(.system(size: 11, design: .monospaced)).foregroundStyle(Palette.secondary)
                .lineLimit(1).truncationMode(.middle)
            if let r = part.refusal {
                Text(r.text).font(.system(size: 12)).foregroundStyle(Palette.warn).fixedSize(horizontal: false, vertical: true)
            } else if part.accepted {
                Text("Goes to the Trash.").font(.system(size: 12)).foregroundStyle(Palette.secondary)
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
            Text(part.part).font(.system(size: 12, weight: .medium)).foregroundStyle(Palette.text)
            Text(part.path).font(.system(size: 11, design: .monospaced)).foregroundStyle(Palette.secondary)
                .lineLimit(1).truncationMode(.middle)
            Text(part.text).font(.system(size: 12)).foregroundStyle(Palette.warn).fixedSize(horizontal: false, vertical: true)
        }
    }
}

/// What a run did for each app: uninstalled, reset, or not uninstalled with
/// the files that are in the Trash and the reason.
struct AppOutcomesView: View {
    let apps: [AppOutcome]
    var body: some View {
        VStack(alignment: .leading, spacing: Gap.s) {
            Text("Apps").font(.system(size: 16, weight: .semibold, design: .rounded)).foregroundStyle(Palette.text)
            ForEach(apps) { a in
                VStack(alignment: .leading, spacing: Gap.xs) {
                    Text(a.headline).font(.system(size: 14, weight: .semibold, design: .rounded))
                        .foregroundStyle(a.done ? Palette.good : Palette.warn)
                        .fixedSize(horizontal: false, vertical: true)
                    if a.showsIdentity { Identity(appID: a.appID, path: a.path) }
                    if !a.done && !a.reasonText.isEmpty {
                        Text(a.reasonText).font(.system(size: 12)).foregroundStyle(Palette.warn)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                    if !a.stays.isEmpty || a.notSelectedCount > 0 {
                        Text("Stays behind").font(.system(size: 12, weight: .semibold)).foregroundStyle(Palette.secondary)
                        ForEach(a.stays) { StayLine(part: $0) }
                        if a.notSelectedCount > 0 {
                            Text("\(Format.count(a.notSelectedCount, "other part", "other parts")) not selected, \(Format.size(a.notSelectedBytes))")
                                .font(.system(size: 12)).foregroundStyle(Palette.secondary)
                        }
                    }
                }
                .padding(Gap.m).frame(maxWidth: .infinity, alignment: .leading).tile()
            }
        }
    }
}
