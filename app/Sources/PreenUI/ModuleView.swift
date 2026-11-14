import SwiftUI
import PreenKit

/// Shows the screen for the module's state. It holds no decisions: every
/// choice is made by `ModuleModel`.
struct ModuleView: View {
    let model: ModuleModel

    var body: some View {
        ZStack {
            screen
                .disabled(model.currentConfirmation != nil)
            if let c = model.currentConfirmation {
                ConfirmationOverlay(model: model, confirmation: c).id(c.itemID)
            }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
    }

    @ViewBuilder private var screen: some View {
        switch model.state {
        case .start:
            StartView(model: model)
        case .scanning(let items, let bytes):
            ScanningView(model: model, items: items, bytes: bytes)
        case .results:
            ResultsView(model: model)
        case .review(let group):
            ReviewView(model: model, groupID: group)
        case .running(let done, let total, let current, let dryRun):
            RunningView(model: model, done: done, total: total, current: current, dryRun: dryRun)
        case .done(let report):
            DoneView(model: model, report: report)
        case .needsNewScan:
            MessageView(model: model, kind: .needsNewScan)
        case .failed(let message, let tail):
            MessageView(model: model, kind: .failed(message: message, tail: tail))
        case .interrupted(let message, let tail, let outcomes, let dryRun):
            MessageView(model: model, kind: .interrupted(message: message, tail: tail, outcomes: outcomes, dryRun: dryRun))
        }
    }
}

struct StartView: View {
    let model: ModuleModel
    var body: some View {
        VStack(spacing: Gap.l) {
            Spacer(minLength: 0)
            Illustration()
            VStack(spacing: Gap.s) {
                Text(model.title).font(.system(size: 36, weight: .semibold, design: .rounded))
                    .foregroundStyle(Palette.text)
                if !model.summary.isEmpty {
                    Text(model.summary).font(.system(size: 17, design: .rounded)).foregroundStyle(Palette.secondary)
                        .multilineTextAlignment(.center).frame(maxWidth: 460)
                }
            }
            Button { Task { await model.scan() } } label: {
                Text("Scan").font(.system(size: 24, weight: .semibold, design: .rounded))
                    .foregroundStyle(Palette.text)
                    .frame(width: Metrics.scanButton, height: Metrics.scanButton)
                    .background(Circle().fill(Palette.accent))
                    .overlay(Circle().strokeBorder(Palette.text.opacity(0.35), lineWidth: 2))
                    .shadow(color: Palette.pink.opacity(0.5), radius: 24)
            }
            .buttonStyle(.plain)
            .keyboardShortcut(.defaultAction)
            .accessibilityLabel("Scan")
            VStack(spacing: Gap.xs) {
                DryRunSwitch(model: model)
                if model.dryRun {
                    Text("Dry run is on. Nothing is removed until you turn it off.")
                        .font(.system(size: 12)).foregroundStyle(Palette.secondary)
                }
            }
            Spacer(minLength: 0)
        }
        .padding(Gap.xl)
        .frame(maxWidth: .infinity, maxHeight: .infinity)
    }
}

struct ScanningView: View {
    let model: ModuleModel
    let items: Int
    let bytes: Int64
    var body: some View {
        VStack(spacing: Gap.l) {
            Spacer(minLength: 0)
            Spinner()
            Text("Scanning").font(.system(size: 30, weight: .semibold, design: .rounded)).foregroundStyle(Palette.text)
            VStack(spacing: Gap.xs) {
                Text(Format.size(bytes)).font(.system(size: 54, weight: .bold, design: .rounded))
                    .foregroundStyle(Palette.text).monospacedDigit()
                Text(Format.count(items, "item found", "items found"))
                    .font(.system(size: 16, design: .rounded)).foregroundStyle(Palette.secondary).monospacedDigit()
            }
            if model.scanLooksStalled {
                Text("macOS may be asking for permission in a separate window. Answer it to go on, or give Preen Full Disk Access so it does not ask.")
                    .font(.system(size: 14, design: .rounded)).foregroundStyle(Palette.warn)
                    .multilineTextAlignment(.center).frame(maxWidth: 440)
            }
            Button("Stop") { Task { await model.cancel() } }.buttonStyle(PillButtonStyle(prominent: false))
                .keyboardShortcut(.cancelAction)
            Spacer(minLength: 0)
        }
        .padding(Gap.xl)
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .task {
            // Once a second the model compares the clock with the last event.
            while !Task.isCancelled {
                model.refreshStall()
                try? await Task.sleep(for: .seconds(1))
            }
        }
    }
}

struct RunningView: View {
    let model: ModuleModel
    let done: Int
    let total: Int
    let current: String
    /// The value carried by the state, never `model.dryRun`.
    let dryRun: Bool
    var body: some View {
        VStack(spacing: Gap.l) {
            Spacer(minLength: 0)
            Text(dryRun ? "Dry run in progress" : "Cleaning").font(.system(size: 30, weight: .semibold, design: .rounded))
                .foregroundStyle(Palette.text)
            if dryRun {
                Text("Nothing is being removed.").font(.system(size: 15, design: .rounded)).foregroundStyle(Palette.secondary)
            }
            VStack(spacing: Gap.s) {
                ProgressBar(fraction: total == 0 ? 0 : Double(done) / Double(total)).frame(maxWidth: 480)
                Text("\(done) of \(total)").font(.system(size: 15, design: .rounded)).foregroundStyle(Palette.text)
                    .monospacedDigit()
                Text(current.isEmpty ? " " : current).font(.system(size: 12, design: .monospaced))
                    .foregroundStyle(Palette.secondary).lineLimit(1).truncationMode(.middle).frame(maxWidth: 560)
            }
            Button("Stop after this item") { Task { await model.cancel() } }
                .buttonStyle(PillButtonStyle(prominent: false))
            Spacer(minLength: 0)
        }
        .padding(Gap.xl)
        .frame(maxWidth: .infinity, maxHeight: .infinity)
    }
}

/// The question about one never-auto item. A modal card over the window.
struct ConfirmationOverlay: View {
    let model: ModuleModel
    let confirmation: Confirmation

    /// What a yes does to this item. Never-auto and review items go to the
    /// Trash; only safe items are deleted (design section 7).
    private var toTrash: Bool {
        guard let item = model.items.first(where: { $0.id == confirmation.itemID }) else { return true }
        return item.risk != "safe" || item.remove == "trash"
    }

    private var title: String {
        if model.dryRun { return "Include this item in the dry run?" }
        return toTrash ? "Move this item to the Trash?" : "Delete this item?"
    }

    private var detail: String {
        if model.dryRun {
            return toTrash ? "Nothing will be moved. A real clean would move it to the Trash, only if you say yes."
                           : "Nothing will be removed. A real clean would delete it, only if you say yes."
        }
        return toTrash ? "It will be moved to the Trash. You can put it back from there."
                       : "It will be deleted and cannot be put back."
    }

    var body: some View {
        ZStack {
            Palette.scrim.contentShape(Rectangle()).onTapGesture {}
            VStack(alignment: .leading, spacing: Gap.m) {
                Text(title)
                    .font(.system(size: 20, weight: .semibold, design: .rounded)).foregroundStyle(Palette.text)
                VStack(alignment: .leading, spacing: Gap.xs) {
                    Text(confirmation.title.isEmpty ? Format.name(confirmation.path) : confirmation.title)
                        .font(.system(size: 16, weight: .medium, design: .rounded)).foregroundStyle(Palette.text)
                    Text(confirmation.path).font(.system(size: 12, design: .monospaced))
                        .foregroundStyle(Palette.secondary).textSelection(.enabled)
                    Text(Format.size(confirmation.size)).font(.system(size: 14, design: .rounded))
                        .foregroundStyle(Palette.text)
                }
                Text(detail)
                    .font(.system(size: 13)).foregroundStyle(Palette.secondary)
                HStack(spacing: Gap.s) {
                    Button("Cancel all") { model.cancelConfirmations() }
                        .buttonStyle(ChipButtonStyle()).keyboardShortcut(.cancelAction)
                    Spacer()
                    Button("No") { Task { await model.answerConfirmation(itemID: confirmation.itemID, yes: false) } }
                        .buttonStyle(PillButtonStyle(prominent: false)).keyboardShortcut(.defaultAction)
                    Button("Yes") { Task { await model.answerConfirmation(itemID: confirmation.itemID, yes: true) } }
                        .buttonStyle(PillButtonStyle())
                        .disabled(!model.canAnswerYes)
                }
            }
            .padding(Gap.l)
            .frame(width: 520)
            .background(RoundedRectangle(cornerRadius: Radius.tile, style: .continuous).fill(Palette.sidebarFallback))
            .overlay(RoundedRectangle(cornerRadius: Radius.tile, style: .continuous)
                .strokeBorder(Palette.tileStroke, lineWidth: 1))
            .accessibilityElement(children: .contain)
            .accessibilityAddTraits(.isModal)
        }
        .task {
            // Yes works once the question has been on screen for a moment.
            try? await Task.sleep(for: .milliseconds(Int(ModuleModel.armAfter * 1000) + 20))
            model.refreshArming()
        }
    }
}
