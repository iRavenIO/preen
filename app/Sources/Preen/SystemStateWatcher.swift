import AppKit
import CoreGraphics
import Foundation
import PreenKit

/// The real source: sleep and wake, screens off and on, and the lock screen. Each state is its own flag, and
/// the Mac counts as awake only when none of the three holds.
final class SystemStateWatcher: SystemStateSource, @unchecked Sendable {
    private let lock = NSLock()
    private var sleeping = false
    private var screensOff = false
    private var locked = false
    private var handlers: [@Sendable (Bool) -> Void] = []
    private var tokens: [(NotificationCenter, NSObjectProtocol)] = []

    init() {
        let ws = NSWorkspace.shared.notificationCenter
        watch(ws, NSWorkspace.willSleepNotification) { $0.sleeping = true }
        watch(ws, NSWorkspace.didWakeNotification) { $0.sleeping = false }
        watch(ws, NSWorkspace.screensDidSleepNotification) { $0.screensOff = true }
        watch(ws, NSWorkspace.screensDidWakeNotification) { $0.screensOff = false }
        // Any program can post these, so they are only a reason to look.
        let dist = DistributedNotificationCenter.default()
        for name in ["com.apple.screenIsLocked", "com.apple.screenIsUnlocked"] {
            watch(dist, Notification.Name(name)) { watcher in
                watcher.locked = Self.screenLocked()
                // The notification can come before the state changes.
                DispatchQueue.global().asyncAfter(deadline: .now() + 1) { [weak watcher] in
                    watcher?.apply { $0.locked = Self.screenLocked() }
                }
            }
        }
        locked = Self.screenLocked()
    }

    private static func screenLocked() -> Bool {
        let session = CGSessionCopyCurrentDictionary() as? [String: Any]
        return session?["CGSSessionScreenIsLocked"] as? Bool ?? false
    }

    deinit { tokens.forEach { $0.0.removeObserver($0.1) } }

    var isAwake: Bool { lock.withLock { current } }

    func onChange(_ handler: @escaping @Sendable (Bool) -> Void) {
        lock.withLock { handlers.append(handler) }
    }

    private var current: Bool { SystemAwake.awake(sleeping: sleeping, screensOff: screensOff, locked: locked) }

    private func watch(_ center: NotificationCenter, _ name: Notification.Name,
                       _ change: @escaping @Sendable (SystemStateWatcher) -> Void) {
        let token = center.addObserver(forName: name, object: nil, queue: nil) { [weak self] _ in
            self?.apply(change)
        }
        tokens.append((center, token))
    }

    private func apply(_ change: (SystemStateWatcher) -> Void) {
        let result: (Bool, [@Sendable (Bool) -> Void])? = lock.withLock {
            let before = current
            change(self)
            let after = current
            return before == after ? nil : (after, handlers)
        }
        if let (value, calls) = result { calls.forEach { $0(value) } }
    }
}
