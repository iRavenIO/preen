import SwiftUI
import PreenKit

/// Needs new scan, failed and interrupted: a message and a way out.
struct MessageView: View {
    enum Kind {
        case needsNewScan
        case failed(message: String, tail: [String])
        case interrupted(message: String, tail: [String], outcomes: [ItemOutcome], dryRun: Bool)
    }
    /// What the message needs from the screen's model. A module and the Large Files screen both give it.
    struct Context {
        var logPath: String?
        var engineStopped: Bool
        var canRestart: Bool
        var interruptedApps: [AppOutcome] = []
        var interruptedOwnerLines: [String] = []
        var restart: () async -> Void
        var startOver: @MainActor () -> Void
        var scanAgain: @MainActor () async -> Void
    }
    private let makeContext: @MainActor () -> Context
    private var model: Context { makeContext() }
    let kind: Kind

    init(model: ModuleModel, kind: Kind) {
        self.kind = kind
        self.makeContext = {
            Context(logPath: model.logPath, engineStopped: model.engineStopped, canRestart: model.canRestart,
                    interruptedApps: model.interruptedApps,
                    interruptedOwnerLines: model.interruptedOwnerLines, restart: { await model.restart() },
                    startOver: { model.startOver() }, scanAgain: { model.startOver(); await model.scan() })
        }
    }

    init(context: @escaping @MainActor () -> Context, kind: Kind) { self.kind = kind; self.makeContext = context }

    @State private var showLog = false
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    /// The picture of the message: a line icon on the quiet ground of its state.
    private var mark: CategoryStyle {
        switch kind {
        case .needsNewScan: CategorySymbol.needsNewScan
        case .failed: CategorySymbol.failed
        case .interrupted: CategorySymbol.interrupted
        }
    }

    var body: some View {
        Scroller(centered: true) {
            VStack(spacing: Gap.l) {
                CategoryTile(mark, size: TileSide.message, centred: true, flat: true)
                Text(heading).font(Typo.title).foregroundStyle(Palette.text)
                Text(message).font(Typo.lead).foregroundStyle(Palette.secondary)
                    .multilineTextAlignment(.center).frame(maxWidth: Metrics.readable).textSelection(.enabled)
                if case .interrupted(_, _, let outcomes, let dry) = kind {
                    outcomeSummary(outcomes, dryRun: dry)
                    if !model.interruptedApps.isEmpty {
                        AppOutcomesView(apps: model.interruptedApps).frame(maxWidth: 640)
                    }
                    outcomeRemarks(outcomes)
                    ForEach(model.interruptedOwnerLines, id: \.self) { line in
                        Text(line).font(Typo.body).foregroundStyle(Palette.secondary)
                            .multilineTextAlignment(.center).frame(maxWidth: Metrics.readable)
                    }
                }
                if !tail.isEmpty {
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
                HStack(spacing: Gap.m) {
                    switch kind {
                    case .needsNewScan:
                        Button(EngineText.scanAgainButton) { again() }.buttonStyle(PillButtonStyle())
                            .keyboardShortcut(.defaultAction)
                            .recordFrame("message-scan-again")
                    case .failed:
                        if stopped {
                            restartButton
                        } else {
                            Button("Start Over") { model.startOver() }.buttonStyle(PillButtonStyle(prominent: false))
                            Button("Try Again") { again() }.buttonStyle(PillButtonStyle())
                                .keyboardShortcut(.defaultAction)
                                .recordFrame("message-try-again")
                        }
                    case .interrupted:
                        Button("Show Log") { LogReveal.show(path: model.logPath) }.buttonStyle(PillButtonStyle(prominent: false))
                        if stopped { restartButton } else {
                            Button("Start Over") { model.startOver() }.buttonStyle(PillButtonStyle())
                                .keyboardShortcut(.defaultAction)
                        }
                    }
                }
            }
            .padding(Gap.xl)
            .frame(maxWidth: .infinity)
        }
    }

    /// True when Preen's helper stopped and a restart is on offer.
    private var stopped: Bool { model.engineStopped && model.canRestart }

    private var restartButton: some View {
        Button(EngineText.restartButton) { Task { await model.restart() } }
            .buttonStyle(PillButtonStyle())
            .keyboardShortcut(.defaultAction)
            .recordFrame("message-restart")
    }

    private func again() { Task { await model.scanAgain() } }

    private var heading: String {
        switch kind {
        case .needsNewScan: EngineText.scanTooOldTitle
        case .failed: model.engineStopped ? "Preen's helper stopped" : "Something went wrong"
        case .interrupted(_, _, _, let dry): dry ? "The dry run was interrupted" : "The clean was interrupted"
        }
    }

    private var message: String {
        switch kind {
        case .needsNewScan: EngineText.scanTooOld
        case .failed(let m, _): m
        case .interrupted(let m, _, _, _): m
        }
    }

    private var tail: [String] {
        switch kind {
        case .needsNewScan: []
        case .failed(_, let t): t
        case .interrupted(_, let t, _, _): t
        }
    }

    /// The items the engine reported with a reason or a remark, such as a
    /// command that failed and left its item in place.
    @ViewBuilder private func outcomeRemarks(_ outcomes: [ItemOutcome]) -> some View {
        let remarks = outcomes.filter { !$0.reasonText.isEmpty }
        if !remarks.isEmpty {
            VStack(alignment: .leading, spacing: Gap.s) {
                ForEach(Array(remarks.prefix(Metrics.maxListedOutcomes).enumerated()), id: \.offset) { _, o in
                    VStack(alignment: .leading, spacing: 2) {
                        Text((o.label.isEmpty ? Format.name(o.path) : o.label).shownName)
                            .font(Typo.bodyMedium).foregroundStyle(Palette.text)
                        ReasonLine(text: o.reasonText, tier: o.state == "failed" ? .failed : .caution)
                    }
                }
                if remarks.count > Metrics.maxListedOutcomes {
                    Text("and \(remarks.count - Metrics.maxListedOutcomes) more").font(Typo.caption).foregroundStyle(Palette.secondary)
                }
            }
            .padding(Gap.m).frame(maxWidth: 640, alignment: .leading).tile()
        }
    }

    private func outcomeSummary(_ outcomes: [ItemOutcome], dryRun: Bool) -> some View {
        let count = { (s: String) in outcomes.filter { $0.state == s }.count }
        return HStack(spacing: Gap.m) {
            Counter(label: dryRun ? "Would be deleted" : "Deleted",
                    value: outcomes.filter { $0.state == "deleted" && !$0.isPermanent }.count)
            if outcomes.contains(where: { $0.isPermanent && $0.state == "deleted" }) {
                Counter(label: dryRun ? "Would be deleted permanently" : "Deleted permanently",
                        value: outcomes.filter { $0.state == "deleted" && $0.isPermanent }.count)
            }
            Counter(label: dryRun ? "Would move to the Trash" : "Moved to Trash", value: count("trashed"))
            Counter(label: "Left alone", value: count("skipped"))
            Counter(label: "Failed", value: count("failed"), failure: true)
        }
        .frame(maxWidth: 640)
    }
}
