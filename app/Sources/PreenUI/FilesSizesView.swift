import SwiftUI
import PreenKit

/// The body of the Folder sizes list: before its scan the words and the button that starts it, then one folder at a
/// time, largest first, with Back, Forward and a breadcrumb. The list only shows sizes: no ticks, no removal.
/// Calm look only: the list never warns.
struct FilesSizesBody: View {
    let model: FilesModel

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
        .padding(.horizontal, Gap.l).padding(.vertical, Gap.s)
    }

    @ViewBuilder private var content: some View {
        let children = model.shownSizeChildren
        FilesSizesTrail(model: model)
        if model.sizesCapped {
            Text(FilesText.sizesCapped).font(Typo.caption).foregroundStyle(Palette.secondary)
                .fixedSize(horizontal: false, vertical: true)
                .recordFrame("files-size-capped")
        }
        if children.isEmpty {
            Text(FilesText.sizesEmpty).font(Typo.body).foregroundStyle(Palette.secondary)
                .frame(maxWidth: .infinity).padding(.vertical, Gap.xl)
        } else {
            LazyVStack(spacing: Gap.xs) {
                ForEach(children) { n in
                    FilesSizeRow(model: model, node: n)
                }
            }
        }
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
                Image(systemName: "chevron.left").font(Typo.icon(.m, .bold))
            }
            .buttonStyle(PressableStyle())
            .disabled(!model.canSizeGoBack)
            .accessibilityLabel("Back")
            .recordFrame("files-size-back")
            Button { model.sizeGoForward() } label: {
                Image(systemName: "chevron.right").font(Typo.icon(.m, .bold))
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
                            Text(verbatim: c.name).font(Typo.small.bold()).foregroundStyle(Palette.text)
                                .lineLimit(1).truncationMode(.middle)
                                .recordFrame("files-size-crumb:\(c.id)")
                        } else {
                            Button { model.sizeGo(to: c) } label: {
                                Text(verbatim: c.name).font(Typo.small).foregroundStyle(Palette.secondary)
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
            Spacer(minLength: 0)
        }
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

    var body: some View {
        let open = model.canOpen(node)
        let share = model.sizeShare(node)
        VStack(alignment: .leading, spacing: Gap.xs) {
            HStack(alignment: .top, spacing: Gap.m) {
                VStack(alignment: .leading, spacing: 2) {
                    HStack(spacing: Gap.tight) {
                        Text(verbatim: FilesText.sizeName(node))
                            .font(node.kind == "folder" ? Typo.rowTitle.bold() : Typo.rowTitle)
                            .foregroundStyle(node.kind == "smaller" ? Palette.secondary : Palette.text)
                            .lineLimit(1).truncationMode(.middle)
                        if open {
                            Image(systemName: "chevron.right").font(Typo.icon(.s, .bold)).foregroundStyle(Palette.tertiary)
                                .accessibilityHidden(true)
                        }
                    }
                    if let entries = FilesText.sizeEntries(node) {
                        Text(entries).font(Typo.small).foregroundStyle(Palette.secondary).monospacedDigit()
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
                Capsule().fill(Palette.accent).opacity(0.3)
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
        .recordFrame("files-size-row:\(node.id)")
    }
}
