import AppKit
import SwiftUI

/// Asks for the person's attention when Preen is waiting for an answer and is
/// not the app in front: the Dock icon bounces. It changes nothing on the Mac
/// and runs nothing. The call is made once per question, and a test puts its
/// own recorder in the environment, so a test never bounces a real Dock icon.
struct Attention {
    /// True when Preen is the app in front.
    var isActive: () -> Bool
    /// The Dock bounce.
    var request: () -> Void

    /// Bounces the Dock icon once, and only when Preen is not in front.
    func askIfInBackground() {
        if !isActive() { request() }
    }

    /// The real one. The view calls it on the main thread.
    static var system: Attention {
        Attention(isActive: { MainActor.assumeIsolated { NSApp.isActive } },
                  request: { MainActor.assumeIsolated { _ = NSApp.requestUserAttention(.criticalRequest) } })
    }
}

private struct AttentionKey: EnvironmentKey {
    static var defaultValue: Attention { Attention.system }
}

extension EnvironmentValues {
    var attention: Attention {
        get { self[AttentionKey.self] }
        set { self[AttentionKey.self] = newValue }
    }
}
