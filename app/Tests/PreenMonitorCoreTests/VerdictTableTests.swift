import Testing
import PreenMonitorCore

private func file(_ inode: UInt64) -> FileIdentity {
    FileIdentity(device: 1, inode: inode, size: 10, changeSeconds: 5, changeNanoseconds: 0)
}

@Suite struct VerdictTableTests {
    @Test func newRulesVersionEmptiesCleanOnly() {
        var t = VerdictTable(rulesVersion: 1)
        t.markClean(file(1), rulesVersion: 1)
        t.deny(file: file(2), family: "bad")
        t.deny(cdhash: "ab", family: "bad")
        t.deny(team: "T", family: "bad")
        t.keep(file(3))
        t.setRulesVersion(1)
        #expect(t.isClean(file(1)))
        t.setRulesVersion(2)
        #expect(t.cleanCount == 0 && t.rulesVersion == 2)
        #expect(t.deniedFiles.count == 1 && t.deniedCDHashes.count == 1 && t.deniedTeams.count == 1)
        #expect(t.keptFiles == [file(3)])
    }

    @Test func otherRulesVersionIsIgnored() {
        var t = VerdictTable(rulesVersion: 2)
        t.markClean(file(1), rulesVersion: 1)
        #expect(!t.isClean(file(1)))
    }

    @Test func denyRemovesFromClean() {
        var t = VerdictTable(rulesVersion: 1)
        t.markClean(file(1), rulesVersion: 1)
        t.deny(file: file(1), family: "bad")
        #expect(!t.isClean(file(1)))
    }

    @Test func limitDropsTheOldest() {
        var t = VerdictTable(rulesVersion: 1, cleanLimit: 3)
        for i in 1...4 { t.markClean(file(UInt64(i)), rulesVersion: 1) }
        #expect(t.cleanCount == 3)
        #expect(!t.isClean(file(1)))
        #expect(t.isClean(file(2)) && t.isClean(file(4)))
    }

    @Test func reAddingKeepsTheLimit() {
        var t = VerdictTable(rulesVersion: 1, cleanLimit: 2)
        t.markClean(file(1), rulesVersion: 1)
        t.markClean(file(1), rulesVersion: 1)
        t.markClean(file(2), rulesVersion: 1)
        #expect(t.isClean(file(1)) && t.isClean(file(2)))
        // A file that was forgotten and added again counts as new.
        t.forget(file(1))
        t.markClean(file(1), rulesVersion: 1)
        t.markClean(file(3), rulesVersion: 1)
        #expect(t.cleanCount == 2)
        #expect(!t.isClean(file(2)))
        #expect(t.isClean(file(1)) && t.isClean(file(3)))
    }

    @Test func limitHoldsAfterManyRemovals() {
        var t = VerdictTable(rulesVersion: 1, cleanLimit: 4)
        for i in 0..<999 {
            t.markClean(file(UInt64(i)), rulesVersion: 1)
            if i % 3 == 0 { t.forget(file(UInt64(i))) }
        }
        #expect(t.cleanCount == 4)
        #expect([994, 995, 997, 998].allSatisfy { t.isClean(file($0)) })
    }

    @Test func forgetRemovesFromAll() {
        var t = VerdictTable(rulesVersion: 1)
        t.markClean(file(1), rulesVersion: 1)
        t.keep(file(1))
        t.forget(file(1))
        t.deny(file: file(2), family: "bad")
        t.forget(file(2))
        #expect(t.cleanCount == 0 && t.keptFiles.isEmpty && t.deniedFiles.isEmpty)
    }

    @Test func heldUntilEveryDeniedVersionOfTheFileIsKeptOrForgotten() {
        let one = FileIdentity(device: 1, inode: 7, size: 10, changeSeconds: 5, changeNanoseconds: 0)
        var two = one
        two.size = 11
        var table = VerdictTable(rulesVersion: 1)
        table.deny(file: one, family: "X")
        table.deny(file: two, family: "X")
        #expect(table.isHeld(device: 1, inode: 7))
        #expect(!table.isHeld(device: 1, inode: 8))
        #expect(!table.isHeld(device: 2, inode: 7))

        var kept = table
        kept.keep(one)
        #expect(kept.isHeld(device: 1, inode: 7))
        kept.deny(file: one, family: "X")
        kept.keep(two)
        #expect(!kept.isHeld(device: 1, inode: 7))

        table.forget(one)
        #expect(table.isHeld(device: 1, inode: 7))
        table.forget(two)
        #expect(!table.isHeld(device: 1, inode: 7))
    }
}
