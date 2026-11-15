import SwiftUI
import AppKit
import PreenKit

struct DoneView: View {
    let model: ModuleModel
    let report: DoneReport
    @State private var open: Set<String> = ["skipped", "failed"]

    var body: some View {
        VStack(spacing: 0) {
            Scroller {
                VStack(alignment: .leading, spacing: Gap.l) {
                    Text(report.dryRun ? "Dry run finished" : "All done")
                        .font(.system(size: 30, weight: .semibold, design: .rounded)).foregroundStyle(Palette.text)
                    if report.dryRun {
                        Banner(kind: .info, text: "Dry run: nothing was removed. This is what a real clean would have done.")
                    }
                    if let w = report.warning { Banner(kind: .warning, text: w) }
                    if let n = model.notice { Banner(kind: .bad, text: n) }
                    if !report.apps.isEmpty { AppOutcomesView(apps: report.apps) }
                    counts
                    space
                    ForEach(report.resultsByState, id: \.state) { g in outcomeSection(g) }
                    if !report.rejections.isEmpty { rejected }
                }
                .padding(Gap.xl)
            }
            Divider().overlay(Palette.tileStroke)
            HStack {
                Button("Show Log in Finder") { LogReveal.show(path: model.logPath) }.buttonStyle(ChipButtonStyle())
                Spacer()
                Button("Done") { model.startOver() }.buttonStyle(PillButtonStyle()).keyboardShortcut(.defaultAction)
            }
            .padding(.horizontal, Gap.xl).padding(.vertical, Gap.m)
        }
    }

    private var counts: some View {
        let dry = report.dryRun
        return HStack(spacing: Gap.m) {
            Counter(label: dry ? "Would delete" : "Deleted", value: report.deleted, tint: Palette.good)
            Counter(label: dry ? "Would move to Trash" : "Moved to Trash", value: report.trashed, tint: Palette.good)
            Counter(label: "Skipped", value: report.skipped, tint: Palette.warn)
            Counter(label: "Failed", value: report.failed, tint: Palette.bad)
        }
    }

    private var space: some View {
        VStack(alignment: .leading, spacing: Gap.s) {
            Text(report.dryRun ? "Space that would be freed" : "Space freed")
                .font(.system(size: 13, weight: .medium)).foregroundStyle(Palette.secondary)
            Text(Format.size(report.freedBytes)).font(.system(size: 40, weight: .bold, design: .rounded))
                .foregroundStyle(Palette.text).monospacedDigit()
            if report.trashedBytes > 0 {
                Text("\(Format.size(report.trashedBytes)) \(report.dryRun ? "would go" : "went") to the Trash. It is freed when the Trash is emptied.")
                    .font(.system(size: 13)).foregroundStyle(Palette.secondary)
            }
            if let b = report.freeBefore { Text("Free space before: \(freeText(b))").font(.system(size: 13)).foregroundStyle(Palette.secondary) }
            if let a = report.freeAfter { Text("Free space after: \(freeText(a))").font(.system(size: 13)).foregroundStyle(Palette.secondary) }
        }
        .padding(Gap.m).frame(maxWidth: .infinity, alignment: .leading).tile()
    }

    private func freeText(_ f: FreeBody) -> String {
        var s = Format.size(f.raw)
        if let p = f.withPurgeable { s += " (\(Format.size(p)) with purgeable)" }
        return s
    }

    private func title(_ state: String) -> String {
        switch state {
        case "deleted": report.dryRun ? "Would be deleted" : "Deleted"
        case "trashed": report.dryRun ? "Would move to the Trash" : "Moved to the Trash"
        case "skipped": "Skipped"
        default: "Failed"
        }
    }

    private func outcomeSection(_ g: OutcomeGroup) -> some View {
        let isOpen = open.contains(g.state)
        return VStack(alignment: .leading, spacing: Gap.s) {
            Button {
                if isOpen { open.remove(g.state) } else { open.insert(g.state) }
            } label: {
                HStack(spacing: Gap.s) {
                    Image(systemName: isOpen ? "chevron.down" : "chevron.right").font(.system(size: 11, weight: .bold))
                    Text("\(title(g.state)) (\(g.items.count))").font(.system(size: 16, weight: .semibold, design: .rounded))
                    Spacer()
                }
                .foregroundStyle(Palette.text)
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            if isOpen {
                ForEach(Array(g.items.prefix(Metrics.maxListedOutcomes).enumerated()), id: \.offset) { _, o in
                    VStack(alignment: .leading, spacing: 2) {
                        HStack {
                            Text(o.label.isEmpty ? Format.name(o.path) : o.label).font(.system(size: 13, weight: .medium)).foregroundStyle(Palette.text)
                            Spacer()
                            if o.bytes > 0 { Text(Format.size(o.bytes)).font(.system(size: 12)).foregroundStyle(Palette.secondary) }
                        }
                        Text(o.path).font(.system(size: 11, design: .monospaced)).foregroundStyle(Palette.secondary)
                            .lineLimit(1).truncationMode(.middle)
                        if !o.reasonText.isEmpty { Text(o.reasonText).font(.system(size: 12)).foregroundStyle(Palette.warn) }
                    }
                }
                if g.items.count > Metrics.maxListedOutcomes {
                    Text("and \(g.items.count - Metrics.maxListedOutcomes) more. The operations log lists all of them.")
                        .font(.system(size: 12)).foregroundStyle(Palette.secondary)
                }
            }
        }
        .padding(Gap.m).frame(maxWidth: .infinity, alignment: .leading).tile()
    }

    private var rejected: some View {
        VStack(alignment: .leading, spacing: Gap.s) {
            Text("Not accepted (\(report.rejections.count))").font(.system(size: 16, weight: .semibold, design: .rounded))
                .foregroundStyle(Palette.text)
            ForEach(Array(report.rejections.prefix(Metrics.maxListedOutcomes).enumerated()), id: \.offset) { _, r in
                VStack(alignment: .leading, spacing: 2) {
                    Text(r.title.isEmpty ? Format.name(r.path) : r.title).font(.system(size: 13, weight: .medium))
                        .foregroundStyle(Palette.text)
                    Text(r.path).font(.system(size: 11, design: .monospaced)).foregroundStyle(Palette.secondary)
                        .lineLimit(1).truncationMode(.middle)
                    Text(r.detail.isEmpty ? r.reason : "\(r.reason): \(r.detail)").font(.system(size: 12))
                        .foregroundStyle(Palette.warn)
                }
            }
        }
        .padding(Gap.m).frame(maxWidth: .infinity, alignment: .leading).tile()
    }
}

struct Counter: View {
    var label: String
    var value: Int
    var tint: Color
    var body: some View {
        VStack(alignment: .leading, spacing: Gap.xs) {
            Text("\(value)").font(.system(size: 30, weight: .bold, design: .rounded))
                .foregroundStyle(value == 0 ? Palette.secondary : tint).monospacedDigit()
            Text(label).font(.system(size: 12, weight: .medium)).foregroundStyle(Palette.secondary)
        }
        .padding(Gap.m).frame(maxWidth: .infinity, alignment: .leading).tile()
        .accessibilityElement(children: .combine)
    }
}

/// Shows the operations log in Finder. The only file-system action in the app.
enum LogReveal {
    @MainActor static func show(path: String?) {
        NSWorkspace.shared.activateFileViewerSelecting([PreenKit.operationsLogURL(reported: path)])
    }
}
