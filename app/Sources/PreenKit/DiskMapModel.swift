import CoreGraphics
import Foundation

// The disk map of the folder sizes: what each tile says, where the arrow keys go, and the
// path that "Show in Finder" may ask for. The squares themselves are DiskMapLayout's. Nothing here reads the disk.

/// How the folder sizes are shown. Remembered on this Mac; the map comes first.
public enum SizesView: String, CaseIterable, Sendable { case map, list }

/// What a tile is, as its colour and its label say it.
public enum DiskMapKind: String, CaseIterable, Sendable { case folder, package, file, rest }

public enum DiskMapDirection: CaseIterable, Sendable { case left, right, up, down }

/// One tile with every word the page needs, made once so that moving the pointer computes nothing.
public struct DiskMapItem: Identifiable, Equatable, Sendable {
    public var id: Int
    public var rect: CGRect
    public var kind: DiskMapKind
    /// Safe to show.
    public var name: String
    public var figure: String
    /// The part of the folder, 0 to 1.
    public var portion: Double
    /// "2 GB more in iCloud only", or nil.
    public var cloud: String?
    /// A folder with something listed in it.
    public var opens: Bool
    public var notToScale: Bool
    /// Nil where "Show in Finder" is left out.
    public var finderPath: String?

    private var share: String { DiskMapText.share(portion) }
    private var size: String { cloud.map { "\(figure), \($0)" } ?? figure }
    private var scale: String { notToScale ? ", \(DiskMapText.notToScale)" : "" }

    /// The line under the map.
    public var line: String { "\(name), \(size), \(share)\(scale)" }

    /// What VoiceOver says.
    public var label: String { "\(name), \(DiskMapText.kind(kind)), \(size), \(share)\(scale)" }

    /// True when a click does something: the tile is a button.
    public var acts: Bool { opens || kind == .rest }

    public var hint: String {
        if kind == .rest { return DiskMapText.restHint }
        return opens ? DiskMapText.openHint : ""
    }
}

public struct DiskMapPage: Equatable, Sendable {
    public var items: [DiskMapItem] = []
    /// The same tiles' places, for the arrow keys.
    public var map = DiskMap()
    /// The kinds that have a tile, for the legend.
    public var kinds: [DiskMapKind] = []
    /// The line for what has no tile.
    public var notShown: String?
    /// Where the keyboard goes in a folder that opened: the first tile that has a place.
    public var firstFocus: Int? { items.first?.id }
}

public enum DiskMapText {
    public static let map = "Map"
    public static let list = "List"
    public static let showInFinder = "Show in Finder"
    public static let notToScale = "Not to scale"
    public static let openHint = "Opens this folder"
    public static let restHint = "Shows the list"
    public static let nothingOnDisk = "Nothing here takes space on this Mac, so there is no map."

    public static func kind(_ k: DiskMapKind) -> String {
        switch k {
        case .folder: "Folder"
        case .package: "Package"
        case .file: "File"
        case .rest: "More items"
        }
    }

    public static let notMeasured = "Preen could not measure everything here, and the rest takes no space, so there is no map."

    /// A share in words. The ends never round to "all" or to nothing.
    public static func share(_ portion: Double) -> String {
        if portion > 0.99 && portion < 1 { return "more than 99 percent of this folder" }
        if portion > 0 && portion < 0.01 { return "less than 1 percent of this folder" }
        return "\(Int((portion * 100).rounded())) percent of this folder"
    }

    public static func rest(_ items: Int) -> String { items == 1 ? "1 more item" : "\(items) more items" }

    /// Names what has no tile; nil when everything has one.
    public static func notShown(empty: Int, cloudOnly: Int, unmeasured: Int = 0, smaller: Int = 0,
                                smallerUnread: Bool = false) -> String? {
        var parts: [String] = []
        // Not "empty": a second name of a file that is already counted has a size of its own, too.
        if empty > 0 { parts.append(empty == 1 ? "1 item that takes no extra space" : "\(empty) items that take no extra space") }
        if cloudOnly > 0 { parts.append(cloudOnly == 1 ? "1 item only in iCloud" : "\(cloudOnly) items only in iCloud") }
        if unmeasured > 0 {
            parts.append(unmeasured == 1 ? "1 item could not be measured" : "\(unmeasured) items could not be measured")
        }
        if smaller > 0 && smallerUnread {
            parts.append(smaller == 1 ? "1 smaller item that could not be measured"
                         : "\(smaller) smaller items, of which some could not be measured")
        } else if smaller > 0 {
            parts.append(smaller == 1 ? "1 smaller item takes no space on this Mac"
                         : "\(smaller) smaller items take no space on this Mac")
        }
        return parts.isEmpty ? nil : "Not on the map: \(parts.joined(separator: ", "))."
    }
}

public enum DiskMapPath {
    /// The place of an item: the scanned folder, then the names of the nodes below the root down to the item.
    /// Nil whenever a name could point somewhere else, or is not what the person reads on the screen.
    public static func path(folder: String, nodes: [SizeNode]) -> String? {
        guard folder.hasPrefix("/"), !nodes.isEmpty else { return nil }
        var out = folder
        for n in nodes {
            let name = n.name
            // Scalars, not characters: a "/" with a combining mark after it is still a "/" to the system.
            guard n.kind != "smaller", !name.isEmpty, name != ".", name != "..",
                  // The engine writes "?" and the decoder U+FFFD for what they cannot pass on, so such a
                  // name may be another item's, or none's.
                  !name.unicodeScalars.contains(where: {
                      $0 == "/" || $0 == "?" || $0 == "\u{FFFD}" || $0.properties.generalCategory == .control
                  }),
                  DisplayText.safe(name).unicodeScalars.elementsEqual(name.unicodeScalars) else { return nil }
            if !out.hasSuffix("/") { out += "/" }
            out += name
        }
        return out
    }
}

extension DiskMapLayout {
    /// The tile the focus goes to from `id`: of those wholly on that side, one beside it before one at a slant,
    /// then the closest. Nil when there is none.
    public static func neighbor(of id: Int, _ direction: DiskMapDirection, in map: DiskMap) -> Int? {
        guard let from = map.tiles.first(where: { $0.id == id })?.rect else { return nil }
        func score(_ to: CGRect) -> (CGFloat, CGFloat, CGFloat)? {
            let ahead: CGFloat
            switch direction {
            case .left: ahead = from.minX - to.maxX
            case .right: ahead = to.minX - from.maxX
            case .up: ahead = from.minY - to.maxY
            case .down: ahead = to.minY - from.maxY
            }
            guard ahead > -0.5 else { return nil }
            let across = direction == .left || direction == .right
            let apart = across ? max(to.minY - from.maxY, from.minY - to.maxY) : max(to.minX - from.maxX, from.minX - to.maxX)
            let off = across ? abs(to.midY - from.midY) : abs(to.midX - from.midX)
            // Sharing no part of the side counts as a slant.
            return (apart >= 0 ? 1 : 0, ahead, off)
        }
        return map.tiles.filter { $0.id != id }
            .compactMap { t in score(t.rect).map { (t.id, $0) } }
            .min { $0.1 < $1.1 }?.0
    }
}

/// Keeps the last map. It is computed again only for another folder, another scan or another size.
@MainActor
public final class DiskMapCache {
    private var folderKey: [Int] = []
    private var sizeKey = CGSize.zero
    private var children: [SizeNode] = []
    private var parents: Set<Int> = []
    private var crumbs: [SizeNode] = []
    private var page = DiskMapPage()
    /// How often the layout ran, for the tests.
    public private(set) var runs = 0

    public init() {}

    public func page(_ model: FilesModel, size: CGSize) -> DiskMapPage {
        let key = [model.sizesVersion, model.sizeTrail.last ?? 0]
        if key != folderKey {
            folderKey = key
            sizeKey = .zero
            children = model.shownSizeChildren
            parents = Set(model.sizeNodes.map(\.parent))
            crumbs = model.sizeCrumbs
            page = DiskMapPage()
        }
        guard size != sizeKey else { return page }
        sizeKey = size
        runs += 1
        var map = DiskMapLayout.map(children: children, in: size, gap: 4)
        let folder = crumbs.last
        // A partial folder with no partial child holds something unread that is in no node.
        let unlisted = (folder?.partial ?? false) && !children.contains { $0.partial }
        let tiled = Set(map.tiles.map(\.id))
        let inRest = children.filter { $0.onDisk > 0 && !tiled.contains($0.id) }

        func item(_ n: SizeNode, _ t: DiskMapTile, notToScale: Bool) -> DiskMapItem {
            DiskMapItem(id: n.id, rect: t.rect, kind: DiskMapKind(rawValue: n.kind) ?? .file, name: FilesText.sizeName(n),
                        figure: FilesText.sizeFigure(n), portion: t.share, cloud: FilesText.sizeCloud(n),
                        opens: n.kind == "folder" && parents.contains(n.id), notToScale: notToScale,
                        finderPath: model.folder.flatMap {
                            DiskMapPath.path(folder: $0, nodes: Array(crumbs.dropFirst()) + [n])
                        })
        }

        var items: [DiskMapItem] = []
        for (i, t) in map.tiles.enumerated() {
            switch t.content {
            case .node(let n):
                items.append(item(n, t, notToScale: false))
            case .rest(let count, let bytes):
                // One item with a name is shown as itself.
                if inRest.count == 1, let only = inRest.first, only.kind != "smaller" {
                    map.tiles[i].id = only.id
                    items.append(item(only, t, notToScale: map.restNotToScale))
                    continue
                }
                let atLeast = unlisted || inRest.contains { $0.partial }
                let cloud = inRest.reduce(Int64(0)) {
                    let (sum, over) = $0.addingReportingOverflow($1.cloud)
                    return over ? .max : sum
                }
                items.append(DiskMapItem(
                    id: t.id, rect: t.rect, kind: .rest, name: DiskMapText.rest(count),
                    figure: atLeast ? "at least \(SizeText.format(bytes))" : SizeText.format(bytes), portion: t.share,
                    cloud: cloud > 0 ? "\(SizeText.format(cloud)) more in iCloud only" : nil,
                    opens: false, notToScale: map.restNotToScale, finderPath: nil))
            }
        }
        let present = Set(items.map(\.kind))
        page = DiskMapPage(items: items, map: map, kinds: DiskMapKind.allCases.filter(present.contains),
                           notShown: DiskMapText.notShown(empty: map.emptyCount, cloudOnly: map.cloudOnlyCount,
                                                          unmeasured: map.unmeasuredCount, smaller: map.smallerEmptyCount,
                                                          smallerUnread: map.smallerUnread))
        return page
    }
}

extension FilesModel {
    /// True when the shown folder holds items and none takes space here: there is nothing to draw.
    public var sizesNothingOnDisk: Bool {
        let c = shownSizeChildren
        return !c.isEmpty && c.allSatisfy { $0.onDisk <= 0 }
    }

    /// What is on the screen: the remembered choice, but the list where there is no map, and for the folder whose
    /// "more items" were asked for. The choice stays.
    public var shownSizesView: SizesView {
        sizesNothingOnDisk || (sizesListOf != nil && sizesListOf == shownSizeFolder?.id) ? .list : preferences.sizesView
    }

    /// The person chose a view with the switch.
    public func chooseSizesView(_ view: SizesView) {
        sizesListOf = nil
        preferences.sizesView = view
    }

    /// Shows the list of this folder only.
    public func listThisFolder() { sizesListOf = shownSizeFolder?.id }

    /// Why there is no map: nothing takes space here, or that could not be found out.
    public var sizesNoMapReason: String {
        let unread = (shownSizeFolder?.partial ?? false) || shownSizeChildren.contains { $0.partial }
        return unread ? DiskMapText.notMeasured : DiskMapText.nothingOnDisk
    }
}
