import SwiftUI
import AppKit
import PreenKit

/// What the Done screen needs from the screen's model besides the report: the
/// notice, the log, the Restart button, and what Scan Again and Done do. A module
/// and the Large Files screen both give it.
struct DoneContext {
    var notice: String?
    var logPath: String?
    var engineStopped: Bool
    var canRestart: Bool
    var restart: () async -> Void
    var scanAgain: @MainActor () async -> Void
    var done: @MainActor () -> Void
    /// A line that says where the space comes back, from the engine's own words.
    var spaceNote: String? = nil
    /// False for a screen whose clean never deletes (Large Files is Trash only): the Deleted counter is not shown.
    var showsDeleted = true
    /// Puts back what the helper moved. Nil where there is none.
    var restores: RootRestoreModel? = nil
}

struct DoneView: View {
    let report: DoneReport
    /// Made when the view is drawn, so what the model says now (a notice, a stopped helper) shows at once.
    private let makeContext: @MainActor () -> DoneContext
    private var ctx: DoneContext { makeContext() }

    init(model: ModuleModel, report: DoneReport) {
        self.report = report
        // What the helper moved can be put back from its row, so that list is open when there is any.
        if report.results.contains(where: { $0.isSystem && $0.state == "trashed" && $0.restore?.available == true }) {
            _open = State(initialValue: ["failed", "left-alone", "trashed"])
        }
        self.makeContext = {
            DoneContext(notice: model.notice, logPath: model.logPath, engineStopped: model.engineStopped,
                        canRestart: model.canRestart, restart: { await model.restart() },
                        scanAgain: { model.startOver(); await model.scan() }, done: { model.leaveResult() },
                        restores: model.restores)
        }
    }

    init(report: DoneReport, context: @escaping @MainActor () -> DoneContext) { self.report = report; self.makeContext = context }

    @State private var open: Set<String> = ["failed", "left-alone"]
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    var body: some View {
        VStack(spacing: 0) {
            Scroller {
                VStack(alignment: .leading, spacing: Gap.l) {
                    hero
                    if report.dryRun {
                        Banner(kind: .info, text: "Dry run: nothing was removed. This is what a real clean would have done.")
                    }
                    if let w = report.warning { Banner(kind: report.cancelledBeforeRun ? .note : .warning, text: w) }
                    if let s = report.stoppedLine { Banner(kind: .info, text: s) }
                    if !report.partlyDeleted.isEmpty {
                        Banner(kind: .bad, text: DoneText.partlyDeleted(report.partlyDeleted.count))
                    }
                    if !report.notDeleted.isEmpty {
                        Banner(kind: .note, text: DoneText.notDeleted(report.notDeleted.count))
                    }
                    if let n = ctx.notice { Banner(kind: .bad, text: n) }
                    if spaceNoteShown, let n = ctx.spaceNote { Banner(kind: .info, text: n) }
                    counts
                    if !report.apps.isEmpty { AppOutcomesView(apps: report.apps) }
                    ForEach(report.resultsByState, id: \.state) { g in outcomeSection(g) }
                    if !report.leftAlone.isEmpty { leftAlone }
                }
                .padding(.horizontal, Gap.xl).padding(.vertical, Gap.l)
            }
            Divider().overlay(Palette.hairline)
            HStack(spacing: Gap.s) {
                Button("Show Log") { LogReveal.show(path: ctx.logPath) }.buttonStyle(ChipButtonStyle())
                    .recordFrame("done-show-log")
                Spacer()
                if ctx.engineStopped && ctx.canRestart {
                    Button(EngineText.restartButton) { Task { await ctx.restart() } }
                        .buttonStyle(PillButtonStyle(prominent: false)).recordFrame("done-restart")
                } else {
                    // After an app the helper gave no answer for, reading the Mac again is the next step.
                    Button("Scan Again") { Task { await ctx.scanAgain() } }
                        .buttonStyle(PillButtonStyle(prominent: report.hasUnknownApp)).recordFrame("done-scan-again")
                }
                if report.hasUnknownApp && !(ctx.engineStopped && ctx.canRestart) {
                    Button("Done") { ctx.done() }.buttonStyle(PillButtonStyle(prominent: false)).keyboardShortcut(.defaultAction)
                        .recordFrame("done-done")
                } else {
                    Button("Done") { ctx.done() }.buttonStyle(PillButtonStyle()).keyboardShortcut(.defaultAction)
                        .recordFrame("done-done")
                }
            }
            .padding(.horizontal, Gap.xl).padding(.vertical, Gap.m)
            .background(Color.black.opacity(0.12))
        }
        .overlay {
            if let r = ctx.restores, let q = r.question { RestoreQuestionView(restores: r, question: q) }
        }
    }

    /// True when the screen's own note says where the space comes back, so the report's Trash line stays out.
    private var spaceNoteShown: Bool { ctx.spaceNote != nil && !report.dryRun && report.trashed > 0 }

    /// What happened comes first: the title that says it, the figure, then the free space.
    private var hero: some View {
        HStack(alignment: .center, spacing: Gap.l) {
            DoneMark(dryRun: report.dryRun, wentWell: report.wentWell, quiet: !report.costsSomething, didAnything: report.didAnything)
            VStack(alignment: .leading, spacing: Gap.xs) {
                Text(report.title).font(Typo.title).foregroundStyle(Palette.text)
                if let bytes = report.heroBytes {
                    Text(report.heroLabel).font(Typo.heading).foregroundStyle(Palette.secondary).padding(.top, Gap.xs)
                    HeroSize(bytes: bytes)
                }
                if let n = report.nothingLine ?? report.noSpaceLine {
                    Text(n).font(Typo.body).foregroundStyle(Palette.secondary)
                }
                if report.deletedPermanently > 0 {
                    Text("\(Format.size(report.deletedPermanentlyBytes)) \(report.dryRun ? "would be deleted" : "was deleted") permanently. The Trash has no copy.")
                        .font(Typo.body).foregroundStyle(Palette.secondary)
                }
                if spaceNoteShown {
                    // The banner below says where the space comes back, in the engine's words: one line, not two.
                } else if report.freedBytes > 0, let t = report.trashLine {
                    Text(t).font(Typo.body).foregroundStyle(Palette.secondary)
                } else if report.freedBytes == 0, report.trashedBytes > 0, !report.dryRun {
                    Text("Empty the Trash to get this space back.").font(Typo.body).foregroundStyle(Palette.secondary)
                }
                if let b = report.freeBefore { Text("Free space before: \(freeText(b))").font(Typo.body).foregroundStyle(Palette.secondary) }
                if let a = report.freeAfter { Text("Free space after: \(freeText(a))").font(Typo.body).foregroundStyle(Palette.secondary) }
            }
            Spacer(minLength: 0)
        }
        .padding(Gap.l).frame(maxWidth: .infinity, alignment: .leading).tile()
        .accessibilityElement(children: .contain)
        .testMark("done-space-line", spaceNoteShown ? "banner" : "hero")
    }

    private var counts: some View {
        let dry = report.dryRun
        var labels: [String] = []
        let row = HStack(spacing: Gap.m) {
            if ctx.showsDeleted {
                Counter(label: dry ? "Would delete" : "Deleted", value: report.deletedPlain, tint: Palette.good, symbol: "trash")
            }
            if report.deletedPermanently > 0 {
                Counter(label: dry ? "Would delete permanently" : "Deleted permanently", value: report.deletedPermanently,
                        tint: Palette.warn, symbol: "trash.fill")
            }
            Counter(label: dry ? "Would move to Trash" : "Moved to Trash", value: report.trashed, tint: Palette.good, symbol: "arrow.uturn.backward")
            Counter(label: "Left alone", value: report.leftAlone.count, tint: Palette.warn, symbol: "forward.end")
            Counter(label: "Failed", value: report.failed, tint: Palette.bad, symbol: "xmark.circle")
        }
        if ctx.showsDeleted { labels.append(dry ? "Would delete" : "Deleted") }
        if report.deletedPermanently > 0 { labels.append(dry ? "Would delete permanently" : "Deleted permanently") }
        labels += [dry ? "Would move to Trash" : "Moved to Trash", "Left alone", "Failed"]
        return row.testMark("done-counters", labels.joined(separator: "|"))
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
            .accessibilityValue(isOpen ? "Open" : "Closed")
            if isOpen {
                VStack(alignment: .leading, spacing: Gap.s) {
                    ForEach(Array(g.items.prefix(Metrics.maxListedOutcomes).enumerated()), id: \.offset) { _, o in
                        VStack(alignment: .leading, spacing: Gap.xxs) {
                            HStack {
                                Text((o.label.isEmpty ? Format.name(o.path) : o.label).shownName).font(Typo.bodyMedium).foregroundStyle(Palette.text)
                                if o.isSystem {
                                    Text(SystemText.label).font(Typo.tag).foregroundStyle(Palette.secondary)
                                        .padding(.horizontal, Gap.xs).padding(.vertical, 1)
                                        .background(Capsule().fill(Palette.chip)).fixedSize()
                                }
                                Spacer()
                                if o.bytes > 0 { Text(Format.size(o.bytes)).font(Typo.caption).foregroundStyle(Palette.secondary) }
                            }
                            Text(o.path.shownPath).font(Typo.path).textSelection(.enabled).foregroundStyle(Palette.secondary)
                                .lineLimit(1).truncationMode(.middle)
                            let said = report.appItemIDs.contains(o.itemID) ? o.shortReasonText : o.reasonText
                            if !said.isEmpty { ReasonLine(text: said, tier: tier(for: g.state)) }
                            RestoreRow(restores: ctx.restores, outcome: o)
                        }
                    }
                    if g.items.count > Metrics.maxListedOutcomes {
                        Text("and \(g.items.count - Metrics.maxListedOutcomes) more. Show Log lists them all.")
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
        default: .note
        }
    }

    /// Everything Preen left alone, in one section: what the run skipped and what
    /// the plan refused, each with its reason in words.
    private var leftAlone: some View {
        let list = report.leftAlone
        let isOpen = open.contains("left-alone")
        return VStack(alignment: .leading, spacing: Gap.s) {
            Button {
                withMotion(.snappy, reduce: reduceMotion) {
                    if isOpen { open.remove("left-alone") } else { open.insert("left-alone") }
                }
            } label: {
                HStack(spacing: Gap.s) {
                    Image(systemName: "chevron.right").font(Typo.icon(.s, .bold))
                        .rotationEffect(.degrees(isOpen ? 90 : 0))
                        .motion(.snappy, value: isOpen)
                        .frame(width: 12)
                    CategoryTile(CategorySymbol.outcome("rejected"), size: TileSide.list)
                    Text("Left alone (\(list.count))").font(Typo.heading)
                    Spacer()
                }
                .foregroundStyle(Palette.text)
                .contentShape(Rectangle())
            }
            .buttonStyle(PressableStyle())
            .accessibilityValue(isOpen ? "Open" : "Closed")
            .recordFrame("done-left-alone")
            if isOpen {
                VStack(alignment: .leading, spacing: Gap.s) {
                    ForEach(Array(list.prefix(Metrics.maxListedOutcomes))) { r in
                        VStack(alignment: .leading, spacing: Gap.xxs) {
                            HStack {
                                Text(r.name.shownName).font(Typo.bodyMedium).foregroundStyle(Palette.text)
                                Spacer()
                                if r.bytes > 0 { Text(Format.size(r.bytes)).font(Typo.caption).foregroundStyle(Palette.secondary) }
                            }
                            Text(r.path.shownPath).font(Typo.path).textSelection(.enabled).foregroundStyle(Palette.secondary)
                                .lineLimit(1).truncationMode(.middle)
                            ReasonLine(text: r.text, tier: .caution)
                        }
                    }
                    if list.count > Metrics.maxListedOutcomes {
                        Text("and \(list.count - Metrics.maxListedOutcomes) more. Show Log lists them all.")
                            .font(Typo.caption).foregroundStyle(Palette.secondary)
                    }
                }
                .transition(reduceMotion ? .opacity : .reveal)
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
    /// False when something failed or was left: the mark is a warning, not a tick.
    var wentWell = true
    /// True when what went wrong changed nothing and cost nothing: the mark is calm, not a warning.
    var quiet = false
    var didAnything = true
    @Environment(\.staticRender) private var staticRender
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @State private var appeared = false
    @State private var glow = 0.0

    private var tint: Color { wentWell || dryRun ? Palette.good : (quiet ? Palette.secondary : Palette.warn) }

    var body: some View {
        let on = appeared || staticRender || reduceMotion
        ZStack {
            Circle().fill(RadialGradient(colors: [tint.opacity(0.5), .clear], center: .center,
                                         startRadius: 0, endRadius: 70))
                .frame(width: 140, height: 140).opacity(glow)
            Circle().fill(tint.opacity(0.16))
                .overlay(Circle().strokeBorder(tint.opacity(0.5), lineWidth: 1.5))
                .frame(width: 76, height: 76)
                .scaleEffect(on ? 1 : 0.6)
                .animation(Motion.emphasis, value: appeared)
            if dryRun {
                Image(systemName: "doc.text.magnifyingglass")
                    .font(Typo.art(30, .semibold)).foregroundStyle(tint)
                    .symbolEffect(.bounce, value: appeared)
            } else if !wentWell && quiet {
                Image(systemName: didAnything ? "checkmark" : "minus")
                    .font(Typo.art(30, .semibold)).foregroundStyle(tint)
            } else if !wentWell {
                Image(systemName: "exclamationmark")
                    .font(Typo.art(34, .bold)).foregroundStyle(tint)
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
        (n == 1 ? "1 item was only partly deleted. What went cannot be put back, and the Trash has no copy of it. See Failed below."
                : "\(n) items were only partly deleted. What went cannot be put back, and the Trash has no copy of it. See Failed below.")
    }
}
