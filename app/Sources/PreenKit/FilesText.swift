import Foundation

/// The words of the Large Files screens, and the choices of its start screen.
/// The engine decides every rule; these only word them. No engine code is
/// ever shown: a reason or a note this table does not know gets a plain
/// sentence of its own.
public enum FilesText {
    public static let moduleName = "Large Files"
    public static let moduleLine = "Find big and old files in a folder you choose. Nothing is ticked: you pick what goes to the Trash."
    public static let chooseFolder = "Choose Folder"
    public static let changeFolder = "Change Folder"
    public static let noFolder = "No folder chosen yet"
    public static let scanNeedsFolder = "Choose a folder to look in."
    public static let moveToTrash = "Move to Trash"
    /// The main button: what it does, with the size it acts on. Nothing chosen leaves the words alone.
    public static func trashButton(count: Int, bytes: Int64, dryRun: Bool) -> String {
        if count == 0 { return dryRun ? "Dry Run" : moveToTrash }
        return dryRun ? "Dry Run \(SizeText.format(bytes))" : "Move \(SizeText.format(bytes)) to Trash"
    }
    public static let notLookedAt = "Not Looked At"
    public static let nothingFound = "Nothing found in this folder at this size. Try a smaller size, or another folder."
    public static let filterNothing = "No file matches this filter."
    public static let searchPrompt = "Search files"
    public static let searchNothing = "No file matches this search."
    public static let allowAccess = "Allow Access"

    // MARK: Start choices

    /// The least size of a file the scan looks for, in bytes (decimal, as Finder counts).
    public enum SizeFloor: Int64, CaseIterable, Identifiable, Sendable {
        case mb10 = 10_000_000, mb50 = 50_000_000, mb100 = 100_000_000, mb500 = 500_000_000
        case gb1 = 1_000_000_000, gb5 = 5_000_000_000
        public var id: Int64 { rawValue }
        public var title: String {
            switch self {
            case .mb10: "10 MB"
            case .mb50: "50 MB"
            case .mb100: "100 MB"
            case .mb500: "500 MB"
            case .gb1: "1 GB"
            case .gb5: "5 GB"
            }
        }
    }

    /// How long a file has not been opened to count as old.
    public enum AgeChoice: Int, CaseIterable, Identifiable, Sendable {
        case sixMonths = 6, oneYear = 12, twoYears = 24
        public var id: Int { rawValue }
        public var months: Int { rawValue }
        public var title: String {
            switch self {
            case .sixMonths: "6 months"
            case .oneYear: "1 year"
            case .twoYears: "2 years"
            }
        }
    }

    /// The folders offered as quick choices. Each is only a suggestion: the
    /// person clicks one, and the engine still checks it.
    public static func quickFolders(home: String) -> [(name: String, path: String)] {
        ["Desktop", "Documents", "Downloads", "Movies", "Music", "Pictures"].map { ($0, (home as NSString).appendingPathComponent($0)) }
    }

    /// A path with the home folder written as `~`, made safe to show and cut in the middle past `limit`
    /// characters. Only a path that is the home or inside it (a `/` follows the home) gets the `~`:
    /// a folder next to the home, such as `/Users/tom2` beside `/Users/tom`, keeps its own path.
    public static func homePath(_ path: String, home: String, limit: Int = 240) -> String {
        var p = path
        if !home.isEmpty, home != "/" {
            if path == home { p = "~" } else if path.hasPrefix(home + "/") { p = "~" + path.dropFirst(home.count) }
        }
        return DisplayText.path(p, limit: limit)
    }

    // MARK: A folder the engine refused

    /// What is left of the engine's refusal once the person's own words are taken out: the
    /// line's code ("scanner: files option: search folder refused:"), the folder that was
    /// chosen and the home folder (a name in them must never be taken for a reason), and the
    /// engine's remark in brackets (it may name a part of the path).
    static func refusalCore(_ engineMessage: String, folder: String, home: String) -> String {
        var m = engineMessage
        if let r = m.range(of: "refused:") { m = String(m[r.upperBound...]) }
        for p in [folder, home] where !p.isEmpty { m = m.replacingOccurrences(of: p, with: "") }
        if let r = m.range(of: " (") { m = String(m[..<r.lowerBound]) }
        return m.lowercased()
    }

    /// True when macOS did not let the engine read the folder.
    public static func folderNeedsAccess(_ engineMessage: String, folder: String = "", home: String = "") -> Bool {
        let m = refusalCore(engineMessage, folder: folder, home: home)
        // "cannot be read" with the system's "not permitted" or "denied": the folder is there, and macOS keeps Preen out.
        return m.contains("cannot be read") && (m.contains("permitted") || m.contains("denied"))
    }

    /// The engine's refusal of a folder as a sentence. The engine says it in a line that starts
    /// with a code of its own ("scanner: files option: ..."); that is never shown. `folder` and
    /// `home` are taken out of the line before its words are read.
    public static func folderRefusal(_ engineMessage: String, folder: String = "", home: String = "") -> String {
        let m = refusalCore(engineMessage, folder: folder, home: home)
        if m.contains("not inside the home folder") { return "Preen only looks in folders inside your home folder. Choose another folder." }
        if m.contains("does not exist") { return "That folder is not there any more. Choose another folder." }
        if m.contains("not an absolute path") || m.contains("not a clean path") { return "Choose the folder with the Choose Folder button." }
        if m.contains("is not a folder") { return "That is not a folder. Choose a folder." }
        if folderNeedsAccess(engineMessage, folder: folder, home: home) {
            return "macOS does not let Preen read that folder. Choose Allow Access, give Preen access, then scan again."
        }
        if m.contains("library or applications") || m.contains("hidden folder") || m.contains("node_modules") {
            return "Preen does not look inside Library, Applications, hidden folders, apps or node_modules. Choose another folder."
        }
        if m.contains("inside a package") {
            return "Preen does not look inside packages, app libraries or virtual machines. Choose another folder."
        }
        if m.contains("is a link") { return "That folder is reached through a link, which Preen never follows. Choose the real folder." }
        if m.contains("another volume") || m.contains("same volume") || m.contains("another disk") {
            return "That folder is on another disk than your home folder. Choose a folder on this Mac's own disk."
        }
        if m.contains("is refused") { return "Preen never looks in that folder, because it is protected. Choose another folder." }
        return "Preen cannot look in that folder. Choose another folder."
    }

    // MARK: Filters and sorts

    public static func filterTitle(_ f: FilesFilter) -> String {
        switch f {
        case .all: "All"
        case .large: "Large"
        case .old: "Old"
        }
    }

    public static func sortTitle(_ s: FilesSort) -> String {
        switch s {
        case .size: "Size"
        case .lastOpened: "Last Opened"
        case .name: "Name"
        }
    }

    /// What the chosen filter shows, in one line.
    public static func filterCaption(_ f: FilesFilter, age: AgeChoice) -> String {
        switch f {
        case .all: "Everything the scan found."
        case .large: "Files of 1 GB or more."
        case .old: "Files not opened for \(age.title) or more."
        }
    }

    // MARK: The kind of a file

    public static func kindName(_ kind: String) -> String {
        switch kind {
        case "video": "Video"
        case "audio": "Audio"
        case "image": "Image"
        case "archive": "Archive"
        case "disk-image": "Disk image"
        case "installer": "Installer"
        case "document": "Document"
        case "app": "App"
        case "library": "App library"
        case "vm": "Virtual machine"
        case "package": "Package"
        default: "File"
        }
    }

    // MARK: A row

    nonisolated(unsafe) private static let relativeFormatter: RelativeDateTimeFormatter = {
        let f = RelativeDateTimeFormatter()
        f.unitsStyle = .full
        return f
    }()

    /// "8 months ago" from an RFC 3339 time; "just now" within a minute.
    static func relative(_ iso: String?, now: Date) -> String {
        guard let d = AppList.date(iso) else { return "" }
        if now.timeIntervalSince(d) < 60 { return "just now" }
        return relativeFormatter.localizedString(for: d, relativeTo: now)
    }

    static func count(_ n: Int, _ one: String, _ many: String) -> String { n == 1 ? "1 \(one)" : "\(n.formatted()) \(many)" }

    /// The way a row says when the file was last opened and where the date comes from.
    public static func lastOpened(_ item: ItemBody, now: Date) -> String {
        guard AppList.date(item.lastUsed) != nil else { return "Last opened not known" }
        let when = relative(item.lastUsed, now: now)
        if item.files.lastOpenedSource == "modified" { return "Changed \(when), no opening date known" }
        return "Opened \(when)"
    }

    /// What removing one item gives back, in words. Never "0 B" for a size that is not known.
    public static func frees(_ item: ItemBody) -> String {
        let f = item.files
        if f.freesUnknown || f.frees == nil { return "frees not known" }
        let n = f.frees ?? 0
        if n <= 0 {
            if f.hardLinks > 0 { return "frees nothing: another name of this file stays" }
            if f.sharesBlocks == "all" { return "frees nothing: shares its space with a copy" }
            return "frees nothing"
        }
        if f.sharesBlocks == "some" || f.sharesBlocks == "all" { return "frees \(SizeText.format(n)), shares space with a copy" }
        return "frees \(SizeText.format(n))"
    }

    /// A mark on a row: a short phrase, and how serious it is.
    public struct Mark: Equatable, Sendable {
        public enum Tier: Equatable, Sendable { case note, caution, locked }
        public var text: String
        public var symbol: String
        public var tier: Tier
    }

    /// The marks of a row, in words. A row that cannot be ticked also gets its
    /// reason from `unselectableReason`.
    public static func marks(_ item: ItemBody) -> [Mark] {
        let f = item.files
        var out: [Mark] = []
        if f.recent {
            let days = f.recentDays > 0 ? f.recentDays : 7
            out.append(Mark(text: "Changed in the last \(days) days", symbol: "clock.badge.exclamationmark", tier: .caution))
        }
        if !f.openBy.isEmpty {
            out.append(Mark(text: "Open in \(DisplayText.safe(f.openBy))", symbol: "app.badge", tier: .caution))
        } else if f.openUnknown {
            out.append(Mark(text: "Cannot tell whether it is open", symbol: "questionmark.circle", tier: .caution))
        }
        switch f.locked {
        case "locked": out.append(Mark(text: "Locked", symbol: "lock", tier: .locked))
        case "other-owner": out.append(Mark(text: "Belongs to someone else", symbol: "person.fill.xmark", tier: .locked))
        default: break
        }
        switch f.synced {
        case "icloud": out.append(Mark(text: "Synced with iCloud, asks first", symbol: "icloud", tier: .caution))
        case "file-provider": out.append(Mark(text: "Synced by a cloud service, asks first", symbol: "icloud", tier: .caution))
        case "unknown": out.append(Mark(text: "May be synced, asks first", symbol: "icloud", tier: .caution))
        default:
            if item.risk == "never-auto" {
                let what = f.kind == "library" ? "App library" : (f.kind == "vm" ? "Virtual machine" : "Needs a yes of its own")
                out.append(Mark(text: what == "Needs a yes of its own" ? what : "\(what), asks first", symbol: "hand.raised", tier: .caution))
            }
        }
        if !f.elsewhere.isEmpty {
            out.append(Mark(text: "Offered in \(moduleLabel(f.elsewhere))", symbol: "arrow.triangle.branch", tier: .note))
        }
        if f.elsewhereInside {
            out.append(Mark(text: "Holds an item another module offers", symbol: "shippingbox", tier: .note))
        }
        return out
    }

    /// The name the window shows for a module the engine names by id.
    public static func moduleLabel(_ id: String) -> String { ModuleNames.name(for: id, fallback: id) }

    /// Why a row cannot be ticked, or nil when it can. The engine decides again
    /// when the plan is made.
    public static func unselectableReason(_ item: ItemBody) -> String? {
        let f = item.files
        if !f.elsewhere.isEmpty { return "\(moduleLabel(f.elsewhere)) offers this one, so it stays here. Clean it there." }
        if f.elsewhereInside { return "It holds something that another module offers, so it stays." }
        switch f.locked {
        case "locked": return "It is locked, so Preen cannot move it. Unlock it in Finder first."
        case "other-owner": return "It belongs to someone else, so Preen cannot move it."
        default: break
        }
        if !f.openBy.isEmpty { return "\(DisplayText.safe(f.openBy)) has it open. Close it there, then scan again." }
        if f.openUnknown { return "Preen cannot tell whether an app has it open, so it stays. Scan again." }
        if f.recent {
            let days = f.recentDays > 0 ? f.recentDays : 7
            return "It changed in the last \(days) days, so it stays for now."
        }
        if item.partial { return "Part of it could not be read, so it stays." }
        return nil
    }

    // MARK: The confirmation

    public static func confirmTitle(items: Int) -> String {
        items == 1 ? "Move 1 item to the Trash?" : "Move \(items) items to the Trash?"
    }

    public static func onDiskLine(items: Int, files: Int, onDisk: Int64) -> String {
        var s = "\(count(items, "item", "items")), \(SizeText.format(onDisk)) on disk"
        if files > items { s += ", \(files.formatted()) files in all" }
        return s
    }

    /// What the plan frees. "At least" when the engine says so; "not known" and never "0 B" when nothing is known.
    public static func freesLine(frees: Int64, atLeast: Bool) -> String {
        if atLeast && frees <= 0 { return "How much space this frees is not known" }
        if frees <= 0 { return "This frees no space" }
        let size = atLeast ? "at least \(SizeText.format(frees))" : SizeText.format(frees)
        return "Frees \(size) once the Trash is emptied"
    }

    public static func countPrompt(_ needed: Int) -> String {
        "This is a large clean. To go on, type the number of items: \(needed.formatted())."
    }

    public static let countFieldHint = "Number of items"
    public static let countWrong = "That is not the number of items. Type the number shown above."
    /// Shown by the count field after an entry that is not the number.
    public static let countWrongEntry = "That is not the number of items. Type it with the digits 0 to 9, as shown above."

    /// Under a list of the confirmation that is longer than the card shows at once.
    public static func scrollLine(shown: Int, total: Int) -> String { "Showing \(shown) of \(total). Scroll for the rest." }

    /// What the list shows while a search is typed.
    public static func searchCaption(_ query: String) -> String { "Files with \u{201C}\(DisplayText.safe(query))\u{201D} in the name or the path." }

    /// The line over the list of the confirmation when a filter or the search hides ticked items.
    public static func hiddenLine(items: Int, hidden: Int) -> String? {
        guard hidden > 0 else { return nil }
        return "\(count(items, "item", "items")), including \(hidden.formatted()) not shown in the list behind"
    }

    public static let askIntro1 = "This one asks first. It stays unless you switch it on."
    public static let askIntroMany = "These ask first. Each stays unless you switch it on."

    /// What a yes does to one item that asks first.
    public static func askGoes(_ item: ItemBody) -> String {
        switch item.files.synced {
        case "icloud", "file-provider":
            return "Also removed from iCloud and your other devices. It goes to the Trash here."
        case "unknown":
            return "It may be synced, so it may also go from your other devices. It goes to the Trash here."
        default:
            return "Goes to the Trash. You can put it back."
        }
    }

    public static let planChanged = "The plan was not what you were shown, so nothing was moved. Scan again."
    public static let scanTooOld = "This scan is too old to use. Scan again."

    // MARK: Done

    public static let doneSpaceNote = "The space comes back when the Trash is emptied. Copies that Time Machine keeps on this disk can hold the space longer."

    // MARK: The Downloads list

    public static let otherSource = "Other"
    /// The longest source name shown, in characters. The engine caps it too; it is capped again here.
    public static let sourceLimit = 40

    public static func listTitle(_ l: FilesList) -> String {
        switch l {
        case .largeOld: "Large and old"
        case .downloads: "Downloads"
        case .duplicates: "Duplicates"
        case .similar: "Similar photos"
        case .sizes: "Folder sizes"
        }
    }

    /// The sentence under the title of Large Files. Only the two searches that have a least size name the folder and
    /// that size in front; Downloads and Folder sizes show everything, so they name neither.
    public static func head(_ l: FilesList, folder: String?, home: String, largeFloor: String, caption: String) -> String {
        if l == .sizes, let folder, folder == home {
            return caption.replacingOccurrences(of: "this folder", with: "your home folder")
        }
        guard let folder, l != .downloads, l != .sizes else { return caption }
        let floor = l == .similar ? similarFloor : l == .duplicates ? "100 KB" : largeFloor
        let path = homePath(folder, home: home, limit: 50)
        return "\(path == "~" ? "Home folder" : path), \(floor) or more. \(caption)"
    }

    public static func listCaption(_ l: FilesList, ticks: Bool = false) -> String {
        switch l {
        case .largeOld: "Big files and files you have not opened for a long time."
        case .downloads: "Everything in your Downloads folder, by the app it came from. Nothing is ticked until you pick it."
        case .duplicates: "Files with the same content. One copy of each always stays."
        case .similar: "Pictures that look alike. One picture of each group always stays."
        case .sizes: ticks ? "Everything in this folder, largest first. Tick what you want to move to the Trash."
            : "Everything in this folder, largest first."
        }
    }

    public static func downloadsSortTitle(_ s: DownloadsSort) -> String {
        switch s {
        case .added: "Date Added"
        case .size: "Size"
        case .name: "Name"
        }
    }

    public static let downloadsNothing = "Nothing to show in Downloads."
    public static let downloadsNothingSearch = "No file in Downloads matches this search."
    public static func itemsLine(_ n: Int) -> String { count(n, "item", "items") }
    public static let sourceTickHelp = "Tick every file from this source that can be ticked"

    /// A source name from a file's quarantine attribute. It is untrusted text: control and invisible formatting characters
    /// are taken out, the length is capped, and a name that is empty afterwards is "Other".
    public static func cleanSource(_ raw: String) -> String {
        var out = String.UnicodeScalarView()
        for u in raw.unicodeScalars {
            switch u.properties.generalCategory {
            case .control:
                if u == "\t" || u == "\n" || u == "\r" { out.append(" ") }
            case .format, .lineSeparator, .paragraphSeparator, .privateUse, .unassigned, .surrogate:
                continue
            default:
                out.append(u)
            }
        }
        var t = String(out).split(separator: " ", omittingEmptySubsequences: true).joined(separator: " ")
        t = t.trimmingCharacters(in: .whitespacesAndNewlines)
        if t.count > sourceLimit { t = String(t.prefix(sourceLimit - 1)) + "\u{2026}" }
        return t.isEmpty ? otherSource : t
    }

    /// "Added 3 months ago", or "Date added not known".
    public static func addedLine(_ item: ItemBody, now: Date) -> String {
        guard AppList.date(item.files.added) != nil else { return "Date added not known" }
        return "Added \(relative(item.files.added, now: now))"
    }

    /// The kind of a Downloads row: "Folder" for a plain folder.
    public static func downloadKind(_ item: ItemBody) -> String {
        item.files.folder ? "Folder" : kindName(item.files.kind)
    }

    /// Where a Downloads item came from, for the confirmation. Nil for an item that is not from Downloads.
    public static func sourceLine(_ item: ItemBody) -> String? {
        guard item.group == filesDownloadsGroup || !item.files.source.isEmpty else { return nil }
        let name = cleanSource(item.files.source)
        return name == otherSource ? "Source not known" : "From \(name)"
    }

    /// One note of the Downloads scan as a quiet line.
    public static func downloadsNoteLine(_ n: NoteBody, index: Int) -> NoteLine {
        let id = "dl\(index):\(n.reason):\(n.path)"
        let detail = DisplayText.safe(n.detail)
        let lead = detail.isEmpty ? "" : sentence(detail)
        let where_ = DisplayText.path(n.path, limit: 60)
        switch n.reason {
        case "hidden":
            return NoteLine(id: id, title: "Hidden entries", text: "\(lead) Hidden entries are not listed.".trimmed)
        case "cloud-only-files":
            return NoteLine(id: id, title: "Stored only in iCloud",
                            text: (lead.isEmpty ? "Some files are stored only in iCloud." : lead) + " Preen never opens them.")
        case "cloud-only-folder":
            return NoteLine(id: id, title: "Stored only in iCloud", text: "\(where_) is stored only in iCloud, so Preen did not open it.")
        case "photos-library":
            return NoteLine(id: id, title: "Photos library", text: "A Photos library in Downloads was not looked at. Manage it in the Photos app.")
        case "unreadable":
            return NoteLine(id: id, title: "Could not be read", text: (lead.isEmpty ? "Some entries could not be read." : lead) + (lead.hasPrefix("1 ") ? " It is not listed." : " They are not listed."))
        case "protected":
            return NoteLine(id: id, title: "Protected", text: "\(where_) is protected, so it is not listed.")
        case "other-device":
            return NoteLine(id: id, title: "On another disk", text: "\(where_) is on another disk, so it is not listed.")
        case "walk-cap":
            return NoteLine(id: id, title: "List cut short",
                            text: (lead.isEmpty ? "Downloads holds more entries than Preen lists." : lead) + " Some entries are missing from the list.")
        default:
            return NoteLine(id: id, title: "Not looked at", text: lead.isEmpty ? "Something in Downloads was not looked at." : lead)
        }
    }

    // MARK: The Duplicates list

    public static let similarChooseThere = "This is a picture. Choose it under Similar photos, where one of each group stays."
    public static let similarScanFirst = "This list comes from a scan for similar photos. Scan the folder again to choose this file."
    public static let scanAgain = "Scan Again"

    /// The reason of a picture of a similar clean: "changed" has words of its own there.
    static func pictureReason(_ code: String) -> String { code == "changed" ? "picture-changed" : code }

    public static let duplicatesIntro = "Preen compares the contents of files of 100 KB and more in this folder. This reads the files, so it takes longer than the first scan."
    public static let findDuplicates = "Find Duplicates"
    public static let duplicatesNothing = "No files with the same content were found."
    public static let duplicatesSharedHeading = "These copies already share their space"
    public static let freesAlmostNothing = "frees almost nothing"
    public static let staysMark = "Stays"
    public static let keepThisOne = "Keep This One"
    public static let selectOtherCopies = "Select the Other Copies"

    /// The hashing line of the scanning screen.
    public static func comparingLine(read: Int64, left: Int64?) -> String {
        "Comparing files: \(SizeText.format(read)) read, about \(SizeText.format(left ?? 0)) left"
    }

    /// "3 copies, 1.2 GB each".
    public static func copiesLine(_ g: DuplicateGroup) -> String {
        "\(count(g.copies.count, "copy", "copies")), \(SizeText.format(g.copySize)) each"
    }

    /// What a group frees, at the right of its row.
    public static func groupFrees(_ g: DuplicateGroup) -> String {
        g.shared ? freesAlmostNothing : "frees \(SizeText.format(g.gain))"
    }

    /// "Modified 3 months ago", or "Date modified not known".
    public static func modifiedLine(_ item: ItemBody, now: Date) -> String {
        guard AppList.date(item.files.modified) != nil else { return "Date modified not known" }
        return "Modified \(relative(item.files.modified, now: now))"
    }

    /// One note of the duplicates comparison as a quiet line.
    public static func duplicatesNoteLine(_ n: NoteBody, index: Int) -> NoteLine {
        let detail = DisplayText.safe(n.detail)
        let lead = detail.isEmpty ? "" : sentence(detail)
        let text: String = switch n.reason {
        case "walk-cap": "Not every file was compared. \(lead)"
        case "dup-not-run": "Duplicates were not looked for. \(lead)"
        case "dup-hard-links": "\(lead) Several names of one file free nothing, so they are not listed as copies."
        case "dup-read-errors": "\(lead) A file that cannot be read is in no group."
        case "dup-changed": "\(lead) Scan again to compare them."
        case "dup-read-cap": "\(lead) The rest was not compared."
        case "dup-clones-not-read": "\(lead) Removing one of them may free little."
        case "dup-group-dropped": "\(lead) Scan again to see them."
        default: lead.isEmpty ? "Some files were not compared." : lead
        }
        return NoteLine(id: "dup\(index):\(n.reason):\(n.path)", title: "Duplicates", text: text.trimmed)
    }

    // MARK: The Folder sizes list

    public static let sizesIntro = "Preen measures every folder below this one, hidden folders and the Library included. This can take a few minutes."
    public static let measureFolders = "Measure folders"
    public static let sizesCapped = "This folder has more levels than Preen lists; deeper folders are shown as one line."
    /// "Movies: 25.0 GB, 5% of the disk". A part below one percent is said as such, never as nothing.
    public static func sizesOfDisk(_ name: String, _ bytes: Int64, of total: Int64) -> String {
        let part = total > 0 ? min(100, max(0, Double(bytes) / Double(total) * 100)) : 0
        let share = part > 0 && part < 1 ? "less than 1%" : "\(Int(part.rounded()))%"
        return "\(DisplayText.safe(name)): \(SizeText.format(bytes)), \(share) of the disk"
    }
    public static let sizesFailed = "Preen could not measure this folder."
    public static let sizesEmpty = "This folder is empty."

    /// The measuring line of the scanning screen.
    public static func measuringLine(items: Int, bytes: Int64) -> String {
        "Measuring: \(items) items, \(SizeText.format(bytes))"
    }

    /// The name of a node; the "smaller" line says how many items it stands for.
    public static func sizeName(_ n: SizeNode) -> String {
        n.kind == "smaller" ? count(Int(n.entries), "smaller item", "smaller items") : DisplayText.safe(n.name)
    }

    /// The size at the right of a row: "at least" when part of it could not be measured, and
    /// "not measured" when nothing was.
    public static func sizeFigure(_ n: SizeNode) -> String {
        if n.partial && n.onDisk <= 0 { return "not measured" }
        return n.partial ? "at least \(SizeText.format(n.onDisk))" : SizeText.format(n.onDisk)
    }

    /// The second line at the right, when part of the node is in iCloud only.
    public static func sizeCloud(_ n: SizeNode) -> String? {
        n.cloud > 0 ? "\(SizeText.format(n.cloud)) more in iCloud only" : nil
    }

    /// The line under the name of a folder or package: "12 items"; nil for other kinds.
    public static func sizeEntries(_ n: SizeNode) -> String? {
        n.kind == "folder" || n.kind == "package" ? count(Int(n.entries), "item", "items") : nil
    }

    /// The accessibility value of a row's bar.
    public static func sizeShareLabel(_ share: Double) -> String {
        DiskMapText.share(share)
    }

    // MARK: Notes of the scan (what was not looked at)

    public struct NoteLine: Equatable, Sendable, Identifiable {
        public var id: String
        public var title: String
        public var text: String
    }

    private static func sentence(_ d: String) -> String { d.isEmpty ? "" : ResultText.sentence(fromDetail: d) }

    public static func noteLine(_ n: NoteBody, index: Int) -> NoteLine {
        let id = "\(index):\(n.reason):\(n.path)"
        let detail = DisplayText.safe(n.detail)
        let size = n.bytes > 0 ? " (\(SizeText.format(n.bytes)))" : ""
        switch n.reason {
        case "hidden":
            return NoteLine(id: id, title: "Hidden items",
                            text: "\(sentence(detail)) Hidden folders hold other programs' data, so Preen does not look in them.".trimmed)
        case "cloud-only-files":
            let lead = detail.isEmpty ? "Some files are stored only in iCloud\(size)." : sentence(detail)
            return NoteLine(id: id, title: "Stored only in iCloud",
                            text: "\(lead) They use no space on this Mac, so removing them frees nothing. Preen never opens them.")
        case "cloud-only-folder":
            return NoteLine(id: id, title: "Folder stored only in iCloud",
                            text: "\(DisplayText.path(n.path, limit: 90)) is stored only in iCloud, so Preen did not open it.")
        case "build-folders":
            return NoteLine(id: id, title: "Build folders",
                            text: "\(sentence(detail)) Look in Code and Builds for them.".trimmed)
        case "photos-library":
            return NoteLine(id: id, title: "Photos library",
                            text: "Your Photos library was not looked at. Manage it in the Photos app.")
        case "process-policy":
            return NoteLine(id: id, title: "Files not looked at",
                            text: "Preen could not make sure it would not download iCloud files, so it did not look at your files.")
        case "folder-refused":
            return NoteLine(id: id, title: "A folder was skipped",
                            text: "\(DisplayText.path(n.path, limit: 90)) was skipped. \(sentence(detail))".trimmed)
        case "walk-cap":
            return NoteLine(id: id, title: "The scan stopped early",
                            text: "This folder is very large, so Preen stopped looking after a limit. What it found is listed, but some files may be missing.")
        default:
            return NoteLine(id: id, title: "Not looked at", text: sentence(detail).isEmpty ? "Something was not looked at." : sentence(detail))
        }
    }

    // MARK: Reasons

    /// The reasons of a Files plan and run, in words. Each is added to the
    /// shared table (`ResultText`), so a reason is never shown as its code.
    /// The engine's own codes are listed in core/executor/files.go and
    /// core/plan/files.go.
    public static let reasonSentences: [String: String] = [
        "file-open": "An app has it open, so it was left alone. Close it there and scan again.",
        "open-unknown": "Preen cannot tell whether an app has it open, so it was left alone. Scan again.",
        "recently-changed": "It changed in the last few days, so it was left alone for now.",
        "offered-elsewhere": "Another module offers this one, so it was left alone here. Clean it there.",
        "duplicate-path": "This file was listed twice, so the second one was left alone.",
        "locked": "It is locked or belongs to someone else, so Preen cannot move it.",
        "cloud-only": "It is stored only in iCloud now, so Preen left it alone. Nothing was downloaded.",
        "no-copy-left": "No copy of this file could be shown to be still in place, so it was left alone.",
        "last-copy": "That would leave no copy of this file in place, so it was left alone.",
        "no-kept-picture": "The picture of its group that was to stay was opened, changed or moved after the comparison, so this one was left alone. Find similar photos again.",
        "picture-changed": "It was opened or changed after the comparison. Find similar photos again.",
        "inside-selected": "It lies inside another item of this clean, so it was not moved on its own.",
    ]

    /// The codes this window words for the Files module, for the coverage test.
    public static var reasonCodes: [String] { reasonSentences.keys.sorted() }

    /// The same reasons as the confirmation words them: nothing has run yet, so an item "stays".
    static let confirmSentences: [String: String] = [
        "picture-changed": "It was opened or changed after the comparison. Find similar photos again.",
        "file-open": "An app has it open, so it stays. Close it there and scan again.",
        "open-unknown": "Preen cannot tell whether an app has it open, so it stays. Scan again.",
        "recently-changed": "It changed in the last few days, so it stays for now.",
        "offered-elsewhere": "Another module offers this one, so it stays here. Clean it there.",
        "duplicate-path": "This file is listed twice, so it moves once and the second stays.",
        "locked": "It is locked or belongs to someone else, so it stays.",
        "no-copy-left": "No copy of this file could be shown to be still in place, so it stays.",
        "last-copy": "That would leave no copy of this file in place, so it stays.",
        "inside-selected": "It lies inside another item that moves, so it goes with that item.",
        "unknown-item": "It is not part of this scan any more, so it stays. Scan again.",
        "partial": "Part of it could not be read, so it stays.",
        "protected": "It is protected, so it stays.",
        "ignored": "It is on the ignore list, so it stays.",
        "policy": "The rules do not allow it to be moved to the Trash, so it stays.",
        "not-in-scope": "It belongs to a part that this clean does not cover, so it stays.",
    ]

    /// The reason of an item the plan refused, for the confirmation: the present tense, and the engine's remark where it makes the words plainer.
    public static func confirmReason(_ code: String, detail: String) -> String {
        guard let base = confirmSentences[code] else { return OverviewText.rejectionText(reason: code, detail: detail) }
        switch code {
        case "file-open":
            if detail.hasSuffix(" has it open"), detail.count < 120 {
                return "\(DisplayText.safe(detail)), so it stays. Close the file there and scan again."
            }
        case "offered-elsewhere":
            if detail.hasPrefix("offered in ") {
                let id = String(detail.dropFirst("offered in ".count))
                return "\(moduleLabel(id)) offers this one, so it stays here. Clean it there."
            }
        case "recently-changed":
            if detail.hasPrefix("changed within the last "), detail.hasSuffix(" days") {
                return "It \(DisplayText.safe(detail)), so it stays for now."
            }
        default: break
        }
        return base
    }

    /// The words for a reason of the Files module, with the engine's remark
    /// where that makes it plainer. Nil for a reason that is not one of these.
    public static func reason(_ code: String, detail: String) -> String? {
        guard let base = reasonSentences[code] else { return nil }
        switch code {
        case "file-open":
            // "Preview has it open".
            if detail.hasSuffix(" has it open"), detail.count < 120 {
                return "\(DisplayText.safe(detail)), so it was left alone. Close the file there and scan again."
            }
        case "offered-elsewhere":
            // "offered in cleanup".
            if detail.hasPrefix("offered in ") {
                let id = String(detail.dropFirst("offered in ".count))
                return "\(moduleLabel(id)) offers this one, so it was left alone here. Clean it there."
            }
        case "recently-changed":
            if detail.hasPrefix("changed within the last "), detail.hasSuffix(" days") {
                return "It \(DisplayText.safe(detail)), so it was left alone for now."
            }
        default: break
        }
        return base
    }
}

extension String {
    fileprivate var trimmed: String { trimmingCharacters(in: .whitespacesAndNewlines) }
}
