import Foundation

// The Downloads review of the Files module: its own list next to Large and old,
// grouped by the app a file came from. The engine decides what is listed and
// what may be ticked; this file only arranges and words it.

/// The lists of the Files screen after a scan.
public enum FilesList: String, CaseIterable, Identifiable, Sendable { case largeOld, downloads, duplicates, similar, sizes; public var id: String { rawValue } }

/// How the rows inside one source are ordered.
public enum DownloadsSort: String, CaseIterable, Identifiable, Sendable { case added, size, name; public var id: String { rawValue } }

/// The id of the Downloads group and of the Large and old group, as the engine names them.
public let filesDownloadsGroup = "downloads"
public let filesLargeOldGroup = "large-old"
/// The rule whose notes are shown over the Downloads list.
public let filesDownloadsRule = "files.downloads"
/// The id of the Duplicates group, and the rule whose notes are shown over the Duplicates list.
public let filesDuplicatesGroup = "duplicates"
public let filesDuplicatesRule = "files.duplicates"
/// The rule whose notes are shown over the Folder sizes list, and the progress stage of the walk that measures it.
public let filesSizesRule = "files.sizes"

/// The rows of one source (the app the files came from) in the Downloads list.
public struct DownloadSource: Equatable, Sendable, Identifiable {
    /// The name without case: the key that groups the rows.
    public var id: String
    /// The name to show: plain text, without control or invisible characters, and short.
    public var name: String
    public var items: [ItemBody]
    public var isOther: Bool { id == FilesText.otherSource.lowercased() }
    public var bytes: Int64 { items.reduce(0) { $0 + $1.sizeOnDisk } }
}

extension FilesModel {
    /// True when the Large and old list shows the item: its own items, and the items of other lists that say so.
    static func inLargeOld(_ item: ItemBody) -> Bool {
        item.group == filesLargeOldGroup || item.files.alsoIn.contains(filesLargeOldGroup)
    }

    /// True when the Duplicates list shows the item: it is a copy in a group of equal files.
    static func inDuplicates(_ item: ItemBody) -> Bool { !item.files.dupGroup.isEmpty }

    /// True when the Downloads list shows the item.
    static func inDownloads(_ item: ItemBody) -> Bool {
        item.group == filesDownloadsGroup || item.files.alsoIn.contains(filesDownloadsGroup)
    }

    /// The items of the Downloads list, whatever the sort or the search.
    public var downloadItems: [ItemBody] { items.filter(Self.inDownloads) }

    /// The items of the Large and old list, whatever the filter or the search.
    public var largeOldItems: [ItemBody] { items.filter(Self.inLargeOld) }

    /// The sources of the Downloads list: by name without case, Other last. Inside a source the rows follow `downloadsSort`.
    public var downloadSources: [DownloadSource] {
        Self.sources(downloadItems, sort: downloadsSort, query: query)
    }

    static func sources(_ items: [ItemBody], sort: DownloadsSort, query: String) -> [DownloadSource] {
        let q = cleanQuery(query)
        var by: [String: DownloadSource] = [:]
        for item in items where matches(item, q) {
            let name = FilesText.cleanSource(item.files.source)
            let key = name.lowercased()
            if by[key] == nil { by[key] = DownloadSource(id: key, name: name, items: []) }
            by[key]?.items.append(item)
        }
        var out = Array(by.values)
        for i in out.indices { out[i].items = sortRows(out[i].items, sort: sort) }
        out.sort { a, b in
            if a.isOther != b.isOther { return b.isOther }
            let c = a.name.compare(b.name, options: [.caseInsensitive, .numeric])
            return c == .orderedSame ? a.id < b.id : c == .orderedAscending
        }
        return out
    }

    private static func sortRows(_ rows: [ItemBody], sort: DownloadsSort) -> [ItemBody] {
        switch sort {
        case .added:
            // The oldest first; an entry with no date added last.
            return rows.map { (date: AppList.date($0.files.added), item: $0) }.sorted {
                switch ($0.date, $1.date) {
                case (nil, nil): return $0.item.path < $1.item.path
                case (nil, _): return false
                case (_, nil): return true
                case (let x?, let y?): return x == y ? $0.item.path < $1.item.path : x < y
                }
            }.map(\.item)
        case .size:
            return rows.sorted { ($0.sizeOnDisk, $1.path) > ($1.sizeOnDisk, $0.path) }
        case .name:
            return rows.map { (name: $0.displayName, item: $0) }.sorted {
                let c = $0.name.localizedStandardCompare($1.name)
                return c == .orderedSame ? $0.item.path < $1.item.path : c == .orderedAscending
            }.map(\.item)
        }
    }

    /// The notes of the scan that belong to Downloads.
    public var downloadNotes: [NoteBody] { notes.filter { $0.rule == filesDownloadsRule } }

    /// The Downloads notes as quiet lines over the list.
    public var downloadNoteLines: [FilesText.NoteLine] {
        downloadNotes.enumerated().map { FilesText.downloadsNoteLine($1, index: $0) }
    }

    // MARK: The source tick

    /// The rows of a source the group tick may tick: ones the item tick allows, "asks first" rows included, not offered by another module.
    func tickableIDs(_ source: DownloadSource) -> [String] {
        source.items.filter { canSelect($0) && $0.files.elsewhere.isEmpty }.map(\.id)
    }

    /// All, some or none of the rows the group tick covers. Nil when it covers no row (the source has no tick).
    public func sourceTick(_ source: DownloadSource) -> TickState? {
        let ids = tickableIDs(source)
        guard !ids.isEmpty else { return nil }
        let n = ids.filter { isSelectedID($0) }.count
        return n == 0 ? .off : (n == ids.count ? .on : .mixed)
    }

    /// The one group tick of this module. A source that is not all ticked gets all its coverable rows ticked; a source that
    /// is all ticked gets the same rows unticked. Rows the tick does not cover stay as they were.
    public func toggleSource(_ key: String) {
        guard state == .list, let source = downloadSources.first(where: { $0.id == key }) else { return }
        let ids = tickableIDs(source)
        guard !ids.isEmpty else { return }
        guard !ids.allSatisfy({ isSelectedID($0) }) else { setSelected(ids, on: false); return }
        // One at a time, so that one copy of each file stays.
        for item in items where ids.contains(item.id) && !leavesNoCopy(item) { setSelected([item.id], on: true) }
    }
}
