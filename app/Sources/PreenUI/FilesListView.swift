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

    var body: some View {
        let rows = model.rows
        VStack(spacing: 0) {
            header
            if let n = model.listNotice {
                Banner(kind: .note, text: n).padding(.horizontal, Gap.l).padding(.bottom, Gap.s)
                    .recordFrame("files-list-notice")
            }
            Scroller {
                VStack(alignment: .leading, spacing: Gap.xs) {
                    if rows.isEmpty {
                        Text(model.items.isEmpty ? FilesText.nothingFound
                             : (model.query.trimmingCharacters(in: .whitespaces).isEmpty ? FilesText.filterNothing : FilesText.searchNothing))
                            .font(Typo.body).foregroundStyle(Palette.secondary)
                            .frame(maxWidth: .infinity).padding(.vertical, Gap.xl)
                    } else {
                        LazyVStack(spacing: Gap.xs) {
                            ForEach(rows, id: \.id) { item in
                                FilesRow(model: model, item: item)
                            }
                        }
                        .animation(reduceMotion ? Motion.fade : Motion.snappy,
                                   value: FilesRowOrder(count: rows.count, first: rows.first?.id, last: rows.last?.id))
                    }
                    notesSection.padding(.top, Gap.m)
                }
                .padding(.horizontal, Gap.l).padding(.vertical, Gap.s)
            }
            Divider().overlay(Palette.hairline)
            footer
        }
    }

    private var header: some View {
        VStack(alignment: .leading, spacing: Gap.cozy) {
            HStack(alignment: .center, spacing: Gap.sm) {
                CategoryTile(CategorySymbol.module(model.id), size: TileSide.header)
                VStack(alignment: .leading, spacing: 2) {
                    Text(ModuleNames.name(for: model.id, fallback: model.title)).font(Typo.title)
                        .foregroundStyle(Palette.text).lineLimit(1)
                    if let f = model.folder {
                        Text("\(FilesText.homePath(f, home: model.home, limit: 70)), \(model.sizeFloor.title) or more")
                            .font(Typo.path).foregroundStyle(Palette.secondary).lineLimit(1).truncationMode(.middle)
                    }
                }
                SizeFigure(bytes: model.items.reduce(0) { $0 + $1.sizeOnDisk }, style: .row).padding(.leading, Gap.xs)
                Spacer(minLength: Gap.m)
                SearchField(prompt: FilesText.searchPrompt, text: Bindable(model).query, focus: $searchFocused)
                    .frame(maxWidth: 260)
                    .recordFrame("files-search")
            }
            HStack(spacing: Gap.m) {
                SegmentedGroup {
                    ForEach(FilesFilter.allCases) { f in
                        ChipChoice(title: "\(FilesText.filterTitle(f)) \(model.count(for: f))", chosen: model.filter == f) {
                            model.filter = f
                        }
                        .recordFrame("files-filter:\(FilesText.filterTitle(f))")
                    }
                }
                .fixedSize()
                Spacer(minLength: 0)
                Text("Sort").font(Typo.caption).foregroundStyle(Palette.tertiary)
                SegmentedGroup {
                    ForEach(FilesSort.allCases) { s in
                        ChipChoice(title: FilesText.sortTitle(s), chosen: model.sort == s) { model.sort = s }
                            .recordFrame("files-sort:\(FilesText.sortTitle(s))")
                    }
                }
                .fixedSize()
            }
            let q = model.query.trimmingCharacters(in: .whitespacesAndNewlines)
            Text(q.isEmpty ? FilesText.filterCaption(model.filter, age: model.age) : FilesText.searchCaption(q))
                .font(Typo.caption).foregroundStyle(Palette.tertiary).lineLimit(1)
        }
        .padding(.horizontal, Gap.l).padding(.top, Gap.s).padding(.bottom, Gap.s)
        .frame(maxWidth: .infinity, alignment: .leading)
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
                        Image(systemName: "chevron.right").font(Typo.icon(.s, .bold))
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

    private var footer: some View {
        let sel = model.selection
        return HStack(spacing: Gap.m) {
            Text(sel.line).font(Typo.body).foregroundStyle(Palette.secondary).monospacedDigit()
                .lineLimit(1).minimumScaleFactor(0.85)
            Spacer()
            Button { model.startOver() } label: {
                HStack(spacing: Gap.tight) {
                    Image(systemName: "chevron.left").font(Typo.icon(.m, .bold)).accessibilityHidden(true)
                    Text("Back")
                }
            }
            .buttonStyle(PillButtonStyle(prominent: false))
            .keyboardShortcut(searchFocused ? nil : KeyboardShortcut.cancelAction)
            .recordFrame("files-back")
            Button { Task { await model.clean() } } label: { Text(FilesText.moveToTrash) }
                .buttonStyle(PillButtonStyle())
                .disabled(sel.count == 0)
                .accessibilityLabel(FilesText.moveToTrash)
                .recordFrame("files-clean")
        }
        .padding(.horizontal, Gap.l).padding(.vertical, Gap.m)
        .background(Color.black.opacity(0.12))
    }
}

// MARK: One row

/// One file or package. A row that can be ticked has a tick and takes a click
/// anywhere; a row that cannot says why and has none.
struct FilesRow: View {
    @Environment(\.renderNow) private var renderNow
    let model: FilesModel
    let item: ItemBody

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
                    Image(systemName: "minus.circle").font(Typo.icon(.xl, .regular)).foregroundStyle(Palette.tertiary)
                        .frame(width: TickBox.target, height: TickBox.target)
                        .accessibilityLabel("\(item.shownName) cannot be selected")
                        .recordFrame("files-notick:\(item.id)")
                }
            }
            CategoryTile(CategorySymbol.fileKind(item.files.kind), size: TileSide.row).padding(.top, 1)
            VStack(alignment: .leading, spacing: 3) {
                Text(item.shownName).font(Typo.rowTitle).foregroundStyle(Palette.text)
                    .lineLimit(1).truncationMode(.middle)
                Text(FilesText.homePath(item.path, home: model.home)).font(Typo.small).foregroundStyle(Palette.tertiary)
                    .lineLimit(1).truncationMode(.middle).help(item.shownPath)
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
                Text(FilesText.frees(item)).font(Typo.small).foregroundStyle(Palette.secondary)
                    .multilineTextAlignment(.trailing).fixedSize(horizontal: false, vertical: true)
                    .frame(maxWidth: 190, alignment: .trailing)
            }
        }
        .padding(.horizontal, Gap.m).padding(.vertical, Gap.cozy)
        .rowCard(interactive: can)
        .opacity(can ? 1 : 0.86)
        // A click anywhere on the row, its edges too, ticks it. A row that cannot be ticked takes none.
        .rowTap(enabled: can) { model.toggle(item) }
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
