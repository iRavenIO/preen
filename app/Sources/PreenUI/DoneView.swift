import SwiftUI
import AppKit
import PreenKit

struct DoneView: View {
    let model: ModuleModel
    let report: DoneReport
    @State private var open: Set<String> = ["skipped", "failed"]
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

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
            DoneMark(dryRun: report.dryRun)
            VStack(alignment: .leading, spacing: Gap.xs) {
                Text(report.dryRun ? "Dry run finished" : "All done")
                    .font(Typo.title).foregroundStyle(Palette.text)
                Text(report.dryRun ? "Space that would be freed" : "Space freed")
                    .font(Typo.heading).foregroundStyle(Palette.secondary).padding(.top, Gap.xs)
                HeroSize(bytes: report.freedBytes)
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
                withMotion(.snappy, reduce: reduceMotion) {
                    if isOpen { open.remove(g.state) } else { open.insert(g.state) }
                }
            } label: {
                HStack(spacing: Gap.s) {
                    Image(systemName: "chevron.right").font(Typo.icon(.s, .bold))
                        .rotationEffect(.degrees(isOpen ? 90 : 0))
                        .motion(.snappy, value: isOpen)
                        .frame(width: 12)
                    CategoryTile(CategorySymbol.outcome(g.state), size: TileSide.list)
                    Text("\(title(g.state)) (\(g.items.count))").font(Typo.heading)
                    Spacer()
                }
                .foregroundStyle(Palette.text)
                .contentShape(Rectangle())
            }
            .buttonStyle(PressableStyle())
            .accessibilityValue(isOpen ? "Shown" : "Hidden")
            if isOpen {
                VStack(alignment: .leading, spacing: Gap.s) {
                    ForEach(Array(g.items.prefix(Metrics.maxListedOutcomes).enumerated()), id: \.offset) { _, o in
                        VStack(alignment: .leading, spacing: Gap.xxs) {
                            HStack {
                                Text(o.label.isEmpty ? Format.name(o.path) : o.label).font(Typo.bodyMedium).foregroundStyle(Palette.text)
                                Spacer()
                                if o.bytes > 0 { Text(Format.size(o.bytes)).font(Typo.caption).foregroundStyle(Palette.secondary) }
                            }
                            Text(o.path).font(Typo.path).foregroundStyle(Palette.secondary)
                                .lineLimit(1).truncationMode(.middle)
                            if !o.reasonText.isEmpty { ReasonLine(text: o.reasonText, tier: tier(for: g.state)) }
                        }
                    }
                    if g.items.count > Metrics.maxListedOutcomes {
                        Text("and \(g.items.count - Metrics.maxListedOutcomes) more. The operations log lists all of them.")
                            .font(Typo.caption).foregroundStyle(Palette.secondary)
                    }
                }
                .transition(reduceMotion ? .opacity : .reveal)
            }
        }
        .padding(Gap.m).frame(maxWidth: .infinity, alignment: .leading).tile()
    }

    /// How serious the line under an item is: from the section it is in.
    private func tier(for state: String) -> ReasonTier {
        switch state {
        case "failed": .failed
        case "skipped": .caution
        default: .note
        }
    }

    private var rejected: some View {
        VStack(alignment: .leading, spacing: Gap.s) {
            HStack(spacing: Gap.s) {
                CategoryTile(CategorySymbol.outcome("rejected"), size: TileSide.list)
                Text("Not accepted (\(report.rejections.count))").font(Typo.heading)
                    .foregroundStyle(Palette.text)
            }
            ForEach(Array(report.rejections.prefix(Metrics.maxListedOutcomes).enumerated()), id: \.offset) { _, r in
                VStack(alignment: .leading, spacing: Gap.xxs) {
                    Text(r.title.isEmpty ? Format.name(r.path) : r.title).font(Typo.bodyMedium)
                        .foregroundStyle(Palette.text)
                    Text(r.path).font(Typo.path).foregroundStyle(Palette.secondary)
                        .lineLimit(1).truncationMode(.middle)
                    ReasonLine(text: r.detail.isEmpty ? r.reason : "\(r.reason): \(r.detail)", tier: .caution)
                }
            }
        }
        .padding(Gap.m).frame(maxWidth: .infinity, alignment: .leading).tile()
    }
}

/// The mark of a finished run. The circle grows, the tick draws itself, a soft
/// glow rises and fades, and the trackpad gives one tap. With Reduce Motion
/// the mark stands at once; in pictures it is shown at rest.
struct DoneMark: View {
    var dryRun: Bool
    @Environment(\.staticRender) private var staticRender
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @State private var appeared = false
    @State private var glow = 0.0

    var body: some View {
        let on = appeared || staticRender || reduceMotion
        ZStack {
            Circle().fill(RadialGradient(colors: [Palette.good.opacity(0.5), .clear], center: .center,
                                         startRadius: 0, endRadius: 70))
                .frame(width: 140, height: 140).opacity(glow)
            Circle().fill(Palette.good.opacity(0.16))
                .overlay(Circle().strokeBorder(Palette.good.opacity(0.5), lineWidth: 1.5))
                .frame(width: 76, height: 76)
                .scaleEffect(on ? 1 : 0.6)
                .animation(Motion.emphasis, value: appeared)
            if dryRun {
                Image(systemName: "doc.text.magnifyingglass")
                    .font(Typo.art(30, .semibold)).foregroundStyle(Palette.good)
                    .symbolEffect(.bounce, value: appeared)
            } else {
                CheckShape().trim(from: 0, to: on ? 1 : 0)
                    .stroke(Palette.good, style: StrokeStyle(lineWidth: 5, lineCap: .round, lineJoin: .round))
                    .frame(width: 30, height: 22)
                    .animation(Motion.draw.delay(0.1), value: appeared)
            }
        }
        .frame(width: 76, height: 76)
        .sensoryFeedback(.success, trigger: appeared)
        .onAppear {
            guard !staticRender, !appeared else { return }
            appeared = true
            guard !reduceMotion else { return }
            withAnimation(Motion.glowIn) { glow = 0.5 }
        }
        .task(id: appeared) {
            guard appeared, !reduceMotion else { return }
            try? await Task.sleep(for: .milliseconds(450))
            withAnimation(Motion.glowOut) { glow = 0 }
        }
        .accessibilityHidden(true)
    }
}

/// A tick, as a line that can be drawn with `trim`.
struct CheckShape: Shape {
    func path(in r: CGRect) -> Path {
        var p = Path()
        p.move(to: CGPoint(x: r.minX, y: r.minY + r.height * 0.55))
        p.addLine(to: CGPoint(x: r.minX + r.width * 0.36, y: r.maxY))
        p.addLine(to: CGPoint(x: r.maxX, y: r.minY))
        return p
    }
}

struct Counter: View {
    var label: String
    var value: Int
    var tint: Color
    var symbol: String? = nil
    var body: some View {
        VStack(alignment: .leading, spacing: Gap.xs) {
            HStack(spacing: Gap.tight) {
                if let symbol {
                    Image(systemName: symbol).font(Typo.icon(.s, .semibold))
                        .foregroundStyle(value == 0 ? Palette.tertiary : tint).accessibilityHidden(true)
                }
                Text(label).font(Typo.caption).foregroundStyle(Palette.secondary)
            }
            Text("\(value)").font(Typo.tileFigure)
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
