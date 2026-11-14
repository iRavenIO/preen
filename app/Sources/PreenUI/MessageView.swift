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
                if case .interrupted(_, _, let outcomes, let dry) = kind { outcomeSummary(outcomes, dryRun: dry) }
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
                        Button("Start Over") { model.startOver() }.buttonStyle(ChipButtonStyle())
                        Button("Scan again") { again() }.buttonStyle(PillButtonStyle())
                    case .failed:
                        Button("Start Over") { model.startOver() }.buttonStyle(ChipButtonStyle())
                        Button("Try Again") { again() }.buttonStyle(PillButtonStyle())
                    case .interrupted:
                        Button("Show Log in Finder") { LogReveal.show(path: model.logPath) }.buttonStyle(ChipButtonStyle())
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

    private func outcomeSummary(_ outcomes: [ItemOutcome], dryRun: Bool) -> some View {
        let count = { (s: String) in outcomes.filter { $0.state == s }.count }
        return HStack(spacing: Gap.m) {
            Counter(label: dryRun ? "Would be deleted" : "Deleted", value: count("deleted"), tint: Palette.good)
            Counter(label: dryRun ? "Would move to the Trash" : "Moved to Trash", value: count("trashed"), tint: Palette.good)
            Counter(label: "Skipped", value: count("skipped"), tint: Palette.warn)
            Counter(label: "Failed", value: count("failed"), tint: Palette.bad)
        }
        .frame(maxWidth: 640)
    }
}
