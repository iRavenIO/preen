import Foundation
import Observation

/// Where a preference of this app is kept. The app uses its own defaults;
/// a test uses a store in memory and never reads the real defaults.
public protocol PreferenceStore: AnyObject, Sendable {
    func bool(forKey key: String) -> Bool
    func set(_ value: Bool, forKey key: String)
    /// A text setting, such as the appearance of the window. A store that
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
    /// The one key under which the project folders of the agent check are kept, as a JSON list.
    public static let agentProjectsKey = "agentProjects"

    /// The folders the agent check also searches: full paths, at most 50, none twice.
    public private(set) var agentProjects: [String] {
        didSet {
            let text = (try? JSONEncoder().encode(agentProjects)).map { String(decoding: $0, as: UTF8.self) }
            store.set(agentProjects.isEmpty ? nil : text, forKey: Self.agentProjectsKey)
        }
    }

    /// False when the folder is not a full path, is already listed or the list is full.
    @discardableResult
    public func addAgentProject(_ path: String) -> Bool {
        let next = Self.cleanProjects(agentProjects + [path])
        guard next.count > agentProjects.count else { return false }
        agentProjects = next
        return true
    }

    public func dropAgentProject(_ path: String) { agentProjects.removeAll { $0 == path } }

    private static func cleanProjects(_ list: [String]) -> [String] {
        var out: [String] = []
        for p in list where p.hasPrefix("/") && !out.contains(p) && out.count < AgentsLimits.projects { out.append(p) }
        return out
    }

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

    public static let sizeCheckBytesKey = "sizeCheckBytes"
    public static let sizeCheckAtKey = "sizeCheckAt"

    /// What the last scheduled Cleanup size check found as safe to clean, and when. Nil until a check ran and
    /// after a clean.
    public private(set) var sizeCheck: (bytes: Int64, at: Date)?

    public func storeSizeCheck(bytes: Int64, at: Date) {
        sizeCheck = (bytes, at)
        store.set(String(bytes), forKey: Self.sizeCheckBytesKey)
        store.set(String(at.timeIntervalSince1970), forKey: Self.sizeCheckAtKey)
    }

    public func clearSizeCheck() {
        sizeCheck = nil
        store.set(nil as String?, forKey: Self.sizeCheckBytesKey)
        store.set(nil as String?, forKey: Self.sizeCheckAtKey)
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

    /// The figure beside the menu bar drawing. None until the person chooses one.
    public var menuBarFigure: MenuBarFigure {
        didSet { if menuBarFigure != oldValue { store.set(menuBarFigure.rawValue, forKey: MenuBarFigure.key) } }
    }

    /// The one key under which the first-run setup is kept as closed.
    public static let setupDoneKey = "setupDone"

    /// True once the person closed the first-run setup. It is not shown again by itself.
    public var setupDone: Bool {
        didSet { if setupDone != oldValue { store.set(setupDone, forKey: Self.setupDoneKey) } }
    }

    /// The one key under which the version of the finished setup is kept.
    public static let setupVersionKey = "setupVersion"

    /// The version of the setup the person closed last; 0 when none was kept.
    public var setupVersion: Int {
        didSet { if setupVersion != oldValue { store.set(String(setupVersion), forKey: Self.setupVersionKey) } }
    }

    /// The one key under which the steps the person left out are kept, as a JSON list.
    public static let setupSkippedKey = "setupSkipped"

    /// The steps of the setup the person left out. "Show Setup Again" empties it.
    public var setupSkipped: Set<SetupStep> {
        didSet {
            guard setupSkipped != oldValue else { return }
            let data = try? JSONEncoder().encode(setupSkipped.map(\.rawValue).sorted())
            store.set(data.map { String(decoding: $0, as: UTF8.self) }, forKey: Self.setupSkippedKey)
        }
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

    /// The one key under which Map or List of the folder sizes is kept.
    public static let sizesViewKey = "filesSizesView"

    /// Map or list above the folder sizes.
    public var sizesView: SizesView {
        didSet { if sizesView != oldValue { store.set(sizesView == .map ? nil : sizesView.rawValue, forKey: Self.sizesViewKey) } }
    }

    /// The one key under which the firewall's Ask choices are kept, as one JSON string.
    public static let firewallAskKey = "firewallAsk"

    /// The firewall's Ask choices. Unreadable JSON reads as no choice at all.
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

    /// The last time each maintenance task was done, one date for each.
    public private(set) var maintenanceRuns: [MaintenanceTask: Date] = [:]

    public static func maintenanceKey(_ task: MaintenanceTask) -> String { "maintenanceLast.\(task.rawValue)" }

    public func noteMaintenanceRun(_ task: MaintenanceTask, at: Date) {
        maintenanceRuns[task] = at
        store.set(String(at.timeIntervalSince1970), forKey: Self.maintenanceKey(task))
    }

    @ObservationIgnored let store: any PreferenceStore

    public init(store: any PreferenceStore) {
        self.store = store
        let saved = store.string(forKey: Self.agentProjectsKey)
            .flatMap { try? JSONDecoder().decode([String].self, from: Data($0.utf8)) }
        agentProjects = Self.cleanProjects(saved ?? [])
        developerMode = store.bool(forKey: Self.developerModeKey)
        showHostNames = store.object(forKey: Self.showHostNamesKey) as? Bool ?? true
        if let b = store.string(forKey: Self.sizeCheckBytesKey).flatMap({ Int64($0) }),
           let t = store.string(forKey: Self.sizeCheckAtKey).flatMap({ Double($0) }) {
            sizeCheck = (b, Date(timeIntervalSince1970: t))
        }
        maintenanceRuns = Dictionary(uniqueKeysWithValues: MaintenanceTask.allCases.compactMap { task in
            store.string(forKey: Self.maintenanceKey(task)).flatMap { Double($0) }
                .map { (task, Date(timeIntervalSince1970: $0)) }
        })
        showInMenuBar = !store.bool(forKey: Self.menuBarHiddenKey)
        menuBarFigure = MenuBarFigure(stored: store.string(forKey: MenuBarFigure.key))
        setupDone = store.bool(forKey: Self.setupDoneKey)
        setupVersion = store.string(forKey: Self.setupVersionKey).flatMap(Int.init) ?? 0
        setupSkipped = Set((store.string(forKey: Self.setupSkippedKey)
            .flatMap { try? JSONDecoder().decode([String].self, from: Data($0.utf8)) } ?? []).compactMap(SetupStep.init))
        loginLaunchOffered = store.bool(forKey: Self.loginLaunchOfferedKey)
        appearance = store.string(forKey: Self.appearanceKey).flatMap(Appearance.init(rawValue:)) ?? .system
        sizesView = store.string(forKey: Self.sizesViewKey).flatMap(SizesView.init(rawValue:)) ?? .map
        firewallAsk = Self.readAsk(store.string(forKey: Self.firewallAskKey))
    }

    /// Settings kept in memory, with developer mode off. This is what a model gets when it is given none.
    public convenience init() { self.init(store: MemoryPreferenceStore()) }
}
