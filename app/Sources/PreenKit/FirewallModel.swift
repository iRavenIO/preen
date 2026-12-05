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

    @ObservationIgnored private let client: any EngineService
    @ObservationIgnored private let ownerCheck: any OwnerCheck
    @ObservationIgnored private var reading = false

    public init(client: any EngineService, ownerCheck: any OwnerCheck = LocalOwnerCheck(), lists: Bool = false) {
        self.client = client; self.ownerCheck = ownerCheck; self.hasLists = lists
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

    /// Removes one rule by its id.
    @discardableResult
    public func remove(id: String) async -> ChangeOutcome {
        await change(reason: OwnerText.firewallRemove) { c in try await c.firewallRemove(id: id) }
    }

    /// Turns one built-in list on or off.
    @discardableResult
    public func setList(_ list: String, on: Bool) async -> ChangeOutcome {
        await change(reason: OwnerText.firewallList) { c in try await c.firewallList(list, on: on) }
    }

    /// A new log with the lists of the state shown, first page not read yet.
    public func makeLog() -> FirewallLogModel { FirewallLogModel(client: client, lists: current?.lists ?? []) }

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

    static let noHelperCode = "fw-no-helper"

    private func change(reason: String, _ send: @Sendable (any EngineService) async throws -> FwState) async -> ChangeOutcome {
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
    /// A quiet line when a next page could not be read.
    public private(set) var line: String?
    /// The lists of the last state: they name the filters and what blocked each request.
    public let lists: [FwList]

    @ObservationIgnored private let client: any EngineService
    /// Counts the filters chosen: an answer for an older one is dropped.
    @ObservationIgnored private var generation = 0

    public init(client: any EngineService, lists: [FwList], filter: String = "") {
        self.client = client; self.lists = lists; self.filter = filter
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
        rows = []; next = ""; line = nil; loadingMore = false
        do {
            let p = try await client.firewallLog(filter: f, before: "", limit: Self.page)
            guard g == generation else { return }
            rows = p.requests; next = p.next; phase = .ready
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
            let p = try await client.firewallLog(filter: f, before: cursor, limit: Self.page)
            guard g == generation else { return }
            let seen = Set(rows.map(\.seq))
            rows += p.requests.filter { !seen.contains($0.seq) }
            next = p.next
            line = nil
        } catch {
            guard g == generation else { return }
            line = FirewallModel.split(error).1
        }
        loadingMore = false
    }

    /// Chooses another filter and reads its first page.
    public func setFilter(_ f: String) async {
        filter = f
        await load()
    }
}
