import SwiftUI
import PreenKit

/// Needs new scan, failed and interrupted: a message and a way out.
struct MessageView: View {
    enum Kind {
        case needsNewScan
        case failed(message: String, tail: [String])
        case interrupted(message: String, tail: [String], outcomes: [ItemOutcome], dryRun: Bool)
    }
    let model: ModuleModel
    let kind: Kind
    @State private var showLog = false
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    /// The picture of the message: a symbol tile, not a typed mark.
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
                CategoryTile(mark, size: TileSide.message)
                Text(heading).font(Typo.title).foregroundStyle(Palette.text)
                Text(message).font(Typo.lead).foregroundStyle(Palette.secondary)
                    .multilineTextAlignment(.center).frame(maxWidth: Metrics.readable).textSelection(.enabled)
                if case .interrupted(_, _, let outcomes, let dry) = kind {
                    outcomeSummary(outcomes, dryRun: dry)
                    if !model.interruptedApps.isEmpty {
                        AppOutcomesView(apps: model.interruptedApps).frame(maxWidth: 640)
                    }
                    outcomeRemarks(outcomes)
                }
                if !tail.isEmpty {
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

    private func again() { Task { model.startOver(); await model.scan() } }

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
            }
            .padding(Gap.m).frame(maxWidth: 640, alignment: .leading).tile()
        }
    }

    private func outcomeSummary(_ outcomes: [ItemOutcome], dryRun: Bool) -> some View {
        let count = { (s: String) in outcomes.filter { $0.state == s }.count }
        return HStack(spacing: Gap.m) {
            Counter(label: dryRun ? "Would be deleted" : "Deleted",
                    value: outcomes.filter { $0.state == "deleted" && !$0.isPermanent }.count, tint: Palette.good)
            if outcomes.contains(where: { $0.isPermanent && $0.state == "deleted" }) {
                Counter(label: dryRun ? "Would be deleted permanently" : "Deleted permanently",
                        value: outcomes.filter { $0.state == "deleted" && $0.isPermanent }.count, tint: Palette.warn)
            }
            Counter(label: dryRun ? "Would move to the Trash" : "Moved to Trash", value: count("trashed"), tint: Palette.good)
            Counter(label: "Left alone", value: count("skipped"), tint: Palette.warn)
            Counter(label: "Failed", value: count("failed"), tint: Palette.bad)
        }
        .frame(maxWidth: 640)
    }
}
