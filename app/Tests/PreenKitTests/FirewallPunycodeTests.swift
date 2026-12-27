import Foundation
import Testing
@testable import PreenKit

struct FirewallPunycodeTests {
    @Test func aNameShowsBothForms() {
        #expect(Punycode.shown("xn--bcher-kva.de") == "bücher.de (xn--bcher-kva.de)")
        #expect(Punycode.shown("www.xn--mnchen-3ya.example") == "www.münchen.example (www.xn--mnchen-3ya.example)")
        #expect(Punycode.shown("xn--80ak6aa92e.com") == "аррӏе.com (xn--80ak6aa92e.com)")
    }

    @Test func whatCannotBeReadStaysAsItIs() {
        // Broken, only ASCII, too large, and a label that decodes to a direction mark (U+202E).
        for name in ["example.com", "xn--.com", "xn--abc-.com", "xn--99999999999.com", "xn--ab-j1t.com"] {
            #expect(Punycode.shown(name) == name, "\(name)")
        }
    }
}

struct FirewallRepairedTests {
    @Test func theLineSaysWhereTheRulesCameFrom() {
        #expect(FirewallText.repaired("copy") == "The rule file was damaged. Preen uses the last good copy.")
        #expect(FirewallText.repaired("default") == "The rule file was damaged. Preen uses its default rules.")
    }
}

struct FirewallSmallPointsTests {
    @Test func aDestinationIsReadableWithBothForms() {
        #expect(FirewallText.logFor(app: "Safari", destination: "xn--bcher-kva.de")
            == "Safari to bücher.de (xn--bcher-kva.de)")
        #expect(FirewallTimedAllow.title("xn--bcher-kva.de") == "Allow bücher.de (xn--bcher-kva.de)?")
    }

    @Test func aCategoryWithNoListThereSaysSo() {
        let gone = FwList(id: "a", on: true, available: false, name: "A", category: "ads")
        #expect(FirewallLists.categoryCount(FwListGroup(category: "ads", heading: "Ads", lists: [gone]))
            == "Not available")
        #expect(FirewallLists.logCategories.contains { $0.id == "geography" })
    }

    @Test func theNextEndOfATimedAllow() {
        let now = Date(timeIntervalSince1970: 1000)
        let rules = [900, 0, 1600, 1300].map {
            FwRule(id: "\($0)", action: "allow", kind: "domain", value: "a.de", until: Int64($0))
        }
        #expect(FirewallTimedAllow.nextEnd(rules, now: now) == Date(timeIntervalSince1970: 1300))
        #expect(FirewallTimedAllow.nextEnd([], now: now) == nil)
    }

    @Test func thePanelIsBuiltAgainOnlyForAVisibleChange() {
        func shown(_ fraction: Double, _ seconds: Int) -> AskShown {
            AskShown(id: 1, fraction: fraction, seconds: seconds, always: false, line: nil, busy: false, canAlways: true,
                     more: 0)
        }
        #expect(shown(0.5001, 10) == shown(0.5002, 10))
        #expect(shown(0.5, 10) != shown(0.49, 10))
        #expect(shown(0.5, 10) != shown(0.5, 9))
    }

    @Test func aRepairedStateIsReadAsRepaired() {
        var s = FwState(enabled: true, active: true)
        s.repaired = 5
        s.repairedFrom = "copy"
        guard case .repaired(5, "copy", false) = FirewallReading(s) else {
            Issue.record("not read as repaired")
            return
        }
    }
    @Test func aNewerFileAndAnUnsavedRepairHaveTheirOwnWords() {
        #expect(FirewallText.repaired("newer")
            == "The rule file is from a newer version of Preen. Preen uses its own rules until you update.")
        #expect(FirewallText.repaired("copy", unsaved: true).hasSuffix("It could not be saved yet."))
        #expect(FirewallText.repairedTitle("newer") != FirewallText.repairedTitle("copy"))
    }

    @Test func aResizedMapKeepsItsMiddle() {
        let small = CGSize(width: 300, height: 100), wide = CGSize(width: 600, height: 200)
        let v = MapViewport().zoomed(to: 4, around: CGPoint(x: 75, y: 25), in: small)
        let w = v.inside(wide)
        #expect((small.width / 2 - v.offset.width) / (small.width * 4) == (wide.width / 2 - w.offset.width) / (wide.width * 4))
        #expect((small.height / 2 - v.offset.height) / (small.height * 4) == (wide.height / 2 - w.offset.height) / (wide.height * 4))
    }
}
