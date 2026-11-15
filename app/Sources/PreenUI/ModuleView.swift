import AppKit
import SwiftUI
import PreenKit

/// Shows the screen for the module's state. It holds no decisions: every
/// choice is made by `ModuleModel`.
struct ModuleView: View {
    let model: ModuleModel
    /// Set by the window when the Overview exists: the line above a screen
    /// that shows the Overview's scan leads back to it.
    var backToOverview: (() -> Void)? = nil
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    /// Which screen the module is on. A change of it fades one screen into the
    /// next; a change inside a screen (the items found so far, the group being
    /// reviewed, a question over the results) does not.
    private var phase: String {
        switch model.state {
        case .start: "start"
        case .scanning: "scanning"
        case .results, .confirmPermanent: "results"
        case .review, .confirmPlan: "review"
        case .running: "running"
        case .done: "done"
        case .needsNewScan, .failed, .interrupted: "message"
        }
    }

    /// The "From the Overview scan" line sits over the screens that show the scan, not over a run or a report.
    private var showsFromLine: Bool {
        switch model.state {
        case .results, .review, .confirmPlan, .confirmPermanent: true
        default: false
        }
    }

    private var screenTransition: AnyTransition {
        reduceMotion ? .opacity : .opacity.combined(with: .scale(scale: Motion.screenScale))
    }

    /// A dialog fades out when it is answered; its entrance is its own.
    private var dialogExit: AnyTransition { .asymmetric(insertion: .identity, removal: .opacity) }

    var body: some View {
        ZStack {
            screen
                .fromOverviewLine(model.fromOverviewLine, show: showsFromLine, back: backToOverview)
                .id(phase)
                .transition(screenTransition)
                .disabled(model.currentConfirmation != nil || model.cleanPrompt != nil)
            if let c = model.currentConfirmation {
                ConfirmationOverlay(model: model, confirmation: c).id(c.itemID).transition(dialogExit)
            }
            if let p = model.cleanPrompt {
                CleanPromptView(model: model, prompt: p).transition(dialogExit)
            }
        }
        .animation(reduceMotion ? Motion.fade : Motion.screen, value: phase)
        .animation(reduceMotion ? Motion.fade : Motion.dialogOut, value: model.currentConfirmation?.itemID)
        .animation(reduceMotion ? Motion.fade : Motion.dialogOut, value: model.cleanPrompt != nil)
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
            if model.isApplications {
                AppsReviewView(model: model)
            } else {
                ReviewView(model: model, groupID: group)
            }
        case .confirmPlan(let preview):
            ZStack {
                AppsReviewView(model: model).disabled(true)
                AppPlanView(model: model, preview: preview)
            }
        case .confirmPermanent(let preview):
            ZStack {
                ResultsView(model: model).disabled(true)
                PermanentSheetView(model: model, preview: preview)
            }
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
        if model.hasSearchFolders {
            // Room for the folder list: a smaller picture, and the whole
            // screen scrolls when the window is short.
            Scroller { content(compact: true) }
                .task { await model.loadSearchFolders() }
        } else {
            content(compact: false)
        }
    }

    private func content(compact: Bool) -> some View {
        VStack(spacing: compact ? Gap.m : Gap.l) {
            Spacer(minLength: 0)
            if compact {
                ModuleArt(moduleID: model.id).scaleEffect(0.6).frame(width: 156, height: 120)
            } else {
                ModuleArt(moduleID: model.id)
            }
            VStack(spacing: Gap.s) {
                Text(ModuleNames.name(for: model.id, fallback: model.title)).font(Typo.display).foregroundStyle(Palette.text)
                if !model.summary.isEmpty {
                    Text(model.summary).font(Typo.lead).foregroundStyle(Palette.secondary)
                        .multilineTextAlignment(.center).frame(maxWidth: 460)
                }
            }
            if compact { SearchFoldersPanel(model: model) }
            Button { Task { await model.scan() } } label: {
                Text("Scan").font(Typo.scan)
                    .foregroundStyle(Palette.text)
                    .frame(width: Metrics.scanButton, height: Metrics.scanButton)
            }
            .buttonStyle(ScanButtonStyle())
            .keyboardShortcut(.defaultAction)
            .accessibilityLabel("Scan")
            VStack(spacing: Gap.xs) {
                DryRunSwitch(model: model)
                if model.dryRun {
                    Text("Dry run is on. Nothing is removed until you turn it off.")
                        .font(Typo.caption).foregroundStyle(Palette.secondary)
                }
            }
            Spacer(minLength: 0)
        }
        .padding(compact ? Gap.l : Gap.xl)
        .frame(maxWidth: .infinity, maxHeight: .infinity)
    }
}

/// The round Scan button: it lifts and glows under the pointer, and sinks
/// when pressed. The whole circle takes the click.
struct ScanButtonStyle: ButtonStyle {
    func makeBody(configuration: Configuration) -> some View {
        ScanButtonBody(configuration: configuration)
    }
}

private struct ScanButtonBody: View {
    let configuration: ButtonStyleConfiguration
    @Environment(\.isEnabled) private var enabled
    @Environment(\.isFocused) private var focused
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @State private var hover = false

    var body: some View {
        let pressed = configuration.isPressed
        configuration.label
            .background(Circle().fill(Palette.accent))
            .overlay(Circle().fill(Color.white).opacity(hover && !pressed ? 0.12 : 0))
            .overlay(Circle().strokeBorder(Palette.edge, lineWidth: 2))
            .overlay(Circle().strokeBorder(Palette.focus, lineWidth: 3).padding(-5).opacity(focused ? 1 : 0))
            .shadow(color: Palette.pink.opacity(hover ? 0.6 : 0.42), radius: hover ? 32 : 22, y: 6)
            .contentShape(Circle())
            .scaleEffect(reduceMotion ? 1 : (pressed ? 0.96 : (hover ? 1.04 : 1)))
            .opacity(enabled ? 1 : 0.5)
            .onHover { hover = $0 }
            .animation(reduceMotion ? Motion.fade : Motion.emphasis, value: hover)
            .motion(.press, value: pressed)
            .focusEffectDisabled()
    }
}

/// The folders searched for project build folders, with Add Folder and a
/// Remove control for each. The panel only reads the path the person picks;
/// the engine decides whether it is acceptable, and nothing in the folder is
/// touched.
struct SearchFoldersPanel: View {
    let model: ModuleModel

    var body: some View {
        VStack(alignment: .leading, spacing: Gap.s) {
            HStack {
                Text("Folders to search").font(Typo.heading)
                    .foregroundStyle(Palette.text)
                Spacer()
                Button("Add Folder") { choose() }.buttonStyle(ChipButtonStyle())
                    .accessibilityLabel("Add Folder")
            }
            if model.searchFolders.isEmpty {
                Text("Build folders are found only in folders added here.")
                    .font(Typo.body).foregroundStyle(Palette.secondary)
            } else {
                ForEach(model.searchFolders, id: \.self) { path in
                    HStack(spacing: Gap.s) {
                        Image(systemName: "folder").font(Typo.icon(.m, .regular)).foregroundStyle(Palette.lilac)
                        Text(path).font(Typo.path).foregroundStyle(Palette.text)
                            .lineLimit(1).truncationMode(.middle)
                        Spacer(minLength: Gap.s)
                        Button("Remove") { Task { await model.removeSearchFolder(path) } }
                            .buttonStyle(ChipButtonStyle())
                            .accessibilityLabel("Remove \(path) from the folders to search")
                    }
                }
            }
            if let m = model.searchFolderMessage {
                ReasonLine(text: m)
            }
        }
        .padding(Gap.m)
        .frame(maxWidth: 520, alignment: .leading)
        .tile()
        .accessibilityElement(children: .contain)
    }

    /// Asks which folder to add, one at a time, and sends its path to the engine.
    private func choose() {
        let panel = NSOpenPanel()
        panel.canChooseFiles = false
        panel.canChooseDirectories = true
        panel.allowsMultipleSelection = false
        panel.canCreateDirectories = false
        panel.resolvesAliases = false
        panel.prompt = "Add"
        panel.message = "Choose a folder to search for build folders."
        guard panel.runModal() == .OK, let url = panel.url else { return }
        Task { await model.addSearchFolder(url) }
    }
}

struct ScanningView: View {
    let model: ModuleModel
    let items: Int
    let bytes: Int64
    var body: some View {
        VStack(spacing: Gap.m) {
            Spacer(minLength: 0)
            ScanPulse(symbol: ModuleSymbol.art(model.id).main)
            Text("Scanning").font(Typo.title).foregroundStyle(Palette.text)
            if let stage = AppText.stage(model.scanStage) {
                Text(stage).font(Typo.lead).foregroundStyle(Palette.secondary)
            }
            VStack(spacing: Gap.xs) {
                // Nothing found yet: "Looking" instead of "0 bytes".
                if items == 0 {
                    LookingFigure()
                } else {
                    SizeFigure(bytes: bytes, style: .hero)
                    Text(Format.count(items, "item found", "items found"))
                        .font(Typo.lead).foregroundStyle(Palette.secondary).monospacedDigit()
                        .contentTransition(.numericText(value: Double(items)))
                        .motion(.roll, value: items)
                }
            }
            .frame(minHeight: 96)
            if model.scanLooksStalled {
                Banner(kind: .warning, text: "macOS may be asking for permission in a separate window. Answer it to go on, or give Preen Full Disk Access so it does not ask.")
                    .frame(maxWidth: 480)
            }
            Button("Stop") { Task { await model.cancel() } }.buttonStyle(PillButtonStyle(prominent: false))
                .keyboardShortcut(.cancelAction)
                .padding(.top, Gap.xs)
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
            ScanPulse(symbol: dryRun ? "doc.text.magnifyingglass" : ModuleSymbol.art(model.id).main)
                .scaleEffect(0.8).frame(width: 200, height: 200)
            Text(dryRun ? "Dry run in progress" : "Cleaning").font(Typo.title)
                .foregroundStyle(Palette.text)
            if dryRun {
                Text("Nothing is being removed.").font(Typo.lead).foregroundStyle(Palette.secondary)
            }
            VStack(spacing: Gap.s) {
                ProgressBar(fraction: total == 0 ? 0 : Double(done) / Double(total)).frame(maxWidth: 480)
                Text("\(done) of \(total)").font(Typo.lead).foregroundStyle(Palette.text)
                    .monospacedDigit()
                Text(current.isEmpty ? " " : current).font(Typo.path)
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

/// The words on the confirmation card. A command item is decided by its
/// remove method alone, never by whether a command list came with it.
enum ConfirmationText {
    static func title(dryRun: Bool, remove: String, toTrash: Bool) -> String {
        if dryRun { return "Include this item in the dry run?" }
        if remove == "command" { return "Remove this item with its tool?" }
        return toTrash ? "Move this item to the Trash?" : "Delete this item?"
    }

    static func detail(dryRun: Bool, remove: String, toTrash: Bool, hasCommand: Bool, viaFinder: Bool = false) -> String {
        if viaFinder && !dryRun { return AppText.viaFinderConfirm }
        if remove == "command" {
            let which = hasCommand ? "this command" : "the command of its tool"
            return dryRun
                ? "Nothing will be removed. A real clean would run \(which), only if you say yes."
                : "It will be removed by running \(which), not moved to the Trash. It cannot be put back."
        }
        if dryRun {
            return toTrash ? "Nothing will be moved. A real clean would move it to the Trash, only if you say yes."
                           : "Nothing will be removed. A real clean would delete it, only if you say yes."
        }
        return toTrash ? "It will be moved to the Trash. You can put it back from there."
                       : "It will be deleted and cannot be put back."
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
        ConfirmationText.title(dryRun: model.dryRun, remove: confirmation.remove, toTrash: toTrash)
    }

    private var detail: String {
        ConfirmationText.detail(dryRun: model.dryRun, remove: confirmation.remove, toTrash: toTrash,
                                hasCommand: confirmation.commandLine != nil, viaFinder: confirmation.viaFinder)
    }

    var body: some View {
        QuestionCard(confirmation: confirmation, title: title, detail: detail,
                     warning: model.choosesPermanent && !model.dryRun && confirmation.remove != "command"
                        ? RemovalText.neverAutoStillTrash : nil,
                     canYes: model.canAnswerYes,
                     cancelAll: { model.cancelConfirmations() },
                     answer: { yes in Task { await model.answerConfirmation(itemID: confirmation.itemID, yes: yes) } },
                     arm: { model.refreshArming() })
    }
}

/// The card of one question, for the module screens and the Overview: the
/// item, what a yes does, and No, Yes and Cancel All. Yes works once the
/// question has been on screen for a moment.
struct QuestionCard: View {
    let confirmation: Confirmation
    let title: String
    let detail: String
    var warning: String? = nil
    let canYes: Bool
    let cancelAll: () -> Void
    let answer: (Bool) -> Void
    let arm: () -> Void

    var body: some View {
        let name = !confirmation.label.isEmpty ? confirmation.label
            : confirmation.title.isEmpty ? Format.name(confirmation.path) : confirmation.title
        DialogOverlay(width: 520) {
            VStack(alignment: .leading, spacing: Gap.m) {
                Text(title).font(Typo.dialogTitle).foregroundStyle(Palette.text)
                HStack(alignment: .top, spacing: Gap.m) {
                    if AppIcon.isBundle(confirmation.path) {
                        AppIcon(path: confirmation.path, name: name, size: Metrics.appIcon)
                    }
                    VStack(alignment: .leading, spacing: Gap.xs) {
                        Text(name).font(Typo.heading).foregroundStyle(Palette.text)
                        Text(confirmation.path).font(Typo.path)
                            .foregroundStyle(Palette.secondary).textSelection(.enabled)
                        if let c = confirmation.commandLine {
                            Text(confirmation.tool.isEmpty ? "Runs \(CommandText.unnamedTool): " + c : "Runs: " + c).font(Typo.path)
                                .foregroundStyle(Palette.text).textSelection(.enabled)
                                .fixedSize(horizontal: false, vertical: true)
                        }
                        Text(Format.size(confirmation.size)).font(Typo.figure)
                            .foregroundStyle(Palette.text)
                    }
                }
                .padding(Gap.m).frame(maxWidth: .infinity, alignment: .leading)
                .background(RoundedRectangle(cornerRadius: Radius.small, style: .continuous).fill(Palette.row))
                Text(detail).font(Typo.body).foregroundStyle(Palette.secondary)
                    .fixedSize(horizontal: false, vertical: true)
                if let warning {
                    Text(warning).font(Typo.body).foregroundStyle(Palette.warn)
                        .fixedSize(horizontal: false, vertical: true)
                }
                HStack(spacing: Gap.s) {
                    Button("Cancel All") { cancelAll() }
                        .buttonStyle(ChipButtonStyle()).keyboardShortcut(.cancelAction)
                        .recordFrame("question-cancel")
                    Spacer()
                    Button("No") { answer(false) }
                        .buttonStyle(PillButtonStyle(prominent: false)).keyboardShortcut(.defaultAction)
                        .recordFrame("question-no")
                    Button("Yes") { answer(true) }
                        .buttonStyle(PillButtonStyle())
                        .disabled(!canYes)
                        .recordFrame("question-yes")
                }
            }
        }
        .task {
            // Yes works once the question has been on screen for a moment.
            try? await Task.sleep(for: .milliseconds(Int(ModuleModel.armAfter * 1000) + 20))
            arm()
        }
    }
}
