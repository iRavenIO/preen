import AppKit
import Testing

@Suite @MainActor
struct TestAppTests {
    /// Without `TestApp` the process ends at the first pause here, with code 0.
    @Test func anEventPostedByATestDoesNotEndTheProcess() async throws {
        TestApp.start()
        for _ in 0..<3 {
            let e = try #require(NSEvent.otherEvent(with: .applicationDefined, location: .zero, modifierFlags: [],
                                                    timestamp: 0, windowNumber: 0, context: nil, subtype: 0, data1: 0, data2: 0))
            NSApplication.shared.postEvent(e, atStart: false)
            try await Task.sleep(for: .milliseconds(50))
        }
    }
}
