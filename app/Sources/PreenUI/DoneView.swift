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
                    hero
                    if report.dryRun {
                        Banner(kind: .info, text: "Dry run: nothing was removed. This is what a real clean would have done.")
                    }
                    if let w = report.warning { Banner(kind: .warning, text: w) }
                    if !report.partlyDeleted.isEmpty {
                        Banner(kind: .bad, text: DoneText.partlyDeleted(report.partlyDeleted.count))
                    }
                    if !report.notDeleted.isEmpty {
                        Banner(kind: .warning, text: DoneText.notDeleted(report.notDeleted.count))
                    }
                    if let n = model.notice { Banner(kind: .bad, text: n) }
                    counts
                    if !report.apps.isEmpty { AppOutcomesView(apps: report.apps) }
                    ForEach(report.resultsByState, id: \.state) { g in outcomeSection(g) }
                    if !report.rejections.isEmpty { rejected }
                }
                .padding(.horizontal, Gap.xl).padding(.vertical, Gap.l)
            }
            Divider().overlay(Palette.hairline)
            HStack {
                Button("Show Log in Finder") { LogReveal.show(path: model.logPath) }.buttonStyle(ChipButtonStyle())
                Spacer()
                Button("Done") { model.startOver() }.buttonStyle(PillButtonStyle()).keyboardShortcut(.defaultAction)
            }
            .padding(.horizontal, Gap.xl).padding(.vertical, Gap.m)
            .background(Color.black.opacity(0.12))
        }
    }

    /// What the run freed comes first: the title, the figure, then the free space.
    private var hero: some View {
        HStack(alignment: .center, spacing: Gap.l) {
            ZStack {
                Circle().fill(Palette.good.opacity(0.16))
                Circle().strokeBorder(Palette.good.opacity(0.5), lineWidth: 1.5)
                Image(systemName: report.dryRun ? "doc.text.magnifyingglass" : "checkmark")
                    .font(.system(size: 30, weight: .semibold)).foregroundStyle(Palette.good)
            }
            .frame(width: 76, height: 76)
            .accessibilityHidden(true)
            VStack(alignment: .leading, spacing: Gap.xs) {
                Text(report.dryRun ? "Dry run finished" : "All done")
                    .font(Typo.title).foregroundStyle(Palette.text)
                Text(report.dryRun ? "Space that would be freed" : "Space freed")
                    .font(Typo.heading).foregroundStyle(Palette.secondary).padding(.top, Gap.xs)
                Text(Format.size(report.freedBytes)).font(.system(size: 48, weight: .bold, design: .rounded))
                    .foregroundStyle(Palette.text).monospacedDigit()
                if report.deletedPermanently > 0 {
                    Text("\(Format.size(report.deletedPermanentlyBytes)) \(report.dryRun ? "would be deleted" : "was deleted") permanently. The Trash has no copy.")
                        .font(Typo.body).foregroundStyle(Palette.secondary)
                }
                if report.trashedBytes > 0 {
                    Text("\(Format.size(report.trashedBytes)) \(report.dryRun ? "would go" : "went") to the Trash. It is freed when the Trash is emptied.")
                        .font(Typo.body).foregroundStyle(Palette.secondary)
                }
                if let b = report.freeBefore { Text("Free space before: \(freeText(b))").font(Typo.body).foregroundStyle(Palette.secondary) }
                if let a = report.freeAfter { Text("Free space after: \(freeText(a))").font(Typo.body).foregroundStyle(Palette.secondary) }
            }
            Spacer(minLength: 0)
        }
        .padding(Gap.l).frame(maxWidth: .infinity, alignment: .leading).tile()
        .accessibilityElement(children: .contain)
    }

    private var counts: some View {
        let dry = report.dryRun
        return HStack(spacing: Gap.m) {
            Counter(label: dry ? "Would delete" : "Deleted", value: report.deletedPlain, tint: Palette.good, symbol: "trash")
            if report.deletedPermanently > 0 {
                Counter(label: dry ? "Would delete permanently" : "Deleted permanently", value: report.deletedPermanently,
                        tint: Palette.warn, symbol: "trash.fill")
            }
            Counter(label: dry ? "Would move to Trash" : "Moved to Trash", value: report.trashed, tint: Palette.good, symbol: "arrow.uturn.backward")
            Counter(label: "Skipped", value: report.skipped, tint: Palette.warn, symbol: "forward.end")
            Counter(label: "Failed", value: report.failed, tint: Palette.bad, symbol: "xmark.circle")
        }
    }

    private func freeText(_ f: FreeBody) -> String {
        var s = Format.size(f.raw)
        if let p = f.withPurgeable { s += " (\(Format.size(p)) with purgeable)" }
        return s
    }

    private func title(_ state: String) -> String {
        switch state {
        case "deleted": report.dryRun ? "Would be deleted" : "Deleted"
        case "deleted-permanently": report.dryRun ? "Would be deleted permanently" : "Deleted permanently"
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
                        .frame(width: 12)
                    Text("\(title(g.state)) (\(g.items.count))").font(Typo.heading)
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
                        if !o.reasonText.isEmpty { ReasonLine(text: o.reasonText) }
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
                    ReasonLine(text: r.detail.isEmpty ? r.reason : "\(r.reason): \(r.detail)")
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
    var symbol: String? = nil
    var body: some View {
        VStack(alignment: .leading, spacing: Gap.xs) {
            HStack(spacing: Gap.xs + 2) {
                if let symbol {
                    Image(systemName: symbol).font(.system(size: 11, weight: .semibold))
                        .foregroundStyle(value == 0 ? Palette.tertiary : tint).accessibilityHidden(true)
                }
                Text(label).font(Typo.caption).foregroundStyle(Palette.secondary)
            }
            Text("\(value)").font(.system(size: 28, weight: .bold, design: .rounded))
                .foregroundStyle(value == 0 ? Palette.secondary : tint).monospacedDigit()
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

/// Words of the Done screen for a permanent run.
enum DoneText {
    static func notDeleted(_ n: Int) -> String {
        n == 1 ? "1 item was not deleted. It is still there." : "\(n) items were not deleted. They are still there."
    }
    static func partlyDeleted(_ n: Int) -> String {
        (n == 1 ? "1 item was only partly deleted. What went cannot be put back, and the Trash has no copy of it. The engine's words are under Failed."
                : "\(n) items were only partly deleted. What went cannot be put back, and the Trash has no copy of it. The engine's words are under Failed.")
    }
}
