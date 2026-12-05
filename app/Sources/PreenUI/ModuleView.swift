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
        case .results, .confirmPermanent, .confirmRoot: "results"
        case .review, .confirmPlan: "review"
        case .running: "running"
        case .done: "done"
        case .needsNewScan, .failed, .interrupted: "message"
        }
    }

    /// The "From the Overview scan" line sits over the screens that show the scan, not over a run or a report.
    private var showsFromLine: Bool {
        switch model.state {
        case .results, .review, .confirmPlan, .confirmPermanent, .confirmRoot: true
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
                .fromOverviewLine(model.fromOverviewLine, show: showsFromLine, back: backToOverview,
                                  scanAgain: model.isBusy ? nil : { Task { await model.scan() } })
                .id(phase)
                .transition(screenTransition)
                .disabled(model.cleanPrompt != nil)
            if let p = model.cleanPrompt {
                CleanPromptView(model: model, prompt: p).transition(dialogExit)
            }
        }
        .animation(reduceMotion ? Motion.fade : Motion.screen, value: phase)
        .animation(reduceMotion ? Motion.fade : Motion.dialogOut, value: model.cleanPrompt != nil)
        .frame(maxWidth: .infinity, maxHeight: .infinity)
    }

    /// The three screens a question can come over. The list stays where it
    /// is under the question, so Back finds the search, the sort and the scroll
    /// position as they were.
    private enum Base {
        case apps
        case review(String)
        case results
    }

    private var base: Base? {
        switch model.state {
        case .results, .confirmPermanent, .confirmRoot: .results
        case .review(let group): model.isApplications ? .apps : .review(group)
        case .confirmPlan: .apps
        default: nil
        }
    }

    private var overlayPresent: Bool {
        switch model.state {
        case .confirmPlan, .confirmPermanent, .confirmRoot: true
        default: false
        }
    }

    @ViewBuilder private var screen: some View {
        if let base {
            ZStack {
                // One view for the list, whatever sits over it.
                Group {
                    switch base {
                    case .apps: AppsReviewView(model: model)
                    case .review(let group): ReviewView(model: model, groupID: group)
                    case .results: ResultsView(model: model)
                    }
                }
                .disabled(overlayPresent)
                .safeAreaInset(edge: .top, spacing: 0) {
                    // The apps list shows its own line; the other lists show it here.
                    if let n = model.planNotice, !model.isApplications {
                        Banner(kind: .note, text: n).padding(.horizontal, Gap.l).padding(.vertical, Gap.xs)
                    }
                }
                switch model.state {
                case .confirmPlan(let preview): AppPlanView(model: model, preview: preview)
                case .confirmPermanent(let preview): PermanentSheetView(model: model, preview: preview)
                case .confirmRoot(let preview): RootSheetView(model: model, preview: preview)
                default: EmptyView()
                }
            }
        } else {
            switch model.state {
            case .start:
                StartView(model: model)
            case .scanning(let items, let bytes):
                ScanningView(model: model, items: items, bytes: bytes)
            case .running(let done, let total, let current, let dryRun):
                ZStack {
                    RunningView(model: model, done: done, total: total, current: current, dryRun: dryRun)
                        .disabled(model.uninstallRun.forceDialog != nil)
                    if let d = model.uninstallRun.forceDialog { ForceQuitDialog(model: model, dialog: d).id(d.pending) }
                }
            case .done(let report):
                DoneView(model: model, report: report)
            case .needsNewScan:
                MessageView(model: model, kind: .needsNewScan)
            case .failed(let message, let tail):
                MessageView(model: model, kind: .failed(message: message, tail: tail))
            case .interrupted(let message, let tail, let outcomes, let dryRun):
                MessageView(model: model, kind: .interrupted(message: message, tail: tail, outcomes: outcomes, dryRun: dryRun))
            case .results, .review, .confirmPlan, .confirmPermanent, .confirmRoot:
                EmptyView()
            }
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
            content(compact: false).scrolling()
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
                    .foregroundStyle(Palette.onAccent)
                    .frame(width: Metrics.scanButton, height: Metrics.scanButton)
            }
            .buttonStyle(ScanButtonStyle())
            .keyboardShortcut(.defaultAction)
            .accessibilityLabel("Scan")
            // While the Overview scans the whole Mac, this module's own scan waits: its result comes from there.
            .disabled(model.fullScanRuns)
            .testMark("module-scan", model.fullScanRuns ? "off" : "on")
            if model.fullScanRuns {
                Text(OverviewText.fullScanRunning).font(Typo.caption).foregroundStyle(Palette.secondary)
                    .multilineTextAlignment(.center)
            }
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
            .shadow(color: Palette.accentShadow.opacity(hover ? 1 : 0.75), radius: hover ? 32 : 22, y: 6)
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
                        Text(path.shownPath).font(Typo.path).foregroundStyle(Palette.text)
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

    private func choose() { FolderPicker.choose(model) }
}

/// Asks which folder to add, one at a time, and sends its path to the engine.
/// It only reads the path the person picks.
enum FolderPicker {
    @MainActor static func choose(_ model: ModuleModel) {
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
                VStack(spacing: Gap.s) {
                    Banner(kind: .note, text: OverviewText.stalled)
                    Button("Allow Access") { FirstLaunchView.openSettings() }.buttonStyle(ChipButtonStyle())
                        .recordFrame("scan-allow-access")
                }
                .frame(maxWidth: 480)
            }
            StopButton(title: "Stop", stopping: model.isStopping) { Task { await model.cancel() } }
                .padding(.top, Gap.xs)
                .recordFrame("scan-stop")
            Spacer(minLength: 0)
        }
        .padding(Gap.xl)
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .scrolling()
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
        let preparing = model.isPreparingPlan
        VStack(spacing: Gap.l) {
            Spacer(minLength: 0)
            ScanPulse(symbol: dryRun ? "doc.text.magnifyingglass" : ModuleSymbol.art(model.id).main)
                .scaleEffect(0.8).frame(width: 200, height: 200)
            Text(preparing ? "Preparing the plan\u{2026}" : (dryRun ? "Dry run in progress" : "Cleaning")).font(Typo.title)
                .foregroundStyle(Palette.text)
            if dryRun && !preparing {
                Text("Nothing is being removed.").font(Typo.lead).foregroundStyle(Palette.secondary)
            }
            UninstallRunView(model: model)
            if preparing {
                // Nothing has run yet: no count to show, so a moving mark instead of a bar that stands still.
                Text("Preen checks each item before it removes anything.").font(Typo.lead).foregroundStyle(Palette.secondary)
                    .multilineTextAlignment(.center).frame(maxWidth: 480)
                    .fixedSize(horizontal: false, vertical: true)
            } else {
                VStack(spacing: Gap.s) {
                    ProgressBar(fraction: total == 0 ? 0 : Double(done) / Double(total)).frame(maxWidth: 480)
                    Text("\(done.formatted()) of \(total.formatted())").font(Typo.lead).foregroundStyle(Palette.text)
                        .monospacedDigit()
                    Text(current.isEmpty ? " " : DisplayText.path(current)).font(Typo.path)
                        .foregroundStyle(Palette.secondary).lineLimit(1).truncationMode(.middle).frame(maxWidth: 560)
                }
                .accessibilityElement(children: .combine)
                .accessibilityLabel("\(done) of \(total) done")
            }
            StopButton(title: preparing ? "Stop" : "Stop After This Item", stopping: model.isStopping, escapeStops: false) { Task { await model.cancel() } }
                .recordFrame("run-stop")
            Spacer(minLength: 0)
        }
        .padding(Gap.xl)
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .scrolling()
        .testMark("run-phase", preparing ? "preparing" : "running")
    }
}

/// The Stop button of a scan or a run. After the press it reads "Stopping…" with
/// a moving mark and does nothing more, until the helper has answered.
struct StopButton: View {
    let title: String
    let stopping: Bool
    /// True where Escape stops, as on a scan; a run is stopped by the button or Command-period.
    var escapeStops = true
    let action: () -> Void

    var body: some View {
        Button(action: action) {
            if stopping {
                HStack(spacing: Gap.s) {
                    Spinner().scaleEffect(0.3).frame(width: 16, height: 16)
                    Text("Stopping\u{2026}")
                }
            } else {
                Text(title)
            }
        }
        .buttonStyle(PillButtonStyle(prominent: false))
        .disabled(stopping)
        .keyboardShortcut(escapeStops ? KeyboardShortcut.cancelAction : nil)
        .accessibilityLabel(stopping ? "Stopping" : title)
        .testMark("stop-label", stopping ? "Stopping" : title)
    }
}
