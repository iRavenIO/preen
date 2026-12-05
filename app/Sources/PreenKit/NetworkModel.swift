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
    public private(set) var geoData = false
    public private(set) var truncated = false
    /// The engine's quiet lines, in its order.
    public private(set) var notes: [String] = []
    /// True when the last refresh failed after a good list: the list stays, a quiet line says so.
    public private(set) var refreshFailed = false

    // MARK: The history (design section 12), only with `network-history`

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
        public var app: NetLiveApp
        public var rows: [NetRequest] = []
        /// Empty at the end.
        public var next = ""
        public var droppedBefore: Date?
        /// True once the first page came.
        public var loaded = false
        public var loading = false
        public var failed: String?
        /// True while more pages can come.
        public var more: Bool { loaded && !next.isEmpty && failed == nil }
    }

    /// The most rows the history asks for at a time.
    public static let historyPage = 200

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
    @ObservationIgnored private var mapAsked = false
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
        return NetworkText.recordingLine(live, helper: helper)
    }

    /// True when the map data is installed and the map is drawn.
    public var mapShown: Bool { map?.available == true }

    /// The one quiet line under the header: the notes that apply, joined. Nil when none applies.
    public var notesLine: String? {
        NetworkText.notesLine(mapShown: mapShown, geoData: geoData, notes: notes, truncated: truncated,
                              refreshFailed: refreshFailed)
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
        guard loop == nil else { return }
        if phase == .idle { phase = .loading }
        let ticker = self.ticker, interval = self.interval
        loop = Task { [weak self] in
            await self?.loadMap()
            while !Task.isCancelled {
                // The model is held only for one round, so a closed window lets it go.
                guard let self else { return }
                await self.refresh()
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

    /// Asks for the map, once. A failed ask is tried again on the next start.
    func loadMap() async {
        guard !mapAsked, !Task.isCancelled else { return }
        mapAsked = true
        do {
            let call = try await client.netMap()
            defer { if Task.isCancelled { Task { [client] in try? await client.cancel(call.id) } } }
            for try await ev in call.events {
                if case .netMap(let m) = ev { map = m }
            }
        } catch {}
        if map == nil { mapAsked = false }
        updatePoints()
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
        let answer = try? await client.netLive(after: places.after)
        if !liveTried { liveTried = true }
        guard let answer else { return }
        take(answer)
    }

    private func take(_ answer: NetLiveEvent) {
        live = answer
        places.take(answer, countries: map?.countries ?? [], now: now(), random: random)
        onLive?()
    }

    /// Called after each live answer was taken: the blocked-site notices look at the new cards.
    @ObservationIgnored public var onLive: (@MainActor () -> Void)?

    // MARK: The history sheet

    /// Opens the sheet of one app and asks for its first page.
    public func openHistory(_ app: NetLiveApp) async {
        sheet = HistorySheet(app: app)
        await loadHistoryPage()
    }

    /// Asks for the next page, when there is one: the sheet's last row appeared. After a failed page it asks
    /// nothing; only `retryMoreHistory` asks again.
    public func loadMoreHistory() async {
        guard let s = sheet, s.more, !s.loading else { return }
        await loadHistoryPage()
    }

    /// The "Show more" button after a failed next page: clears the failure and asks for that page again.
    public func retryMoreHistory() async {
        guard var s = sheet, s.failed != nil, s.loaded, !s.next.isEmpty, !s.loading else { return }
        s.failed = nil
        sheet = s
        await loadHistoryPage()
    }

    public func closeHistory() { sheet = nil }

    private func loadHistoryPage() async {
        guard var s = sheet, !s.loading else { return }
        let key = s.app.key, before = s.next
        s.loading = true
        sheet = s
        do {
            let page = try await client.netHistory(app: key, before: before, limit: Self.historyPage)
            guard var now = sheet, now.app.key == key else { return }
            now.rows += page.requests
            now.next = page.next
            if let d = page.droppedBefore { now.droppedBefore = d }
            now.loaded = true
            now.loading = false
            sheet = now
        } catch {
            guard var now = sheet, now.app.key == key else { return }
            now.loading = false
            now.loaded = true
            now.failed = FirewallModel.split(error).1
            sheet = now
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
        do {
            let answer = try await client.netHistoryClear()
            places.reset()
            sheet = nil
            take(answer)
        } catch {
            clearLine = FirewallModel.split(error).1
        }
    }

    // MARK: The Internet switch

    /// The firewall's rule that cuts the app with `bundleID` off: kind `app`, action `block`, that bundle id.
    public static func internetRule(bundleID: String, in state: FwState) -> FwRule? {
        state.rules.first { r in
            r.kind == "app" && r.action == "block" && (r.value == bundleID || r.app?.bundleID == bundleID)
        }
    }

    /// True when the switch can be shown: the app has a bundle id and the firewall's state is read.
    public static func internetShown(_ app: NetLiveApp, firewall: FirewallModel?) -> Bool {
        app.bundle != nil && firewall?.current != nil
    }

    /// The switch's state: on when no rule cuts the app off.
    public static func internetOn(_ app: NetLiveApp, firewall: FirewallModel) -> Bool {
        guard let b = app.bundle, let s = firewall.current else { return true }
        return internetRule(bundleID: b, in: s) == nil
    }

    /// The quiet line under the switch: the line of a change that did not work; else, when the switch is off, the
    /// rule's reason as the engine gives it, or "Cut off from the internet." for a rule that is carried out. Never
    /// that line for a rule that is not carried out.
    public func internetLine(_ app: NetLiveApp, firewall: FirewallModel) -> String? {
        if let l = internetLines[app.key] { return l }
        guard let b = app.bundle, let s = firewall.current, let rule = Self.internetRule(bundleID: b, in: s) else {
            return nil
        }
        let reason = DisplayText.safe(rule.reason ?? "").trimmingCharacters(in: .whitespaces)
        if !reason.isEmpty { return reason }
        return rule.enforced ? NetworkText.cutOff : nil
    }

    /// Turns an app's Internet switch. Off adds the rule "block, app, both ways"; on takes that rule away. Both go
    /// through the firewall's owner check. An outcome that is not `.done` leaves its line under the switch.
    @discardableResult
    public func setInternet(_ on: Bool, for app: NetLiveApp, firewall: FirewallModel) async -> FirewallModel.ChangeOutcome {
        guard let bundle = app.bundle, let state = firewall.current else { return .failed(NetworkText.noAnswer) }
        let existing = Self.internetRule(bundleID: bundle, in: state)
        let outcome: FirewallModel.ChangeOutcome
        if on {
            guard let rule = existing else { internetLines[app.key] = nil; return .done }
            outcome = await firewall.remove(id: rule.id)
        } else {
            if existing != nil { internetLines[app.key] = nil; return .done }
            outcome = await firewall.add(FwNewRule(action: "block", kind: "app", value: bundle, direction: "both",
                                                   app: FwApp(bundleID: bundle, name: app.name)))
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
