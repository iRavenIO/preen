import Testing
@testable import PreenKit

@Suite struct MenuBarDiskBarTests {
    @Test func testDiskBarSplitsUsedAndPurgeable() {
        let b = MenuBarText.diskBar(total: 500, free: 100, purgeable: 50)
        #expect(abs(b.used - 0.7) < 1e-9 && abs(b.purgeable - 0.1) < 1e-9)
    }

    @Test func testDiskBarWithZeroTotalIsEmpty() {
        let b = MenuBarText.diskBar(total: 0, free: 10, purgeable: 5)
        #expect(b.used == 0 && b.purgeable == 0)
    }

    @Test func testDiskBarNeverPassesOne() {
        let b = MenuBarText.diskBar(total: 100, free: 0, purgeable: 400)
        #expect(b.used >= 0 && b.purgeable >= 0 && b.used + b.purgeable <= 1)
    }

    @Test func testDiskBarNegativePurgeableCountsAsZero() {
        let b = MenuBarText.diskBar(total: 500, free: 100, purgeable: -30)
        #expect(abs(b.used - 0.8) < 1e-9 && b.purgeable == 0)
    }
}
