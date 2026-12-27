import SwiftUI
import PreenKit

/// The body of the Duplicates list: before its scan the words and the button that starts it, then one closed row
/// per group of equal files. One group is open at a time; inside it every copy, the one that stays marked.
/// Calm look only: the list never warns.
struct FilesDuplicatesBody: View {
    let model: FilesModel
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    var body: some View {
        VStack(alignment: .leading, spacing: Metrics.rowGap) {
            if !model.duplicatesScanned {
                VStack(spacing: Gap.m) {
                    Text(FilesText.duplicatesIntro).font(Typo.body).foregroundStyle(Palette.secondary)
                        .multilineTextAlignment(.center).fixedSize(horizontal: false, vertical: true).frame(maxWidth: 520)
                    Button { Task { await model.scanDuplicates() } } label: { Text(FilesText.findDuplicates) }
                        .buttonStyle(PillButtonStyle(prominent: model.selection.count == 0))
                        .disabled(model.state != .list)
                        .recordFrame("files-dup-find")
                }
                .frame(maxWidth: .infinity).padding(.vertical, Gap.xl)
            } else {
                content
            }
        }
        .padding(.horizontal, Metrics.pageEdge).padding(.vertical, Gap.s)
    }

    @ViewBuilder private var content: some View {
        let groups = model.shownDuplicateGroups
        let noteLines = model.duplicateNoteLines
        if !noteLines.isEmpty {
            VStack(alignment: .leading, spacing: 2) {
                ForEach(noteLines) { l in
                    Text(l.text).font(Typo.caption).foregroundStyle(Palette.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            .recordFrame("files-dup-notes")
        }
        if groups.isEmpty {
            Text(model.duplicateGroups.isEmpty ? FilesText.duplicatesNothing : FilesText.searchNothing)
                .font(Typo.body).foregroundStyle(Palette.secondary)
                .frame(maxWidth: .infinity).padding(.vertical, Gap.xl)
        }
        let firstShared = groups.firstIndex(where: \.shared)
        ForEach(Array(groups.enumerated()), id: \.element.id) { i, g in
            if i == firstShared {
                Text(FilesText.duplicatesSharedHeading).font(Typo.heading).foregroundStyle(Palette.text)
                    .padding(.top, Gap.s).padding(.horizontal, Gap.m)
                    .accessibilityAddTraits(.isHeader)
                    .recordFrame("files-dup-shared")
            }
            FilesDuplicateGroupView(model: model, group: g, open: model.openDuplicateGroup == g.id) {
                withMotion(.snappy, reduce: reduceMotion) {
                    model.openDuplicateGroup = model.openDuplicateGroup == g.id ? nil : g.id
                }
            }
        }
    }
}

/// One group: a disclosure row, and when open its copies and the group action.
struct FilesDuplicateGroupView: View {
    let model: FilesModel
    let group: DuplicateGroup
    let open: Bool
    let toggle: () -> Void
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    private enum Part: Hashable { case head, copy(String), action }
    private var parts: [Part] { [.head] + (open ? group.copies.map { .copy($0.id) } + [.action] : []) }

    var body: some View {
        let kept = model.keptCopy(group)
        let name = group.copies.first(where: { $0.id == kept })?.shownName ?? ""
        // The group is one card: its row, then each copy and the group action, with a hairline between them.
        ListCard(parts, id: \.self) { part in
            switch part {
            case .head:
                Button(action: toggle) {
                    HStack(spacing: Gap.m) {
                        Image(systemName: "chevron.right").font(Typo.icon(.s))
                            .rotationEffect(.degrees(open ? 90 : 0)).motion(.snappy, value: open).frame(width: 12)
                        VStack(alignment: .leading, spacing: 2) {
                            Text(verbatim: name).font(Typo.rowTitle).foregroundStyle(Palette.text)
                                .lineLimit(1).truncationMode(.middle).help(name)
                            Text(FilesText.copiesLine(group)).font(Typo.small).foregroundStyle(Palette.secondary).monospacedDigit()
                        }
                        Spacer(minLength: Gap.s)
                        Text(FilesText.groupFrees(group)).font(Typo.small).foregroundStyle(Palette.secondary).monospacedDigit()
                    }
                    .padding(.horizontal, Gap.m).padding(.vertical, Gap.cozy)
                    .contentShape(Rectangle())
                }
                .buttonStyle(PressableStyle())
                .rowCard()
                .accessibilityValue(open ? "Open" : "Closed")
                .recordFrame("files-dup-group:\(group.id)")
            case .copy(let id):
                if let item = group.copies.first(where: { $0.id == id }) {
                    FilesDuplicateRow(model: model, group: group, item: item, kept: item.id == kept)
                        .padding(.leading, Gap.l)
                        .transition(reduceMotion ? .opacity : .reveal)
                }
            case .action:
                HStack {
                    Spacer(minLength: 0)
                    Button(FilesText.selectOtherCopies) { model.selectOthers(in: group) }
                        .buttonStyle(ChipButtonStyle())
                        .disabled(model.state != .list)
                        .recordFrame("files-dup-select:\(group.id)")
                }
                .padding(.horizontal, Gap.m).padding(.vertical, Gap.cozy)
            }
        }
    }
}

/// One copy inside an open group: its tick (none on the copy that stays), path, date modified and size.
struct FilesDuplicateRow: View {
    @Environment(\.renderNow) private var renderNow
    let model: FilesModel
    let group: DuplicateGroup
    let item: ItemBody
    let kept: Bool

    var body: some View {
        let can = !kept && model.canSelect(item)
        let reason = kept ? nil : model.unselectableReason(item)
        let now = renderNow ?? Date()
        HStack(alignment: .top, spacing: Gap.m) {
            Group {
                if kept {
                    Text(FilesText.staysMark).font(Typo.small).foregroundStyle(Palette.secondary)
                        .lineLimit(1).fixedSize()
                        .frame(minWidth: TickBox.target, minHeight: TickBox.target)
                        .recordFrame("files-dup-stays:\(item.id)")
                } else if can {
                    TickButton(state: model.isSelected(item) ? .on : .off, enabled: true, label: item.shownName,
                               value: model.isSelected(item) ? "Selected" : "Not selected") { model.toggle(item) }
                        .recordFrame("files-tick:\(item.id)")
                } else {
                    Image(systemName: "lock").font(Typo.icon(.m)).foregroundStyle(Palette.secondary)
                        .frame(width: TickBox.target, height: TickBox.target)
                        .accessibilityLabel("\(item.shownName) cannot be selected")
                        .recordFrame("files-notick:\(item.id)")
                }
            }
            VStack(alignment: .leading, spacing: 3) {
                Text(FilesText.homePath(item.path, home: model.home)).font(Typo.rowTitle).foregroundStyle(Palette.text)
                    .lineLimit(1).truncationMode(.middle).help(item.shownPath)
                Text(FilesText.modifiedLine(item, now: now)).font(Typo.small).foregroundStyle(Palette.secondary)
                if let reason { ReasonLine(text: reason, tier: .note) }
                if !kept {
                    Button(FilesText.keepThisOne) { model.keep(item, in: group) }
                        .buttonStyle(ChipButtonStyle())
                        .disabled(model.state != .list)
                        .padding(.top, 2)
                        .accessibilityLabel("\(FilesText.keepThisOne) \(FilesText.homePath(item.path, home: model.home).shownPath)")
                        .recordFrame("files-dup-keep:\(item.id)")
                }
            }
            Spacer(minLength: Gap.s)
            Text(SizeText.format(item.sizeOnDisk)).font(Typo.rowFigure).foregroundStyle(Palette.text).monospacedDigit()
        }
        .padding(.horizontal, Gap.m).padding(.vertical, Gap.cozy)
        .rowCard(interactive: can)
        .rowTap(enabled: can) { model.toggle(item) }
        .fileRowMenu(path: item.path)
        .recordFrame("files-dup-row:\(item.id)")
    }
}
