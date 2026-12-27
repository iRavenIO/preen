import Foundation
import Testing
@testable import PreenKit

struct SystemStateTests {
    @Test func awakeNeedsAllThreeClear() {
        #expect(SystemAwake.awake(sleeping: false, screensOff: false, locked: false))
        #expect(!SystemAwake.awake(sleeping: true, screensOff: false, locked: false))
        #expect(!SystemAwake.awake(sleeping: false, screensOff: true, locked: false))
        #expect(!SystemAwake.awake(sleeping: false, screensOff: false, locked: true))
        #expect(!SystemAwake.awake(sleeping: true, screensOff: true, locked: true))
    }

    @Test func fixedSourceCallsHandlersOnChangeOnly() {
        let s = FixedSystemState()
        let seen = Seen()
        s.onChange { seen.add($0) }
        #expect(s.isAwake)
        s.set(true)
        s.set(false)
        s.set(false)
        s.set(true)
        #expect(seen.values == [false, true])
        #expect(s.isAwake)
    }
}

private final class Seen: @unchecked Sendable {
    private let lock = NSLock()
    private var v: [Bool] = []
    var values: [Bool] { lock.withLock { v } }
    func add(_ b: Bool) { lock.withLock { v.append(b) } }
}
