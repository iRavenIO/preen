import CoreGraphics
import Foundation
import Testing
@testable import PreenKit

private func node(_ id: Int, _ bytes: Int64, name: String? = nil, kind: String = "folder", cloud: Int64 = 0,
                  entries: Int64 = 1) -> SizeNode {
    SizeNode(id: id, parent: 1, name: name ?? "n\(id)", kind: kind, onDisk: bytes, logical: bytes, cloud: cloud,
             entries: entries)
}

private func nodes(_ sizes: [Int64]) -> [SizeNode] { sizes.enumerated().map { node($0.offset + 2, $0.element) } }

/// The same numbers on every run.
private struct Seeded: RandomNumberGenerator {
    var state: UInt64
    mutating func next() -> UInt64 {
        state &+= 0x9E37_79B9_7F4A_7C15
        var z = state
        z = (z ^ (z >> 30)) &* 0xBF58_476D_1CE4_E5B9
        z = (z ^ (z >> 27)) &* 0x94D0_49BB_1331_11EB
        return z ^ (z >> 31)
    }
}

private let view = CGSize(width: 800, height: 500)

private func rest(_ m: DiskMap) -> (items: Int, bytes: Int64)? {
    guard case .rest(let items, let bytes) = m.tiles.last?.content else { return nil }
    return (items, bytes)
}

/// The area of a tile with its gap.
private func full(_ t: DiskMapTile, _ gap: CGFloat = 2) -> Double {
    Double((t.rect.width + gap) * (t.rect.height + gap))
}

/// What holds for every map that has tiles.
private func check(_ m: DiskMap, _ size: CGSize, gap: CGFloat = 2, _ what: String = "") {
    #expect(m.tiles.count <= 60, "\(what)")
    for (i, t) in m.tiles.enumerated() {
        #expect(t.rect.width >= 44 - 0.001 && t.rect.height >= 28 - 0.001, "\(what) small \(t.rect)")
        #expect(t.rect.minX >= -0.001 && t.rect.minY >= -0.001 && t.rect.maxX <= size.width + 0.001
                && t.rect.maxY <= size.height + 0.001, "\(what) outside \(t.rect)")
        for u in m.tiles.dropFirst(i + 1) {
            let o = t.rect.insetBy(dx: -gap / 2 + 0.001, dy: -gap / 2 + 0.001)
                .intersection(u.rect.insetBy(dx: -gap / 2, dy: -gap / 2))
            #expect(o.isNull || o.width < 0.001 || o.height < 0.001, "\(what) overlap \(t.rect) \(u.rect)")
        }
    }
    let used = m.tiles.reduce(0) { $0 + full($1, gap) }
    let whole = Double((size.width + gap) * (size.height + gap))
    #expect(abs(used - whole) < whole * 0.001, "\(what) used \(used) of \(whole)")
    // The tiles of the children are in proportion to each other, and to all when the rest is to scale.
    let scaled = m.tiles.filter { if case .node = $0.content { true } else { !m.restNotToScale } }
    if let first = scaled.first {
        let unit = full(first, gap) / first.share
        for t in scaled { #expect(abs(full(t, gap) / t.share / unit - 1) < 0.01, "\(what) share of \(t.id)") }
    }
    if let i = m.tiles.firstIndex(where: { $0.id == -1 }) {
        #expect(i == m.tiles.count - 1, "\(what) the rest is last")
        #expect(abs(m.tiles[i].rect.maxX - size.width) < 0.001 && abs(m.tiles[i].rect.maxY - size.height) < 0.001,
                "\(what) the rest is at the bottom right")
    }
}

/// Every child is in a tile, in the rest or in a count.
private func checkCounts(_ m: DiskMap, _ children: [SizeNode], _ what: String = "") {
    let all = children.reduce(0) { $0 + ($1.kind == "smaller" ? Int(max(1, $1.entries)) : 1) }
    let own = m.tiles.filter { $0.id != -1 }.count
    #expect(own + (rest(m)?.items ?? 0) + m.emptyCount + m.cloudOnlyCount + m.unmeasuredCount + m.smallerEmptyCount == all, "\(what) counts")
}

@Suite struct DiskMapLayoutTests {
    @Test func areasFollowTheSizesAndTheLargestIsTopLeft() {
        let c = nodes([600, 600, 400, 300, 200, 200, 100])
        let m = DiskMapLayout.map(children: c, in: view)
        check(m, view)
        checkCounts(m, c)
        #expect(m.tiles.count == 7 && !m.restNotToScale)
        #expect(m.tiles[0].rect.origin == .zero)
        #expect(m.tiles.map(\.share) == m.tiles.map(\.share).sorted(by: >))
        #expect(abs(m.tiles.reduce(0) { $0 + $1.share } - 1) < 1e-9)
    }

    @Test func theOrderOfTheInputDoesNotDecideTheMap() {
        var c = nodes([500, 300, 300, 300, 100, 100, 50])
        c.append(node(20, 300, name: "n3"))
        let m = DiskMapLayout.map(children: c, in: view)
        var rng = Seeded(state: 7)
        for _ in 0..<20 {
            #expect(DiskMapLayout.map(children: c.shuffled(using: &rng), in: view) == m)
        }
        // Equal sizes go by name, then by id.
        #expect(m.tiles.map(\.id) == [2, 3, 20, 4, 5, 6, 7, 8])
    }

    @Test func oneChildAndTwoEqualChildren() {
        let one = DiskMapLayout.map(children: nodes([10]), in: view)
        #expect(one.tiles.map(\.rect) == [CGRect(origin: .zero, size: view)] && one.tiles[0].share == 1)
        let two = DiskMapLayout.map(children: nodes([10, 10]), in: view)
        check(two, view)
        #expect(two.tiles.map(\.rect) == [CGRect(x: 0, y: 0, width: 399, height: 500),
                                          CGRect(x: 401, y: 0, width: 399, height: 500)])
    }

    @Test func oneGiantAndManyTinyOnes() {
        let c = nodes([1_000_000] + Array(repeating: 1, count: 300))
        let m = DiskMapLayout.map(children: c, in: view)
        check(m, view)
        checkCounts(m, c)
        #expect(m.tiles.count == 2 && m.restNotToScale)
        #expect(rest(m)?.items == 300 && rest(m)?.bytes == 300)
    }

    @Test func sixtyHaveTheirOwnTileAndSixtyOneDoNot() {
        let big = CGSize(width: 1600, height: 1000)
        let sixty = DiskMapLayout.map(children: nodes(Array(repeating: 5, count: 60)), in: big)
        check(sixty, big)
        #expect(sixty.tiles.count == 60 && rest(sixty) == nil)
        let c = nodes(Array(repeating: 5, count: 61))
        let m = DiskMapLayout.map(children: c, in: big)
        check(m, big)
        checkCounts(m, c)
        #expect(m.tiles.count == 60 && rest(m)?.items == 2 && rest(m)?.bytes == 10 && !m.restNotToScale)
    }

    @Test func theRestKeepsItsLeastSize() {
        for size in [view, CGSize(width: 200, height: 900), CGSize(width: 900, height: 60),
                     CGSize(width: 100, height: 40)] {
            let c = nodes([1_000_000, 500_000, 1])
            let m = DiskMapLayout.map(children: c, in: size)
            check(m, size, "\(size)")
            checkCounts(m, c, "\(size)")
            // One child that fits nowhere still is "1 item".
            #expect(rest(m)?.items ?? 0 >= 1, "\(size)")
            #expect(m.restNotToScale, "\(size)")
        }
        // The least rest, not a whole strip, when the others leave room for it.
        let m = DiskMapLayout.map(children: nodes(Array(repeating: 1000, count: 20) + [1]), in: view)
        check(m, view)
        #expect(m.restNotToScale && full(m.tiles.last!) < 6000)
    }

    @Test func theSmallerNodeGoesWithTheRest() {
        var c = nodes([1000, 900])
        c.append(node(9, 500, name: "smaller items", kind: "smaller", entries: 40))
        let alone = DiskMapLayout.map(children: c, in: view)
        check(alone, view)
        checkCounts(alone, c)
        #expect(alone.tiles.count == 3 && rest(alone)?.items == 40 && rest(alone)?.bytes == 500)
        #expect(!alone.restNotToScale)
        c.append(node(10, 1))
        let both = DiskMapLayout.map(children: c, in: view)
        #expect(rest(both)?.items == 41 && rest(both)?.bytes == 501)
        // With the engine's line there, only 59 children have their own tile.
        let many = nodes(Array(repeating: 5, count: 60)) + [node(99, 5, kind: "smaller", entries: 3)]
        let m = DiskMapLayout.map(children: many, in: CGSize(width: 1600, height: 1000))
        #expect(m.tiles.count == 60 && rest(m)?.items == 4)
    }

    @Test func itemsWithNothingOnDiskAreCounted() {
        let c = [node(2, 100), node(3, 0), node(4, 0), node(5, 0, cloud: 50),
                 node(6, 0, kind: "smaller", cloud: 9, entries: 12)]
        let m = DiskMapLayout.map(children: c, in: view)
        #expect(m.tiles.map(\.id) == [2] && m.emptyCount == 2 && m.cloudOnlyCount == 1 && m.smallerEmptyCount == 12)
        for none in [[], Array(c.dropFirst())] {
            let e = DiskMapLayout.map(children: none, in: view)
            #expect(e.tiles.isEmpty && !e.restNotToScale)
        }
        #expect(DiskMapLayout.map(children: Array(c.dropFirst()), in: view).emptyCount == 2)
    }

    @Test func flatNarrowAndTinyViews() {
        let c = nodes([900, 500, 300, 200, 100, 50, 20, 10, 5, 1]) + [node(40, 0)]
        for size in [CGSize(width: 2000, height: 28), CGSize(width: 44, height: 2000), CGSize(width: 44, height: 28),
                     CGSize(width: 2000, height: 31), CGSize(width: 47, height: 900)] {
            let m = DiskMapLayout.map(children: c, in: size)
            #expect(!m.tiles.isEmpty, "\(size)")
            check(m, size, "\(size)")
            checkCounts(m, c, "\(size)")
        }
    }

    @Test func viewsThatCannotHoldATileGiveTheCounts() {
        let c = [node(2, 100), node(3, 0)]
        let bad: [CGFloat] = [0, -500, .nan, .infinity, -.infinity, .greatestFiniteMagnitude]
        for v in bad + [27] {
            for size in [CGSize(width: v, height: 500), CGSize(width: 500, height: v)] where !(size.width >= 44
                    && size.height >= 28 && size.width <= 500 && size.height <= 500) {
                let m = DiskMapLayout.map(children: c, in: size)
                #expect(m.tiles.isEmpty && m.emptyCount == 1, "\(size)")
            }
        }
        for gap: CGFloat in [.nan, .infinity, -4] {
            #expect(!DiskMapLayout.map(children: c, in: view, gap: gap).tiles.isEmpty)
        }
    }

    @Test func hostileSizesDoNotOverflow() {
        let c = [node(2, .max), node(3, .max), node(4, -5), node(5, .min, cloud: -1),
                 node(6, .max, kind: "smaller", entries: .max), node(7, .max, kind: "smaller", entries: .max)]
        let m = DiskMapLayout.map(children: c, in: view)
        check(m, view)
        #expect(m.tiles.count == 3 && m.emptyCount == 2)
        #expect(rest(m)?.items == .max && rest(m)?.bytes == .max)
    }

    @Test func theMapOf5000ChildrenIsFast() {
        let c = nodes((0..<5000).map { Int64(($0 * 7919) % 5003 + 1) })
        // The time of this thread's own work: the clock on the wall also counts the wait for a busy Mac.
        let start = clock_gettime_nsec_np(CLOCK_THREAD_CPUTIME_ID)
        let m = DiskMapLayout.map(children: c, in: CGSize(width: 1600, height: 1000))
        let took = Double(clock_gettime_nsec_np(CLOCK_THREAD_CPUTIME_ID) - start) / 1e9
        checkCounts(m, c)
        quick(.seconds(took), under: .milliseconds(50))
    }

    @Test func thePointerFindsItsTile() {
        let m = DiskMapLayout.map(children: nodes([10, 10]), in: view)
        let a = m.tiles[0], b = m.tiles[1]
        #expect(DiskMapLayout.tile(at: .zero, in: m) == a)
        #expect(DiskMapLayout.tile(at: CGPoint(x: a.rect.maxX - 0.01, y: a.rect.maxY - 0.01), in: m) == a)
        #expect(DiskMapLayout.tile(at: b.rect.origin, in: m) == b)
        #expect(DiskMapLayout.tile(at: CGPoint(x: a.rect.maxX + 1, y: 10), in: m) == nil, "the gap")
        for p in [CGPoint(x: -1, y: 10), CGPoint(x: 10, y: 501), CGPoint(x: 900, y: 10), CGPoint(x: CGFloat.nan, y: 1)] {
            #expect(DiskMapLayout.tile(at: p, in: m) == nil, "\(p)")
        }
    }

    @Test func randomFoldersKeepEveryRule() {
        var rng = Seeded(state: 2026)
        for run in 0..<200 {
            var c: [SizeNode] = (0..<Int.random(in: 1...150, using: &rng)).map { i in
                let scale = Int64.random(in: 0...9, using: &rng)
                let bytes = scale == 0 ? 0 : Int64.random(in: 1...(1 << (scale * 4)), using: &rng)
                return node(i + 2, bytes, cloud: Bool.random(using: &rng) ? 1 : 0)
            }
            if Bool.random(using: &rng) {
                c.append(node(999, Int64.random(in: 1...100_000, using: &rng), kind: "smaller", entries: 7))
            }
            let size = CGSize(width: Int.random(in: 44...1800, using: &rng),
                              height: Int.random(in: 28...1100, using: &rng))
            let m = DiskMapLayout.map(children: c, in: size)
            if c.contains(where: { $0.onDisk > 0 }) {
                check(m, size, "run \(run)")
                checkCounts(m, c, "run \(run)")
            }
            #expect(DiskMapLayout.map(children: c.shuffled(using: &rng), in: size) == m, "run \(run)")
        }
    }
}
