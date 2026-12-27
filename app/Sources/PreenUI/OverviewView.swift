import SwiftUI
import PreenKit

/// The Overview: the screen the window opens on. One scan of the whole Mac,
/// step by step, a summary, and one button that cleans after one confirmation.
/// It holds no decisions: every choice is made by `OverviewModel`.
struct OverviewView: View {
    let app: AppModel
    let model: OverviewModel
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    /// Which screen the Overview is on. A change of it cross-fades one screen
    /// into the next; a change inside a screen does not.
    private var phase: String {
        switch model.state {
        case .start: "start"
        case .scanning: "scanning"
        case .summary, .confirm: "summary"
        case .running: "running"
        case .done: "done"
        case .needsNewScan, .failed: "message"
        }
    }

    private var screenTransition: AnyTransition {
        reduceMotion ? .opacity : .opacity.combined(with: .scale(scale: Motion.screenScale))
    }

    /// A dialog fades out when it is answered; its entrance is its own.
    private var dialogExit: AnyTransition { .asymmetric(insertion: .identity, removal: .opacity) }

    private var confirmation: OverviewConfirmation? {
        if case .confirm(let c) = model.state { c } else { nil }
    }

    var body: some View {
        ZStack {
            screen
                .id(phase)
                .transition(screenTransition)
                .disabled(confirmation != nil)
            if let c = confirmation {
                OverviewConfirmDialog(model: model, confirmation: c).transition(dialogExit)
            }
        }
        .animation(reduceMotion ? Motion.fade : Motion.screen, value: phase)
        .animation(reduceMotion ? Motion.fade : Motion.dialogOut, value: confirmation != nil)
        .frame(maxWidth: .infinity, maxHeight: .infinity)
    }

    @ViewBuilder private var screen: some View {
        switch model.state {
        case .start:
            OverviewStartView(app: app, model: model)
        case .scanning:
            OverviewScanningView(model: model)
        case .summary, .confirm:
            OverviewSummaryView(app: app, model: model)
        case .running(let done, let total, let current, let dryRun):
            OverviewRunningView(model: model, done: done, total: total, current: current, dryRun: dryRun)
        case .done(let report):
            OverviewDoneView(model: model, report: report)
        case .needsNewScan(let reason):
            OverviewMessageView(model: model, kind: .needsNewScan(reason))
        case .failed(let message, let tail):
            OverviewMessageView(model: model, kind: .failed(message: message, tail: tail))
        }
    }
}

// MARK: Start

/// The start state: `StartView` with the Overview's tile and the round Scan button, then "What it looks at" with
/// one chip per step, in the order the steps run.
struct OverviewStartView: View {
    let app: AppModel
    let model: OverviewModel

    var body: some View {
        StartView(moduleID: AppModel.overviewID, title: OverviewText.title, summary: OverviewText.subtitle,
                  buttonTitle: OverviewText.scanButton, buttonLabel: "Scan the whole Mac", buttonFrame: "overview-scan",
                  footer: AnyView(footer), start: { Task { await model.scan() } })
    }

    private var footer: some View {
        VStack(spacing: Gap.l) {
            steps
            if let line = app.reopenedLine {
                Text(line).font(Typo.caption).foregroundStyle(Palette.secondary).recordFrame("overview-reopened")
            }
            if app.access == .denied { access }
            if model.showsDryRunSwitch {
                VStack(spacing: Gap.xs) {
                    OverviewDryRunSwitch(model: model)
                    if model.dryRun {
                        Text("Dry run is on. Nothing is removed until you turn it off.")
                            .font(Typo.caption).foregroundStyle(Palette.secondary)
                    }
                }
            }
        }
    }

    /// What the scan looks at, in the order of the sidebar: words with an icon, no buttons. The rows are as even as
    /// they can be, so that no name stands alone.
    private var steps: some View {
        let list = model.startChips
        return VStack(spacing: Gap.s) {
            Text("What it looks at").font(Typo.section)
                .foregroundStyle(Palette.tertiary)
                .accessibilityAddTraits(.isHeader)
            ViewThatFits(in: .horizontal) {
                chipRows(list, rows: (list.count + 4) / 5)
                chipRows(list, rows: (list.count + 3) / 4)
                chipRows(list, rows: (list.count + 2) / 3)
                chipRows(list, rows: max(1, list.count / 2))
            }
            .frame(maxWidth: Self.chipsWidth)
        }
        .frame(maxWidth: .infinity)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel("The scan looks at " + list.map(\.name).joined(separator: ", "))
        .testMark("overview-chips", list.map(\.name).joined(separator: "|"))
    }

    /// The widest the rows of names run.
    static let chipsWidth: CGFloat = 680

    /// `list` in `rows` rows whose lengths differ by one at most, the longer ones first.
    static func balanced<T>(_ list: [T], rows: Int) -> [[T]] {
        let n = max(1, min(rows, list.count)), short = list.count / n, longer = list.count % n
        var out: [[T]] = [], at = 0
        for r in 0..<n {
            let end = at + short + (r < longer ? 1 : 0)
            out.append(Array(list[at..<end]))
            at = end
        }
        return out
    }

    private func chipRows(_ list: [OverviewStartStep], rows: Int) -> some View {
        VStack(spacing: Gap.s) {
            ForEach(Array(Self.balanced(list, rows: rows).enumerated()), id: \.offset) { r, row in
                HStack(spacing: Gap.m) {
                    ForEach(Array(row.enumerated()), id: \.element.id) { c, step in
                        HStack(spacing: Gap.s) {
                            CategoryTile(CategorySymbol.module(step.id), size: TileSide.list, tone: Palette.secondary)
                            Text(step.name).font(Typo.bodyMedium).foregroundStyle(Palette.secondary).lineLimit(1).fixedSize()
                        }
                        .risesIn(index: r * row.count + c)
                    }
                }
            }
        }
    }

    private var access: some View {
        VStack(spacing: Gap.s) {
            Banner(kind: .note, text: OverviewText.noAccessLine).frame(maxWidth: 520)
            Button("Open System Settings") { FirstLaunchView.openSettings() }
                .buttonStyle(ChipButtonStyle())
                .accessibilityLabel("Open System Settings to give Preen Full Disk Access")
                .recordFrame("overview-open-settings")
        }
    }
}

/// The dry-run switch of the Overview, drawn like the module's. Only in
/// developer mode; otherwise nothing is drawn.
struct OverviewDryRunSwitch: View {
    let model: OverviewModel

    var body: some View {
        if model.showsDryRunSwitch { switchView }
    }

    private var switchView: some View {
        let on = model.dryRun
        return Button {
            model.setDryRun(!on)
        } label: {
            HStack(spacing: Gap.s) {
                ToggleCapsule(on: on)
                Text("Dry Run").font(Typo.buttonSmall).foregroundStyle(Palette.text)
            }
            .contentShape(Rectangle())
        }
        .buttonStyle(PressableStyle())
        .disabled(!model.canChangeDryRun)
        .opacity(model.canChangeDryRun ? 1 : 0.45)
        .accessibilityLabel("Dry Run")
        .accessibilityValue(on ? "On" : "Off")
        .help("A dry run shows what would be removed and removes nothing.")
        .recordFrame("overview-dry-run")
    }
}

// MARK: Scanning

/// The steps as a vertical list, with the figure counting up above them.
struct OverviewScanningView: View {
    let model: OverviewModel

    var body: some View {
        VStack(spacing: 0) {
            Scroller {
                VStack(alignment: .leading, spacing: Gap.l) {
                    header
                    if model.scanLooksStalled {
                        Banner(kind: .note, text: OverviewText.stalled)
                    }
                    ListCard(model.scanRows) { step in
                        OverviewStepRowView(model: model, step: step)
                    }
                    .accessibilityElement(children: .contain)
                    .accessibilityLabel("Steps of the scan")
                }
                .padding(.horizontal, Metrics.pageEdge).pageTop().padding(.bottom, Gap.l)
                .frame(maxWidth: .infinity, alignment: .leading)
            }
            bar
        }
        .task {
            // Once a second the model compares the clock with the last event.
            while !Task.isCancelled {
                model.refreshStall()
                try? await Task.sleep(for: .seconds(1))
            }
        }
    }

    /// How wide the picture of `ScanPulse` draws: its disc and the outer ring at the top of a breath.
    private static let pulseWidth = (120 + 2 * PartSize.ringOuter) * PartSize.ringBreath

    private var header: some View {
        HStack(alignment: .center, spacing: Gap.l) {
            // The rings, at their widest, fill the square: its edge stands at the edge of the page.
            ScanPulse(symbol: "gauge.with.dots.needle.67percent")
                .scaleEffect(TileSide.message / Self.pulseWidth).frame(width: TileSide.message, height: TileSide.message)
            VStack(alignment: .leading, spacing: Gap.xs) {
                Text(OverviewText.scanning).font(Typo.title).foregroundStyle(Palette.text)
                    .accessibilityAddTraits(.isHeader)
                // Nothing found yet: "Looking" instead of "0 bytes".
                if model.scanItems == 0 {
                    LookingFigure()
                } else {
                    SizeFigure(bytes: model.scanBytes, style: .hero)
                    Text(Format.count(model.scanItems, "item found", "items found"))
                        .font(Typo.lead).foregroundStyle(Palette.secondary).monospacedDigit()
                        .contentTransition(.numericText(value: Double(model.scanItems)))
                        .motion(.roll, value: model.scanItems)
                }
            }
            .frame(minHeight: 100, alignment: .leading)
            Spacer(minLength: 0)
        }
    }

    /// As wide as the word it shows: it does not keep the room of "Stopping" while it says "Stop".
    private var stop: some View {
        let title = model.isStopping ? "Stopping" : OverviewText.stopButton
        return Button { Task { await model.cancel() } } label: {
            if model.isStopping {
                BusyLabel(title: "", busyTitle: "Stopping\u{2026}", busy: true)
            } else {
                Text(title).lineLimit(1)
            }
        }
        .buttonStyle(PillButtonStyle(prominent: false))
        .disabled(model.isStopping)
        .keyboardShortcut(.cancelAction)
        .testMark("stop-label", title)
        .accessibilityLabel(model.isStopping ? "Stopping" : "Stop the scan")
    }

    private var bar: some View {
        let rows = model.scanRows
        let ended = rows.filter { $0.state.isEnded }.count
        return BottomBar {
            HStack(spacing: Gap.sm) {
                BarLines("\(ended) of \(rows.count) steps finished").fixedSize()
                OverviewStepBar(done: ended, total: rows.count)
            }
        } actions: {
            stop
                .recordFrame("overview-stop")
        }
    }
}

/// How many steps have ended, as a thin bar beside the words that say it.
struct OverviewStepBar: View {
    let done: Int
    let total: Int
    static let width: CGFloat = 160
    static let height: CGFloat = 4

    var body: some View {
        let part = total == 0 ? 0 : min(1, CGFloat(done) / CGFloat(total))
        Capsule().fill(Palette.chip)
            .overlay(alignment: .leading) { Capsule().fill(Palette.mark).frame(width: Self.width * part) }
            .frame(width: Self.width, height: Self.height)
            .motion(.standard, value: done)
            .accessibilityHidden(true)
    }
}

/// The words a screen reader says for the state of a step.
enum OverviewStepWords {
    static func state(_ s: OverviewStepState) -> String {
        switch s {
        case .waiting: "waiting"
        case .running: "running"
        case .done: "done"
        case .failed: "failed"
        case .timedOut: "timed out"
        case .skipped: "skipped"
        case .busy: "busy"
        case .cancelled: "cancelled"
        case .unrecognised: "in a state this app does not know"
        }
    }
}

/// One step: its tile, its name, its one line, its state and, while it runs, Skip.
struct OverviewStepRowView: View {
    let model: OverviewModel
    let step: OverviewStepRow

    private var running: Bool { step.state == .running }
    private var quiet: Bool { step.state == .waiting || step.state == .skipped || step.state == .cancelled }

    var body: some View {
        let line = model.line(for: step)
        HStack(alignment: .center, spacing: Gap.sm) {
            CategoryTile(CategorySymbol.module(step.id), size: TileSide.list, dimmed: quiet)
                .frame(width: OverviewCardIcon.column, alignment: .leading)
            VStack(alignment: .leading, spacing: Gap.xxs) {
                Text(step.title).font(Typo.rowTitle)
                    .foregroundStyle(quiet ? Palette.secondary : Palette.text)
                Text(line).font(Typo.caption)
                    .foregroundStyle(tone)
                    .fixedSize(horizontal: false, vertical: true)
            }
            .accessibilityElement(children: .ignore)
            .accessibilityLabel("\(step.title), \(OverviewStepWords.state(step.state)). \(line)")
            Spacer(minLength: Gap.s)
            if running && step.canSkip {
                Button(OverviewText.skipButton) { Task { await model.skip(step.id) } }
                    .buttonStyle(ChipButtonStyle())
                    .accessibilityLabel("Skip \(step.title)")
                    .recordFrame("overview-skip:\(step.id)")
            }
            mark.frame(width: 24, height: 24)
        }
        .padding(.horizontal, Gap.m).padding(.vertical, Gap.cozy)
        .rowCard(interactive: false)
        .motion(.standard, value: step.state)
        .accessibilityElement(children: .contain)
    }

    private var tone: Color {
        switch step.state {
        case .failed: Palette.text
        case .timedOut, .busy: Palette.secondary
        case .waiting, .skipped, .cancelled: Palette.tertiary
        default: Palette.secondary
        }
    }

    @ViewBuilder private var mark: some View {
        switch step.state {
        case .waiting:
            Circle().strokeBorder(Palette.tertiary.opacity(0.7), lineWidth: 1.5).frame(width: 14, height: 14)
        case .running:
            Spinner().scaleEffect(0.42).frame(width: 24, height: 24)
        case .done:
            Image(systemName: "checkmark.circle").font(Typo.icon(.xxl)).foregroundStyle(Palette.good)
                .transition(.scale(scale: 0.4).combined(with: .opacity))
        case .failed:
            Image(systemName: "xmark.octagon").font(Typo.icon(.xxl)).foregroundStyle(Palette.bad)
        case .timedOut:
            Image(systemName: "clock").font(Typo.icon(.xxl)).foregroundStyle(Palette.secondary)
        case .skipped:
            Image(systemName: "forward.end").font(Typo.icon(.l)).foregroundStyle(Palette.secondary)
        case .busy:
            Image(systemName: "hourglass").font(Typo.icon(.xxl)).foregroundStyle(Palette.secondary)
        case .cancelled:
            Image(systemName: "slash.circle").font(Typo.icon(.xxl)).foregroundStyle(Palette.secondary)
        case .unrecognised:
            Image(systemName: "questionmark.circle").font(Typo.icon(.xxl)).foregroundStyle(Palette.secondary)
        }
    }
}

// MARK: Running

struct OverviewRunningView: View {
    let model: OverviewModel
    let done: Int
    let total: Int
    let current: String
    /// The value carried by the state, never `model.dryRun`.
    let dryRun: Bool

    var body: some View {
        let preparing = model.isPreparingPlan
        VStack(spacing: Gap.l) {
            Spacer(minLength: 0)
            ScanPulse(symbol: dryRun ? "doc.text.magnifyingglass" : "sparkles")
                .scaleEffect(0.8).frame(width: 200, height: 200)
            Text(preparing ? "Preparing the plan\u{2026}" : (dryRun ? "Dry run in progress" : "Cleaning")).font(Typo.title).foregroundStyle(Palette.text)
                .accessibilityAddTraits(.isHeader)
            if dryRun && !preparing {
                Text("Nothing is being removed.").font(Typo.lead).foregroundStyle(Palette.secondary)
            }
            if preparing {
                Text("Preen checks each item before it removes anything.").font(Typo.lead).foregroundStyle(Palette.secondary)
                    .multilineTextAlignment(.center).frame(maxWidth: 480)
                    .fixedSize(horizontal: false, vertical: true)
            } else {
                VStack(spacing: Gap.s) {
                    ProgressBar(fraction: total == 0 ? 0 : Double(done) / Double(total)).frame(maxWidth: 480)
                    Text("\(done.formatted()) of \(total.formatted())").font(Typo.lead).foregroundStyle(Palette.text).monospacedDigit()
                        .contentTransition(.numericText(value: Double(done)))
                        .motion(.roll, value: done)
                    Text(current.isEmpty ? " " : DisplayText.path(current)).font(Typo.path)
                        .foregroundStyle(Palette.secondary).lineLimit(1).truncationMode(.middle).frame(maxWidth: 560)
                }
                .accessibilityElement(children: .combine)
                .accessibilityLabel("\(done) of \(total) done")
            }
            StopButton(title: preparing ? "Stop" : "Stop After This Item", stopping: model.isStopping, escapeStops: false) {
                Task { await model.cancel() }
            }
            .accessibilityLabel(model.isStopping ? "Stopping" : "Stop after the item being cleaned")
            .recordFrame("overview-stop-run")
            Spacer(minLength: 0)
        }
        .padding(Gap.xl)
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .scrolling()
    }
}

// MARK: Messages

/// A scan that is too old, a plan that ran out, or a failure: a message and one obvious button.
struct OverviewMessageView: View {
    enum Kind {
        case needsNewScan(OverviewModel.NewScanReason)
        case failed(message: String, tail: [String])
    }
    let model: OverviewModel
    let kind: Kind
    @State private var showLog = false
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    private var mark: CategoryStyle {
        switch kind {
        case .needsNewScan: CategorySymbol.needsNewScan
        case .failed: CategorySymbol.failed
        }
    }

    private var heading: String {
        switch kind {
        case .needsNewScan: EngineText.scanTooOldTitle
        case .failed: model.engineStopped ? "Preen's helper stopped" : "Something went wrong"
        }
    }

    private var message: String {
        switch kind {
        case .needsNewScan(let r): OverviewText.newScanText(r)
        case .failed(let m, _): m
        }
    }

    private var tail: [String] {
        if case .failed(_, let t) = kind { t } else { [] }
    }

    var body: some View {
        Scroller(centered: true) {
            VStack(spacing: Gap.l) {
                CategoryTile(mark, size: TileSide.message)
                Text(heading).font(Typo.title).foregroundStyle(Palette.text).accessibilityAddTraits(.isHeader)
                Text(message).font(Typo.lead).foregroundStyle(Palette.secondary)
                    .multilineTextAlignment(.center).frame(maxWidth: Metrics.readable).textSelection(.enabled)
                    .fixedSize(horizontal: false, vertical: true)
                if !tail.isEmpty { log }
                HStack(spacing: Gap.m) {
                    if stopped {
                        Button(EngineText.restartButton) { Task { await model.restart() } }
                            .buttonStyle(PillButtonStyle())
                            .keyboardShortcut(.defaultAction)
                            .recordFrame("overview-message-restart")
                    } else {
                        // An old scan has one way on: scan again.
                        if case .failed = kind {
                            Button(OverviewText.startOverButton) { model.startOver() }
                                .buttonStyle(PillButtonStyle(prominent: false))
                                .recordFrame("overview-message-start-over")
                        }
                        Button(againTitle) { Task { model.startOver(); await model.scan() } }
                            .buttonStyle(PillButtonStyle())
                            .keyboardShortcut(.defaultAction)
                            .recordFrame("overview-message-again")
                    }
                }
            }
            .padding(Gap.xl)
            .frame(maxWidth: .infinity)
        }
    }

    /// True when Preen's helper stopped and a restart is on offer.
    private var stopped: Bool {
        if case .failed = kind { return model.engineStopped && model.canRestart }
        return false
    }

    private var againTitle: String {
        if case .failed = kind { "Try Again" } else { OverviewText.scanAgainButton }
    }

    private var log: some View {
        VStack(alignment: .center, spacing: Gap.s) {
            Button {
                withMotion(.snappy, reduce: reduceMotion) { showLog.toggle() }
            } label: {
                HStack(spacing: Gap.tight) {
                    Image(systemName: "chevron.right").font(Typo.icon(.xs))
                        .rotationEffect(.degrees(showLog ? 90 : 0))
                        .motion(.snappy, value: showLog)
                    Text(showLog ? "Hide Details" : "Show Details")
                }
                .font(Typo.buttonSmall).foregroundStyle(Palette.secondary)
                .contentShape(Rectangle())
            }
            .buttonStyle(PressableStyle())
            .accessibilityLabel("Details")
            .accessibilityValue(showLog ? "Open" : "Closed")
            if showLog {
                VStack(alignment: .leading, spacing: Gap.xs) {
                    Text("Details").font(Typo.captionStrong).foregroundStyle(Palette.secondary)
                    LogLines(lines: tail)
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                .transition(reduceMotion ? .opacity : .reveal)
            }
        }
        .frame(maxWidth: 640)
    }
}
