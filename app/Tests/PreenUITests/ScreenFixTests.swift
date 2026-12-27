import AppKit
import Testing
@testable import PreenUI

// Corrections of the screens that a test can reach without a window on screen.

@MainActor
struct ScreenFixTests {
    private func press(_ code: UInt16, on view: NSView) throws {
        let event = try #require(NSEvent.keyEvent(with: .keyDown, location: .zero, modifierFlags: [], timestamp: 0,
                                                  windowNumber: 0, context: nil, characters: "\r",
                                                  charactersIgnoringModifiers: "\r", isARepeat: false, keyCode: code))
        view.keyDown(with: event)
    }

    /// `.disabled` does not stop an AppKit first responder, so the list itself must ignore the keys.
    @Test func aDisabledListTakesNoKey() throws {
        let view = KeyCatcher.Catcher()
        var keys: [AgentKey] = []
        view.onKey = { keys.append($0) }
        try press(36, on: view)
        #expect(keys == [.enter] && view.acceptsFirstResponder)
        view.enabled = false
        try press(36, on: view)
        #expect(keys == [.enter] && !view.acceptsFirstResponder)
    }

    @Test func thePageSaysPreenSelectedOnlyWhenItDid() {
        let mine = ResultsView.lead(total: 100, items: 2, groups: 1, selected: 1, privacy: false, canClean: true)
        let theirs = ResultsView.lead(total: 100, items: 2, groups: 1, selected: 1, privacy: false, canClean: true,
                                      byPreen: false)
        #expect(mine.contains("Preen selected what is safe to clean."))
        #expect(!theirs.contains("Preen selected") && theirs.contains("Look at the list before you clean."))
    }
}
