import Foundation
import Testing
@testable import PreenKit

@Suite struct QuarantineTextTests {
    @Test func theDayIsTheOneOfTheMacsTimeZone() {
        let late = ProtectQuarantineEntry(id: "0123456789abcdef", time: "2026-12-03T23:30:00Z", size: 0)
        let east = TimeZone(secondsFromGMT: 3 * 3600)!, west = TimeZone(secondsFromGMT: -5 * 3600)!
        #expect(QuarantineText.detail(late, timeZone: east).hasSuffix("4 December 2026"))
        #expect(QuarantineText.detail(late, timeZone: west).hasSuffix("3 December 2026"))
    }

    @Test func textsForNameFolderAndDetail() {
        let e = ProtectQuarantineEntry(id: "0123456789abcdef", time: "2026-12-03T10:20:30Z", family: "Adload",
                                       path: "/Users/t/Library/x/one.app", size: 2_500_000)
        #expect(QuarantineText.name(e) == "one.app")
        #expect(QuarantineText.folder(e) == "/Users/t/Library/x")
        let utc = TimeZone(secondsFromGMT: 0)!
        #expect(QuarantineText.detail(e, timeZone: utc) == "Adload · \(SizeText.format(2_500_000)) · 3 December 2026")
        let bare = ProtectQuarantineEntry(id: "0123456789abcdef", time: "not a time", size: -5)
        #expect(QuarantineText.name(bare) == "Item 01234567")
        #expect(QuarantineText.folder(bare) == "")
        #expect(QuarantineText.detail(bare) == SizeText.format(0))
        let root = ProtectQuarantineEntry(id: "0123456789abcdef", path: "/")
        #expect(QuarantineText.name(root) == "/")
        #expect(QuarantineText.questionTitle("one.app") == "Put one.app back?")
        #expect(QuarantineText.questionBody(folder: "/a", family: "Adload") == "It goes back to /a. Preen held it back as Adload. Once it is back, it may run again.")
        #expect(QuarantineText.cannot("/a/one: the name is taken in the original folder; Preen never overwrites", folder: "/a")
            == "There is already a file with this name in /a. Move it or give it another name, then try again.")
        #expect(QuarantineText.questionBody(folder: "", family: "") == "It goes back to where it was. Once it is back, it may run again.")
        #expect(QuarantineText.cannot("") == "It cannot be put back.")
        #expect(QuarantineText.failed("") == "It could not be put back.")
        #expect(QuarantineText.done("x") == "x is back where it was.")
        #expect(QuarantineText.partly("x", left: 1) == "x is back in part: 1 part stayed in quarantine.")
        #expect(QuarantineText.partly("x", left: 3) == "x is back in part: 3 parts stayed in quarantine.")
        #expect(QuarantineText.listFailed("") == "The quarantine could not be read.")
        #expect(QuarantineText.listFailed("no") == "The quarantine could not be read: no")
    }

    @Test func bidiTextIsCleanedInNameDetailAndLines() {
        let bad = "\u{202E}"
        let e = ProtectQuarantineEntry(id: "0123456789abcdef", family: "Ad\(bad)load", path: "/Users/t/o\(bad)ne")
        for s in [QuarantineText.name(e), QuarantineText.folder(e), QuarantineText.detail(e),
                  QuarantineText.questionBody(folder: QuarantineText.folder(e), family: e.family),
                  QuarantineText.cannot("a\(bad)b"), QuarantineText.failed("a\(bad)b"), QuarantineText.listFailed("a\(bad)b")] {
            #expect(!s.unicodeScalars.contains("\u{202E}"))
        }
        #expect(QuarantineText.name(e) == "o?ne")
        #expect(QuarantineText.cannot("a\(bad)b") == "a?b")
    }
}
