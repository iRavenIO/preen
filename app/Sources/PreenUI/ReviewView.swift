import SwiftUI
import PreenKit

/// What the list's animation watches: cheap to compare, and it changes when
/// the search or the sort moves the rows.
private struct RowOrder: Equatable {
    var count: Int
    var first: String?
    var last: String?
}

struct ReviewView: View {
    /// The search text and the sort are the model's, so they outlive this view.
    @Bindable var model: ModuleModel
    let groupID: String
    @State private var searchFocused = false
    @Environment(\.staticRender) private var staticRender
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    private var query: String { model.reviewQuery }

    var body: some View {
        let rows = model.groupRows
        let current = rows.first { $0.id == groupID }
        let shown = model.arrangedItems(inGroup: groupID)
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
                            ForEach(shown, id: \.id) {
                                ItemRow(model: model, item: $0)
                                    .transition(reduceMotion ? .opacity : .opacity.combined(with: .scale(scale: Motion.screenScale)))
                            }
                        }
                        .padding(.horizontal, Gap.l).padding(.vertical, Gap.s)
                        // Searching and sorting move the rows to their new places; a row that no longer matches fades.
                        .animation(reduceMotion ? Motion.fade : Motion.snappy,
                                   value: RowOrder(count: shown.count, first: shown.first?.id, last: shown.last?.id))
                    }
                }
                Divider().overlay(Palette.hairline)
                footer
            }
        }
    }

    /// The footer: what is selected, Back as the quiet button, and the same
    /// main button as the Results bar, so the person can clean from here. It
    /// calls the same model action, with the same question after it.
    private var footer: some View {
        let label = MainAction.label(model)
        return HStack(spacing: Gap.m) {
            Text(model.selectedCount == 0 ? "Nothing selected"
                 : "\(Format.count(model.selectedCount, "item", "items")) selected, \(Format.size(model.selectedSize))")
                .font(Typo.body).foregroundStyle(Palette.secondary).monospacedDigit()
            Spacer()
            Button { model.closeReview() } label: {
                HStack(spacing: Gap.tight) {
                    Image(systemName: "chevron.left").font(Typo.icon(.m, .bold)).accessibilityHidden(true)
                    Text("Back")
                }
            }
            .buttonStyle(PillButtonStyle(prominent: false))
            // While the search field has the keyboard, Escape is the field's: it clears the text.
            .keyboardShortcut(searchFocused ? nil : KeyboardShortcut.cancelAction)
            .recordFrame("review-back")
            if model.hasCleanAction {
                VStack(alignment: .trailing, spacing: Gap.xs) {
                    Button { Task { await model.clean() } } label: { Text(label) }
                        .buttonStyle(PermanentAwareStyle(warning: model.choosesPermanent && !model.dryRun))
                        .disabled(model.selectedCount == 0)
                        .accessibilityLabel(label)
                        .recordFrame("review-clean")
                    if model.choosesPermanent && !model.dryRun { PermanentCaption() }
                }
            }
        }
        .padding(.horizontal, Gap.l).padding(.vertical, Gap.m)
        .background(Color.black.opacity(0.12))
    }

    private func groupList(_ rows: [GroupRow]) -> some View {
        Scroller {
            VStack(alignment: .leading, spacing: Gap.xs) {
                SectionTitle(title: "Groups").padding(.bottom, Gap.xs).padding(.horizontal, Gap.s)
                ForEach(rows) { r in GroupListRow(model: model, row: r, chosen: r.id == groupID) }
            }
            .padding(Gap.m)
        }
        .frame(width: Metrics.groupList)
        .background(Color.black.opacity(0.1))
    }

    private func header(_ current: GroupRow?) -> some View {
        VStack(alignment: .leading, spacing: Gap.cozy) {
            HStack(alignment: .center, spacing: Gap.sm) {
                CategoryTile(CategorySymbol.group(groupID), size: TileSide.header)
                Text(current?.title ?? groupID).font(Typo.title).foregroundStyle(Palette.text).lineLimit(1)
                if let c = current {
                    SizeFigure(bytes: c.size, style: .row).padding(.leading, Gap.xs)
                }
                Spacer(minLength: 0)
            }
            HStack(spacing: Gap.m) {
                SearchField(prompt: "Search by path", text: $model.reviewQuery, focus: $searchFocused,
                            onEscape: { model.closeReview() })
                    .recordFrame("review-search")
                SegmentedGroup {
                    ForEach(ReviewSort.allCases) { s in
                        ChipChoice(title: s.rawValue, chosen: model.reviewSort == s) { model.reviewSort = s }
                            .recordFrame("review-sort:\(s.rawValue)")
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
    @State private var hover = false

    var body: some View {
        let shape = RoundedRectangle(cornerRadius: Radius.small, style: .continuous)
        HStack(spacing: Gap.s) {
            if row.state == .ok {
                TickButton(state: row.tick, label: "Select \(row.title)",
                           value: row.tick == .on ? "All selected" : row.tick == .mixed ? "Some selected" : "None selected") {
                    model.toggleGroup(row.id)
                }
            } else {
                TickBox(state: .off, enabled: false)
            }
            Button { model.openReview(group: row.id) } label: {
                HStack(spacing: Gap.s) {
                    CategoryTile(CategorySymbol.group(row.id), size: TileSide.list, dimmed: row.state != .ok)
                    VStack(alignment: .leading, spacing: 1) {
                        Text(row.title).font(chosen ? Typo.rowTitle : Typo.bodyMedium)
                            .foregroundStyle(Palette.text).lineLimit(2)
                        Text(row.stateText ?? Format.size(row.size)).font(Typo.caption)
                            .foregroundStyle(Palette.secondary).monospacedDigit()
                    }
                    .frame(maxWidth: .infinity, alignment: .leading)
                }
                .contentShape(Rectangle())
            }
            .buttonStyle(PressableStyle())
        }
        .padding(Gap.s)
        .background(shape.fill(chosen ? Palette.selection : (hover ? Palette.row : Color.clear)))
        .overlay(shape.strokeBorder(chosen ? Palette.selectionStroke : Color.clear, lineWidth: 1))
        .rowTap { model.openReview(group: row.id) }
        .onHover { hover = $0 }
        .motion(.hover, value: hover)
        .recordFrame("group-row:\(row.id)")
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
            TickButton(state: model.isSelected(item) ? .on : .off, enabled: can, label: item.shownName,
                       value: model.isSelected(item) ? "Selected" : "Not selected") { model.toggle(item) }
                .recordFrame("tick:\(item.id)")
            VStack(alignment: .leading, spacing: 3) {
                Text(item.shownName).font(Typo.rowTitle)
                    .foregroundStyle(Palette.text).lineLimit(1).truncationMode(.middle)
                HStack(spacing: Gap.s) {
                    Text(item.shownPath).font(Typo.small).foregroundStyle(Palette.tertiary)
                        .lineLimit(1).truncationMode(.middle).help(item.shownPath)
                    if item.isSystem {
                        Text(SystemText.label).font(Typo.tag).foregroundStyle(Palette.secondary)
                            .padding(.horizontal, Gap.xs).padding(.vertical, 1)
                            .background(Capsule().fill(Palette.chip))
                            .help("Found and moved by Preen's administrator helper")
                            .fixedSize()
                    }
                    if let word = RiskText.label(item.risk) {
                        Text(word).font(Typo.tag).foregroundStyle(Palette.secondary)
                            .padding(.horizontal, Gap.xs).padding(.vertical, 1)
                            .background(Capsule().fill(Palette.chip))
                            .help(RiskText.help(item.risk) ?? "")
                            .fixedSize()
                    }
                }
                if let c = ItemText.commandNote(item) {
                    // Written out in full, wrapped if need be: the person reads the exact command.
                    Text(c).font(Typo.path).foregroundStyle(Palette.secondary)
                        .fixedSize(horizontal: false, vertical: true).textSelection(.enabled)
                }
                if let p = ItemText.partialNote(item) {
                    ReasonLine(text: p, tier: .note)
                }
                if let n = ItemText.sizeNote(item) {
                    Text(n).font(Typo.caption).foregroundStyle(Palette.secondary)
                }
                if let reason {
                    ReasonLine(text: reason, tier: item.blocked.isEmpty && !item.partial ? .note : .caution)
                }
                if let n = model.permanentNote(for: item) { PermanentNote(text: n) }
            }
            Spacer(minLength: Gap.s)
            VStack(alignment: .trailing, spacing: 2) {
                Text(Format.size(item.sizeOnDisk)).font(Typo.rowFigure)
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
                    RowMenuItems(path: item.path) { Task { await model.addToIgnore(item) } }
                } label: {
                    Image(systemName: "ellipsis").foregroundStyle(Palette.secondary).frame(width: 24, height: 24)
                        .contentShape(Rectangle())
                }
                .menuStyle(.borderlessButton).menuIndicator(.hidden).fixedSize()
                .accessibilityLabel("More actions for \(item.shownName)")
                .help("More actions")
                .recordFrame("more:\(item.id)")
            }
        }
        .padding(.horizontal, Gap.m).padding(.vertical, Gap.cozy)
        .rowCard()
        // A click anywhere on the row, its edges too, ticks it, as the light under the pointer promises.
        .rowTap(enabled: can) { model.toggle(item) }
        .rowMenu(path: item.path) { Task { await model.addToIgnore(item) } }
        .recordFrame("row:\(item.id)")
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
