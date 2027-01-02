import AppKit
import SwiftUI
import Testing
@testable import PreenKit
@testable import PreenUI

/// The mouse of the click tests. Every click test uses it; none sends its own mouse events.
///
/// The down and the up go out together, with no pause between them. A pause gives the main thread to the other
/// suites, which run side by side with windows of their own, and a click was lost in two ways:
/// - while a button is held down in one window, SwiftUI drops a mouse down on a button in another window;
/// - on a busy Mac a pause of 50 milliseconds can last a second, and a press that long is no tap on a row.
///
/// A text field of macOS 26 waits for the up inside its mouse down and never returns without it. The up is posted from
/// inside that wait and only then: an event that is posted at any other time stops the run loop of the test process,
/// which then ends with code 0 in the middle of a test.
@MainActor
enum Mouse {
    /// A click at `p`, in window coordinates with the origin at the bottom left. The events go through the
    /// window's own hit testing, so a covered or disabled button gets nothing.
    /// It ends when what the click changed is laid out, so the next frame read from `recorder` is where it stays.
    static func click(_ w: NSWindow, at p: NSPoint, recorder: FrameRecorder) async throws {
        let down = try event(.leftMouseDown, w, p), up = try event(.leftMouseUp, w, p)
        var open = true
        CFRunLoopPerformBlock(CFRunLoopGetMain(), RunLoop.Mode.eventTracking.rawValue as CFString) {
            MainActor.assumeIsolated {
                guard open else { return }
                open = false
                NSApplication.shared.postEvent(up, atStart: true)
            }
        }
        w.sendEvent(down)
        if open { w.sendEvent(up) }
        open = false
        try await Task.sleep(for: .milliseconds(100))
        try await settle(w, recorder)
    }

    private static func event(_ type: NSEvent.EventType, _ w: NSWindow, _ p: NSPoint) throws -> NSEvent {
        try #require(NSEvent.mouseEvent(with: type, location: p, modifierFlags: [],
                                        timestamp: ProcessInfo.processInfo.systemUptime,
                                        windowNumber: w.windowNumber, context: nil, eventNumber: 0,
                                        clickCount: 1, pressure: type == .leftMouseDown ? 1 : 0))
    }
}

extension View {
    /// Records where the controls are, and lets nothing move. A dialog grows in from 96 percent of its size, and an
    /// off-screen window on a busy Mac may draw the next step of that long after any pause a test makes. A frame
    /// read in between is not where the control comes to rest. Without motion every frame is the last one at once.
    /// `moves` is for a test that needs the animations.
    func recordingStill(_ recorder: FrameRecorder, moves: Bool = false) -> some View {
        environment(\.frameRecorder, recorder).transaction {
            if !moves { $0.animation = nil; $0.disablesAnimations = true }
        }
    }
}

/// Waits until the recorded frames stop changing: what a click or a new window sets off is laid out. A view that
/// never comes to rest is not waited for.
@MainActor
func settle(_ w: NSWindow, _ recorder: FrameRecorder) async throws {
    let end = ContinuousClock.now + .seconds(3)
    var last = recorder.frames, same = 0
    while same < 5 && ContinuousClock.now < end {
        try await Task.sleep(for: .milliseconds(20))
        w.contentView?.layoutSubtreeIfNeeded()
        if recorder.frames == last { same += 1 } else { same = 0; last = recorder.frames }
    }
}

/// A model whose confirmation works only after it has been on screen for a moment.
@MainActor
protocol ArmedByTime: AnyObject {
    var armingTick: Int { get }
    func refreshArming()
}
extension ModuleModel: ArmedByTime {}
extension FilesModel: ArmedByTime {}
extension OverviewModel: ArmedByTime {}
extension StartupModel: ArmedByTime {}

/// Lets the arming time of a confirmation pass. The view looks at the clock once, half a second of real time after
/// it appears, but the clock of a test moves by hand. On a busy Mac that look can come before the clock has moved,
/// and the button then stays off for good. So this waits for the view's own look, and then has the view look again.
@MainActor
func arm(_ clock: TestClock, _ model: some ArmedByTime) async throws {
    clock.advance(1)
    try await waitUntil("the view to look at the clock") { model.armingTick > 0 }
    model.refreshArming()
    try await Task.sleep(for: .milliseconds(300))
}
