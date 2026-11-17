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

/// The opening moment: a round Scan button, one line about what is looked at,
/// and the steps as small tiles.
struct OverviewStartView: View {
    let app: AppModel
    let model: OverviewModel
    @Environment(\.staticRender) private var staticRender
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @State private var breathe = false

    var body: some View {
        Scroller(centered: true) {
            VStack(spacing: Gap.l) {
                VStack(spacing: Gap.s) {
                    Text(OverviewText.title).font(Typo.display).foregroundStyle(Palette.text)
                    Text(OverviewText.subtitle).font(Typo.lead).foregroundStyle(Palette.secondary)
                        .multilineTextAlignment(.center).frame(maxWidth: 460)
                        .fixedSize(horizontal: false, vertical: true)
                }
                scanButton
                steps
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
            .padding(Gap.xl)
            .frame(maxWidth: .infinity)
        }
    }

    private var scanButton: some View {
        let moves = !staticRender && !reduceMotion
        return ZStack {
            Circle().strokeBorder(Palette.lilac.opacity(0.10), lineWidth: 1)
                .frame(width: 214, height: 214).scaleEffect(moves && breathe ? 1.06 : 1)
            Circle().strokeBorder(Palette.lilac.opacity(0.06), lineWidth: 1)
                .frame(width: 270, height: 270).scaleEffect(moves && breathe ? 1.04 : 1)
            Button { Task { await model.scan() } } label: {
                Text(OverviewText.scanButton).font(Typo.scan)
                    .foregroundStyle(Palette.text)
                    .frame(width: Metrics.scanButton, height: Metrics.scanButton)
            }
            .buttonStyle(ScanButtonStyle())
            .keyboardShortcut(.defaultAction)
            .accessibilityLabel("Scan the whole Mac")
            .recordFrame("overview-scan")
        }
        .frame(width: 270, height: 236)
        .animation(moves ? Motion.breathe : nil, value: breathe)
        .onAppear { if moves { breathe = true } }
    }

    /// The steps, in the order they run, as small tiles in rows of four.
    private var steps: some View {
        let list = model.startSteps
        let rows = stride(from: 0, to: list.count, by: 4).map { Array(list[$0..<min($0 + 4, list.count)]) }
        return VStack(spacing: Gap.s) {
            Text("What it looks at").font(Typo.section).textCase(.uppercase).tracking(0.6)
                .foregroundStyle(Palette.tertiary)
            ForEach(Array(rows.enumerated()), id: \.offset) { r, row in
                HStack(spacing: Gap.s) {
                    ForEach(Array(row.enumerated()), id: \.element.id) { c, step in
                        HStack(spacing: Gap.s) {
                            CategoryTile(CategorySymbol.module(step.id), size: TileSide.list)
                            Text(step.name).font(Typo.bodyMedium).foregroundStyle(Palette.text).lineLimit(1)
                        }
                        .padding(.leading, Gap.xs).padding(.trailing, Gap.sm).padding(.vertical, Gap.xs)
                        .background(Capsule().fill(Palette.row))
                        .overlay(Capsule().strokeBorder(Palette.hairline, lineWidth: 1))
                        .risesIn(index: r * 4 + c)
                    }
                }
            }
        }
        .frame(maxWidth: .infinity)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel("The scan looks at " + list.map(\.name).joined(separator: ", "))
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
                    VStack(spacing: Gap.tight) {
                        ForEach(model.steps) { step in
                            OverviewStepRowView(model: model, step: step)
                        }
                    }
                    .accessibilityElement(children: .contain)
                    .accessibilityLabel("Steps of the scan")
                }
                .padding(.horizontal, Gap.xl).padding(.vertical, Gap.l)
                .frame(maxWidth: 760, alignment: .leading)
                .frame(maxWidth: .infinity)
            }
            Divider().overlay(Palette.hairline)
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

    private var header: some View {
        HStack(alignment: .center, spacing: Gap.l) {
            ScanPulse(symbol: "gauge.with.dots.needle.67percent")
                .scaleEffect(0.52).frame(width: 130, height: 130)
            VStack(alignment: .leading, spacing: Gap.xs) {
                Text(OverviewText.scanning).font(Typo.title).foregroundStyle(Palette.text)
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

    private var bar: some View {
        let ended = model.steps.filter { $0.state.isEnded }.count
        return HStack(spacing: Gap.m) {
            Text("\(ended) of \(model.steps.count) steps finished").font(Typo.body)
                .foregroundStyle(Palette.secondary).monospacedDigit()
            Spacer()
            StopButton(title: OverviewText.stopButton, stopping: model.isStopping) { Task { await model.cancel() } }
                .accessibilityLabel(model.isStopping ? "Stopping" : "Stop the scan")
                .recordFrame("overview-stop")
        }
        .padding(.horizontal, Gap.xl).padding(.vertical, Gap.m)
        .background(Color.black.opacity(0.12))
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
            CategoryTile(CategorySymbol.module(step.id), size: TileSide.row, dimmed: quiet)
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
        .rowCard(tint: running ? Palette.lilac.opacity(0.10) : nil, interactive: false)
        .overlay(RoundedRectangle(cornerRadius: Radius.small, style: .continuous)
            .strokeBorder(Palette.lilac.opacity(running ? 0.55 : 0), lineWidth: 1.5))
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
            Image(systemName: "checkmark.circle.fill").font(Typo.icon(.xxl, .regular)).foregroundStyle(Palette.good)
                .transition(.scale(scale: 0.4).combined(with: .opacity))
        case .failed:
            Image(systemName: "xmark.octagon.fill").font(Typo.icon(.xxl, .regular)).foregroundStyle(Palette.bad)
        case .timedOut:
            Image(systemName: "clock.fill").font(Typo.icon(.xxl, .regular)).foregroundStyle(Palette.secondary)
        case .skipped:
            Image(systemName: "forward.end.fill").font(Typo.icon(.l, .regular)).foregroundStyle(Palette.secondary)
        case .busy:
            Image(systemName: "hourglass").font(Typo.icon(.xxl, .regular)).foregroundStyle(Palette.secondary)
        case .cancelled:
            Image(systemName: "slash.circle").font(Typo.icon(.xxl, .regular)).foregroundStyle(Palette.secondary)
        case .unrecognised:
            Image(systemName: "questionmark.circle").font(Typo.icon(.xxl, .regular)).foregroundStyle(Palette.secondary)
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
                Text(heading).font(Typo.title).foregroundStyle(Palette.text)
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
                    Image(systemName: "chevron.right").font(Typo.icon(.xs, .bold))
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
