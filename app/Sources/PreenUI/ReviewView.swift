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
            Divider().overlay(Palette.tileStroke)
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
                Divider().overlay(Palette.tileStroke)
                HStack {
                    Text(model.selectedCount == 0 ? "Nothing selected"
                         : "\(Format.count(model.selectedCount, "item", "items")) selected, \(Format.size(model.selectedSize))")
                        .font(.system(size: 13, design: .rounded)).foregroundStyle(Palette.secondary)
                    Spacer()
                    Button("Back") { model.closeReview() }.buttonStyle(PillButtonStyle())
                        .keyboardShortcut(.cancelAction)
                }
                .padding(.horizontal, Gap.l).padding(.vertical, Gap.m)
            }
        }
    }

    private func groupList(_ rows: [GroupRow]) -> some View {
        Scroller {
            VStack(alignment: .leading, spacing: Gap.xs) {
                Text("Groups").font(.system(size: 12, weight: .semibold)).foregroundStyle(Palette.secondary)
                    .padding(.bottom, Gap.xs)
                ForEach(rows) { r in
                    HStack(spacing: Gap.s) {
                        if r.state == .ok {
                            Button { model.toggleGroup(r.id) } label: { TickBox(state: r.tick) }.buttonStyle(.plain)
                                .accessibilityLabel("Select \(r.title)")
                        } else {
                            TickBox(state: .off, enabled: false)
                        }
                        Button { model.openReview(group: r.id) } label: {
                            VStack(alignment: .leading, spacing: 0) {
                                Text(r.title).font(.system(size: 14, weight: .medium, design: .rounded))
                                    .foregroundStyle(Palette.text).lineLimit(2)
                                Text(r.stateText ?? Format.size(r.size)).font(.system(size: 12))
                                    .foregroundStyle(Palette.secondary)
                            }
                            .frame(maxWidth: .infinity, alignment: .leading)
                            .contentShape(Rectangle())
                        }
                        .buttonStyle(.plain)
                    }
                    .padding(Gap.s)
                    .background(RoundedRectangle(cornerRadius: Radius.small, style: .continuous)
                        .fill(r.id == groupID ? Palette.chip : Color.clear))
                }
            }
            .padding(Gap.m)
        }
        .frame(width: 240)
    }

    private func header(_ current: GroupRow?) -> some View {
        VStack(alignment: .leading, spacing: Gap.s) {
            Text(current?.title ?? groupID).font(.system(size: 24, weight: .semibold, design: .rounded))
                .foregroundStyle(Palette.text)
            HStack(spacing: Gap.s) {
                HStack(spacing: Gap.s) {
                    Image(systemName: "magnifyingglass").font(.system(size: 12)).foregroundStyle(Palette.secondary)
                    if staticRender {
                        Text(query.isEmpty ? "Search by path" : query).font(.system(size: 13))
                            .foregroundStyle(Palette.secondary).frame(maxWidth: .infinity, alignment: .leading)
                    } else {
                        TextField("Search by path", text: $query).textFieldStyle(.plain)
                            .font(.system(size: 13)).foregroundStyle(Palette.text)
                    }
                }
                .padding(.horizontal, Gap.m).padding(.vertical, Gap.s)
                .background(Capsule().fill(Palette.chip))
                HStack(spacing: Gap.xs) {
                    ForEach(ReviewSort.allCases) { s in
                        // The padding and the pill are part of the label, so the
                        // whole pill takes the click.
                        Button {
                            sort = s
                        } label: {
                            Text(s.rawValue)
                                .font(.system(size: 12, weight: .medium, design: .rounded))
                                .foregroundStyle(Palette.text)
                                .padding(.horizontal, Gap.m - 2).padding(.vertical, Gap.xs + 2)
                                .background(Capsule().fill(sort == s ? AnyShapeStyle(Palette.accent) : AnyShapeStyle(Palette.chip)))
                                .contentShape(Capsule())
                        }
                        .buttonStyle(.plain)
                            .accessibilityAddTraits(sort == s ? .isSelected : [])
                    }
                }
            }
        }
        .padding(.horizontal, Gap.l).padding(.top, Gap.l).padding(.bottom, Gap.s)
        .frame(maxWidth: .infinity, alignment: .leading)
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
            VStack(alignment: .leading, spacing: 2) {
                Text(item.displayName).font(.system(size: 14, weight: .medium, design: .rounded))
                    .foregroundStyle(Palette.text).lineLimit(1).truncationMode(.middle)
                Text(item.path).font(.system(size: 11, design: .monospaced)).foregroundStyle(Palette.secondary)
                    .lineLimit(1).truncationMode(.middle)
                if let c = ItemText.commandNote(item) {
                    // Written out in full, wrapped if need be: the person reads the exact command.
                    Text(c).font(.system(size: 11, design: .monospaced)).foregroundStyle(Palette.secondary)
                        .fixedSize(horizontal: false, vertical: true).textSelection(.enabled)
                }
                if let p = ItemText.partialNote(item) {
                    Text(p).font(.system(size: 12)).foregroundStyle(Palette.secondary)
                }
                if let n = ItemText.sizeNote(item) {
                    Text(n).font(.system(size: 12)).foregroundStyle(Palette.secondary)
                }
                if let reason {
                    Text(reason).font(.system(size: 12, weight: .medium)).foregroundStyle(Palette.warn)
                }
            }
            Spacer(minLength: Gap.s)
            VStack(alignment: .trailing, spacing: 2) {
                Text(Format.size(item.sizeOnDisk)).font(.system(size: 14, weight: .semibold, design: .rounded))
                    .foregroundStyle(Palette.text).monospacedDigit()
                if item.sizeFromTool {
                    Text(ItemText.fromTool).font(.system(size: 11)).foregroundStyle(Palette.secondary)
                }
                Text(Format.relative(item.lastUsed, now: renderNow ?? Date())).font(.system(size: 11)).foregroundStyle(Palette.secondary)
            }
            if staticRender {
                Image(systemName: "ellipsis").foregroundStyle(Palette.secondary).frame(width: 24, height: 24)
            } else {
                Menu {
                    Button("Add to ignore list") { Task { await model.addToIgnore(item) } }
                } label: {
                    Image(systemName: "ellipsis").foregroundStyle(Palette.secondary).frame(width: 24, height: 24)
                }
                .menuStyle(.borderlessButton).menuIndicator(.hidden).fixedSize()
                .accessibilityLabel("More actions for \(item.displayName)")
            }
        }
        .padding(.horizontal, Gap.m).padding(.vertical, Gap.s)
        .background(RoundedRectangle(cornerRadius: Radius.small, style: .continuous).fill(Palette.row))
        .contextMenu { Button("Add to ignore list") { Task { await model.addToIgnore(item) } } }
    }
}
