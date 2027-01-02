import Foundation

// Wire models for the engine's JSON-line protocol (core/serve/protocol.go).
// Decoding tolerates unknown fields and missing optional ones: the engine
// only ever adds fields within one protocol version.

/// The protocol version this app speaks.
public let appProtocolVersion = 1

extension KeyedDecodingContainer {
    fileprivate func value<T: Decodable>(_ key: Key, _ fallback: T) throws -> T {
        try decodeIfPresent(T.self, forKey: key) ?? fallback
    }
}

// MARK: Events

public struct HelloModuleGroup: Codable, Sendable, Equatable {
    public var id: String
    public var title: String
    public init(id: String, title: String) { self.id = id; self.title = title }
}

public struct HelloModule: Codable, Sendable, Equatable {
    public var id: String
    public var title: String
    public var summary: String
    public var groups: [HelloModuleGroup]

    enum CodingKeys: String, CodingKey { case id, title, summary, groups }
    public init(id: String, title: String = "", summary: String = "", groups: [HelloModuleGroup] = []) {
        self.id = id; self.title = title; self.summary = summary; self.groups = groups
    }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.value(.id, "")
        title = try c.value(.title, "")
        summary = try c.value(.summary, "")
        groups = try c.value(.groups, [])
    }
}

/// The stage a scan has reached. A stage this app does not know is `unknown` and changes nothing.
public enum ScanStage: String, Codable, Sendable, Equatable {
    case none = ""
    case appIndex = "app-index"
    case matching, measuring, duplicates, sizes, unknown
}

/// The answer of reopen_owed.
public struct ReopenedEvent: Codable, Sendable, Equatable {
    public var requestID = ""
    public var names: [String] = []
    enum CodingKeys: String, CodingKey { case requestID = "request_id", names }
}

public struct HelloEvent: Codable, Sendable, Equatable {
    public var requestID: String
    public var protocolVersion: Int
    public var version: String
    /// Not sent by older engines.
    public var modules: [HelloModule]?
    /// The engine's operations log. Empty from older engines or when it keeps none.
    public var logPath: String
    /// What the engine offers besides its modules, such as "memory". Empty
    /// from older engines.
    public var capabilities: [String]

    enum CodingKeys: String, CodingKey {
        case requestID = "request_id", protocolVersion = "protocol", version, modules, logPath = "log_path", capabilities
    }
    public init(requestID: String, protocolVersion: Int, version: String, modules: [HelloModule]? = nil,
                logPath: String = "", capabilities: [String] = []) {
        self.requestID = requestID; self.protocolVersion = protocolVersion
        self.version = version; self.modules = modules; self.logPath = logPath; self.capabilities = capabilities
    }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        requestID = try c.value(.requestID, "")
        protocolVersion = try c.value(.protocolVersion, 0)
        version = try c.value(.version, "")
        modules = try c.decodeIfPresent([HelloModule].self, forKey: .modules)
        logPath = try c.value(.logPath, "")
        capabilities = try c.value(.capabilities, [])
    }
}

public struct ProgressEvent: Codable, Sendable, Equatable {
    public var requestID: String
    public var items: Int
    public var bytes: Int64
    /// The stage a module's scan has reached (app-index, matching or
    /// measuring). Empty in the events that only count.
    public var stage: ScanStage
    /// During an Overview: the running step and its own counts. Empty and nil
    /// in every other progress event.
    public var step: String
    public var stepItems: Int?
    public var stepBytes: Int64?
    /// While the Files scan compares contents (stage "duplicates"): the bytes read so far and about how many are
    /// left. Nil in every other progress event.
    public var readBytes: Int64?
    public var readLeft: Int64?

    enum CodingKeys: String, CodingKey {
        case requestID = "request_id", items, bytes, stage, step, stepItems = "step_items", stepBytes = "step_bytes"
        case readBytes = "read_bytes", readLeft = "read_left"
    }
    public init(requestID: String, items: Int, bytes: Int64, stage: ScanStage = .none, step: String = "",
                stepItems: Int? = nil, stepBytes: Int64? = nil, readBytes: Int64? = nil, readLeft: Int64? = nil) {
        self.requestID = requestID; self.items = items; self.bytes = bytes; self.stage = stage
        self.step = step; self.stepItems = stepItems; self.stepBytes = stepBytes
        self.readBytes = readBytes; self.readLeft = readLeft
    }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        requestID = try c.value(.requestID, "")
        items = try c.value(.items, 0)
        bytes = try c.value(.bytes, 0)
        stage = ScanStage(rawValue: try c.value(.stage, "")) ?? .unknown
        step = try c.value(.step, "")
        stepItems = try c.decodeIfPresent(Int.self, forKey: .stepItems)
        stepBytes = try c.decodeIfPresent(Int64.self, forKey: .stepBytes)
        readBytes = try c.decodeIfPresent(Int64.self, forKey: .readBytes)
        readLeft = try c.decodeIfPresent(Int64.self, forKey: .readLeft)
    }
}

public struct ItemBody: Codable, Sendable, Equatable {
    /// `blocked` of a library Photos left behind: listed, never ticked, removed by the person in the Finder.
    public static let oldLibrary = "old-library"
    public var isOldLibrary: Bool { blocked == Self.oldLibrary }
    /// What the item adds to a sum of sizes. An old library and the line for Firefox history are in no figure: Preen
    /// never frees them.
    public var countedSize: Int64 {
        isOldLibrary || blocked == "firefox-history" || module == extensionsModuleID && !blocked.isEmpty ? 0 : sizeOnDisk
    }

    public var id: String
    public var path: String
    public var rule: String
    public var module: String
    public var group: String
    public var title: String
    public var risk: String
    public var remove: String
    public var preselected: Bool
    public var sizeOnDisk: Int64
    public var nominalSize: Int64
    /// RFC 3339 text, or nil when the engine does not know.
    public var lastUsed: String?
    public var partial: Bool
    /// "", "owner-running" or "owner-unknown".
    public var blocked: String
    public var blockedBy: String
    /// The argument list of the owner command, only for items removed by command.
    public var command: [String]?
    /// The id of the tool that owns the command (xcrun, go, ollama). Empty when
    /// the engine does not say.
    public var tool: String
    /// The name of the listed thing the item stands for (a simulator, a model).
    public var label: String
    /// What a plug-in is, its version, its identifier and who signed it. Empty for every other item.
    public var kind = "", version = "", identifier = "", developer = ""
    /// True when the sizes are what the owner's tool reported.
    public var sizeFromTool: Bool
    /// True when the tool says it will not remove the item.
    public var toolRefuses: Bool

    // The fields below belong to the applications module and are empty for
    // every other item.

    /// Ties the items of one bundle together for this scan. Empty for a
    /// leftover and for a part that several bundles claim.
    public var appKey: String
    /// For a shared part: the keys of every bundle that claims it.
    public var appKeys: [String]
    /// The bundle id. For a leftover: the id its name carries.
    public var app: String
    /// The name of the app to show. For a leftover: the id.
    public var appName: String
    /// bundle, support, caches, container, scripts, saved-state, logs,
    /// web-data, preferences or launch-agent.
    public var part: String
    /// How the path was tied to the app: bundle, id, container or name.
    public var match: String
    /// Why a part is not ticked with its app: documents, large, or the title
    /// of another module's item inside it.
    public var holds: String
    /// True for an item that is ticked together with its app.
    public var appDefault: Bool
    /// True for an app bundle that only the Finder can move, after macOS asks
    /// for an administrator password. It needs its own yes and is never ticked
    /// with its app. `note` says so in a sentence.
    public var viaFinder: Bool
    /// True for an app bundle that root owns and that is not linked to a root part in this scan: it is listed with its
    /// size and cannot be ticked. An older engine sends none.
    public var needsHelper = false
    public var note: String
    /// The names of the files of an item that is a set, for the person to see. Empty for every other item.
    public var members: [String] = []
    /// The most names and the longest note that are kept from the engine.
    static let maxMembers = 2000, maxNoteLength = 1000, maxNotes = 8
    /// True when the engine says the item may be deleted for good if the person
    /// chooses so. For display only: the plan decides again.
    public var canDeletePermanently: Bool
    /// True on an app bundle not opened for the engine's unused period (six
    /// months). The engine decides it; the Unused filter reads it.
    public var unused: Bool
    /// The fields of the Files module. Empty for every other module.
    public var files = FilesFields()
    /// "administrator" for an item the root helper found; empty for the person's own.
    public var by = ""
    /// For an item the helper found: the bundle path of its app, the jobs a bundle has the helper stop, and who signed
    /// the bundle. Empty for the person's own items.
    public var appPath = ""
    public var stops: [String] = []
    public var signature = ""
    public var signedBy = ""
    /// On a bundle row that goes to the helper: what the helper removes. Nil for every other row.
    public var administrator: AppAdminBody?
    /// Set by the model, never by the engine: the item is of a system group whose scan stopped part way,
    /// so a plan would refuse it. It cannot be ticked.
    public var incomplete = false
    /// For an `owner-running` item: the bundle id or path of the running owner. Empty otherwise.
    public var ownerID = ""
    /// True when the engine can quit the running owner and open it again.
    public var ownerQuittable = false
    /// Why the owner is running, from the engine: app, path, background, self or other. Empty when unknown.
    public var ownerKind = ""
    /// True for a system item: found, and later moved, by the helper.
    public var isSystem: Bool { by == administratorBy }

    enum CodingKeys: String, CodingKey {
        case kind, version, identifier, developer
        case by, appPath = "app_path", stops, signature, signedBy = "signed_by", administrator
        case canDeletePermanently = "can_delete_permanently", unused
        case id, path, rule, module, group, title, risk, remove, preselected
        case sizeOnDisk = "size_on_disk", nominalSize = "nominal_size", lastUsed = "last_used"
        case partial, blocked, blockedBy = "blocked_by"
        case ownerID = "owner_id", ownerQuittable = "owner_quittable", ownerKind = "owner_kind"
        case command, tool, label, sizeFromTool = "size_from_tool", toolRefuses = "tool_refuses"
        case appKey = "app_key", appKeys = "app_keys", app, appName = "app_name", part, match, holds
        case appDefault = "app_default", viaFinder = "via_finder", note, members, needsHelper = "needs_helper"
    }
    public init(id: String, path: String = "", rule: String = "", module: String = "", group: String = "",
                title: String = "", risk: String = "", remove: String = "", preselected: Bool = false,
                sizeOnDisk: Int64 = 0, nominalSize: Int64 = 0, lastUsed: String? = nil,
                partial: Bool = false, blocked: String = "", blockedBy: String = "",
                command: [String]? = nil, tool: String = "", label: String = "", sizeFromTool: Bool = false,
                toolRefuses: Bool = false, appKey: String = "", appKeys: [String] = [], app: String = "",
                appName: String = "", part: String = "", match: String = "", holds: String = "",
                appDefault: Bool = false, viaFinder: Bool = false, note: String = "",
                canDeletePermanently: Bool = false, unused: Bool = false, files: FilesFields = FilesFields(), by: String = "",
                appPath: String = "", stops: [String] = [], signature: String = "", signedBy: String = "",
                administrator: AppAdminBody? = nil, needsHelper: Bool = false,
                ownerID: String = "", ownerQuittable: Bool = false, ownerKind: String = "", members: [String] = []) {
        self.members = members
        self.ownerID = ownerID; self.ownerQuittable = ownerQuittable; self.ownerKind = ownerKind
        self.needsHelper = needsHelper
        self.unused = unused; self.files = files; self.by = by
        self.appPath = appPath; self.stops = stops; self.signature = signature; self.signedBy = signedBy
        self.administrator = administrator
        self.id = id; self.path = path; self.rule = rule; self.module = module; self.group = group
        self.title = title; self.risk = risk; self.remove = remove; self.preselected = preselected
        self.sizeOnDisk = sizeOnDisk; self.nominalSize = nominalSize; self.lastUsed = lastUsed
        self.partial = partial; self.blocked = blocked; self.blockedBy = blockedBy
        self.command = command; self.tool = tool; self.label = label; self.sizeFromTool = sizeFromTool; self.toolRefuses = toolRefuses
        self.appKey = appKey; self.appKeys = appKeys; self.app = app; self.appName = appName
        self.part = part; self.match = match; self.holds = holds; self.appDefault = appDefault
        self.viaFinder = viaFinder; self.note = note; self.canDeletePermanently = canDeletePermanently
    }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.value(.id, "")
        path = try c.value(.path, "")
        rule = try c.value(.rule, "")
        module = try c.value(.module, "")
        group = try c.value(.group, "")
        title = try c.value(.title, "")
        risk = try c.value(.risk, "")
        remove = try c.value(.remove, "")
        preselected = try c.value(.preselected, false)
        sizeOnDisk = try c.value(.sizeOnDisk, 0)
        nominalSize = try c.value(.nominalSize, 0)
        lastUsed = try c.decodeIfPresent(String.self, forKey: .lastUsed)
        partial = try c.value(.partial, false)
        blocked = try c.value(.blocked, "")
        blockedBy = try c.value(.blockedBy, "")
        ownerID = try c.value(.ownerID, "")
        ownerQuittable = try c.value(.ownerQuittable, false)
        ownerKind = try c.value(.ownerKind, "")
        command = try c.decodeIfPresent([String].self, forKey: .command)
        tool = try c.value(.tool, "")
        label = try c.value(.label, "")
        sizeFromTool = try c.value(.sizeFromTool, false)
        toolRefuses = try c.value(.toolRefuses, false)
        appKey = try c.value(.appKey, "")
        appKeys = try c.value(.appKeys, [])
        app = try c.value(.app, "")
        appName = try c.value(.appName, "")
        part = try c.value(.part, "")
        match = try c.value(.match, "")
        holds = try c.value(.holds, "")
        appDefault = try c.value(.appDefault, false)
        viaFinder = try c.value(.viaFinder, false)
        needsHelper = try c.value(.needsHelper, false)
        note = String(try c.value(.note, "").prefix(Self.maxNoteLength))
        members = Array(try c.value(.members, [String]()).prefix(Self.maxMembers))
        canDeletePermanently = try c.value(.canDeletePermanently, false)
        unused = try c.value(.unused, false)
        files = try FilesFields(from: decoder)
        kind = try c.value(.kind, "")
        version = String(try c.value(.version, "").prefix(Self.maxNoteLength))
        identifier = String(try c.value(.identifier, "").prefix(Self.maxNoteLength))
        developer = String(try c.value(.developer, "").prefix(Self.maxNoteLength))
        by = try c.value(.by, "")
        appPath = try c.value(.appPath, "")
        stops = try c.value(.stops, [])
        signature = try c.value(.signature, "")
        signedBy = try c.value(.signedBy, "")
        administrator = try c.decodeIfPresent(AppAdminBody.self, forKey: .administrator)
    }
}

public struct ItemEvent: Codable, Sendable, Equatable {
    public var requestID: String
    public var item: ItemBody
    enum CodingKeys: String, CodingKey { case requestID = "request_id", item }
    public init(requestID: String, item: ItemBody) { self.requestID = requestID; self.item = item }
}

/// One folder, package or file of the Folder sizes tree of a Files scan. Parents come before their children, and
/// the children of one parent come largest first. The root has id 1 and no parent.
public struct SizeNode: Codable, Identifiable, Equatable, Sendable {
    public var id: Int
    /// The id of the folder this node is in; 0 for the root.
    public var parent: Int
    public var name: String
    /// "folder", "package", "file" or "smaller" (the line that stands for the small items of a folder).
    public var kind: String
    public var onDisk: Int64
    public var logical: Int64
    /// Bytes that are in iCloud only, not on this Mac.
    public var cloud: Int64
    /// How many items the node stands for.
    public var entries: Int64
    /// True when part of the node could not be measured: its size is at least the one shown.
    public var partial: Bool
    /// The item of a node that may go to the Trash, else empty; `why` then says why not.
    public var itemID = ""
    public var why = ""
    public var offeredIn = ""

    enum CodingKeys: String, CodingKey {
        case id, parent, name, kind, onDisk = "size_on_disk", logical = "size", cloud, entries, partial
        case itemID = "item_id", why, offeredIn = "offered_in"
    }
    public init(id: Int, parent: Int = 0, name: String, kind: String, onDisk: Int64, logical: Int64,
                cloud: Int64 = 0, entries: Int64, partial: Bool = false) {
        self.id = id; self.parent = parent; self.name = name; self.kind = kind; self.onDisk = onDisk
        self.logical = logical; self.cloud = cloud; self.entries = entries; self.partial = partial
    }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(Int.self, forKey: .id)
        parent = try c.value(.parent, 0)
        name = try c.decode(String.self, forKey: .name)
        kind = try c.decode(String.self, forKey: .kind)
        onDisk = try c.decode(Int64.self, forKey: .onDisk)
        logical = try c.decode(Int64.self, forKey: .logical)
        cloud = try c.value(.cloud, 0)
        entries = try c.decode(Int64.self, forKey: .entries)
        partial = try c.value(.partial, false)
        itemID = try c.value(.itemID, "")
        why = try c.value(.why, "")
        offeredIn = try c.value(.offeredIn, "")
    }
}

/// A `node` event: one node of the Folder sizes tree.
public struct NodeEvent: Sendable, Equatable {
    public var requestID: String
    public var node: SizeNode
    public init(requestID: String, node: SizeNode) { self.requestID = requestID; self.node = node }
}

public struct NoteBody: Codable, Sendable, Equatable {
    public var rule: String
    public var path: String
    public var reason: String
    /// A short plain-text remark, for the reasons that have one.
    public var detail: String
    /// A size, for the reasons that have one.
    public var bytes: Int64
    public init(rule: String = "", path: String = "", reason: String = "", detail: String = "", bytes: Int64 = 0) {
        self.rule = rule; self.path = path; self.reason = reason; self.detail = detail; self.bytes = bytes
    }
    enum CodingKeys: String, CodingKey { case rule, path, reason, detail, bytes }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        rule = try c.value(.rule, "")
        path = try c.value(.path, "")
        reason = try c.value(.reason, "")
        detail = try c.value(.detail, "")
        bytes = try c.value(.bytes, 0)
    }
}

public struct FreeBody: Codable, Sendable, Equatable {
    public var raw: Int64
    /// Nil when the engine did not send it, as for the free space around a run.
    /// Then no purgeable figure is shown.
    public var withPurgeable: Int64?
    enum CodingKeys: String, CodingKey { case raw, withPurgeable = "with_purgeable" }
    public init(raw: Int64 = 0, withPurgeable: Int64? = nil) { self.raw = raw; self.withPurgeable = withPurgeable }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        raw = try c.value(.raw, 0)
        withPurgeable = try c.decodeIfPresent(Int64.self, forKey: .withPurgeable)
    }
}

public struct GroupBody: Codable, Sendable, Equatable {
    public var id: String
    /// Not sent by older engines.
    public var title: String?
    public var rules: [String]
    public var items: Int
    public var size: Int64
    public var selected: Int
    public var selectedSize: Int64
    /// "ok", "empty", "no-access", "needs-helper" (the helper is not ready) or "incomplete" (a system scan failed part way).
    public var state: String

    enum CodingKeys: String, CodingKey {
        case id, title, rules, items, size, selected, selectedSize = "selected_size", state
    }
    public init(id: String, title: String? = nil, rules: [String] = [], items: Int = 0, size: Int64 = 0,
                selected: Int = 0, selectedSize: Int64 = 0, state: String = "ok") {
        self.id = id; self.title = title; self.rules = rules; self.items = items; self.size = size
        self.selected = selected; self.selectedSize = selectedSize; self.state = state
    }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.value(.id, "")
        title = try c.decodeIfPresent(String.self, forKey: .title)
        rules = try c.value(.rules, [])
        items = try c.value(.items, 0)
        size = try c.value(.size, 0)
        selected = try c.value(.selected, 0)
        selectedSize = try c.value(.selectedSize, 0)
        state = try c.value(.state, "")
    }
}

/// The size and the free space of the volume a measured folder is on.
public struct VolumeBody: Codable, Sendable, Equatable {
    public var total: Int64
    public var free: Int64
    public var freePurgeable: Int64
    enum CodingKeys: String, CodingKey { case total, free, freePurgeable = "free_purgeable" }
    public init(total: Int64, free: Int64, freePurgeable: Int64) {
        self.total = total; self.free = free; self.freePurgeable = freePurgeable
    }
}

public struct ScanDoneEvent: Codable, Sendable, Equatable {
    public var requestID: String
    public var session: String
    /// "finished" or "cancelled".
    public var state: String
    public var notes: [NoteBody]
    public var groups: [GroupBody]
    public var free: FreeBody
    /// Set for a finished scan with sizes.
    public var volume: VolumeBody?
    /// Set for a finished Overview: the final steps, the summary and the startup list.
    public var overview: OverviewDoneBody?

    enum CodingKeys: String, CodingKey { case requestID = "request_id", session, state, notes, groups, free, volume, overview }
    public init(requestID: String, session: String = "", state: String = "finished", notes: [NoteBody] = [],
                groups: [GroupBody] = [], free: FreeBody = FreeBody(), volume: VolumeBody? = nil,
                overview: OverviewDoneBody? = nil) {
        self.requestID = requestID; self.session = session; self.state = state
        self.notes = notes; self.groups = groups; self.free = free; self.volume = volume; self.overview = overview
    }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        requestID = try c.value(.requestID, "")
        session = try c.value(.session, "")
        state = try c.value(.state, "")
        notes = try c.value(.notes, [])
        groups = try c.value(.groups, [])
        free = try c.value(.free, FreeBody())
        volume = try c.decodeIfPresent(VolumeBody.self, forKey: .volume)
        overview = try c.decodeIfPresent(OverviewDoneBody.self, forKey: .overview)
    }
}

public struct AcceptedBody: Codable, Sendable, Equatable {
    public var item: String
    public var action: String
    /// The item belongs to an app that runs and will be asked to quit first.
    public var needsQuit: Bool
    /// "administrator" for an item the helper will move.
    public var by: String
    public var restore: RestoreFacts?
    /// The sentences the confirmation states for this item.
    public var notes: [String] = []
    /// What the plan measured of a Folder sizes item, and when a folder changed this week.
    public var sizeOnDisk: Int64 = 0
    public var entries: Int64 = 0
    public var changed = ""
    public var newest: Int64 = 0
    /// Set for an item that also leaves a cloud.
    public var synced = ""
    public init(item: String, action: String, needsQuit: Bool = false, by: String = "", restore: RestoreFacts? = nil,
                notes: [String] = []) {
        self.item = item; self.action = action; self.needsQuit = needsQuit; self.by = by; self.restore = restore
        self.notes = notes
    }
    enum CodingKeys: String, CodingKey {
        case item, action, needsQuit = "needs_quit", by, restore, notes, sizeOnDisk = "size_on_disk", entries, changed, newest, synced
    }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        item = try c.value(.item, "")
        action = try c.value(.action, "")
        needsQuit = try c.value(.needsQuit, false)
        by = try c.value(.by, "")
        sizeOnDisk = try c.value(.sizeOnDisk, 0)
        newest = try c.value(.newest, 0)
        synced = try c.value(.synced, "")
        entries = try c.value(.entries, 0)
        changed = try c.value(.changed, "")
        restore = try c.decodeIfPresent(RestoreFacts.self, forKey: .restore)
        notes = try c.value(.notes, [String]()).prefix(ItemBody.maxNotes).map { String($0.prefix(ItemBody.maxNoteLength)) }
    }
}

public struct RejectedBody: Codable, Sendable, Equatable {
    public var item: String
    public var reason: String
    public var detail: String
    public var by: String
    public init(item: String, reason: String, detail: String = "", by: String = "") {
        self.item = item; self.reason = reason; self.detail = detail; self.by = by
    }
    enum CodingKeys: String, CodingKey { case item, reason, detail, by }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        item = try c.value(.item, "")
        reason = try c.value(.reason, "")
        detail = try c.value(.detail, "")
        by = try c.value(.by, "")
    }
}

/// What a plan does by one action: the items and the size on disk, as the engine counted them.
public struct PlanTotal: Codable, Sendable, Equatable {
    public var action: String
    public var items: Int
    public var bytes: Int64
    public init(action: String, items: Int = 0, bytes: Int64 = 0) { self.action = action; self.items = items; self.bytes = bytes }
    enum CodingKeys: String, CodingKey { case action, items, bytes }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        action = try c.value(.action, "")
        items = try c.value(.items, 0)
        bytes = try c.value(.bytes, 0)
    }
}

/// For one app of a permanent plan: what is deleted for good and what goes to
/// the Trash. The row with `shared` set holds the parts that several apps
/// claim, which always go to the Trash.
public struct PlanAppTotal: Codable, Sendable, Equatable {
    public var key: String
    public var name: String
    public var shared: Bool
    public var deleteItems: Int
    public var deleteBytes: Int64
    public var trashCount: Int
    public var trashBytes: Int64
    public init(key: String, name: String = "", shared: Bool = false, deleteItems: Int = 0, deleteBytes: Int64 = 0,
                trashCount: Int = 0, trashBytes: Int64 = 0) {
        self.key = key; self.name = name; self.shared = shared; self.deleteItems = deleteItems
        self.deleteBytes = deleteBytes; self.trashCount = trashCount; self.trashBytes = trashBytes
    }
    enum CodingKeys: String, CodingKey {
        case key, name, shared
        case deleteItems = "delete_items", deleteBytes = "delete_bytes", trashCount = "trash_items", trashBytes = "trash_bytes"
    }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        key = try c.value(.key, "")
        name = try c.value(.name, "")
        shared = try c.value(.shared, false)
        deleteItems = try c.value(.deleteItems, 0)
        deleteBytes = try c.value(.deleteBytes, 0)
        trashCount = try c.value(.trashCount, 0)
        trashBytes = try c.value(.trashBytes, 0)
    }
}

/// One open app the plan will quit and open again, with what waits on it.
public struct OwnerQuitBody: Codable, Sendable, Equatable {
    public var bundleID: String
    public var name: String
    public var items: Int
    public var bytes: Int64
    enum CodingKeys: String, CodingKey { case bundleID = "bundle_id", name, items, bytes }
    public init(bundleID: String, name: String = "", items: Int = 0, bytes: Int64 = 0) {
        self.bundleID = bundleID; self.name = name; self.items = items; self.bytes = bytes
    }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        bundleID = try c.value(.bundleID, "")
        name = try c.value(.name, "")
        items = try c.value(.items, 0)
        bytes = try c.value(.bytes, 0)
    }
}

/// An `owner_quit` or `owner_reopen` event of a run.
/// Quit states: quit, gone, still-open, not-sent, would-quit. Reopen states: opened, failed.
public struct OwnerStepEvent: Codable, Sendable, Equatable {
    public var requestID: String
    public var plan: String
    public var bundleID: String
    public var name: String
    public var state: String
    public var detail: String
    enum CodingKeys: String, CodingKey { case requestID = "request_id", plan, bundleID = "bundle_id", name, state, detail }
    public init(requestID: String = "", plan: String, bundleID: String, name: String = "", state: String, detail: String = "") {
        self.requestID = requestID; self.plan = plan; self.bundleID = bundleID
        self.name = name; self.state = state; self.detail = detail
    }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        requestID = try c.value(.requestID, "")
        plan = try c.value(.plan, "")
        bundleID = try c.value(.bundleID, "")
        name = try c.value(.name, "")
        state = try c.value(.state, "")
        detail = try c.value(.detail, "")
    }
}

public struct PlanReadyEvent: Codable, Sendable, Equatable {
    public var requestID: String
    public var plan: String
    public var accepted: [AcceptedBody]
    public var rejected: [RejectedBody]
    /// "delete-permanently" for a permanent plan; empty for a Trash plan.
    public var removal: String
    /// Items and size per action, only for a permanent plan.
    public var totals: [PlanTotal]
    /// Per app, only for a permanent plan.
    public var apps: [PlanAppTotal]
    /// Set for an Overview plan: the startup rows it holds and the ones it left out.
    public var startup: PlanStartupBody?
    /// Set for an Overview plan: the seconds left to run it, counted from this event.
    public var expiresInSeconds: Int?
    /// Set only for a plan made with `quit_apps`: what each app will be asked
    /// and which jobs are stopped, or why the app cannot be quit.
    public var quits: [QuitPlanBody]
    /// Set only for a plan made with `settings_apps`.
    public var settings: [SettingsPlanBody]
    /// Set for a plan that holds items of the Files module.
    public var files: FilesPlanBody?
    /// Set when the plan holds items the root helper will move: their totals and dry run.
    public var administrator: RootPlanPart?
    /// Set with `administrator`: the person's own totals.
    public var person: PersonPlanPart?
    /// Set only for a plan made with `quit_owners`: the open apps Preen will quit and open again.
    public var ownerQuits: [OwnerQuitBody] = []
    enum CodingKeys: String, CodingKey {
        case requestID = "request_id", plan, accepted, rejected, removal, totals, apps, startup
        case expiresInSeconds = "expires_in_seconds", quits, settings, files, administrator, person
        case ownerQuits = "owner_quits"
    }
    public init(requestID: String, plan: String, accepted: [AcceptedBody] = [], rejected: [RejectedBody] = [],
                removal: String = "", totals: [PlanTotal] = [], apps: [PlanAppTotal] = [],
                startup: PlanStartupBody? = nil, expiresInSeconds: Int? = nil,
                quits: [QuitPlanBody] = [], settings: [SettingsPlanBody] = [], files: FilesPlanBody? = nil,
                administrator: RootPlanPart? = nil, person: PersonPlanPart? = nil,
                ownerQuits: [OwnerQuitBody] = []) {
        self.administrator = administrator; self.person = person; self.ownerQuits = ownerQuits
        self.quits = quits; self.settings = settings; self.files = files
        self.requestID = requestID; self.plan = plan; self.accepted = accepted; self.rejected = rejected
        self.removal = removal; self.totals = totals; self.apps = apps
        self.startup = startup; self.expiresInSeconds = expiresInSeconds
    }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        requestID = try c.value(.requestID, "")
        plan = try c.value(.plan, "")
        accepted = try c.value(.accepted, [])
        rejected = try c.value(.rejected, [])
        removal = try c.value(.removal, "")
        totals = try c.value(.totals, [])
        apps = try c.value(.apps, [])
        startup = try c.decodeIfPresent(PlanStartupBody.self, forKey: .startup)
        expiresInSeconds = try c.decodeIfPresent(Int.self, forKey: .expiresInSeconds)
        quits = try c.value(.quits, [])
        settings = try c.value(.settings, [])
        files = try c.decodeIfPresent(FilesPlanBody.self, forKey: .files)
        administrator = try c.decodeIfPresent(RootPlanPart.self, forKey: .administrator)
        person = try c.decodeIfPresent(PersonPlanPart.self, forKey: .person)
        ownerQuits = try c.value(.ownerQuits, [])
    }

    /// True when the plan holds items the helper will move.
    public var hasSystemItems: Bool { (administrator?.items ?? 0) > 0 || accepted.contains { $0.by == administratorBy } }

    /// The action name of an item the plan deletes for good.
    public static let permanentAction = "delete-permanently"

    /// The number of items the plan deletes for good, as the engine counted
    /// it. Never added up from the rows.
    public var permanentItems: Int {
        totals.first { $0.action == Self.permanentAction }?.items
            ?? accepted.filter { $0.action == Self.permanentAction }.count
    }
    public var permanentBytes: Int64 { totals.first { $0.action == Self.permanentAction }?.bytes ?? 0 }
    /// What goes to the Trash by the plan: every action that is not a delete, a
    /// delete for good or a tool's command (the Trash action and the Finder's).
    private var movedTotals: [PlanTotal] { totals.filter { ![Self.permanentAction, "delete", "command"].contains($0.action) } }
    public var trashCount: Int { movedTotals.reduce(0) { $0 + $1.items } }
    public var trashBytes: Int64 { movedTotals.reduce(0) { $0 + $1.bytes } }
}

public struct ResultEvent: Codable, Sendable, Equatable {
    public var requestID: String
    public var item: String
    public var path: String
    public var state: String
    public var reason: String
    public var bytes: Int64
    public var dryRun: Bool
    public var trashedTo: String
    /// Why a command item failed, in plain words, when the engine says.
    public var detail: String
    /// "delete-permanently" for an item the plan deleted for good; empty otherwise.
    public var action: String
    /// "administrator" for an item the helper moved.
    public var by: String
    public var restore: RestoreFacts?
    /// The id of the helper's log line, when the helper gave one: what a restore names.
    public var record: String
    /// For the result of a bundle that did not move: the jobs Preen stopped, and the engine's sentence about them.
    public var stoppedJobs: [String]
    public var stoppedText: String

    enum CodingKeys: String, CodingKey {
        case requestID = "request_id", item, path, state, reason, bytes
        case dryRun = "dry_run", trashedTo = "trashed_to", detail, action, by, restore, record
        case stoppedJobs = "stopped_jobs", stoppedText = "stopped_text"
    }
    public init(requestID: String, item: String, path: String = "", state: String = "", reason: String = "",
                bytes: Int64 = 0, dryRun: Bool = false, trashedTo: String = "", detail: String = "",
                action: String = "", by: String = "", restore: RestoreFacts? = nil, record: String = "",
                stoppedJobs: [String] = [], stoppedText: String = "") {
        self.stoppedJobs = stoppedJobs; self.stoppedText = stoppedText
        self.by = by; self.restore = restore; self.record = record
        self.requestID = requestID; self.item = item; self.path = path; self.state = state
        self.reason = reason; self.bytes = bytes; self.dryRun = dryRun; self.trashedTo = trashedTo
        self.detail = detail; self.action = action
    }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        requestID = try c.value(.requestID, "")
        item = try c.value(.item, "")
        path = try c.value(.path, "")
        state = try c.value(.state, "")
        reason = try c.value(.reason, "")
        bytes = try c.value(.bytes, 0)
        dryRun = try c.value(.dryRun, false)
        trashedTo = try c.value(.trashedTo, "")
        detail = try c.value(.detail, "")
        action = try c.value(.action, "")
        by = try c.value(.by, "")
        restore = try c.decodeIfPresent(RestoreFacts.self, forKey: .restore)
        record = try c.value(.record, "")
        stoppedJobs = try c.value(.stoppedJobs, [])
        stoppedText = try c.value(.stoppedText, "")
    }
}

public struct SummaryBody: Codable, Sendable, Equatable {
    public var deleted: Int
    public var trashed: Int
    public var skipped: Int
    public var failed: Int
    public var freedBytes: Int64
    public var trashedBytes: Int64
    public var dryRun: Bool
    /// A part of `deleted` and `freedBytes`: the items deleted for good.
    public var deletedPermanently: Int
    public var deletedPermanentlyBytes: Int64
    /// The apps that were asked to quit and the apps whose permissions and
    /// settings were handled, in a real run.
    public var quits: Int
    public var settings: Int
    /// A line about the run as a whole that the person must read. Empty for most runs.
    public var note = ""

    enum CodingKeys: String, CodingKey {
        case quits, settings, note
        case deleted, trashed, skipped, failed
        case freedBytes = "freed_bytes", trashedBytes = "trashed_bytes", dryRun = "dry_run"
        case deletedPermanently = "deleted_permanently", deletedPermanentlyBytes = "deleted_permanently_bytes"
    }
    public init(deleted: Int = 0, trashed: Int = 0, skipped: Int = 0, failed: Int = 0,
                freedBytes: Int64 = 0, trashedBytes: Int64 = 0, dryRun: Bool = false,
                deletedPermanently: Int = 0, deletedPermanentlyBytes: Int64 = 0, quits: Int = 0, settings: Int = 0,
                note: String = "") {
        self.note = note
        self.quits = quits; self.settings = settings
        self.deleted = deleted; self.trashed = trashed; self.skipped = skipped; self.failed = failed
        self.freedBytes = freedBytes; self.trashedBytes = trashedBytes; self.dryRun = dryRun
        self.deletedPermanently = deletedPermanently; self.deletedPermanentlyBytes = deletedPermanentlyBytes
    }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        deleted = try c.value(.deleted, 0)
        trashed = try c.value(.trashed, 0)
        skipped = try c.value(.skipped, 0)
        failed = try c.value(.failed, 0)
        freedBytes = try c.value(.freedBytes, 0)
        trashedBytes = try c.value(.trashedBytes, 0)
        dryRun = try c.value(.dryRun, false)
        deletedPermanently = try c.value(.deletedPermanently, 0)
        deletedPermanentlyBytes = try c.value(.deletedPermanentlyBytes, 0)
        quits = try c.value(.quits, 0)
        settings = try c.value(.settings, 0)
        note = String(try c.value(.note, "").prefix(ItemBody.maxNoteLength))
    }
}

/// The code and message of a failure reported inside another event.
public struct ErrorBody: Codable, Sendable, Equatable {
    public var code: String
    public var message: String
    public init(code: String, message: String = "") { self.code = code; self.message = message }
    enum CodingKeys: String, CodingKey { case code, message }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        code = try c.value(.code, "")
        message = try c.value(.message, "")
    }
}

public struct RunDoneEvent: Codable, Sendable, Equatable {
    public var requestID: String
    public var summary: SummaryBody
    /// Set when the run failed after items were reported; the summary holds the totals so far.
    public var error: ErrorBody?
    /// Free space before and after a real run, raw only. Absent for a dry run
    /// and when the engine could not measure it.
    public var freeBefore: FreeBody?
    public var freeAfter: FreeBody?
    /// Set for an Overview plan: how its startup rows ended.
    public var startup: StartupTotals?
    /// The root part of the run on its own, when the plan held system items.
    public var administrator: RootRunPart?
    /// True after a real run of a plan with apps: the list of apps is read again.
    public var rescan = false
    enum CodingKeys: String, CodingKey {
        case requestID = "request_id", summary, error, freeBefore = "free_before", freeAfter = "free_after", startup, administrator, rescan
    }
    public init(requestID: String, summary: SummaryBody, error: ErrorBody? = nil,
                freeBefore: FreeBody? = nil, freeAfter: FreeBody? = nil, startup: StartupTotals? = nil,
                administrator: RootRunPart? = nil, rescan: Bool = false) {
        self.administrator = administrator; self.rescan = rescan
        self.requestID = requestID; self.summary = summary; self.error = error
        self.freeBefore = freeBefore; self.freeAfter = freeAfter; self.startup = startup
    }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        requestID = try c.value(.requestID, "")
        summary = try c.value(.summary, SummaryBody())
        error = try c.decodeIfPresent(ErrorBody.self, forKey: .error)
        freeBefore = try c.decodeIfPresent(FreeBody.self, forKey: .freeBefore)
        freeAfter = try c.decodeIfPresent(FreeBody.self, forKey: .freeAfter)
        startup = try c.decodeIfPresent(StartupTotals.self, forKey: .startup)
        administrator = try c.decodeIfPresent(RootRunPart.self, forKey: .administrator)
        rescan = try c.value(.rescan, false)
    }
}

public struct IgnoreEvent: Codable, Sendable, Equatable {
    public var requestID: String
    public var module: String
    public var paths: [String]
    enum CodingKeys: String, CodingKey { case requestID = "request_id", module, paths }
    public init(requestID: String, module: String, paths: [String] = []) {
        self.requestID = requestID; self.module = module; self.paths = paths
    }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        requestID = try c.value(.requestID, "")
        module = try c.value(.module, "")
        paths = try c.value(.paths, [])
    }
}

/// The answer to a roots request: the folders searched for a module.
public struct RootsEvent: Codable, Sendable, Equatable {
    public var requestID: String
    public var module: String
    public var paths: [String]
    enum CodingKeys: String, CodingKey { case requestID = "request_id", module, paths }
    public init(requestID: String, module: String, paths: [String] = []) {
        self.requestID = requestID; self.module = module; self.paths = paths
    }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        requestID = try c.value(.requestID, "")
        module = try c.value(.module, "")
        paths = try c.value(.paths, [])
    }
}

public struct StatusLocation: Codable, Sendable, Equatable {
    public var id: String
    public var title: String
    /// "readable", "not readable" or "not present".
    public var state: String
    public init(id: String, title: String = "", state: String = "") {
        self.id = id; self.title = title; self.state = state
    }
    enum CodingKeys: String, CodingKey { case id, title, state }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.value(.id, "")
        title = try c.value(.title, "")
        state = try c.value(.state, "")
    }
}

public struct StatusEvent: Codable, Sendable, Equatable {
    public var requestID: String
    public var version: String
    /// "granted", "denied" or "unknown".
    public var fullDiskAccess: String
    public var locations: [StatusLocation]
    /// The engine's operations log. Empty from older engines or when it keeps none.
    public var logPath: String
    enum CodingKeys: String, CodingKey {
        case requestID = "request_id", version, fullDiskAccess = "full_disk_access", locations, logPath = "log_path"
    }
    public init(requestID: String, version: String = "", fullDiskAccess: String = "unknown",
                locations: [StatusLocation] = [], logPath: String = "") {
        self.requestID = requestID; self.version = version
        self.fullDiskAccess = fullDiskAccess; self.locations = locations; self.logPath = logPath
    }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        requestID = try c.value(.requestID, "")
        version = try c.value(.version, "")
        fullDiskAccess = try c.value(.fullDiskAccess, "unknown")
        locations = try c.value(.locations, [])
        logPath = try c.value(.logPath, "")
    }
}

public struct ErrorEvent: Codable, Sendable, Equatable {
    /// Empty when the engine could not tell which request was meant.
    public var requestID: String
    public var code: String
    public var message: String
    enum CodingKeys: String, CodingKey { case requestID = "request_id", code, message }
    public init(requestID: String = "", code: String, message: String = "") {
        self.requestID = requestID; self.code = code; self.message = message
    }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        requestID = try c.value(.requestID, "")
        code = try c.value(.code, "")
        message = try c.value(.message, "")
    }
}

// MARK: Memory

/// The memory figures of one moment. All sizes are bytes.
public struct MemoryStats: Codable, Sendable, Equatable {
    public var installed: UInt64
    public var app: UInt64
    public var wired: UInt64
    public var compressed: UInt64
    public var cached: UInt64
    public var free: UInt64
    public var used: UInt64
    public var swapUsed: UInt64
    public var swapTotal: UInt64
    /// "normal", "warning" or "critical".
    public var pressure: String

    enum CodingKeys: String, CodingKey {
        case installed, app, wired, compressed, cached, free, used
        case swapUsed = "swap_used", swapTotal = "swap_total", pressure
    }
    public init(installed: UInt64 = 0, app: UInt64 = 0, wired: UInt64 = 0, compressed: UInt64 = 0, cached: UInt64 = 0,
                free: UInt64 = 0, used: UInt64 = 0, swapUsed: UInt64 = 0, swapTotal: UInt64 = 0, pressure: String = "") {
        self.installed = installed; self.app = app; self.wired = wired; self.compressed = compressed
        self.cached = cached; self.free = free; self.used = used
        self.swapUsed = swapUsed; self.swapTotal = swapTotal; self.pressure = pressure
    }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        installed = try c.value(.installed, 0)
        app = try c.value(.app, 0)
        wired = try c.value(.wired, 0)
        compressed = try c.value(.compressed, 0)
        cached = try c.value(.cached, 0)
        free = try c.value(.free, 0)
        used = try c.value(.used, 0)
        swapUsed = try c.value(.swapUsed, 0)
        swapTotal = try c.value(.swapTotal, 0)
        pressure = try c.value(.pressure, "")
    }
}

/// One consumer of a memory snapshot: an app with all its processes, or one
/// lone process. `id` is the engine's name for the row; a request names it
/// together with its snapshot. The processes and the bundle's path stay with
/// the engine: the app neither keeps nor sends them.
public struct MemoryRow: Codable, Sendable, Equatable, Identifiable {
    public var id: String
    public var name: String
    public var bundleID: String
    public var footprint: UInt64
    /// The footprint as a fraction of installed memory, 0 to 1.
    public var share: Double
    public var quittable: Bool
    /// Why the row has no Quit, as the engine says it. Empty for a quittable row.
    public var whyNot: String

    enum CodingKeys: String, CodingKey {
        case id, name, bundleID = "bundle_id", footprint, share, quittable, whyNot = "why_not"
    }
    public init(id: String, name: String = "", bundleID: String = "", footprint: UInt64 = 0, share: Double = 0,
                quittable: Bool = false, whyNot: String = "") {
        self.id = id; self.name = name; self.bundleID = bundleID; self.footprint = footprint
        self.share = share; self.quittable = quittable; self.whyNot = whyNot
    }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.value(.id, "")
        name = try c.value(.name, "")
        bundleID = try c.value(.bundleID, "")
        footprint = try c.value(.footprint, 0)
        share = try c.value(.share, 0)
        quittable = try c.value(.quittable, false)
        whyNot = try c.value(.whyNot, "")
    }
}

/// The answer to a memory request.
public struct MemoryEvent: Codable, Sendable, Equatable {
    public var requestID: String
    /// The name of the snapshot; a quit names it.
    public var snapshot: String
    /// RFC 3339 text.
    public var taken: String
    public var stats: MemoryStats
    public var rows: [MemoryRow]
    /// How many processes could not be read, so are not listed.
    public var unread: Int

    enum CodingKeys: String, CodingKey { case requestID = "request_id", snapshot, taken, stats, rows, unread }
    public init(requestID: String, snapshot: String = "", taken: String = "", stats: MemoryStats = MemoryStats(),
                rows: [MemoryRow] = [], unread: Int = 0) {
        self.requestID = requestID; self.snapshot = snapshot; self.taken = taken
        self.stats = stats; self.rows = rows; self.unread = unread
    }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        requestID = try c.value(.requestID, "")
        snapshot = try c.value(.snapshot, "")
        taken = try c.value(.taken, "")
        stats = try c.value(.stats, MemoryStats())
        rows = try c.value(.rows, [])
        unread = try c.value(.unread, 0)
    }
}

/// The capability an engine lists when it answers `vitals`.
public let vitalsCapability = "vitals"

/// The answer to a vitals request: the figures of the menu bar panel besides memory.
/// The memory part of the event is not decoded here; the panel keeps its memory request.
public struct VitalsEvent: Codable, Sendable, Equatable {
    public struct Disk: Codable, Sendable, Equatable {
        public var total: Int64
        public var free: Int64
        public var freePurgeable: Int64
        enum CodingKeys: String, CodingKey { case total, free, freePurgeable = "free_purgeable" }
        public init(total: Int64 = 0, free: Int64 = 0, freePurgeable: Int64 = 0) {
            self.total = total; self.free = free; self.freePurgeable = freePurgeable
        }
        public init(from decoder: Decoder) throws {
            let c = try decoder.container(keyedBy: CodingKeys.self)
            total = try c.value(.total, 0); free = try c.value(.free, 0); freePurgeable = try c.value(.freePurgeable, 0)
        }
    }

    public struct CPU: Codable, Sendable, Equatable {
        /// Nil while the engine has only one sample.
        public var percent: Double?
        public var uptimeSeconds: Int64
        enum CodingKeys: String, CodingKey { case percent, uptimeSeconds = "uptime_seconds" }
        public init(percent: Double? = nil, uptimeSeconds: Int64 = 0) {
            self.percent = percent; self.uptimeSeconds = uptimeSeconds
        }
        public init(from decoder: Decoder) throws {
            let c = try decoder.container(keyedBy: CodingKeys.self)
            percent = try c.decodeIfPresent(Double.self, forKey: .percent)
            uptimeSeconds = try c.value(.uptimeSeconds, 0)
        }
    }

    public struct Battery: Codable, Sendable, Equatable {
        public var present: Bool
        public var percent: Int
        public var charging: Bool
        public var onBattery: Bool
        /// Until empty on battery, until full while charging.
        public var minutesLeft: Int?
        enum CodingKeys: String, CodingKey {
            case present, percent, charging, onBattery = "on_battery", minutesLeft = "minutes_left"
        }
        public init(present: Bool = false, percent: Int = 0, charging: Bool = false, onBattery: Bool = false,
                    minutesLeft: Int? = nil) {
            self.present = present; self.percent = percent; self.charging = charging; self.onBattery = onBattery
            self.minutesLeft = minutesLeft
        }
        public init(from decoder: Decoder) throws {
            let c = try decoder.container(keyedBy: CodingKeys.self)
            present = try c.value(.present, false)
            percent = try c.value(.percent, 0)
            charging = try c.value(.charging, false)
            onBattery = try c.value(.onBattery, false)
            minutesLeft = try c.decodeIfPresent(Int.self, forKey: .minutesLeft)
        }
    }

    public struct Trash: Codable, Sendable, Equatable {
        public var bytes: Int64
        /// "ok", "no-access" or "partial".
        public var state: String
        /// RFC 3339 text.
        public var measuredAt: String
        enum CodingKeys: String, CodingKey { case bytes, state, measuredAt = "measured_at" }
        public init(bytes: Int64 = 0, state: String = "ok", measuredAt: String = "") {
            self.bytes = bytes; self.state = state; self.measuredAt = measuredAt
        }
        public init(from decoder: Decoder) throws {
            let c = try decoder.container(keyedBy: CodingKeys.self)
            bytes = try c.value(.bytes, 0); state = try c.value(.state, ""); measuredAt = try c.value(.measuredAt, "")
        }
    }

    public struct Network: Codable, Sendable, Equatable {
        /// Bytes a second; nil until the engine has two samples.
        public var inBps: Double?
        public var outBps: Double?
        enum CodingKeys: String, CodingKey { case inBps = "in_bps", outBps = "out_bps" }
        public init(inBps: Double? = nil, outBps: Double? = nil) { self.inBps = inBps; self.outBps = outBps }
        public init(from decoder: Decoder) throws {
            let c = try decoder.container(keyedBy: CodingKeys.self)
            inBps = try c.decodeIfPresent(Double.self, forKey: .inBps)
            outBps = try c.decodeIfPresent(Double.self, forKey: .outBps)
        }
    }

    public var requestID: String
    public var disk: Disk?
    public var cpu: CPU?
    public var battery: Battery?
    /// Nil when the request did not ask for the Trash, or the engine could not read it.
    public var trash: Trash?
    public var network: Network?
    /// The memory pressure, "normal", "warning" or "critical", read from `memory.pressure`.
    /// Nil when the engine sent no memory part or no pressure in it. The other memory fields are not read.
    public var pressure: String?

    enum CodingKeys: String, CodingKey { case requestID = "request_id", disk, cpu, battery, trash, network, memory }
    enum MemoryKeys: String, CodingKey { case pressure }
    public init(requestID: String, disk: Disk? = nil, cpu: CPU? = nil, battery: Battery? = nil,
                trash: Trash? = nil, network: Network? = nil, pressure: String? = nil) {
        self.requestID = requestID; self.disk = disk; self.cpu = cpu; self.battery = battery
        self.trash = trash; self.network = network; self.pressure = pressure
    }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        requestID = try c.value(.requestID, "")
        disk = try c.decodeIfPresent(Disk.self, forKey: .disk)
        cpu = try c.decodeIfPresent(CPU.self, forKey: .cpu)
        battery = try c.decodeIfPresent(Battery.self, forKey: .battery)
        trash = try c.decodeIfPresent(Trash.self, forKey: .trash)
        network = try c.decodeIfPresent(Network.self, forKey: .network)
        if c.contains(.memory), try !c.decodeNil(forKey: .memory) {
            let m = try c.nestedContainer(keyedBy: MemoryKeys.self, forKey: .memory)
            pressure = try m.decodeIfPresent(String.self, forKey: .pressure)
        } else {
            pressure = nil
        }
    }
    public func encode(to encoder: Encoder) throws {
        var c = encoder.container(keyedBy: CodingKeys.self)
        try c.encode(requestID, forKey: .requestID)
        try c.encodeIfPresent(disk, forKey: .disk)
        try c.encodeIfPresent(cpu, forKey: .cpu)
        try c.encodeIfPresent(battery, forKey: .battery)
        try c.encodeIfPresent(trash, forKey: .trash)
        try c.encodeIfPresent(network, forKey: .network)
        if let pressure {
            var m = c.nestedContainer(keyedBy: MemoryKeys.self, forKey: .memory)
            try m.encode(pressure, forKey: .pressure)
        }
    }
}

/// The end of a quit. `state` is quit, still-running, gone, refused or failed.
/// `before` and `after` are the figures around the request, absent when no
/// request was sent.
public struct QuitDoneEvent: Codable, Sendable, Equatable {
    public var requestID: String
    public var state: String
    public var reason: String
    public var detail: String
    public var name: String
    public var bundleID: String
    public var force: Bool
    public var before: MemoryStats?
    public var after: MemoryStats?

    enum CodingKeys: String, CodingKey {
        case requestID = "request_id", state, reason, detail, name, bundleID = "bundle_id", force, before, after
    }
    public init(requestID: String, state: String = "", reason: String = "", detail: String = "", name: String = "",
                bundleID: String = "", force: Bool = false, before: MemoryStats? = nil, after: MemoryStats? = nil) {
        self.requestID = requestID; self.state = state; self.reason = reason; self.detail = detail
        self.name = name; self.bundleID = bundleID; self.force = force; self.before = before; self.after = after
    }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        requestID = try c.value(.requestID, "")
        state = try c.value(.state, "")
        reason = try c.value(.reason, "")
        detail = try c.value(.detail, "")
        name = try c.value(.name, "")
        bundleID = try c.value(.bundleID, "")
        force = try c.value(.force, false)
        before = try c.decodeIfPresent(MemoryStats.self, forKey: .before)
        after = try c.decodeIfPresent(MemoryStats.self, forKey: .after)
    }
}

/// The end of a free. `state` is done, refused or failed; `exit` is the exit
/// status of the command, or -1 when it did not run.
public struct FreeDoneEvent: Codable, Sendable, Equatable {
    public var requestID: String
    public var state: String
    public var reason: String
    public var detail: String
    public var exit: Int
    public var before: MemoryStats?
    public var after: MemoryStats?

    enum CodingKeys: String, CodingKey { case requestID = "request_id", state, reason, detail, exit, before, after }
    public init(requestID: String, state: String = "", reason: String = "", detail: String = "", exit: Int = -1,
                before: MemoryStats? = nil, after: MemoryStats? = nil) {
        self.requestID = requestID; self.state = state; self.reason = reason; self.detail = detail
        self.exit = exit; self.before = before; self.after = after
    }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        requestID = try c.value(.requestID, "")
        state = try c.value(.state, "")
        reason = try c.value(.reason, "")
        detail = try c.value(.detail, "")
        exit = try c.value(.exit, -1)
        before = try c.decodeIfPresent(MemoryStats.self, forKey: .before)
        after = try c.decodeIfPresent(MemoryStats.self, forKey: .after)
    }
}

// MARK: Startup

/// One row of a startup snapshot (core/serve/startup.go). `id` is the engine's
/// name for the row inside one snapshot; a change names it with the snapshot.
/// The engine never sends a job's arguments or environment, so there is no
/// field for them here.
public struct StartupRowBody: Codable, Sendable, Equatable, Identifiable {
    public var id: String
    /// agent, daemon, app-service or login-helper.
    public var kind: String
    /// user, all-users or system.
    public var scope: String
    public var label: String
    public var plist: String
    public var state: String
    public var detail: String
    public var app: String
    public var appName: String
    public var apps: [String]
    public var match: String
    public var goneApp: String
    public var program: String
    public var script: String
    public var programHidden: Bool
    /// present, missing or unknown.
    public var programState: String
    public var starts: [String]
    /// on, off or unknown.
    public var enabled: String
    public var loaded: String
    public var loadedFrom: String
    /// yes, no or unknown.
    public var running: String
    public var pid: Int
    public var broken: Bool
    public var brokenWhy: String
    /// you, administrator, system-settings, with-app or nobody.
    public var change: String
    /// The first lock that holds. Empty when the row is not locked.
    public var whyNot: String
    public var locks: [String]
    // The fields below are sent with the capability `startup-root`. An older engine sends none of them.
    /// "administrator" for a row of the whole Mac that the helper read; empty for the person's own.
    public var by: String
    /// apple, developer-id, app-store, ad-hoc, unsigned, broken or unknown. Empty when the engine did not check.
    public var signature: String
    /// The organisation of the program's certificate, when it has one.
    public var signedBy: String
    /// What a root row offers: disable, enable and remove. Only these are offered by the window.
    public var actions: [String]
    /// A word for why a row offers nothing when it is not locked: `name` for a file whose name is not its label.
    public var noAction: String
    /// What the program and the app of the row may do (privacy grants), shown and never changed here.
    public var grants: [StartupGrant]
    /// `ok`, or `unknown` when a privacy source could not be read.
    public var grantsState: String
    public var grantsReason: String
    /// True for a row that can be switched off but not on again by Preen: its program is not the system's own.
    public var oneWay: Bool

    enum CodingKeys: String, CodingKey {
        case id, kind, scope, label, plist, state, detail, app, appName = "app_name", apps, match
        case goneApp = "gone_app", program, script, programHidden = "program_hidden", programState = "program_state"
        case starts, enabled, loaded, loadedFrom = "loaded_from", running, pid, broken
        case brokenWhy = "broken_why", change, whyNot = "why_not", locks
        case by, signature, signedBy = "signed_by", actions, noAction = "no_action", grants
        case grantsState = "grants_state", grantsReason = "grants_reason", oneWay = "one_way"
    }

    public init(id: String, kind: String = "agent", scope: String = "user", label: String = "", plist: String = "",
                state: String = "ok", detail: String = "", app: String = "", appName: String = "", apps: [String] = [],
                match: String = "", goneApp: String = "", program: String = "", script: String = "",
                programHidden: Bool = false, programState: String = "present", starts: [String] = [],
                enabled: String = "on", loaded: String = "yes", loadedFrom: String = "", running: String = "no",
                pid: Int = 0, broken: Bool = false, brokenWhy: String = "", change: String = "you",
                whyNot: String = "", locks: [String] = [], by: String = "", signature: String = "", signedBy: String = "",
                actions: [String] = [], noAction: String = "", grants: [StartupGrant] = [], grantsState: String = "",
                grantsReason: String = "", oneWay: Bool = false) {
        self.oneWay = oneWay
        self.by = by; self.signature = signature; self.signedBy = signedBy; self.actions = actions; self.noAction = noAction
        self.grants = grants; self.grantsState = grantsState; self.grantsReason = grantsReason
        self.id = id; self.kind = kind; self.scope = scope; self.label = label; self.plist = plist
        self.state = state; self.detail = detail; self.app = app; self.appName = appName; self.apps = apps
        self.match = match; self.goneApp = goneApp; self.program = program; self.script = script
        self.programHidden = programHidden; self.programState = programState; self.starts = starts
        self.enabled = enabled; self.loaded = loaded; self.loadedFrom = loadedFrom; self.running = running
        self.pid = pid; self.broken = broken; self.brokenWhy = brokenWhy; self.change = change
        self.whyNot = whyNot; self.locks = locks
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.value(.id, "")
        kind = try c.value(.kind, "")
        scope = try c.value(.scope, "")
        label = try c.value(.label, "")
        plist = try c.value(.plist, "")
        state = try c.value(.state, "")
        detail = try c.value(.detail, "")
        app = try c.value(.app, "")
        appName = try c.value(.appName, "")
        apps = try c.value(.apps, [])
        match = try c.value(.match, "")
        goneApp = try c.value(.goneApp, "")
        program = try c.value(.program, "")
        script = try c.value(.script, "")
        programHidden = try c.value(.programHidden, false)
        programState = try c.value(.programState, "")
        starts = try c.value(.starts, [])
        enabled = try c.value(.enabled, "")
        loaded = try c.value(.loaded, "")
        loadedFrom = try c.value(.loadedFrom, "")
        running = try c.value(.running, "")
        pid = try c.value(.pid, 0)
        broken = try c.value(.broken, false)
        brokenWhy = try c.value(.brokenWhy, "")
        change = try c.value(.change, "")
        whyNot = try c.value(.whyNot, "")
        locks = try c.value(.locks, [])
        by = try c.value(.by, "")
        signature = try c.value(.signature, "")
        signedBy = try c.value(.signedBy, "")
        actions = try c.value(.actions, [])
        noAction = try c.value(.noAction, "")
        grants = try c.value(.grants, [])
        grantsState = try c.value(.grantsState, "")
        grantsReason = try c.value(.grantsReason, "")
        oneWay = try c.value(.oneWay, false)
    }
}

/// One privacy grant of the program or of the app of a startup row: shown, never changed from the Startup screen.
public struct StartupGrant: Codable, Sendable, Equatable {
    /// `program` or `app`.
    public var from: String
    /// Apple's name for the permission, as System Settings shows it.
    public var name: String
    /// allowed, denied, limited, has-settings or unknown.
    public var state: String
    enum CodingKeys: String, CodingKey { case from, name, state }
    public init(from: String, name: String, state: String = "allowed") { self.from = from; self.name = name; self.state = state }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        from = try c.value(.from, ""); name = try c.value(.name, ""); state = try c.value(.state, "")
    }
}

/// The lines of the list that are not rows.
public struct StartupNotes: Codable, Sendable, Equatable {
    public var appleJobs: Int
    public var appleJobsKnown: Bool
    public var staleOverrides: Int
    public var staleOverridesKnown: Bool
    /// The engine's sentence about Open at Login entries, which it cannot list.
    public var openAtLogin: String
    public var indexIncomplete: [String]
    public var loginRecordsUnread: Int
    public var lines: [String]
    /// Why the helper's rows could not be read (`busy`, `no-answer`, ...). Empty when they were, or when no helper was asked.
    public var rootReason: String

    enum CodingKeys: String, CodingKey {
        case appleJobs = "apple_jobs", appleJobsKnown = "apple_jobs_known", staleOverrides = "stale_overrides"
        case staleOverridesKnown = "stale_overrides_known", openAtLogin = "open_at_login"
        case indexIncomplete = "index_incomplete", loginRecordsUnread = "login_records_unread", lines
        case rootReason = "root_reason"
    }
    public init(appleJobs: Int = 0, appleJobsKnown: Bool = false, staleOverrides: Int = 0, staleOverridesKnown: Bool = false,
                openAtLogin: String = "", indexIncomplete: [String] = [], loginRecordsUnread: Int = 0, lines: [String] = [],
                rootReason: String = "") {
        self.rootReason = rootReason
        self.appleJobs = appleJobs; self.appleJobsKnown = appleJobsKnown; self.staleOverrides = staleOverrides
        self.staleOverridesKnown = staleOverridesKnown; self.openAtLogin = openAtLogin
        self.indexIncomplete = indexIncomplete; self.loginRecordsUnread = loginRecordsUnread; self.lines = lines
    }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        appleJobs = try c.value(.appleJobs, 0)
        appleJobsKnown = try c.value(.appleJobsKnown, false)
        staleOverrides = try c.value(.staleOverrides, 0)
        staleOverridesKnown = try c.value(.staleOverridesKnown, false)
        openAtLogin = try c.value(.openAtLogin, "")
        indexIncomplete = try c.value(.indexIncomplete, [])
        loginRecordsUnread = try c.value(.loginRecordsUnread, 0)
        lines = try c.value(.lines, [])
        rootReason = try c.value(.rootReason, "")
    }
}

/// The answer to a startup request.
public struct StartupEvent: Codable, Sendable, Equatable {
    public var requestID: String
    /// The name of the snapshot; a change names it.
    public var snapshot: String
    /// RFC 3339 text.
    public var taken: String
    public var rows: [StartupRowBody]
    public var notes: StartupNotes

    enum CodingKeys: String, CodingKey { case requestID = "request_id", snapshot, taken, rows, notes }
    public init(requestID: String, snapshot: String = "", taken: String = "", rows: [StartupRowBody] = [],
                notes: StartupNotes = StartupNotes()) {
        self.requestID = requestID; self.snapshot = snapshot; self.taken = taken; self.rows = rows; self.notes = notes
    }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        requestID = try c.value(.requestID, "")
        snapshot = try c.value(.snapshot, "")
        taken = try c.value(.taken, "")
        rows = try c.value(.rows, [])
        notes = try c.value(.notes, StartupNotes())
    }
}

/// One form of launchctl that a change ran, with its exit status.
public struct StartupRun: Codable, Sendable, Equatable {
    public var form: String
    public var exit: Int
    public init(form: String = "", exit: Int = 0) { self.form = form; self.exit = exit }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        form = try c.value(.form, "")
        exit = try c.value(.exit, 0)
    }
    enum CodingKeys: String, CodingKey { case form, exit }
}

/// The end of a startup change. `state` is done, failed or refused; `reason`
/// says why for the last two. `enabled` and `loaded` are the row's state read
/// again after the change.
public struct StartupDoneEvent: Codable, Sendable, Equatable {
    public var requestID: String
    public var action: String
    public var state: String
    public var reason: String
    public var detail: String
    public var dryRun: Bool
    public var label: String
    public var kind: String
    public var scope: String
    public var app: String
    public var appName: String
    public var program: String
    public var script: String
    public var would: [String]
    public var runs: [StartupRun]
    public var enabled: String
    public var loaded: String
    public var trashedTo: String
    // The fields below come with a change made by the helper (`startup-root`).
    /// "administrator" when the helper made the change.
    public var by: String
    public var running: String
    /// What was done, in order, as the helper says it.
    public var steps: [String]
    /// The files that went to the Trash.
    public var moved: [String]
    /// The helper's records of those moves: what a restore names.
    public var records: [String]
    public var restore: RestoreFacts?
    public var stopped: Bool
    /// True when the list is old after this change: read it again before any further action.
    public var refresh: Bool

    enum CodingKeys: String, CodingKey {
        case requestID = "request_id", action, state, reason, detail, dryRun = "dry_run", label, kind, scope, app
        case appName = "app_name", program, script, would, runs, enabled, loaded, trashedTo = "trashed_to"
        case by, running, steps, moved, records, restore, stopped, refresh
    }
    public init(requestID: String, action: String = "", state: String = "", reason: String = "", detail: String = "",
                dryRun: Bool = false, label: String = "", kind: String = "", scope: String = "", app: String = "",
                appName: String = "", program: String = "", script: String = "", would: [String] = [],
                runs: [StartupRun] = [], enabled: String = "", loaded: String = "", trashedTo: String = "",
                by: String = "", running: String = "", steps: [String] = [], moved: [String] = [], records: [String] = [],
                restore: RestoreFacts? = nil, stopped: Bool = false, refresh: Bool = false) {
        self.by = by; self.running = running; self.steps = steps; self.moved = moved; self.records = records
        self.restore = restore; self.stopped = stopped; self.refresh = refresh
        self.requestID = requestID; self.action = action; self.state = state; self.reason = reason
        self.detail = detail; self.dryRun = dryRun; self.label = label; self.kind = kind; self.scope = scope
        self.app = app; self.appName = appName; self.program = program; self.script = script; self.would = would
        self.runs = runs; self.enabled = enabled; self.loaded = loaded; self.trashedTo = trashedTo
    }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        requestID = try c.value(.requestID, "")
        action = try c.value(.action, "")
        state = try c.value(.state, "")
        reason = try c.value(.reason, "")
        detail = try c.value(.detail, "")
        dryRun = try c.value(.dryRun, false)
        label = try c.value(.label, "")
        kind = try c.value(.kind, "")
        scope = try c.value(.scope, "")
        app = try c.value(.app, "")
        appName = try c.value(.appName, "")
        program = try c.value(.program, "")
        script = try c.value(.script, "")
        would = try c.value(.would, [])
        runs = try c.value(.runs, [])
        enabled = try c.value(.enabled, "")
        loaded = try c.value(.loaded, "")
        trashedTo = try c.value(.trashedTo, "")
        by = try c.value(.by, "")
        running = try c.value(.running, "")
        steps = try c.value(.steps, [])
        moved = try c.value(.moved, [])
        records = try c.value(.records, [])
        restore = try c.decodeIfPresent(RestoreFacts.self, forKey: .restore)
        stopped = try c.value(.stopped, false)
        refresh = try c.value(.refresh, false)
    }
}

/// One line from the engine.
public enum EngineEvent: Sendable, Equatable {
    case hello(HelloEvent)
    case progress(ProgressEvent)
    case item(ItemEvent)
    /// One node of the Folder sizes tree of a Files scan (not terminal).
    case node(NodeEvent)
    case scanDone(ScanDoneEvent)
    case planReady(PlanReadyEvent)
    case result(ResultEvent)
    case runDone(RunDoneEvent)
    case ignore(IgnoreEvent)
    case roots(RootsEvent)
    case status(StatusEvent)
    case reopened(ReopenedEvent)
    case dataState(DataState)
    case dataIndex(DataIndexEvent)
    case dataInstall(DataInstallEvent)
    case dataClear(DataClearEvent)
    case memory(MemoryEvent)
    case vitals(VitalsEvent)
    case quitDone(QuitDoneEvent)
    case freeDone(FreeDoneEvent)
    case startup(StartupEvent)
    case startupDone(StartupDoneEvent)
    /// A step of the Overview (not terminal).
    case step(StepEvent)
    /// The outcome of one startup row of an Overview run (not terminal).
    case startupResult(StartupResultEvent)
    /// The events of an uninstall run that quits apps (none is terminal).
    case appQuit(UninstallQuitEvent)
    case quitPending(QuitPendingEvent)
    /// An open app of the run was asked to quit, or opened again (neither is terminal).
    case ownerQuit(OwnerStepEvent)
    case ownerReopen(OwnerStepEvent)
    case settingsDone(SettingsDoneEvent)
    /// How one app ended, after the results of a run (not terminal).
    case appDone(AppDoneEvent)
    /// The engine took a `quit_decision`.
    case quitDecided(QuitDecisionEvent)
    case permissions(PermissionsEvent)
    case permissionsResetDone(PermissionsResetDoneEvent)
    case error(ErrorEvent)
    case helperState(HelperStateEvent)
    case rootRestoreDone(RootRestoreDoneEvent)
    case startupResetDone(StartupResetDoneEvent)
    /// The Protection events. Progress and results are not terminal.
    case protectProgress(ProtectProgressEvent)
    case protectScanDone(ProtectScanDoneEvent)
    case protectPlanDone(ProtectPlanDoneEvent)
    case protectResult(ProtectResultEvent)
    case protectExecuteDone(ProtectExecuteDoneEvent)
    case protectIgnoreDone(ProtectIgnoreDoneEvent)
    /// The quarantine list (the person's or the helper's) and the answer to a put back.
    case protectQuarantine(ProtectQuarantineEvent)
    case protectRestoreDone(ProtectRestoreDoneEvent)
    /// Removal with the helper. Results are not terminal.
    case protectRootPlanDone(ProtectRootPlanDoneEvent)
    case protectRootResult(ProtectRootResultEvent)
    case protectRootExecuteDone(ProtectRootExecuteDoneEvent)
    /// The check of agent files. A file and a job are not terminal.
    case agentsFile(AgentsFile)
    case agentsJob(AgentsJob)
    /// What one agent may do. Sent only when the scan asked for it.
    case agentsAccess(AgentsAccess)
    case agentsScanDone(AgentsScanDone)
    case agentsPlanReady(AgentsPlanReady)
    case agentsPlanRefused(AgentsPlanRefused)
    case agentsExecuteDone(AgentsExecuteDone)
    case agentsIgnoreDone(AgentsIgnoreDone)
    case agentsTextReady(AgentsTextReady)
    case agentsTextRefused(AgentsTextRefused)
    case wifiList(WifiList)
    case wifiForgetDone(WifiForgetDone)
    case extensionsList(ExtensionList)
    case extensionSetDone(ExtensionSetDone)
    case updatesProgress(UpdatesProgress)
    case updates(UpdateList)
    case updateProgress(UpdateProgress)
    case updateDone(UpdateDone)
    case selfUpdate(SelfUpdateEvent)
    case selfProgress(SelfProgressEvent)
    case selfReady(SelfReadyEvent)
    case updateLeftover(UpdateLeftover)
    case maintenanceState(MaintenanceState)
    case maintenanceDone(MaintenanceDone)
    case snapshotsDeleteDone(SnapshotsDeleteDone)
    /// The Network screen's answers.
    case netSnapshot(NetSnapshotEvent)
    case netMap(NetMapEvent)
    /// The live map and list (`net_live`, also the answer to `net_history_clear`) and one page of an app's history.
    case netLive(NetLiveEvent)
    case netHistory(NetHistoryEvent)
    /// The answer to a firewall request that gives the state.
    case fwState(FwState)
    /// The open questions of strict mode (`fw_asks`) and the helper's word on one answer (`fw_answered`).
    case fwAsks(FwAsksEvent)
    case fwAnswered(FwAnsweredEvent)
    /// One page of the firewall's log (`fw_log`) and the answer to `fw_list_export` (`fw_exported`).
    case fwLog(FwLogPage)
    case fwExported(FwExported)
    /// The answer to `fw_list_search` (`fw_list_found`).
    case fwListFound(FwListFound)
    /// The answers of `geo_search` (`geo_places`) and `net_shapes`.
    case geoPlaces(GeoPlacesPage)
    case netShapes(NetShapesPage)
    /// The agent log (`agentlog_*`).
    case agentlogState(AgentLogState)
    case agentlogList(AgentLogList)
    case agentlogEntries(AgentLogEntries)
    case agentlogSessions(AgentLogSessions)
    case agentlogActivity(AgentLogActivity)
    case agentlogExported(AgentLogExported)
    case agentlogProgress(AgentLogProgress)
    case agentlogWatch(AgentLogWatchState)
    case agentlogChanges(AgentLogChanges)
    case agentlogSession(AgentLogSessionInfo)
    case agentlogLanes(AgentLogLanes)
    case agentlogSteps(AgentLogSteps)
    case agentlogStep(AgentLogStepEvent)
    case agentlogUsage(AgentLogUsages)
    case agentlogFiles(AgentLogFiles)
    case agentlogContext(AgentLogContext)
    case agentlogPrograms(AgentLogPrograms)
    case agentlogControl(AgentLogControlResult)
    case agentlogHeld(AgentLogHeld)
    case agentlogCuts(AgentLogCuts)
    case agentWatchLooking(AgentWatchLooking)
    case agentlogHoldList(AgentLogHoldList)
    case agentlogHold(AgentLogHoldResult)
    /// A type this app does not know yet (a later additive engine).
    case unknown(type: String, requestID: String)

    public var requestID: String {
        switch self {
        case .hello(let e): e.requestID
        case .progress(let e): e.requestID
        case .item(let e): e.requestID
        case .node(let e): e.requestID
        case .scanDone(let e): e.requestID
        case .planReady(let e): e.requestID
        case .result(let e): e.requestID
        case .runDone(let e): e.requestID
        case .ignore(let e): e.requestID
        case .roots(let e): e.requestID
        case .status(let e): e.requestID
        case .reopened(let e): e.requestID
        case .dataState(let e): e.requestID
        case .dataIndex(let e): e.requestID
        case .dataInstall(let e): e.requestID
        case .dataClear(let e): e.requestID
        case .memory(let e): e.requestID
        case .vitals(let e): e.requestID
        case .quitDone(let e): e.requestID
        case .freeDone(let e): e.requestID
        case .startup(let e): e.requestID
        case .startupDone(let e): e.requestID
        case .step(let e): e.requestID
        case .startupResult(let e): e.requestID
        case .appQuit(let e): e.requestID
        case .quitPending(let e): e.requestID
        case .ownerQuit(let e): e.requestID
        case .ownerReopen(let e): e.requestID
        case .settingsDone(let e): e.requestID
        case .appDone(let e): e.requestID
        case .quitDecided(let e): e.requestID
        case .permissions(let e): e.requestID
        case .permissionsResetDone(let e): e.requestID
        case .error(let e): e.requestID
        case .helperState(let e): e.requestID
        case .rootRestoreDone(let e): e.requestID
        case .startupResetDone(let e): e.requestID
        case .protectProgress(let e): e.requestID
        case .protectScanDone(let e): e.requestID
        case .protectPlanDone(let e): e.requestID
        case .protectResult(let e): e.requestID
        case .protectExecuteDone(let e): e.requestID
        case .protectIgnoreDone(let e): e.requestID
        case .protectQuarantine(let e): e.requestID
        case .protectRestoreDone(let e): e.requestID
        case .protectRootPlanDone(let e): e.requestID
        case .protectRootResult(let e): e.requestID
        case .protectRootExecuteDone(let e): e.requestID
        case .agentsFile(let e): e.requestID
        case .agentsJob(let e): e.requestID
        case .agentsAccess(let e): e.requestID
        case .agentsScanDone(let e): e.requestID
        case .agentsPlanReady(let e): e.requestID
        case .agentsPlanRefused(let e): e.requestID
        case .agentsExecuteDone(let e): e.requestID
        case .agentsIgnoreDone(let e): e.requestID
        case .agentsTextReady(let e): e.requestID
        case .agentsTextRefused(let e): e.requestID
        case .wifiList(let e): e.requestID
        case .wifiForgetDone(let e): e.requestID
        case .extensionsList(let e): e.requestID
        case .extensionSetDone(let e): e.requestID
        case .updatesProgress(let e): e.requestID
        case .updates(let e): e.requestID
        case .updateProgress(let e): e.requestID
        case .updateDone(let e): e.requestID
        case .selfUpdate(let e): e.requestID
        case .selfProgress(let e): e.requestID
        case .selfReady(let e): e.requestID
        case .updateLeftover(let e): e.requestID
        case .maintenanceState(let e): e.requestID
        case .maintenanceDone(let e): e.requestID
        case .snapshotsDeleteDone(let e): e.requestID
        case .netSnapshot(let e): e.requestID
        case .netMap(let e): e.requestID
        case .netLive(let e): e.requestID
        case .netHistory(let e): e.requestID
        case .agentlogState(let e): e.requestID
        case .agentlogList(let e): e.requestID
        case .agentlogEntries(let e): e.requestID
        case .agentlogSessions(let e): e.requestID
        case .agentlogActivity(let e): e.requestID
        case .agentlogExported(let e): e.requestID
        case .agentlogProgress(let e): e.requestID
        case .agentlogWatch(let e): e.requestID
        case .agentlogChanges(let e): e.requestID
        case .agentlogSession(let e): e.requestID
        case .agentlogLanes(let e): e.requestID
        case .agentlogSteps(let e): e.requestID
        case .agentlogStep(let e): e.requestID
        case .agentlogUsage(let e): e.requestID
        case .agentlogFiles(let e): e.requestID
        case .agentlogContext(let e): e.requestID
        case .agentlogPrograms(let e): e.requestID
        case .agentlogControl(let e): e.requestID
        case .agentlogHeld(let e): e.requestID
        case .agentlogCuts(let e): e.requestID
        case .agentWatchLooking(let e): e.requestID
        case .agentlogHoldList(let e): e.requestID
        case .agentlogHold(let e): e.requestID
        case .fwState(let e): e.requestID
        case .fwAsks(let e): e.requestID
        case .fwAnswered(let e): e.requestID
        case .fwLog(let e): e.requestID
        case .fwExported(let e): e.requestID
        case .fwListFound(let e): e.requestID
        case .geoPlaces(let e): e.requestID
        case .netShapes(let e): e.requestID
        case .unknown(_, let id): id
        }
    }

    var isError: Bool { if case .error = self { true } else { false } }

    /// True for the event that ends a request's stream.
    public var isTerminal: Bool {
        switch self {
        case .hello, .scanDone, .planReady, .runDone, .ignore, .roots, .status, .reopened, .memory, .vitals, .quitDone, .freeDone, .startup, .startupDone, .error, .helperState, .rootRestoreDone, .startupResetDone: true
        case .quitDecided, .permissions, .permissionsResetDone: true
        case .protectScanDone, .protectPlanDone, .protectExecuteDone, .protectIgnoreDone: true
        case .protectQuarantine, .protectRestoreDone: true
        case .protectRootPlanDone, .protectRootExecuteDone: true
        case .protectRootResult: false
        case .agentlogState, .agentlogActivity, .agentlogExported, .agentlogStep, .agentlogControl, .agentlogHeld, .agentlogCuts, .agentlogHold: true
        case .agentWatchLooking: true
        case .agentlogHoldList(let e): !e.more
        case .agentlogSession(let e): !e.more
        case .agentlogLanes(let e): !e.more
        case .agentlogSteps(let e): !e.more
        case .agentlogUsage(let e): !e.more
        case .agentlogFiles(let e): !e.more
        case .agentlogContext(let e): !e.more
        case .agentlogPrograms(let e): !e.more
        case .agentlogList(let e): !e.more
        case .agentlogEntries(let e): !e.more
        case .agentlogSessions(let e): !e.more
        case .agentlogProgress, .agentlogWatch, .agentlogChanges: false
        case .netSnapshot, .netMap, .fwState, .fwAsks, .fwAnswered, .netLive, .netHistory, .fwLog, .fwExported, .fwListFound: true
        case .geoPlaces, .netShapes: true
        case .dataState, .dataIndex, .dataInstall, .dataClear: true
        case .protectProgress, .protectResult: false
        case .agentsScanDone, .agentsPlanReady, .agentsPlanRefused, .agentsExecuteDone, .agentsIgnoreDone: true
        case .agentsTextReady, .agentsTextRefused: true
        case .wifiList, .wifiForgetDone: true
        case .extensionsList, .extensionSetDone, .updates, .updateDone, .selfUpdate, .selfReady: true
        case .maintenanceState, .maintenanceDone, .snapshotsDeleteDone: true
        case .agentsFile, .agentsJob, .agentsAccess: false
        case .progress, .item, .node, .result, .step, .startupResult, .updatesProgress, .updateProgress, .updateLeftover, .selfProgress, .unknown, .appQuit, .quitPending, .ownerQuit, .ownerReopen, .settingsDone, .appDone: false
        }
    }

    /// Decodes one engine line.
    public static func decode(line: Data, decoder: JSONDecoder = JSONDecoder()) throws -> EngineEvent {
        struct Envelope: Decodable { var type: String; var request_id: String?; var app_key: String? }
        let env = try decoder.decode(Envelope.self, from: line)
        switch env.type {
        case "hello": return .hello(try decoder.decode(HelloEvent.self, from: line))
        case "progress": return .progress(try decoder.decode(ProgressEvent.self, from: line))
        case "item": return .item(try decoder.decode(ItemEvent.self, from: line))
        case "node": return .node(NodeEvent(requestID: env.request_id ?? "", node: try decoder.decode(SizeNode.self, from: line)))
        case "scan_done": return .scanDone(try decoder.decode(ScanDoneEvent.self, from: line))
        case "plan_ready": return .planReady(try decoder.decode(PlanReadyEvent.self, from: line))
        case "result": return .result(try decoder.decode(ResultEvent.self, from: line))
        case "run_done": return .runDone(try decoder.decode(RunDoneEvent.self, from: line))
        case "ignore": return .ignore(try decoder.decode(IgnoreEvent.self, from: line))
        case "roots": return .roots(try decoder.decode(RootsEvent.self, from: line))
        case "reopened": return .reopened(try decoder.decode(ReopenedEvent.self, from: line))
        case "status": return .status(try decoder.decode(StatusEvent.self, from: line))
        case "data_state": return .dataState(try decoder.decode(DataState.self, from: line))
        case "data_index": return .dataIndex(try decoder.decode(DataIndexEvent.self, from: line))
        case "data_install": return .dataInstall(try decoder.decode(DataInstallEvent.self, from: line))
        case "data_clear": return .dataClear(try decoder.decode(DataClearEvent.self, from: line))
        case "memory": return .memory(try decoder.decode(MemoryEvent.self, from: line))
        case "vitals": return .vitals(try decoder.decode(VitalsEvent.self, from: line))
        case "quit_done" where env.app_key != nil: return .appQuit(try decoder.decode(UninstallQuitEvent.self, from: line))
        case "owner_quit": return .ownerQuit(try decoder.decode(OwnerStepEvent.self, from: line))
        case "owner_reopen": return .ownerReopen(try decoder.decode(OwnerStepEvent.self, from: line))
        case "quit_pending": return .quitPending(try decoder.decode(QuitPendingEvent.self, from: line))
        case "settings_done": return .settingsDone(try decoder.decode(SettingsDoneEvent.self, from: line))
        case "app_done": return .appDone(try decoder.decode(AppDoneEvent.self, from: line))
        case "quit_decision": return .quitDecided(try decoder.decode(QuitDecisionEvent.self, from: line))
        case "permissions": return .permissions(try decoder.decode(PermissionsEvent.self, from: line))
        case "permissions_reset_done": return .permissionsResetDone(try decoder.decode(PermissionsResetDoneEvent.self, from: line))
        case "quit_done": return .quitDone(try decoder.decode(QuitDoneEvent.self, from: line))
        case "free_done": return .freeDone(try decoder.decode(FreeDoneEvent.self, from: line))
        case "startup": return .startup(try decoder.decode(StartupEvent.self, from: line))
        case "startup_done": return .startupDone(try decoder.decode(StartupDoneEvent.self, from: line))
        case "step": return .step(try decoder.decode(StepEvent.self, from: line))
        case "startup_result": return .startupResult(try decoder.decode(StartupResultEvent.self, from: line))
        case "error": return .error(try decoder.decode(ErrorEvent.self, from: line))
        case "helper_state": return .helperState(try decoder.decode(HelperStateEvent.self, from: line))
        case "root_restore_done": return .rootRestoreDone(try decoder.decode(RootRestoreDoneEvent.self, from: line))
        case "startup_reset_done": return .startupResetDone(try decoder.decode(StartupResetDoneEvent.self, from: line))
        case "protect_progress": return .protectProgress(try decoder.decode(ProtectProgressEvent.self, from: line))
        case "protect_scan_done": return .protectScanDone(try decoder.decode(ProtectScanDoneEvent.self, from: line))
        case "protect_plan_done": return .protectPlanDone(try decoder.decode(ProtectPlanDoneEvent.self, from: line))
        case "protect_result": return .protectResult(try decoder.decode(ProtectResultEvent.self, from: line))
        case "protect_execute_done": return .protectExecuteDone(try decoder.decode(ProtectExecuteDoneEvent.self, from: line))
        case "protect_ignore_done": return .protectIgnoreDone(try decoder.decode(ProtectIgnoreDoneEvent.self, from: line))
        case "protect_quarantine", "protect_root_quarantine":
            return .protectQuarantine(try decoder.decode(ProtectQuarantineEvent.self, from: line))
        case "protect_restore_done", "protect_root_restore_done":
            return .protectRestoreDone(try decoder.decode(ProtectRestoreDoneEvent.self, from: line))
        case "protect_root_plan_done": return .protectRootPlanDone(try decoder.decode(ProtectRootPlanDoneEvent.self, from: line))
        case "protect_root_result": return .protectRootResult(try decoder.decode(ProtectRootResultEvent.self, from: line))
        case "protect_root_execute_done":
            return .protectRootExecuteDone(try decoder.decode(ProtectRootExecuteDoneEvent.self, from: line))
        case "agents_file": return .agentsFile(try decoder.decode(AgentsFile.self, from: line))
        case "agents_job": return .agentsJob(try decoder.decode(AgentsJob.self, from: line))
        case "agents_access": return .agentsAccess(try decoder.decode(AgentsAccess.self, from: line))
        case "agents_scan_done": return .agentsScanDone(try decoder.decode(AgentsScanDone.self, from: line))
        case "agents_plan_ready": return .agentsPlanReady(try decoder.decode(AgentsPlanReady.self, from: line))
        case "agents_plan_refused": return .agentsPlanRefused(try decoder.decode(AgentsPlanRefused.self, from: line))
        case "agents_execute_done": return .agentsExecuteDone(try decoder.decode(AgentsExecuteDone.self, from: line))
        case "agents_ignore_done": return .agentsIgnoreDone(try decoder.decode(AgentsIgnoreDone.self, from: line))
        case "agents_text_ready": return .agentsTextReady(try decoder.decode(AgentsTextReady.self, from: line))
        case "agents_text_refused": return .agentsTextRefused(try decoder.decode(AgentsTextRefused.self, from: line))
        case "wifi_list": return .wifiList(try decoder.decode(WifiList.self, from: line))
        case "wifi_forget_done": return .wifiForgetDone(try decoder.decode(WifiForgetDone.self, from: line))
        case "extensions_list": return .extensionsList(try decoder.decode(ExtensionList.self, from: line))
        case "extension_set_done": return .extensionSetDone(try decoder.decode(ExtensionSetDone.self, from: line))
        case "updates_progress": return .updatesProgress(try decoder.decode(UpdatesProgress.self, from: line))
        case "updates": return .updates(try decoder.decode(UpdateList.self, from: line))
        case "update_progress": return .updateProgress(try decoder.decode(UpdateProgress.self, from: line))
        case "update_done": return .updateDone(try decoder.decode(UpdateDone.self, from: line))
        case "self_update": return .selfUpdate(try decoder.decode(SelfUpdateEvent.self, from: line))
        case "self_progress": return .selfProgress(try decoder.decode(SelfProgressEvent.self, from: line))
        case "self_ready": return .selfReady(try decoder.decode(SelfReadyEvent.self, from: line))
        case "leftover": return .updateLeftover(try decoder.decode(UpdateLeftover.self, from: line))
        case "maintenance_state": return .maintenanceState(try decoder.decode(MaintenanceState.self, from: line))
        case "maintenance_done": return .maintenanceDone(try decoder.decode(MaintenanceDone.self, from: line))
        case "snapshots_delete_done": return .snapshotsDeleteDone(try decoder.decode(SnapshotsDeleteDone.self, from: line))
        case "net_snapshot": return .netSnapshot(try decoder.decode(NetSnapshotEvent.self, from: line))
        case "net_map": return .netMap(try decoder.decode(NetMapEvent.self, from: line))
        case "net_live": return .netLive(try decoder.decode(NetLiveEvent.self, from: line))
        case "net_history": return .netHistory(try decoder.decode(NetHistoryEvent.self, from: line))
        case "agentlog_state": return .agentlogState(try decoder.decode(AgentLogState.self, from: line))
        case "agentlog_list": return .agentlogList(try decoder.decode(AgentLogList.self, from: line))
        case "agentlog_entries": return .agentlogEntries(try decoder.decode(AgentLogEntries.self, from: line))
        case "agentlog_sessions": return .agentlogSessions(try decoder.decode(AgentLogSessions.self, from: line))
        case "agentlog_activity": return .agentlogActivity(try decoder.decode(AgentLogActivity.self, from: line))
        case "agentlog_exported": return .agentlogExported(try decoder.decode(AgentLogExported.self, from: line))
        case "agentlog_progress": return .agentlogProgress(try decoder.decode(AgentLogProgress.self, from: line))
        case "agentlog_watch": return .agentlogWatch(try decoder.decode(AgentLogWatchState.self, from: line))
        case "agentlog_changes": return .agentlogChanges(try decoder.decode(AgentLogChanges.self, from: line))
        case "agentlog_session": return .agentlogSession(try decoder.decode(AgentLogSessionInfo.self, from: line))
        case "agentlog_lanes": return .agentlogLanes(try decoder.decode(AgentLogLanes.self, from: line))
        case "agentlog_steps": return .agentlogSteps(try decoder.decode(AgentLogSteps.self, from: line))
        case "agentlog_usage": return .agentlogUsage(try decoder.decode(AgentLogUsages.self, from: line))
        case "agentlog_files": return .agentlogFiles(try decoder.decode(AgentLogFiles.self, from: line))
        case "agentlog_context": return .agentlogContext(try decoder.decode(AgentLogContext.self, from: line))
        case "agentlog_programs": return .agentlogPrograms(try decoder.decode(AgentLogPrograms.self, from: line))
        case "agentlog_control": return .agentlogControl(try decoder.decode(AgentLogControlResult.self, from: line))
        case "agentlog_held": return .agentlogHeld(try decoder.decode(AgentLogHeld.self, from: line))
        case "agentlog_cuts": return .agentlogCuts(try decoder.decode(AgentLogCuts.self, from: line))
        case "agent_watch_looking": return .agentWatchLooking(try decoder.decode(AgentWatchLooking.self, from: line))
        case "agentlog_hold_list":
            return .agentlogHoldList(try decoder.decode(AgentLogHoldList.self, from: line))
        case "agentlog_hold": return .agentlogHold(try decoder.decode(AgentLogHoldResult.self, from: line))
        case "agentlog_step": return .agentlogStep(try decoder.decode(AgentLogStepEvent.self, from: line))
        case "fw_state": return .fwState(try decoder.decode(FwState.self, from: line))
        case "fw_asks": return .fwAsks(try decoder.decode(FwAsksEvent.self, from: line))
        case "fw_answered": return .fwAnswered(try decoder.decode(FwAnsweredEvent.self, from: line))
        case "fw_log": return .fwLog(try decoder.decode(FwLogPage.self, from: line))
        case "fw_exported": return .fwExported(try decoder.decode(FwExported.self, from: line))
        case "fw_list_found": return .fwListFound(try decoder.decode(FwListFound.self, from: line))
        case "geo_places": return .geoPlaces(try decoder.decode(GeoPlacesPage.self, from: line))
        case "net_shapes": return .netShapes(try decoder.decode(NetShapesPage.self, from: line))
        default: return .unknown(type: env.type, requestID: env.request_id ?? "")
        }
    }
}

// MARK: Requests

public enum IgnoreOp: String, Sendable { case add, remove, list }

/// How a run removes what it removes: to the Trash, or for good (the items the
/// engine allows; the rest still goes to the Trash).
public enum Removal: String, Sendable, Equatable {
    case trash
    case deletePermanently = "delete-permanently"
}

/// What a startup change does to one row.
public enum StartupAction: String, Sendable { case disable, enable, remove }

/// What a roots request does to the list of search folders.
public enum RootsOp: String, Sendable { case add, remove, list }

/// Every request the engine takes. The client adds the request id.
public enum EngineRequest: Sendable, Equatable {
    case hello(protocolVersion: Int)
    case scan(modules: [String])
    case cancel(target: String)
    case plan(session: String, items: [String], confirmed: [String: Bool], removal: Removal = .trash)
    /// `removal` states the plan's removal again. `confirmedPermanent` is the
    /// engine's own count of the items deleted for good, sent only with a real
    /// permanent run.
    case execute(plan: String, dryRun: Bool, removal: Removal = .trash, confirmedPermanent: Int? = nil)
    case ignore(op: IgnoreOp, module: String, path: String?)
    case roots(op: RootsOp, module: String, path: String?)
    case status
    /// Opens again what an earlier clean quit and did not open.
    case reopenOwed
    case dataState
    /// The text of the server's `index.json`.
    case dataIndex(index: String)
    /// `file` is a plain name in the folder `data_state` gave.
    case dataInstall(kind: String, file: String)
    /// Empties the folder for new files.
    case dataClear
    /// One memory snapshot.
    case memory
    /// The panel's figures: CPU, battery, network, and the Trash when `trash` is true.
    case vitals(trash: Bool)
    /// Ask the app of one row of a snapshot to quit. A request names the
    /// snapshot and the row the engine gave; it never names a pid or a path
    /// of its own.
    case quit(snapshot: String, row: String, force: Bool)
    /// Empty the file cache.
    case free
    /// One snapshot of the startup items.
    case startup
    /// Do one action to one row of a startup snapshot. A request names the
    /// snapshot and the row the engine gave; it never names a path, a label
    /// or a domain. `dryRun` is always sent: the engine refuses a request
    /// without it.
    case startupChange(snapshot: String, row: String, action: StartupAction, dryRun: Bool)
    /// The Overview scan: the engine picks the steps. `skip` names steps to
    /// leave out before they start. Only for an engine that offers `overview`.
    case overviewScan(skip: [String])
    /// The Overview scan of some steps again (`overview-only`): `only` names the steps, `base` the session the window
    /// holds. The engine carries every other step from the base. Sent only with both given, never with `skip`.
    case overviewScanPart(only: [String], base: String)
    /// Skips one step of the running Overview named by `target`.
    case cancelStep(target: String, step: String)
    /// The Overview's one plan (`scope: "overview"`): the storage items, the
    /// yeses to items that ask first, and the startup rows the person was shown.
    /// It never asks for a removal other than the Trash.
    case overviewPlan(session: String, items: [String], confirmed: [String: Bool], startup: OverviewStartupRequest?)
    /// Runs an Overview plan. `startupCount` is the number of startup rows the
    /// person was shown as accepted; it is sent only with a real run of a plan
    /// that holds rows.
    case overviewExecute(plan: String, dryRun: Bool, startupCount: Int?)
    /// A plan of the applications module with the apps to quit and the apps
    /// whose permissions and settings go with them. Only for an engine that
    /// offers `quit-to-uninstall`.
    case planApps(session: String, items: [String], confirmed: [String: Bool], removal: Removal, quitApps: [String], settingsApps: [String])
    /// An execute that states the same two lists again.
    case executeApps(plan: String, dryRun: Bool, removal: Removal, confirmedPermanent: Int?, quitApps: [String], settingsApps: [String])
    /// The person's answer about an app that stayed open. `pending` is the
    /// number of the question it answers.
    case quitDecision(plan: String, appKey: String, pending: Int, decision: QuitAnswer)
    /// One reading of the permissions of every app.
    case permissions
    /// Reset the named permissions of one app of a reading. `dryRun` is always sent.
    case permissionsReset(snapshot: String, app: String, services: [String], dryRun: Bool)
    /// A scan of the Files module: the folder the person picked, the least size in
    /// bytes and the window of the recent rule in days. `duplicates` asks the engine to compare contents too.
    /// Never a removal.
    /// `sizes` asks for the Folder sizes tree.
    case scanFiles(folder: String?, minSize: Int64, recentDays: Int, duplicates: Bool, sizes: Bool)
    /// A plan of Files items. It names no removal, so it is a Trash plan.
    /// `confirmedCount` is the number the person typed, sent only when asked for.
    case planFiles(session: String, items: [String], confirmed: [String: Bool], confirmedCount: Int?)
    /// Lists the pictures of a folder for Similar photos. It reads no picture and removes nothing.
    case scanImages(folder: String?, minSize: Int64, recentDays: Int)
    /// A plan of similar photos by item id of an images scan. `confirmed` names each picture to remove. A plan of
    /// many pictures carries the count the person typed.
    case planSimilar(session: String, groups: [SimilarGroup], confirmed: [String: Bool], confirmedCount: Int? = nil)
    /// Tells the engine whether the root helper is ready. `build` is the helper's build number.
    /// `questions`: the helper answered a person who is no administrator.
    case helperState(ready: Bool, build: String, questions: Bool = false)
    /// One event of the helper for a call the engine opened. `event` is one JSON object.
    case rootEvent(call: String, event: Data)
    /// The helper's reply for a call, or the reason there is none (`no-helper`, `no-answer`, `bad-reply` or a helper code).
    case rootReply(call: String, reply: Data?, error: String?)
    /// Puts one item the helper moved back. `dryRun` is always sent.
    case rootRestore(record: String, dryRun: Bool)
    /// Reset the background items list of macOS. It carries no path and no
    /// command: the engine relays it to the helper. `dryRun` is always sent.
    case startupReset(dryRun: Bool)
    /// A Protection scan. Never a change. Only for an engine that lists `protect`.
    case protectScan
    /// A Protection plan of one scan: the findings the person ticked and the ones they keep. Ids only, never a path.
    case protectPlan(scan: String, picks: [String], keeps: [String], deletePermanently: Bool)
    /// Runs a Protection plan. `dryRun` is always sent. `confirmedCount` is the plan's own delete count, sent only
    /// when the plan deletes for good.
    case protectExecute(plan: String, dryRun: Bool, confirmedCount: Int?)
    /// A plan for the helper of the findings that need it. Finding ids only, never a path.
    case protectRootPlan(picks: [String])
    /// Judges one file and keeps the answer as a scan of its own. It moves nothing.
    case protectFile(path: String)
    /// Checks one file, folder or app and keeps the answer as a scan of its own. It only reads.
    case protectCheck(path: String)
    /// A plan for the helper of one file real-time protection found, by the helper's id of it.
    case protectRootPlanFinding(finding: String)
    /// Runs a root plan through the helper. `dryRun` is always sent.
    case protectRootExecute(plan: String, dryRun: Bool)
    /// Lists the keep list.
    case protectIgnoreList
    /// Lists the quarantine: the person's, or the helper's when `root`. No fields.
    case protectQuarantine(root: Bool)
    /// Puts one quarantined item back by its id. `dryRun` is always sent.
    case protectRestore(record: String, dryRun: Bool, root: Bool)
    /// Takes one entry off the keep list.
    case protectIgnoreRemove(entry: ProtectKeepEntry)
    /// The check of agent files. Only for an engine that lists `agents`. The scan reads only.
    /// `access` asks what each agent may do as well; only for an engine that lists `agents-access`.
    case agentsScan(projects: [String], access: Bool = false)
    case agentsIgnore(action: AgentsIgnoreAction, entry: AgentsKeepEntry?)
    case agentsPlan(path: String, sha256: String)
    case agentsExecute(plan: String, dryRun: Bool)
    /// The masked text of one checked file, for the on-device model.
    case agentsText(path: String, sha256: String)
    /// The remembered Wi-Fi networks. Only for an engine that lists `wifi-networks`. Forgetting takes ids of the last list.
    case wifiList
    case wifiForget(ids: [String])
    /// The extensions of apps and browsers. Only for an engine that lists `extensions-list`. A change takes a row's id.
    case extensionsList
    case updatesCheck
    case selfCheck
    case selfFetch(newVersion: String)
    case updateInstall(id: String, newVersion: String, onlyClosed: Bool)
    case extensionSet(item: String, on: Bool)
    /// The maintenance tasks. Only for an engine that lists `maintenance`. A deletion takes ids of the last state.
    case maintenanceState
    case maintenanceRun(task: MaintenanceTask)
    case snapshotsDelete(ids: [String])
    /// One list of the open connections. Reads only. Only for an engine that lists `network`.
    case netSnapshot
    /// The world map and the country table, asked once. Reads only.
    case netMap
    /// The live map and list: the requests that began after `after` (0 at first). Reads only. Only for an engine
    /// that lists `network-history`.
    case netLive(after: Int)
    /// One page of one app's recorded requests, newest first: `app` is a key from `net_live`, `before` the cursor
    /// (empty at first), `limit` 1 to 200. Reads only.
    case netHistory(app: String, before: String, limit: Int)
    /// Clears the network history, after the window's confirmation.
    case netHistoryClear
    /// The agent log. Only for an engine that lists `agentlog`. Set, clear and export change something.
    case agentlogState
    case agentlogSet(on: Bool, keep: AgentLogKeep)
    case agentlogClear
    case agentlogList(filter: AgentLogFilter, limit: Int, page: String)
    case agentlogEntries(session: String, action: String, agent: String, limit: Int, page: String)
    case agentlogSessions(filter: AgentLogFilter)
    case agentlogActivity
    case agentlogExport(filter: AgentLogFilter, format: String, path: String)
    case agentlogWatch
    case agentlogRuns(filter: AgentLogFilter, limit: Int, page: String)
    case agentlogSession(agent: String, session: String, span: AgentLogSpan?)
    case agentlogLanes(agent: String, session: String, span: AgentLogSpan?)
    case agentlogSteps(agent: String, session: String, query: AgentLogStepQuery)
    case agentlogStep(agent: String, session: String, id: String)
    case agentlogFiles(agent: String, session: String, span: AgentLogSpan?)
    case agentlogContext(agent: String, session: String, span: AgentLogSpan?)
    case agentlogPrograms(agent: String, session: String, span: AgentLogSpan?)
    case agentlogControl(AgentControlAction, agent: String, session: String)
    case agentlogHeld
    case agentlogCuts
    /// Whether the page Activity is in front of the person.
    case agentWatchLooking(Bool)
    /// The files a session made, each with an id. Reads only.
    case agentlogHoldList(agent: String, session: String)
    /// Holds the files of the ids in the quarantine. A plan and ids, never a path.
    case agentlogHold(plan: String, ids: [String], apply: Bool)
    /// Turns "Record network history" on or off; the answer is a `net_live`.
    case netHistoryRecord(on: Bool)
    /// The firewall's rules, lists and state. Reads only. Only for an engine that lists `firewall`.
    case fwList
    /// Adds (`change` "add", with `rule`) or removes (`change` "remove", with `ruleID`) one rule.
    case fwChange(change: String, rule: FwNewRule?, ruleID: String?)
    /// Turns the firewall on or off.
    case fwEnable(on: Bool)
    /// Turns one built-in list on or off.
    case fwLists(list: String, on: Bool)
    /// Adds the person's own list from a file: the absolute path, a name of 1 to 60 characters, "block" or "allow".
    /// Only for an engine that lists `firewall-lists`; the engine reads the file as the person.
    case fwListImport(path: String, name: String, action: String)
    /// Removes one of the person's own lists (a `u-` id).
    case fwListRemove(id: String)
    /// Writes one list as a hosts file to the absolute path of the save panel.
    case fwListExport(id: String, path: String)
    /// The names of one list that hold `query` (at most 100 characters, lower case), at most 200. Reads only.
    case fwListSearch(id: String, query: String, offset: Int = 0)
    /// Turns every list of one category on or off.
    case fwCategory(category: String, on: Bool)
    /// One page of the firewall's log: `filter` is "", "rules", "cat:<category>" or "list:<id>", `before` the
    /// cursor (empty at first), `limit` 1 to 200. Reads only.
    case fwLog(filter: String, before: String, limit: Int)
    /// Turns one rule on or off. Only for an engine that lists `geo-places`.
    case fwRuleSet(id: String, on: Bool)
    /// Strict mode on or off (answered with `fw_state`), its open questions, and one answer.
    case fwStrict(on: Bool)
    case fwAsks
    case fwAnswer(question: UInt64, allow: Bool)
    /// Countries and cities whose names match `query`, at most `limit` (1 to 20). Reads only.
    case geoSearch(query: String, limit: Int)
    /// The outlines of the countries `codes` (at most 300). Reads only.
    case netShapes(codes: [String])
    /// A `plan`, `execute`, `planApps` or `executeApps` request that also names the open apps the person agreed to
    /// have quit (`quit_owners`). An empty list adds nothing.
    indirect case withOwners(EngineRequest, quitOwners: [String])

    /// The engine may change something for this one, so it is never killed while it is open. A dry run changes
    /// nothing. There is no `default`: each new request has to be decided.
    var changesTheMac: Bool {
        switch self {
        case .withOwners(let inner, _): inner.changesTheMac
        case .execute(_, let dryRun, _, _), .overviewExecute(_, let dryRun, _), .executeApps(_, let dryRun, _, _, _, _),
             .startupChange(_, _, _, let dryRun), .permissionsReset(_, _, _, let dryRun), .rootRestore(_, let dryRun),
             .startupReset(let dryRun), .protectExecute(_, let dryRun, _), .protectRootExecute(_, let dryRun),
             .protectRestore(_, let dryRun, _), .agentsExecute(_, let dryRun): !dryRun
        case .agentlogHold(_, _, let apply): apply
        case .ignore(let op, _, _): op != .list
        case .roots(let op, _, _): op != .list
        case .agentsIgnore(let action, _): action != .list
        case .quit, .free, .quitDecision, .protectIgnoreRemove, .wifiForget, .updateInstall, .extensionSet,
             .maintenanceRun, .snapshotsDelete, .netHistoryClear, .netHistoryRecord, .fwChange, .fwEnable, .fwLists,
             .fwListImport, .fwListRemove, .fwListExport, .fwCategory, .fwRuleSet, .fwStrict, .fwAnswer,
             .agentlogSet, .agentlogClear, .agentlogExport, .agentlogControl, .dataInstall: true
        // Reads, scans and plans. `cancel`, `cancelStep`, `rootEvent` and `rootReply` get no answer of their own:
        // the run they belong to is the open change.
        case .hello, .scan, .scanFiles, .scanImages, .overviewScan, .overviewScanPart, .cancel, .cancelStep,
             .plan, .planFiles, .planSimilar, .planApps, .overviewPlan, .status, .reopenOwed, .memory, .vitals, .startup,
             .permissions, .helperState, .rootEvent, .rootReply, .protectScan, .protectPlan, .protectRootPlan,
             .protectFile, .protectCheck, .protectRootPlanFinding, .protectIgnoreList, .protectQuarantine, .agentsScan, .agentsPlan,
             .agentsText, .wifiList, .extensionsList, .updatesCheck, .selfCheck, .selfFetch, .maintenanceState, .netSnapshot, .netMap,
             .netLive, .netHistory, .fwList, .fwListSearch, .fwLog, .fwAsks, .geoSearch, .netShapes,
             .agentlogState, .agentlogList, .agentlogEntries, .agentlogSessions, .agentlogActivity, .agentlogWatch,
             .agentlogRuns, .agentlogSession, .agentlogLanes, .agentlogSteps, .agentlogStep, .agentlogFiles,
             .agentlogContext, .agentlogPrograms, .agentlogHeld, .agentlogCuts, .agentWatchLooking, .agentlogHoldList, .dataState, .dataIndex, .dataClear: false
        }
    }

    public var type: String {
        switch self {
        case .hello: "hello"
        case .scan: "scan"
        case .cancel: "cancel"
        case .plan: "plan"
        case .execute: "execute"
        case .ignore: "ignore"
        case .roots: "roots"
        case .status: "status"
        case .reopenOwed: "reopen_owed"
        case .dataState: "data_state"
        case .dataIndex: "data_index"
        case .dataInstall: "data_install"
        case .dataClear: "data_clear"
        case .memory: "memory"
        case .vitals: "vitals"
        case .quit: "quit"
        case .free: "free"
        case .startup: "startup"
        case .startupChange: "startup_change"
        case .overviewScan: "scan"
        case .overviewScanPart: "scan"
        case .cancelStep: "cancel"
        case .overviewPlan: "plan"
        case .overviewExecute: "execute"
        case .planApps: "plan"
        case .executeApps: "execute"
        case .quitDecision: "quit_decision"
        case .permissions: "permissions"
        case .permissionsReset: "permissions_reset"
        case .scanFiles: "scan"
        case .planFiles: "plan"
        case .scanImages: "scan"
        case .planSimilar: "plan"
        case .helperState: "helper_state"
        case .rootEvent: "root_event"
        case .rootReply: "root_reply"
        case .rootRestore: "root_restore"
        case .startupReset: "startup_reset"
        case .protectScan: "protect_scan"
        case .protectPlan: "protect_plan"
        case .protectExecute: "protect_execute"
        case .protectRootPlan, .protectRootPlanFinding: "protect_root_plan"
        case .protectFile: "protect_file"
        case .protectCheck: "protect_check"
        case .protectRootExecute: "protect_root_execute"
        case .protectIgnoreList, .protectIgnoreRemove: "protect_ignore"
        case .agentsScan: "agents_scan"
        case .agentsIgnore: "agents_ignore"
        case .agentsPlan: "agents_plan"
        case .agentsExecute: "agents_execute"
        case .agentsText: "agents_text"
        case .wifiList: "wifi_list"
        case .wifiForget: "wifi_forget"
        case .extensionsList: "extensions_list"
        case .extensionSet: "extension_set"
        case .updatesCheck: "updates_check"
        case .selfCheck: "self_check"
        case .selfFetch: "self_fetch"
        case .updateInstall: "update_install"
        case .maintenanceState: "maintenance_state"
        case .maintenanceRun: "maintenance_run"
        case .snapshotsDelete: "snapshots_delete"
        case .protectQuarantine(let root): root ? "protect_root_quarantine" : "protect_quarantine"
        case .protectRestore(_, _, let root): root ? "protect_root_restore" : "protect_restore"
        case .netSnapshot: "net_snapshot"
        case .netMap: "net_map"
        case .netLive: "net_live"
        case .netHistory: "net_history"
        case .netHistoryClear: "net_history_clear"
        case .agentlogState: "agentlog_state"
        case .agentlogSet: "agentlog_set"
        case .agentlogClear: "agentlog_clear"
        case .agentlogList: "agentlog_list"
        case .agentlogEntries: "agentlog_entries"
        case .agentlogSessions: "agentlog_sessions"
        case .agentlogActivity: "agentlog_activity"
        case .agentlogExport: "agentlog_export"
        case .agentlogWatch: "agentlog_watch"
        case .agentlogRuns: "agentlog_sessions"
        case .agentlogSession: "agentlog_session"
        case .agentlogLanes: "agentlog_lanes"
        case .agentlogSteps: "agentlog_steps"
        case .agentlogFiles: "agentlog_files"
        case .agentlogContext: "agentlog_context"
        case .agentlogPrograms: "agentlog_programs"
        case .agentlogControl(let action, _, _): "agentlog_" + action.rawValue
        case .agentlogHeld: "agentlog_held"
        case .agentlogCuts: "agentlog_cuts"
        case .agentWatchLooking: "agent_watch_looking"
        case .agentlogHoldList: "agentlog_hold_list"
        case .agentlogHold: "agentlog_hold"
        case .agentlogStep: "agentlog_step"
        case .netHistoryRecord: "net_history_record"
        case .fwList: "fw_list"
        case .fwChange: "fw_change"
        case .fwEnable: "fw_enable"
        case .fwLists: "fw_lists"
        case .fwListImport: "fw_list_import"
        case .fwListRemove: "fw_list_remove"
        case .fwListExport: "fw_list_export"
        case .fwListSearch: "fw_list_search"
        case .fwCategory: "fw_category"
        case .fwLog: "fw_log"
        case .fwRuleSet: "fw_rule_set"
        case .fwStrict: "fw_strict"
        case .fwAsks: "fw_asks"
        case .fwAnswer: "fw_answer"
        case .geoSearch: "geo_search"
        case .netShapes: "net_shapes"
        case .withOwners(let inner, _): inner.type
        }
    }

    /// One JSON object read from bytes. Writing it again leaves no line break in it.
    private static func object(_ data: Data) throws -> [String: Any] {
        guard let o = try JSONSerialization.jsonObject(with: data) as? [String: Any] else {
            throw EngineError.writeFailed("a helper message is not one JSON object")
        }
        return o
    }

    /// The JSON line (without the newline) for this request.
    public func encoded(id: String) throws -> Data {
        var o: [String: Any] = ["type": type, "request_id": id]
        switch self {
        case .hello(let v): o["protocol"] = v
        case .withOwners(let inner, let owners):
            o = try Self.object(try inner.encoded(id: id))
            if !owners.isEmpty { o["quit_owners"] = owners }
        case .scan(let m): o["modules"] = m
        case .cancel(let t): o["target"] = t
        case .plan(let s, let items, let confirmed, let removal):
            o["session"] = s; o["items"] = items; o["confirmed"] = confirmed
            if removal != .trash { o["removal"] = removal.rawValue }
        case .execute(let p, let dry, let removal, let count):
            o["plan"] = p; o["dry_run"] = dry
            if removal != .trash { o["removal"] = removal.rawValue }
            if let count { o["confirmed_permanent"] = count }
        case .ignore(let op, let module, let path):
            o["op"] = op.rawValue; o["module"] = module
            if let path { o["path"] = path }
        case .roots(let op, let module, let path):
            o["op"] = op.rawValue; o["module"] = module
            if let path { o["path"] = path }
        case .status, .reopenOwed, .memory, .free, .startup, .dataState, .dataClear: break
        case .dataIndex(let index):
            o["index"] = index
        case .dataInstall(let kind, let file):
            o["kind"] = kind; o["file"] = file
        case .vitals(let trash):
            if trash { o["trash"] = true }
        case .startupChange(let snapshot, let row, let action, let dry):
            o["snapshot"] = snapshot; o["row"] = row; o["action"] = action.rawValue; o["dry_run"] = dry
        case .quit(let snapshot, let row, let force):
            o["snapshot"] = snapshot; o["row"] = row; o["force"] = force
        case .overviewScan(let skip):
            o["overview"] = true
            if !skip.isEmpty { o["skip"] = skip }
        case .overviewScanPart(let only, let base):
            o["overview"] = true; o["only"] = only; o["base"] = base
        case .cancelStep(let target, let step):
            o["target"] = target; o["step"] = step
        case .overviewPlan(let session, let items, let confirmed, let startup):
            o["session"] = session; o["scope"] = "overview"
            if !items.isEmpty { o["items"] = items }
            if !confirmed.isEmpty { o["confirmed"] = confirmed }
            if let startup {
                o["startup"] = ["snapshot": startup.snapshot, "rows": startup.rows, "count": startup.count] as [String: any Sendable]
            }
        case .overviewExecute(let plan, let dry, let count):
            o["plan"] = plan; o["dry_run"] = dry
            if let count { o["startup_count"] = count }
        case .planApps(let s, let items, let confirmed, let removal, let quit, let settings):
            o["session"] = s; o["items"] = items; o["confirmed"] = confirmed
            if removal != .trash { o["removal"] = removal.rawValue }
            if !quit.isEmpty { o["quit_apps"] = quit }
            if !settings.isEmpty { o["settings_apps"] = settings }
        case .executeApps(let p, let dry, let removal, let count, let quit, let settings):
            o["plan"] = p; o["dry_run"] = dry
            if removal != .trash { o["removal"] = removal.rawValue }
            if let count { o["confirmed_permanent"] = count }
            if !quit.isEmpty { o["quit_apps"] = quit }
            if !settings.isEmpty { o["settings_apps"] = settings }
        case .quitDecision(let plan, let appKey, let pending, let decision):
            o["plan"] = plan; o["app_key"] = appKey; o["pending"] = pending; o["decision"] = decision.rawValue
        case .permissions, .wifiList, .maintenanceState, .extensionsList, .updatesCheck, .selfCheck: break
        case .selfFetch(let version): o["new_version"] = version
        case .updateInstall(let id, let version, let onlyClosed):
            o["id"] = id; o["new_version"] = version
            if onlyClosed { o["only_closed"] = true }
        case .extensionSet(let item, let on):
            o["item"] = item; o["on"] = on
        case .permissionsReset(let snapshot, let app, let services, let dry):
            o["snapshot"] = snapshot; o["app"] = app; o["services"] = services; o["dry_run"] = dry
        case .scanFiles(let folder, let minSize, let days, let duplicates, let sizes):
            o["modules"] = [filesModuleID]; o["min_size"] = minSize; o["recent_days"] = days
            if duplicates { o["duplicates"] = true }
            if sizes { o["sizes"] = true }
            if let folder { o["folder"] = folder }
        case .planFiles(let session, let items, let confirmed, let count):
            o["session"] = session; o["items"] = items; o["confirmed"] = confirmed
            if let count { o["confirmed_count"] = count }
        case .scanImages(let folder, let minSize, let days):
            o["modules"] = [filesModuleID]; o["images"] = true; o["min_size"] = minSize; o["recent_days"] = days
            if let folder { o["folder"] = folder }
        case .planSimilar(let session, let groups, let confirmed, let count):
            if let count { o["confirmed_count"] = count }
            o["session"] = session; o["confirmed"] = confirmed
            o["similar"] = groups.map { ["keep": $0.keep, "remove": $0.remove] }
        case .helperState(let ready, let build, let questions):
            o["state"] = ready ? "ready" : (questions ? "questions" : "none")
            if ready { o["build"] = build }
        case .rootEvent(let call, let event):
            o["call"] = call; o["event"] = try Self.object(event)
        case .startupReset(let dry):
            o["dry_run"] = dry
        case .rootRestore(let record, let dry):
            o["record"] = record; o["dry_run"] = dry
        case .rootReply(let call, let reply, let error):
            o["call"] = call
            if let reply { o["reply"] = try Self.object(reply) }
            if let error { o["error"] = error }
        case .protectScan, .netSnapshot, .netMap, .protectQuarantine: break
        case .protectRestore(let record, let dry, _):
            o["record"] = record; o["dry_run"] = dry
        case .protectPlan(let scan, let picks, let keeps, let delete):
            o["scan"] = scan; o["picks"] = picks; o["keeps"] = keeps; o["delete_permanently"] = delete
        case .protectExecute(let plan, let dry, let count):
            o["plan"] = plan; o["dry_run"] = dry
            if let count { o["confirmed_count"] = count }
        case .protectRootPlan(let picks):
            o["picks"] = picks
        case .protectFile(let path), .protectCheck(let path):
            o["path"] = path
        case .protectRootPlanFinding(let finding):
            o["finding"] = finding
        case .protectRootExecute(let plan, let dry):
            o["plan"] = plan; o["dry_run"] = dry
        case .protectIgnoreList:
            o["op"] = "list"
        case .agentsScan(let projects, let access):
            if !projects.isEmpty { o["projects"] = projects }
            if access { o["access"] = true }
        case .agentsIgnore(let action, let entry):
            o["action"] = action.rawValue
            if let entry {
                if !entry.path.isEmpty { o["path"] = entry.path }
                if !entry.sha256.isEmpty { o["sha256"] = entry.sha256 }
                if !entry.key.isEmpty { o["key"] = entry.key }
            }
        case .agentsPlan(let path, let sha256), .agentsText(let path, let sha256):
            o["path"] = path; o["sha256"] = sha256
        case .wifiForget(let ids), .snapshotsDelete(let ids):
            o["items"] = ids
        case .maintenanceRun(let task):
            o["task"] = task.rawValue
        case .agentsExecute(let plan, let dry):
            o["plan_id"] = plan; o["dry_run"] = dry
        case .protectIgnoreRemove(let entry):
            o["op"] = "remove"
            var e: [String: String] = [:]
            if !entry.sha256.isEmpty { e["sha256"] = entry.sha256 }
            if !entry.path.isEmpty { e["path"] = entry.path }
            if !entry.key.isEmpty { e["key"] = entry.key }
            o["entry"] = e
        case .fwList, .fwAsks, .netHistoryClear: break
        case .agentlogState, .agentlogClear, .agentlogActivity, .agentlogWatch, .agentlogHeld, .agentlogCuts: break
        case .agentWatchLooking(let looking): o["looking"] = looking
        case .agentlogControl(_, let agent, let session), .agentlogHoldList(let agent, let session):
            o["agent"] = agent; o["session"] = session
        case .agentlogHold(let plan, let ids, let apply):
            o["plan"] = plan; o["ids"] = ids; o["apply"] = apply
        case .agentlogSet(let on, let keep):
            o["on"] = on; o["keep"] = keep.rawValue
        case .agentlogList(let filter, let limit, let page):
            filter.add(to: &o); o["limit"] = limit
            if !page.isEmpty { o["page"] = page }
        case .agentlogEntries(let session, let action, let agent, let limit, let page):
            if !session.isEmpty { o["session"] = session }
            if !action.isEmpty { o["action"] = action }
            if !agent.isEmpty { o["agent"] = agent }
            o["limit"] = limit
            if !page.isEmpty { o["page"] = page }
        case .agentlogSessions(let filter):
            filter.add(to: &o)
        case .agentlogRuns(let filter, let limit, let page):
            filter.add(to: &o); o["runs"] = true; o["limit"] = min(200, max(1, limit))
            if !page.isEmpty { o["page"] = page }
        case .agentlogSession(let agent, let session, let span), .agentlogLanes(let agent, let session, let span),
             .agentlogFiles(let agent, let session, let span), .agentlogContext(let agent, let session, let span),
             .agentlogPrograms(let agent, let session, let span):
            o["agent"] = agent; o["session"] = session
            span?.add(to: &o)
        case .agentlogSteps(let agent, let session, let query):
            o["agent"] = agent; o["session"] = session
            query.add(to: &o)
        case .agentlogStep(let agent, let session, let id):
            o["agent"] = agent; o["session"] = session; o["id"] = id
        case .agentlogExport(let filter, let format, let path):
            filter.add(to: &o); o["format"] = format; o["path"] = path
        case .fwAnswer(let question, let allow):
            o["question"] = question; o["answer"] = allow ? "allow" : "block"
        case .netLive(let after):
            o["after"] = max(0, after)
        case .netHistory(let app, let before, let limit):
            o["app"] = app; o["before"] = before; o["limit"] = min(200, max(1, limit))
        case .fwChange(let change, let rule, let ruleID):
            o["change"] = change
            if let rule { o["rule"] = try Self.object(JSONEncoder().encode(rule)) }
            if let ruleID { o["rule_id"] = ruleID }
        case .fwEnable(let on), .fwStrict(let on), .netHistoryRecord(let on):
            o["on"] = on
        case .fwLists(let list, let on):
            o["list"] = list; o["on"] = on
        case .fwListImport(let path, let name, let action):
            o["path"] = path; o["name"] = name; o["action"] = action
        case .fwListRemove(let id):
            o["id"] = id
        case .fwListExport(let id, let path):
            o["id"] = id; o["path"] = path
        case .fwListSearch(let id, let query, let offset):
            o["id"] = id; o["query"] = String(query.lowercased().prefix(100))
            if offset > 0 { o["offset"] = offset }
        case .fwCategory(let category, let on):
            o["category"] = category; o["on"] = on
        case .fwLog(let filter, let before, let limit):
            o["filter"] = filter; o["before"] = before; o["limit"] = min(200, max(1, limit))
        case .fwRuleSet(let id, let on):
            o["id"] = id; o["on"] = on
        case .geoSearch(let query, let limit):
            o["query"] = query; o["limit"] = min(20, max(1, limit))
        case .netShapes(let codes):
            o["codes"] = Array(codes.prefix(300))
        }
        return try JSONSerialization.data(withJSONObject: o, options: [.sortedKeys, .withoutEscapingSlashes])
    }
}
