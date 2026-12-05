import Foundation
import Testing
@testable import PreenKit

/// The state of the names sheet (design 23): pages, stale answers, the cap and failures.
struct PagedNamesTests {
    private func found(_ names: [String], matched: Int, offset: Int = 0, count: Int = 12_400) -> FwListFound {
        FwListFound(requestID: "s", list: "malware", count: count, matched: matched, offset: offset, names: names)
    }

    private func page(_ range: Range<Int>) -> [String] { range.map { "n\($0).example" } }

    /// A state that shows the first page of 200 names of `matched`.
    private func shown(matched: Int = 450) -> PagedNames {
        var p = PagedNames()
        p.start(query: "n")
        p.took(found(page(0..<200), matched: matched), for: "n")
        return p
    }

    @Test func firstPageReplaces() {
        var p = shown()
        #expect(p.phase == .shown && p.names.count == 200 && p.count == 12_400 && p.matched == 450)
        p.start(query: "n1")
        #expect(p.phase == .first && p.names.count == 200, "the old names stay until the answer")
        p.took(found(["n1.example", "n10.example"], matched: 2), for: "n1")
        #expect(p.names == ["n1.example", "n10.example"] && p.matched == 2 && p.phase == .shown)
    }

    @Test func secondPageAppends() {
        var p = shown()
        #expect(p.canLoadMore && p.nextOffset == 200)
        let began = p.beginMore()
        #expect(began)
        #expect(p.phase == .more)
        p.took(found(page(200..<400), matched: 450, offset: 200), for: "n")
        #expect(p.names.count == 400 && p.names[200] == "n200.example" && p.phase == .shown)
    }

    @Test func staleQueryDropped() {
        var p = shown()
        p.start(query: "x")
        p.took(found(page(0..<5), matched: 5), for: "n")
        #expect(p.phase == .first && p.names.count == 200 && p.matched == 450)
        p.failed("No answer.", for: "n", offset: 0)
        #expect(p.phase == .first)
    }

    @Test func wrongOffsetDropped() {
        var p = shown()
        _ = p.beginMore()
        p.took(found(page(100..<300), matched: 450, offset: 100), for: "n")
        #expect(p.names.count == 200 && p.phase == .more)
        // A next page while the first is read is dropped too.
        p = PagedNames()
        p.start(query: "n")
        p.took(found(page(200..<400), matched: 450, offset: 200), for: "n")
        #expect(p.names.isEmpty && p.phase == .first)
    }

    @Test func capHoldsAt2000() {
        var p = shown(matched: 5000)
        for start in stride(from: 200, to: 2000, by: 200) {
            let began = p.beginMore()
            #expect(began)
            p.took(found(page(start..<start + 200), matched: 5000, offset: start), for: "n")
        }
        let again = p.beginMore()
        #expect(p.names.count == PagedNames.cap && p.atCap && !p.canLoadMore && !again)
        // A page that would go past the cap stops at it.
        var q = shown(matched: 5000)
        for start in stride(from: 200, to: 1800, by: 200) {
            _ = q.beginMore()
            q.took(found(page(start..<start + 200), matched: 5000, offset: start), for: "n")
        }
        _ = q.beginMore()
        q.took(found(page(1800..<2100), matched: 5000, offset: 1800), for: "n")
        #expect(q.names.count == 2000 && q.names.last == "n1999.example")
        // Exactly 2,000 matches are all shown: no cap line. One more is past the cap.
        var exact = shown(matched: 2000)
        for start in stride(from: 200, to: 2000, by: 200) {
            _ = exact.beginMore()
            exact.took(found(page(start..<start + 200), matched: 2000, offset: start), for: "n")
        }
        #expect(exact.names.count == 2000 && !exact.atCap)
        var over = shown(matched: 2001)
        for start in stride(from: 200, to: 2000, by: 200) {
            _ = over.beginMore()
            over.took(found(page(start..<start + 200), matched: 2001, offset: start), for: "n")
        }
        #expect(over.names.count == 2000 && over.atCap)
    }

    @Test func duplicateInPageMovesOffsetByPage() {
        var p = PagedNames()
        p.start(query: "n")
        p.took(found(page(0..<199) + ["n0.example"], matched: 450), for: "n")
        #expect(p.names.count == 199 && p.nextOffset == 200 && p.served == 200)
        _ = p.beginMore()
        p.took(found(page(200..<400), matched: 450, offset: 200), for: "n")
        #expect(p.names.count == 399 && p.nextOffset == 400)
    }

    @Test func emptyNextPageEnds() {
        var p = shown()
        _ = p.beginMore()
        p.took(found([], matched: 450, offset: 200), for: "n")
        let began = p.beginMore()
        #expect(p.phase == .shown && !p.canLoadMore && !began)
    }

    @Test func failedOlderPageOfSameWordsDropped() {
        var p = shown()
        _ = p.beginMore()
        // The same words again: a new first page is read while the next page of the old one is in flight.
        p.start(query: "n")
        p.failed("No answer.", for: "n", offset: 200)
        #expect(p.phase == .first && p.names.count == 200)
        p.took(found(page(0..<200), matched: 450), for: "n")
        #expect(p.phase == .shown && p.names.count == 200)
        // A next page failure for another offset is dropped too.
        _ = p.beginMore()
        p.failed("No answer.", for: "n", offset: 0)
        #expect(p.phase == .more && p.moreFailed == nil)
    }

    @Test func duplicateNameNotAdded() {
        var p = shown()
        _ = p.beginMore()
        p.took(found(["n199.example", "n200.example"], matched: 450, offset: 200), for: "n")
        #expect(p.names.count == 201 && p.names.last == "n200.example")
    }

    @Test func firstFailure() {
        var p = shown()
        p.start(query: "q")
        p.failed("No such list.", for: "q", offset: 0)
        #expect(p.phase == .failed("No such list.") && p.names.isEmpty && !p.canLoadMore)
    }

    @Test func pageFailureKeepsRowsAndStopsLoadMore() {
        var p = shown()
        _ = p.beginMore()
        p.failed("No answer.", for: "n", offset: 200)
        #expect(p.phase == .shown && p.names.count == 200 && p.moreFailed == "No answer.")
        let began = p.beginMore()
        #expect(!p.canLoadMore && !began)
    }

    @Test func retryAllowsAgain() {
        var p = shown()
        _ = p.beginMore()
        p.failed("No answer.", for: "n", offset: 200)
        p.retryMore()
        #expect(p.moreFailed == nil && p.canLoadMore)
        let began = p.beginMore()
        #expect(began && p.phase == .more)
    }

    @Test func beginMoreFalseWhileMore() {
        var p = shown()
        let first = p.beginMore()
        let second = p.beginMore()
        #expect(first && !second && p.phase == .more)
    }
}
