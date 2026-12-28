import Foundation
import Testing

/// Whether the tests run on a shared build Mac, where a result that depends on the Mac is only told
/// (`PREEN_SPEED=report`, the same variable as `core/speedtest`). A job that blocks nothing runs them without it.
enum SharedMac {
    static let on = ProcessInfo.processInfo.environment["PREEN_SPEED"] == "report"
}

/// A measured time is within its limit. What the code returned is checked with `#expect` as always.
func quick(_ within: Bool, _ took: @autoclosure () -> String, sourceLocation: SourceLocation = #_sourceLocation) {
    if within { return }
    if SharedMac.on { print("slow, not a failure here: \(took())") } else { Issue.record("too slow: \(took())", sourceLocation: sourceLocation) }
}
