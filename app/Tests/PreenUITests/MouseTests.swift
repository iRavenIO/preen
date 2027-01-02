import AppKit
import SwiftUI
import Testing
@testable import PreenUI

/// The click every other click test relies on: it arrives when two windows are clicked at the same time, and it
/// does not arrive at a button that is covered or disabled. A control that waits for the mouse up gets it.
@Suite(.serialized) @MainActor
struct MouseTests {
    enum Look: CaseIterable { case plain, covered, disabled }
    private final class Count { var clicks = 0 }

    private func window(_ look: Look, _ count: Count) -> NSWindow {
        _ = NSApplication.shared
        let size = NSSize(width: 300, height: 200)
        let w = NSWindow(contentRect: NSRect(origin: NSPoint(x: -20_000, y: -20_000), size: size),
                         styleMask: [.borderless], backing: .buffered, defer: false)
        w.isReleasedWhenClosed = false
        w.contentView = NSHostingView(rootView: ZStack {
            Button { count.clicks += 1 } label: { Color.blue.frame(width: 100, height: 40) }
                .buttonStyle(.plain).disabled(look == .disabled)
            if look == .covered { Color.red.contentShape(Rectangle()).onTapGesture {} }
        }.frame(width: size.width, height: size.height))
        w.orderFrontRegardless()
        w.contentView?.layoutSubtreeIfNeeded()
        return w
    }

    @Test(arguments: Look.allCases) func twoWindowsClickedAtTheSameTime(look: Look) async throws {
        let one = Count(), two = Count()
        let a = window(look, one), b = window(.plain, two)
        defer { a.close(); b.close() }
        try await Task.sleep(for: .milliseconds(300))
        let centre = NSPoint(x: 150, y: 100)
        async let first: Void = Mouse.click(a, at: centre, recorder: FrameRecorder())
        async let second: Void = Mouse.click(b, at: centre, recorder: FrameRecorder())
        _ = try await (first, second)
        try await waitUntil("the click in the other window") { two.clicks == 1 }
        #expect(one.clicks == (look == .plain ? 1 : 0) && two.clicks == 1)
    }

    /// Waits for the mouse up inside its mouse down, as the text view of macOS 26 does, but not for ever.
    private final class Waiting: NSView {
        var ups = 0, late = 0
        override func mouseDown(with event: NSEvent) {
            if window?.nextEvent(matching: .leftMouseUp, until: Date(timeIntervalSinceNow: 2), inMode: .eventTracking,
                                 dequeue: true) != nil { ups += 1 }
        }
        override func mouseUp(with event: NSEvent) { late += 1 }
    }

    @Test func aControlThatWaitsForTheMouseUpGetsItOnce() async throws {
        let w = window(.plain, Count())
        defer { w.close() }
        let view = Waiting()
        w.contentView = view
        try await Mouse.click(w, at: NSPoint(x: 150, y: 100), recorder: FrameRecorder())
        #expect(view.ups == 1 && view.late == 0)
    }
}
