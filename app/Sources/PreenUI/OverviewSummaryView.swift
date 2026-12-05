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
        VStack(spacing: 0) {
            Scroller {
                VStack(alignment: .leading, spacing: Gap.l) {
                    hero
                    banners
                    MasonryLayout(minColumn: 380, spacing: Gap.m) {
                        ForEach(Array(model.cards.enumerated()), id: \.element.id) { index, card in
                            OverviewCardView(app: app, model: model, card: card)
                                .risesIn(index: index)
                        }
                        if let large = model.largeFiles, large.phase != .none {
                            OverviewLargeFilesCard(app: app, large: large)
                                .risesIn(index: model.cards.count)
                        }
                    }
                }
                .padding(.horizontal, Gap.xl).padding(.vertical, Gap.l)
            }
            Divider().overlay(Palette.hairline)
            OverviewFooter(model: model)
        }
        .task {
            // The Network card needs the Firewall's state.
            if !staticRender, let fw = app.firewall, fw.current == nil { await fw.load() }
        }
    }

    /// What one press will free, as one figure.
    private var hero: some View {
        VStack(alignment: .leading, spacing: Gap.xs) {
            HStack(spacing: Gap.tight) {
                Image(systemName: "checkmark.circle.fill").foregroundStyle(Palette.good).accessibilityHidden(true)
                Text(heading).foregroundStyle(Palette.secondary)
            }
            .font(Typo.heading)
            HeroSize(bytes: model.selectedSize)
            Text("That is what the button below frees. Nothing is removed until you press it.")
                .font(Typo.lead).foregroundStyle(Palette.secondary)
                .frame(maxWidth: Metrics.readable, alignment: .leading)
                .fixedSize(horizontal: false, vertical: true)
        }
        .accessibilityElement(children: .combine)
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
        HStack(spacing: Gap.m) {
            VStack(alignment: .leading, spacing: Gap.xs) {
                OverviewDryRunSwitch(model: model)
                Text(model.selectionLine).font(Typo.body).foregroundStyle(Palette.text).monospacedDigit()
                Text(freeText).font(Typo.caption).foregroundStyle(Palette.secondary)
            }
            Spacer()
            Button(OverviewText.startOverButton) { model.startOver() }
                .buttonStyle(PillButtonStyle(prominent: false))
                .recordFrame("overview-start-over")
            VStack(alignment: .trailing, spacing: Gap.xs) {
                Button { Task { await model.clean() } } label: { Text(label).multilineTextAlignment(.center).frame(minWidth: 150) }
                    .buttonStyle(PillButtonStyle())
                    .disabled(!model.canRun)
                    .accessibilityLabel(label)
                    .recordFrame("overview-main")
                // While the parts a clean touched are scanned again the button is off, and this quiet line says why.
                if !model.partScanning.isEmpty {
                    Text(OverviewText.checkingAgain).font(Typo.caption).foregroundStyle(Palette.secondary)
                        .recordFrame("overview-checking-again")
                }
            }
        }
        .padding(.horizontal, Gap.xl).padding(.vertical, Gap.m)
        .background(Palette.well)
    }

    private var freeText: String {
        var s = "Free space: \(Format.size(model.free.raw))"
        if let p = model.free.withPurgeable, p > model.free.raw { s += " (\(Format.size(p)) with purgeable)" }
        return s
    }
}

// MARK: Cards

/// The face of each card: a tile in the colour of its kind.
enum OverviewCardStyle {
    static func style(_ kind: OverviewCard.Kind) -> CategoryStyle { CategorySymbol.overviewCard(kind.rawValue) }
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
                } else if let d = card.detail, !d.isEmpty {
                    Text(d).font(Typo.body).foregroundStyle(Palette.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                }
            }
            if case .unavailable(let why) = card.state {
                ReasonLine(text: why, tier: .caution)
            }
            if !card.lines.isEmpty {
                VStack(alignment: .leading, spacing: Gap.tight) {
                    ForEach(Array(card.lines.enumerated()), id: \.offset) { i, line in
                        OverviewLineView(app: app, card: card, line: line, index: i)
                    }
                }
            }
            if card.kind == .startup && !model.startupRows.isEmpty {
                VStack(alignment: .leading, spacing: Gap.tight) {
                    ForEach(model.startupRows) { row in
                        OverviewStartupRowView(model: model, row: row, enabled: selectionOpen)
                    }
                }
            }
            if card.kind == .threats, let t = model.threats, t.phase == .found, !t.findings.isEmpty {
                VStack(alignment: .leading, spacing: Gap.tight) {
                    ForEach(t.findings) { f in
                        OverviewThreatRowView(threats: t, finding: f, enabled: selectionOpen)
                    }
                }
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

    private var header: some View {
        HStack(spacing: Gap.sm) {
            if let tick = tickState {
                Button(action: toggleTick) { TickBox(state: tick.state, enabled: tick.enabled) }
                    .buttonStyle(PressableStyle())
                    .disabled(!tick.enabled)
                    .accessibilityLabel(card.kind == .ready ? "Select everything that is ready to clean" : "Select the startup items that can be removed here")
                    .accessibilityValue(tick.state == .on ? "All selected" : tick.state == .mixed ? "Some selected" : "None selected")
                    .help(card.kind == .ready ? "Select everything that is ready to clean" : "Select the startup items that can be removed here")
                    .recordFrame("overview-tick:\(card.kind.rawValue)")
            }
            CategoryTile(OverviewCardStyle.style(card.kind), size: TileSide.row)
            Text(card.title).font(Typo.captionStrong).textCase(.uppercase).tracking(0.5)
                .foregroundStyle(Palette.secondary)
            Spacer(minLength: Gap.s)
            if let review = card.review {
                Button { openOverviewReview(app, review) } label: {
                    HStack(spacing: Gap.xs) {
                        Text("Review")
                        Image(systemName: "chevron.right").font(Typo.icon(.xs, .bold)).accessibilityHidden(true)
                    }
                }
                .buttonStyle(ChipButtonStyle())
                .accessibilityLabel("Review \(card.title)")
                .recordFrame("overview-review:\(card.kind.rawValue)")
            }
        }
    }

    /// The tick at the top left: the Ready card and the Startup card have one.
    private var tickState: (state: TickState, enabled: Bool)? {
        switch card.kind {
        case .ready: (model.readyTick, selectionOpen && !model.readyItems.isEmpty)
        case .startup:
            model.startupRows.contains(where: \.removable) ? (model.startupTick, selectionOpen) : nil
        default: nil
        }
    }

    private func toggleTick() {
        if card.kind == .ready { model.toggleReady() } else { model.toggleStartup() }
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
            HStack(spacing: Gap.sm) {
                CategoryTile(CategorySymbol.module(AppModel.filesID), size: TileSide.row)
                Text(OverviewText.largeFilesTitle).font(Typo.captionStrong).textCase(.uppercase).tracking(0.5)
                    .foregroundStyle(Palette.secondary)
                Spacer(minLength: Gap.s)
                if canReview {
                    Button { _ = app.chooseScreen(AppModel.filesID) } label: {
                        HStack(spacing: Gap.xs) {
                            Text(OverviewText.reviewButton)
                            Image(systemName: "chevron.right").font(Typo.icon(.xs, .bold)).accessibilityHidden(true)
                        }
                    }
                    .buttonStyle(ChipButtonStyle())
                    .accessibilityLabel("Review \(OverviewText.largeFilesTitle)")
                    .recordFrame("overview-review:large-files")
                }
            }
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
                    Image(systemName: "chevron.right").font(Typo.icon(.xs, .bold)).foregroundStyle(Palette.tertiary)
                        .accessibilityHidden(true)
                }
                .padding(.horizontal, Gap.s).padding(.vertical, Gap.xs)
                .frame(maxWidth: .infinity, alignment: .leading)
                .rowCard()
            }
            .buttonStyle(PressableStyle())
            .accessibilityLabel(line.text)
            .accessibilityHint("Opens this part of the scan")
            .recordFrame("overview-line:\(card.kind.rawValue):\(index)")
        } else {
            text.padding(.horizontal, Gap.s)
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
                HStack(alignment: .firstTextBaseline, spacing: Gap.sm) {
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
            HStack(alignment: .firstTextBaseline, spacing: Gap.sm) {
                Color.clear.frame(width: TickBox.target, height: 1).accessibilityHidden(true)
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
            .accessibilityLabel("\(row.name), \(row.why). \(row.status)")
            .accessibilityValue(row.ticked ? "Selected" : "Not selected")
            .accessibilityHint("Switches whether this item is removed")
            .recordFrame("overview-startup-row:\(row.id)")
        } else {
            content(tick: Image(systemName: "lock.fill").font(Typo.icon(.m, .regular)).foregroundStyle(Palette.secondary)
                .frame(width: TickBox.target, height: TickBox.target).accessibilityHidden(true), interactive: false)
                .accessibilityElement(children: .contain)
                .recordFrame("overview-startup-row:\(row.id)")
        }
    }

    private func content<T: View>(tick: T, interactive: Bool) -> some View {
        HStack(alignment: .top, spacing: Gap.sm) {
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
            Text(row.status).font(Typo.caption).foregroundStyle(row.ticked ? Palette.text : Palette.secondary)
                .multilineTextAlignment(.leading)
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
                .background(RoundedRectangle(cornerRadius: 6, style: .continuous).fill(Palette.sunken))
                .recordFrame("overview-command")
            Button(copied ? StartupText.copied : StartupText.copy) {
                NSPasteboard.general.clearContents()
                NSPasteboard.general.setString(command, forType: .string)
                copiedCommand = command
            }
            .buttonStyle(ChipButtonStyle())
            .accessibilityLabel("Copy the command")
        }
    }
}

/// Lays its children out in columns, as many as fit at `minColumn` points
/// each, and puts each child under the shortest column so far. The children
/// keep their order for a screen reader.
struct MasonryLayout: Layout {
    var minColumn: CGFloat = 380
    var spacing: CGFloat = Gap.m

    /// The width is whatever SwiftUI offers: missing, zero or without end when it asks for the ideal or the
    /// largest size. ColumnMath turns every such offer into a width and a count that are safe to use.
    private func arrange(_ offered: CGFloat?, _ subviews: Subviews) -> (size: CGSize, frames: [CGRect]) {
        let width = CGFloat(ColumnMath.usableWidth(offered.map(Double.init), minColumn: Double(minColumn)))
        let n = ColumnMath.columns(width: Double(width), minColumn: Double(minColumn), spacing: Double(spacing))
        let w = CGFloat(ColumnMath.columnWidth(width: Double(width), columns: n, spacing: Double(spacing)))
        var heights = [CGFloat](repeating: 0, count: n)
        var frames: [CGRect] = []
        for v in subviews {
            let col = heights.indices.min { heights[$0] < heights[$1] } ?? 0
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
