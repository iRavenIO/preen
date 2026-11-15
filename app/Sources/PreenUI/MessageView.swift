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

    var body: some View {
        Scroller {
            VStack(spacing: Gap.l) {
                AlertMark()
                Text(heading).font(.system(size: 28, weight: .semibold, design: .rounded)).foregroundStyle(Palette.text)
                Text(message).font(.system(size: 15, design: .rounded)).foregroundStyle(Palette.secondary)
                    .multilineTextAlignment(.center).frame(maxWidth: 560).textSelection(.enabled)
                if case .interrupted(_, _, let outcomes, let dry) = kind {
                    outcomeSummary(outcomes, dryRun: dry)
                    if !model.interruptedApps.isEmpty {
                        AppOutcomesView(apps: model.interruptedApps).frame(maxWidth: 640)
                    }
                    outcomeRemarks(outcomes)
                }
                if !tail.isEmpty {
                    VStack(alignment: .leading, spacing: Gap.xs) {
                        Text("Latest engine log").font(.system(size: 12, weight: .semibold)).foregroundStyle(Palette.secondary)
                        LogLines(lines: tail)
                    }
                    .frame(maxWidth: 640)
                }
                HStack(spacing: Gap.m) {
                    switch kind {
                    case .needsNewScan:
                        Button("Start Over") { model.startOver() }.buttonStyle(PillButtonStyle(prominent: false))
                        Button("Scan again") { again() }.buttonStyle(PillButtonStyle())
                    case .failed:
                        Button("Start Over") { model.startOver() }.buttonStyle(PillButtonStyle(prominent: false))
                        Button("Try Again") { again() }.buttonStyle(PillButtonStyle())
                    case .interrupted:
                        Button("Show Log in Finder") { LogReveal.show(path: model.logPath) }.buttonStyle(PillButtonStyle(prominent: false))
                        Button("Start Over") { model.startOver() }.buttonStyle(PillButtonStyle())
                    }
                }
            }
            .padding(Gap.xl)
            .frame(maxWidth: .infinity)
        }
    }

    private func again() { Task { model.startOver(); await model.scan() } }

    private var heading: String {
        switch kind {
        case .needsNewScan: "This scan is out of date"
        case .failed: "Something went wrong"
        case .interrupted(_, _, _, let dry): dry ? "The dry run was interrupted" : "The clean was interrupted"
        }
    }

    private var message: String {
        switch kind {
        case .needsNewScan: "A scan can only be used for a short time, so that nothing is removed on old information. Scan again to continue. Nothing was removed."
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
                        Text(o.label.isEmpty ? Format.name(o.path) : o.label)
                            .font(.system(size: 13, weight: .medium)).foregroundStyle(Palette.text)
                        ReasonLine(text: o.reasonText)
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
            Counter(label: "Skipped", value: count("skipped"), tint: Palette.warn)
            Counter(label: "Failed", value: count("failed"), tint: Palette.bad)
        }
        .frame(maxWidth: 640)
    }
}
