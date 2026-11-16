import SwiftUI
import PreenKit

struct ResultsView: View {
    let model: ModuleModel
    @State private var showNotes = false
    @State private var showInfo = false
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    /// A group with nothing found, no note and no access problem folds into the
    /// line under the grid. Every other group keeps its tile: a group that
    /// needs Full Disk Access, or that has a note, is itself a finding.
    static func isQuiet(_ row: GroupRow) -> Bool { row.state == .empty && row.notes.isEmpty }

    /// The tiles, with findings first and the largest first. Groups that could
    /// not be read follow in the engine's order.
    static func tileRows(_ rows: [GroupRow]) -> [GroupRow] {
        let tiled = rows.filter { !isQuiet($0) }
        let found = tiled.enumerated().filter { $0.element.state == .ok }
            .sorted { ($0.element.size, $1.offset) > ($1.element.size, $0.offset) }.map(\.element)
        let rest = tiled.filter { $0.state != .ok }
        return found + rest
    }

    /// The height every tile of the grid gets: the room the longest tile needs
    /// and no more, so no tile has an empty band under its text and the tiles of
    /// a row line up. A line of text is about 34 characters wide on a tile.
    static func tileHeight(_ rows: [GroupRow]) -> CGFloat {
        func lines(_ text: String) -> Int { max(1, Int((Double(text.count) / 34).rounded(.up))) }
        var most: CGFloat = Metrics.resultTile
        for r in rows {
            var h = Metrics.resultTile
            let status = r.stateText ?? r.statusLine
            if r.state != .noAccess { h += CGFloat(lines(status) - 1) * 17 }
            if r.state == .needsHelper { h += 26 }
            for n in r.notes { h += CGFloat(min(2, lines(n))) * 16 + 4 }
            if r.state == .noAccess || r.notes.contains(NoteText.noRootsLine) { h += 26 }
            most = max(most, h)
        }
        return most
    }

    /// "13.4 GB found in 4 groups".
    static func foundLine(total: Int64, items: Int, groups: Int) -> String {
        "\(Format.size(total)) found in \(Format.count(groups, "group", "groups"))"
    }

    var body: some View {
        let rows = model.groupRows
        let ok = rows.filter { $0.state == .ok }
        let total = ok.reduce(Int64(0)) { $0 + $1.size }
        let items = ok.reduce(0) { $0 + $1.itemCount }
        let largest = max(1, ok.map(\.size).max() ?? 1)
        let tiles = Self.tileRows(rows)
        let tileHeight = Self.tileHeight(tiles)
        let quiet = rows.filter(Self.isQuiet)
        VStack(spacing: 0) {
            Scroller {
                VStack(alignment: .leading, spacing: Gap.l) {
                    VStack(alignment: .leading, spacing: Gap.xs) {
                        HStack(spacing: Gap.tight) {
                            Image(systemName: "checkmark.circle.fill").foregroundStyle(Palette.good)
                                .accessibilityHidden(true)
                            Text(model.selectedCount == 0 ? "Nothing selected" : "Ready to clean").foregroundStyle(Palette.secondary)
                        }
                        .font(Typo.heading)
                        if model.selectedCount > 0 { HeroSize(bytes: model.selectedSize) }
                        Text(Self.foundLine(total: total, items: items, groups: ok.count))
                            .font(Typo.lead).foregroundStyle(Palette.text)
                            .frame(maxWidth: Metrics.readable, alignment: .leading)
                            .fixedSize(horizontal: false, vertical: true)
                        Text("Preen selected what is safe to clean. Look at the rest before you clean. Nothing is removed until you press Clean.")
                            .font(Typo.body).foregroundStyle(Palette.secondary)
                            .frame(maxWidth: Metrics.readable, alignment: .leading)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                    .accessibilityElement(children: .combine)
                    if !model.unreadNotes.isEmpty { notes }
                    if !model.infoNotes.isEmpty { infoNotes }
                    LazyVGrid(columns: [GridItem(.adaptive(minimum: 240, maximum: 360), spacing: Gap.m)], spacing: Gap.m) {
                        ForEach(Array(tiles.enumerated()), id: \.element.id) { index, row in
                            GroupTile(model: model, row: row, share: Double(row.size) / Double(largest), height: tileHeight)
                                .risesIn(index: index)
                        }
                    }
                    if !quiet.isEmpty { QuietGroups(rows: quiet) }
                }
                .padding(.horizontal, Gap.xl).padding(.vertical, Gap.l)
            }
            Divider().overlay(Palette.hairline)
            ActionBar(model: model)
        }
    }

    private func toggle(_ flag: Binding<Bool>) {
        withMotion(.snappy, reduce: reduceMotion) { flag.wrappedValue.toggle() }
    }

    private var infoNotes: some View {
        VStack(alignment: .leading, spacing: Gap.s) {
            Button { toggle($showInfo) } label: {
                HStack(spacing: Gap.xs) {
                    Image(systemName: "chevron.right").font(Typo.icon(.xs, .bold))
                        .rotationEffect(.degrees(showInfo ? 90 : 0))
                        .motion(.snappy, value: showInfo)
                    Image(systemName: "info.circle").font(Typo.icon(.s)).accessibilityHidden(true)
                    Text(Format.count(model.infoNotes.count, "note", "notes"))
                }
                .font(Typo.buttonSmall).foregroundStyle(Palette.secondary)
                .contentShape(Rectangle())
            }
            .buttonStyle(PressableStyle())
            .accessibilityValue(showInfo ? "Open" : "Closed")
            if showInfo {
                VStack(alignment: .leading, spacing: Gap.s) {
                    ForEach(Array(model.infoNotes.enumerated()), id: \.offset) { _, n in
                        Text(NoteText.info(n, size: Format.size))
                            .font(Typo.pathLarge).foregroundStyle(Palette.secondary)
                            .lineLimit(3).truncationMode(.middle)
                    }
                }
                .transition(reduceMotion ? .opacity : .reveal)
            }
        }
    }

    private var notes: some View {
        VStack(alignment: .leading, spacing: Gap.s) {
            Button { toggle($showNotes) } label: {
                HStack(spacing: Gap.xs) {
                    Image(systemName: "exclamationmark.triangle.fill").font(Typo.icon(.s, .regular)).accessibilityHidden(true)
                    Image(systemName: "chevron.right").font(Typo.icon(.xs, .bold))
                        .rotationEffect(.degrees(showNotes ? 90 : 0))
                        .motion(.snappy, value: showNotes)
                    Text(Format.count(model.unreadNotes.count, "place could not be fully read", "places could not be fully read"))
                }
                .font(Typo.buttonSmall).foregroundStyle(Palette.warn)
                .contentShape(Rectangle())
            }
            .buttonStyle(PressableStyle())
            .accessibilityValue(showNotes ? "Open" : "Closed")
            if showNotes {
                VStack(alignment: .leading, spacing: Gap.s) {
                    ForEach(Array(model.unreadNotes.enumerated()), id: \.offset) { _, n in
                        Text(NoteText.line(n, size: Format.size))
                            .font(Typo.pathLarge).foregroundStyle(Palette.secondary)
                            .lineLimit(2).truncationMode(.middle)
                    }
                }
                .transition(reduceMotion ? .opacity : .reveal)
            }
        }
    }
}

/// The groups with nothing found: one quiet line under the grid. They stay on
/// the screen, each with its own small tile and name.
struct QuietGroups: View {
    let rows: [GroupRow]
    var body: some View {
        FlowLayout(spacing: Gap.s, lineSpacing: Gap.s) {
            Text("Nothing found in").font(Typo.caption).foregroundStyle(Palette.tertiary)
            ForEach(rows) { row in
                HStack(spacing: Gap.tight) {
                    CategoryTile(CategorySymbol.group(row.id), size: TileSide.chip, dimmed: true)
                    Text(row.title).font(Typo.caption).foregroundStyle(Palette.secondary)
                }
                .padding(.trailing, Gap.xs)
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel("Nothing found in " + rows.map(\.title).joined(separator: ", "))
    }
}

/// Lays its children out in lines, starting a new line when one is full.
struct FlowLayout: Layout {
    var spacing: CGFloat = Gap.s
    var lineSpacing: CGFloat = Gap.s

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        arrange(proposal.width ?? .infinity, subviews).size
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        let placed = arrange(bounds.width, subviews)
        for (view, point) in zip(subviews, placed.points) {
            view.place(at: CGPoint(x: bounds.minX + point.x, y: bounds.minY + point.y), proposal: .unspecified)
        }
    }

    private func arrange(_ width: CGFloat, _ subviews: Subviews) -> (size: CGSize, points: [CGPoint]) {
        var points: [CGPoint] = []
        var x: CGFloat = 0, y: CGFloat = 0, lineHeight: CGFloat = 0, widest: CGFloat = 0
        for v in subviews {
            let s = v.sizeThatFits(.unspecified)
            if x > 0, x + s.width > width { x = 0; y += lineHeight + lineSpacing; lineHeight = 0 }
            points.append(CGPoint(x: x, y: y))
            x += s.width + spacing
            lineHeight = max(lineHeight, s.height)
            widest = max(widest, x - spacing)
        }
        return (CGSize(width: widest, height: y + lineHeight), points)
    }
}

struct GroupTile: View {
    let model: ModuleModel
    let row: GroupRow
    /// This group's size as a fraction of the largest group's, for the bar.
    var share: Double = 0
    /// The height of every tile of the grid.
    var height: CGFloat = Metrics.resultTile
    @State private var hover = false
    @Environment(\.openSettings) private var openSettings

    var body: some View {
        let usable = row.state == .ok
        ZStack(alignment: .topTrailing) {
            // The whole tile is one button: a click anywhere on it opens the
            // review. The tick keeps its own click, on top.
            Button { if usable { model.openReview(group: row.id) } } label: { face(usable: usable) }
                .buttonStyle(PressableStyle())
                .disabled(!usable)
                .accessibilityLabel(usable ? "Review \(row.title)" : row.title)
                .accessibilityValue(Self.spoken(row))
            if usable && row.tickable {
                Button { model.toggleGroup(row.id) } label: { TickBox(state: row.tick) }
                    .buttonStyle(PressableStyle())
                    .recordFrame("tile-tick:\(row.id)")
                    .padding(.top, Gap.sm).padding(.trailing, Gap.sm)
                    .accessibilityLabel("Select \(row.title)")
                    .accessibilityValue(row.tick == .on ? "All selected" : row.tick == .mixed ? "Some selected" : "None selected")
            }
        }
        .overlay(alignment: .bottomTrailing) {
            if let a = action {
                Button(a.title) { a.run() }.buttonStyle(ChipButtonStyle())
                    .padding(Gap.m)
                    .accessibilityLabel(a.label)
                    .recordFrame("tile-action:\(row.id)")
            }
        }
        .frame(maxWidth: .infinity)
        .onHover { hover = $0 }
        .motion(.hover, value: hover)
        .opacity(usable ? 1 : 0.8)
        .recordFrame("tile:\(row.id)")
    }

    /// The button a tile's note asks for: the way out of a dead end.
    private var action: (title: String, label: String, run: () -> Void)? {
        if row.state == .noAccess {
            return ("Allow Access", "Allow Full Disk Access for \(row.title)", { FirstLaunchView.openSettings() })
        }
        if row.state == .needsHelper {
            return (SystemText.setUp, "Set up the helper for \(row.title)", { openSettings() })
        }
        if row.id == "project-build-folders", model.hasSearchFolders, row.notes.contains(NoteText.noRootsLine) {
            return ("Add Folder", "Add a folder to search for build folders", { FolderPicker.choose(model) })
        }
        return nil
    }

    /// What a screen reader says after the name: the size and the line on the tile.
    static func spoken(_ row: GroupRow) -> String {
        var parts = [Format.size(row.size)]
        if let t = row.stateText { parts.append(t) } else if !row.statusLine.isEmpty { parts.append(row.statusLine) }
        return parts.joined(separator: ". ")
    }

    private func face(usable: Bool) -> some View {
        let shape = RoundedRectangle(cornerRadius: Radius.tile, style: .continuous)
        return VStack(alignment: .leading, spacing: Gap.s) {
            HStack(alignment: .center, spacing: Gap.sm) {
                CategoryTile(CategorySymbol.group(row.id), size: TileSide.group, dimmed: !usable)
                Text(row.title).font(Typo.heading)
                    .foregroundStyle(Palette.text).lineLimit(2)
                Spacer(minLength: Gap.s)
                if usable && row.tickable { Color.clear.frame(width: TickBox.target, height: TickBox.target) }
            }
            HStack(alignment: .lastTextBaseline, spacing: Gap.s) {
                // A group that was not scanned has no size: no figure rather than "0 bytes".
                if row.state != .needsHelper { SizeFigure(bytes: row.size, style: .tile) }
                Spacer(minLength: 0)
                if usable {
                    HStack(spacing: Gap.xs) {
                        Text("Review")
                        Image(systemName: "chevron.right").font(Typo.icon(.xs, .bold))
                    }
                    .font(Typo.buttonSmall)
                    .foregroundStyle(hover ? Palette.text : Palette.secondary)
                }
            }
            if usable {
                Capsule().fill(Palette.chip).frame(height: 4)
                    .overlay(alignment: .leading) {
                        GeometryReader { g in
                            Capsule().fill(Palette.accent).frame(width: max(4, g.size.width * min(1, max(0, share))))
                        }
                    }
                    .accessibilityHidden(true)
            }
            if let t = row.stateText {
                if row.state == .noAccess {
                    StatusChip(text: t, symbol: "lock.fill", tint: Palette.warn)
                } else if row.state == .needsHelper {
                    Text(t).font(Typo.body).foregroundStyle(Palette.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                } else {
                    Text(t).font(Typo.body).foregroundStyle(Palette.secondary)
                }
            } else {
                Text(row.statusLine.isEmpty ? Format.count(row.itemCount, "item", "items") + (row.selectedCount > 0
                     ? ", \(row.selectedCount) selected (\(Format.size(row.selectedSize)))" : "") : row.statusLine)
                    .font(Typo.body).foregroundStyle(Palette.secondary).lineLimit(3)
                    .fixedSize(horizontal: false, vertical: true)
            }
            ForEach(row.notes, id: \.self) { n in
                ReasonLine(text: n, tier: .note, lineLimit: 2).help(n)
            }
            if action != nil { Color.clear.frame(height: 22) }
        }
        .padding(Gap.m)
        .frame(maxWidth: .infinity, minHeight: height, maxHeight: height, alignment: .topLeading)
        .background(shape.fill(Palette.tile))
        .overlay(shape.fill(Palette.rowHover.opacity(hover && usable ? 0.5 : 0)).allowsHitTesting(false))
        .overlay(shape.strokeBorder(hover && usable ? Palette.rowHoverStroke : Color.clear, lineWidth: 1))
        .overlay(shape.strokeBorder(Palette.edge, lineWidth: 1))
        .contentShape(shape)
        .accessibilityElement(children: .combine)
    }
}

/// The text of the main button: what the next real step is, with the size
/// that is ticked. The Results bar and the Review footer both use it.
@MainActor
enum MainAction {
    static func label(_ model: ModuleModel) -> String {
        // The button never claims more than the question deletes: with Delete Permanently on it still says Clean.
        let verb = model.dryRun ? "Dry Run" : "Clean"
        return model.selectedCount == 0 ? verb : "\(verb) \(Format.size(model.selectedSize))"
    }
}

/// The bottom bar: free space, the dry-run switch, Start Over and the main button.
struct ActionBar: View {
    let model: ModuleModel
    var body: some View {
        HStack(spacing: Gap.m) {
            VStack(alignment: .leading, spacing: Gap.xs) {
                // Over the Overview's scan the Overview's one button cleans: no switch or choice here.
                if model.hasCleanAction {
                    DryRunSwitch(model: model)
                    RemovalChoice(model: model)
                }
                Text(freeText).font(Typo.caption).foregroundStyle(Palette.secondary)
            }
            Spacer()
            Button("Start Over") { model.startOver() }.buttonStyle(ChipButtonStyle())
            if model.hasCleanAction {
                VStack(alignment: .trailing, spacing: Gap.xs) {
                    Button { Task { await model.clean() } } label: { Text(label) }
                        .buttonStyle(PermanentAwareStyle(warning: model.choosesPermanent && !model.dryRun))
                        .disabled(model.selectedCount == 0)
                        .accessibilityLabel(label)
                        .recordFrame("main-button")
                    if model.choosesPermanent && !model.dryRun { PermanentCaption() }
                }
            }
        }
        .padding(.horizontal, Gap.xl).padding(.vertical, Gap.m)
        .background(Color.black.opacity(0.12))
    }

    private var label: String { MainAction.label(model) }

    private var freeText: String {
        var s = "Free space: \(Format.size(model.free.raw))"
        if let p = model.free.withPurgeable, p > model.free.raw { s += " (\(Format.size(p)) with purgeable)" }
        return s
    }
}

/// The main button: the warning colour while a real clean deletes for good, the usual one otherwise.
struct PermanentAwareStyle: ButtonStyle {
    var warning: Bool
    func makeBody(configuration: Configuration) -> some View {
        StyledButton(configuration: configuration, kind: warning ? .warning : .primary)
    }
}
