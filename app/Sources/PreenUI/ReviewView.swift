import SwiftUI
import PreenKit

enum ReviewSort: String, CaseIterable, Identifiable {
    case size = "Size", name = "Name", date = "Last used"
    var id: String { rawValue }
}

/// Filters and orders the items of one group for display. Pure, so it is tested.
enum ReviewList {
    static func arrange(_ items: [ItemBody], query: String, sort: ReviewSort) -> [ItemBody] {
        let q = query.trimmingCharacters(in: .whitespacesAndNewlines)
        let shown = q.isEmpty ? items : items.filter { $0.path.localizedCaseInsensitiveContains(q) || $0.label.localizedCaseInsensitiveContains(q) }
        switch sort {
        case .size:
            return shown.sorted { ($0.sizeOnDisk, $1.path) > ($1.sizeOnDisk, $0.path) }
        case .name:
            return shown.sorted {
                let c = $0.displayName.localizedStandardCompare($1.displayName)
                return c == .orderedSame ? $0.path < $1.path : c == .orderedAscending
            }
        case .date:
            // Most recently used first; items with no date last.
            return shown.sorted {
                let a = Format.date($0.lastUsed), b = Format.date($1.lastUsed)
                switch (a, b) {
                case (nil, nil): return $0.path < $1.path
                case (nil, _): return false
                case (_, nil): return true
                case (let x?, let y?): return x == y ? $0.path < $1.path : x > y
                }
            }
        }
    }
}

struct ReviewView: View {
    let model: ModuleModel
    let groupID: String
    @State private var query = ""
    @State private var sort = ReviewSort.size
    @Environment(\.staticRender) private var staticRender

    var body: some View {
        let rows = model.groupRows
        let current = rows.first { $0.id == groupID }
        let shown = ReviewList.arrange(model.items(inGroup: groupID), query: query, sort: sort)
        HStack(spacing: 0) {
            groupList(rows)
            Divider().overlay(Palette.hairline)
            VStack(spacing: 0) {
                header(current)
                if shown.isEmpty {
                    Text(query.isEmpty ? "Nothing in this group." : "No item matches the search.")
                        .foregroundStyle(Palette.secondary).frame(maxWidth: .infinity, maxHeight: .infinity)
                } else {
                    Scroller {
                        LazyVStack(spacing: Gap.xs) {
                            ForEach(shown, id: \.id) { ItemRow(model: model, item: $0) }
                        }
                        .padding(.horizontal, Gap.l).padding(.vertical, Gap.s)
                    }
                }
                Divider().overlay(Palette.hairline)
                HStack {
                    Text(model.selectedCount == 0 ? "Nothing selected"
                         : "\(Format.count(model.selectedCount, "item", "items")) selected, \(Format.size(model.selectedSize))")
                        .font(Typo.body).foregroundStyle(Palette.secondary).monospacedDigit()
                    Spacer()
                    Button("Back") { model.closeReview() }.buttonStyle(PillButtonStyle())
                        .keyboardShortcut(.cancelAction)
                }
                .padding(.horizontal, Gap.l).padding(.vertical, Gap.m)
                .background(Color.black.opacity(0.12))
            }
        }
    }

    private func groupList(_ rows: [GroupRow]) -> some View {
        Scroller {
            VStack(alignment: .leading, spacing: Gap.xs) {
                SectionTitle(title: "Groups").padding(.bottom, Gap.xs).padding(.horizontal, Gap.s)
                ForEach(rows) { r in GroupListRow(model: model, row: r, chosen: r.id == groupID) }
            }
            .padding(Gap.m)
        }
        .frame(width: 250)
        .background(Color.black.opacity(0.1))
    }

    private func header(_ current: GroupRow?) -> some View {
        VStack(alignment: .leading, spacing: Gap.s + 2) {
            HStack(alignment: .firstTextBaseline, spacing: Gap.m) {
                Text(current?.title ?? groupID).font(Typo.title).foregroundStyle(Palette.text).lineLimit(1)
                if let c = current {
                    Text(Format.size(c.size)).font(.system(size: 16, weight: .medium, design: .rounded))
                        .foregroundStyle(Palette.secondary).monospacedDigit()
                }
                Spacer(minLength: 0)
            }
            HStack(spacing: Gap.m) {
                SearchField(prompt: "Search by path", text: $query)
                SegmentedGroup {
                    ForEach(ReviewSort.allCases) { s in
                        ChipChoice(title: s.rawValue, chosen: sort == s) { sort = s }
                    }
                }
            }
        }
        .padding(.horizontal, Gap.l).padding(.top, Gap.s).padding(.bottom, Gap.m)
        .frame(maxWidth: .infinity, alignment: .leading)
    }
}

/// One group in the list at the left of the review.
struct GroupListRow: View {
    let model: ModuleModel
    let row: GroupRow
    let chosen: Bool
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @State private var hover = false

    var body: some View {
        let shape = RoundedRectangle(cornerRadius: Radius.small - 2, style: .continuous)
        HStack(spacing: Gap.s) {
            if row.state == .ok {
                Button { model.toggleGroup(row.id) } label: { TickBox(state: row.tick) }.buttonStyle(.plain)
                    .accessibilityLabel("Select \(row.title)")
            } else {
                TickBox(state: .off, enabled: false)
            }
            Button { model.openReview(group: row.id) } label: {
                VStack(alignment: .leading, spacing: 1) {
                    Text(row.title).font(.system(size: 14, weight: chosen ? .semibold : .medium))
                        .foregroundStyle(Palette.text).lineLimit(2)
                    Text(row.stateText ?? Format.size(row.size)).font(Typo.caption)
                        .foregroundStyle(Palette.secondary).monospacedDigit()
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
        }
        .padding(Gap.s)
        .background(shape.fill(chosen ? Color.white.opacity(0.13) : (hover ? Palette.row : Color.clear)))
        .overlay(shape.strokeBorder(chosen ? Color.white.opacity(0.16) : Color.clear, lineWidth: 1))
        .onHover { hover = $0 }
        .animation(reduceMotion ? nil : .easeOut(duration: 0.12), value: hover)
        .accessibilityAddTraits(chosen ? .isSelected : [])
    }
}

/// Words for the extra lines of an item row. Pure, so they are tested.
enum ItemText {
    /// "Removed by running: xcrun ..." for an item removed by its tool's command.
    static func commandNote(_ item: ItemBody) -> String? {
        item.commandLine.map { CommandText.removedBy(tool: item.tool, line: $0) }
    }

    /// For a command item whose listing was incomplete.
    static func partialNote(_ item: ItemBody) -> String? {
        item.partial && item.isCommandItem ? "The size may be incomplete" : nil
    }

    /// For an item that must be confirmed, the size on disk and the nominal
    /// size when they differ, as a sparse disk does.
    static func sizeNote(_ item: ItemBody) -> String? {
        guard item.risk == "never-auto", item.nominalSize > 0, item.nominalSize != item.sizeOnDisk else { return nil }
        return "\(Format.size(item.sizeOnDisk)) on disk, \(Format.size(item.nominalSize)) nominal"
    }

    static let fromTool = "Size reported by the tool"
}

struct ItemRow: View {
    @Environment(\.renderNow) private var renderNow
    @Environment(\.staticRender) private var staticRender
    let model: ModuleModel
    let item: ItemBody
    var body: some View {
        let reason = model.unselectableReason(item)
        let can = model.canSelect(item)
        HStack(spacing: Gap.m) {
            Button { model.toggle(item) } label: {
                TickBox(state: model.isSelected(item) ? .on : .off, enabled: can)
            }
            .buttonStyle(.plain).disabled(!can)
            .accessibilityLabel(item.displayName)
            .accessibilityValue(model.isSelected(item) ? "Selected" : "Not selected")
            VStack(alignment: .leading, spacing: 3) {
                Text(item.displayName).font(Typo.rowTitle)
                    .foregroundStyle(Palette.text).lineLimit(1).truncationMode(.middle)
                Text(item.path).font(Typo.small).foregroundStyle(Palette.tertiary)
                    .lineLimit(1).truncationMode(.middle).help(item.path)
                if let c = ItemText.commandNote(item) {
                    // Written out in full, wrapped if need be: the person reads the exact command.
                    Text(c).font(Typo.path).foregroundStyle(Palette.secondary)
                        .fixedSize(horizontal: false, vertical: true).textSelection(.enabled)
                }
                if let p = ItemText.partialNote(item) {
                    ReasonLine(text: p, symbol: "info.circle", tint: Palette.secondary)
                }
                if let n = ItemText.sizeNote(item) {
                    Text(n).font(Typo.caption).foregroundStyle(Palette.secondary)
                }
                if let reason {
                    ReasonLine(text: reason)
                }
                if let n = model.permanentNote(for: item) { PermanentNote(text: n) }
            }
            Spacer(minLength: Gap.s)
            VStack(alignment: .trailing, spacing: 2) {
                Text(Format.size(item.sizeOnDisk)).font(.system(size: 14, weight: .semibold, design: .rounded))
                    .foregroundStyle(Palette.text).monospacedDigit()
                if item.sizeFromTool {
                    Text(ItemText.fromTool).font(Typo.small).foregroundStyle(Palette.secondary)
                }
                Text(Format.relative(item.lastUsed, now: renderNow ?? Date())).font(Typo.small).foregroundStyle(Palette.secondary)
            }
            if staticRender {
                Image(systemName: "ellipsis").foregroundStyle(Palette.secondary).frame(width: 24, height: 24)
            } else {
                Menu {
                    Button("Add to ignore list") { Task { await model.addToIgnore(item) } }
                } label: {
                    Image(systemName: "ellipsis").foregroundStyle(Palette.secondary).frame(width: 24, height: 24)
                        .contentShape(Rectangle())
                }
                .menuStyle(.borderlessButton).menuIndicator(.hidden).fixedSize()
                .accessibilityLabel("More actions for \(item.displayName)")
            }
        }
        .padding(.horizontal, Gap.m).padding(.vertical, Gap.s + 2)
        .rowCard()
        .contextMenu { Button("Add to ignore list") { Task { await model.addToIgnore(item) } } }
    }
}

/// The calm line on a row that says what a permanent clean does with it.
struct PermanentNote: View {
    let text: String
    var body: some View {
        Text(text).font(Typo.small)
            .foregroundStyle(text == RemovalText.rowForGood ? Palette.warn : Palette.secondary)
    }
}
