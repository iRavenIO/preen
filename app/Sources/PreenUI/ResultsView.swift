import SwiftUI
import PreenKit

struct ResultsView: View {
    let model: ModuleModel
    /// The way back for a result of the Overview's scan, which is cleaned there.
    var backToOverview: (() -> Void)? = nil
    @State private var showNotes = true
    @State private var showInfo = true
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
            if r.state == .needsHelper { h += Metrics.control + Gap.s }
            for n in r.notes { h += CGFloat(min(2, lines(n))) * 16 + 4 }
            if r.state == .noAccess || r.notes.contains(NoteText.noRootsLine) { h += Metrics.control + Gap.s }
            most = max(most, h)
        }
        return most
    }

    /// The narrowest card, and the widest grid: a fourth card does not fit in it.
    static let cardMinimum: CGFloat = 250
    static let gridWidth: CGFloat = 4 * cardMinimum + 3 * Gap.m - 1

    /// The name on a card, on one line: the installers' group says the rest of its name in its last line.
    static func shortTitle(_ row: GroupRow) -> (title: String, rest: String?) {
        let tail = " and disk images"
        return row.title.hasSuffix(tail) ? (String(row.title.dropLast(tail.count)), "Disk images too.") : (row.title, nil)
    }

    /// The height every card keeps for its name: two lines as soon as one name needs them, so that the figures, the bars
    /// and the last lines of a row stand beside each other.
    static func titleHeight(_ rows: [GroupRow]) -> CGFloat {
        rows.contains { shortTitle($0).title.count > 22 } ? 40 : TileSide.group
    }

    /// How much of a group is ticked, for the bar on its card.
    static func tickedShare(_ row: GroupRow) -> Double {
        row.size > 0 ? min(1, Double(row.selectedSize) / Double(row.size)) : 0
    }

    /// "13.4 GB found in 4 groups".
    static func foundLine(total: Int64, items: Int, groups: Int) -> String {
        "\(Format.size(total)) found in \(Format.count(groups, "group", "groups"))"
    }

    /// The head of a result. With nothing selected there is no tick: the page says what was found.
    static func head(selected: Int, privacy: Bool) -> (word: String, ticked: Bool) {
        if selected > 0 { return ("Ready to clean", true) }
        return (privacy ? "Nothing selected" : "Found", false)
    }

    /// True while the ticks are still the ones the scan made.
    private var selectionIsPreens: Bool {
        model.selected == Set(model.items.filter {
            $0.preselected && model.canSelect($0) && !OwnerQuitText.isQuittable($0)
        }.map(\.id))
    }

    /// The sentences under the figure. They never say Preen selected something when it selected nothing.
    static func lead(total: Int64, items: Int, groups: Int, selected: Int, privacy: Bool, canClean: Bool,
                     byPreen: Bool = true) -> String {
        let end = canClean ? "Nothing is removed until you press Clean." : "Clean it from the Overview."
        if privacy { return foundLine(total: total, items: items, groups: groups) + ". " + PrivacyText.intro }
        if selected == 0 {
            return "In \(Format.count(groups, "group", "groups")). Nothing is selected yet. Choose what to clean. \(end)"
        }
        let found = foundLine(total: total, items: items, groups: groups)
        if !byPreen { return "\(found). Look at the list before you clean. \(end)" }
        return "\(found). Preen selected what is safe to clean. Look at the rest before you clean. \(end)"
    }

    var body: some View {
        let rows = model.groupRows
        let ok = rows.filter { $0.state == .ok }
        let total = ok.reduce(Int64(0)) { $0 + $1.size }
        let tiles = Self.tileRows(rows)
        let tileHeight = Self.tileHeight(tiles)
        let items = ok.reduce(0) { $0 + $1.itemCount }
        let quiet = rows.filter(Self.isQuiet)
        ScrollViewReader { proxy in
        VStack(spacing: 0) {
            Scroller {
                VStack(alignment: .leading, spacing: Gap.l) {
                    VStack(alignment: .leading, spacing: Gap.s) {
                        let head = Self.head(selected: model.selectedCount, privacy: model.isPrivacy)
                        HStack(spacing: Gap.tight) {
                            if head.ticked {
                                Image(systemName: "checkmark.circle").foregroundStyle(Palette.good)
                                    .accessibilityHidden(true)
                            }
                            Text(head.word).foregroundStyle(Palette.text)
                        }
                        .font(Typo.heading)
                        .accessibilityAddTraits(.isHeader)
                        if model.selectedCount > 0 { HeroSize(bytes: model.selectedSize) }
                        else if !model.isPrivacy { HeroSize(bytes: total) }
                        Text(Self.lead(total: total, items: items, groups: ok.count, selected: model.selectedCount,
                                       privacy: model.isPrivacy, canClean: model.hasCleanAction,
                                       byPreen: selectionIsPreens))
                            .font(Typo.lead).foregroundStyle(Palette.secondary)
                            .frame(maxWidth: Metrics.readable, alignment: .leading)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                    .accessibilityElement(children: .combine)
                    if model.isPrivacy { PrivacyAccessLine(model: model) }
                    if !model.unreadNotes.isEmpty { notes }
                    if !model.infoNotes.isEmpty { infoNotes }
                    // Three cards beside each other at most, two or one where three do not fit.
                    LazyVGrid(columns: [GridItem(.adaptive(minimum: Self.cardMinimum), spacing: Gap.m)], spacing: Gap.m) {
                        ForEach(Array(tiles.enumerated()), id: \.element.id) { index, row in
                            GroupTile(model: model, row: row, share: Self.tickedShare(row), height: tileHeight, titleHeight: Self.titleHeight(tiles))
                                .risesIn(index: index)
                                .id(row.id)
                        }
                    }
                    .frame(maxWidth: Self.gridWidth, alignment: .leading)
                    if !quiet.isEmpty { QuietGroups(rows: quiet) }
                    if model.isPrivacy, let wifi = model.wifi { WifiCard(model: wifi) }
                    if model.isPrivacy, let show = model.onShowPermissions {
                        Button(PrivacyText.permissionsLink) { show() }
                            .buttonStyle(.link).font(Typo.body)
                            .recordFrame("privacy-permissions")
                    }
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding(.horizontal, Metrics.pageEdge).pageTop().padding(.bottom, Gap.l)
            }
            ActionBar(model: model, backToOverview: backToOverview)
        }
        .onAppear { useFocus(proxy, tiles) }
        .onChange(of: model.focusGroup) { _, _ in useFocus(proxy, tiles) }
        .onChange(of: rows.map(\.id)) { _, _ in useFocus(proxy, tiles) }
        }
    }

    /// Scrolls the asked group to the top, once. A group that is not shown clears the request.
    private func useFocus(_ proxy: ScrollViewProxy, _ tiles: [GroupRow]) {
        switch model.focusAnswer(tiled: tiles.map(\.id)) {
        case .none, .wait: return
        case .clear: model.focusGroup = nil
        case .scroll(let id):
            model.focusGroup = nil
            withMotion(.snappy, reduce: reduceMotion) { proxy.scrollTo(id, anchor: .top) }
        }
    }

    private func toggle(_ flag: Binding<Bool>) {
        withMotion(.snappy, reduce: reduceMotion) { flag.wrappedValue.toggle() }
    }

    private var infoNotes: some View {
        VStack(alignment: .leading, spacing: Gap.s) {
            Button { toggle($showInfo) } label: {
                HStack(spacing: Gap.xs) {
                    Image(systemName: "chevron.right").font(Typo.icon(.xs))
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
                    Image(systemName: "info.circle").font(Typo.icon(.s)).accessibilityHidden(true)
                    Image(systemName: "chevron.right").font(Typo.icon(.xs))
                        .rotationEffect(.degrees(showNotes ? 90 : 0))
                        .motion(.snappy, value: showNotes)
                    Text(Format.count(model.unreadNotes.count, "place could not be fully read", "places could not be fully read"))
                }
                .font(Typo.buttonSmall).foregroundStyle(Palette.secondary)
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
/// the screen, each with its own small icon and name.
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
    /// How much of the group is ticked, for the bar.
    var share: Double = 0
    /// The height of every tile of the grid.
    var height: CGFloat = Metrics.resultTile
    var titleHeight: CGFloat = TileSide.group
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
                Button { model.toggleGroup(row.id) } label: { TickBox(state: row.tick, atEdge: false) }
                    .buttonStyle(PressableStyle())
                    .recordFrame("tile-tick:\(row.id)")
                    // Its middle is that of the icon and the name, its right edge that of the text.
                    .padding(.top, Gap.m + (titleHeight - TickBox.target) / 2).padding(.trailing, Gap.m - TickBox.inset)
                    .accessibilityLabel("Select \(row.title)")
                    .accessibilityValue(row.tick == .on ? "All selected" : row.tick == .mixed ? "Some selected" : "None selected")
            }
        }
        .overlay(alignment: .bottomTrailing) {
            if let a = action {
                Button(a.title) { a.run() }.buttonStyle(ChipButtonStyle()).environment(\.onCard, true)
                    .padding(Gap.m)
                    .accessibilityLabel(a.label)
                    .recordFrame("tile-action:\(row.id)")
            }
        }
        .frame(maxWidth: .infinity)
        .onHover { hover = $0 }
        .motion(.hover, value: hover)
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
        parts += row.notes
        if let t = row.stateText { parts.append(t) } else if !row.statusLine.isEmpty { parts.append(row.statusLine) }
        return parts.joined(separator: ". ")
    }

    private func face(usable: Bool) -> some View {
        let shape = RoundedRectangle(cornerRadius: Radius.tile, style: .continuous)
        return VStack(alignment: .leading, spacing: Gap.s) {
            HStack(alignment: .center, spacing: Gap.s) {
                CategoryTile(CategorySymbol.group(row.id), size: TileSide.group, dimmed: !usable, centred: true)
                Text(ResultsView.shortTitle(row).title).font(Typo.heading)
                    .foregroundStyle(Palette.text).lineLimit(2).help(row.title)
                Spacer(minLength: Gap.s)
                if usable && row.tickable { Color.clear.frame(width: TickBox.target, height: TickBox.target) }
            }
            .frame(height: titleHeight)
            HStack(alignment: .lastTextBaseline, spacing: Gap.s) {
                // A group that was not scanned has no size: no figure rather than "0 bytes".
                if row.state != .needsHelper { SizeFigure(bytes: row.size, style: .tile) }
                Spacer(minLength: 0)
            }
            if usable {
                // The bar speaks only for a part: none and all are said in words. Its room stays.
                Capsule().fill(Palette.chip).frame(height: 4)
                    .overlay(alignment: .leading) {
                        GeometryReader { g in
                            Capsule().fill(Palette.data1).frame(width: share > 0 ? max(4, g.size.width * min(1, share)) : 0)
                        }
                    }
                    .opacity(share > 0 && share < 1 ? 1 : 0)
                    .accessibilityHidden(true)
            }
            if let t = row.stateText {
                if row.state == .noAccess {
                    StatusChip(text: t, symbol: "lock", tint: Palette.secondary)
                } else if row.state == .needsHelper {
                    Text(t).font(Typo.body).foregroundStyle(Palette.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                } else {
                    Text(t).font(Typo.body).foregroundStyle(Palette.secondary)
                }
            } else {
                Text(row.statusLine.isEmpty ? Format.count(row.itemCount, "item", "items") + (row.selectedCount > 0
                     ? ", \(row.selectedCount) selected (\(Format.size(row.selectedSize)))" : "") : row.statusLine + (ResultsView.shortTitle(row).rest.map { " " + $0 } ?? ""))
                    .font(Typo.body).foregroundStyle(Palette.secondary).lineLimit(3)
                    .fixedSize(horizontal: false, vertical: true)
            }
            ForEach(row.notes, id: \.self) { n in
                ReasonLine(text: n, tier: .note, lineLimit: 2).help(n)
            }
            if action != nil { Color.clear.frame(height: Metrics.control) }
        }
        .padding(Gap.m)
        .frame(maxWidth: .infinity, minHeight: height, maxHeight: height, alignment: .topLeading)
        .background(shape.fill(Palette.tile))
        .overlay(shape.fill(Palette.rowHover.opacity(hover && usable ? 0.5 : 0)).allowsHitTesting(false))
        .overlay(shape.strokeBorder(Palette.hairline, lineWidth: 1))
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

/// The bottom bar: the free space at the left; Start Over, the dry-run switch and the main button at the right. A result of
/// the Overview's scan is cleaned from the Overview: the way back is the main button then.
struct ActionBar: View {
    let model: ModuleModel
    var backToOverview: (() -> Void)? = nil
    var body: some View {
        // The choice of what a clean does stands among the words and is never cut.
        BottomBar(room: model.hasCleanAction && model.supportsPermanentDelete && model.selectedCount > 0 ? 280 : 120) {
            // Over the Overview's scan the Overview's one button cleans: no switch or choice here.
            if model.hasCleanAction, model.supportsPermanentDelete, model.selectedCount > 0 {
                Text(freeText).font(Typo.small).foregroundStyle(Palette.secondary).help(purgeable ?? "")
                    .accessibilityLabel([freeText, purgeable].compactMap { $0 }.joined(separator: ". "))
                RemovalChoice(model: model)
            } else {
                BarLines(freeText, help: purgeable)
            }
        } actions: {
            Button("Start Over") { model.startOver() }.buttonStyle(PillButtonStyle(prominent: false))
            if model.hasCleanAction {
                // Dry run is said in one place, beside the button it changes.
                DryRunSwitch(model: model)
                Button { Task { await model.clean() } } label: { Text(label) }
                    .buttonStyle(PermanentAwareStyle(warning: model.choosesPermanent && !model.dryRun))
                    .disabled(model.selectedCount == 0)
                    .accessibilityLabel(label)
                    .recordFrame("main-button")
            } else if let backToOverview {
                Button("Back to Overview", action: backToOverview).buttonStyle(PillButtonStyle())
                    .recordFrame("back-to-overview")
            }
        }
    }

    private var label: String { MainAction.label(model) }
    private var freeText: String { "Free space: \(Format.size(model.free.raw))" }
    private var purgeable: String? {
        guard let p = model.free.withPurgeable, p > model.free.raw else { return nil }
        return "\(Format.size(p)) with what macOS can free itself"
    }
}

/// The main button: the warning colour while a real clean deletes for good, the usual one otherwise.
struct PermanentAwareStyle: ButtonStyle {
    var warning: Bool
    func makeBody(configuration: Configuration) -> some View {
        StyledButton(configuration: configuration, kind: warning ? .destructive : .primary)
    }
}
