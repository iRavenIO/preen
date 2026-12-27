import Foundation
@testable import PreenKit

/// Made-up files for the pictures and the clicks of the Large Files screen. Nothing
/// here reads a disk: every item is a value, and the engine is a script.
extension Recorded {
    static let filesHello = HelloEvent(requestID: "h", protocolVersion: 1, version: "0.1.0", modules: [
        HelloModule(id: "cleanup", title: "Cleanup", summary: "Clear out caches, logs and leftovers that are safe to remove."),
        HelloModule(id: "virtual-machines", title: "Virtual Machines"),
        HelloModule(id: "files", title: "Files"),
    ])

    static func fileItem(_ id: String, _ name: String, mb: Int64, days: Double?, kind: String = "video",
                         risk: String = "review", dir: String = "Movies", source: String = "spotlight",
                         _ edit: (inout FilesFields) -> Void = { _ in }) -> ItemBody {
        var f = FilesFields()
        f.kind = kind; f.lastOpenedSource = source; f.sharesBlocks = "none"; f.frees = mb * 1_000_000
        f.added = ago((days ?? 400) + 30); f.modified = ago((days ?? 400) + 5)
        edit(&f)
        return ItemBody(id: id, path: "\(home)/\(dir)/\(name)", rule: "files.large-old", module: "files", group: "large-old",
                        title: name, risk: risk, remove: "trash", preselected: false, sizeOnDisk: mb * 1_000_000,
                        nominalSize: mb * 1_000_000, lastUsed: days.map { ago($0) }, files: f)
    }

    /// The mix of the picture of the list: a normal file, one that is open, a locked one, one that another
    /// module offers, an app library that asks first, one whose size freed is not known, and a synced one.
    static func filesMix() -> [ItemBody] {
        [
            fileItem("film", "Holiday 2023.mov", mb: 4_200, days: 430),
            fileItem("zip", "Project archive.zip", mb: 820, days: 760, kind: "archive", dir: "Documents"),
            fileItem("open", "Interview raw.mov", mb: 1_800, days: 120) { $0.openBy = "Preview" },
            fileItem("locked", "Backup 2022.tar", mb: 3_100, days: 900, kind: "archive", dir: "Documents") { $0.locked = "locked" },
            fileItem("vm", "Windows 11.pvm", mb: 22_000, days: 200, kind: "vm", risk: "never-auto", dir: "Parallels") {
                $0.package = true; $0.elsewhere = "virtual-machines" },
            fileItem("lib", "Family.musiclibrary", mb: 5_500, days: 365, kind: "library", risk: "never-auto", dir: "Music") { $0.package = true },
            fileItem("scans", "Tax scans.dmg", mb: 640, days: 540, kind: "disk-image", dir: "Downloads", source: "modified") {
                $0.frees = nil; $0.freesUnknown = true },
            fileItem("sync", "Design files.sketch", mb: 310, days: 610, kind: "document", risk: "never-auto", dir: "Documents") {
                $0.synced = "icloud" },
            fileItem("clone", "Camera roll copy.mov", mb: 950, days: 300) { $0.sharesBlocks = "all"; $0.frees = 0 },
            fileItem("link", "Edit master.mov", mb: 700, days: 80) { $0.hardLinks = 1; $0.frees = 0 },
        ]
    }

    /// Downloads entries from three sources, one never-auto and one that Cleanup offers, one of them also in Large and old.
    static func downloadsMix() -> [ItemBody] {
        func dl(_ id: String, _ name: String, source: String, mb: Int64, days: Double, kind: String = "archive", risk: String = "review",
                _ edit: (inout FilesFields) -> Void = { _ in }) -> ItemBody {
            var it = fileItem(id, name, mb: mb, days: days, kind: kind, risk: risk, dir: "Downloads", source: "modified") {
                $0.source = source; edit(&$0)
            }
            it.group = "downloads"; it.rule = "files.downloads"
            return it
        }
        return [
            dl("d1", "Invoice March.pdf", source: "Safari", mb: 2, days: 300, kind: "document"),
            dl("d2", "Setup.zip", source: "Safari", mb: 180, days: 220),
            dl("d3", "Film.mov", source: "Safari", mb: 2_400, days: 90, kind: "video") { $0.alsoIn = ["large-old"] },
            dl("d4", "Photos from Anna.zip", source: "AirDrop", mb: 340, days: 40),
            dl("d5", "Unpacked", source: "mail", mb: 60, days: 130, kind: "other") { $0.folder = true; $0.package = true },
            dl("d6", "Windows.utm", source: "Safari", mb: 14_000, days: 500, kind: "vm", risk: "never-auto"),
            dl("d7", "Old installer.dmg", source: "Other", mb: 900, days: 700, kind: "disk-image") { $0.elsewhere = "cleanup" },
            dl("d8", "notes.txt", source: "Other", mb: 1, days: 20, kind: "document"),
        ]
    }

    /// Duplicates: three copies of a film (one stays), two copies of an archive that already share their space, and
    /// a single copy that is no group.
    static func duplicatesMix() -> [ItemBody] {
        func dup(_ id: String, _ name: String, group: String, keep: Bool = false, mb: Int64, dir: String, frees: Int64? = nil) -> ItemBody {
            var it = fileItem(id, name, mb: mb, days: 200, kind: "video", dir: dir, source: "modified") {
                $0.dupGroup = group; $0.dupKeep = keep; $0.alsoIn = ["large-old"]
                if let frees { $0.frees = frees; $0.sharesBlocks = "all" }
            }
            it.group = "duplicates"; it.rule = "files.duplicates"
            return it
        }
        return [
            dup("m1", "Wedding.mov", group: "g-film", keep: true, mb: 1_400, dir: "Movies"),
            dup("m2", "Wedding.mov", group: "g-film", mb: 1_400, dir: "Desktop"),
            dup("m3", "Wedding copy.mov", group: "g-film", mb: 1_400, dir: "Downloads"),
            dup("z1", "Backup.zip", group: "g-zip", keep: true, mb: 300, dir: "Documents", frees: 0),
            dup("z2", "Backup.zip", group: "g-zip", mb: 300, dir: "Documents/Old", frees: 0),
        ]
    }

    /// Folder sizes of the home: Library (partly unreadable), Movies (some of it in iCloud only), Xcode, a file and
    /// the line for the small items. Library and Movies hold listed folders.
    static func sizesTree() -> [SizeNode] {
        let gb: Int64 = 1_000_000_000
        return [
            SizeNode(id: 1, name: "Home", kind: "folder", onDisk: 118 * gb, logical: 120 * gb, entries: 412_000, partial: true),
            SizeNode(id: 2, parent: 1, name: "Library", kind: "folder", onDisk: 61 * gb, logical: 62 * gb, entries: 380_000, partial: true),
            SizeNode(id: 3, parent: 1, name: "Movies", kind: "folder", onDisk: 40 * gb, logical: 52 * gb, cloud: 12 * gb, entries: 214),
            SizeNode(id: 4, parent: 1, name: "Xcode.app", kind: "package", onDisk: 12 * gb, logical: 12 * gb, entries: 31_000),
            SizeNode(id: 5, parent: 1, name: "Windows.iso", kind: "file", onDisk: 3 * gb, logical: 3 * gb, entries: 1),
            SizeNode(id: 6, parent: 1, name: "", kind: "smaller", onDisk: 2 * gb, logical: 2 * gb, entries: 38),
            SizeNode(id: 7, parent: 2, name: "Containers", kind: "folder", onDisk: 40 * gb, logical: 40 * gb, entries: 200_000),
            SizeNode(id: 8, parent: 2, name: "Caches", kind: "folder", onDisk: 21 * gb, logical: 22 * gb, entries: 180_000, partial: true),
            SizeNode(id: 9, parent: 3, name: "Wedding.mov", kind: "file", onDisk: 25 * gb, logical: 25 * gb, entries: 1),
            SizeNode(id: 10, parent: 3, name: "Trips", kind: "folder", onDisk: 15 * gb, logical: 27 * gb, cloud: 12 * gb, entries: 213),
        ]
    }

    /// A Files scan that also sends the Folder sizes tree.
    static func sizesScan(_ nodes: [SizeNode] = sizesTree(), notes: [NoteBody] = []) -> [ScreenEngine.Step] {
        var steps = nodes.map { ScreenEngine.Step.event(.node(NodeEvent(requestID: "x", node: $0))) } + filesScan([], notes: notes)
        if case .event(.scanDone(var d))? = steps.last {
            d.volume = VolumeBody(total: 494_000_000_000, free: 88_000_000_000, freePurgeable: 121_000_000_000)
            steps[steps.count - 1] = .event(.scanDone(d))
        }
        return steps
    }

    static let duplicatesNotes: [NoteBody] = [
        NoteBody(rule: "files.duplicates", path: "\(home)/Movies", reason: "unreadable", detail: "2 files could not be read"),
    ]

    static let downloadsNotes: [NoteBody] = [
        NoteBody(rule: "files.downloads", path: "Downloads", reason: "hidden", detail: "2 hidden entries skipped"),
        NoteBody(rule: "files.downloads", path: "Downloads", reason: "unreadable", detail: "1 entry could not be read"),
    ]

    static let filesNotes: [NoteBody] = [
        NoteBody(rule: "files.large-old", path: "\(home)", reason: "hidden", detail: "14 hidden entries skipped"),
        NoteBody(rule: "files.large-old", path: "\(home)/Documents", reason: "cloud-only-files",
                 detail: "30 files, 45.5 GB, are kept in the cloud only and use no space on this Mac", bytes: 45_500_000_000),
        NoteBody(rule: "files.large-old", path: "\(home)", reason: "build-folders",
                 detail: "3 build folders offered by Developer, not here; size not measured"),
    ]

    static func filesScan(_ items: [ItemBody], notes: [NoteBody] = filesNotes) -> [ScreenEngine.Step] {
        items.map { ScreenEngine.Step.event(.item(ItemEvent(requestID: "x", item: $0))) } + [
            .event(.scanDone(ScanDoneEvent(requestID: "x", session: "s1", state: "finished", notes: notes,
                groups: [GroupBody(id: "large-old", title: "Large and old files", items: items.count, size: 1)],
                free: FreeBody(raw: 120_000_000_000, withPurgeable: 150_000_000_000))))
        ]
    }

    static let openNote = "Preen cannot see whether another user or macOS has one of these files open."
    static let spaceNote = "These go to the Trash. The space comes back when the Trash is emptied and, where local snapshots exist, when those end."

    static func filesPlan(_ accepted: [String], rejected: [RejectedBody] = [], onDisk: Int64, frees: Int64, atLeast: Bool = false,
                          countNeeded: Int? = nil, plan: String = "p1") -> ScreenEngine.Step {
        .event(.planReady(PlanReadyEvent(requestID: "x", plan: plan,
            accepted: accepted.map { AcceptedBody(item: $0, action: "trash") }, rejected: rejected,
            files: FilesPlanBody(items: accepted.count, files: accepted.count + 8, onDisk: onDisk, frees: frees, freesAtLeast: atLeast,
                                 countRequired: countNeeded != nil, countNeeded: countNeeded ?? 0,
                                 openNote: openNote, spaceNote: spaceNote))))
    }

    static func filesRun(_ ids: [String], skipped: [String: (reason: String, detail: String)] = [:], dry: Bool = false) -> [ScreenEngine.Step] {
        let moved = ids.filter { skipped[$0] == nil }
        let results = ids.map { id -> ScreenEngine.Step in
            let s = skipped[id]
            return .event(.result(ResultEvent(requestID: "x", item: id, path: "\(home)/Movies/\(id)", state: s == nil ? "trashed" : "skipped",
                                              reason: s?.reason ?? "", bytes: 1_000_000_000, dryRun: dry, trashedTo: s == nil ? "\(home)/.Trash/\(id)" : "",
                                              detail: s?.detail ?? "")))
        }
        return results + [.event(.runDone(RunDoneEvent(requestID: "x",
            summary: SummaryBody(trashed: moved.count, skipped: skipped.count, trashedBytes: Int64(moved.count) * 1_000_000_000, dryRun: dry),
            freeBefore: FreeBody(raw: 120_000_000_000), freeAfter: FreeBody(raw: 120_000_000_000))))]
    }

    /// Thirty files of one folder, for the confirmation that needs the person's count.
    static func filesMany() -> [ItemBody] {
        (1...30).map { fileItem("r\($0)", String(format: "Render %02d.mov", $0), mb: 600 + Int64($0) * 10, days: 200 + Double($0)) }
    }
}
