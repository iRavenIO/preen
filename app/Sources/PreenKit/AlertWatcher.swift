import Foundation
import Observation

/// Where the alerts go: macOS notifications in the app, a recorder in a test.
/// A poster only shows words; nothing it posts removes, frees or quits anything.
public protocol AlertPoster: Sendable {
    /// True when the person allows Preen's notifications.
    func allowed() async -> Bool
    /// Asks the person once; true when they said yes.
    func ask() async -> Bool
    func post(_ alert: PostedAlert) async
}

/// Looks at the Mac every 30 seconds while an alert is on, runs the alert rules
/// on each reading, and posts what they say. Only Low disk and Memory pressure
/// are read here. The panel hands in its own readings with `feed`, so the
/// engine is not asked twice. A Protection scan hands in what it found with
/// `feedThreats`. Nothing here removes, frees or quits anything.
@MainActor
@Observable
public final class AlertWatcher {
    /// How often the watcher reads the Mac.
    public static let every: Duration = .seconds(30)
    /// The one key under which the state of the rules is kept.
    public static let stateKey = "alertState"

    /// The conditions that hold at the last reading, whether or not their alert is on.
    public private(set) var conditionsOn: Set<AlertKind> = []
    /// What the person answered about notifications. Nil until asked or read.
    public private(set) var notificationsAllowed: Bool?
    /// The person's switches and the disk threshold, saved on each change.
    public var settings: AlertSettings {
        didSet {
            guard settings != oldValue else { return }
            settings.save(to: store)
            settingsChanged()
        }
    }

    @ObservationIgnored private var state: AlertState
    @ObservationIgnored private let app: AppModel
    @ObservationIgnored private let client: any EngineService
    @ObservationIgnored private let poster: any AlertPoster
    @ObservationIgnored private let store: any PreferenceStore
    @ObservationIgnored private let ticker: any MemoryTicker
    @ObservationIgnored private let now: @Sendable () -> Date
    @ObservationIgnored private var loop: Task<Void, Never>?
    /// The keys of the harmful items the last Protection scan found. Nil until a scan told.
    @ObservationIgnored private var threatKeys: Set<String>?
    /// Which new cards of "Blocked" to announce.
    @ObservationIgnored private var blockNotices: FirewallBlockNotices

    /// The conditions a vitals reading speaks about.
    private static let vitalsKinds: Set<AlertKind> = [.lowDisk, .memoryPressure]

    public init(app: AppModel, client: any EngineService, poster: any AlertPoster, store: PreferenceStore,
                ticker: any MemoryTicker = SystemTicker(), now: @escaping @Sendable () -> Date = Date.init) {
        self.app = app; self.client = client; self.poster = poster; self.store = store
        self.ticker = ticker; self.now = now
        settings = AlertSettings.load(from: store)
        state = Self.loadState(from: store)
        blockNotices = FirewallBlockNotices(now: now)
    }

    // MARK: The loop

    /// True when a reading is worth asking for: an alert is on and the engine offers `vitals`.
    private var wantsReading: Bool {
        (settings.lowDisk || settings.memoryPressure) && app.hasVitals
    }

    /// Starts the one loop. A second call does nothing.
    public func start() {
        guard loop == nil else { return }
        loop = Task { [weak self] in
            while !Task.isCancelled {
                guard let self else { return }
                if self.wantsReading { await self.look() }
                if self.settings.siteBlocked { await self.lookBlocked() }
                do { try await self.ticker.sleep(Self.every) } catch { return }
            }
        }
    }

    public func stop() {
        loop?.cancel()
        loop = nil
    }

    /// Reads the newest requests when no screen reads them, so a blocked site is announced while the window is
    /// closed or shows another screen. The answer reaches `feedBlocked` the way a screen's answer does.
    public func lookBlocked() async {
        guard let network = app.network, network.history, let firewall = app.firewall else { return }
        if firewall.current == nil { await firewall.load() }
        if !network.isPolling { await network.refreshLive() }
    }

    /// One reading from the engine, without the Trash. An error changes nothing and posts nothing.
    public func look() async {
        do {
            let call = try await client.vitals(trash: false)
            for try await ev in call.events {
                if case .vitals(let v) = ev {
                    await feed(v)
                    return
                }
                if case .error = ev { return }
            }
        } catch {
            return
        }
    }

    /// Runs the rules on a reading someone else took, such as the panel's.
    public func feed(_ v: VitalsEvent) async {
        // The kept threat keys go along, so the threat condition holds across a reading. They are not new, so
        // they post nothing again.
        let input = AlertInput(now: now(), freeBytes: v.disk.map { UInt64(max(0, $0.free)) }, pressure: v.pressure,
                               threatKeys: threatKeys)
        await evaluate(input, keep: [])
    }

    /// Runs the rules on the harmful items a Protection scan found, or on none after a clean run. The disk and
    /// memory conditions stay as the last reading left them.
    public func feedThreats(_ keys: Set<String>) async {
        threatKeys = keys
        await evaluate(AlertInput(now: now(), threatKeys: keys), keep: conditionsOn.intersection(Self.vitalsKinds))
    }

    /// Evaluates one input: the state saved when it changed, the conditions set (with `keep` added, for the
    /// conditions the input did not speak about), the alerts posted.
    private func evaluate(_ input: AlertInput, keep: Set<AlertKind>) async {
        let before = state
        let outcome = state.evaluate(input, settings: settings)
        if state != before { saveState() }
        let on = outcome.conditionsOn.union(keep)
        if conditionsOn != on { conditionsOn = on }
        for alert in outcome.post { await poster.post(alert) }
    }

    // MARK: Blocked sites

    /// True while the Firewall screen is in front: no blocked-site notice then. The app sets it; without it, the
    /// window's chosen screen decides.
    @ObservationIgnored public var firewallInFront: (@MainActor () -> Bool)?

    /// Takes the cards of "Blocked" the window holds now and posts a notice for each new one the rules allow. The
    /// first time it only learns the cards there. Asks for permission the way the menu bar does, once, before the
    /// first notice, when Preen has not asked yet.
    public func feedBlocked() async {
        guard let network = app.network, let firewall = app.firewall else { return }
        let groups = firewall.blockedGroups(from: network)
        let notices = blockNotices.take(groups, state: firewall.current, enabled: settings.siteBlocked,
                                        firewallInFront: firewallInFront?() ?? app.firewallSelected)
        guard !notices.isEmpty else { return }
        if notificationsAllowed == nil { await askPermission() }
        for n in notices {
            await poster.post(PostedAlert(kind: .siteBlocked, title: n.title, body: n.body, target: .firewall,
                                          detail: n.groupID))
        }
    }

    // MARK: Permission

    /// Asks macOS for permission to post. Called once, when the menu bar item first shows.
    public func askPermission() async {
        notificationsAllowed = await poster.ask()
    }

    /// Reads the current answer again, for Settings.
    public func refreshPermission() async {
        notificationsAllowed = await poster.allowed()
    }

    // MARK: Settings and state

    /// With both alerts off the watcher reads nothing, so it cannot vouch for the disk or memory condition: the
    /// panel's next reading sets them again. The threat condition comes from the last scan and stays.
    private func settingsChanged() {
        if !settings.lowDisk && !settings.memoryPressure {
            let on = conditionsOn.subtracting(Self.vitalsKinds)
            if conditionsOn != on { conditionsOn = on }
        }
    }

    private static func loadState(from store: PreferenceStore) -> AlertState {
        guard let text = store.string(forKey: stateKey),
              let s = try? JSONDecoder().decode(AlertState.self, from: Data(text.utf8)) else { return AlertState() }
        return s
    }

    private func saveState() {
        let enc = JSONEncoder()
        enc.outputFormatting = [.sortedKeys]
        if let data = try? enc.encode(state), let text = String(data: data, encoding: .utf8) {
            store.set(text, forKey: Self.stateKey)
        }
    }
}
