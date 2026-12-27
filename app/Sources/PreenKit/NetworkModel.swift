import Foundation
import Observation

/// The Network screen: which apps are connected, and to where. While the screen is open it asks the engine for the
/// map once and for a list every two seconds. With `network-history` it also asks `net_live` every two seconds:
/// the places of the map and one card per app. Clear History is the one change it asks for, after a confirmation.
@MainActor @Observable
public final class NetworkModel {
    public enum Phase: Equatable, Sendable { case idle, loading, shown, failed(String) }

    /// How long a country stays lit after its last connection went.
    public static let fadeSeconds: TimeInterval = 30

    public private(set) var phase: Phase = .idle
    /// Sorted by name, case-insensitive; rows in the engine's order.
    public private(set) var groups: [NetGroup] = []
    /// One per country with a remote row now or within the fade time, and that the map knows.
    public private(set) var points: [NetPoint] = []
    /// Asked once, kept.
    public private(set) var map: NetMapEvent?
    public private(set) var helper = false
    public private(set) var geoData = true
    public private(set) var truncated = false
    /// The engine's quiet lines, in its order.
    public private(set) var notes: [String] = []
    /// True when the last refresh failed after a good list: the list stays, a quiet line says so.
    public private(set) var refreshFailed = false

    // MARK: The history, only with `network-history`

    /// True when the engine offers `network-history`: the map shows places and the list shows one card per app.
    public let history: Bool
    /// The last `net_live` answer; nil before the first.
    public private(set) var live: NetLiveEvent?
    /// True once a `net_live` was asked and ended, with an answer or without one.
    public private(set) var liveTried = false
    /// The places and rings of the map, and the cursor of the next `net_live`.
    public private(set) var places = NetworkPlaces()
    /// The history sheet, while it is open.
    public private(set) var sheet: HistorySheet?
    /// True while the Clear History confirmation is shown.
    public private(set) var clearAsked = false
    /// True while the history is being cleared.
    public private(set) var clearing = false
    /// True while "Record network history" is being changed.
    public private(set) var recordBusy = false
    /// The quiet line after that change was not approved or did not work.
    public private(set) var recordLine: String?
    /// Asked before the setting is changed through the helper.
    @ObservationIgnored public var ownerCheck: any OwnerCheck = NoOwnerCheck()
    /// The quiet line after Clear History did not work.
    public private(set) var clearLine: String?
    /// Under an app's Internet switch: the line of a change that did not work, by app key.
    public private(set) var internetLines: [String: String] = [:]
    /// The keys of the app cards that are open.
    public private(set) var opened: Set<String> = []
    /// True when the list shows every app, not only those with an Internet switch. Kept while the window lives.
    public var showAll = false
    /// True once the Network screen asked for the Startup list, so it is read at most once from here.
    public internal(set) var startupAsked = false

    /// Opens a closed card, closes an open one.
    public func toggleOpen(_ key: String) {
        if opened.contains(key) { opened.subtract([key]) } else { opened.insert(key) }
    }

    /// The open history sheet of one app: its rows, newest first, and the cursor of the next page.
    public struct HistorySheet: Equatable, Sendable {
        /// Fresh for every sheet made, so an answer of an older read is never taken by a newer sheet.
        public var id = 0
        public var app: NetLiveApp
        public var rows: [NetRequest] = []
        /// Empty at the end.
        public var next = ""
        public var droppedBefore: Date?
        /// True once the first page came.
        public var loaded = false
        public var loading = false
        public var failed: String?
        /// True after several pages in a row came with no row but a cursor: only "Show More" reads on.
        public var stalled = false
        /// True while more pages can come.
        public var more: Bool { loaded && !next.isEmpty && failed == nil }
    }

    /// The most rows the history asks for at a time.
    public static let historyPage = 200
    /// The most pages read in a row for one press or one open, when each comes with no row but a cursor.
    public static let historyEmptyRun = 5
    /// The key of the one row the engine makes of the oldest apps. It has no history of its own.
    public static let otherKey = "other"

    @ObservationIgnored private let client: any EngineService
    /// The window's settings: each list asks for host names as `showHostNames` says at that moment.
    public let preferences: Preferences
    @ObservationIgnored private let interval: Duration
    @ObservationIgnored private let now: @Sendable () -> Date
    @ObservationIgnored private let ticker: any MemoryTicker
    @ObservationIgnored private var loop: Task<Void, Never>?
    /// The screens that hold the loop open: the Network screen and the Firewall screen share one.
    @ObservationIgnored private var holders: Set<String> = []
    @ObservationIgnored private var inFlight = false
    @ObservationIgnored private var sheetCounter = 0
    @ObservationIgnored private var mapInFlight = false
    /// Newer map or country data was installed: the map in hand is old.
    /// Counts the installs of map data that no read of the map has seen.
    @ObservationIgnored private var mapWanted = 0
    @ObservationIgnored private var mapRead = 0
    @ObservationIgnored private var mapAskedAt: Date?
    /// Counts the changes this window made, so that an older `net_live` answer is dropped.
    @ObservationIgnored private var liveChanges = 0
    /// What the live answer says of countries; the helper's table can differ from the engine's.
    private var liveGeoData: Bool?
    @ObservationIgnored private var everShown = false
    /// For each country: when it was last in a list, and how many rows it had then.
    @ObservationIgnored private var seen: [String: (at: Date, count: Int)] = [:]
    @ObservationIgnored private var liveInFlight = false
    @ObservationIgnored private let random: @Sendable () -> Double

    public init(client: any EngineService, interval: Duration = .seconds(2),
                now: @escaping @Sendable () -> Date = { Date() }, ticker: any MemoryTicker = SystemTicker(),
                preferences: Preferences = Preferences(), history: Bool = false,
                random: @escaping @Sendable () -> Double = { Double.random(in: 0..<1) }) {
        self.client = client; self.interval = interval; self.now = now; self.ticker = ticker
        self.preferences = preferences; self.history = history; self.random = random
    }

    /// The apps of the live answer, in the engine's order.
    public var apps: [NetLiveApp] { live?.apps ?? [] }

    /// The blocked requests of the live answer, newest first.
    public var blocked: [NetRequest] { live?.blocked ?? [] }

    /// The path of the app whose key is `key` in the live answer, for its icon; nil when it is not there.
    public func appPath(key: String?) -> String? {
        guard let key, !key.isEmpty else { return nil }
        return apps.first { $0.key == key }?.path
    }

    /// The keys of the apps in the engine's order: the list moves when it changes.
    public var order: [String] { apps.map(\.key) }

    /// The history header's quiet line; nil without the capability or before the first answer.
    public var recordingLine: String? {
        guard history, let live else { return nil }
        return NetworkText.recordingLine(live)
    }

    /// True when the list ends with what the helper would add: it records now, but only while Preen is open.
    public var helperWouldRecord: Bool {
        guard history, let live, !helper else { return false }
        return live.recording && live.record != "off" && live.record != "unknown"
    }

    /// True when the map data is installed and the map is drawn.
    public var mapShown: Bool { map?.available == true && countriesKnown }

    /// False only when the engine said so.
    public var countriesKnown: Bool { (history ? liveGeoData ?? geoData : geoData) && map?.geoData != false }

    /// The countries or the world map are not on this Mac: a line stands where the map would.
    public var mapLacksData: Bool { !countriesKnown || map?.available == false }

    /// The one quiet line under the header: the notes that apply, joined. Nil when none applies.
    public var notesLine: String? {
        NetworkText.notesLine(notes: notes, truncated: truncated, refreshFailed: refreshFailed)
    }

    /// True while the screen's loop runs.
    public var isRunning: Bool { loop != nil }

    /// The screen that holds the loop when none is named.
    public static let networkScreen = "network"
    /// The Firewall screen, which polls the same answers for its blocked requests.
    public static let firewallScreen = "firewall"

    /// The Network screen appeared: ask for the map once, then for a list every `interval`.
    public func start() { start(for: Self.networkScreen) }

    /// A screen appeared that shows these answers. The loop starts once, whichever screen comes first; a second
    /// screen only joins it, so there are never two loops.
    public func start(for screen: String) {
        holders.insert(screen)
        // A screen that needs the list joins a loop that has none yet: ask now, not at the next round.
        if loop != nil, screen != Self.firewallScreen, phase == .idle {
            phase = .loading
            Task { [weak self] in await self?.refresh() }
        }
        startLoop()
    }

    /// A screen is gone. The loop stops when no screen holds it any more, so a screen that goes after the next one
    /// appeared does not stop the next one's loop.
    public func stop(for screen: String) {
        holders.remove(screen)
        if holders.isEmpty { stopLoop() }
    }

    /// True while a screen holds the loop that reads the answers.
    public var isPolling: Bool { loop != nil }

    private func startLoop() {
        mapAskedAt = nil
        guard loop == nil else { return }
        // The Firewall screen asks for no list, so it leaves the list's state as it is.
        if phase == .idle, holders.contains(where: { $0 != Self.firewallScreen }) { phase = .loading }
        let ticker = self.ticker, interval = self.interval
        loop = Task { [weak self] in
            while !Task.isCancelled {
                // The model is held only for one round, so a closed window lets it go.
                guard let self else { return }
                await self.loadMap()
                // Only the Firewall screen holds the loop: it needs no list.
                if self.holders.contains(where: { $0 != Self.firewallScreen }) { await self.refresh() }
                if self.history { await self.refreshLive() }
                do { try await ticker.sleep(interval) } catch { return }
            }
        }
    }

    /// Every screen is gone: no request after this.
    public func stop() {
        holders = []
        stopLoop()
    }

    private func stopLoop() {
        loop?.cancel()
        loop = nil
    }

    /// After a first failure: read again, and keep reading while the screen is open.
    public func retry() async {
        guard !inFlight else { return }
        phase = .loading
        if loop == nil { holders.isEmpty ? start() : startLoop() } else { await refresh() }
    }

    /// Asks for the map until it has one with all its data, at most once a minute, and at once after newer data.
    func loadMap() async {
        guard !mapInFlight, !Task.isCancelled,
              mapRead < mapWanted || map == nil || map?.available == false || map?.geoData == false,
              mapAskedAt.map({ now().timeIntervalSince($0) >= 60 }) != false else { return }
        mapAskedAt = now()
        mapInFlight = true
        defer { mapInFlight = false }
        let wanted = mapWanted
        do {
            let call = try await client.netMap()
            defer { if Task.isCancelled { Task { [client] in try? await client.cancel(call.id) } } }
            for try await ev in call.events {
                if case .netMap(let m) = ev { map = m; mapRead = wanted }
            }
        } catch {}
        updatePoints()
    }

    /// A kind of data was installed. The map is read again when it shows that kind.
    public func dataInstalled(_ kind: String) async {
        guard ["geoip", "geomap"].contains(kind) else { return }
        mapWanted += 1
        // New data is read at once.
        mapAskedAt = nil
        await loadMap()
    }

    /// One list. Never a second request while one waits.
    public func refresh() async {
        guard !inFlight, !Task.isCancelled else { return }
        inFlight = true
        defer { inFlight = false }
        var answer: NetSnapshotEvent?
        do {
            let call = try await client.netSnapshot(names: preferences.showHostNames)
            defer { if Task.isCancelled { Task { [client] in try? await client.cancel(call.id) } } }
            for try await ev in call.events {
                if case .netSnapshot(let s) = ev { answer = s }
            }
        } catch {}
        if Task.isCancelled && answer == nil { return }
        if let s = answer { apply(s) } else { failed() }
    }

    private func apply(_ s: NetSnapshotEvent) {
        everShown = true
        refreshFailed = false
        phase = .shown
        helper = s.helper; geoData = s.geoData; truncated = s.truncated; notes = s.notes
        groups = Self.group(s.rows)
        let t = now()
        var counts: [String: Int] = [:]
        for r in s.rows where r.isRemote {
            guard let c = r.country, !c.isEmpty else { continue }
            counts[c, default: 0] += 1
        }
        for (code, n) in counts { seen[code] = (t, n) }
        updatePoints()
    }

    private func failed() {
        if everShown { refreshFailed = true } else { phase = .failed(NetworkText.failed) }
        updatePoints()
    }

    /// Works out the points for the time now: full while in the latest list, then a straight fall to 0.
    public func updatePoints() {
        let t = now()
        seen = seen.filter { t.timeIntervalSince($0.value.at) < Self.fadeSeconds }
        guard let map else { points = []; return }
        let known = Dictionary(map.countries.map { ($0.code, $0) }, uniquingKeysWith: { a, _ in a })
        points = seen.compactMap { code, v in
            guard let c = known[code] else { return nil }
            let strength = max(0, min(1, 1 - t.timeIntervalSince(v.at) / Self.fadeSeconds))
            return NetPoint(code: code, name: c.name, lon: c.lon, lat: c.lat, strength: strength, count: v.count)
        }
        .sorted { $0.code < $1.code }
    }

    // MARK: The live list and map

    /// One `net_live`, asking for the requests after the last `seq` taken. Never a second while one waits. A failed
    /// one keeps what is shown.
    public func refreshLive() async {
        guard history, !liveInFlight, !Task.isCancelled else { return }
        liveInFlight = true
        defer { liveInFlight = false }
        let asked = liveChanges
        let answer = try? await client.netLive(after: places.after)
        if !liveTried { liveTried = true }
        // An answer asked before the list was cleared or the switch turned is old.
        guard let answer, asked == liveChanges else { return }
        take(answer)
    }

    private func take(_ answer: NetLiveEvent) {
        live = answer
        liveGeoData = answer.geoData
        places.take(answer, countries: map?.countries ?? [], now: now(), random: random)
        onLive?()
    }

    /// Called after each live answer was taken: the blocked-site notices look at the new cards.
    @ObservationIgnored public var onLive: (@MainActor () -> Void)?

    // MARK: The history sheet

    /// Opens the sheet of one app and asks for its first page. The "other" row has no history: nothing opens.
    public func openHistory(_ app: NetLiveApp) async {
        guard app.key != Self.otherKey else { return }
        sheetCounter += 1
        sheet = HistorySheet(id: sheetCounter, app: app)
        await loadHistoryPage()
    }

    /// Asks for the next page, when there is one: the sheet's last row appeared. After a failed page it asks
    /// nothing; only `retryMoreHistory` asks again.
    public func loadMoreHistory() async {
        guard let s = sheet, s.more, !s.loading, !s.stalled else { return }
        await loadHistoryPage()
    }

    /// The "Show More" button after pages with no rows: reads on from the cursor.
    public func showMoreHistory() async {
        guard var s = sheet, s.stalled, s.more, !s.loading else { return }
        s.stalled = false
        sheet = s
        await loadHistoryPage()
    }

    /// The "Show More" button after a failed next page: the cursor may come from the other store, so the app's
    /// history starts again from the first page. The rows listed so far are dropped.
    public func retryMoreHistory() async {
        guard var s = sheet, s.failed != nil, s.loaded, !s.next.isEmpty, !s.loading else { return }
        s.failed = nil
        s.rows = []
        s.next = ""
        s.droppedBefore = nil
        s.loaded = false
        s.stalled = false
        sheet = s
        await loadHistoryPage()
    }

    public func closeHistory() { sheet = nil }

    /// Reads one page. A page with no row but a cursor is followed by the next one, at most `historyEmptyRun`
    /// pages in a row. An answer counts only while the sheet on screen is the one the read began with.
    private func loadHistoryPage() async {
        guard var s = sheet, !s.loading else { return }
        let id = s.id
        s.loading = true
        s.stalled = false
        sheet = s
        var empty = 0
        while true {
            guard let cur = sheet, cur.id == id else { return }
            do {
                let page = try await client.netHistory(app: cur.app.key, before: cur.next, limit: Self.historyPage)
                guard var now = sheet, now.id == id else { return }
                now.rows += page.requests
                now.next = page.next
                if let d = page.droppedBefore { now.droppedBefore = d }
                now.loaded = true
                if page.requests.isEmpty && !page.next.isEmpty {
                    empty += 1
                    if empty < Self.historyEmptyRun { sheet = now; continue }
                    now.stalled = true
                }
                now.loading = false
                sheet = now
                return
            } catch {
                guard var now = sheet, now.id == id else { return }
                now.loading = false
                now.loaded = true
                now.failed = FirewallModel.split(error, noAnswer: NetworkText.noAnswer).1
                sheet = now
                return
            }
        }
    }

    // MARK: Clear History

    /// Shows the confirmation. Nothing is sent.
    public func askClear() {
        guard history, !clearing else { return }
        clearLine = nil
        clearAsked = true
    }

    public func cancelClear() { clearAsked = false }

    /// The person said Clear: one `net_history_clear`, then its empty answer is what is shown.
    public func confirmClear() async {
        guard history, clearAsked, !clearing else { return }
        clearAsked = false
        clearing = true
        defer { clearing = false }
        if let refused = await ownerRefusal(OwnerText.clearHistory) {
            clearLine = refused
            return
        }
        do {
            let answer = try await client.netHistoryClear()
            liveChanges += 1
            places.reset()
            sheet = nil
            take(answer)
        } catch {
            clearLine = FirewallModel.split(error, noAnswer: NetworkText.noAnswer).1
        }
    }

    // MARK: Record network history

    /// The state of the setting as the last answer says it: "on", "off" or "unknown". Nil before an answer. An
    /// answer that does not say comes from a helper without the setting, which records.
    public var recordState: String? {
        guard history, let live else { return nil }
        if ["on", "off", "unknown"].contains(live.record) { return live.record }
        return live.recording ? "on" : "unknown"
    }

    /// Turns the setting. With the helper it holds for every account, so the person proves who they are first.
    public func setRecord(_ on: Bool) async {
        guard history, !recordBusy else { return }
        recordBusy = true
        defer { recordBusy = false }
        if let refused = await ownerRefusal(on ? OwnerText.recordOn : OwnerText.recordOff) {
            recordLine = refused
            return
        }
        recordLine = nil
        do {
            // Only the state is taken: the map takes its events from the next poll.
            live = try await client.netHistoryRecord(on)
            liveChanges += 1
        } catch {
            recordLine = FirewallModel.split(error, noAnswer: NetworkText.noAnswer).1
        }
    }

    /// Asks who the person is and gives the line of a refusal. No check only when it is known that no helper is
    /// there: without a good snapshot it is not known.
    private func ownerRefusal(_ reason: String) async -> String? {
        if everShown && !refreshFailed && !helper { return nil }
        return await ownerCheck.confirm(reason: reason).line
    }

    // MARK: The Internet switch

    /// The firewall's rules that block the app with `bundleID`: on, kind `app`, action `block`, that bundle id.
    public static func internetRules(bundleID: String, in state: FwState) -> [FwRule] {
        state.rules.filter { r in
            !r.off && r.kind == "app" && r.action == "block" && r.app?.bundleID == bundleID
        }
    }

    /// True when the switch can be shown: the app has a bundle id and the firewall's state is read.
    public static func internetShown(_ app: NetLiveApp, firewall: FirewallModel?) -> Bool {
        app.bundle != nil && firewall?.current != nil
    }

    /// The switch's state: on when no rule cuts the app off.
    public static func internetOn(_ app: NetLiveApp, firewall: FirewallModel) -> Bool {
        guard let b = app.bundle, let s = firewall.current else { return true }
        return internetRules(bundleID: b, in: s).isEmpty
    }

    /// The quiet line under the switch: the line of a change that did not work; else, when the switch is off, what
    /// is blocked. A rule that is not carried out never reads as if it blocked: then it is the engine's reason.
    public func internetLine(_ app: NetLiveApp, firewall: FirewallModel) -> String? {
        if let l = internetLines[app.key] { return l }
        guard let b = app.bundle, let s = firewall.current else { return nil }
        let rules = Self.internetRules(bundleID: b, in: s)
        guard let first = rules.first else { return nil }
        func reason(_ r: FwRule) -> String { DisplayText.safe(r.reason ?? "").trimmingCharacters(in: .whitespaces) }
        let ways = Set(rules.filter { $0.enforced && reason($0).isEmpty }.map(\.direction))
        if ways.contains("both") || ways.isSuperset(of: ["in", "out"]) { return NetworkText.cutOff }
        if ways.contains("out") { return NetworkText.blockedOut }
        if ways.contains("in") { return NetworkText.blockedIn }
        let why = reason(first)
        if !first.enforced && (why.isEmpty || FirewallText.isNeedsFilter(why)) { return FirewallText.needsFilter }
        return why.isEmpty ? NetworkText.cutOff : why
    }

    /// Turns an app's Internet switch. Off turns a turned-off rule "block, app, both ways" on again, or adds one;
    /// on takes away every rule that blocks the app. Both go through the firewall's owner check. An outcome that is
    /// not `.done` leaves its line under the switch.
    @discardableResult
    public func setInternet(_ on: Bool, for app: NetLiveApp, firewall: FirewallModel) async -> FirewallModel.ChangeOutcome {
        guard let bundle = app.bundle, let state = firewall.current else { return .failed(NetworkText.noAnswer) }
        let blocking = Self.internetRules(bundleID: bundle, in: state)
        let outcome: FirewallModel.ChangeOutcome
        if on {
            guard !blocking.isEmpty else { internetLines[app.key] = nil; return .done }
            outcome = await firewall.remove(ids: blocking.map(\.id))
        } else {
            if !blocking.isEmpty { internetLines[app.key] = nil; return .done }
            let resting = state.rules.first {
                $0.off && $0.kind == "app" && $0.action == "block" && $0.direction == "both" && $0.app?.bundleID == bundle
            }
            if let resting {
                outcome = await firewall.setRule(id: resting.id, on: true)
            } else {
                outcome = await firewall.add(.about(FwApp(bundleID: bundle, name: app.name), action: "block", direction: "both"))
            }
        }
        switch outcome {
        case .done: internetLines[app.key] = nil
        case .busy: break
        case .notApproved(let w), .badRequest(let w), .failed(let w): internetLines[app.key] = w
        }
        return outcome
    }

    /// The rows by app: the bundle id is the key, else the app's name. Sorted by name, case-insensitive.
    static func group(_ rows: [NetRow]) -> [NetGroup] {
        var order: [String] = []
        var byKey: [String: [NetRow]] = [:]
        for r in rows {
            let key = (r.bundleID?.isEmpty == false ? r.bundleID : nil) ?? r.app
            if byKey[key] == nil { order.append(key) }
            byKey[key, default: []].append(r)
        }
        return order.compactMap { key -> NetGroup? in
            guard let rs = byKey[key], let first = rs.first else { return nil }
            return NetGroup(key: key, name: first.app, bundleID: first.bundleID?.isEmpty == false ? first.bundleID : nil, rows: rs)
        }.sorted {
            let c = $0.name.localizedCaseInsensitiveCompare($1.name)
            return c == .orderedSame ? $0.key < $1.key : c == .orderedAscending
        }
    }
}
