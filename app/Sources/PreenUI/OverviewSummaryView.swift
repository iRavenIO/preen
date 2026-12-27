import AppKit
import SwiftUI
import PreenKit

/// The summary: one figure, the cards, and one button. The footer holds the
/// selection, Start Over and the main button.
struct OverviewSummaryView: View {
    let app: AppModel
    let model: OverviewModel
    @Environment(\.staticRender) private var staticRender

    var body: some View {
        // The right edge of the page is the width of the window: under the width of the rail the cards stand in one column.
        GeometryReader { window in
            page(columns: window.frame(in: .global).maxX < Metrics.railBelow ? 1 : 2)
        }
        .task {
            // The Network card needs the Firewall's state.
            if !staticRender, let fw = app.firewall, fw.current == nil { await fw.load() }
        }
    }

    private func page(columns: Int) -> some View {
        VStack(spacing: 0) {
            Scroller {
                VStack(alignment: .leading, spacing: Gap.l) {
                    hero
                    banners
                    MasonryLayout(minColumn: 270, spacing: Gap.m, maxColumns: columns) {
                        ForEach(Array(model.cards.enumerated()), id: \.element.id) { index, card in
                            OverviewCardView(app: app, model: model, card: card)
                                .recordFrame("overview-card:\(card.kind.rawValue)")
                                .risesIn(index: index)
                                .masonryColumn(OverviewCardStyle.column(card.kind))
                        }
                        if let large = model.largeFiles, large.phase != .none {
                            OverviewLargeFilesCard(app: app, large: large)
                                .recordFrame("overview-card:large-files")
                                .risesIn(index: model.cards.count)
                                .masonryColumn(OverviewCardStyle.largeFilesColumn)
                        }
                    }
                }
                .padding(.horizontal, Metrics.pageEdge).pageTop().padding(.bottom, Gap.l)
            }
            OverviewFooter(model: model)
        }
    }

    /// What one press will free, as one figure.
    private var hero: some View {
        VStack(alignment: .leading, spacing: Gap.xs) {
            HStack(spacing: Gap.tight) {
                Image(systemName: "checkmark.circle").foregroundStyle(Palette.good).accessibilityHidden(true)
                Text(heading).foregroundStyle(Palette.secondary)
            }
            .font(Typo.heading)
            .frame(height: PartSize.switchHeight)
            .accessibilityAddTraits(.isHeader)
            HeroSize(bytes: model.selectedSize)
                .testMark("overview-hero", Format.size(model.selectedSize))
            Text(sentence)
                .font(Typo.lead).foregroundStyle(Palette.secondary)
                .frame(maxWidth: Metrics.readable, alignment: .leading)
                .fixedSize(horizontal: false, vertical: true)
                .testMark("overview-hero-sentence", sentence)
        }
        .accessibilityElement(children: .combine)
    }

    private var sentence: String {
        OverviewText.summarySentence(bytes: model.selectedSize, canRun: model.canRun,
                                     nothingSelected: model.selectedCount == 0 && model.tickedRows.isEmpty && model.threatCount == 0,
                                     dryRun: model.dryRun)
    }

    private var heading: String {
        let base = model.afterCleaning ? "After cleaning" : "Scan complete"
        guard let at = model.scanFinishedAt else { return base }
        let f = DateFormatter()
        f.locale = Locale(identifier: "en_US_POSIX")
        f.dateFormat = "HH:mm"
        return model.afterCleaning ? base : "\(base) at \(f.string(from: at))"
    }

    @ViewBuilder private var banners: some View {
        if model.afterCleaning { Banner(kind: .info, text: OverviewText.afterCleaning) }
        if let n = model.notice { Banner(kind: .note, text: n) }
        if let n = app.overviewNotice { Banner(kind: .note, text: n) }
        if model.rootPartMissing { RootPartLine { Task { await model.scan() } } }
        if let s = model.adjustedSummary, !s.storage.noAccess.isEmpty {
            HStack(alignment: .center, spacing: Gap.m) {
                Banner(kind: .note, text: OverviewText.noAccessLine)
                Button("Open System Settings") { FirstLaunchView.openSettings() }
                    .buttonStyle(ChipButtonStyle())
                    .accessibilityLabel("Open System Settings to give Preen Full Disk Access")
                    .recordFrame("overview-open-settings")
            }
        }
    }
}

// MARK: Footer

struct OverviewFooter: View {
    let model: OverviewModel

    var body: some View {
        let label = model.mainButtonLabel
        let free = model.free
        // While the parts a clean touched are scanned again the button is off, and the first line says why.
        let checking = !model.partScanning.isEmpty
        BottomBar {
            HStack(spacing: Gap.m) {
                if model.showsDryRunSwitch { OverviewDryRunSwitch(model: model).fixedSize() }
                BarLines(checking ? OverviewText.checkingAgain : model.selectionLine,
                         second: checking ? model.selectionLine
                             : model.dryRun ? "Dry run: nothing is removed." : OverviewText.freeLine(free.raw),
                         short: checking ? nil : model.shortSelectionLine,
                         help: OverviewText.purgeable(free.raw, withPurgeable: free.withPurgeable))
                    .testMark("overview-selection-line", model.selectionLine)
                    .recordFrame(checking ? "overview-checking-again" : "overview-bar-lines")
            }
        } actions: {
            Button(OverviewText.startOverButton) { model.startOver() }
                .buttonStyle(PillButtonStyle(prominent: false))
                .recordFrame("overview-start-over")
            Button { Task { await model.clean() } } label: { Text(label).lineLimit(1) }
                .buttonStyle(PillButtonStyle())
                .disabled(!model.canRun)
                .accessibilityLabel(label)
                .recordFrame("overview-main")
                .testMark("overview-main-label", label)
        }
    }
}

// MARK: Cards

/// The face of each card: a line icon.
enum OverviewCardStyle {
    static func style(_ kind: OverviewCard.Kind) -> CategoryStyle { CategorySymbol.overviewCard(kind.rawValue) }

    /// The column of a card where the page has two: 0 left, 1 right. It depends on the kind alone, so a card never changes
    /// sides: not when a figure grows by a line, not when the Network card arrives, not at the next start. The two sides
    /// hold about the same height, with and without the Threats, Network and System cards.
    static func column(_ kind: OverviewCard.Kind) -> Int {
        switch kind {
        case .ready, .network, .apps, .startup: 0
        case .threats, .look, .leftovers, .memory, .system: 1
        }
    }
    static let largeFilesColumn = 0
}

/// Opens the screen a card or a line leads to. A screen that is busy says so;
/// a step that did not finish, or no list to hand over, opens the screen as it is.
@MainActor
func openOverviewReview(_ app: AppModel, _ review: OverviewReview) {
    if review.adopt {
        switch app.openFromOverview(module: review.screen, group: review.group) {
        case .opened, .busy: return
        case .unavailable: break
        }
    }
    app.selectedModuleID = review.screen
}

/// The line icon of a card or a step: it begins at the edge of the text below it, in a column of one width, so that the
/// words beside it stand in one line whatever the icon.
struct OverviewCardIcon: View {
    let style: CategoryStyle
    static let column: CGFloat = 24
    var body: some View {
        Image(systemName: style.symbol).font(Typo.tileSymbol(TileSide.list, grounded: false))
            .foregroundStyle(Palette.tertiary)
            .frame(width: Self.column, height: TickBox.target, alignment: .leading)
            .accessibilityHidden(true)
    }
}

struct OverviewCardView: View {
    let app: AppModel
    let model: OverviewModel
    let card: OverviewCard
    @Environment(\.openSettings) private var openSettings

    private var selectionOpen: Bool {
        if case .summary = model.state { return true }
        return false
    }

    var body: some View {
        VStack(alignment: .leading, spacing: Gap.sm) {
            header
            VStack(alignment: .leading, spacing: Gap.xs) {
                Text(card.headline).font(Typo.dialogTitle).foregroundStyle(Palette.text)
                    .fixedSize(horizontal: false, vertical: true)
                if model.cardIsChecking(card) {
                    // The part of this card is being scanned again: a small spinner stands in for the detail line.
                    ProgressView().controlSize(.small)
                        .accessibilityLabel(OverviewText.checkingAgain)
                        .recordFrame("overview-checking:\(card.kind.rawValue)")
                } else if let d = detail, !d.isEmpty {
                    Text(d).font(Typo.body).foregroundStyle(Palette.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                }
            }
            if case .unavailable(let why) = card.state {
                ReasonLine(text: why, tier: .caution)
            }
            if !card.lines.isEmpty {
                ListCard(Array(card.lines.enumerated()), id: \.offset, bare: true) { i, line in
                    OverviewLineView(app: app, card: card, line: line, index: i)
                }
                .padding(.horizontal, -Gap.s)
            }
            if card.kind == .startup && !model.startupRows.isEmpty {
                ListCard(model.startupRows, bare: true) { row in
                    OverviewStartupRowView(model: model, row: row, enabled: selectionOpen)
                }
                .padding(.horizontal, -Gap.s)
            }
            if card.kind == .threats, let t = model.threats, t.phase == .found, !t.findings.isEmpty {
                ListCard(t.findings, bare: true) { f in
                    OverviewThreatRowView(threats: t, finding: f, enabled: selectionOpen)
                }
                .padding(.horizontal, -Gap.s)
            }
            if card.needsSetUp {
                Button(SystemText.setUp) { openSettings() }
                    .buttonStyle(ChipButtonStyle())
                    .accessibilityLabel("Set up the helper for system files")
                    .recordFrame("overview-set-up-helper")
            }
            if let note = card.note {
                Text(note).font(Typo.small).foregroundStyle(Palette.tertiary)
                    .fixedSize(horizontal: false, vertical: true)
            }
            if model.cardNotChecked(card) {
                // A quiet line, not a warning: the card shows the earlier reading of its part.
                Text(OverviewText.partNotChecked).font(Typo.small).foregroundStyle(Palette.secondary)
                    .fixedSize(horizontal: false, vertical: true)
                    .recordFrame("overview-not-checked:\(card.kind.rawValue)")
            }
        }
        .padding(Gap.m)
        .frame(maxWidth: .infinity, alignment: .leading)
        .tile()
        .accessibilityElement(children: .contain)
        .accessibilityLabel("\(card.title). \(card.headline)")
    }

    /// The line under the headline. The Startup card also says there, once, what happens to its ticked items.
    private var detail: String? {
        guard card.kind == .startup, let fate = OverviewText.startupFate(model.startupRows) else { return card.detail }
        guard let d = card.detail, !d.isEmpty else { return fate }
        return "\(d). \(fate)"
    }

    private var header: some View {
        HStack(spacing: Gap.s) {
            if let tick = tickState {
                Button(action: toggleTick) { TickBox(state: tick.state, enabled: tick.enabled) }
                    .buttonStyle(PressableStyle())
                    .disabled(!tick.enabled)
                    .accessibilityLabel(tickLabel)
                    .accessibilityValue(tick.state == .on ? "All selected" : tick.state == .mixed ? "Some selected" : "None selected")
                    .help(tickLabel)
                    .recordFrame("overview-tick:\(card.kind.rawValue)")
            }
            // The tick of a card is its sign: an icon beside it would push the words away from the edge.
            if tickState == nil { OverviewCardIcon(style: OverviewCardStyle.style(card.kind)).padding(.trailing, Gap.xs) }
            Text(card.title).font(Typo.rowTitle)
                .foregroundStyle(Palette.secondary)
                .accessibilityAddTraits(.isHeader)
            Spacer(minLength: Gap.s)
            if let review = card.review {
                Button { openOverviewReview(app, review) } label: {
                    HStack(spacing: Gap.xs) {
                        Text("Review")
                        Image(systemName: "chevron.right").font(Typo.icon(.xs)).accessibilityHidden(true)
                    }
                }
                .buttonStyle(ChipButtonStyle())
                .accessibilityLabel("Review \(card.title)")
                .recordFrame("overview-review:\(card.kind.rawValue)")
            }
        }
        // The same height with and without a button, so that the titles of neighbours stand on one line.
        .frame(height: Metrics.control)
    }

    /// The tick at the top left: the Ready card and the Startup card have one.
    private var tickState: (state: TickState, enabled: Bool)? {
        switch card.kind {
        case .ready: (model.readyTick, selectionOpen && !model.readyItems.isEmpty)
        case .startup:
            model.startupRows.contains(where: \.removable) ? (model.startupTick, selectionOpen) : nil
        case .threats: model.threats?.tick.map { ($0, selectionOpen) }
        default: nil
        }
    }

    private func toggleTick() {
        switch card.kind {
        case .ready: model.toggleReady()
        case .threats: model.threats?.toggleAll()
        default: model.toggleStartup()
        }
    }

    private var tickLabel: String {
        switch card.kind {
        case .ready: "Select everything that is ready to clean"
        case .threats: "Select the threats that can be moved to quarantine"
        default: "Select the startup items that can be removed here"
        }
    }
}

/// The Large Files card: what the window's Large Files scan found, with Review, which opens the Large Files screen
/// holding that scan. It has no tick: nothing of it is ever in the Overview's plan.
struct OverviewLargeFilesCard: View {
    let app: AppModel
    let large: OverviewLargeFiles

    private var headline: String {
        switch large.phase {
        case .found(let n, let bytes): n == 0 ? OverviewText.largeFilesNone : OverviewText.largeFilesFound(count: n, bytes: bytes)
        case .scanning: OverviewText.largeFilesScanning
        default: OverviewText.largeFilesTitle
        }
    }

    /// The quiet line of a scan that needs a permission or did not end well.
    private var quiet: String? {
        switch large.phase {
        case .needsAccess(let m), .failed(let m): m
        default: nil
        }
    }

    private var canReview: Bool {
        if case .found(let n, _) = large.phase { return n > 0 }
        return false
    }

    var body: some View {
        VStack(alignment: .leading, spacing: Gap.sm) {
            HStack(spacing: Gap.s) {
                OverviewCardIcon(style: CategorySymbol.module(AppModel.filesID)).padding(.trailing, Gap.xs)
                Text(OverviewText.largeFilesTitle).font(Typo.rowTitle)
                    .foregroundStyle(Palette.secondary)
                    .accessibilityAddTraits(.isHeader)
                Spacer(minLength: Gap.s)
                if canReview {
                    Button { _ = app.chooseScreen(AppModel.filesID) } label: {
                        HStack(spacing: Gap.xs) {
                            Text(OverviewText.reviewButton)
                            Image(systemName: "chevron.right").font(Typo.icon(.xs)).accessibilityHidden(true)
                        }
                    }
                    .buttonStyle(ChipButtonStyle())
                    .accessibilityLabel("Review \(OverviewText.largeFilesTitle)")
                    .recordFrame("overview-review:large-files")
                }
            }
            .frame(height: Metrics.control)
            HStack(spacing: Gap.s) {
                Text(headline).font(Typo.dialogTitle).foregroundStyle(Palette.text)
                    .fixedSize(horizontal: false, vertical: true)
                if large.phase == .scanning { ProgressView().controlSize(.small).accessibilityHidden(true) }
            }
            if let quiet {
                Text(quiet).font(Typo.body).foregroundStyle(Palette.secondary)
                    .fixedSize(horizontal: false, vertical: true)
                    .testMark("overview-large-files-quiet", quiet)
            }
            Text(OverviewText.largeFilesNote).font(Typo.small).foregroundStyle(Palette.tertiary)
                .fixedSize(horizontal: false, vertical: true)
        }
        .padding(Gap.m)
        .frame(maxWidth: .infinity, alignment: .leading)
        .tile()
        .accessibilityElement(children: .contain)
        .accessibilityLabel("\(OverviewText.largeFilesTitle). \(headline)")
        .testMark("overview-large-files", headline)
    }
}

/// One line of a card. A line that leads somewhere is one button; its whole row takes the click.
struct OverviewLineView: View {
    let app: AppModel
    let card: OverviewCard
    let line: OverviewCardLine
    let index: Int

    var body: some View {
        if let review = line.review {
            Button { openOverviewReview(app, review) } label: {
                HStack(alignment: .firstTextBaseline, spacing: Gap.s) {
                    text
                    Spacer(minLength: Gap.s)
                    Image(systemName: "chevron.right").font(Typo.icon(.xs)).foregroundStyle(Palette.tertiary)
                        .accessibilityHidden(true)
                }
                .padding(.horizontal, Gap.s).padding(.vertical, Gap.s)
                .frame(maxWidth: .infinity, alignment: .leading)
                .rowCard()
            }
            .buttonStyle(PressableStyle())
            .accessibilityLabel(line.text)
            .accessibilityHint("Opens this part of the scan")
            .recordFrame("overview-line:\(card.kind.rawValue):\(index)")
        } else {
            text.padding(.horizontal, Gap.s).padding(.vertical, Gap.s)
                .frame(maxWidth: .infinity, minHeight: Metrics.row, alignment: .leading)
        }
    }

    @ViewBuilder private var text: some View {
        switch line.style {
        case .normal:
            Text(line.text).font(Typo.body).foregroundStyle(Palette.text)
                .fixedSize(horizontal: false, vertical: true).multilineTextAlignment(.leading)
        case .dim:
            Text(line.text).font(Typo.caption).foregroundStyle(Palette.secondary)
                .fixedSize(horizontal: false, vertical: true).multilineTextAlignment(.leading)
        case .warning:
            ReasonLine(text: line.text, tier: .caution)
        }
    }
}

// MARK: Threat rows

/// One finding on the Threats card. A threat that can be quarantined here has a tick (on at the start) and is
/// one button; a Suspicious finding has no tick and says where to review it. The normal style: no warning look.
struct OverviewThreatRowView: View {
    let threats: OverviewThreats
    let finding: ProtectFinding
    var enabled = true
    @Environment(\.clickCount) private var clickCount

    var body: some View {
        if threats.canPick(finding) {
            let on = threats.ticked.contains(finding.id)
            Button { if clickCount() <= 1 { threats.toggle(finding.id) } } label: {
                HStack(spacing: Gap.s) {
                    TickBox(state: on ? .on : .off, enabled: enabled)
                        .recordFrame("overview-threat-tick:\(finding.id)")
                    name
                    Spacer(minLength: 0)
                }
                .padding(.horizontal, Gap.s).padding(.vertical, Gap.xs)
                .frame(maxWidth: .infinity, alignment: .leading)
                .contentShape(Rectangle())
            }
            .buttonStyle(PressableStyle())
            .disabled(!enabled)
            .accessibilityLabel(OverviewText.threatName(finding))
            .accessibilityValue(on ? "Selected" : "Not selected")
            .accessibilityHint("Switches whether this threat goes to quarantine")
            .recordFrame("overview-threat-row:\(finding.id)")
        } else {
            HStack(spacing: Gap.s) {
                Image(systemName: "info.circle").font(Typo.icon(.xxl)).foregroundStyle(Palette.tertiary)
                    .frame(width: TickBox.target, alignment: .leading).accessibilityHidden(true)
                VStack(alignment: .leading, spacing: Gap.xxs) {
                    name
                    Text(OverviewText.threatNotPickable).font(Typo.caption).foregroundStyle(Palette.secondary)
                }
                Spacer(minLength: 0)
            }
            .padding(.horizontal, Gap.s).padding(.vertical, Gap.xs)
            .accessibilityElement(children: .combine)
            .recordFrame("overview-threat-row:\(finding.id)")
        }
    }

    private var name: some View {
        Text(OverviewText.threatName(finding)).font(Typo.body).foregroundStyle(Palette.text)
            .lineLimit(1).truncationMode(.middle)
    }
}

// MARK: Startup rows

/// One broken startup item on the Startup card. A row that can be removed here has a
/// tick and is one button; any other row says why it has none, and shows the
/// administrator's command as text to copy.
struct OverviewStartupRowView: View {
    let model: OverviewModel
    let row: OverviewStartupRow
    var enabled = true
    @Environment(\.clickCount) private var clickCount

    var body: some View {
        if row.removable {
            // The whole row is one button; the second click of a double click is ignored.
            Button { if clickCount() <= 1 { model.toggleStartupRow(row.id) } } label: {
                content(tick: TickBox(state: row.ticked ? .on : .off, enabled: enabled)
                    .recordFrame("overview-startup-tick:\(row.id)"), interactive: true)
                    .contentShape(Rectangle())
            }
            .buttonStyle(PressableStyle())
            .disabled(!enabled)
            .accessibilityLabel("\(row.name.shownName), \(row.why). \(row.status)")
            .accessibilityValue(row.ticked ? "Selected" : "Not selected")
            .accessibilityHint("Switches whether this item is removed")
            .recordFrame("overview-startup-row:\(row.id)")
        } else {
            content(tick: Image(systemName: "lock").font(Typo.icon(.m)).foregroundStyle(Palette.secondary)
                .frame(width: TickBox.target, height: TickBox.target, alignment: .leading).accessibilityHidden(true), interactive: false)
                .accessibilityElement(children: .contain)
                .recordFrame("overview-startup-row:\(row.id)")
        }
    }

    private func content<T: View>(tick: T, interactive: Bool) -> some View {
        HStack(alignment: .top, spacing: Gap.s) {
            tick
            VStack(alignment: .leading, spacing: Gap.xs) {
                Text(row.name.shownName).font(Typo.rowTitle).foregroundStyle(Palette.text)
                Text(row.program.shownPath).font(Typo.path).foregroundStyle(Palette.secondary)
                    .lineLimit(1).truncationMode(.middle)
                ReasonLine(text: row.why, tier: .failed)
                detail
            }
            Spacer(minLength: 0)
        }
        .padding(.horizontal, Gap.s).padding(.vertical, Gap.cozy)
        .frame(maxWidth: .infinity, alignment: .leading)
        .rowCard(tint: nil, interactive: interactive)
    }

    @ViewBuilder private var detail: some View {
        switch row.broken.rowOutcome {
        case .removable:
            // What happens to the ticked ones stands once, at the top of the card. Preen's own item has no tick, so it says so.
            if !row.removable {
                Text(row.status).font(Typo.caption).foregroundStyle(Palette.secondary).multilineTextAlignment(.leading)
            }
        case .needsAdmin:
            if model.rootPartMissing {
                ReasonLine(text: AppRootText.needsHelperLine(ready: true), tier: .locked)
            } else if row.broken.command.isEmpty {
                ReasonLine(text: row.status, tier: .locked)
            } else {
                Text("An administrator removes it. Run this in Terminal:").font(Typo.caption).foregroundStyle(Palette.secondary)
                OverviewCommand(command: EngineCommand.fromEngine(row.broken.command))
            }
        case .cannotRemove:
            ReasonLine(text: row.status, tier: .locked)
        }
    }
}

/// An administrator's command to copy. It is never cut: it wraps onto as many
/// lines as it needs, in a monospaced font, and the Copy button sits below it.
struct OverviewCommand: View {
    let command: String
    /// "Copied" shows only for the command that was copied last.
    @State private var copiedCommand: String?
    private var copied: Bool { copiedCommand == command }

    var body: some View {
        VStack(alignment: .leading, spacing: Gap.xs) {
            Text(command).font(Typo.pathLarge).foregroundStyle(Palette.text)
                .textSelection(.enabled)
                .lineLimit(nil).fixedSize(horizontal: false, vertical: true)
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding(.horizontal, Gap.s).padding(.vertical, Gap.xs)
                .background(RoundedRectangle(cornerRadius: Radius.status, style: .continuous).fill(Palette.well))
                .recordFrame("overview-command")
            Button(copied ? StartupText.copied : StartupText.copy) {
                Clipboard.copy(command)
                copiedCommand = command
            }
            .buttonStyle(ChipButtonStyle())
            .accessibilityLabel("Copy the command")
        }
    }
}

private struct MasonryColumnKey: LayoutValueKey { static let defaultValue: Int? = nil }

extension View {
    /// The column of a `MasonryLayout` this child always stands in.
    func masonryColumn(_ column: Int) -> some View { layoutValue(key: MasonryColumnKey.self, value: column) }
}

/// Lays its children out in columns, as many as fit at `minColumn` points
/// each and no more than `maxColumns`. A child with a column of its own (`masonryColumn`) stands there whatever its
/// height or its neighbours; any other goes under the shortest column so far. The children keep their order for a
/// screen reader.
struct MasonryLayout: Layout {
    var minColumn: CGFloat = 380
    var spacing: CGFloat = Gap.m
    var maxColumns = Int.max

    /// The width is whatever SwiftUI offers: missing, zero or without end when it asks for the ideal or the
    /// largest size. ColumnMath turns every such offer into a width and a count that are safe to use.
    private func arrange(_ offered: CGFloat?, _ subviews: Subviews) -> (size: CGSize, frames: [CGRect]) {
        let width = CGFloat(ColumnMath.usableWidth(offered.map(Double.init), minColumn: Double(minColumn)))
        let n = min(maxColumns, ColumnMath.columns(width: Double(width), minColumn: Double(minColumn), spacing: Double(spacing)))
        let w = CGFloat(ColumnMath.columnWidth(width: Double(width), columns: n, spacing: Double(spacing)))
        var heights = [CGFloat](repeating: 0, count: n)
        var frames: [CGRect] = []
        for v in subviews {
            let own = v[MasonryColumnKey.self].map { min(max($0, 0), n - 1) }
            let col = own ?? heights.indices.min { heights[$0] < heights[$1] } ?? 0
            let h = CGFloat(ColumnMath.height(Double(v.sizeThatFits(ProposedViewSize(width: w, height: nil)).height)))
            frames.append(CGRect(x: CGFloat(col) * (w + spacing), y: heights[col], width: w, height: h))
            heights[col] += h + spacing
        }
        let tallest = max(0, (heights.max() ?? 0) - spacing)
        return (CGSize(width: width, height: tallest), frames)
    }

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        arrange(proposal.width, subviews).size
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        let placed = arrange(bounds.width, subviews)
        for (view, f) in zip(subviews, placed.frames) {
            view.place(at: CGPoint(x: bounds.minX + f.minX, y: bounds.minY + f.minY), anchor: .topLeading,
                       proposal: ProposedViewSize(width: f.width, height: f.height))
        }
    }
}
