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
    @Environment(\.windowWidth) private var windowWidth

    @Environment(\.pageTop) private var pageTop

    private var query: String { model.reviewQuery }
    /// True when the page's first line, the way back to the Overview, stands above this view.
    private var underLine: Bool { pageTop != Metrics.pageTop }

    var body: some View {
        let rows = model.groupRows
        let current = rows.first { $0.id == groupID }
        let shown = model.arrangedItems(inGroup: groupID)
        GeometryReader { g in
            // The page reaches the right edge of the window, so its right edge is the window's width.
            let narrow = (windowWidth ?? g.frame(in: .global).maxX) < Metrics.railBelow
            HStack(spacing: 0) {
                if !narrow {
                    groupList(rows)
                    Rectangle().fill(Palette.hairline).frame(width: 1).padding(.top, underLine ? 0 : -Metrics.titleBar).allowsHitTesting(false)
                }
                VStack(spacing: 0) {
                    header(current)
                    if narrow { groupChoice(rows) }
                    if model.isPrivacy {
                        PrivacyAccessLine(model: model, rules: model.accessRules(group: groupID))
                            .padding(.horizontal, Metrics.pageEdge)
                    }
                    if shown.isEmpty {
                        Text(query.isEmpty ? current?.stateText ?? "Nothing in this group." : "No item matches the search.")
                            .foregroundStyle(Palette.secondary).frame(maxWidth: .infinity, maxHeight: .infinity)
                    } else {
                        Scroller {
                            VStack(spacing: 0) {
                                ListCard(shown, id: \.id) {
                                    ItemRow(model: model, item: $0)
                                        .transition(reduceMotion ? .opacity : .opacity.combined(with: .scale(scale: Motion.screenScale)))
                                }
                            }
                            .padding(.horizontal, Metrics.pageEdge).padding(.vertical, Gap.s)
                            // Searching and sorting move the rows to their new places; a row that no longer matches fades.
                            .animation(reduceMotion ? Motion.fade : Motion.snappy,
                                       value: RowOrder(count: shown.count, first: shown.first?.id, last: shown.last?.id))
                        }
                    }
                    footer
                }
            }
        }
    }

    /// In a narrow window the groups are a choice above the items.
    private func groupChoice(_ rows: [GroupRow]) -> some View {
        FlowLayout(spacing: Gap.xs, lineSpacing: Gap.xs) {
            ForEach(rows) { r in GroupListRow(model: model, row: r, chosen: r.id == groupID).fixedSize() }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(.horizontal, Metrics.pageEdge).padding(.bottom, Gap.s)
        .accessibilityElement(children: .contain)
        .accessibilityLabel("Groups")
        .testMark("review-groups", "choice")
    }

    /// The footer: what is selected, Back as the quiet button, and the same
    /// main button as the Results bar, so the person can clean from here. It
    /// calls the same model action, with the same question after it.
    private var footer: some View {
        let label = MainAction.label(model)
        return BottomBar {
            BarLines(model.selectedCount == 0 ? "Nothing selected"
                     : "\(Format.count(model.selectedCount, "item", "items")) selected, \(Format.size(model.selectedSize))")
        } actions: {
            Button { model.closeReview() } label: {
                HStack(spacing: Gap.tight) {
                    Image(systemName: "chevron.left").font(Typo.icon(.m)).accessibilityHidden(true)
                    Text("Back")
                }
            }
            .buttonStyle(PillButtonStyle(prominent: false))
            // While the search field has the keyboard, Escape is the field's: it clears the text.
            .keyboardShortcut(searchFocused ? nil : KeyboardShortcut.cancelAction)
            .recordFrame("review-back")
            if model.hasCleanAction {
                VStack(alignment: .trailing, spacing: Gap.xxs) {
                    Button { Task { await model.clean() } } label: { Text(label) }
                        .buttonStyle(PermanentAwareStyle(warning: model.choosesPermanent && !model.dryRun))
                        .disabled(model.selectedCount == 0)
                        .accessibilityLabel(label)
                        .recordFrame("review-clean")
                    if model.choosesPermanent && !model.dryRun { PermanentCaption() }
                }
            }
        }
    }

    private func groupList(_ rows: [GroupRow]) -> some View {
        Scroller {
            VStack(alignment: .leading, spacing: Gap.xs) {
                SectionTitle(title: "Groups").padding(.bottom, Gap.xs).padding(.horizontal, Gap.s)
                ForEach(rows) { r in GroupListRow(model: model, row: r, chosen: r.id == groupID) }
            }
            .padding(.horizontal, Gap.m).pageTop().padding(.bottom, Gap.m)
        }
        .frame(width: Metrics.groupList)
        // The column begins at the top edge of the window, as the sidebar does.
        // Under a line of the page it has no ground of its own, or it would hang below that line as a loose piece.
        .background { if !underLine { Palette.well.padding(.top, -Metrics.titleBar).allowsHitTesting(false) } }
    }

    private func header(_ current: GroupRow?) -> some View {
        VStack(alignment: .leading, spacing: Gap.cozy) {
            HStack(alignment: .firstTextBaseline, spacing: Gap.sm) {
                Text(current?.title ?? groupID).font(Typo.title).foregroundStyle(Palette.text).lineLimit(1).truncationMode(.middle)
                    .help(current?.title ?? groupID).accessibilityAddTraits(.isHeader)
                if let c = current {
                    if c.state == .ok { SizeFigure(bytes: c.size, style: .row).padding(.leading, Gap.xs) }
                }
                Spacer(minLength: 0)
            }
            ListTools {
            } sort: {
                SortChoice(choices: ReviewSort.allCases, chosen: $model.reviewSort)
            } search: {
                SearchField(prompt: "Search by path", text: $model.reviewQuery, focus: $searchFocused,
                            onEscape: { model.closeReview() })
                    .recordFrame("review-search")
            }
        }
        .padding(.horizontal, Metrics.pageEdge).pageTop().padding(.bottom, Gap.m)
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
                    CategoryTile(CategorySymbol.group(row.id), size: TileSide.list, dimmed: row.state != .ok,
                                 tone: chosen ? Palette.secondary : Palette.tertiary, centred: true)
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
            .accessibilityAddTraits(chosen ? .isSelected : [])
        }
        .padding(Gap.s)
        .background(shape.fill(chosen ? Palette.chosen : (hover ? Palette.row : Color.clear)))
        .rowTap { model.openReview(group: row.id) }
        .onHover { hover = $0 }
        .motion(.hover, value: hover)
        .recordFrame("group-row:\(row.id)")
    }
}

/// Words for the extra lines of an item row. Pure, so they are tested.
enum ItemText {
    /// The size of a row. An old library that could not be read in full holds at least what was counted.
    static func size(_ item: ItemBody) -> String {
        let size = Format.size(item.sizeOnDisk)
        return item.isOldLibrary && item.partial ? "at least \(size)" : size
    }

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
        let trace = item.isPrivacy
        HStack(spacing: Gap.m) {
            TickButton(state: model.isSelected(item) ? .on : .off, enabled: can, label: trace ? item.privacyName.shownName : item.shownName,
                       value: model.isSelected(item) ? "Selected" : "Not selected") { model.toggle(item) }
                .recordFrame("tick:\(item.id)")
            VStack(alignment: .leading, spacing: 3) {
                Text(trace ? item.title.shownName : item.shownName).font(Typo.rowTitle)
                    .foregroundStyle(Palette.text).lineLimit(1).truncationMode(.middle)
                HStack(spacing: Gap.s) {
                    // A trace is named by its profile and its count of files; where it lies says nothing to the person.
                    Text(trace ? PrivacyText.rowDetail(item) : item.shownPath).font(Typo.small).foregroundStyle(Palette.tertiary)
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
                if trace, !item.note.isEmpty {
                    Text(DisplayText.safe(item.note)).font(Typo.small).foregroundStyle(Palette.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                        .testMark("privacy-note:\(item.id)", item.note)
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
                    // An old library is no fault and costs nothing: a quiet line.
                    ReasonLine(text: reason, tier: trace || item.isOldLibrary || (item.blocked.isEmpty || OwnerQuitText.isQuittable(item)) && !item.partial ? .note : .caution)
                }
                if item.isOldLibrary {
                    Button(AppRootText.showInFinder) { FinderReveal.show(path: item.path) }
                        .buttonStyle(.link).font(Typo.small)
                        .accessibilityLabel("\(AppRootText.showInFinder) \(item.shownName)")
                        .recordFrame("finder:\(item.id)")
                }
                if let n = model.permanentNote(for: item) { PermanentNote(text: n) }
            }
            Spacer(minLength: Gap.s)
            VStack(alignment: .trailing, spacing: 2) {
                Text(ItemText.size(item)).font(trace ? Typo.caption : Typo.rowFigure)
                    .foregroundStyle(trace ? Palette.secondary : Palette.text).monospacedDigit()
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

/// The quiet line for a browser macOS did not let Preen read, with the way to the setting.
struct PrivacyAccessLine: View {
    let model: ModuleModel
    /// The rules of the group on screen; nil for every group.
    var rules: Set<String>? = nil

    var body: some View {
        let notes = model.accessNotes.filter { rules?.contains($0.rule) ?? true }
        if !notes.isEmpty {
            VStack(alignment: .leading, spacing: Gap.xs) {
                ForEach(Array(notes.enumerated()), id: \.offset) { _, n in
                    ReasonLine(text: NoteText.line(n, size: Format.size).shownPath, tier: .note)
                }
                Button(PrivacyText.allowAccess) { FirstLaunchView.openSettings() }
                    .buttonStyle(ChipButtonStyle())
                    .recordFrame("privacy-allow-access")
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            .padding(.vertical, Gap.xs)
        }
    }
}
