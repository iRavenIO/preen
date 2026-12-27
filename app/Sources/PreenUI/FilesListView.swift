import SwiftUI
import PreenKit

/// What the list's animation watches: cheap to compare, and it changes when
/// the filter or the sort moves the rows.
private struct FilesRowOrder: Equatable {
    var count: Int
    var first: String?
    var last: String?
}

/// The list of what the scan found: filters, sort, one row per file, the notes
/// of what was not looked at, and the footer with the main button. Nothing is
/// ticked at the start and there is no tick for the whole list.
struct FilesListView: View {
    let model: FilesModel
    @State private var notesOpen = false
    @State private var searchFocused = false
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @Environment(\.staticRender) private var staticRender
    @Environment(\.staticFullHeight) private var fullHeight

    var body: some View {
        let rows = model.rows
        VStack(spacing: 0) {
            header
            if let n = model.listNotice {
                Banner(kind: .note, text: n).padding(.horizontal, Metrics.pageEdge).padding(.bottom, Gap.s)
                    .recordFrame("files-list-notice")
            }
            if model.list == .sizes && !(staticRender && fullHeight) {
                // The disk map fills the visible part, so it must know how high that is.
                GeometryReader { g in page(rows, viewport: g.size.height) }
            } else {
                page(rows, viewport: 0)
            }
            footer
        }
    }

    private func page(_ rows: [ItemBody], viewport: CGFloat) -> some View {
        Scroller {
            if model.list == .downloads {
                downloadsBody
            } else if model.list == .duplicates {
                FilesDuplicatesBody(model: model)
            } else if model.list == .similar {
                FilesSimilarBody(model: model)
            } else if model.list == .sizes {
                FilesSizesBody(model: model, viewport: viewport)
            } else {
                VStack(alignment: .leading, spacing: Metrics.rowGap) {
                    if model.offersScanAgain { scanAgainLine }
                    if rows.isEmpty {
                        Text(model.largeOldItems.isEmpty ? FilesText.nothingFound
                             : (model.query.trimmingCharacters(in: .whitespaces).isEmpty ? FilesText.filterNothing : FilesText.searchNothing))
                            .font(Typo.body).foregroundStyle(Palette.secondary)
                            .frame(maxWidth: .infinity).padding(.vertical, Gap.xl)
                    } else {
                        ListCard(rows, id: \.id) { FilesRow(model: model, item: $0) }
                        .animation(reduceMotion ? Motion.fade : Motion.snappy,
                                   value: FilesRowOrder(count: rows.count, first: rows.first?.id, last: rows.last?.id))
                    }
                    notesSection.padding(.top, Gap.m)
                }
                .padding(.horizontal, Metrics.pageEdge).padding(.vertical, Gap.s)
            }
        }
    }

    private var header: some View {
        let q = model.query.trimmingCharacters(in: .whitespacesAndNewlines)
        let lead = q.isEmpty || model.list == .sizes || model.list == .similar
            ? (model.list == .largeOld ? FilesText.filterCaption(model.filter, age: model.age) : FilesText.listCaption(model.list, ticks: model.shownSizeChildren.contains { model.canRemove($0) }))
            : FilesText.searchCaption(q)
        let text = FilesText.head(model.list, folder: model.folder, home: model.home, largeFloor: model.sizeFloor.title, caption: lead)
        return ListPageHead(title: ModuleNames.name(for: model.id, fallback: model.title), lead: text) {
            SizeFigure(bytes: model.list == .sizes ? (model.sizeCrumbs.first?.onDisk ?? 0)
                       : listItems(model.list).reduce(0) { $0 + $1.sizeOnDisk }, style: .row)
        } tools: {
            VStack(alignment: .leading, spacing: Gap.s) {
                ChipRow {
                    ForEach(FilesList.allCases) { l in
                        ChipChoice(title: l == .sizes || l == .similar || (l == .duplicates && !model.duplicatesScanned) ? FilesText.listTitle(l)
                                   : "\(FilesText.listTitle(l)) \(listItems(l).count)",
                                   chosen: model.list == l) { model.list = l }
                            .recordFrame("files-list:\(l.rawValue)")
                    }
                }
                // Search and sort do not apply to the Folder sizes list, nor to Similar photos.
                if model.list != .sizes && model.list != .similar { tools }
            }
        }
    }

    private var tools: some View {
        ListTools {
            if model.list == .largeOld {
                ChipRow {
                    ForEach(FilesFilter.allCases) { f in
                        ChipChoice(title: "\(FilesText.filterTitle(f)) \(model.count(for: f))", chosen: model.filter == f) {
                            model.filter = f
                        }
                        .recordFrame("files-filter:\(FilesText.filterTitle(f))")
                    }
                }
            }
        } sort: {
            if model.list == .largeOld {
                SortChoice(choices: FilesSort.allCases, chosen: Bindable(model).sort, title: FilesText.sortTitle)
            } else if model.list == .downloads {
                SortChoice(choices: DownloadsSort.allCases, chosen: Bindable(model).downloadsSort, title: FilesText.downloadsSortTitle)
            }
        } search: {
            SearchField(prompt: FilesText.searchPrompt, text: Bindable(model).query, focus: $searchFocused)
                .recordFrame("files-search")
        }
    }

    /// The items a list shows, whatever the search.
    private func listItems(_ l: FilesList) -> [ItemBody] {
        switch l {
        case .largeOld: model.largeOldItems
        case .downloads: model.downloadItems
        case .duplicates: model.duplicateItems
        case .similar: model.similarItems
        case .sizes: []
        }
    }

    // MARK: Downloads

    @ViewBuilder private var downloadsBody: some View {
        let sources = model.downloadSources
        let noteLines = model.downloadNoteLines
        VStack(alignment: .leading, spacing: Gap.s) {
            if model.offersScanAgain { scanAgainLine }
            if !noteLines.isEmpty {
                VStack(alignment: .leading, spacing: 2) {
                    ForEach(noteLines) { l in
                        Text(l.text).font(Typo.caption).foregroundStyle(Palette.secondary)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                .recordFrame("files-dl-notes")
            }
            if sources.isEmpty {
                Text(model.downloadItems.isEmpty ? FilesText.downloadsNothing : FilesText.downloadsNothingSearch)
                    .font(Typo.body).foregroundStyle(Palette.secondary)
                    .frame(maxWidth: .infinity).padding(.vertical, Gap.xl)
            }
            ForEach(sources) { source in
                FilesSourceHeader(model: model, source: source).padding(.top, Gap.xs)
                ListCard(source.items, id: \.id) { FilesRow(model: model, item: $0, downloads: true) }
            }
        }
        .padding(.horizontal, Metrics.pageEdge).padding(.vertical, Gap.s)
    }

    /// Said once over a list with pictures that only a new scan can offer a tick for.
    private var scanAgainLine: some View {
        HStack(spacing: Gap.m) {
            Text(FilesText.similarScanFirst).font(Typo.caption).foregroundStyle(Palette.secondary)
                .fixedSize(horizontal: false, vertical: true)
            Spacer(minLength: Gap.s)
            Button(FilesText.scanAgain) { Task { await model.scanAgain() } }
                .buttonStyle(ChipButtonStyle())
                .recordFrame("files-scan-again")
        }
    }

    // MARK: Not looked at

    @ViewBuilder private var notesSection: some View {
        let lines = model.noteLines
        if !lines.isEmpty {
            VStack(alignment: .leading, spacing: Gap.s) {
                Button {
                    withMotion(.snappy, reduce: reduceMotion) { notesOpen.toggle() }
                } label: {
                    HStack(spacing: Gap.s) {
                        Image(systemName: "chevron.right").font(Typo.icon(.s))
                            .rotationEffect(.degrees(notesOpen ? 90 : 0)).motion(.snappy, value: notesOpen).frame(width: 12)
                        Text("\(FilesText.notLookedAt) (\(lines.count))").font(Typo.heading)
                        Spacer()
                    }
                    .foregroundStyle(Palette.text)
                    .contentShape(Rectangle())
                }
                .buttonStyle(PressableStyle())
                .accessibilityValue(notesOpen ? "Open" : "Closed")
                .recordFrame("files-notes")
                if notesOpen {
                    VStack(alignment: .leading, spacing: Gap.s) {
                        ForEach(lines) { l in
                            VStack(alignment: .leading, spacing: 2) {
                                Text(l.title).font(Typo.bodyMedium).foregroundStyle(Palette.text)
                                Text(l.text).font(Typo.caption).foregroundStyle(Palette.secondary)
                                    .fixedSize(horizontal: false, vertical: true)
                            }
                        }
                    }
                    .padding(.leading, 20)
                    .transition(reduceMotion ? .opacity : .reveal)
                }
            }
            .padding(Gap.m).frame(maxWidth: .infinity, alignment: .leading).tile()
        }
    }

    // MARK: Footer

    /// True while the body of the shown list holds the button that starts its own scan.
    private var offersListScan: Bool {
        switch model.list {
        case .duplicates: !model.duplicatesScanned
        case .similar: model.offersSimilar && model.similarStage != .result
        default: false
        }
    }

    private var footer: some View {
        let similar = model.list == .similar
        let sel = similar ? model.similarSelection : model.selection
        // The Folder sizes list has its own words and button.
        let sizes = model.list == .sizes
        return BottomBar {
            if sizes && model.sizesScanned {
                BarLines(SizeRemoveText.selected(count: model.tickedSizeNodes.count, bytes: model.tickedSizeBytes))
            } else if !sizes {
                BarLines(sel.line)
            }
        } actions: {
            Button { model.startOver() } label: {
                HStack(spacing: Gap.tight) {
                    Image(systemName: "chevron.left").font(Typo.icon(.m)).accessibilityHidden(true)
                    Text("Back")
                }
            }
            .buttonStyle(PillButtonStyle(prominent: false))
            .keyboardShortcut(searchFocused ? nil : KeyboardShortcut.cancelAction)
            .recordFrame("files-back")
            if !sizes {
                let title = FilesText.trashButton(count: sel.count, bytes: sel.onDisk, dryRun: model.dryRun)
                Button { Task { if similar { await model.cleanSimilar() } else { await model.clean() } } } label: { Text(title) }
                    // One filled button in the view: while the page offers its own scan, that one is filled.
                    .buttonStyle(PillButtonStyle(prominent: sel.count > 0 || !offersListScan))
                    .disabled(sel.count == 0)
                    .accessibilityLabel(title)
                    .recordFrame("files-clean")
            } else if model.sizesScanned {
                let count = model.tickedSizeNodes.count
                let title = SizeRemoveText.bar(count: count, bytes: model.tickedSizeBytes, dryRun: model.dryRun)
                Button { Task { await model.askSizeRemoval() } } label: { Text(title) }
                    .buttonStyle(PillButtonStyle())
                    .disabled(count == 0 || model.state != .list)
                    .accessibilityLabel(title)
                    .recordFrame("files-size-move")
            }
        }
    }
}

// MARK: One row

/// One file or package. A row that can be ticked has a tick and takes a click
/// anywhere; a row that cannot says why and has none.
struct FilesRow: View {
    @Environment(\.renderNow) private var renderNow
    let model: FilesModel
    let item: ItemBody
    /// True in the Downloads list: the row says the kind and the date added in place of the path.
    var downloads = false

    var body: some View {
        let can = model.canSelect(item)
        let reason = model.unselectableReason(item)
        let marks = FilesText.marks(item)
        let now = renderNow ?? Date()
        HStack(alignment: .top, spacing: Gap.m) {
            Group {
                if can {
                    TickButton(state: model.isSelected(item) ? .on : .off, enabled: true, label: item.shownName,
                               value: model.isSelected(item) ? "Selected" : "Not selected") { model.toggle(item) }
                        .recordFrame("files-tick:\(item.id)")
                } else {
                    Image(systemName: "lock").font(Typo.icon(.m)).foregroundStyle(Palette.secondary)
                        .frame(width: TickBox.target, height: TickBox.target, alignment: .leading)
                        .accessibilityLabel("\(item.shownName) cannot be selected")
                        .recordFrame("files-notick:\(item.id)")
                }
            }
            CategoryTile(CategorySymbol.fileKind(item.files.kind), size: TileSide.row).padding(.top, 1)
            VStack(alignment: .leading, spacing: 3) {
                Text(item.shownName).font(Typo.rowTitle).foregroundStyle(Palette.text)
                    .lineLimit(1).truncationMode(.middle).help(item.shownName)
                if downloads {
                    Text("\(FilesText.downloadKind(item)), \(FilesText.addedLine(item, now: now))").font(Typo.small)
                        .foregroundStyle(Palette.tertiary).lineLimit(1).help(item.shownPath)
                } else {
                    Text(FilesText.homePath(item.path, home: model.home)).font(Typo.small).foregroundStyle(Palette.tertiary)
                        .lineLimit(1).truncationMode(.middle).help(item.shownPath)
                }
                Text(FilesText.lastOpened(item, now: now)).font(Typo.small).foregroundStyle(Palette.secondary)
                if !marks.isEmpty {
                    WrapLayout(spacing: Gap.xs, lineSpacing: Gap.xs) {
                        ForEach(Array(marks.enumerated()), id: \.offset) { _, m in
                            StatusChip(text: m.text, symbol: m.symbol, tint: tint(m.tier))
                        }
                    }
                    .padding(.top, 2)
                }
                if let reason { ReasonLine(text: reason, tier: .note) }
                if !item.files.elsewhere.isEmpty, model.canShowModule(item.files.elsewhere) {
                    Button("Show in \(FilesText.moduleLabel(item.files.elsewhere))") { model.showModule(item.files.elsewhere) }
                        .buttonStyle(ChipButtonStyle())
                        .padding(.top, 2)
                        .recordFrame("files-show:\(item.id)")
                }
            }
            Spacer(minLength: Gap.s)
            VStack(alignment: .trailing, spacing: 3) {
                Text(SizeText.format(item.sizeOnDisk)).font(Typo.rowFigure).foregroundStyle(Palette.text).monospacedDigit()
                // Said only when it tells more than the size above it.
                if FilesText.frees(item) != "frees \(SizeText.format(item.sizeOnDisk))" {
                    Text(FilesText.frees(item)).font(Typo.small).foregroundStyle(Palette.secondary)
                        .multilineTextAlignment(.trailing).fixedSize(horizontal: false, vertical: true)
                        .frame(maxWidth: 190, alignment: .trailing)
                }
            }
        }
        .padding(.horizontal, Gap.m).padding(.vertical, Gap.cozy)
        .rowCard(interactive: can)
        // A click anywhere on the row, its edges too, ticks it. A row that cannot be ticked takes none.
        .rowTap(enabled: can) { model.toggle(item) }
        .fileRowMenu(path: item.path)
        .recordFrame("files-row:\(item.id)")
    }

    private func tint(_ t: FilesText.Mark.Tier) -> Color {
        switch t {
        case .note: Palette.secondary
        case .caution: Palette.secondary
        case .locked: Palette.secondary
        }
    }
}

/// The header of one source in the Downloads list, with the one group tick of the module.
struct FilesSourceHeader: View {
    let model: FilesModel
    let source: DownloadSource

    var body: some View {
        let tick = model.sourceTick(source)
        HStack(spacing: Gap.m) {
            if let tick {
                TickButton(state: tick, enabled: true, label: "All files from \(source.name)",
                           value: tick == .on ? "All selected" : (tick == .mixed ? "Some selected" : "None selected")) {
                    model.toggleSource(source.id)
                }
                .recordFrame("files-source-tick:\(source.id)")
            } else {
                Color.clear.frame(width: TickBox.target, height: TickBox.target)
            }
            Text(verbatim: source.name).font(Typo.heading).foregroundStyle(Palette.text).lineLimit(1).truncationMode(.middle)
                .help(source.name).accessibilityAddTraits(.isHeader)
            Text("\(FilesText.itemsLine(source.items.count)), \(SizeText.format(source.bytes))").font(Typo.small)
                .foregroundStyle(Palette.secondary).monospacedDigit()
            Spacer(minLength: 0)
        }
        .padding(.horizontal, Gap.m)
        .recordFrame("files-source:\(source.id)")
    }
}

/// A group of choices: one capsule while it fits on a line, else the chips on as many lines as they need.
struct ChipRow<Content: View>: View {
    @ViewBuilder var content: Content
    var body: some View {
        ViewThatFits(in: .horizontal) {
            SegmentedGroup { content }.fixedSize()
            WrapLayout(spacing: Gap.xs, lineSpacing: Gap.xs) { content }
        }
    }
}

/// Lays its children out left to right and wraps them onto new lines.
struct WrapLayout: Layout {
    var spacing: CGFloat = 6
    var lineSpacing: CGFloat = 6

    private func lines(_ subviews: Subviews, width: CGFloat) -> [[Int]] {
        var out: [[Int]] = [[]]
        var x: CGFloat = 0
        for (i, s) in subviews.enumerated() {
            let w = s.sizeThatFits(.unspecified).width
            if x > 0, x + w > width { out.append([]); x = 0 }
            out[out.count - 1].append(i)
            x += w + spacing
        }
        return out
    }

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        let width = proposal.width ?? .infinity
        var height: CGFloat = 0
        var widest: CGFloat = 0
        for (n, line) in lines(subviews, width: width).enumerated() {
            let sizes = line.map { subviews[$0].sizeThatFits(.unspecified) }
            height += (sizes.map(\.height).max() ?? 0) + (n > 0 ? lineSpacing : 0)
            widest = max(widest, sizes.reduce(0) { $0 + $1.width } + spacing * CGFloat(max(0, sizes.count - 1)))
        }
        return CGSize(width: proposal.width == nil ? widest : min(widest, width), height: height)
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        var y = bounds.minY
        for line in lines(subviews, width: bounds.width) {
            var x = bounds.minX
            var rowHeight: CGFloat = 0
            for i in line {
                let s = subviews[i].sizeThatFits(.unspecified)
                subviews[i].place(at: CGPoint(x: x, y: y), proposal: ProposedViewSize(s))
                x += s.width + spacing
                rowHeight = max(rowHeight, s.height)
            }
            y += rowHeight + lineSpacing
        }
    }
}
