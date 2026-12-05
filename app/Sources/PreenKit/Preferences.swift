import Foundation
import Observation

/// Where a preference of this app is kept. The app uses its own defaults;
/// a test uses a store in memory and never reads the real defaults.
public protocol PreferenceStore: AnyObject, Sendable {
    func bool(forKey key: String) -> Bool
    func set(_ value: Bool, forKey key: String)
    /// A text setting, such as the screen the window last showed. A store that
    /// keeps none reads nil and ignores a write.
    func string(forKey key: String) -> String?
    func set(_ value: String?, forKey key: String)
    /// The value kept under `key`, or nil when none was ever set. A setting that is on by default reads it.
    func object(forKey key: String) -> Any?
}

extension PreferenceStore {
    public func object(forKey key: String) -> Any? { nil }
    public func string(forKey key: String) -> String? { nil }
    public func set(_ value: String?, forKey key: String) {}
}

/// The app's own user defaults. It reads and writes the app's own preferences and nothing else.
public final class DefaultsPreferenceStore: PreferenceStore, @unchecked Sendable {
    private let defaults: UserDefaults
    public init(_ defaults: UserDefaults = .standard) { self.defaults = defaults }
    public func bool(forKey key: String) -> Bool { defaults.bool(forKey: key) }
    public func set(_ value: Bool, forKey key: String) { defaults.set(value, forKey: key) }
    public func object(forKey key: String) -> Any? { defaults.object(forKey: key) }
    public func string(forKey key: String) -> String? { defaults.string(forKey: key) }
    public func set(_ value: String?, forKey key: String) {
        if let value { defaults.set(value, forKey: key) } else { defaults.removeObject(forKey: key) }
    }
}

/// A store that lives in memory only.
public final class MemoryPreferenceStore: PreferenceStore, @unchecked Sendable {
    private let lock = NSLock()
    private var values: [String: Bool]
    private var texts: [String: String] = [:]
    public init(_ values: [String: Bool] = [:]) { self.values = values }
    public func bool(forKey key: String) -> Bool { lock.withLock { values[key] ?? false } }
    public func set(_ value: Bool, forKey key: String) { lock.withLock { values[key] = value } }
    public func object(forKey key: String) -> Any? {
        lock.withLock { () -> Any? in if let b = values[key] { b } else { texts[key] } }
    }
    public func string(forKey key: String) -> String? { lock.withLock { texts[key] } }
    public func set(_ value: String?, forKey key: String) { lock.withLock { texts[key] = value } }
}

/// The settings of the window. Developer mode is off until the person turns it on.
@MainActor
@Observable
public final class Preferences {
    /// The one key under which developer mode is kept.
    public static let developerModeKey = "developerMode"

    /// The settings of the real app, kept in its own user defaults.
    public static let standard = Preferences(store: DefaultsPreferenceStore())

    /// Shows the Dry run switch. A dry run makes every check and removes nothing.
    public var developerMode: Bool {
        didSet {
            guard developerMode != oldValue else { return }
            store.set(developerMode, forKey: Self.developerModeKey)
            for o in observers.values { o() }
        }
    }

    /// The one key under which the host names setting is kept.
    public static let showHostNamesKey = "showHostNames"

    /// Lets the helper read the names of the sites apps connect to, for the Network screen. On until the
    /// person turns it off. The next list of the Network screen uses the new value.
    public var showHostNames: Bool {
        didSet {
            guard showHostNames != oldValue else { return }
            store.set(showHostNames, forKey: Self.showHostNamesKey)
        }
    }

    /// The one key under which the last screen is kept.
    public static let lastScreenKey = "lastScreen"

    /// The sidebar screen the window showed last, so the next launch opens on it.
    public var lastScreen: String? {
        didSet { if lastScreen != oldValue { store.set(lastScreen, forKey: Self.lastScreenKey) } }
    }

    /// The one key under which the menu bar item is kept. It stores the
    /// opposite of the setting, so a store that holds nothing means "shown":
    /// the item is on until the person turns it off.
    public static let menuBarHiddenKey = "menuBarItemHidden"

    /// Shows Preen's item in the menu bar. On by default. With it on, closing
    /// the window leaves Preen running in the menu bar; with it off, closing
    /// the last window quits, as before.
    public var showInMenuBar: Bool {
        didSet { if showInMenuBar != oldValue { store.set(!showInMenuBar, forKey: Self.menuBarHiddenKey) } }
    }

    /// The one key under which the first-run setup is kept as closed.
    public static let setupDoneKey = "setupDone"

    /// True once the person closed the first-run setup. It is not shown again by itself.
    public var setupDone: Bool {
        didSet { if setupDone != oldValue { store.set(setupDone, forKey: Self.setupDoneKey) } }
    }

    /// The one key under which the first turning on of opening at login is kept.
    public static let loginLaunchOfferedKey = "loginLaunchOffered"

    /// True once Preen turned on opening at login by itself. It does so only once.
    public var loginLaunchOffered: Bool {
        didSet { if loginLaunchOffered != oldValue { store.set(loginLaunchOffered, forKey: Self.loginLaunchOfferedKey) } }
    }

    /// The one key under which the window's appearance is kept.
    public static let appearanceKey = "appearance"

    /// The window's appearance: follow the system, or always light or dark.
    public enum Appearance: String, CaseIterable, Sendable {
        case system, light, dark
    }

    /// Light or dark. Follows the system until the person picks one in Settings.
    public var appearance: Appearance {
        didSet { if appearance != oldValue { store.set(appearance == .system ? nil : appearance.rawValue, forKey: Self.appearanceKey) } }
    }

    /// The one key under which the firewall's Ask choices are kept, as one JSON string.
    public static let firewallAskKey = "firewallAsk"

    /// The firewall's Ask choices (design 22). Unreadable JSON reads as no choice at all.
    public var firewallAsk: FirewallAskSettings {
        didSet {
            guard firewallAsk != oldValue else { return }
            let data = try? JSONEncoder().encode(firewallAsk)
            store.set(data.map { String(decoding: $0, as: UTF8.self) }, forKey: Self.firewallAskKey)
            // Its own observers: the developer mode observers close confirmations, which Ask must not do.
            for o in askObservers.values { o() }
        }
    }

    static func readAsk(_ text: String?) -> FirewallAskSettings {
        guard let text, let s = try? JSONDecoder().decode(FirewallAskSettings.self, from: Data(text.utf8)) else {
            return FirewallAskSettings()
        }
        return s
    }

    @ObservationIgnored private var observers: [UUID: @MainActor () -> Void] = [:]

    /// Calls `change` at once, on the main actor, whenever developer mode changes.
    /// The returned id stops it with `removeObserver`.
    @discardableResult
    public func addObserver(_ change: @escaping @MainActor () -> Void) -> UUID {
        let id = UUID()
        observers[id] = change
        return id
    }

    public func removeObserver(_ id: UUID) { observers[id] = nil; askObservers[id] = nil }

    @ObservationIgnored private var askObservers: [UUID: @MainActor () -> Void] = [:]

    /// Calls `change` at once, on the main actor, whenever the firewall's Ask choices change.
    /// The returned id stops it with `removeObserver`.
    @discardableResult
    public func addAskObserver(_ change: @escaping @MainActor () -> Void) -> UUID {
        let id = UUID()
        askObservers[id] = change
        return id
    }

    @ObservationIgnored private let store: any PreferenceStore

    public init(store: any PreferenceStore) {
        self.store = store
        developerMode = store.bool(forKey: Self.developerModeKey)
        showHostNames = store.object(forKey: Self.showHostNamesKey) as? Bool ?? true
        lastScreen = store.string(forKey: Self.lastScreenKey)
        showInMenuBar = !store.bool(forKey: Self.menuBarHiddenKey)
        setupDone = store.bool(forKey: Self.setupDoneKey)
        loginLaunchOffered = store.bool(forKey: Self.loginLaunchOfferedKey)
        appearance = store.string(forKey: Self.appearanceKey).flatMap(Appearance.init(rawValue:)) ?? .system
        firewallAsk = Self.readAsk(store.string(forKey: Self.firewallAskKey))
    }

    /// Settings kept in memory, with developer mode off. This is what a model gets when it is given none.
    public convenience init() { self.init(store: MemoryPreferenceStore()) }
}
