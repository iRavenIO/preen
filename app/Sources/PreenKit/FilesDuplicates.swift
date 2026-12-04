import Foundation

// The Duplicates list of the Files module: copies of the same content, one
// group per content. The engine decides what is a copy, which copy it suggests
// keeping and what may be ticked; this file only arranges it and keeps the
// person's choice of the copy that stays.

/// The copies of one content in the Duplicates list.
public struct DuplicateGroup: Identifiable, Equatable, Sendable {
    /// The engine's `dup_group`: the same on every copy of this content.
    public var id: String
    /// Every copy, sorted by path.
    public var copies: [ItemBody]
    /// The id of the copy the engine suggests keeping, or the first copy when it marked none.
    public var suggested: String
    /// What removing every copy but the suggested one gives back.
    public var gain: Int64
    /// True when the copies already share their space: removing them frees almost nothing.
    public var shared: Bool

    public init(id: String, copies: [ItemBody]) {
        self.id = id
        self.copies = copies
        let keep = copies.first(where: { $0.files.dupKeep })?.id ?? copies.first?.id ?? ""
        suggested = keep
        gain = copies.filter { $0.id != keep }.reduce(0) { $0 + ($1.files.frees ?? $1.sizeOnDisk) }
        shared = gain == 0
    }

    /// The size of one copy, for the group row.
    public var copySize: Int64 { copies.first?.sizeOnDisk ?? 0 }
}

extension FilesModel {
    /// The items of the Duplicates list.
    public var duplicateItems: [ItemBody] { items.filter(Self.inDuplicates) }

    /// The groups of the Duplicates list: two copies or more each, copies by path; groups that free space first,
    /// the most first, then by id.
    public var duplicateGroups: [DuplicateGroup] { Self.groups(duplicateItems) }

    static func groups(_ items: [ItemBody]) -> [DuplicateGroup] {
        var by: [String: [ItemBody]] = [:]
        for item in items where !item.files.dupGroup.isEmpty { by[item.files.dupGroup, default: []].append(item) }
        var out = by.compactMap { key, copies -> DuplicateGroup? in
            guard copies.count >= 2 else { return nil }
            return DuplicateGroup(id: key, copies: copies.sorted { ($0.path, $0.id) < ($1.path, $1.id) })
        }
        out.sort { a, b in
            if a.shared != b.shared { return !a.shared }
            if a.gain != b.gain { return a.gain > b.gain }
            return a.id < b.id
        }
        return out
    }

    /// The groups the list shows under the search: a group stays when one of its copies matches.
    public var shownDuplicateGroups: [DuplicateGroup] {
        let q = Self.cleanQuery(query)
        let all = duplicateGroups
        return q.isEmpty ? all : all.filter { $0.copies.contains { Self.matches($0, q) } }
    }

    /// The notes of the scan that belong to Duplicates.
    public var duplicateNotes: [NoteBody] { notes.filter { $0.rule == filesDuplicatesRule } }

    /// The Duplicates notes as quiet lines over the list.
    public var duplicateNoteLines: [FilesText.NoteLine] {
        duplicateNotes.enumerated().map { FilesText.duplicatesNoteLine($1, index: $0) }
    }

    /// The copy that stays in a group: the person's choice when it is still a copy of the group, else the suggestion.
    public func keptCopy(_ g: DuplicateGroup) -> String {
        if let k = keptByGroup[g.id], g.copies.contains(where: { $0.id == k }) { return k }
        return g.suggested
    }

    /// Makes `item` the copy that stays in its group, and unticks it.
    public func keep(_ item: ItemBody, in g: DuplicateGroup) {
        guard state == .list, g.copies.contains(where: { $0.id == item.id }) else { return }
        keptByGroup[g.id] = item.id
        setSelected([item.id], on: false)
    }

    /// Ticks every copy of the group that may be ticked, except the one that stays; unticks that one. Other groups
    /// keep their ticks.
    public func selectOthers(in g: DuplicateGroup) {
        guard state == .list else { return }
        let kept = keptCopy(g)
        let others = g.copies.filter { $0.id != kept && canSelect($0) }.map(\.id)
        setSelected([kept], on: false)
        setSelected(others, on: true)
    }

    /// True when ticking `item` would leave no unticked copy of its group. The engine refuses such a plan
    /// (`last-copy`); the list does not offer it.
    func leavesNoCopy(_ item: ItemBody) -> Bool {
        let key = item.files.dupGroup
        guard !key.isEmpty else { return false }
        return !items.contains { $0.id != item.id && $0.files.dupGroup == key && !isSelectedID($0.id) }
    }

    /// Scans the same folder again with the same choices and compares contents. Only from the list; the results
    /// replace the list's and the Duplicates list opens.
    public func scanDuplicates() async {
        guard state == .list else { return }
        await scan(duplicates: true)
    }
}
