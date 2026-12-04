import SwiftUI
import PreenKit

/// The end of an Overview run: what was freed, what happened to each startup
/// item, and what was left and why. The words come from `OverviewText`.
struct OverviewDoneView: View {
    let model: OverviewModel
    let report: OverviewReport

    private var storage: DoneReport { report.storage }

    /// The lines of `doneLines`, without the warning that is shown as a banner.
    private var lines: [String] {
        var l = OverviewText.doneLines(report)
        if report.warning != nil, !l.isEmpty { l.removeFirst() }
        return l
    }

    var body: some View {
        VStack(spacing: 0) {
            Scroller {
                VStack(alignment: .leading, spacing: Gap.l) {
                    hero
                    if let w = report.warning { Banner(kind: report.cancelledBeforeRun ? .note : .warning, text: w) }
                    if let s = storage.stoppedLine { Banner(kind: .info, text: s) }
                    counts
                    if !report.startupHandled.isEmpty { startupSection }
                    if let t = report.threats { threatsSection(t) }
                    if !report.systemMoved.isEmpty { systemSection }
                    if !report.failedStorage.isEmpty { failedSection }
                    if report.leftAloneCount > 0 { leftAlone }
                }
                .padding(.horizontal, Gap.xl).padding(.vertical, Gap.l)
            }
            Divider().overlay(Palette.hairline)
            HStack {
                Button("Show Log in Finder") { LogReveal.show(path: model.logPath) }.buttonStyle(ChipButtonStyle())
                Spacer()
                Button(OverviewText.scanAgainButton) { Task { model.startOver(); await model.scan() } }
                    .buttonStyle(PillButtonStyle(prominent: false))
                    .recordFrame("overview-scan-again")
                Button(OverviewText.backToSummaryButton) { model.backToSummary() }
                    .buttonStyle(PillButtonStyle()).keyboardShortcut(.defaultAction)
                    .recordFrame("overview-back-to-summary")
            }
            .padding(.horizontal, Gap.xl).padding(.vertical, Gap.m)
            .background(Palette.well)
        }
        .overlay {
            if let r = model.restores, let q = r.question { RestoreQuestionView(restores: r, question: q) }
        }
    }

    /// What the run freed comes first: the title, the figure, then the facts.
    private var hero: some View {
        HStack(alignment: .center, spacing: Gap.l) {
            DoneMark(dryRun: report.dryRun, wentWell: report.wentWell, quiet: !report.costsSomething, didAnything: report.didAnything)
            VStack(alignment: .leading, spacing: Gap.xs) {
                Text(OverviewText.doneTitle(report)).font(Typo.title).foregroundStyle(Palette.text)
                Text(report.dryRun ? "Space that would be freed" : "Space freed")
                    .font(Typo.heading).foregroundStyle(Palette.secondary).padding(.top, Gap.xs)
                HeroSize(bytes: storage.freedBytes)
                ForEach(Array(lines.enumerated()), id: \.offset) { _, l in
                    Text(l).font(Typo.body).foregroundStyle(Palette.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                }
            }
            Spacer(minLength: 0)
        }
        .padding(Gap.l).frame(maxWidth: .infinity, alignment: .leading).tile()
        .accessibilityElement(children: .contain)
    }

    private var counts: some View {
        let dry = report.dryRun
        let t = report.startupTotals
        return HStack(spacing: Gap.m) {
            Counter(label: dry ? "Would delete" : "Deleted", value: storage.deleted, tint: Palette.good, symbol: "trash")
            Counter(label: dry ? "Would move to Trash" : "Moved to Trash", value: storage.trashed, tint: Palette.good,
                    symbol: "arrow.uturn.backward")
            Counter(label: dry ? "Startup to remove" : "Startup removed",
                    value: dry ? (t?.wouldRemove ?? 0) : (t?.removed ?? 0), tint: Palette.good, symbol: "power")
            Counter(label: "Left alone", value: report.leftAloneCount, tint: Palette.secondary, symbol: "forward.end")
            Counter(label: "Failed", value: report.failedCount, tint: Palette.bad, symbol: "xmark.circle")
        }
    }

    // MARK: Startup items

    private func mark(_ state: String) -> (symbol: String, tint: Color) {
        switch state {
        case "done": ("checkmark.circle.fill", Palette.good)
        case "would": ("doc.text.magnifyingglass", Palette.info)
        case "refused", "not-run": ("info.circle", Palette.secondary)
        default: ("xmark.octagon.fill", Palette.bad)
        }
    }

    private var startupSection: some View {
        VStack(alignment: .leading, spacing: Gap.s) {
            HStack(spacing: Gap.s) {
                CategoryTile(CategorySymbol.module("startup"), size: TileSide.list)
                Text("Startup items (\(report.startupHandled.count))").font(Typo.heading).foregroundStyle(Palette.text)
            }
            ForEach(report.startupHandled) { o in
                let m = mark(o.state)
                HStack(alignment: .top, spacing: Gap.s) {
                    Image(systemName: m.symbol).font(Typo.icon(.xl, .regular)).foregroundStyle(m.tint)
                        .padding(.top, 1).accessibilityHidden(true)
                    VStack(alignment: .leading, spacing: Gap.xxs) {
                        Text(o.text).font(Typo.bodyMedium).foregroundStyle(Palette.text)
                            .fixedSize(horizontal: false, vertical: true)
                        if !o.program.isEmpty {
                            Text(o.program.shownPath).font(Typo.path).foregroundStyle(Palette.secondary)
                                .lineLimit(1).truncationMode(.middle)
                        }
                        if !o.trashedTo.isEmpty {
                            Text("In your Trash: \(StartupText.visible(o.trashedTo))").font(Typo.path)
                                .foregroundStyle(Palette.secondary).lineLimit(1).truncationMode(.middle)
                        }
                    }
                }
                .accessibilityElement(children: .combine)
            }
        }
        .padding(Gap.m).frame(maxWidth: .infinity, alignment: .leading).tile()
    }

    // MARK: Threats

    /// What happened to the threats: quiet lines in plain words.
    private func threatsSection(_ t: OverviewThreatReport) -> some View {
        VStack(alignment: .leading, spacing: Gap.s) {
            HStack(spacing: Gap.s) {
                CategoryTile(OverviewCardStyle.style(.threats), size: TileSide.list)
                Text("Threats").font(Typo.heading).foregroundStyle(Palette.text)
            }
            ForEach(Array(OverviewText.threatDoneLines(t).enumerated()), id: \.offset) { _, l in
                Text(l).font(Typo.body).foregroundStyle(Palette.text)
                    .fixedSize(horizontal: false, vertical: true)
            }
        }
        .padding(Gap.m).frame(maxWidth: .infinity, alignment: .leading).tile()
        .accessibilityElement(children: .contain)
        .recordFrame("overview-done-threats")
    }

    // MARK: What failed, what was left, and why

    private var failedSection: some View {
        VStack(alignment: .leading, spacing: Gap.s) {
            HStack(spacing: Gap.s) {
                CategoryTile(CategorySymbol.outcome("failed"), size: TileSide.list)
                Text("Failed (\(report.failedStorage.count))").font(Typo.heading).foregroundStyle(Palette.text)
            }
            ForEach(Array(report.failedStorage.prefix(Metrics.maxListedOutcomes).enumerated()), id: \.offset) { _, o in
                outcomeRow(o, tier: .failed)
            }
            if report.failedStorage.count > Metrics.maxListedOutcomes {
                Text("and \(report.failedStorage.count - Metrics.maxListedOutcomes) more. Show Log in Finder lists them all.")
                    .font(Typo.caption).foregroundStyle(Palette.secondary)
            }
        }
        .padding(Gap.m).frame(maxWidth: .infinity, alignment: .leading).tile()
    }

    private func outcomeRow(_ o: ItemOutcome, tier: ReasonTier) -> some View {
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
            Text(o.path.shownPath).font(Typo.path).textSelection(.enabled).foregroundStyle(Palette.secondary).lineLimit(1).truncationMode(.middle)
            if !o.reasonText.isEmpty { ReasonLine(text: o.reasonText, tier: tier) }
            RestoreRow(restores: model.restores, outcome: o)
        }
    }

    /// What the helper moved to your Trash as administrator, each with its Restore.
    private var systemSection: some View {
        VStack(alignment: .leading, spacing: Gap.s) {
            HStack(spacing: Gap.s) {
                CategoryTile(CategorySymbol.outcome("trashed"), size: TileSide.list)
                Text("Moved as administrator (\(report.systemMoved.count))").font(Typo.heading).foregroundStyle(Palette.text)
            }
            ForEach(Array(report.systemMoved.prefix(Metrics.maxListedOutcomes).enumerated()), id: \.offset) { _, o in
                outcomeRow(o, tier: .note)
            }
            if report.systemMoved.count > Metrics.maxListedOutcomes {
                Text("and \(report.systemMoved.count - Metrics.maxListedOutcomes) more. Show Log in Finder lists them all.")
                    .font(Typo.caption).foregroundStyle(Palette.secondary)
            }
        }
        .padding(Gap.m).frame(maxWidth: .infinity, alignment: .leading).tile()
    }

    private var leftAlone: some View {
        VStack(alignment: .leading, spacing: Gap.s) {
            HStack(spacing: Gap.s) {
                CategoryTile(CategorySymbol.outcome("rejected"), size: TileSide.list)
                Text("Left alone (\(report.leftAloneCount))")
                    .font(Typo.heading).foregroundStyle(Palette.text)
            }
            ForEach(storage.leftByChoice, id: \.itemID) { c in
                VStack(alignment: .leading, spacing: Gap.xxs) {
                    HStack {
                        Text(ModuleModel.askName(c)).font(Typo.bodyMedium).foregroundStyle(Palette.text)
                        Spacer()
                        if c.size > 0 { Text(Format.size(c.size)).font(Typo.caption).foregroundStyle(Palette.secondary) }
                    }
                    Text(c.path.shownPath).font(Typo.path).textSelection(.enabled).foregroundStyle(Palette.secondary).lineLimit(1).truncationMode(.middle)
                    ReasonLine(text: "You left this one off, so it was not cleaned.", tier: .note)
                }
            }
            ForEach(Array(report.skippedStorage.prefix(Metrics.maxListedOutcomes).enumerated()), id: \.offset) { _, o in
                outcomeRow(o, tier: .caution)
            }
            ForEach(Array(storage.rejections.prefix(Metrics.maxListedOutcomes).enumerated()), id: \.offset) { _, r in
                VStack(alignment: .leading, spacing: Gap.xxs) {
                    Text((r.title.isEmpty ? Format.name(r.path) : r.title).shownName).font(Typo.bodyMedium).foregroundStyle(Palette.text)
                    if !r.path.isEmpty {
                        Text(r.path.shownPath).font(Typo.path).textSelection(.enabled).foregroundStyle(Palette.secondary).lineLimit(1).truncationMode(.middle)
                    }
                    ReasonLine(text: OverviewText.rejectionText(reason: r.reason, detail: r.detail), tier: .caution)
                }
            }
            ForEach(report.startupRejections) { r in
                VStack(alignment: .leading, spacing: Gap.xxs) {
                    Text(r.name.shownName).font(Typo.bodyMedium).foregroundStyle(Palette.text)
                    ReasonLine(text: r.text, tier: .caution)
                }
            }
            ForEach(report.startupLeftAlone) { o in
                VStack(alignment: .leading, spacing: Gap.xxs) {
                    Text(o.name.shownName).font(Typo.bodyMedium).foregroundStyle(Palette.text)
                    if !o.program.isEmpty {
                        Text(o.program.shownPath).font(Typo.path).foregroundStyle(Palette.secondary).lineLimit(1).truncationMode(.middle)
                    }
                    ReasonLine(text: o.text, tier: .caution)
                }
            }
        }
        .padding(Gap.m).frame(maxWidth: .infinity, alignment: .leading).tile()
    }
}
