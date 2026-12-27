import Foundation

/// Whether the Mac is awake with its screen unlocked. The menu bar's readings wait while it is not.
public protocol SystemStateSource: AnyObject, Sendable {
    /// True while the Mac is awake and the screen is unlocked.
    var isAwake: Bool { get }
    /// Calls `handler` with the new value each time `isAwake` changes.
    func onChange(_ handler: @escaping @Sendable (Bool) -> Void)
}

public enum SystemAwake {
    /// Awake and unlocked only when the Mac is not asleep, the screens are on and the screen is not locked.
    public static func awake(sleeping: Bool, screensOff: Bool, locked: Bool) -> Bool {
        !sleeping && !screensOff && !locked
    }
}

/// A source whose state a test sets. `set` calls the handlers when the value changes.
public final class FixedSystemState: SystemStateSource, @unchecked Sendable {
    private let lock = NSLock()
    private var awake: Bool
    private var handlers: [@Sendable (Bool) -> Void] = []

    public init(_ awake: Bool = true) { self.awake = awake }

    public var isAwake: Bool { lock.withLock { awake } }

    public func onChange(_ handler: @escaping @Sendable (Bool) -> Void) {
        lock.withLock { handlers.append(handler) }
    }

    public func set(_ value: Bool) {
        let calls: [@Sendable (Bool) -> Void]? = lock.withLock {
            guard awake != value else { return nil }
            awake = value
            return handlers
        }
        calls?.forEach { $0(value) }
    }
}
