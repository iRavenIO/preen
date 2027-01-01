import Foundation

// Wire models of the Overview (core/serve/overview.go and core/overview).
// Decoding tolerates unknown fields and missing optional ones, as the other
// models do. The engine sends no job arguments and no environment, so there
// is no field for them here.

extension KeyedDecodingContainer {
    fileprivate func value<T: Decodable>(_ key: Key, _ fallback: T) throws -> T {
        try decodeIfPresent(T.self, forKey: key) ?? fallback
    }
}

/// The capability that says the engine runs the Overview.
public let overviewCapability = "overview"
/// The capability an engine lists when its Overview scan takes `only` and `base`: some steps again, the rest kept.
public let overviewOnlyCapability = "overview-only"

/// An item count and the size on disk of those items.
public struct OverviewCount: Codable, Sendable, Equatable {
    public var items: Int
    public var size: Int64
    public init(items: Int = 0, size: Int64 = 0) { self.items = items; self.size = size }
    enum CodingKeys: String, CodingKey { case items, size }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        items = try c.value(.items, 0)
        size = try c.value(.size, 0)
    }
}

// MARK: Steps

/// The states of a step.
public enum OverviewStepState: String, Sendable, Equatable, CaseIterable {
    case waiting, running, done, failed, timedOut = "timed-out", skipped, busy, cancelled
    /// A state this app does not know (a later engine). It is not shown as a failure.
    case unrecognised

    /// True for a state that ends a step.
    public var isEnded: Bool { self != .waiting && self != .running }
}

/// What a storage step found.
public struct OverviewStorageFigures: Codable, Sendable, Equatable {
    public var ready: OverviewCount
    public var look: OverviewCount
    public var blocked: OverviewCount
    public var unreadable: OverviewCount
    public var unremovable: OverviewCount
    public var noAccessGroups: Int
    public init(ready: OverviewCount = .init(), look: OverviewCount = .init(), blocked: OverviewCount = .init(),
                unreadable: OverviewCount = .init(), unremovable: OverviewCount = .init(), noAccessGroups: Int = 0) {
        self.ready = ready; self.look = look; self.blocked = blocked; self.unreadable = unreadable
        self.unremovable = unremovable; self.noAccessGroups = noAccessGroups
    }
    enum CodingKeys: String, CodingKey {
        case ready, look, blocked, unreadable, unremovable, noAccessGroups = "no_access_groups"
    }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        ready = try c.value(.ready, OverviewCount())
        look = try c.value(.look, OverviewCount())
        blocked = try c.value(.blocked, OverviewCount())
        unreadable = try c.value(.unreadable, OverviewCount())
        unremovable = try c.value(.unremovable, OverviewCount())
        noAccessGroups = try c.value(.noAccessGroups, 0)
    }
}

public struct OverviewAppsFigures: Codable, Sendable, Equatable {
    public var installed: Int
    public var unused: OverviewCount
    public var noDate: Int
    public var leftovers: OverviewCount
    public var indexIncomplete: String
    public init(installed: Int = 0, unused: OverviewCount = .init(), noDate: Int = 0,
                leftovers: OverviewCount = .init(), indexIncomplete: String = "") {
        self.installed = installed; self.unused = unused; self.noDate = noDate
        self.leftovers = leftovers; self.indexIncomplete = indexIncomplete
    }
    enum CodingKeys: String, CodingKey {
        case installed, unused, noDate = "no_date", leftovers, indexIncomplete = "index_incomplete"
    }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        installed = try c.value(.installed, 0)
        unused = try c.value(.unused, OverviewCount())
        noDate = try c.value(.noDate, 0)
        leftovers = try c.value(.leftovers, OverviewCount())
        indexIncomplete = try c.value(.indexIncomplete, "")
    }
}

public struct OverviewMemoryFigures: Codable, Sendable, Equatable {
    public var pressure: String
    public var estimate: UInt64
    public var apps: Int
    public var unread: Int
    public init(pressure: String = "", estimate: UInt64 = 0, apps: Int = 0, unread: Int = 0) {
        self.pressure = pressure; self.estimate = estimate; self.apps = apps; self.unread = unread
    }
    enum CodingKeys: String, CodingKey { case pressure, estimate, apps, unread }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        pressure = try c.value(.pressure, "")
        estimate = try c.value(.estimate, 0)
        apps = try c.value(.apps, 0)
        unread = try c.value(.unread, 0)
    }
}

public struct OverviewStartupFigures: Codable, Sendable, Equatable {
    public var rows: Int
    public var on: Int
    public var broken: Int
    public var actionable: Int
    public var removable: Int
    public init(rows: Int = 0, on: Int = 0, broken: Int = 0, actionable: Int = 0, removable: Int = 0) {
        self.rows = rows; self.on = on; self.broken = broken; self.actionable = actionable; self.removable = removable
    }
    enum CodingKeys: String, CodingKey { case rows, on, broken, actionable, removable }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        rows = try c.value(.rows, 0)
        on = try c.value(.on, 0)
        broken = try c.value(.broken, 0)
        actionable = try c.value(.actionable, 0)
        removable = try c.value(.removable, 0)
    }
}

/// The figures on a step's result line. Exactly one part is set, by the kind
/// of step. The window words them; it never computes them.
public struct OverviewStepFigures: Codable, Sendable, Equatable {
    public var storage: OverviewStorageFigures?
    public var apps: OverviewAppsFigures?
    public var memory: OverviewMemoryFigures?
    public var startup: OverviewStartupFigures?
    public init(storage: OverviewStorageFigures? = nil, apps: OverviewAppsFigures? = nil,
                memory: OverviewMemoryFigures? = nil, startup: OverviewStartupFigures? = nil) {
        self.storage = storage; self.apps = apps; self.memory = memory; self.startup = startup
    }
    enum CodingKeys: String, CodingKey { case storage, apps, memory, startup }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        storage = try c.decodeIfPresent(OverviewStorageFigures.self, forKey: .storage)
        apps = try c.decodeIfPresent(OverviewAppsFigures.self, forKey: .apps)
        memory = try c.decodeIfPresent(OverviewMemoryFigures.self, forKey: .memory)
        startup = try c.decodeIfPresent(OverviewStartupFigures.self, forKey: .startup)
    }
}

/// A step as the stream and the final record of the scan report it.
public struct StepBody: Codable, Sendable, Equatable {
    public var step: String
    public var title: String
    /// From 1.
    public var index: Int
    public var count: Int
    /// The engine's word for the state; `stepState` is the typed form.
    public var state: String
    /// RFC 3339 text, or nil.
    public var started: String?
    public var ended: String?
    public var figures: OverviewStepFigures?
    public var error: ErrorBody?

    public var stepState: OverviewStepState? { OverviewStepState(rawValue: state) }

    public init(step: String, title: String = "", index: Int = 0, count: Int = 0, state: String = "waiting",
                started: String? = nil, ended: String? = nil, figures: OverviewStepFigures? = nil,
                error: ErrorBody? = nil) {
        self.step = step; self.title = title; self.index = index; self.count = count; self.state = state
        self.started = started; self.ended = ended; self.figures = figures; self.error = error
    }
    enum CodingKeys: String, CodingKey { case step, title, index, count, state, started, ended, figures, error }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        step = try c.value(.step, "")
        title = try c.value(.title, "")
        index = try c.value(.index, 0)
        count = try c.value(.count, 0)
        state = try c.value(.state, "")
        started = try c.decodeIfPresent(String.self, forKey: .started)
        ended = try c.decodeIfPresent(String.self, forKey: .ended)
        figures = try c.decodeIfPresent(OverviewStepFigures.self, forKey: .figures)
        error = try c.decodeIfPresent(ErrorBody.self, forKey: .error)
    }
}

/// The `step` event: sent when a step is announced (waiting), when it starts
/// (running) and when it ends. Not terminal.
public struct StepEvent: Codable, Sendable, Equatable {
    public var requestID: String
    public var body: StepBody
    public init(requestID: String, body: StepBody) { self.requestID = requestID; self.body = body }
    enum CodingKeys: String, CodingKey { case requestID = "request_id" }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        requestID = try c.value(.requestID, "")
        body = try StepBody(from: decoder)
    }
    public func encode(to encoder: Encoder) throws {
        var c = encoder.container(keyedBy: CodingKeys.self)
        try c.encode(requestID, forKey: .requestID)
        try body.encode(to: encoder)
    }
}

// MARK: The summary

/// The constants the summary was made with.
public struct OverviewRules: Codable, Sendable, Equatable {
    public var unusedMonths: Int
    public var unusedMinSize: Int64
    public var appsShown: Int
    public var memoryMinShare: Double
    public var memoryHeavyShare: Double
    public var memoryShown: Int
    public var startupShown: Int
    public init(unusedMonths: Int = 6, unusedMinSize: Int64 = 50_000_000, appsShown: Int = 10,
                memoryMinShare: Double = 0.10, memoryHeavyShare: Double = 0.20, memoryShown: Int = 5,
                startupShown: Int = 5) {
        self.unusedMonths = unusedMonths; self.unusedMinSize = unusedMinSize; self.appsShown = appsShown
        self.memoryMinShare = memoryMinShare; self.memoryHeavyShare = memoryHeavyShare
        self.memoryShown = memoryShown; self.startupShown = startupShown
    }
    enum CodingKeys: String, CodingKey {
        case unusedMonths = "unused_months", unusedMinSize = "unused_min_size", appsShown = "apps_shown"
        case memoryMinShare = "memory_min_share", memoryHeavyShare = "memory_heavy_share"
        case memoryShown = "memory_shown", startupShown = "startup_shown"
    }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        let d = OverviewRules()
        unusedMonths = try c.value(.unusedMonths, d.unusedMonths)
        unusedMinSize = try c.value(.unusedMinSize, d.unusedMinSize)
        appsShown = try c.value(.appsShown, d.appsShown)
        memoryMinShare = try c.value(.memoryMinShare, d.memoryMinShare)
        memoryHeavyShare = try c.value(.memoryHeavyShare, d.memoryHeavyShare)
        memoryShown = try c.value(.memoryShown, d.memoryShown)
        startupShown = try c.value(.startupShown, d.startupShown)
    }
}

public struct OverviewModuleCount: Codable, Sendable, Equatable {
    public var module: String
    public var items: Int
    public var size: Int64
    public init(module: String, items: Int = 0, size: Int64 = 0) { self.module = module; self.items = items; self.size = size }
    enum CodingKeys: String, CodingKey { case module, items, size }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        module = try c.value(.module, "")
        items = try c.value(.items, 0)
        size = try c.value(.size, 0)
    }
}

public struct OverviewReady: Codable, Sendable, Equatable {
    public var items: Int
    public var size: Int64
    /// True when a size was reported by a tool and not measured.
    public var about: Bool
    public var modules: [OverviewModuleCount]
    public init(items: Int = 0, size: Int64 = 0, about: Bool = false, modules: [OverviewModuleCount] = []) {
        self.items = items; self.size = size; self.about = about; self.modules = modules
    }
    enum CodingKeys: String, CodingKey { case items, size, about, modules }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        items = try c.value(.items, 0)
        size = try c.value(.size, 0)
        about = try c.value(.about, false)
        modules = try c.value(.modules, [])
    }
}

public struct OverviewLookGroup: Codable, Sendable, Equatable {
    public var group: String
    public var module: String
    public var risk: String
    /// trash, delete, command or mixed.
    public var remove: String
    public var toTrash: Bool
    public var items: Int
    public var size: Int64
    public init(group: String, module: String = "", risk: String = "", remove: String = "", toTrash: Bool = false,
                items: Int = 0, size: Int64 = 0) {
        self.group = group; self.module = module; self.risk = risk; self.remove = remove
        self.toTrash = toTrash; self.items = items; self.size = size
    }
    enum CodingKeys: String, CodingKey { case group, module, risk, remove, toTrash = "to_trash", items, size }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        group = try c.value(.group, "")
        module = try c.value(.module, "")
        risk = try c.value(.risk, "")
        remove = try c.value(.remove, "")
        toTrash = try c.value(.toTrash, false)
        items = try c.value(.items, 0)
        size = try c.value(.size, 0)
    }
}

public struct OverviewLook: Codable, Sendable, Equatable {
    public var items: Int
    public var size: Int64
    public var about: Bool
    public var groups: [OverviewLookGroup]
    public init(items: Int = 0, size: Int64 = 0, about: Bool = false, groups: [OverviewLookGroup] = []) {
        self.items = items; self.size = size; self.about = about; self.groups = groups
    }
    enum CodingKeys: String, CodingKey { case items, size, about, groups }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        items = try c.value(.items, 0)
        size = try c.value(.size, 0)
        about = try c.value(.about, false)
        groups = try c.value(.groups, [])
    }
}

public struct OverviewBlockedBy: Codable, Sendable, Equatable {
    public var name: String
    public var items: Int
    public var size: Int64
    public init(name: String, items: Int = 0, size: Int64 = 0) { self.name = name; self.items = items; self.size = size }
    enum CodingKeys: String, CodingKey { case name, items, size }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        name = try c.value(.name, "")
        items = try c.value(.items, 0)
        size = try c.value(.size, 0)
    }
}

public struct OverviewBlocked: Codable, Sendable, Equatable {
    public var items: Int
    public var size: Int64
    /// Only apps a person quits that hold more than 0 B. The totals above hold every blocked item.
    public var by: [OverviewBlockedBy]
    /// Held by background processes of macOS, which are not named.
    public var background: OverviewCount
    /// How many running owners hold items of 0 B in all, not named in `by`.
    public var emptyOwners: Int
    public var unknownItems: Int
    public var unknownSize: Int64
    /// Left alone for a reason that has nothing to do with a running app.
    public var otherItems: Int
    public var otherSize: Int64
    public init(items: Int = 0, size: Int64 = 0, by: [OverviewBlockedBy] = [], background: OverviewCount = .init(),
                emptyOwners: Int = 0, unknownItems: Int = 0, unknownSize: Int64 = 0,
                otherItems: Int = 0, otherSize: Int64 = 0) {
        self.items = items; self.size = size; self.by = by; self.background = background
        self.emptyOwners = emptyOwners; self.unknownItems = unknownItems; self.unknownSize = unknownSize
        self.otherItems = otherItems; self.otherSize = otherSize
    }
    enum CodingKeys: String, CodingKey {
        case items, size, by, background, emptyOwners = "empty_owners", unknownItems = "unknown_items", unknownSize = "unknown_size"
        case otherItems = "other_items", otherSize = "other_size"
    }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        items = try c.value(.items, 0)
        size = try c.value(.size, 0)
        by = try c.value(.by, [])
        background = try c.value(.background, OverviewCount())
        emptyOwners = try c.value(.emptyOwners, 0)
        unknownItems = try c.value(.unknownItems, 0)
        unknownSize = try c.value(.unknownSize, 0)
        otherItems = try c.value(.otherItems, 0)
        otherSize = try c.value(.otherSize, 0)
    }
}

public struct OverviewModuleState: Codable, Sendable, Equatable {
    public var module: String
    public var state: String
    public var error: String
    public init(module: String, state: String = "", error: String = "") { self.module = module; self.state = state; self.error = error }
    enum CodingKeys: String, CodingKey { case module, state, error }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        module = try c.value(.module, "")
        state = try c.value(.state, "")
        error = try c.value(.error, "")
    }
}

public struct OverviewStorage: Codable, Sendable, Equatable {
    public var ready: OverviewReady
    public var look: OverviewLook
    public var blocked: OverviewBlocked
    public var unreadable: OverviewCount
    public var unremovable: OverviewCount
    /// The ids of groups that could not be opened for lack of permission.
    public var noAccess: [String]
    public var modules: [OverviewModuleState]
    public init(ready: OverviewReady = .init(), look: OverviewLook = .init(), blocked: OverviewBlocked = .init(),
                unreadable: OverviewCount = .init(), unremovable: OverviewCount = .init(), noAccess: [String] = [],
                modules: [OverviewModuleState] = []) {
        self.ready = ready; self.look = look; self.blocked = blocked; self.unreadable = unreadable
        self.unremovable = unremovable; self.noAccess = noAccess; self.modules = modules
    }
    enum CodingKeys: String, CodingKey {
        case ready, look, blocked, unreadable, unremovable, noAccess = "no_access", modules
    }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        ready = try c.value(.ready, OverviewReady())
        look = try c.value(.look, OverviewLook())
        blocked = try c.value(.blocked, OverviewBlocked())
        unreadable = try c.value(.unreadable, OverviewCount())
        unremovable = try c.value(.unremovable, OverviewCount())
        noAccess = try c.value(.noAccess, [])
        modules = try c.value(.modules, [])
    }
}

public struct OverviewUnusedApp: Codable, Sendable, Equatable {
    public var appKey: String
    public var name: String
    public var bundleID: String
    public var size: Int64
    /// RFC 3339 text.
    public var lastOpened: String
    public var viaFinder: Bool
    /// True for an app that root owns and that has no root part in this scan.
    public var needsHelper: Bool
    public init(appKey: String, name: String = "", bundleID: String = "", size: Int64 = 0, lastOpened: String = "",
                viaFinder: Bool = false, needsHelper: Bool = false) {
        self.needsHelper = needsHelper
        self.appKey = appKey; self.name = name; self.bundleID = bundleID; self.size = size
        self.lastOpened = lastOpened; self.viaFinder = viaFinder
    }
    enum CodingKeys: String, CodingKey {
        case appKey = "app_key", name, bundleID = "bundle_id", size, lastOpened = "last_opened", viaFinder = "via_finder", needsHelper = "needs_helper"
    }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        appKey = try c.value(.appKey, "")
        name = try c.value(.name, "")
        bundleID = try c.value(.bundleID, "")
        size = try c.value(.size, 0)
        lastOpened = try c.value(.lastOpened, "")
        viaFinder = try c.value(.viaFinder, false)
        needsHelper = try c.value(.needsHelper, false)
    }
}

public struct OverviewApps: Codable, Sendable, Equatable {
    public var state: String
    public var installed: Int
    public var unused: [OverviewUnusedApp]
    public var unusedCount: Int
    public var unusedSize: Int64
    public var noDateCount: Int
    public var leftovers: OverviewCount
    public var indexIncomplete: String
    public init(state: String = "", installed: Int = 0, unused: [OverviewUnusedApp] = [], unusedCount: Int = 0,
                unusedSize: Int64 = 0, noDateCount: Int = 0, leftovers: OverviewCount = .init(), indexIncomplete: String = "") {
        self.state = state; self.installed = installed; self.unused = unused; self.unusedCount = unusedCount
        self.unusedSize = unusedSize; self.noDateCount = noDateCount; self.leftovers = leftovers
        self.indexIncomplete = indexIncomplete
    }
    enum CodingKeys: String, CodingKey {
        case state, installed, unused, unusedCount = "unused_count", unusedSize = "unused_size"
        case noDateCount = "no_date_count", leftovers, indexIncomplete = "index_incomplete"
    }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        state = try c.value(.state, "")
        installed = try c.value(.installed, 0)
        unused = try c.value(.unused, [])
        unusedCount = try c.value(.unusedCount, 0)
        unusedSize = try c.value(.unusedSize, 0)
        noDateCount = try c.value(.noDateCount, 0)
        leftovers = try c.value(.leftovers, OverviewCount())
        indexIncomplete = try c.value(.indexIncomplete, "")
    }
}

public struct OverviewMemoryApp: Codable, Sendable, Equatable {
    public var row: String
    public var name: String
    public var bundleID: String
    public var footprint: UInt64
    public var share: Double
    public var heavy: Bool
    public init(row: String, name: String = "", bundleID: String = "", footprint: UInt64 = 0, share: Double = 0, heavy: Bool = false) {
        self.row = row; self.name = name; self.bundleID = bundleID; self.footprint = footprint
        self.share = share; self.heavy = heavy
    }
    enum CodingKeys: String, CodingKey { case row, name, bundleID = "bundle_id", footprint, share, heavy }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        row = try c.value(.row, "")
        name = try c.value(.name, "")
        bundleID = try c.value(.bundleID, "")
        footprint = try c.value(.footprint, 0)
        share = try c.value(.share, 0)
        heavy = try c.value(.heavy, false)
    }
}

public struct OverviewMemory: Codable, Sendable, Equatable {
    public var state: String
    public var snapshot: String
    public var pressure: String
    public var installed: UInt64
    public var used: UInt64
    public var cached: UInt64
    public var swapUsed: UInt64
    /// True when the pressure is normal and no swap is used.
    public var fine: Bool
    public var apps: [OverviewMemoryApp]
    /// How many apps pass the threshold, shown or not.
    public var over: Int
    public var estimate: UInt64
    public var unread: Int
    public var error: String
    public init(state: String = "", snapshot: String = "", pressure: String = "", installed: UInt64 = 0, used: UInt64 = 0,
                cached: UInt64 = 0, swapUsed: UInt64 = 0, fine: Bool = false, apps: [OverviewMemoryApp] = [], over: Int = 0,
                estimate: UInt64 = 0, unread: Int = 0, error: String = "") {
        self.state = state; self.snapshot = snapshot; self.pressure = pressure; self.installed = installed
        self.used = used; self.cached = cached; self.swapUsed = swapUsed; self.fine = fine; self.apps = apps
        self.over = over; self.estimate = estimate; self.unread = unread; self.error = error
    }
    enum CodingKeys: String, CodingKey {
        case state, snapshot, pressure, installed, used, cached, swapUsed = "swap_used", fine, apps, over, estimate, unread, error
    }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        state = try c.value(.state, "")
        snapshot = try c.value(.snapshot, "")
        pressure = try c.value(.pressure, "")
        installed = try c.value(.installed, 0)
        used = try c.value(.used, 0)
        cached = try c.value(.cached, 0)
        swapUsed = try c.value(.swapUsed, 0)
        fine = try c.value(.fine, false)
        apps = try c.value(.apps, [])
        over = try c.value(.over, 0)
        estimate = try c.value(.estimate, 0)
        unread = try c.value(.unread, 0)
        error = try c.value(.error, "")
    }
}

/// What can be done about a broken startup row.
public enum OverviewRowOutcome: String, Sendable, Equatable {
    /// The person can remove it alone now. It starts ticked.
    case removable
    /// An administrator removes it. It never joins the plan from the window.
    case needsAdmin = "needs-admin"
    /// No way to remove it from here; `cannotWhy` says why.
    case cannotRemove = "cannot-remove"
}

/// One broken startup row of the summary.
public struct OverviewBrokenRow: Codable, Sendable, Equatable {
    public var row: String
    public var label: String
    public var kind: String
    public var scope: String
    public var appName: String
    public var goneApp: String
    public var program: String
    public var brokenWhy: String
    public var change: String
    public var whyNot: String
    /// removable, needs-admin or cannot-remove.
    public var outcome: String
    /// The snapshot a request names. Set on removable rows.
    public var snapshot: String
    /// True on removable rows: they start in the plan.
    public var ticked: Bool
    /// Set on needs-admin rows: the command an administrator runs.
    public var command: String
    /// Set on cannot-remove rows.
    public var cannotWhy: String

    public var rowOutcome: OverviewRowOutcome { OverviewRowOutcome(rawValue: outcome) ?? .cannotRemove }

    /// The name the row goes by: its app, the app that is gone, or its label.
    public var name: String {
        let n = !appName.isEmpty ? appName : (!goneApp.isEmpty ? goneApp : label)
        return StartupText.visible(n.isEmpty ? row : n)
    }

    public init(row: String, label: String = "", kind: String = "agent", scope: String = "user", appName: String = "",
                goneApp: String = "", program: String = "", brokenWhy: String = "", change: String = "you",
                whyNot: String = "", outcome: String = "cannot-remove", snapshot: String = "", ticked: Bool = false,
                command: String = "", cannotWhy: String = "") {
        self.row = row; self.label = label; self.kind = kind; self.scope = scope; self.appName = appName
        self.goneApp = goneApp; self.program = program; self.brokenWhy = brokenWhy; self.change = change
        self.whyNot = whyNot; self.outcome = outcome; self.snapshot = snapshot; self.ticked = ticked
        self.command = command; self.cannotWhy = cannotWhy
    }
    enum CodingKeys: String, CodingKey {
        case row, label, kind, scope, appName = "app_name", goneApp = "gone_app", program
        case brokenWhy = "broken_why", change, whyNot = "why_not", outcome, snapshot, ticked, command
        case cannotWhy = "cannot_why"
    }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        row = try c.value(.row, "")
        label = try c.value(.label, "")
        kind = try c.value(.kind, "")
        scope = try c.value(.scope, "")
        appName = try c.value(.appName, "")
        goneApp = try c.value(.goneApp, "")
        program = try c.value(.program, "")
        brokenWhy = try c.value(.brokenWhy, "")
        change = try c.value(.change, "")
        whyNot = try c.value(.whyNot, "")
        outcome = try c.value(.outcome, "")
        snapshot = try c.value(.snapshot, "")
        ticked = try c.value(.ticked, false)
        command = try c.value(.command, "")
        cannotWhy = try c.value(.cannotWhy, "")
    }
}

public struct OverviewStartup: Codable, Sendable, Equatable {
    public var state: String
    public var snapshot: String
    public var rows: Int
    public var on: Int
    /// Every broken row, in the order of the list.
    public var broken: [OverviewBrokenRow]
    public var brokenCount: Int
    public var brokenActionable: Int
    public var removableCount: Int
    public var needsAdminCount: Int
    public var cannotCount: Int
    public var error: String
    public init(state: String = "", snapshot: String = "", rows: Int = 0, on: Int = 0, broken: [OverviewBrokenRow] = [],
                brokenCount: Int = 0, brokenActionable: Int = 0, removableCount: Int = 0, needsAdminCount: Int = 0,
                cannotCount: Int = 0, error: String = "") {
        self.state = state; self.snapshot = snapshot; self.rows = rows; self.on = on; self.broken = broken
        self.brokenCount = brokenCount; self.brokenActionable = brokenActionable; self.removableCount = removableCount
        self.needsAdminCount = needsAdminCount; self.cannotCount = cannotCount; self.error = error
    }
    enum CodingKeys: String, CodingKey {
        case state, snapshot, rows, on, broken, brokenCount = "broken_count", brokenActionable = "broken_actionable"
        case removableCount = "removable_count", needsAdminCount = "needs_admin_count", cannotCount = "cannot_count", error
    }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        state = try c.value(.state, "")
        snapshot = try c.value(.snapshot, "")
        rows = try c.value(.rows, 0)
        on = try c.value(.on, 0)
        broken = try c.value(.broken, [])
        brokenCount = try c.value(.brokenCount, 0)
        brokenActionable = try c.value(.brokenActionable, 0)
        removableCount = try c.value(.removableCount, 0)
        needsAdminCount = try c.value(.needsAdminCount, 0)
        cannotCount = try c.value(.cannotCount, 0)
        error = try c.value(.error, "")
    }
}

/// The step of the summary: its id, state and figures.
public struct OverviewStepOut: Codable, Sendable, Equatable {
    public var id: String
    public var state: String
    public var error: String
    public var figures: OverviewStepFigures
    public init(id: String, state: String = "", error: String = "", figures: OverviewStepFigures = .init()) {
        self.id = id; self.state = state; self.error = error; self.figures = figures
    }
    enum CodingKeys: String, CodingKey { case id, state, error, figures }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.value(.id, "")
        state = try c.value(.state, "")
        error = try c.value(.error, "")
        figures = try c.value(.figures, OverviewStepFigures())
    }
}

/// The summary the engine worked out from the steps (core/overview).
public struct OverviewSummary: Codable, Sendable, Equatable {
    public var at: String
    public var rules: OverviewRules
    public var steps: [OverviewStepOut]
    public var storage: OverviewStorage
    public var apps: OverviewApps
    public var memory: OverviewMemory
    public var startup: OverviewStartup
    public init(at: String = "", rules: OverviewRules = .init(), steps: [OverviewStepOut] = [],
                storage: OverviewStorage = .init(), apps: OverviewApps = .init(), memory: OverviewMemory = .init(),
                startup: OverviewStartup = .init()) {
        self.at = at; self.rules = rules; self.steps = steps; self.storage = storage; self.apps = apps
        self.memory = memory; self.startup = startup
    }
    enum CodingKeys: String, CodingKey { case at, rules, steps, storage, apps, memory, startup }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        at = try c.value(.at, "")
        rules = try c.value(.rules, OverviewRules())
        steps = try c.value(.steps, [])
        storage = try c.value(.storage, OverviewStorage())
        apps = try c.value(.apps, OverviewApps())
        memory = try c.value(.memory, OverviewMemory())
        startup = try c.value(.startup, OverviewStartup())
    }
}

/// The startup list the Overview took, as the `startup` event carries it.
public struct OverviewStartupList: Codable, Sendable, Equatable {
    public var snapshot: String
    public var taken: String
    public var rows: [StartupRowBody]
    public var notes: StartupNotes
    public init(snapshot: String, taken: String = "", rows: [StartupRowBody] = [], notes: StartupNotes = StartupNotes()) {
        self.snapshot = snapshot; self.taken = taken; self.rows = rows; self.notes = notes
    }
    enum CodingKeys: String, CodingKey { case snapshot, taken, rows, notes }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        snapshot = try c.value(.snapshot, "")
        taken = try c.value(.taken, "")
        rows = try c.value(.rows, [])
        notes = try c.value(.notes, StartupNotes())
    }
}

/// What the helper found as system items in the Overview's scan. Worth a look, never ready to clean.
public struct OverviewSystem: Codable, Sendable, Equatable {
    public var items: Int
    public var size: Int64
    enum CodingKeys: String, CodingKey { case items, size }
    public init(items: Int = 0, size: Int64 = 0) { self.items = items; self.size = size }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        items = try c.value(.items, 0)
        size = try c.value(.size, 0)
    }
}

/// The Overview part of `scan_done`.
public struct OverviewDoneBody: Codable, Sendable, Equatable {
    public var steps: [StepBody]
    public var summary: OverviewSummary
    public var startup: OverviewStartupList?
    /// Set when the helper took part and finished.
    public var system: OverviewSystem?
    public init(steps: [StepBody] = [], summary: OverviewSummary = .init(), startup: OverviewStartupList? = nil,
                system: OverviewSystem? = nil) {
        self.steps = steps; self.summary = summary; self.startup = startup; self.system = system
    }
    enum CodingKeys: String, CodingKey { case steps, summary, startup, system }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        steps = try c.value(.steps, [])
        summary = try c.value(.summary, OverviewSummary())
        startup = try c.decodeIfPresent(OverviewStartupList.self, forKey: .startup)
        system = try c.decodeIfPresent(OverviewSystem.self, forKey: .system)
    }
}

// MARK: The plan and the run

/// A startup row the Overview's plan holds. The yes of the window is built
/// from these fields, not by joining with the scan.
public struct PlanStartupRow: Codable, Sendable, Equatable, Identifiable {
    public var snapshot: String
    public var row: String
    public var label: String
    /// The app's name, or the label when no app is tied to the row.
    public var name: String
    /// What the Startup list shows for the row. Never its arguments or environment.
    public var program: String
    public var id: String { row }
    public init(snapshot: String, row: String, label: String = "", name: String = "", program: String = "") {
        self.snapshot = snapshot; self.row = row; self.label = label; self.name = name; self.program = program
    }
    enum CodingKeys: String, CodingKey { case snapshot, row, label, name, program }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        snapshot = try c.value(.snapshot, "")
        row = try c.value(.row, "")
        label = try c.value(.label, "")
        name = try c.value(.name, "")
        program = try c.value(.program, "")
    }
}

/// A startup row the plan left out. `reason` is unknown-row, not-broken or not-removable.
public struct PlanStartupRejection: Codable, Sendable, Equatable {
    public var row: String
    public var reason: String
    public var detail: String
    public init(row: String, reason: String = "", detail: String = "") { self.row = row; self.reason = reason; self.detail = detail }
    enum CodingKeys: String, CodingKey { case row, reason, detail }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        row = try c.value(.row, "")
        reason = try c.value(.reason, "")
        detail = try c.value(.detail, "")
    }
}

/// The startup part of `plan_ready` for an Overview plan.
public struct PlanStartupBody: Codable, Sendable, Equatable {
    public var accepted: [PlanStartupRow]
    public var rejected: [PlanStartupRejection]
    public init(accepted: [PlanStartupRow] = [], rejected: [PlanStartupRejection] = []) {
        self.accepted = accepted; self.rejected = rejected
    }
    enum CodingKeys: String, CodingKey { case accepted, rejected }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        accepted = try c.value(.accepted, [])
        rejected = try c.value(.rejected, [])
    }
}

/// The outcome of one startup row of a run (`startup_result`, not terminal).
/// `state` is done, would, refused, failed or not-run.
public struct StartupResultEvent: Codable, Sendable, Equatable {
    public var requestID: String
    public var snapshot: String
    public var row: String
    public var label: String
    public var state: String
    public var reason: String
    public var detail: String
    public var dryRun: Bool
    public var trashedTo: String
    public var would: [String]
    public init(requestID: String, snapshot: String = "", row: String, label: String = "", state: String = "",
                reason: String = "", detail: String = "", dryRun: Bool = false, trashedTo: String = "", would: [String] = []) {
        self.requestID = requestID; self.snapshot = snapshot; self.row = row; self.label = label; self.state = state
        self.reason = reason; self.detail = detail; self.dryRun = dryRun; self.trashedTo = trashedTo; self.would = would
    }
    enum CodingKeys: String, CodingKey {
        case requestID = "request_id", snapshot, row, label, state, reason, detail, dryRun = "dry_run"
        case trashedTo = "trashed_to", would
    }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        requestID = try c.value(.requestID, "")
        snapshot = try c.value(.snapshot, "")
        row = try c.value(.row, "")
        label = try c.value(.label, "")
        state = try c.value(.state, "")
        reason = try c.value(.reason, "")
        detail = try c.value(.detail, "")
        dryRun = try c.value(.dryRun, false)
        trashedTo = try c.value(.trashedTo, "")
        would = try c.value(.would, [])
    }
}

/// How the startup rows of a run ended, counted by the engine. A dry run
/// counts `wouldRemove` and never `removed`.
public struct StartupTotals: Codable, Sendable, Equatable {
    public var removed: Int
    public var wouldRemove: Int
    public var refused: Int
    public var failed: Int
    public var notRun: Int
    public init(removed: Int = 0, wouldRemove: Int = 0, refused: Int = 0, failed: Int = 0, notRun: Int = 0) {
        self.removed = removed; self.wouldRemove = wouldRemove; self.refused = refused; self.failed = failed; self.notRun = notRun
    }
    enum CodingKeys: String, CodingKey {
        case removed, wouldRemove = "would_remove", refused, failed, notRun = "not_run"
    }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        removed = try c.value(.removed, 0)
        wouldRemove = try c.value(.wouldRemove, 0)
        refused = try c.value(.refused, 0)
        failed = try c.value(.failed, 0)
        notRun = try c.value(.notRun, 0)
    }
}

/// The startup rows of an Overview plan, as a plan request names them: the
/// list they are from, their ids and how many the person was shown.
public struct OverviewStartupRequest: Sendable, Equatable {
    public var snapshot: String
    public var rows: [String]
    public var count: Int
    public init(snapshot: String, rows: [String], count: Int) {
        self.snapshot = snapshot; self.rows = rows; self.count = count
    }
}
