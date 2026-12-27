import Foundation

// The wire fields of the Files module (core/serve/protocol.go). Every field is
// optional on the wire and absent for every other module.

/// The id of the Files module, as the engine names it in `hello`.
public let filesModuleID = "files"

/// What an item of the Files module carries besides the fields every item has.
public struct FilesFields: Sendable, Equatable {
    /// video, audio, image, archive, disk-image, installer, document, app, library, vm, package or other.
    public var kind = ""
    public var package = false
    /// "spotlight" or "modified": where `last_used` comes from.
    public var lastOpenedSource = ""
    public var added: String?
    public var modified: String?
    /// "none", "some" or "all".
    public var sharesBlocks = ""
    public var hardLinks = 0
    /// "", "icloud", "file-provider" or "unknown" (could not be read, counts as synced).
    public var synced = ""
    /// "", "locked" or "other-owner".
    public var locked = ""
    public var recent = false
    public var recentDays = 0
    public var openBy = ""
    public var openUnknown = false
    /// The module that offers this path in the same scan, or owns it.
    public var elsewhere = ""
    public var elsewhereInside = false
    /// What removing the item alone gives back at once. Nil when the engine did not say.
    public var frees: Int64?
    public var freesUnknown = false
    /// The Downloads review: the app named in the quarantine attribute, as the engine cleaned it. Untrusted text.
    public var source = ""
    /// True for a plain folder in Downloads.
    public var folder = false
    /// The other groups whose list shows this same item (`large-old`).
    public var alsoIn: [String] = []
    /// The duplicates group of this copy: the same opaque id on every copy with the same content. Empty when none.
    public var dupGroup = ""
    /// True on the one copy of its group the engine suggests keeping.
    public var dupKeep = false
    /// The file a picture of Similar photos was listed as. Nil on every other item.
    public var fileID: PictureFileID?
    /// Pictures of one shot (a RAW file and its JPEG or HEIC) have the same id. Empty when none.
    public var shot = ""
    /// True on a picture that has a Live Photo film beside it.
    public var live = false

    public init() {}

    enum CodingKeys: String, CodingKey {
        case kind, package, added, modified, synced, locked, recent, elsewhere, frees, source, folder
        case alsoIn = "also_in", dupGroup = "dup_group", dupKeep = "dup_keep"
        case lastOpenedSource = "last_opened_source", sharesBlocks = "shares_blocks", hardLinks = "hard_links"
        case recentDays = "recent_days", openBy = "open_by", openUnknown = "open_unknown"
        case elsewhereInside = "elsewhere_inside", freesUnknown = "frees_unknown"
        case fileID = "file_id", shot, live
    }
}

extension FilesFields: Decodable {
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        kind = try c.decodeIfPresent(String.self, forKey: .kind) ?? ""
        package = try c.decodeIfPresent(Bool.self, forKey: .package) ?? false
        lastOpenedSource = try c.decodeIfPresent(String.self, forKey: .lastOpenedSource) ?? ""
        added = try c.decodeIfPresent(String.self, forKey: .added)
        modified = try c.decodeIfPresent(String.self, forKey: .modified)
        sharesBlocks = try c.decodeIfPresent(String.self, forKey: .sharesBlocks) ?? ""
        hardLinks = try c.decodeIfPresent(Int.self, forKey: .hardLinks) ?? 0
        synced = try c.decodeIfPresent(String.self, forKey: .synced) ?? ""
        locked = try c.decodeIfPresent(String.self, forKey: .locked) ?? ""
        recent = try c.decodeIfPresent(Bool.self, forKey: .recent) ?? false
        recentDays = try c.decodeIfPresent(Int.self, forKey: .recentDays) ?? 0
        openBy = try c.decodeIfPresent(String.self, forKey: .openBy) ?? ""
        openUnknown = try c.decodeIfPresent(Bool.self, forKey: .openUnknown) ?? false
        elsewhere = try c.decodeIfPresent(String.self, forKey: .elsewhere) ?? ""
        elsewhereInside = try c.decodeIfPresent(Bool.self, forKey: .elsewhereInside) ?? false
        frees = try c.decodeIfPresent(Int64.self, forKey: .frees)
        freesUnknown = try c.decodeIfPresent(Bool.self, forKey: .freesUnknown) ?? false
        source = try c.decodeIfPresent(String.self, forKey: .source) ?? ""
        folder = try c.decodeIfPresent(Bool.self, forKey: .folder) ?? false
        alsoIn = try c.decodeIfPresent([String].self, forKey: .alsoIn) ?? []
        dupGroup = try c.decodeIfPresent(String.self, forKey: .dupGroup) ?? ""
        dupKeep = try c.decodeIfPresent(Bool.self, forKey: .dupKeep) ?? false
        fileID = try c.decodeIfPresent(PictureFileID.self, forKey: .fileID)
        shot = try c.decodeIfPresent(String.self, forKey: .shot) ?? ""
        live = try c.decodeIfPresent(Bool.self, forKey: .live) ?? false
    }
}

/// What the engine saw of a picture when it listed it. The window opens a picture only when all four still hold.
/// The change time is above 2^53, so it is decoded as an integer and never as a number with a point.
public struct PictureFileID: Codable, Sendable, Equatable {
    public var device: UInt64
    public var inode: UInt64
    public var size: Int64
    public var ctimeNs: Int64

    enum CodingKeys: String, CodingKey { case device, inode, size, ctimeNs = "ctime_ns" }
    public init(device: UInt64, inode: UInt64, size: Int64, ctimeNs: Int64) {
        self.device = device; self.inode = inode; self.size = size; self.ctimeNs = ctimeNs
    }
}

/// The capability and the group of Similar photos, as the engine names them.
public let similarPhotosCapability = "similar-photos"
public let similarPhotosGroup = "similar-photos"

/// One group of a plan of similar photos: ids of one scan, never a path. At least one is kept.
public struct SimilarGroup: Codable, Sendable, Equatable {
    public var keep: [String]
    public var remove: [String]
    public init(keep: [String], remove: [String]) { self.keep = keep; self.remove = remove }

    /// The engine refuses more than these, so they are not sent.
    public static let maxGroups = 1000
    public static let maxIDs = 20_000
}

/// The Files part of a plan, for the confirmation.
public struct FilesPlanBody: Codable, Sendable, Equatable {
    public var items: Int
    /// How many files the items hold (a package is one item and many files).
    public var files: Int
    public var onDisk: Int64
    public var frees: Int64
    /// The figure is a floor: some size was not known, or files may share space.
    public var freesAtLeast: Bool
    public var countRequired: Bool
    public var countNeeded: Int
    public var openNote: String
    public var spaceNote: String

    enum CodingKeys: String, CodingKey {
        case items, files, frees
        case onDisk = "on_disk", freesAtLeast = "frees_at_least", countRequired = "count_required"
        case countNeeded = "count_needed", openNote = "open_note", spaceNote = "space_note"
    }
    public init(items: Int = 0, files: Int = 0, onDisk: Int64 = 0, frees: Int64 = 0, freesAtLeast: Bool = false,
                countRequired: Bool = false, countNeeded: Int = 0, openNote: String = "", spaceNote: String = "") {
        self.items = items; self.files = files; self.onDisk = onDisk; self.frees = frees
        self.freesAtLeast = freesAtLeast; self.countRequired = countRequired; self.countNeeded = countNeeded
        self.openNote = openNote; self.spaceNote = spaceNote
    }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        items = try c.decodeIfPresent(Int.self, forKey: .items) ?? 0
        files = try c.decodeIfPresent(Int.self, forKey: .files) ?? 0
        onDisk = try c.decodeIfPresent(Int64.self, forKey: .onDisk) ?? 0
        frees = try c.decodeIfPresent(Int64.self, forKey: .frees) ?? 0
        freesAtLeast = try c.decodeIfPresent(Bool.self, forKey: .freesAtLeast) ?? false
        countRequired = try c.decodeIfPresent(Bool.self, forKey: .countRequired) ?? false
        countNeeded = try c.decodeIfPresent(Int.self, forKey: .countNeeded) ?? 0
        openNote = try c.decodeIfPresent(String.self, forKey: .openNote) ?? ""
        spaceNote = try c.decodeIfPresent(String.self, forKey: .spaceNote) ?? ""
    }
}
