import Foundation
import Observation

/// The Network screen: which apps are connected, and to where. It only reads. While the screen is open it asks
/// the engine for the map once and for a list every two seconds; nothing is kept on disk.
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

    @ObservationIgnored private let client: any EngineService
    /// The window's settings: each list asks for host names as `showHostNames` says at that moment.
    public let preferences: Preferences
    @ObservationIgnored private let interval: Duration
    @ObservationIgnored private let now: @Sendable () -> Date
    @ObservationIgnored private let ticker: any MemoryTicker
    @ObservationIgnored private var loop: Task<Void, Never>?
    @ObservationIgnored private var inFlight = false
    @ObservationIgnored private var mapAsked = false
    @ObservationIgnored private var everShown = false
    /// For each country: when it was last in a list, and how many rows it had then.
    @ObservationIgnored private var seen: [String: (at: Date, count: Int)] = [:]

    public init(client: any EngineService, interval: Duration = .seconds(2),
                now: @escaping @Sendable () -> Date = { Date() }, ticker: any MemoryTicker = SystemTicker(),
                preferences: Preferences = Preferences()) {
        self.client = client; self.interval = interval; self.now = now; self.ticker = ticker
        self.preferences = preferences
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

    /// The screen appeared: ask for the map once, then for a list every `interval`.
    public func start() {
        guard loop == nil else { return }
        if phase == .idle { phase = .loading }
        let ticker = self.ticker, interval = self.interval
        loop = Task { [weak self] in
            await self?.loadMap()
            while !Task.isCancelled {
                // The model is held only for one round, so a closed window lets it go.
                guard let self else { return }
                await self.refresh()
                do { try await ticker.sleep(interval) } catch { return }
            }
        }
    }

    /// The screen is gone: no request after this.
    public func stop() {
        loop?.cancel()
        loop = nil
    }

    /// After a first failure: read again, and keep reading while the screen is open.
    public func retry() async {
        guard !inFlight else { return }
        phase = .loading
        if loop == nil { start() } else { await refresh() }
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
