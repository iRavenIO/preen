import CoreGraphics
import Foundation
import Testing
@testable import PreenKit

// The disk map of the folder sizes: the remembered choice, what a tile says, the arrow keys and the path for
// "Show in Finder".

private func node(_ id: Int, _ parent: Int, _ name: String, kind: String = "folder", mb: Int64, cloud: Int64 = 0,
                  entries: Int64 = 1, partial: Bool = false) -> SizeNode {
    SizeNode(id: id, parent: parent, name: name, kind: kind, onDisk: mb * 1_000_000, logical: mb * 1_000_000,
             cloud: cloud, entries: entries, partial: partial)
}

private let tree: [SizeNode] = [
    node(1, 0, "Home", mb: 100), node(2, 1, "Movies", mb: 60), node(3, 1, "p.app", kind: "package", mb: 30),
    node(4, 1, "notes", kind: "file", mb: 8), node(5, 1, "", kind: "smaller", mb: 2, entries: 7),
    node(6, 1, "blank", kind: "file", mb: 0), node(7, 1, "away", kind: "file", mb: 0, cloud: 5),
    node(8, 2, "Trip", mb: 60), node(9, 8, "a.mov", kind: "file", mb: 60),
    node(10, 1, "Void", mb: 0), node(11, 10, "nothing", kind: "file", mb: 0),
]

@MainActor
private func model(_ nodes: [SizeNode] = tree, preferences: Preferences = Preferences(store: MemoryPreferenceStore())) -> FilesModel {
    let m = FilesModel(client: ScriptedEngine(), preferences: preferences, home: "/Users/t")
    m.chooseFolder("/Users/t")
    m.finishSizes(nodes)
    return m
}

private let area = CGSize(width: 600, height: 300)

@MainActor
struct DiskMapModelTests {
    @Test func theMapComesFirstAndTheChoiceIsRemembered() {
        let store = MemoryPreferenceStore()
        let first = Preferences(store: store)
        #expect(first.sizesView == .map)
        first.sizesView = .list
        #expect(Preferences(store: store).sizesView == .list)
        first.sizesView = .map
        #expect(Preferences(store: store).sizesView == .map && store.string(forKey: Preferences.sizesViewKey) == nil)
    }

    @Test func aFolderWithNothingOnDiskShowsTheListAndKeepsTheChoice() throws {
        // The root holds a folder that itself holds only an empty file.
        let m = model([node(1, 0, "Home", mb: 1), node(2, 1, "Void", mb: 0), node(3, 2, "nothing", kind: "file", mb: 0)])
        #expect(m.sizesNothingOnDisk && m.shownSizesView == .list)
        #expect(m.preferences.sizesView == .map)
        #expect(DiskMapCache().page(m, size: area).notShown == "Not on the map: 1 item that takes no extra space.")
        #expect(m.sizesNoMapReason == DiskMapText.nothingOnDisk)
        m.openSize(try #require(m.shownSizeChildren.first))
        #expect(m.shownSizesView == .list && m.preferences.sizesView == .map)
        m.sizeGoBack()
        #expect(m.preferences.sizesView == .map)
        // An empty folder is not "nothing on disk": it has its own line.
        #expect(!model([node(1, 0, "Home", mb: 1)]).sizesNothingOnDisk)
    }

    @Test func theTilesSayNameKindSizeAndShare() throws {
        let m = model()
        let page = DiskMapCache().page(m, size: area)
        #expect(page.kinds == [.folder, .package, .file, .rest])
        let movies = try #require(page.items.first { $0.id == 2 })
        #expect(movies.label == "Movies, Folder, \(SizeText.format(60_000_000)), 60 percent of this folder")
        #expect(movies.line == "Movies, \(SizeText.format(60_000_000)), 60 percent of this folder")
        #expect(movies.hint == DiskMapText.openHint && movies.finderPath == "/Users/t/Movies")
        let package = try #require(page.items.first { $0.id == 3 })
        #expect(!package.opens && package.hint.isEmpty)
        let rest = try #require(page.items.last)
        #expect(rest.name == "7 more items" && rest.finderPath == nil && rest.hint == DiskMapText.restHint)
        #expect(rest.notToScale == page.map.restNotToScale)
        #expect(page.notShown == "Not on the map: 2 items that take no extra space, 1 item only in iCloud.")
    }

    @Test func aRestDrawnLargerSaysSoAndStandsForItsOneItem() throws {
        let m = model([node(1, 0, "Home", mb: 100_000), node(2, 1, "big", mb: 100_000),
                       node(3, 1, "tiny", mb: 1), node(4, 3, "in", kind: "file", mb: 1)])
        let cache = DiskMapCache()
        let page = cache.page(m, size: area)
        let only = try #require(page.items.last)
        #expect(only.id == 3 && only.name == "tiny" && only.kind == .folder && only.opens)
        #expect(only.finderPath == "/Users/t/tiny" && page.map.tiles.last?.id == 3)
        #expect(only.line.hasSuffix(", Not to scale") && only.label.hasSuffix(", Not to scale"), "\(only.label)")
        #expect(!page.items[0].label.contains("Not to scale"))
    }

    @Test func theRestSaysAtLeastOnlyForWhatIsUnreadInItOrInNoNode() throws {
        func rest(folder: Bool, big: Bool, small: Bool) throws -> String {
            let m = model([node(1, 0, "Home", mb: 100_000, partial: folder), node(2, 1, "big", mb: 100_000, partial: big),
                           node(3, 1, "", kind: "smaller", mb: 1, entries: 3, partial: small)])
            return try #require(DiskMapCache().page(m, size: area).items.last).figure
        }
        let plain = SizeText.format(1_000_000)
        #expect(try rest(folder: true, big: true, small: false) == plain)
        #expect(try rest(folder: true, big: false, small: true) == "at least \(plain)")
        #expect(try rest(folder: true, big: false, small: false) == "at least \(plain)")
        #expect(try rest(folder: false, big: false, small: false) == plain)
    }

    @Test func anUnreadItemIsNotEmptyAndSmallerItemsAreNotCountedAsICloud() {
        let m = model([node(1, 0, "Home", mb: 10, partial: true), node(2, 1, "a", mb: 10),
                       node(3, 1, "disk", mb: 0, partial: true), node(4, 1, "", kind: "smaller", mb: 0, cloud: 9, entries: 38)])
        let page = DiskMapCache().page(m, size: area)
        #expect(page.notShown == "Not on the map: 1 item could not be measured, 38 smaller items take no space on this Mac.")
        let unread = model([node(1, 0, "Home", mb: 0, partial: true), node(2, 1, "disk", mb: 0, partial: true),
                            node(3, 1, "blank", mb: 0)])
        #expect(unread.sizesNothingOnDisk && unread.sizesNoMapReason == DiskMapText.notMeasured)
    }

    @Test(arguments: [(1.0, "100 percent"), (0.998, "more than 99 percent"), (0.99, "99 percent"), (0.01, "1 percent"),
                      (0.004, "less than 1 percent"), (0.0, "0 percent")])
    func sharesAtTheEndsAreNotRoundedAway(_ portion: Double, _ words: String) {
        #expect(DiskMapText.share(portion) == "\(words) of this folder")
        #expect(FilesText.sizeShareLabel(portion) == DiskMapText.share(portion))
    }

    @Test func aTileSaysWhatIsOnlyInICloud() throws {
        let m = model([node(1, 0, "Home", mb: 10), node(2, 1, "a", mb: 10, cloud: 2_000_000_000)])
        let tile = try #require(DiskMapCache().page(m, size: area).items.first)
        let cloud = "\(SizeText.format(2_000_000_000)) more in iCloud only"
        #expect(tile.line.contains(cloud) && tile.label.contains(cloud), "\(tile.line)")
    }

    @Test func theKeyboardGoesToTheFirstTileThatHasAPlace() {
        // The "smaller" line is the largest, so it comes first from the engine and last on the map.
        let m = model([node(1, 0, "Home", mb: 100), node(2, 1, "", kind: "smaller", mb: 60, entries: 500),
                       node(3, 1, "b", mb: 40)])
        #expect(m.shownSizeChildren.first?.id == 2)
        #expect(DiskMapCache().page(m, size: area).firstFocus == 3)
    }

    @Test func theLayoutRunsOnlyForAnotherFolderOrSize() throws {
        let m = model()
        let cache = DiskMapCache()
        _ = cache.page(m, size: area)
        _ = cache.page(m, size: area)
        #expect(cache.runs == 1)
        _ = cache.page(m, size: CGSize(width: 700, height: 300))
        #expect(cache.runs == 2)
        m.openSize(try #require(m.shownSizeChildren.first { $0.id == 2 }))
        #expect(cache.page(m, size: CGSize(width: 700, height: 300)).items.map(\.name) == ["Trip"])
        #expect(cache.runs == 3)
        m.sizeGoBack()
        #expect(cache.page(m, size: CGSize(width: 700, height: 300)).items.count == 4 && cache.runs == 4)
        m.finishSizes([node(1, 0, "Home", mb: 1), node(2, 1, "new", mb: 1)])
        #expect(cache.page(m, size: CGSize(width: 700, height: 300)).items.map(\.name) == ["new"])
    }

    @Test func thePathIsTheScannedFolderAndTheNames() throws {
        let m = model()
        let cache = DiskMapCache()
        m.openSize(try #require(m.shownSizeChildren.first { $0.id == 2 }))
        m.openSize(try #require(m.shownSizeChildren.first))
        #expect(cache.page(m, size: area).items.first?.finderPath == "/Users/t/Movies/Trip/a.mov")
        #expect(DiskMapPath.path(folder: "/", nodes: [node(2, 1, "tmp", mb: 1)]) == "/tmp")
        let joined = "می\u{200C}شود 👨\u{200D}👩"
        #expect(DiskMapPath.path(folder: "/a", nodes: [node(2, 1, joined, mb: 1)]) == "/a/\(joined)")
    }

    @Test(arguments: ["", ".", "..", "a/b", "/", "/\u{301}", "line\nbreak", "bell\u{7}", "nul\u{0}", "a\u{202E}gpj.exe",
                      "zero\u{200B}width", "what?.txt", "bad\u{FFFD}.txt"])
    func noPathForAName(_ name: String) {
        #expect(DiskMapPath.path(folder: "/a", nodes: [node(2, 1, name, mb: 1)]) == nil)
        // Nor below a folder with such a name.
        #expect(DiskMapPath.path(folder: "/a", nodes: [node(2, 1, name, mb: 1), node(3, 2, "ok", mb: 1)]) == nil)
    }

    @Test func noPathForTheSmallerLineOrWithoutAnItem() {
        #expect(DiskMapPath.path(folder: "/a", nodes: [node(2, 1, "smaller", kind: "smaller", mb: 1)]) == nil)
        #expect(DiskMapPath.path(folder: "/a", nodes: []) == nil)
        #expect(DiskMapPath.path(folder: "a", nodes: [node(2, 1, "b", mb: 1)]) == nil)
    }

    /// A wide tile at the left, two stacked at the right of it, and one more under those at half the width.
    @Test func theArrowKeysGoToTheNearestTileOnThatSide() {
        func tile(_ id: Int, _ x: CGFloat, _ y: CGFloat, _ w: CGFloat, _ h: CGFloat) -> DiskMapTile {
            DiskMapTile(id: id, rect: CGRect(x: x, y: y, width: w, height: h), content: .rest(items: 1, bytes: 1), share: 0)
        }
        let map = DiskMap(tiles: [tile(1, 0, 0, 98, 200), tile(2, 100, 0, 100, 98), tile(3, 100, 100, 48, 100),
                                  tile(4, 150, 100, 50, 100)])
        func go(_ id: Int, _ d: DiskMapDirection) -> Int? { DiskMapLayout.neighbor(of: id, d, in: map) }
        #expect(go(1, .right) == 3)
        #expect(go(2, .left) == 1 && go(3, .left) == 1 && go(4, .left) == 3)
        #expect(go(2, .down) == 4)
        #expect(go(3, .up) == 2 && go(4, .up) == 2 && go(3, .right) == 4)
        #expect(go(1, .left) == nil && go(1, .up) == nil && go(2, .up) == nil && go(4, .right) == nil)
        #expect(go(9, .up) == nil)
    }

    @Test func aFolderOfWhichNothingWasReadHasNoFigure() {
        var n = node(2, 1, "Disk", mb: 0)
        n.partial = true
        #expect(FilesText.sizeFigure(n) == "not measured")
        n.onDisk = 1 << 20
        #expect(FilesText.sizeFigure(n).hasPrefix("at least "))
    }

    @Test func smallerItemsThatWereNotReadAreNotSaidToTakeNoSpace() {
        #expect(DiskMapText.notShown(empty: 0, cloudOnly: 0, smaller: 38, smallerUnread: true)
                == "Not on the map: 38 smaller items, of which some could not be measured.")
        var rest = node(3, 1, "", kind: "smaller", mb: 0)
        rest.entries = 38
        rest.partial = true
        let map = DiskMapLayout.map(children: [node(2, 1, "A", mb: 5), rest], in: CGSize(width: 600, height: 300))
        #expect(map.smallerEmptyCount == 38 && map.smallerUnread)
    }
}
