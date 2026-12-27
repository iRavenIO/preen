import Testing
@testable import PreenKit

// The yes to delete permanently counts everything the run takes away for good.

private func item(_ id: String, group: String, remove: String, size: Int64) -> ItemBody {
    ItemBody(id: id, path: "/p/\(id)", module: "cleanup", group: group, title: id, risk: "safe",
             remove: remove, sizeOnDisk: size)
}

@Suite struct PermanentYesTests {
    private func plan(permanent: Bool, trash: Bool, cache: Bool) -> (PlanReadyEvent, [String: ItemBody]) {
        var totals: [PlanTotal] = [], accepted: [AcceptedBody] = [], items: [String: ItemBody] = [:]
        if permanent {
            totals.append(PlanTotal(action: "delete-permanently", items: 3, bytes: 1_030_000_000))
        }
        var plain: [(String, String, Int64)] = []
        if trash { plain.append(("t", "trash", 1_840_000_000)) }
        if cache { plain.append(("c", "caches", 100_000_000)) }
        if !plain.isEmpty {
            totals.append(PlanTotal(action: "delete", items: plain.count, bytes: plain.reduce(0) { $0 + $1.2 }))
        }
        for (id, group, size) in plain {
            accepted.append(AcceptedBody(item: id, action: "delete"))
            items[id] = item(id, group: group, remove: "delete", size: size)
        }
        return (PlanReadyEvent(requestID: "x", plan: "p", accepted: accepted, removal: "delete-permanently", totals: totals), items)
    }

    @Test func theTitleAndTheButtonCountTheEmptiedTrash() {
        let (p, items) = plan(permanent: true, trash: true, cache: false)
        let v = PermanentPreview(plan: p, items: items)
        #expect(v.title == "Delete 3 items and what is in the Trash (2.87 GB) permanently?")
        #expect(v.buttonLabel == "Delete 2.87 GB Permanently")
        #expect(v.lostCount == 4 && v.lostBytes == 2_870_000_000)
        #expect(v.lostLines == ["3 items (1.03 GB) are deleted because Delete Permanently is on.",
                                "The Trash is emptied: 1 item (1.84 GB). This cannot be undone."])
    }

    @Test func aRunThatOnlyEmptiesTheTrashIsStillAYesForGood() {
        let (p, items) = plan(permanent: false, trash: true, cache: false)
        let v = PermanentPreview(plan: p, items: items)
        #expect(v.title == "Delete what is in the Trash (1.84 GB) permanently?")
        #expect(v.buttonLabel == "Delete 1.84 GB Permanently")
        #expect(!v.warning.isEmpty)
    }

    @Test func cachesAreCountedAsItems() {
        let (p, items) = plan(permanent: true, trash: false, cache: true)
        #expect(PermanentPreview(plan: p, items: items).title == "Delete 4 items (1.13 GB) permanently?")
    }

    @Test func theAppsYesCountsWhatIsDeletedByAnotherWay() {
        let (p, _) = plan(permanent: true, trash: true, cache: false)
        let f = PermanentFacts(plan: p)
        #expect(f.count == 4 && f.bytes == 2_870_000_000)
    }
}
