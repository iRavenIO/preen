import Foundation
import Observation

/// The Firewall screen: the rules, the lists and the state the helper holds. Reading is not a scan and never
/// blocks the sidebar. Each change asks the owner check first, goes to the helper through the engine, and its
/// answer is the state shown. One change at a time.
@MainActor @Observable
public final class FirewallModel {
    public enum State: Equatable, Sendable {
        case loading
        case ready(FwState)
        case noHelper
        case failed(String)
    }

    /// What one change ended with.
    public enum ChangeOutcome: Equatable, Sendable {
        /// The helper took it; the reply is the state shown.
        case done
        /// Another change was still running: nothing was sent.
        case busy
        /// The owner check did not approve: nothing was sent. The words are the owner check's line.
        case notApproved(String)
        /// The engine or the helper refused the rule; the words say why.
        case badRequest(String)
        /// Any other failure, in words.
        case failed(String)
    }

    public private(set) var state: State = .loading
    /// True while one change runs: the controls are off.
    public private(set) var busy = false
    /// The last quiet line: a change that was not approved or did not work.
    public private(set) var line: String?
    /// The quiet line under the Lists section: what the last import or export did.
    public private(set) var listsLine: String?
    /// True when the engine lists `firewall-lists`: own lists, the category switches, export and the log.
    public let hasLists: Bool
    /// True when the engine lists `geo-places`: the Place search, rule switches, Geography and the red layer.
    public let hasPlaces: Bool
    /// The categories whose rows are open. Kept while the window lives; closed at first.
    public private(set) var openCategories: Set<String> = []
    /// The country outlines read so far, by code.
    public private(set) var shapes: [String: NetShape] = [:]

    @ObservationIgnored private let client: any EngineService
    @ObservationIgnored private let ownerCheck: any OwnerCheck
    @ObservationIgnored private var reading = false
    /// The codes whose outline was asked for once: a code the engine has no shape for is not asked again.
    @ObservationIgnored private var askedShapes: Set<String> = []
    /// The settings that keep the Ask choices (design 22).
    public let preferences: Preferences

    public init(client: any EngineService, ownerCheck: any OwnerCheck = LocalOwnerCheck(), lists: Bool = false,
                places: Bool = false, preferences: Preferences = Preferences()) {
        self.client = client; self.ownerCheck = ownerCheck; self.hasLists = lists; self.hasPlaces = places
        self.preferences = preferences
    }

    /// The places blocked now, for the red layer of both maps. Empty without `geo-places`.
    public var geoBlocked: [FwGeoBlocked] { hasPlaces ? current?.geoBlocked ?? [] : [] }

    /// Opens or closes one category's row.
    public func toggleOpen(_ category: String) {
        if openCategories.contains(category) { openCategories.remove(category) } else { openCategories.insert(category) }
    }

    /// True when the category's row is open.
    public func isOpen(_ category: String) -> Bool { openCategories.contains(category) }

    /// How many blocked requests the Firewall screen shows; the log has the rest.
    public static let recentCount = 10

    /// The ten newest blocked requests, newest first.
    public static func recentBlocked(_ requests: [NetRequest]) -> [NetRequest] {
        Array(requests.filter(\.blocked).sorted { $0.seq > $1.seq }.prefix(recentCount))
    }

    /// The cards of "Blocked" that are open. Kept while the window lives; closed at first.
    public private(set) var openBlocked: Set<String> = []

    /// Opens or closes one card of "Blocked" by its group's id.
    public func toggleBlocked(_ id: String) {
        if openBlocked.contains(id) { openBlocked.remove(id) } else { openBlocked.insert(id) }
    }

    /// Every group of the blocked requests the Network model holds, newest first, with the apps' icons.
    public func blockedGroups(from network: NetworkModel) -> [FwBlockedGroup] {
        FirewallBlockedGroups.groups(from: network.blocked, limit: nil) { network.appPath(key: $0) }
    }

    /// What blocked one group, in words, with the lists and rules of the state shown.
    public func blockerLine(_ g: FwBlockedGroup) -> String { FirewallBlockedGroups.blockerLine(group: g, state: current) }

    /// A new search for the Place field of the Add Rule sheet. `sleep` is the pause before a search is sent.
    public func makePlaceSearch(sleep: @escaping @Sendable (Duration) async throws -> Void = { try await Task.sleep(for: $0) })
        -> GeoSearchModel {
        GeoSearchModel(client: client, sleep: sleep)
    }

    /// Reads the outlines of `codes` the model has not asked for yet, once each. A failure leaves the codes asked:
    /// their countries are drawn by their points.
    public func shapes(for codes: [String]) async {
        guard hasPlaces else { return }
        var want: [String] = []
        for c in codes.map({ $0.uppercased() }) where !c.isEmpty && !askedShapes.contains(c) && !want.contains(c) {
            want.append(c)
        }
        guard !want.isEmpty else { return }
        askedShapes.formUnion(want)
        guard let page = try? await client.netShapes(codes: Array(want.prefix(300))) else { return }
        for s in page.shapes where !s.code.isEmpty { shapes[s.code] = s }
    }

    /// Asks for the outlines of the blocked countries of the state shown.
    private func askShapes() async {
        let codes = geoBlocked.filter { $0.kind != "city" }.map(\.code)
        if !codes.isEmpty { await shapes(for: codes) }
    }

    /// The state shown, when there is one.
    public var current: FwState? {
        if case .ready(let s) = state { return s }
        return nil
    }

    /// True when the firewall is on, as last read.
    public var isOn: Bool { current?.enabled ?? false }

    /// The screen appeared: read the state.
    public func screenAppeared() async { await load() }

    /// Reads the state. A first read that fails shows the failure; a later one keeps the state and says so.
    public func load() async {
        guard !reading else { return }
        reading = true
        defer { reading = false }
        if current == nil { state = .loading }
        do {
            take(try await client.firewallState())
            await askShapes()
        } catch {
            switch Self.split(error) {
            case (FirewallModel.noHelperCode, _):
                state = .noHelper
            case (_, let words):
                if current != nil { line = words } else { state = .failed(words) }
            }
        }
    }

    /// Turns the firewall on or off.
    @discardableResult
    public func setOn(_ on: Bool) async -> ChangeOutcome {
        await change(reason: on ? OwnerText.firewallOn : OwnerText.firewallOff) { c in try await c.firewallEnable(on) }
    }

    /// Adds one rule.
    @discardableResult
    public func add(_ rule: FwNewRule) async -> ChangeOutcome {
        await change(reason: OwnerText.firewallAdd) { c in try await c.firewallAdd(rule) }
    }

    /// The clock of "Allow…": the time the allow ends is computed from it when "Allow" is pressed.
    @ObservationIgnored public var now: @Sendable () -> Date = { Date() }

    /// The card whose "Allow…" sheet is open; nil when none is.
    public private(set) var allowing: FwBlockedGroup?

    /// Opens the "Allow…" sheet of one card. Nothing for a card that cannot be allowed.
    public func openAllow(_ group: FwBlockedGroup) {
        guard FirewallTimedAllow.canAllow(group) else { return }
        allowing = group
    }

    /// Opens the "Allow…" sheet of the card with this id, when the window still holds it (a click on a notification).
    /// A card that is gone opens nothing: the screen alone shows.
    @discardableResult
    public func openAllow(groupID: String, from network: NetworkModel) -> Bool {
        guard let g = blockedGroups(from: network).first(where: { $0.id == groupID }), FirewallTimedAllow.canAllow(g)
        else { return false }
        allowing = g
        return true
    }

    public func closeAllow() { allowing = nil }

    /// Allows one blocked card's destination for the stop's time (design 21). The owner check comes first, with its
    /// own reason; the rule's end is computed after it, when the rule is sent.
    @discardableResult
    public func allow(_ group: FwBlockedGroup, stop: Int) async -> ChangeOutcome {
        guard FirewallTimedAllow.newRule(for: group, now: now(), stop: stop) != nil else {
            return .failed(FirewallText.noAnswer)
        }
        let clock = now
        let out = await change(reason: OwnerText.firewallAllowFor) { c in
            // After the owner check: the time the check took is not taken from the allow.
            guard let rule = FirewallTimedAllow.newRule(for: group, now: clock(), stop: stop) else {
                throw CancellationError()
            }
            return try await c.firewallAdd(rule)
        }
        if out == .done, allowing?.id == group.id { allowing = nil }
        return out
    }

    /// Removes one rule by its id.
    @discardableResult
    public func remove(id: String) async -> ChangeOutcome {
        await change(reason: OwnerText.firewallRemove) { c in try await c.firewallRemove(id: id) }
    }

    /// Turns one rule on or off. Only with `geo-places`.
    @discardableResult
    public func setRule(id: String, on: Bool) async -> ChangeOutcome {
        guard hasPlaces else { return .failed(FirewallText.noAnswer) }
        return await change(reason: OwnerText.firewallRule) { c in try await c.firewallRuleSet(id: id, on: on) }
    }

    /// Turns one built-in list on or off.
    @discardableResult
    public func setList(_ list: String, on: Bool) async -> ChangeOutcome {
        await change(reason: OwnerText.firewallList) { c in try await c.firewallList(list, on: on) }
    }

    /// A new log with the lists of the state shown, first page not read yet.
    public func makeLog() -> FirewallLogModel { FirewallLogModel(client: client, lists: current?.lists ?? []) }

    /// A new log narrowed to one card's group, asking with the group's narrowest filter.
    public func makeLog(group: FwBlockedGroup) -> FirewallLogModel {
        FirewallLogModel(client: client, lists: current?.lists ?? [], group: group)
    }

    /// Turns every list of one category on or off.
    @discardableResult
    public func setCategory(_ category: String, on: Bool) async -> ChangeOutcome {
        guard hasLists else { return .failed(FirewallText.noAnswer) }
        return await change(reason: OwnerText.firewallCategory) { c in try await c.firewallCategory(category, on: on) }
    }

    /// Adds an own list from the file at `path`. Done says under the section how many names were kept.
    @discardableResult
    public func importList(path: String, name: String, action: String) async -> ChangeOutcome {
        guard hasLists else { return .failed(FirewallText.noAnswer) }
        let n = name.trimmingCharacters(in: .whitespaces)
        let out = await change(reason: OwnerText.firewallListAdd) { c in
            try await c.firewallListImport(path: path, name: n, action: action)
        }
        if out == .done, let s = current { listsLine = FirewallText.added(kept: s.kept ?? 0, skipped: s.skipped ?? 0) }
        return out
    }

    /// Removes one own list, after the window's confirmation.
    @discardableResult
    public func removeList(id: String) async -> ChangeOutcome {
        guard hasLists else { return .failed(FirewallText.noAnswer) }
        listsLine = nil
        return await change(reason: OwnerText.firewallListRemove) { c in try await c.firewallListRemove(id: id) }
    }

    /// Writes one list as a hosts file to `path`. It changes nothing on the Mac's protection, so it does not ask the
    /// owner check. Done says under the section how many names were saved; a failure says the engine's words there.
    @discardableResult
    public func exportList(id: String, path: String) async -> ChangeOutcome {
        guard hasLists else { return .failed(FirewallText.noAnswer) }
        guard !busy else { return .busy }
        busy = true
        defer { busy = false }
        do {
            let x = try await client.firewallListExport(id: id, path: path)
            listsLine = FirewallText.saved(x.count)
            return .done
        } catch {
            let (code, words) = Self.split(error)
            listsLine = words
            if code == Self.noHelperCode { state = .noHelper }
            return code == "bad-request" ? .badRequest(words) : .failed(words)
        }
    }

    // MARK: Ask and the names of a list (design 22)

    /// Words of a search that did not work, as the error of `searchList`.
    public struct Words: Error, Equatable, Sendable {
        public let text: String
        public init(_ text: String) { self.text = text }
    }

    /// The category of the person's own rules.
    static let ruleCategory = "custom"

    public func askOn(category: String) -> Bool {
        FirewallAsk.isOn(name: nil, blocker: nil, category: category, in: preferences.firewallAsk)
    }

    public func askOn(list: FwList) -> Bool {
        FirewallAsk.isOn(name: nil, blocker: FirewallAsk.listKey(list.id), category: list.category,
                         in: preferences.firewallAsk)
    }

    public func askOn(rule: FwRule) -> Bool {
        FirewallAsk.isOn(name: nil, blocker: FirewallAsk.ruleKey(rule.id), category: Self.ruleCategory,
                         in: preferences.firewallAsk)
    }

    public func askOn(name: String, list: FwList) -> Bool {
        FirewallAsk.isOn(name: name, blocker: FirewallAsk.listKey(list.id), category: list.category,
                         in: preferences.firewallAsk)
    }

    /// Writes one Ask key. A category also drops the list keys of its lists, so that it decides for them; the name
    /// keys are left alone. A list leaves the names alone. It allows nothing: only rules added after the owner check do.
    public func setAsk(_ key: String, on: Bool) {
        var s = preferences.firewallAsk
        s.ask[key] = on
        let catPrefix = FirewallAsk.categoryKey("")
        if key.hasPrefix(catPrefix) {
            let category = String(key.dropFirst(catPrefix.count))
            for l in current?.lists ?? [] where l.category == category { s.ask[FirewallAsk.listKey(l.id)] = nil }
        }
        preferences.firewallAsk = s
    }

    /// The lasting allow rules of one name: an allow of the kind domain for this name, on, with no end time, for
    /// every app.
    /// The names the person denied from the ask panel or turned Ask off for.
    public var deniedNames: [String] { FirewallAsk.deniedNames(in: preferences.firewallAsk) }

    /// Forgets the choice for one name, so that the list, the rule or the category decides again.
    public func askAgain(_ name: String) {
        var s = preferences.firewallAsk
        s.ask[FirewallAsk.nameKey(name)] = nil
        s.quiet[FirewallAsk.normalName(name)] = nil
        preferences.firewallAsk = s
    }

    private func allowRules(_ name: String) -> [FwRule] {
        let n = name.lowercased()
        return (current?.rules ?? []).filter {
            $0.action == "allow" && $0.kind == "domain" && $0.value.lowercased() == n && !$0.off && $0.until == 0
                && $0.app == nil
        }
    }

    /// False when a lasting allow rule lets this name through.
    public func nameBlocked(_ name: String) -> Bool { allowRules(name).isEmpty }

    /// Block off adds a lasting allow rule for the name, as "Add Rule…" does, with the owner check; Block on removes
    /// every such rule, after one owner check.
    @discardableResult
    public func setNameBlocked(_ name: String, on: Bool, in list: FwList) async -> ChangeOutcome {
        if on {
            let ids = allowRules(name).map(\.id)
            guard !ids.isEmpty else { return .done }
            return await change(reason: OwnerText.firewallRemove) { c in
                var last: FwState?
                for id in ids { last = try await c.firewallRemove(id: id) }
                guard let last else { throw CancellationError() }
                return last
            }
        }
        guard nameBlocked(name) else { return .done }
        let rule = FwNewRule(action: "allow", kind: "domain", value: name, direction: "out",
                             note: FirewallText.allowedFromList(FirewallLists.name(list)))
        return await add(rule)
    }

    /// The names of one list that hold `query`, from the match at `offset` on. It reads only, so it asks no owner
    /// check and does not hold the switches. A failure gives the engine's words.
    public func searchList(id: String, query: String, offset: Int = 0) async -> Result<FwListFound, Words> {
        guard hasLists else { return .failure(Words(FirewallText.noAnswer)) }
        do {
            return .success(try await client.firewallListSearch(id: id, query: query, offset: offset))
        } catch {
            return .failure(Words(Self.split(error).1))
        }
    }

    /// True when the firewall is on and Ask is on for at least one block list or block rule that is on.
    public var askActive: Bool {
        guard let s = current, s.enabled else { return false }
        // Ask turned on for one name alone asks too.
        if preferences.firewallAsk.ask.contains(where: { $0.key.hasPrefix("name:") && $0.value }) { return true }
        // A list or rule that allows blocks nothing, so it never asks.
        if s.lists.contains(where: { $0.on && $0.available && !$0.allows && askOn(list: $0) }) { return true }
        return s.rules.contains { !$0.off && $0.action != "allow" && askOn(rule: $0) }
    }

    static let noHelperCode = "fw-no-helper"

    private func change(reason: String, _ send: @Sendable (any EngineService) async throws -> FwState) async -> ChangeOutcome {
        let out = await changeOnce(reason: reason, send)
        if out == .done { await askShapes() }
        return out
    }

    private func changeOnce(reason: String, _ send: @Sendable (any EngineService) async throws -> FwState) async -> ChangeOutcome {
        guard !busy else { return .busy }
        busy = true
        defer { busy = false }
        let check = await ownerCheck.confirm(reason: reason)
        if let refused = check.line {
            line = refused
            return .notApproved(refused)
        }
        line = nil
        do {
            take(try await send(client))
            return .done
        } catch {
            let (code, words) = Self.split(error)
            switch code {
            case Self.noHelperCode:
                // The page says it in its own line, with the way to Settings.
                state = .noHelper
                return .failed(words)
            case "bad-request":
                line = words
                return .badRequest(words)
            default:
                line = words
                return .failed(words)
            }
        }
    }

    private func take(_ s: FwState) {
        state = .ready(s)
    }

    /// The engine's code and sentence of an error; for any other error, no code and the window's own words.
    static func split(_ error: Error) -> (String, String) {
        if case EngineError.engine(let code, let message) = error {
            let words = DisplayText.safe(message).trimmingCharacters(in: .whitespaces)
            return (code, words.isEmpty ? FirewallText.noAnswer : words)
        }
        return ("", FirewallText.noAnswer)
    }
}

/// The firewall's log: one filter, the rows read so far (newest first) and the cursor of the next page. Changing the
/// filter starts again from the first page; an answer for a filter that is no longer chosen is dropped.
@MainActor @Observable
public final class FirewallLogModel {
    public enum Phase: Equatable, Sendable {
        /// The first page of the filter is being read.
        case loading
        case ready
        /// The first page could not be read; the words say why.
        case failed(String)
    }

    /// The most requests one page asks for.
    public static let page = 100

    /// The `fw_log` filter: "", "rules", "cat:<category>" or "list:<id>".
    public private(set) var filter: String
    public private(set) var rows: [NetRequest] = []
    /// The cursor of the next page; empty at the end.
    public private(set) var next = ""
    public private(set) var phase: Phase = .loading
    /// True while a next page is being read.
    public private(set) var loadingMore = false
    /// A quiet line when a next page could not be read. A good page, a filter change and `showAll` clear it.
    public private(set) var line: String?
    /// True after a next page could not be read: only the "Show more" button asks again.
    public var moreFailed: Bool { line != nil }
    /// True after a read added no row while older pages remain: only the "Show more" button reads on.
    public private(set) var moreIdle = false
    /// The lists of the last state: they name the filters and what blocked each request.
    public let lists: [FwList]
    /// The card the log is narrowed to: only its rows are kept. Nil for the whole log.
    public private(set) var group: FwBlockedGroup?

    /// The most pages one click reads for a narrowed log while the pages give no row of its group.
    public static let pagesPerClick = 5

    @ObservationIgnored private let client: any EngineService
    /// Counts the filters chosen: an answer for an older one is dropped.
    @ObservationIgnored private var generation = 0

    public init(client: any EngineService, lists: [FwList], filter: String = "") {
        self.client = client; self.lists = lists; self.filter = filter
    }

    /// A log narrowed to one group: it asks with the group's narrowest filter.
    public init(client: any EngineService, lists: [FwList], group: FwBlockedGroup) {
        self.client = client; self.lists = lists; self.group = group; self.filter = group.logFilter
    }

    /// The rows of a page the log keeps: all of them, or only the group's.
    private func kept(_ requests: [NetRequest]) -> [NetRequest] {
        guard let group else { return requests }
        return requests.filter { FirewallBlockedGroups.matches($0, group: group) }
    }

    /// Goes back from one group to the whole log, from the first page.
    public func showAll() async {
        group = nil
        filter = ""
        await load()
    }

    /// The choices of the filter menu.
    public var filters: [FwLogFilter] { FirewallLists.logFilters(for: lists) }

    /// What blocked one row, with "by".
    public func blockedBy(_ r: NetRequest) -> String? { FirewallLists.blockedByText(r, lists: lists) }

    /// The sheet appeared: read the first page.
    public func sheetAppeared() async { await load() }

    /// Reads the first page of the filter.
    public func load() async {
        generation += 1
        let g = generation, f = filter
        phase = .loading
        rows = []; next = ""; line = nil; loadingMore = false; moreIdle = false
        do {
            guard let p = try await read(filter: f, from: "", generation: g) else { return }
            rows = p.rows; next = p.next; phase = .ready
            moreIdle = p.rows.isEmpty && !p.next.isEmpty
        } catch {
            guard g == generation else { return }
            phase = .failed(FirewallModel.split(error).1)
        }
    }

    /// Reads the next page and adds it at the end. Nothing when there is none or one is being read.
    public func loadMore() async {
        guard phase == .ready, !next.isEmpty, !loadingMore else { return }
        let g = generation, f = filter, cursor = next
        loadingMore = true
        do {
            guard let p = try await read(filter: f, from: cursor, generation: g) else { return }
            let seen = Set(rows.map(\.seq))
            let added = p.rows.filter { !seen.contains($0.seq) }
            rows += added
            next = p.next
            line = nil
            moreIdle = added.isEmpty && !p.next.isEmpty
        } catch {
            guard g == generation else { return }
            line = FirewallModel.split(error).1
        }
        loadingMore = false
    }

    /// Reads one page from `cursor` and keeps its rows. A narrowed log whose page gives no row of its group reads on
    /// while there is a next page, at most `pagesPerClick` pages in all. Nil when a newer filter was chosen meanwhile.
    private func read(filter f: String, from cursor: String, generation g: Int) async throws
        -> (rows: [NetRequest], next: String)? {
        var before = cursor
        var pages = 0
        while true {
            let p = try await client.firewallLog(filter: f, before: before, limit: Self.page)
            guard g == generation else { return nil }
            pages += 1
            let rows = kept(p.requests)
            if group == nil || !rows.isEmpty || p.next.isEmpty || pages >= Self.pagesPerClick {
                return (rows, p.next)
            }
            before = p.next
        }
    }

    /// Chooses another filter and reads its first page.
    public func setFilter(_ f: String) async {
        filter = f
        await load()
    }
}
