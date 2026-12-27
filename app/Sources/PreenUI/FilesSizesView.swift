import SwiftUI
import PreenKit

/// The body of the Folder sizes list: before its scan the words and the button that starts it, then one folder at a
/// time, largest first, with Back, Forward and a breadcrumb. A row that may go has a tick; one that may not says why.
/// Calm look only: the list never warns.
struct FilesSizesBody: View {
    let model: FilesModel
    /// The height of the page's visible part, which the map fills; 0 when it is not known.
    var viewport: CGFloat = 0

    var body: some View {
        VStack(alignment: .leading, spacing: Gap.s) {
            if !model.sizesScanned {
                VStack(spacing: Gap.m) {
                    Text(FilesText.sizesIntro).font(Typo.body).foregroundStyle(Palette.secondary)
                        .multilineTextAlignment(.center).fixedSize(horizontal: false, vertical: true).frame(maxWidth: 520)
                    Button { Task { await model.scanSizes() } } label: { Text(FilesText.measureFolders) }
                        .buttonStyle(PillButtonStyle())
                        .disabled(model.state != .list)
                        .recordFrame("files-size-measure")
                }
                .frame(maxWidth: .infinity).padding(.vertical, Gap.xl)
            } else if model.sizesFailed || model.shownSizeFolder == nil {
                Text(FilesText.sizesFailed).font(Typo.body).foregroundStyle(Palette.secondary)
                    .frame(maxWidth: .infinity).padding(.vertical, Gap.xl)
                    .recordFrame("files-size-failed")
            } else {
                content
            }
        }
        .padding(.horizontal, Metrics.pageEdge).padding(.vertical, Gap.s)
    }

    @ViewBuilder private var content: some View {
        let children = model.shownSizeChildren
        if !children.isEmpty && model.shownSizesView == .map {
            // The map takes the height the other parts leave.
            FillLayout(height: viewport - 2 * Gap.s, least: DiskMapView.leastHeight) {
                top
                DiskMapView(model: model)
            }
        } else {
            top
            if children.isEmpty {
                Text(FilesText.sizesEmpty).font(Typo.body).foregroundStyle(Palette.secondary)
                    .frame(maxWidth: .infinity).padding(.vertical, Gap.xl)
            } else {
                if model.sizesNothingOnDisk {
                    Text(model.sizesNoMapReason)
                        .font(Typo.caption).foregroundStyle(Palette.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                        .testMark("files-size-nomap", model.sizesNoMapReason)
                        .recordFrame("files-size-nomap")
                }
                let trail = Array(model.sizeCrumbs.dropFirst())
                ListCard(children) { n in
                    FilesSizeRow(model: model, node: n,
                                 finderPath: model.folder.flatMap { DiskMapPath.path(folder: $0, nodes: trail + [n]) })
                }
            }
        }
    }

    /// The path, the switch and the note, shared by the map and the list.
    private var top: some View {
        VStack(alignment: .leading, spacing: Gap.s) {
            if let d = model.sizesDisk { SizesDiskView(line: d) }
            FilesSizesTrail(model: model)
            SizeRemoval(model: model)
            if model.sizesCapped {
                Text(FilesText.sizesCapped).font(Typo.caption).foregroundStyle(Palette.secondary)
                    .fixedSize(horizontal: false, vertical: true)
                    .recordFrame("files-size-capped")
            }
        }
    }
}

/// How full the disk is, above the list and the map.
private struct SizesDiskView: View {
    let line: SizesDiskLine

    var body: some View {
        VStack(alignment: .leading, spacing: Gap.xs) {
            HStack(spacing: Gap.m) {
                Text(line.headline).foregroundStyle(Palette.text).lineLimit(1).layoutPriority(1)
                Spacer(minLength: 0)
                if let folder = line.folder {
                    Text(folder).foregroundStyle(Palette.secondary).lineLimit(1).truncationMode(.middle)
                }
            }
            .font(Typo.caption)
            DiskSpaceBar(bar: line.bar)
        }
        .accessibilityElement(children: .combine)
        .testMark("files-size-disk", [line.headline, line.folder ?? ""].joined(separator: "|"))
        .recordFrame("files-size-disk")
    }
}

/// Two parts one above the other: the second gets what is left of `height`, and never less than `least`.
private struct FillLayout: Layout {
    var height: CGFloat
    var least: CGFloat

    private func heights(_ width: CGFloat, _ views: Subviews) -> (top: CGFloat, rest: CGFloat) {
        let top = views[0].sizeThatFits(ProposedViewSize(width: width, height: nil)).height
        return (top, max(least, height - top - Gap.s))
    }

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        let width = proposal.width ?? Metrics.minWidth
        let h = heights(width, subviews)
        return CGSize(width: width, height: h.top + Gap.s + h.rest)
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        let h = heights(bounds.width, subviews)
        subviews[0].place(at: bounds.origin, proposal: ProposedViewSize(width: bounds.width, height: h.top))
        subviews[1].place(at: CGPoint(x: bounds.minX, y: bounds.minY + h.top + Gap.s),
                          proposal: ProposedViewSize(width: bounds.width, height: h.rest))
    }
}

/// Back, Forward and the breadcrumb from the root to the shown folder. Middle crumbs fold into "…" when there are
/// more than four.
struct FilesSizesTrail: View {
    let model: FilesModel

    var body: some View {
        let crumbs = model.sizeCrumbs
        HStack(spacing: Gap.s) {
            Button { model.sizeGoBack() } label: {
                Image(systemName: "chevron.left").font(Typo.icon(.m))
            }
            .buttonStyle(PressableStyle())
            .disabled(!model.canSizeGoBack)
            .accessibilityLabel("Back")
            .recordFrame("files-size-back")
            Button { model.sizeGoForward() } label: {
                Image(systemName: "chevron.right").font(Typo.icon(.m))
            }
            .buttonStyle(PressableStyle())
            .disabled(!model.canSizeGoForward)
            .accessibilityLabel("Forward")
            .recordFrame("files-size-forward")
            HStack(spacing: Gap.tight) {
                ForEach(Array(Self.shown(crumbs).enumerated()), id: \.offset) { i, c in
                    if i > 0 {
                        Text(verbatim: ">").font(Typo.small).foregroundStyle(Palette.tertiary).accessibilityHidden(true)
                    }
                    if let c {
                        if c.id == crumbs.last?.id {
                            Text(verbatim: c.name.shownName).font(Typo.small.bold()).foregroundStyle(Palette.text)
                                .lineLimit(1).truncationMode(.middle)
                                .recordFrame("files-size-crumb:\(c.id)")
                        } else {
                            Button { model.sizeGo(to: c) } label: {
                                Text(verbatim: c.name.shownName).font(Typo.small).foregroundStyle(Palette.secondary)
                                    .lineLimit(1).truncationMode(.middle)
                            }
                            .buttonStyle(.plain)
                            .recordFrame("files-size-crumb:\(c.id)")
                        }
                    } else {
                        Text(verbatim: "…").font(Typo.small).foregroundStyle(Palette.tertiary)
                    }
                }
            }
            Spacer(minLength: Gap.s)
            SegmentedGroup {
                ForEach(SizesView.allCases, id: \.self) { v in
                    ChipChoice(title: v == .map ? DiskMapText.map : DiskMapText.list, chosen: model.shownSizesView == v) {
                        model.chooseSizesView(v)
                    }
                    .recordFrame("files-size-view:\(v.rawValue)")
                }
            }
            .fixedSize()
        }
        .testMark("files-size-shown", model.shownSizesView.rawValue)
        .recordFrame("files-size-trail")
    }

    /// The crumbs to show: all of them up to four, else the first, a fold (nil) and the last two.
    static func shown(_ crumbs: [SizeNode]) -> [SizeNode?] {
        guard crumbs.count > 4 else { return crumbs }
        return [crumbs[0], nil] + crumbs.suffix(2)
    }
}

/// One node of the shown folder: its name, the line under it, its size at the right and a thin bar of its share.
/// A folder that holds listed items opens with a click anywhere on the row.
struct FilesSizeRow: View {
    let model: FilesModel
    let node: SizeNode
    var finderPath: String? = nil

    var body: some View {
        let open = model.canOpen(node)
        let share = model.sizeShare(node)
        VStack(alignment: .leading, spacing: Gap.xs) {
            HStack(alignment: .top, spacing: Gap.m) {
                if model.canRemove(node) {
                    let on = model.sizeTicked.contains(node.id)
                    TickButton(state: on ? .on : .off, enabled: model.state == .list,
                               label: "\(SizeRemoveText.tick): \(node.name.shownName)",
                               value: on ? "Selected" : "Not selected") { model.toggleSize(node) }
                        .recordFrame("files-size-tick:\(node.id)")
                } else {
                    Color.clear.frame(width: TickBox.target, height: 1)
                }
                VStack(alignment: .leading, spacing: 2) {
                    HStack(spacing: Gap.tight) {
                        Text(verbatim: FilesText.sizeName(node))
                            .font(node.kind == "folder" ? Typo.rowTitle.bold() : Typo.rowTitle)
                            .foregroundStyle(node.kind == "smaller" ? Palette.secondary : Palette.text)
                            .lineLimit(1).truncationMode(.middle).help(FilesText.sizeName(node))
                        if open {
                            Image(systemName: "chevron.right").font(Typo.icon(.s)).foregroundStyle(Palette.tertiary)
                                .accessibilityHidden(true)
                        }
                    }
                    if let entries = FilesText.sizeEntries(node) {
                        Text(entries).font(Typo.small).foregroundStyle(Palette.secondary).monospacedDigit()
                    }
                    if let why = SizeRemoveText.why(node) {
                        Text(why).font(Typo.small).foregroundStyle(Palette.secondary)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                }
                Spacer(minLength: Gap.s)
                VStack(alignment: .trailing, spacing: 2) {
                    Text(FilesText.sizeFigure(node)).font(Typo.rowFigure).foregroundStyle(Palette.text).monospacedDigit()
                    if let cloud = FilesText.sizeCloud(node) {
                        Text(cloud).font(Typo.small).foregroundStyle(Palette.secondary).monospacedDigit()
                    }
                }
            }
            GeometryReader { geo in
                Capsule().fill(Palette.data1)
                    .frame(width: geo.size.width * share)
            }
            .frame(height: 3)
            .accessibilityElement()
            .accessibilityLabel(FilesText.sizeShareLabel(share))
        }
        .padding(.horizontal, Gap.m).padding(.vertical, Gap.cozy)
        .contentShape(Rectangle())
        .rowCard(interactive: open)
        .rowTap(enabled: open) { model.openSize(node) }
        .modifier(OpensForReader(action: open && !model.canRemove(node) ? { model.openSize(node) } : nil))
        // A row that can be removed stays one element, so opening it is an action of its own.
        .accessibilityActions {
            if open && model.canRemove(node) { Button("Open") { model.openSize(node) } }
        }
        .modifier(ShowInFinderChoice(path: finderPath))
        .recordFrame("files-size-row:\(node.id)")
    }
}

/// For the screen reader a row that opens is one control; a row that does not open is only read.
private struct OpensForReader: ViewModifier {
    let action: (() -> Void)?

    func body(content: Content) -> some View {
        let read = content.accessibilityElement(children: .combine)
        if let action {
            read.accessibilityAddTraits(.isButton).accessibilityAction { action() }
        } else {
            read
        }
    }
}

/// "Show in Finder" in the menu of a tile or a row and in the actions of VoiceOver, when there is a path to show,
/// and for a tile the choice of its tick.
struct ShowInFinderChoice: ViewModifier {
    let path: String?
    var tick: (String, () -> Void)? = nil

    func body(content: Content) -> some View {
        if let path {
            content
                .contextMenu {
                    Button(DiskMapText.showInFinder) { FinderReveal.show(path: path) }
                    if let tick { Button(tick.0, action: tick.1) }
                }
                .accessibilityAction(named: Text(DiskMapText.showInFinder)) { FinderReveal.show(path: path) }
        } else {
            content
        }
    }
}

/// What became of the last move: one card with a line for each item that stayed, or the quiet line of a move that
/// did not run.
private struct SizeRemoval: View {
    let model: FilesModel

    var body: some View {
        if let note = model.sizeNotice {
            if let report = model.sizeReport, report.notice == note {
                VStack(alignment: .leading, spacing: Gap.xs) {
                    Text(report.head).font(Typo.bodyMedium).foregroundStyle(Palette.text)
                    ForEach(Array(report.stayed.enumerated()), id: \.offset) { _, item in
                        ReasonLine(text: item.failed ? "\(item.line) \(SizeRemoveText.whatNow)" : item.line,
                                   tier: item.failed ? .failed : .note)
                    }
                    if report.old { ReasonLine(text: SizeRemoveText.old, tier: .note) }
                }
                .padding(Gap.m).frame(maxWidth: .infinity, alignment: .leading).tile()
                .accessibilityElement(children: .contain)
                .recordFrame("files-size-note")
            } else {
                Text(note).font(Typo.caption).foregroundStyle(Palette.secondary)
                    .fixedSize(horizontal: false, vertical: true)
                    .recordFrame("files-size-note")
            }
        }
    }
}
