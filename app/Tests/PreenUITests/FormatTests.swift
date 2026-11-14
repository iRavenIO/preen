import Foundation
import Testing
import PreenKit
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
