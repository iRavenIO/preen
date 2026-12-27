import AppKit
import SwiftUI

/// The keys a list or a strip of marks reads.
enum AgentKey: Equatable {
    case left, right, up, down, enter

    init?(_ event: NSEvent) {
        guard event.modifierFlags.intersection([.command, .control, .option]).isEmpty else { return nil }
        switch event.keyCode {
        case 123: self = .left
        case 124: self = .right
        case 125: self = .down
        case 126: self = .up
        case 36, 76: self = .enter
        default: return nil
        }
    }
}

/// A view that only takes the keyboard. A SwiftUI list of rows gets no arrow keys without it.
struct KeyCatcher: NSViewRepresentable {
    /// Takes the keyboard again when this changes.
    var focusToken: Int
    var onKey: @MainActor (AgentKey) -> Void
    var onFocus: @MainActor (Bool) -> Void = { _ in }

    final class Catcher: NSView {
        var onKey: @MainActor (AgentKey) -> Void = { _ in }
        var onFocus: @MainActor (Bool) -> Void = { _ in }
        var token = -1
        /// False under a question or a sheet: `.disabled` does not stop an AppKit first responder.
        var enabled = true

        override var acceptsFirstResponder: Bool { enabled }
        override func hitTest(_ point: NSPoint) -> NSView? { nil }
        override func keyDown(with event: NSEvent) {
            if enabled, let key = AgentKey(event) { onKey(key) } else { super.keyDown(with: event) }
        }
        override func becomeFirstResponder() -> Bool {
            onFocus(true)
            return true
        }
        override func resignFirstResponder() -> Bool {
            onFocus(false)
            return true
        }
        /// Not from a text field that has it: typing must go on.
        func take() {
            guard let window, !(window.firstResponder is NSText) else { return }
            window.makeFirstResponder(self)
        }
        override func viewDidMoveToWindow() {
            super.viewDidMoveToWindow()
            Task { @MainActor [weak self] in self?.take() }
        }
    }

    func makeNSView(context: Context) -> Catcher { Catcher() }

    func updateNSView(_ view: Catcher, context: Context) {
        view.onKey = onKey
        view.enabled = context.environment.isEnabled
        view.onFocus = onFocus
        guard view.token != focusToken else { return }
        view.token = focusToken
        Task { @MainActor [weak view] in view?.take() }
    }
}
