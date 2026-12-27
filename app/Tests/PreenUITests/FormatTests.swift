import Foundation
import Testing
@testable import PreenKit
@testable import PreenUI

@Test func sizesUseTheFileStyle() {
    #expect(Format.size(1_500_000_000) == "1.50 GB")
    #expect(Format.size(0) == "0 bytes")
    #expect(Format.size(1) == "1 byte")
    #expect(Format.size(620_000_000) == "620 MB")
    #expect(Format.size(999_600_000) == "1.00 GB")
}

@Test func figuresOnOneScreenShareTheirDigits() {
    // Free space before and after a clean used to read "48.2 GB" and "50.97 GB".
    #expect(Format.size(48_200_000_000) == "48.2 GB")
    #expect(Format.size(50_970_000_000) == "51.0 GB")
}

@Test func datesAreRelative() {
    let now = Date(timeIntervalSince1970: 2_000_000_000)
    let three = ISO8601DateFormatter().string(from: now.addingTimeInterval(-3 * 86_400))
    #expect(Format.relative(three, now: now) == "3 days ago")
    #expect(Format.relative(nil, now: now) == "Last use unknown")
    #expect(Format.relative("garbage", now: now) == "Last use unknown")
    let fractional = "2033-05-18T03:33:20.250Z"
    #expect(Format.date(fractional) != nil)
    let future = ISO8601DateFormatter().string(from: now.addingTimeInterval(3_600))
    #expect(Format.relative(future, now: now) == "Just now")
}

@Test func nameIsTheLastComponent() {
    #expect(Format.name("/Users/someone/Library/Caches/com.example.App") == "com.example.App")
    #expect(Format.name("/") == "/")
}

@Test func countsAreWorded() {
    #expect(Format.count(1, "item", "items") == "1 item")
    #expect(Format.count(2, "item", "items") == "2 items")
}

private func it(_ path: String, _ size: Int64, _ used: String?) -> ItemBody {
    ItemBody(id: path, path: path, sizeOnDisk: size, lastUsed: used)
}

@Test func reviewListFiltersByPathAndSorts() {
    let a = it("/h/Caches/Bravo", 10, "2030-01-01T00:00:00Z")
    let b = it("/h/Caches/alpha", 30, "2030-03-01T00:00:00Z")
    let c = it("/h/Logs/charlie", 20, nil)
    let all = [a, b, c]
    #expect(ReviewList.arrange(all, query: "", sort: .size).map(\.path) == [b.path, c.path, a.path])
    #expect(ReviewList.arrange(all, query: "", sort: .name).map(\.path) == [b.path, a.path, c.path])
    #expect(ReviewList.arrange(all, query: "", sort: .date).map(\.path) == [b.path, a.path, c.path])
    #expect(ReviewList.arrange(all, query: " CACHES ", sort: .size).map(\.path) == [b.path, a.path])
    #expect(ReviewList.arrange(all, query: "nothing", sort: .size).isEmpty)
}

@Test func itemRowsSayHowAnItemIsRemovedAndSized() {
    let sim = ItemBody(id: "s", path: "/Users/someone/Library/Developer/CoreSimulator/Devices/U", rule: "developer.simulators.available",
                       risk: "review", remove: "command", command: ["--no-cache", "simctl", "delete", "U"], tool: "xcrun", label: "iPhone 15")
    #expect(ItemText.commandNote(sim) == "Removed by running: xcrun --no-cache simctl delete U")
    #expect(ItemText.commandNote(ItemBody(id: "f", remove: "delete")) == nil)

    // Sizes differ for a sparse disk, and only a never-auto item says so.
    let disk = ItemBody(id: "d", risk: "never-auto", remove: "trash", sizeOnDisk: 12_400_000_000, nominalSize: 64_000_000_000)
    #expect(ItemText.sizeNote(disk) == "12.4 GB on disk, 64.0 GB nominal")
    var same = disk
    same.nominalSize = same.sizeOnDisk
    #expect(ItemText.sizeNote(same) == nil)
    var review = disk
    review.risk = "review"
    #expect(ItemText.sizeNote(review) == nil)
    var unknown = disk
    unknown.nominalSize = 0
    #expect(ItemText.sizeNote(unknown) == nil)
    #expect(ItemText.fromTool == "Size reported by the tool")
}

@Test func reviewListSortsAndSearchesByLabel() {
    let a = ItemBody(id: "a", path: "/h/Devices/ZZZ", sizeOnDisk: 10, label: "iPhone 15")
    let b = ItemBody(id: "b", path: "/h/Devices/AAA", sizeOnDisk: 20, label: "Apple TV")
    #expect(ReviewList.arrange([a, b], query: "", sort: .name).map(\.id) == ["b", "a"])
    #expect(ReviewList.arrange([a, b], query: "iphone", sort: .size).map(\.id) == ["a"])
    #expect(ReviewList.arrange([a, b], query: "AAA", sort: .size).map(\.id) == ["b"])
}

@Test func askLineForACommandItem() {
    // The confirmation card became the ask switch; AskText says what a yes does.
    let cmd = Confirmation(itemID: "c", title: "t", path: "/p", size: 1, remove: "command")
    #expect(AskText.goes(cmd, dryRun: false, permanent: false) == "Removed by its own tool. It cannot be put back.")
    // Dry run: nothing is removed.
    #expect(AskText.goes(cmd, dryRun: true, permanent: false) == "Nothing is removed in a dry run.")
    // A file item keeps its wording.
    let trash = Confirmation(itemID: "t", title: "t", path: "/p", size: 1, remove: "trash")
    #expect(AskText.goes(trash, dryRun: false, permanent: false) == "Goes to the Trash. You can put it back.")
    #expect(AskText.goes(trash, dryRun: false, permanent: true) == "It goes to the Trash even though Delete Permanently is on.")
    let del = Confirmation(itemID: "d", title: "t", path: "/p", size: 1, remove: "delete")
    #expect(AskText.goes(del, dryRun: false, permanent: false) == "Deleted. It cannot be put back.")
    let finder = Confirmation(itemID: "f", title: "t", path: "/p", size: 1, remove: "trash", viaFinder: true)
    #expect(AskText.goes(finder, dryRun: false, permanent: false) == "macOS asks for an administrator password. It goes to the Trash.")
}

@Test func partialCommandRowSaysTheSizeMayBeIncomplete() {
    let p = ItemBody(id: "p", risk: "review", remove: "command", partial: true, command: ["x"])
    #expect(ItemText.partialNote(p) == "The size may be incomplete")
    #expect(ItemText.partialNote(ItemBody(id: "q", remove: "delete", partial: true)) == nil)
    let noTool = ItemBody(id: "n", remove: "command", command: ["rm", "m"])
    #expect(ItemText.commandNote(noTool) == "Removed by running the command of its tool: rm m")
}

/// The row of a library Photos left behind: the engine's words as they come over the wire, no tick, and
/// "at least" when a part of it could not be read.
@MainActor @Test func oldPhotoLibraryRow() throws {
    let line = #"{"id":"o","path":"/Users/t/Pictures/x.migratedphotolibrary","group":"photos-caches","risk":"review","remove":"trash","size_on_disk":12400000000,"partial":true,"blocked":"old-library","blocked_by":"Left from iPhoto. Check that Photos has everything, then remove it in the Finder.","note":"Most of it may be shared with the new library, so removing it may free little."}"#
    let item = try JSONDecoder().decode(ItemBody.self, from: Data(line.utf8))
    #expect(item.isOldLibrary)
    #expect(!ModuleModel.canSelect(item))
    #expect(ItemText.size(item) == "at least 12.4 GB")
    var whole = item
    whole.partial = false
    #expect(!ModuleModel.canSelect(whole))
    #expect(ItemText.size(whole) == "12.4 GB")
}
