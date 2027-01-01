import Foundation
import Testing

/// Whether the tests run on a shared build Mac, where a result that depends on the Mac is only told
/// (`PREEN_SPEED=report`, the same variable as `core/speedtest`). A job that blocks nothing runs them without it.
enum SharedMac {
    static let on = ProcessInfo.processInfo.environment["PREEN_SPEED"] == "report"
}

/// A measured time is within its limit. What the code returned is checked with `#expect` as always.
///
/// The limit is meant for an idle M1 Pro. When the time is over it, a fixed piece of work is timed at once on this
/// Mac; if that takes three times as long as there, the limit is three times as long. It never gets shorter.
/// The same way as `speedtest.Over` in `core/speedtest`.
func quick(_ took: Duration, under limit: Duration, sourceLocation: SourceLocation = #_sourceLocation) {
    guard FixedWork.over(took, limit, slowness: FixedWork.slowness()) else { return }
    if SharedMac.on { print("slow, not a failure here: \(took), limit \(limit)") } else {
        Issue.record("too slow: \(took), limit \(limit)", sourceLocation: sourceLocation)
    }
}

enum FixedWork {
    /// What `run` takes on an M1 Pro that does nothing else, in a debug build and in the processor time of its thread.
    static let idle = Duration.microseconds(6300)

    static func over(_ took: Duration, _ limit: Duration, slowness: @autoclosure () -> Double) -> Bool {
        took > limit && took > limit * max(1, slowness())
    }

    /// The middle one of seven, so that one pause decides nothing.
    static func slowness() -> Double {
        let took = (0..<7).map { _ in
            let start = clock_gettime_nsec_np(CLOCK_THREAD_CPUTIME_ID)
            _ = run()
            return Duration.nanoseconds(clock_gettime_nsec_np(CLOCK_THREAD_CPUTIME_ID) - start)
        }.sorted()
        return took[3] / idle
    }

    /// Text, a dictionary and sorting, as in the code under test. It must not change without a new `idle`.
    static func run() -> Int {
        var seen: [String: Int] = [:]
        for i in 0..<4_000 { seen["name \(i * 7919 % 4001)", default: 0] += i }
        let names = seen.keys.sorted()
        return names.count + names.reduce(0) { $0 + $1.utf8.count }
    }
}

@Suite struct FixedWorkTests {
    @Test func aSlowMacHasALongerLimitAndAFastOneTheSame() {
        let limit = Duration.milliseconds(100)
        #expect(!FixedWork.over(limit, limit, slowness: 1))
        #expect(FixedWork.over(limit + .nanoseconds(1), limit, slowness: 1))
        #expect(!FixedWork.over(limit * 3, limit, slowness: 3.5))
        #expect(FixedWork.over(limit * 4, limit, slowness: 3.5))
        #expect(!FixedWork.over(limit, limit, slowness: 0.5))
        #expect(FixedWork.over(limit + .nanoseconds(1), limit, slowness: 0.5))
    }

    @Test func theWorkIsAlwaysTheSame() {
        let first = FixedWork.run()
        #expect(first > 4_000 && FixedWork.run() == first && FixedWork.slowness() > 0)
    }
}
