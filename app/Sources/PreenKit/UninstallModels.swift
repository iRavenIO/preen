import Foundation

// Wire models for the quit to uninstall and for the permissions
// (core/serve/uninstall.go and permissions.go). Like the others, decoding
// tolerates unknown fields and missing optional ones.

extension KeyedDecodingContainer {
    fileprivate func got<T: Decodable>(_ key: Key, _ fallback: T) throws -> T {
        try decodeIfPresent(T.self, forKey: key) ?? fallback
    }
}

/// The two capabilities the hello may list.
public let quitToUninstallCapability = "quit-to-uninstall"
public let permissionsCapability = "permissions"

/// A launchd job of an app that a run stops. The engine sends its label and
/// kind only: no arguments, no environment.
public struct JobBody: Codable, Sendable, Equatable {
    public var label: String
    public var kind: String
    public init(label: String, kind: String = "") { self.label = label; self.kind = kind }
    enum CodingKeys: String, CodingKey { case label, kind }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        label = try c.got(.label, ""); kind = try c.got(.kind, "")
    }
}

public struct RefusedBody: Codable, Sendable, Equatable {
    public var reason: String
    public var detail: String
    public init(reason: String, detail: String = "") { self.reason = reason; self.detail = detail }
    enum CodingKeys: String, CodingKey { case reason, detail }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        reason = try c.got(.reason, ""); detail = try c.got(.detail, "")
    }
}

/// What a plan saw of one app the person agreed to quit.
public struct QuitPlanBody: Codable, Sendable, Equatable, Identifiable {
    public var appKey: String
    public var name: String
    public var bundleID: String
    public var running: [String]
    public var ask: [String]
    public var jobs: [JobBody]
    public var refused: RefusedBody?
    /// The jobs the helper stops, and the programs of such jobs that run now: they do not keep the app from being uninstalled.
    public var rootStops: [String]
    public var rootStopped: [String]
    public var id: String { appKey }
    enum CodingKeys: String, CodingKey {
        case appKey = "app_key", name, bundleID = "bundle_id", running, ask, jobs, refused
        case rootStops = "root_stops", rootStopped = "root_stopped"
    }
    public init(appKey: String, name: String, bundleID: String = "", running: [String] = [], ask: [String] = [],
                jobs: [JobBody] = [], refused: RefusedBody? = nil, rootStops: [String] = [], rootStopped: [String] = []) {
        self.rootStops = rootStops; self.rootStopped = rootStopped
        self.appKey = appKey; self.name = name; self.bundleID = bundleID; self.running = running
        self.ask = ask; self.jobs = jobs; self.refused = refused
    }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        appKey = try c.got(.appKey, ""); name = try c.got(.name, ""); bundleID = try c.got(.bundleID, "")
        running = try c.got(.running, []); ask = try c.got(.ask, []); jobs = try c.got(.jobs, [])
        refused = try c.decodeIfPresent(RefusedBody.self, forKey: .refused)
        rootStops = try c.got(.rootStops, []); rootStopped = try c.got(.rootStopped, [])
    }
}

public struct SettingsResetBody: Codable, Sendable, Equatable {
    public var key: String
    public var service: String
    public var plain: String
    public init(key: String, service: String = "", plain: String) { self.key = key; self.service = service; self.plain = plain }
    enum CodingKeys: String, CodingKey { case key, service, plain }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        key = try c.got(.key, ""); service = try c.got(.service, ""); plain = try c.got(.plain, "")
    }
}

/// A setting that Preen cannot remove: its plain name and the key of the pane
/// of System Settings that holds it.
public struct SettingsLeftBody: Codable, Sendable, Equatable {
    public var plain: String
    public var pane: String
    public init(plain: String, pane: String = "") { self.plain = plain; self.pane = pane }
    enum CodingKeys: String, CodingKey { case plain, pane }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        plain = try c.got(.plain, ""); pane = try c.got(.pane, "")
    }
}

/// What a run will do about the permissions and settings of one app.
public struct SettingsPlanBody: Codable, Sendable, Equatable, Identifiable {
    public var appKey: String
    public var name: String
    public var bundleID: String
    public var reset: [SettingsResetBody]
    public var resetAll: Bool
    public var resetAllText: String
    public var why: String
    public var stop: [JobBody]
    public var left: [SettingsLeftBody]
    public var id: String { appKey }
    enum CodingKeys: String, CodingKey {
        case appKey = "app_key", name, bundleID = "bundle_id", reset, resetAll = "reset_all"
        case resetAllText = "reset_all_text", why, stop, left
    }
    public init(appKey: String, name: String, bundleID: String = "", reset: [SettingsResetBody] = [], resetAll: Bool = false,
                resetAllText: String = "", why: String = "", stop: [JobBody] = [], left: [SettingsLeftBody] = []) {
        self.appKey = appKey; self.name = name; self.bundleID = bundleID; self.reset = reset; self.resetAll = resetAll
        self.resetAllText = resetAllText; self.why = why; self.stop = stop; self.left = left
    }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        appKey = try c.got(.appKey, ""); name = try c.got(.name, ""); bundleID = try c.got(.bundleID, "")
        reset = try c.got(.reset, []); resetAll = try c.got(.resetAll, false); resetAllText = try c.got(.resetAllText, "")
        why = try c.got(.why, ""); stop = try c.got(.stop, []); left = try c.got(.left, [])
    }
}

// MARK: Events of a run

public struct JobReportBody: Codable, Sendable, Equatable {
    public var label: String
    /// done, failed, refused or would-stop.
    public var state: String
    /// True when the engine really stopped the job. A `done` job that was not
    /// loaded, or is no longer listed, has `ran` false.
    public var ran: Bool
    public var reason: String
    public var detail: String
    public init(label: String, state: String, ran: Bool = false, reason: String = "", detail: String = "") {
        self.label = label; self.state = state; self.ran = ran; self.reason = reason; self.detail = detail
    }
    enum CodingKeys: String, CodingKey { case label, state, ran, reason, detail }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        label = try c.got(.label, ""); state = try c.got(.state, ""); ran = try c.got(.ran, false)
        reason = try c.got(.reason, ""); detail = try c.got(.detail, "")
    }
}

/// `quit_done` of an uninstall run (it carries `plan` and `app_key`; the
/// `quit_done` of the Memory module does not). State is gone, quit,
/// force-quit, skipped, refused, would-quit, or one of the first three with
/// `-incomplete` when a job of the app could not be stopped.
public struct UninstallQuitEvent: Codable, Sendable, Equatable {
    public var requestID: String
    public var plan: String
    public var appKey: String
    public var name: String
    public var state: String
    public var reason: String
    public var detail: String
    public var force: Bool
    public var dryRun: Bool
    public var asked: [String]
    public var running: [String]
    public var jobs: [JobReportBody]
    enum CodingKeys: String, CodingKey {
        case requestID = "request_id", plan, appKey = "app_key", name, state, reason, detail, force
        case dryRun = "dry_run", asked, running, jobs
    }
    public init(requestID: String = "x", plan: String = "p1", appKey: String, name: String, state: String, reason: String = "",
                detail: String = "", force: Bool = false, dryRun: Bool = false, asked: [String] = [], running: [String] = [],
                jobs: [JobReportBody] = []) {
        self.requestID = requestID; self.plan = plan; self.appKey = appKey; self.name = name; self.state = state
        self.reason = reason; self.detail = detail; self.force = force; self.dryRun = dryRun; self.asked = asked
        self.running = running; self.jobs = jobs
    }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        requestID = try c.got(.requestID, ""); plan = try c.got(.plan, ""); appKey = try c.got(.appKey, "")
        name = try c.got(.name, ""); state = try c.got(.state, ""); reason = try c.got(.reason, "")
        detail = try c.got(.detail, ""); force = try c.got(.force, false); dryRun = try c.got(.dryRun, false)
        asked = try c.got(.asked, []); running = try c.got(.running, []); jobs = try c.got(.jobs, [])
    }
}

/// An app stayed open after the request to quit. The run waits for a
/// `quit_decision` that carries `pending`, for `expiresInSeconds` at most;
/// no answer is a skip.
public struct QuitPendingEvent: Codable, Sendable, Equatable {
    public var requestID: String
    public var plan: String
    public var appKey: String
    public var name: String
    public var running: [String]
    public var mainRunning: Bool
    public var forceOK: Bool
    public var tryAgainLeft: Bool
    public var expiresInSeconds: Int
    public var pending: Int
    enum CodingKeys: String, CodingKey {
        case requestID = "request_id", plan, appKey = "app_key", name, running, mainRunning = "main_running"
        case forceOK = "force_ok", tryAgainLeft = "try_again_left", expiresInSeconds = "expires_in_seconds", pending
    }
    public init(requestID: String = "x", plan: String = "p1", appKey: String, name: String, running: [String] = [],
                mainRunning: Bool = true, forceOK: Bool = true, tryAgainLeft: Bool = true, expiresInSeconds: Int = 120, pending: Int = 1) {
        self.requestID = requestID; self.plan = plan; self.appKey = appKey; self.name = name; self.running = running
        self.mainRunning = mainRunning; self.forceOK = forceOK; self.tryAgainLeft = tryAgainLeft
        self.expiresInSeconds = expiresInSeconds; self.pending = pending
    }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        requestID = try c.got(.requestID, ""); plan = try c.got(.plan, ""); appKey = try c.got(.appKey, "")
        name = try c.got(.name, ""); running = try c.got(.running, []); mainRunning = try c.got(.mainRunning, false)
        forceOK = try c.got(.forceOK, false); tryAgainLeft = try c.got(.tryAgainLeft, false)
        expiresInSeconds = try c.got(.expiresInSeconds, 0); pending = try c.got(.pending, 0)
    }
}

public struct ResetReportBody: Codable, Sendable, Equatable {
    public var key: String
    public var service: String
    public var plain: String
    /// gone, unknown, still-there, failed, refused, not-held or would-reset.
    public var state: String
    public var reason: String
    public var detail: String
    public var pane: String
    public init(key: String, service: String = "", plain: String, state: String, reason: String = "", detail: String = "", pane: String = "") {
        self.key = key; self.service = service; self.plain = plain; self.state = state
        self.reason = reason; self.detail = detail; self.pane = pane
    }
    enum CodingKeys: String, CodingKey { case key, service, plain, state, reason, detail, pane }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        key = try c.got(.key, ""); service = try c.got(.service, ""); plain = try c.got(.plain, "")
        state = try c.got(.state, ""); reason = try c.got(.reason, ""); detail = try c.got(.detail, ""); pane = try c.got(.pane, "")
    }
}

/// `settings_done`: what became of the permissions and settings of one app.
public struct SettingsDoneEvent: Codable, Sendable, Equatable {
    public var requestID: String
    public var plan: String
    public var appKey: String
    public var name: String
    public var dryRun: Bool
    public var resets: [ResetReportBody]
    public var stops: [JobReportBody]
    public var left: [SettingsLeftBody]
    public var resetAll: Bool
    public var detail: String
    enum CodingKeys: String, CodingKey {
        case requestID = "request_id", plan, appKey = "app_key", name, dryRun = "dry_run", resets, stops, left
        case resetAll = "reset_all", detail
    }
    public init(requestID: String = "x", plan: String = "p1", appKey: String, name: String, dryRun: Bool = false,
                resets: [ResetReportBody] = [], stops: [JobReportBody] = [], left: [SettingsLeftBody] = [],
                resetAll: Bool = false, detail: String = "") {
        self.requestID = requestID; self.plan = plan; self.appKey = appKey; self.name = name; self.dryRun = dryRun
        self.resets = resets; self.stops = stops; self.left = left; self.resetAll = resetAll; self.detail = detail
    }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        requestID = try c.got(.requestID, ""); plan = try c.got(.plan, ""); appKey = try c.got(.appKey, "")
        name = try c.got(.name, ""); dryRun = try c.got(.dryRun, false); resets = try c.got(.resets, [])
        stops = try c.got(.stops, []); left = try c.got(.left, []); resetAll = try c.got(.resetAll, false)
        detail = try c.got(.detail, "")
    }
}

/// The engine's answer to a `quit_decision` that it took.
public struct QuitDecisionEvent: Codable, Sendable, Equatable {
    public var requestID: String
    public var plan: String
    public var appKey: String
    public var decision: String
    public var pending: Int
    enum CodingKeys: String, CodingKey { case requestID = "request_id", plan, appKey = "app_key", decision, pending }
    public init(requestID: String = "x", plan: String = "p1", appKey: String, decision: String, pending: Int) {
        self.requestID = requestID; self.plan = plan; self.appKey = appKey; self.decision = decision; self.pending = pending
    }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        requestID = try c.got(.requestID, ""); plan = try c.got(.plan, ""); appKey = try c.got(.appKey, "")
        decision = try c.got(.decision, ""); pending = try c.got(.pending, 0)
    }
}

/// What the person can answer about an app that stayed open.
public enum QuitAnswer: String, Sendable, Equatable {
    case force, tryAgain = "try-again", skip
}

// MARK: Permissions

public struct PermSourceBody: Codable, Sendable, Equatable {
    public var name: String
    /// ok or unknown.
    public var state: String
    public var reason: String
    public var detail: String
    public var mayBeBehind: Bool
    public var note: String
    /// For the person's database only: where it was found, `legacy` or `container`. Empty from an older engine.
    public var place: String
    enum CodingKeys: String, CodingKey { case name, state, reason, detail, mayBeBehind = "may_be_behind", note, place }
    public init(name: String, state: String = "ok", reason: String = "", detail: String = "", mayBeBehind: Bool = false, note: String = "",
                place: String = "") {
        self.name = name; self.state = state; self.reason = reason; self.detail = detail
        self.mayBeBehind = mayBeBehind; self.note = note; self.place = place
    }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        name = try c.got(.name, ""); state = try c.got(.state, ""); reason = try c.got(.reason, "")
        detail = try c.got(.detail, ""); mayBeBehind = try c.got(.mayBeBehind, false); note = try c.got(.note, "")
        place = try c.got(.place, "")
    }
}

public struct PermAppBody: Codable, Sendable, Equatable {
    public var appKey: String
    public var name: String
    public var id: String
    public var path: String
    enum CodingKeys: String, CodingKey { case appKey = "app_key", name, id, path }
    public init(appKey: String, name: String, id: String = "", path: String = "") {
        self.appKey = appKey; self.name = name; self.id = id; self.path = path
    }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        appKey = try c.got(.appKey, ""); name = try c.got(.name, ""); id = try c.got(.id, ""); path = try c.got(.path, "")
    }
}

public struct PermRowBody: Codable, Sendable, Equatable, Identifiable {
    public var id: String
    public var source: String
    public var service: String
    public var plain: String
    public var group: String
    public var role: String
    public var target: String
    /// allowed, denied, limited, has-settings or unknown.
    public var state: String
    public var client: String
    public var clientKind: String
    /// app, gone or untied.
    public var section: String
    public var appKey: String
    public var app: String
    public var appID: String
    public var match: String
    public var why: String
    public var remove: String
    public var pane: String
    public var detail: String
    // The fields below come with the capability `permissions-leftovers`. An older engine sends none.
    /// Apple's short name for the service, when it is on the documented list.
    public var serviceKey: String
    /// For a path client: `present`, `missing` or `unknown`.
    public var tool: String
    /// The list the row was read from: person, system, location, notifications, extensions or vpn.
    public var db: String
    /// `person` or `administrator`.
    public var readBy: String
    /// A fixed word that says why the row cannot be removed.
    public var removeWhy: String
    enum CodingKeys: String, CodingKey {
        case id, source, service, plain, group, role, target, state, client, clientKind = "client_kind", section
        case appKey = "app_key", app, appID = "app_id", match, why, remove, pane, detail
        case serviceKey = "service_key", tool, db, readBy = "read_by", removeWhy = "remove_why"
    }
    public init(id: String, source: String = "tcc-person", service: String = "", plain: String, group: String = "", role: String = "",
                target: String = "", state: String = "allowed", client: String = "", clientKind: String = "bundle",
                section: String = "app", appKey: String = "", app: String = "", appID: String = "", match: String = "id",
                why: String = "", remove: String = "tccutil", pane: String = "", detail: String = "",
                serviceKey: String = "", tool: String = "", db: String = "", readBy: String = "", removeWhy: String = "") {
        self.serviceKey = serviceKey; self.tool = tool; self.db = db; self.readBy = readBy; self.removeWhy = removeWhy
        self.id = id; self.source = source; self.service = service; self.plain = plain; self.group = group.isEmpty ? plain : group
        self.role = role; self.target = target; self.state = state; self.client = client; self.clientKind = clientKind
        self.section = section; self.appKey = appKey; self.app = app; self.appID = appID; self.match = match
        self.why = why; self.remove = remove; self.pane = pane; self.detail = detail
    }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.got(.id, ""); source = try c.got(.source, ""); service = try c.got(.service, ""); plain = try c.got(.plain, "")
        group = try c.got(.group, ""); role = try c.got(.role, ""); target = try c.got(.target, ""); state = try c.got(.state, "")
        client = try c.got(.client, ""); clientKind = try c.got(.clientKind, ""); section = try c.got(.section, "")
        appKey = try c.got(.appKey, ""); app = try c.got(.app, ""); appID = try c.got(.appID, ""); match = try c.got(.match, "")
        why = try c.got(.why, ""); remove = try c.got(.remove, ""); pane = try c.got(.pane, ""); detail = try c.got(.detail, "")
        serviceKey = try c.got(.serviceKey, ""); tool = try c.got(.tool, ""); db = try c.got(.db, "")
        readBy = try c.got(.readBy, ""); removeWhy = try c.got(.removeWhy, "")
    }
}

public struct PermGroupBody: Codable, Sendable, Equatable {
    public var group: String
    public var services: [String]
    public var rows: [String]
    enum CodingKeys: String, CodingKey { case group, services, rows }
    public init(group: String, services: [String] = [], rows: [String] = []) { self.group = group; self.services = services; self.rows = rows }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        group = try c.got(.group, ""); services = try c.got(.services, []); rows = try c.got(.rows, [])
    }
}

/// The `permissions` event: one reading of every permission and setting.
public struct PermissionsEvent: Codable, Sendable, Equatable {
    public var requestID: String
    public var snapshot: String
    public var taken: String
    public var sources: [PermSourceBody]
    public var apps: [PermAppBody]
    public var rows: [PermRowBody]
    public var byService: [PermGroupBody]
    public var gone: [String]
    public var untied: [String]
    public var fullDiskAccessNeeded: Bool
    public var notes: [String]
    /// The ids of the rows that are leftover permissions. Empty from an older engine.
    public var leftovers: [String]
    /// The ids of the rows of command line tools: a present tool outside every app.
    public var tools: [String]
    /// Why the group of leftovers is not listed (`index-incomplete`). Empty when it is.
    public var leftoversReason: String
    /// The sources that could not be read, so the lists of leftovers may be short.
    public var leftoversUnknown: [String]
    enum CodingKeys: String, CodingKey {
        case requestID = "request_id", snapshot, taken, sources, apps, rows, byService = "by_service", gone, untied
        case fullDiskAccessNeeded = "full_disk_access_needed", notes
        case leftovers, tools, leftoversReason = "leftovers_reason", leftoversUnknown = "leftovers_unknown"
    }
    public init(requestID: String = "x", snapshot: String = "s1", taken: String = "", sources: [PermSourceBody] = [],
                apps: [PermAppBody] = [], rows: [PermRowBody] = [], byService: [PermGroupBody] = [], gone: [String] = [],
                untied: [String] = [], fullDiskAccessNeeded: Bool = false, notes: [String] = [],
                leftovers: [String] = [], tools: [String] = [], leftoversReason: String = "", leftoversUnknown: [String] = []) {
        self.leftovers = leftovers; self.tools = tools; self.leftoversReason = leftoversReason; self.leftoversUnknown = leftoversUnknown
        self.requestID = requestID; self.snapshot = snapshot; self.taken = taken; self.sources = sources; self.apps = apps
        self.rows = rows; self.byService = byService; self.gone = gone; self.untied = untied
        self.fullDiskAccessNeeded = fullDiskAccessNeeded; self.notes = notes
    }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        requestID = try c.got(.requestID, ""); snapshot = try c.got(.snapshot, ""); taken = try c.got(.taken, "")
        sources = try c.got(.sources, []); apps = try c.got(.apps, []); rows = try c.got(.rows, [])
        byService = try c.got(.byService, []); gone = try c.got(.gone, []); untied = try c.got(.untied, [])
        fullDiskAccessNeeded = try c.got(.fullDiskAccessNeeded, false); notes = try c.got(.notes, [])
        leftovers = try c.got(.leftovers, []); tools = try c.got(.tools, [])
        leftoversReason = try c.got(.leftoversReason, ""); leftoversUnknown = try c.got(.leftoversUnknown, [])
    }
}

public struct ResetItemBody: Codable, Sendable, Equatable {
    public var key: String
    public var service: String
    public var bundleID: String
    /// done, failed or refused.
    public var state: String
    public var reason: String
    public var detail: String
    public var would: String
    public var ran: Bool
    /// gone, still-there or unknown, for a real run.
    public var verified: String
    public var pane: String
    enum CodingKeys: String, CodingKey {
        case key, service, bundleID = "bundle_id", state, reason, detail, would, ran, verified, pane
    }
    public init(key: String, service: String = "", bundleID: String = "", state: String, reason: String = "", detail: String = "",
                would: String = "", ran: Bool = false, verified: String = "", pane: String = "") {
        self.key = key; self.service = service; self.bundleID = bundleID; self.state = state; self.reason = reason
        self.detail = detail; self.would = would; self.ran = ran; self.verified = verified; self.pane = pane
    }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        key = try c.got(.key, ""); service = try c.got(.service, ""); bundleID = try c.got(.bundleID, "")
        state = try c.got(.state, ""); reason = try c.got(.reason, ""); detail = try c.got(.detail, "")
        would = try c.got(.would, ""); ran = try c.got(.ran, false); verified = try c.got(.verified, ""); pane = try c.got(.pane, "")
    }
}

public struct PermissionsResetDoneEvent: Codable, Sendable, Equatable {
    public var requestID: String
    public var state: String
    public var reason: String
    public var detail: String
    public var dryRun: Bool
    public var app: String
    public var appKey: String
    public var items: [ResetItemBody]
    enum CodingKeys: String, CodingKey {
        case requestID = "request_id", state, reason, detail, dryRun = "dry_run", app, appKey = "app_key", items
    }
    public init(requestID: String = "x", state: String = "done", reason: String = "", detail: String = "", dryRun: Bool = false,
                app: String = "", appKey: String = "", items: [ResetItemBody] = []) {
        self.requestID = requestID; self.state = state; self.reason = reason; self.detail = detail; self.dryRun = dryRun
        self.app = app; self.appKey = appKey; self.items = items
    }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        requestID = try c.got(.requestID, ""); state = try c.got(.state, ""); reason = try c.got(.reason, "")
        detail = try c.got(.detail, ""); dryRun = try c.got(.dryRun, false); app = try c.got(.app, "")
        appKey = try c.got(.appKey, ""); items = try c.got(.items, [])
    }
}
