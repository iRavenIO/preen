import AppKit

/// The app object of the window tests. Every test that opens a window calls `start` first.
///
/// The app never runs here; Swift runs the main run loop. An event posted by a test or by macOS itself stops that
/// loop, and Swift then ends the process with code 0, in the middle of a test, as if all were well. So the loop goes on
/// when it is stopped.
@MainActor
enum TestApp {
    static func start() {
        _ = NSApplication.shared
        _ = goesOn
    }

    /// A control that waits for the mouse runs the loop once more inside it. Only the end of the outer one counts.
    private static let goesOn: Void = {
        var inner = 0
        let all = CFRunLoopActivity.entry.rawValue | CFRunLoopActivity.exit.rawValue
        let watch = CFRunLoopObserverCreateWithHandler(nil, all, true, 0) { _, what in
            if what == .entry { inner += 1; return }
            if inner > 0 { inner -= 1; return }
            print("TestApp: the main run loop was stopped and goes on")
            while true { CFRunLoopRun() }
        }
        CFRunLoopAddObserver(CFRunLoopGetMain(), watch, .commonModes)
    }()
}
