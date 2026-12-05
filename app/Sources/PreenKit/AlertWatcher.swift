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
    /// How often the watcher reads the blocked requests while Ask is on for something that is on (design 22).
    public static let everyWhileAsking: Duration = .seconds(3)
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
    /// Which new cards of "Blocked" get an ask panel.
    @ObservationIgnored private var askCards: FirewallAskCards

    /// The conditions a vitals reading speaks about.
    private static let vitalsKinds: Set<AlertKind> = [.lowDisk, .memoryPressure]

    public init(app: AppModel, client: any EngineService, poster: any AlertPoster, store: PreferenceStore,
                ticker: any MemoryTicker = SystemTicker(), now: @escaping @Sendable () -> Date = Date.init) {
        self.app = app; self.client = client; self.poster = poster; self.store = store
        self.ticker = ticker; self.now = now
        settings = AlertSettings.load(from: store)
        state = Self.loadState(from: store)
        blockNotices = FirewallBlockNotices(now: now)
        askCards = FirewallAskCards(now: now)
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
                // Ask does not wait for the Firewall screen: the watcher reads the firewall's state itself.
                if let fw = self.app.firewall, fw.current == nil { await fw.load() }
                let asking = self.app.firewall?.askActive == true
                if self.settings.siteBlocked || asking { await self.lookBlocked() }
                do { try await self.ticker.sleep(asking ? Self.everyWhileAsking : Self.every) } catch { return }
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

    /// Shows the ask panel with new cards. Set by the app; without it no card is taken and no panel is offered.
    @ObservationIgnored public var askPresenter: (@MainActor ([FwAskCard]) -> Void)?

    /// Takes the cards of "Blocked" the window holds now. First the ask cards, handed to the panel; then a notice for
    /// each other new card the rules allow. A card that got a panel gets no notice. The first time it only learns the
    /// cards there. Asks for permission the way the menu bar does, once, before the first notice, when Preen has not
    /// asked yet.
    public func feedBlocked() async {
        guard let network = app.network, let firewall = app.firewall else { return }
        let groups = firewall.blockedGroups(from: network)
        var asked: Set<String> = []
        if let present = askPresenter {
            let ask = FirewallAsk.pruned(app.preferences.firewallAsk, now: now())
            let cards = askCards.take(groups, state: firewall.current, settings: ask,
                                      firewallOn: firewall.current?.enabled == true)
            if !cards.isEmpty {
                asked = Set(cards.map(\.id))
                present(cards)
            }
        }
        let notices = blockNotices.take(groups, state: firewall.current, enabled: settings.siteBlocked,
                                        firewallInFront: firewallInFront?() ?? app.firewallSelected, skip: asked)
        guard !notices.isEmpty else { return }
        if notificationsAllowed == nil { await askPermission() }
        for n in notices {
            await poster.post(PostedAlert(kind: .siteBlocked, title: n.title, body: n.body, target: .firewall,
                                          detail: n.groupID))
        }
    }

    // MARK: The ask panel's answers

    /// "Deny": Ask goes off for the destination. It stays blocked and Preen does not ask about it again.
    public func askDenied(_ card: FwAskCard) {
        app.firewall?.setAsk(FirewallAsk.nameKey(card.group.destination), on: false)
    }

    /// The panel left with no answer: Preen does not ask about the destination for a day. It stays blocked.
    public func askLeft(_ card: FwAskCard) {
        let t = now()
        var s = FirewallAsk.pruned(app.preferences.firewallAsk, now: t)
        let name = FirewallAsk.normalName(card.group.destination)
        guard !name.isEmpty else { return }
        s.quiet[name] = t.timeIntervalSince1970 + FirewallAsk.quietFor
        app.preferences.firewallAsk = s
    }

    /// "Allow": the timed allow of the Firewall model, which asks the owner check first. Nothing else adds a rule.
    public func askAllow(_ card: FwAskCard, stop: Int) async -> FirewallModel.ChangeOutcome {
        guard let firewall = app.firewall else { return .failed(FirewallText.noAnswer) }
        return await firewall.allow(card.group, stop: stop)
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
