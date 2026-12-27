import CoreGraphics
import Foundation

/// One square of the disk map.
public struct DiskMapTile: Equatable, Sendable {
    public enum Content: Equatable, Sendable {
        case node(SizeNode)
        /// The children without a tile of their own, as one.
        case rest(items: Int, bytes: Int64)
    }
    /// The id of the node; -1 for the rest.
    public var id: Int
    public var rect: CGRect
    public var content: Content
    /// The part of the bytes on disk of all children, 0 to 1.
    public var share: Double
}

/// The map of one folder, and what it cannot show.
public struct DiskMap: Equatable, Sendable {
    /// Largest first; the rest, when there is one, is last.
    public var tiles: [DiskMapTile] = []
    /// True when the rest is drawn larger than its share, so that it can be read.
    public var restNotToScale = false
    /// Items with nothing on disk and nothing in iCloud.
    public var emptyCount = 0
    /// Items with nothing on disk that could not be read in full.
    public var unmeasuredCount = 0
    /// Items the engine's "smaller" line stands for, when it takes nothing on disk.
    public var smallerEmptyCount = 0
    /// True when some of those could not be read, so that nobody knows whether they take space.
    public var smallerUnread = false
    /// Items with nothing on disk and bytes in iCloud.
    public var cloudOnlyCount = 0
}

/// Where the squares of the disk map go. Squarified rectangles (Bruls, Huizing, van Wijk):
/// the area follows the size on disk, the largest is at the top left, the rest at the bottom right. The same
/// children in any order give the same map.
public enum DiskMapLayout {
    static let maxTiles = 60
    static let minWidth: CGFloat = 44
    static let minHeight: CGFloat = 28
    /// A view larger than this is a mistake, and its area would lose all precision.
    static let maxSide: CGFloat = 1_000_000
    static let restID = -1

    /// The map of `children` in a view of `size`, with `gap` points between tiles.
    public static func map(children: [SizeNode], in size: CGSize, gap: CGFloat = 2) -> DiskMap {
        var out = DiskMap()
        var shown: [SizeNode] = []
        var restItems = 0
        var restBytes: Int64 = 0
        // The same bytes for the areas: `restBytes` stops at the largest Int64.
        var restWeight = 0.0
        // The total is a Double: the sizes of a broken tree must not overflow.
        var total = 0.0
        for n in children {
            // The engine's "smaller" line stands for many items; every other node is one.
            let items = n.kind == "smaller" ? Int(clamping: max(1, n.entries)) : 1
            if n.onDisk <= 0 {
                // Only some of the items of the "smaller" line may be in iCloud, so none is counted as such.
                if n.kind == "smaller" {
                    out.smallerEmptyCount = add(out.smallerEmptyCount, items)
                    out.smallerUnread = out.smallerUnread || n.partial
                }
                else if n.partial { out.unmeasuredCount = add(out.unmeasuredCount, items) }
                else if n.cloud > 0 { out.cloudOnlyCount = add(out.cloudOnlyCount, items) }
                else { out.emptyCount = add(out.emptyCount, items) }
                continue
            }
            total += Double(n.onDisk)
            if n.kind == "smaller" {
                restItems = add(restItems, items)
                restBytes = add(restBytes, n.onDisk)
                restWeight += Double(n.onDisk)
            } else {
                shown.append(n)
            }
        }
        let width = size.width, height = size.height
        guard total > 0, width.isFinite, height.isFinite, width >= minWidth, height >= minHeight,
              width <= maxSide, height <= maxSide else { return out }
        let gap = gap.isFinite ? min(max(gap, 0), minHeight) : 0

        shown.sort {
            if $0.onDisk != $1.onDisk { return $0.onDisk > $1.onDisk }
            if $0.name != $1.name { return $0.name < $1.name }
            return $0.id < $1.id
        }

        func moveToRest(_ n: SizeNode) {
            restItems = add(restItems, 1)
            restBytes = add(restBytes, n.onDisk)
            restWeight += Double(n.onDisk)
        }
        // One place is for the rest, unless every child can have its own.
        let cap = restItems > 0 || shown.count > maxTiles ? maxTiles - 1 : maxTiles
        while shown.count > cap { moveToRest(shown.removeLast()) }

        // The area is one gap wider and higher than the view: each tile gives up one gap at its right and bottom,
        // so the outer edges stay flush.
        let area = CGRect(x: 0, y: 0, width: width + gap, height: height + gap)
        let least = CGSize(width: minWidth + gap, height: minHeight + gap)
        let whole = Double(area.width * area.height)

        // A child whose share is below the least tile can never be read, so it leaves at once.
        while let last = shown.last, Double(last.onDisk) / total * whole < Double(least.width * least.height) {
            moveToRest(shown.removeLast())
        }

        // Each round moves one child to the rest, so this ends.
        while true {
            let (rects, restRect, notToScale) = place(shown.map { Double($0.onDisk) },
                                                      rest: restItems > 0 ? restWeight : nil,
                                                      total: total, in: area, least: least)
            // The smallest child that cannot be read goes first; the others may fit after it left.
            if let i = shown.indices.last(where: { !fits(rects[$0].size, least) }) {
                moveToRest(shown.remove(at: i))
                continue
            }
            func drawn(_ r: CGRect) -> CGRect {
                CGRect(x: r.minX, y: r.minY, width: r.width - gap, height: r.height - gap)
            }
            out.tiles = zip(shown, rects).map { n, r in
                DiskMapTile(id: n.id, rect: drawn(r), content: .node(n), share: Double(n.onDisk) / total)
            }
            if let restRect {
                out.tiles.append(DiskMapTile(id: restID, rect: drawn(restRect),
                                             content: .rest(items: restItems, bytes: restBytes),
                                             share: restWeight / total))
                out.restNotToScale = notToScale
            }
            return out
        }
    }

    /// The tile under a point of the view, or nil in a gap or outside.
    public static func tile(at point: CGPoint, in map: DiskMap) -> DiskMapTile? {
        map.tiles.first { $0.rect.contains(point) }
    }

    private static func add<T: FixedWidthInteger>(_ a: T, _ b: T) -> T {
        let (sum, over) = a.addingReportingOverflow(b)
        return over ? T.max : sum
    }

    /// True when a tile is at least the least size, with room for the error of the arithmetic.
    private static func fits(_ s: CGSize, _ least: CGSize) -> Bool {
        s.width >= least.width - 1e-6 && s.height >= least.height - 1e-6
    }

    /// The rectangles of the children (`sizes`, largest first) and of the rest, gaps still inside them. The rest
    /// is at least `least`: it takes more than its share when it must, and the others share what is left.
    private static func place(_ sizes: [Double], rest: Double?, total: Double, in area: CGRect,
                              least: CGSize) -> ([CGRect], CGRect?, Bool) {
        let whole = Double(area.width * area.height)
        let sum = sizes.reduce(0, +)
        guard let rest else { return (squarify(sizes.map { $0 / sum * whole }, in: area), nil, false) }
        if sizes.isEmpty { return ([], area, false) }

        let share = rest / total * whole
        // A strip along the bottom or the right side, the smaller of the two: this always reads.
        let right = Double(least.width * area.height), bottom = Double(area.width * least.height)
        let strip = max(share, min(right, bottom))

        // The least rest first, then a little more each time, until it has a shape that can be read.
        var restArea = max(share, Double(least.width * least.height))
        while restArea < min(strip, whole) {
            let areas = sizes.map { $0 / sum * (whole - restArea) } + [restArea]
            // Alone in the last row the rest can be a sliver; beside the tiles of the row before, it may not be.
            for join in [false, true] {
                var rects = squarify(areas, in: area, joinLast: join)
                let r = rects.removeLast()
                if fits(r.size, least) { return (rects, r, restArea > share * (1 + 1e-9)) }
            }
            restArea *= 1.1
        }

        // No room beside the rest: every child is empty here and leaves in the next rounds.
        guard strip < whole else { return (sizes.map { _ in .zero }, area, strip > share * (1 + 1e-9)) }
        let others: CGRect, r: CGRect
        if right <= bottom {
            let w = CGFloat(strip) / area.height
            others = CGRect(x: area.minX, y: area.minY, width: area.width - w, height: area.height)
            r = CGRect(x: others.maxX, y: area.minY, width: w, height: area.height)
        } else {
            let h = CGFloat(strip) / area.width
            others = CGRect(x: area.minX, y: area.minY, width: area.width, height: area.height - h)
            r = CGRect(x: area.minX, y: others.maxY, width: area.width, height: h)
        }
        let room = Double(others.width * others.height)
        return (squarify(sizes.map { $0 / sum * room }, in: others), r, strip > share * (1 + 1e-9))
    }

    /// Fills `rect` with one rectangle for each area, in their order. The areas add up to the area of `rect`.
    /// A row lies along the shorter side and grows while its tiles get closer to squares. With `joinLast` the last
    /// area never starts a row of its own.
    private static func squarify(_ areas: [Double], in rect: CGRect, joinLast: Bool = false) -> [CGRect] {
        var out: [CGRect] = []
        out.reserveCapacity(areas.count)
        var free = rect
        var start = 0
        while start < areas.count {
            let side = Double(min(free.width, free.height))
            var end = start + 1
            var sum = areas[start], low = areas[start], high = areas[start]
            var worst = ratio(sum: sum, low: low, high: high, side: side)
            while end < areas.count {
                let a = areas[end]
                let next = ratio(sum: sum + a, low: min(low, a), high: max(high, a), side: side)
                if next > worst && !(joinLast && end == areas.count - 1) { break }
                worst = next; sum += a; low = min(low, a); high = max(high, a); end += 1
            }
            // A wide space gets a column at its left, a high one a row at its top. The last row and the last tile
            // of a row take what is left, so no sliver stays from rounding.
            let column = free.width >= free.height
            let long = column ? free.width : free.height
            let thick = end == areas.count || side <= 0 ? long : min(long, CGFloat(sum / side))
            var at = column ? free.minY : free.minX
            let far = column ? free.maxY : free.maxX
            for i in start..<end {
                let length = i == end - 1 ? far - at : (thick > 0 ? CGFloat(areas[i]) / thick : 0)
                out.append(column ? CGRect(x: free.minX, y: at, width: thick, height: length)
                                  : CGRect(x: at, y: free.minY, width: length, height: thick))
                at += length
            }
            free = column ? CGRect(x: free.minX + thick, y: free.minY, width: free.width - thick, height: free.height)
                          : CGRect(x: free.minX, y: free.minY + thick, width: free.width, height: free.height - thick)
            start = end
        }
        return out
    }

    /// How far from a square the worst tile of a row is: 1 is a square.
    private static func ratio(sum: Double, low: Double, high: Double, side: Double) -> Double {
        guard low > 0, side > 0 else { return .infinity }
        return max(side * side * high / (sum * sum), sum * sum / (side * side * low))
    }
}
