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
/// engine is not asked twice. Nothing here removes, frees or quits anything.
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

    public init(app: AppModel, client: any EngineService, poster: any AlertPoster, store: PreferenceStore,
                ticker: any MemoryTicker = SystemTicker(), now: @escaping @Sendable () -> Date = Date.init) {
        self.app = app; self.client = client; self.poster = poster; self.store = store
        self.ticker = ticker; self.now = now
        settings = AlertSettings.load(from: store)
        state = Self.loadState(from: store)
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
                do { try await self.ticker.sleep(Self.every) } catch { return }
            }
        }
    }

    public func stop() {
        loop?.cancel()
        loop = nil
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
        let input = AlertInput(now: now(), freeBytes: v.disk.map { UInt64(max(0, $0.free)) }, pressure: v.pressure)
        let before = state
        let outcome = state.evaluate(input, settings: settings)
        if state != before { saveState() }
        if conditionsOn != outcome.conditionsOn { conditionsOn = outcome.conditionsOn }
        for alert in outcome.post { await poster.post(alert) }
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

    /// With both alerts off the watcher reads nothing, so it cannot vouch for a condition: the panel's
    /// next reading sets them again.
    private func settingsChanged() {
        if !settings.lowDisk && !settings.memoryPressure, !conditionsOn.isEmpty { conditionsOn = [] }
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
