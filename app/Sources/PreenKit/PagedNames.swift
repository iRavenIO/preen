import Foundation

/// The state of the names sheet of one list (design 23): the query, the names read so far in pages, the list's
/// count and the number of matches, and what is being read. It holds at most `cap` names.
public struct PagedNames: Equatable, Sendable {
    public enum Phase: Equatable, Sendable {
        /// The first page of the query is being read.
        case first
        case shown
        /// A next page is being read.
        case more
        /// The first page could not be read; the words say why.
        case failed(String)
    }

    /// The most names the sheet holds.
    public static let cap = 2000

    public private(set) var query = ""
    public private(set) var names: [String] = []
    /// How many names the list holds, once an answer said it.
    public private(set) var count: Int?
    /// How many names match the query, once an answer said it.
    public private(set) var matched: Int?
    public private(set) var phase: Phase = .first
    /// The words of a next page that could not be read. Nothing is asked again until `retryMore`.
    public private(set) var moreFailed: String?
    /// The engine's place: how many matches the pages read so far covered. A name already held is not added
    /// again, so this can be more than `names.count`.
    public private(set) var served = 0
    /// True after a next page with no names: nothing more is asked.
    private var ended = false

    public init() {}

    /// The state of an answer already given, as a picture shows it.
    public init(query: String, found: FwListFound) {
        self.query = query
        phase = .first
        took(found, for: query)
    }

    /// A new search: the old names stay until its first page comes, so the rows do not flash.
    public mutating func start(query: String) {
        self.query = query
        phase = .first
        moreFailed = nil
    }

    /// Takes one answer. An answer for another query is dropped, and so is a page that does not start where the
    /// held names end. A first page replaces the names; a next page adds to them, never past `cap`, never a name
    /// already held.
    public mutating func took(_ f: FwListFound, for query: String) {
        guard query == self.query else { return }
        switch phase {
        case .first:
            guard f.offset == 0 else { return }
            names = []
            add(f.names)
            served = f.names.count
            ended = f.names.isEmpty
        case .more:
            guard f.offset == served else { return }
            add(f.names)
            served = f.offset + f.names.count
            ended = f.names.isEmpty
        case .shown, .failed:
            return
        }
        count = f.count
        matched = f.matched
        phase = .shown
        moreFailed = nil
    }

    /// A read that failed. A first page shows its words in place of the names; a next page keeps the names and
    /// shows the words under them. A failure of another query or of another page than the one being read is
    /// dropped.
    public mutating func failed(_ words: String, for query: String, offset: Int) {
        guard query == self.query else { return }
        switch phase {
        case .first:
            guard offset == 0 else { return }
            names = []
            matched = nil
            phase = .failed(words)
        case .more:
            guard offset == nextOffset else { return }
            moreFailed = words
            phase = .shown
        case .shown, .failed:
            return
        }
    }

    /// True when a next page may be asked for: nothing is being read, the last page did not fail, and more names
    /// match than are held, below the cap.
    public var canLoadMore: Bool {
        phase == .shown && moreFailed == nil && !ended && served < (matched ?? 0) && names.count < Self.cap
    }

    /// The offset of the next page.
    public var nextOffset: Int { served }

    /// True when the sheet holds as many names as it keeps and more match.
    public var atCap: Bool { names.count >= Self.cap && (matched ?? 0) > names.count }

    /// Starts reading a next page. False, and nothing changes, when one may not be asked for.
    public mutating func beginMore() -> Bool {
        guard canLoadMore else { return false }
        phase = .more
        return true
    }

    /// The "Show more" button after a failed page: a next page may be asked for again.
    public mutating func retryMore() {
        moreFailed = nil
    }

    private mutating func add(_ new: [String]) {
        var held = Set(names)
        for n in new where names.count < Self.cap && !held.contains(n) {
            names.append(n)
            held.insert(n)
        }
    }
}
