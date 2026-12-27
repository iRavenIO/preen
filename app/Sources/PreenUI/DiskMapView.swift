import AppKit
import SwiftUI
import PreenKit

/// The map of the shown folder: one element for each tile, a button when a click does something, a line that names the tile under
/// the pointer or with the focus, the legend, and the line for what has no tile. It shows and opens; it removes
/// nothing.
struct DiskMapView: View {
    /// The corner of a field of the map.
    static let corner: CGFloat = 6
    private static let lineHeight: CGFloat = 16
    /// Room for two lines: the line for what has no tile can name four things.
    private static let notShownHeight: CGFloat = 30
    /// The line under the map, the legend and the line for what has no tile, with the space above each.
    private static let below = 2 * (lineHeight + Gap.xs) + notShownHeight + Gap.xs
    /// The map is at least 250 high, so that the legend is in sight in the smallest window; below that the page scrolls.
    static let leastHeight: CGFloat = 250 + below

    let model: FilesModel
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @State private var cache = DiskMapCache()
    @State private var hovered: Int?
    @FocusState private var focused: Int?

    var body: some View {
        let folder = model.shownSizeFolder
        GeometryReader { g in
            let size = CGSize(width: g.size.width, height: max(0, g.size.height - Self.below))
            // Kept by the cache, so a pointer that only moves computes no layout.
            let page = cache.page(model, size: size)
            VStack(alignment: .leading, spacing: Gap.xs) {
                ZStack(alignment: .topLeading) {
                    ForEach(Array(page.items.enumerated()), id: \.element.id) { i, item in
                        tile(item, in: page, size: size)
                            .accessibilitySortPriority(Double(page.items.count - i))
                    }
                }
                .frame(width: size.width, height: size.height, alignment: .topLeading)
                .accessibilityElement(children: .contain)
                .id(folder?.id)
                .transition(.opacity)
                .animation(reduceMotion ? nil : Motion.fade, value: folder?.id)
                .recordFrame("files-map")
                under(page, folder)
                legend(page)
                notShown(page)
            }
        }
        .onChange(of: folder?.id) { _, _ in hovered = nil }
    }

    /// One line of a fixed height, so that nothing moves when the pointer does.
    private func under(_ page: DiskMapPage, _ folder: SizeNode?) -> some View {
        let item = page.items.first { $0.id == (hovered ?? focused) }
        let text = item?.line ?? folder.map { "\($0.name.shownName), \(FilesText.sizeFigure($0))" } ?? ""
        return Text(verbatim: text).font(Typo.small).foregroundStyle(Palette.secondary).monospacedDigit()
            .lineLimit(1).truncationMode(.middle)
            .frame(maxWidth: .infinity, minHeight: Self.lineHeight, maxHeight: Self.lineHeight, alignment: .leading)
            .testMark("files-map-line", text)
            .recordFrame("files-map-line")
    }

    private func legend(_ page: DiskMapPage) -> some View {
        HStack(spacing: Gap.m) {
            ForEach(page.kinds, id: \.self) { k in
                HStack(spacing: Gap.xs) {
                    RoundedRectangle(cornerRadius: Radius.cell).fill(Kind.map(k).ground)
                        .overlay(RoundedRectangle(cornerRadius: Radius.cell).strokeBorder(Kind.map(k).word, lineWidth: 1))
                        .frame(width: 12, height: 12)
                    Text(DiskMapText.kind(k)).font(Typo.small).foregroundStyle(Palette.secondary)
                }
            }
        }
        .frame(height: Self.lineHeight)
        .testMark("files-map-legend", page.kinds.map(\.rawValue).joined(separator: " "))
        .recordFrame("files-map-legend")
    }

    private func notShown(_ page: DiskMapPage) -> some View {
        let line = page.notShown ?? ""
        return Text(verbatim: line).font(Typo.small).foregroundStyle(Palette.secondary).lineLimit(2)
            .fixedSize(horizontal: false, vertical: true)
            .frame(height: Self.notShownHeight, alignment: .topLeading)
            .testMark("files-map-notshown", line)
            .recordFrame("files-map-notshown")
    }

    private func tile(_ item: DiskMapItem, in page: DiskMapPage, size: CGSize) -> some View {
        let text = DiskMapTileText.fits(item)
        let marked = hovered == item.id || focused == item.id
        let ticked = model.sizeTicked.contains(item.id) && item.kind != .rest
        let face = ZStack(alignment: .topLeading) {
            RoundedRectangle(cornerRadius: Self.corner).fill(Kind.map(item.kind).ground)
            if text {
                VStack(alignment: .leading, spacing: 0) {
                    Text(verbatim: item.name).font(Typo.tag)
                    Text(verbatim: item.figure).font(Typo.small).monospacedDigit()
                }
                .foregroundStyle(Palette.text).lineLimit(1).truncationMode(.middle)
                .padding(.horizontal, DiskMapTileText.padX).padding(.vertical, DiskMapTileText.padY)
            }
        }
        .frame(width: item.rect.width, height: item.rect.height, alignment: .topLeading)
        .clipShape(RoundedRectangle(cornerRadius: Self.corner))
        .overlay(RoundedRectangle(cornerRadius: Self.corner).strokeBorder(Palette.focus, lineWidth: marked ? 2 : 0))
        // A tile ticked for the Trash is framed and, where it has the room, carries the mark of a tick.
        .overlay(RoundedRectangle(cornerRadius: Self.corner).strokeBorder(Palette.mark, lineWidth: ticked && !marked ? 3 : 0))
        .overlay(alignment: .bottomTrailing) {
            if ticked && item.rect.width >= TickBox.target && item.rect.height >= TickBox.target {
                TickBox(state: .on).accessibilityHidden(true)
            }
        }
        .contentShape(Rectangle())
        return Group {
            // A file or a package does nothing on a click, so it is no button and shows no pressed state.
            if item.acts {
                Button { activate(item) } label: { face }.buttonStyle(.plain)
            } else {
                face.accessibilityElement(children: .ignore)
            }
        }
        .focusable()
        .focusEffectDisabled()
        .focused($focused, equals: item.id)
        .onKeyPress(.return) {
            activate(item)
            // The keyboard stays in the map: on the first tile of the folder that opened.
            if item.opens {
                let next = cache.page(model, size: size).firstFocus
                Task { focused = next }
            }
            return .handled
        }
        .onKeyPress(keys: [.leftArrow, .rightArrow, .upArrow, .downArrow]) { press in
            let way: DiskMapDirection = press.key == .leftArrow ? .left : press.key == .rightArrow ? .right
                : press.key == .upArrow ? .up : .down
            if let next = DiskMapLayout.neighbor(of: item.id, way, in: page.map) { focused = next }
            return .handled
        }
        .onHover { inside in
            if inside { hovered = item.id } else if hovered == item.id { hovered = nil }
        }
        .modifier(ShowInFinderChoice(path: item.finderPath, tick: tick(item)))
        .accessibilityLabel(item.label)
        .accessibilityHint(item.hint)
        .accessibilityValue(ticked ? "Selected" : "")
        .testMark("files-map-tile:\(item.id)", "\(item.kind.rawValue) \(text ? "text" : "colour")")
        .recordFrame("files-map-tile:\(item.id)")
        .position(x: item.rect.midX, y: item.rect.midY)
    }

    /// The same choice as the tick of the list's row, for a tile that may go.
    private func tick(_ item: DiskMapItem) -> (String, () -> Void)? {
        guard item.kind != .rest, let n = model.shownSizeChildren.first(where: { $0.id == item.id }),
              model.canRemove(n) else { return nil }
        return (model.sizeTicked.contains(n.id) ? SizeRemoveText.untick : SizeRemoveText.tick, { model.toggleSize(n) })
    }

    private func activate(_ item: DiskMapItem) {
        if item.kind == .rest {
            model.listThisFolder()
        } else if item.opens, let n = model.shownSizeChildren.first(where: { $0.id == item.id }) {
            model.openSize(n)
        }
    }
}

/// Whether a tile has room for its name and size. Measured, so that no text ever leaves its tile and a size is never
/// cut. A long name is cut in the middle on a tile wide enough to still say something.
enum DiskMapTileText {
    static let padX: CGFloat = 6
    static let padY: CGFloat = 4
    static let cutWidth: CGFloat = 100

    static func fits(_ item: DiskMapItem) -> Bool {
        let name = (item.name as NSString).size(withAttributes: [.font: NSFont.systemFont(ofSize: 12, weight: .semibold)])
        let figure = (item.figure as NSString).size(withAttributes: [
            .font: NSFont.monospacedDigitSystemFont(ofSize: 12, weight: .regular)])
        let room = item.rect.width - 2 * padX - 2
        return figure.width.rounded(.up) <= room && (name.width.rounded(.up) <= room || item.rect.width >= cutWidth)
            && (name.height + figure.height).rounded(.up) + 2 * padY <= item.rect.height
    }
}
