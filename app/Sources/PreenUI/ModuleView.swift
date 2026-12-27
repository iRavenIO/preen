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
    /// For the Extensions page's buttons that lead to other screens.
    var app: AppModel? = nil
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    /// Which screen the module is on. A change of it fades one screen into the
    /// next; a change inside a screen (the items found so far, the group being
    /// reviewed, a question over the results) does not.
    private var phase: String {
        // The Extensions page is one screen before and after its scan, so it is not built again in between.
        if showsExtensions { return "results" }
        if model.isPlanningApps { return "review" }
        return switch model.state {
        case .start: "start"
        case .scanning: "scanning"
        case .results, .confirmPermanent, .confirmRoot, .confirmPrivacy: "results"
        case .review, .confirmPlan: "review"
        case .running: "running"
        case .done: "done"
        case .needsNewScan, .failed, .interrupted: "message"
        }
    }

    private var showsExtensions: Bool {
        guard model.isExtensions else { return false }
        switch model.state {
        case .start, .scanning, .results, .review, .confirmPlan, .confirmPermanent, .confirmRoot, .confirmPrivacy: return true
        default: return false
        }
    }

    /// The "From the Overview scan" line sits over the screens that show the scan, not over a run or a report.
    private var showsFromLine: Bool {
        switch model.state {
        case .results, .review, .confirmPlan, .confirmPermanent, .confirmRoot, .confirmPrivacy: true
        default: false
        }
    }

    /// The result of the Overview's scan of a storage module: it is cleaned there, so the way back is the filled button
    /// of its bottom bar.
    private var barLeadsBack: Bool {
        if case .results = base { return !model.hasCleanAction && !showsExtensions }
        return false
    }

    private var screenTransition: AnyTransition {
        reduceMotion ? .opacity : .opacity.combined(with: .scale(scale: Motion.screenScale))
    }

    /// A dialog fades out when it is answered; its entrance is its own.
    private var dialogExit: AnyTransition { .asymmetric(insertion: .identity, removal: .opacity) }

    var body: some View {
        ZStack {
            screen
                .fromOverviewLine(model.fromOverviewLine, show: showsFromLine, back: barLeadsBack ? nil : backToOverview,
                                  scanAgain: model.isBusy ? nil : { Task { await model.scan() } })
                .id(phase)
                .transition(screenTransition)
                .disabled(model.cleanPrompt != nil || model.wifi?.state == .confirm)
            if let p = model.cleanPrompt {
                CleanPromptView(model: model, prompt: p).transition(dialogExit)
            }
            if let wifi = model.wifi, wifi.state == .confirm {
                WifiConfirmView(model: wifi).transition(dialogExit)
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
        if model.isPlanningApps { return .apps }
        return switch model.state {
        case .results, .confirmPermanent, .confirmRoot, .confirmPrivacy: .results
        case .review(let group): model.isApplications ? .apps : .review(group)
        case .confirmPlan: .apps
        default: nil
        }
    }

    private var overlayPresent: Bool {
        switch model.state {
        case .confirmPlan, .confirmPermanent, .confirmRoot, .confirmPrivacy: true
        default: false
        }
    }

    @ViewBuilder private var screen: some View {
        if showsExtensions {
            ZStack {
                ExtensionsView(model: model, app: app)
                    .disabled(overlayPresent)
                    .underLine(model.planNotice != nil)
                    .safeAreaInset(edge: .top, spacing: 0) {
                        if let n = model.planNotice {
                            Banner(kind: .note, text: n).padding(.horizontal, Metrics.pageEdge).pageTop()
                        }
                    }
                confirmation
            }
        } else if let base {
            ZStack {
                // One view for the list, whatever sits over it.
                Group {
                    switch base {
                    case .apps: AppsReviewView(model: model)
                    case .review(let group): ReviewView(model: model, groupID: group)
                    case .results: ResultsView(model: model, backToOverview: backToOverview)
                    }
                }
                .disabled(overlayPresent || model.isPlanningApps)
                // While the plan is made the list is only hidden, so it keeps its place.
                .opacity(model.isPlanningApps ? 0 : 1)
                .accessibilityHidden(model.isPlanningApps)
                .underLine(model.planNotice != nil && !model.isApplications)
                .safeAreaInset(edge: .top, spacing: 0) {
                    // The apps list shows its own line; the other lists show it here.
                    if let n = model.planNotice, !model.isApplications {
                        Banner(kind: .note, text: n).padding(.horizontal, Metrics.pageEdge).pageTop()
                    }
                }
                confirmation
                if model.isPlanningApps, case .running(let done, let total, let current, let dryRun) = model.state {
                    RunningView(model: model, done: done, total: total, current: current, dryRun: dryRun)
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
            case .results, .review, .confirmPlan, .confirmPermanent, .confirmRoot, .confirmPrivacy:
                EmptyView()
            }
        }
    }
}

extension ModuleView {
    /// The sheet of a plan that waits for its yes.
    @ViewBuilder fileprivate var confirmation: some View {
        switch model.state {
        case .confirmPlan(let preview): AppPlanView(model: model, preview: preview)
        case .confirmPermanent(let preview): PermanentSheetView(model: model, preview: preview)
        case .confirmRoot(let preview): RootSheetView(model: model, preview: preview)
        case .confirmPrivacy(let preview): PrivacySheetView(model: model, preview: preview)
        default: EmptyView()
        }
    }
}

/// The start state of every page: the title, one or two lines, an optional card of choices, the round main button and what goes under it.
/// The whole block sits in the middle of the page, up and down and side to side, and scrolls when the window is
/// short. A page with a card stands closer together.
struct StartView: View {
    var moduleID: String
    var title: String
    var summary: String
    var buttonTitle = "Scan"
    var buttonLabel = "Scan"
    var canStart = true
    /// Why this page waits while the full scan runs. The quiet picture of a scan stands in the place of the button then,
    /// and this sentence in the place of `summary`.
    var waiting: String? = nil
    /// The names a test finds the button and the title by.
    var buttonFrame: String? = nil
    var buttonMark: (name: String, value: String)? = nil
    var titleMark: String? = nil
    /// A card of choices between the lines and the button: part of the block, so the block stays in the middle.
    var card: AnyView? = nil
    /// What goes under the button: a quiet line, the Dry run switch, the chips of the Overview.
    var footer: AnyView? = nil
    /// Read when the page appears, as the folders to search.
    var onAppear: (@MainActor () async -> Void)? = nil
    var start: @MainActor () -> Void

    var body: some View {
        let compact = card != nil
        VStack(spacing: compact ? Gap.m : Gap.l) {
            VStack(spacing: waiting == nil ? Gap.s : Gap.m) {
                Text(title).font(Typo.display).foregroundStyle(Palette.text)
                    .accessibilityAddTraits(.isHeader)
                    .modifier(OptionalMark(name: titleMark, value: title))
                if !(waiting ?? summary).isEmpty {
                    Text(waiting ?? summary).font(Typo.lead).foregroundStyle(Palette.secondary)
                        .multilineTextAlignment(.center).frame(maxWidth: 480)
                        .fixedSize(horizontal: false, vertical: true)
                }
            }
            if let card { card }
            if waiting != nil {
                ScanPulse(symbol: ModuleSymbol.symbol(moduleID))
                    .modifier(OptionalMark(name: buttonMark?.name, value: buttonMark?.value ?? ""))
            } else {
                Button { start() } label: {
                    Text(buttonTitle).font(Typo.scan)
                        .frame(width: Metrics.scanButton, height: Metrics.scanButton)
                }
                .buttonStyle(ScanButtonStyle())
                .keyboardShortcut(.defaultAction)
                .accessibilityLabel(buttonLabel)
                .disabled(!canStart)
                .modifier(OptionalFrame(name: buttonFrame))
                .modifier(OptionalMark(name: buttonMark?.name, value: buttonMark?.value ?? ""))
                // The rings reach past the button.
                .padding(PartSize.ringOuter)
            }
            if let footer { footer }
        }
        .recordFrame("start-block")
        .padding(compact ? Gap.l : Gap.xl)
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .scrolling()
        .task { await onAppear?() }
    }
}

extension StartView {
    /// The start state of a module of the generic window.
    init(model: ModuleModel) {
        self.init(moduleID: model.id, title: ModuleNames.name(for: model.id, fallback: model.title), summary: model.summary,
                  canStart: !model.fullScanRuns, waiting: model.fullScanRuns ? OverviewText.fullScanRunning : nil,
                  buttonMark: ("module-scan", model.fullScanRuns ? "off" : "on"),
                  card: model.hasSearchFolders ? AnyView(SearchFoldersPanel(model: model))
                      : model.wifi.map { AnyView(WifiCard(model: $0).frame(maxWidth: 560)) },
                  footer: AnyView(ModuleStartFooter(model: model)),
                  onAppear: model.hasSearchFolders ? { await model.loadSearchFolders() } : nil,
                  start: { Task { await model.scan() } })
    }
}

/// Under a module's Scan button: the Dry run switch.
private struct ModuleStartFooter: View {
    let model: ModuleModel
    var body: some View {
        VStack(spacing: Gap.l) {
            VStack(spacing: Gap.xs) {
                DryRunSwitch(model: model)
                if model.dryRun {
                    Text("Dry run is on. Nothing is removed until you turn it off.")
                        .font(Typo.caption).foregroundStyle(Palette.secondary)
                }
            }
        }
    }
}

private struct OptionalFrame: ViewModifier {
    let name: String?
    func body(content: Content) -> some View {
        if let name { content.recordFrame(name) } else { content }
    }
}

private struct OptionalMark: ViewModifier {
    let name: String?
    let value: String
    func body(content: Content) -> some View {
        if let name { content.testMark(name, value) } else { content }
    }
}

/// The round Scan button: flat accent with two pale rings that breathe. It brightens under the pointer and sinks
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
    @Environment(\.forceFocusRing) private var forced
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @State private var hover = false
    @Environment(\.forcedState) private var forcedState

    var body: some View {
        let pressed = configuration.isPressed || forcedState == .pressed
        configuration.label
            .foregroundStyle(enabled ? Palette.onAccent : Palette.tertiary)
            .background(Circle().fill(!enabled ? Palette.chipHover : pressed ? Palette.accentPressed
                                      : hover || forcedState == .hover ? Palette.accentHover : Palette.accent))
            .overlay(FocusRing(shape: Circle(), shown: (focused || forced) && enabled))
            .background { if enabled { BreathingRings(side: Metrics.scanButton) } }
            .contentShape(Circle())
            .scaleEffect(pressed && !reduceMotion ? Motion.pressScale : 1)
            .onHover { hover = $0 }
            .motion(.hover, value: hover)
            .motion(.hover, value: enabled)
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
                        Image(systemName: "folder").font(Typo.icon(.m)).foregroundStyle(Palette.secondary)
                        Text(path.shownPath).font(Typo.path).foregroundStyle(Palette.text)
                            .lineLimit(1).truncationMode(.middle)
                        Spacer(minLength: Gap.s)
                        Button("Remove") { Task { await model.removeSearchFolder(path) } }
                            .buttonStyle(ChipButtonStyle())
                            .accessibilityLabel("Remove \(path.shownPath) from the folders to search")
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

/// The loading or scanning state of every page. A scan shows the module's symbol
/// with the rings; a plain load shows the shape of what comes, after a short wait. Both show a title, one status line, a figure when there is one, and Stop only when the work can be stopped. A plain
/// load (`init(loading:status:)`) has no figure and no Stop.
struct ScanningView: View {
    private let model: ModuleModel?
    private let moduleID: String
    private let title: String
    private let status: String?
    private let items: Int
    private let bytes: Int64

    init(model: ModuleModel, items: Int, bytes: Int64) {
        self.model = model; self.moduleID = model.id; self.title = "Scanning"
        self.status = AppText.stage(model.scanStage); self.items = items; self.bytes = bytes
    }

    /// The loading state of a page that reads something before it can show its content.
    init(loading moduleID: String, status: String) {
        self.model = nil; self.moduleID = moduleID; self.title = PageLoadRule.title
        self.status = status; self.items = 0; self.bytes = 0
    }

    var body: some View {
        VStack(spacing: Gap.m) {
            if model == nil {
                LoadingShape(rows: 3).modifier(AfterLoadingDelay())
            } else {
                ScanPulse(symbol: ModuleSymbol.symbol(moduleID))
            }
            Text(title).font(Typo.title).foregroundStyle(Palette.text)
            if let status {
                Text(status).font(Typo.lead).foregroundStyle(Palette.secondary)
                    .multilineTextAlignment(.center)
            }
            if let model { work(model) }
        }
        .recordFrame(model == nil ? "load-block" : "scan-block")
        .padding(Gap.xl)
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .scrolling()
        .task {
            guard let model else { return }
            // Once a second the model compares the clock with the last event.
            while !Task.isCancelled {
                model.refreshStall()
                try? await Task.sleep(for: .seconds(1))
            }
        }
    }

    @ViewBuilder private func work(_ model: ModuleModel) -> some View {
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
    }
}

/// Shows a page's loading state until its first answer, and for at least `PageLoadRule.minimum`, then the page.
/// A page that already holds its answer when it opens shows it at once. A still
/// picture and a fixed clock (`renderNow`) skip the wait. Once the content shows, it stays: a refresh keeps it.
struct PageLoad<Content: View>: View {
    let moduleID: String
    let status: String
    let answered: Bool
    @ViewBuilder var content: Content
    @Environment(\.staticRender) private var staticRender
    @Environment(\.renderNow) private var renderNow
    @Environment(\.pageClock) private var clock
    @State private var opened: (at: Date, answered: Bool)?
    @State private var shown = false
    /// Set once the rest of the minimum has passed after the answer came.
    @State private var waited = false

    private var showsContent: Bool {
        if shown || (waited && answered) { return true }
        guard let opened else { return answered }
        return PageLoadRule.showsContent(answered: answered, answeredAtOpen: opened.answered, openedAt: opened.at,
                                         now: clock.now(), still: staticRender || renderNow != nil)
    }

    var body: some View {
        let content = showsContent
        ZStack {
            if content {
                self.content
            } else {
                ScanningView(loading: moduleID, status: status)
            }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .testMark("page-load:\(moduleID)", content ? "content" : "loading")
        .onAppear { if opened == nil { opened = (clock.now(), answered) } }
        .onChange(of: content, initial: true) { _, now in if now { shown = true } }
        .task(id: answered) {
            guard answered, !showsContent, let opened else { return }
            await clock.sleep(PageLoadRule.remaining(openedAt: opened.at, now: clock.now()))
            if !Task.isCancelled { waited = true }
        }
    }
}

/// The clock of `PageLoad`. Tests set their own, so the minimum time can be checked without waiting.
struct PageClock: Sendable {
    var now: @Sendable () -> Date = { Date() }
    var sleep: @Sendable (TimeInterval) async -> Void = { try? await Task.sleep(for: .seconds($0)) }
}

private struct PageClockKey: EnvironmentKey { static let defaultValue = PageClock() }

extension EnvironmentValues {
    var pageClock: PageClock {
        get { self[PageClockKey.self] }
        set { self[PageClockKey.self] = newValue }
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
            ScanPulse(symbol: dryRun ? "doc.text.magnifyingglass" : ModuleSymbol.symbol(model.id))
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
            BusyLabel(title: title, busyTitle: "Stopping\u{2026}", busy: stopping)
        }
        .buttonStyle(PillButtonStyle(prominent: false))
        .disabled(stopping)
        .keyboardShortcut(escapeStops ? KeyboardShortcut.cancelAction : nil)
        .accessibilityLabel(stopping ? "Stopping" : title)
        .testMark("stop-label", stopping ? "Stopping" : title)
    }
}
