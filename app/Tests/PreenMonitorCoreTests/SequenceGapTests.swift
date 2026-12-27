import Testing
import PreenMonitorCore

@Suite struct SequenceGapTests {
    @Test func firstNextGapEqualSmaller() {
        var g = SequenceGap()
        #expect(g.note(10) == 0)
        #expect(g.note(11) == 0)
        #expect(g.note(15) == 3)
        #expect(g.note(15) == 0)
        #expect(g.note(2) == 0)
        #expect(g.note(4) == 1)
    }

    @Test func maximum() {
        var g = SequenceGap()
        #expect(g.note(0) == 0)
        #expect(g.note(.max) == UInt64.max - 1)
        #expect(g.note(.max) == 0)
        #expect(g.note(0) == 0)
    }
}
