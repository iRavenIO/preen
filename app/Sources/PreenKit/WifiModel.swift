import Foundation
import Observation

/// How long the engine keeps the ids of a list.
public let wifiListLife: TimeInterval = 15 * 60

/// The words of the "Wi-Fi networks" part of the Privacy page. The engine's own words are used
/// wherever it sends them.
public enum WifiText {
    public static let searchPrompt = "Search networks"
    public static func noMatch(_ query: String) -> String { "No network matches \u{201C}\(query)\u{201D}." }
    public static let title = "Wi-Fi networks"
    public static let intro = "The networks this Mac remembers. This is not part of Clean."
    public static let show = "Show Networks"
    public static let reading = "Reading the list..."
    public static let none = "This Mac remembers no network."
    public static let inUse = "This Mac is on this network."
    public static let limit = "At most \(WifiLimits.pick) networks can be forgotten at once."
    public static let tooOld = "This list is older than 15 minutes. List the networks again."
    public static let listAgain = "List Again"
    public static let tryAgain = "Try Again"
    public static let backToList = "Back to the List"
    public static let needsHelper = "Forgetting a network needs Preen's administrator helper. The list can be read without it."
    public static let noUndo = "This cannot be undone."
    public static let keychain = "The saved password in the keychain stays, and you need it to join again. A network may come back from iCloud or from a profile of an organization."
    public static let forgetting = "Forgetting..."
    public static let lost = "The answer was lost, so some networks may be forgotten. Look at the list again."
    public static let noLongerCurrent = "This list is no longer current. Nothing was forgotten. List the networks again."
    public static let notSent = "Preen could not send the request. Nothing was forgotten."
    public static let noHelper = "The helper is not available, so nothing was forgotten."
    public static let unreadable = "The Wi-Fi networks could not be read."
    public static let someUnknown = "Preen cannot say what happened to every network. Look at the list again."
    public static let quitAlert = "Preen stops after the network it is forgetting, then quits."
    public static let stop = "Stop"

    public static func count(_ n: Int) -> String { n == 1 ? "1 network" : "\(n) networks" }
    public static func forgetButton(_ n: Int) -> String { "Forget \(count(n))" }
    public static func confirmTitle(_ n: Int) -> String { "Forget \(count(n))?" }
    public static func summary(gone: Int, of total: Int) -> String {
        gone == 0 ? "No network was forgotten." : "Forgot \(gone) of \(count(total))."
    }

    /// The line of one result. Only `gone` says forgotten.
    public static func result(_ row: WifiForgetDone.Row) -> String {
        if row.state == .gone { return "Forgotten." }
        if !row.message.isEmpty { return row.message }
        return switch row.state {
        case .stillThere: "It is still there."
        case .notListed: "It was not in the list any more."
        case .inUse: "It was kept."
        default: "Look at the list again."
        }
    }

    /// The line under a row that cannot be picked, or under the network in use.
    public static func reason(_ n: WifiNetwork) -> String? {
        if n.current == .yes { return inUse }
        guard !n.selectable else { return nil }
        guard let first = n.reason.first else { return "Preen cannot forget this network." }
        let text = first.uppercased() + n.reason.dropFirst()
        return text.hasSuffix(".") ? text : text + "."
    }
}

/// The remembered Wi-Fi networks. The list is read only when the person asks for it. Forgetting asks who the
/// person is first. No name of a network is kept anywhere but in this object, which is never written down.
@MainActor @Observable
public final class WifiModel {
    public enum State: Equatable, Sendable {
        case notLoaded, loading, list, noWifi, confirm, forgetting
        case done([WifiForgetDone.Row])
        case failed(String)
    }

    public private(set) var state: State = .notLoaded
    public private(set) var networks: [WifiNetwork] = []
    /// The engine's note above the rows.
    public private(set) var note = ""
    public private(set) var picked: Set<String> = []
    public private(set) var stale = false
    /// A quiet line about the last try that changed nothing.
    public private(set) var line: String?
    /// True while the system asks who the person is.
    public private(set) var asking = false
    /// True once the person asked the running removal to stop.
    public private(set) var stopping = false
    /// True once the confirmation has been on screen long enough to be read.
    public private(set) var armed = false
    public var helperReady = false

    @ObservationIgnored public var helperModel: @MainActor () -> HelperModel? = { nil }
    @ObservationIgnored private let client: any EngineService
    @ObservationIgnored private let ownerCheck: any OwnerCheck
    @ObservationIgnored private let now: @Sendable () -> Date
    @ObservationIgnored private var listedAt = Date.distantPast
    /// The id of the request that waits for its answer: what a cancel names.
    @ObservationIgnored private var forgetID: String?
    @ObservationIgnored private var confirmedAt = Date.distantPast
    /// Grows with each new read or withdrawn question: an answer of an older one is dropped.
    @ObservationIgnored private var generation = 0
    /// The list read after a forget, shown when the person leaves the result.
    @ObservationIgnored private var fresh: (list: WifiList, at: Date)?

    public init(client: any EngineService, ownerCheck: any OwnerCheck = NoOwnerCheck(),
                now: @escaping @Sendable () -> Date = { Date() }) {
        self.client = client; self.ownerCheck = ownerCheck; self.now = now
    }

    public var isForgetting: Bool { state == .forgetting }
    public var isBusy: Bool { state == .forgetting || asking }
    /// The picked networks in the order of the list.
    public var pickedNetworks: [WifiNetwork] { networks.filter { picked.contains($0.id) } }
    public var unknownInUse: Bool { networks.contains { $0.current == .unknown } }
    public var canForget: Bool { state == .list && helperReady && !stale && !picked.isEmpty }
    /// Seconds until the list is too old.
    public var secondsLeft: TimeInterval { max(0, wifiListLife - now().timeIntervalSince(listedAt)) }

    // MARK: Reading

    public func load() async {
        guard state != .loading, !isBusy else { return }
        generation += 1
        let g = generation
        state = .loading
        picked = []; networks = []; note = ""; line = nil; stale = false; fresh = nil
        let at = now()
        do {
            let list = try await read()
            guard g == generation else { return }
            apply(list, at: at)
        } catch {
            guard g == generation else { return }
            state = .failed(Self.words(error) ?? WifiText.unreadable)
        }
    }

    private struct NoAnswer: Error {}

    private func read() async throws -> WifiList {
        let call = try await client.wifiList()
        for try await event in call.events {
            switch event {
            case .wifiList(let l): return l
            case .error(let e): throw EngineError.engine(code: e.code, message: e.message)
            default: break
            }
        }
        throw NoAnswer()
    }

    private static func words(_ error: Error) -> String? {
        guard case .engine(_, let message)? = error as? EngineError, !message.isEmpty else { return nil }
        return DisplayText.safe(message)
    }

    private func apply(_ list: WifiList, at: Date) {
        listedAt = at
        note = list.note
        networks = list.networks
        picked = []
        stale = false
        state = list.device.isEmpty && list.networks.isEmpty ? .noWifi : .list
    }

    /// Drops the picks of a list that is too old for the engine.
    public func refreshAge() {
        guard state == .list || state == .confirm, !stale, secondsLeft <= 0 else { return }
        picked = []
        stale = true
        state = .list
    }

    // MARK: Picking

    public func toggle(_ id: String) {
        refreshAge()
        guard state == .list, !stale, !asking, let n = networks.first(where: { $0.id == id }), n.selectable else { return }
        line = nil
        if picked.remove(id) == nil, picked.count < WifiLimits.pick { picked.insert(id) }
    }

    // MARK: The question

    public func ask() {
        refreshAge()
        guard canForget else { return }
        line = nil
        armed = false
        confirmedAt = now()
        state = .confirm
    }

    public func refreshArming() {
        if state == .confirm, now().timeIntervalSince(confirmedAt) >= ModuleModel.armAfter { armed = true }
    }

    public func back() {
        guard state == .confirm, !asking else { return }
        state = .list
    }

    /// Takes the question back, also while the proof is open: nothing is sent after this.
    public func withdraw() {
        guard state == .confirm else { return }
        generation += 1
        asking = false
        state = .list
    }

    // MARK: Forgetting

    /// The button of the confirmation: the proof of the person first, then the request, once.
    public func forget() async {
        refreshArming()
        refreshAge()
        guard state == .confirm, !asking, armed else { return }
        let g = generation
        asking = true
        let check = await ownerCheck.confirm(reason: OwnerText.forgetNetworks(picked.count))
        guard g == generation else { return }
        asking = false
        if let refused = check.line {
            state = .list
            line = refused
            return
        }
        // The proof can take long: the list and the helper are asked again.
        refreshAge()
        guard state == .confirm else { return }
        guard helperReady else { state = .list; line = WifiText.noHelper; return }
        let ids = pickedNetworks.map(\.id)
        stopping = false
        state = .forgetting
        await send(ids)
    }

    /// The Stop button, and "Stop and Quit": the network being forgotten is finished and no further one starts.
    /// The answer still comes.
    public func cancel() async {
        guard isForgetting, !stopping else { return }
        stopping = true
        // Without an id the request is on its way out: it is cancelled as soon as it is.
        if let id = forgetID { try? await client.cancel(id) }
    }

    private func send(_ ids: [String]) async {
        let call: EngineCall
        do { call = try await client.wifiForget(ids: ids) } catch {
            fail(WifiText.notSent)
            return
        }
        forgetID = call.id
        defer { forgetID = nil }
        if stopping { try? await client.cancel(call.id) }
        do {
            for try await event in call.events {
                switch event {
                case .wifiForgetDone(let done): forgetID = nil; await finish(done, ids: ids); return
                case .error(let e): throw EngineError.engine(code: e.code, message: e.message)
                default: break
                }
            }
            fail(WifiText.lost)
        } catch {
            guard case .engine(let code, _)? = error as? EngineError else { fail(WifiText.lost); return }
            switch code {
            // Refused before the list was used up: the picks stay.
            case "no-helper": state = .list; line = WifiText.noHelper
            // The helper ran nothing and the list is still good.
            case "busy", "wifi-refused": state = .list; line = Self.words(error) ?? WifiText.notSent
            case "unknown-network": fail(WifiText.noLongerCurrent)
            default: fail(Self.words(error) ?? WifiText.lost)
            }
        }
    }

    private func fail(_ words: String) {
        picked = []; networks = []
        state = .failed(words)
    }

    /// One row for each network that was asked for, in that order. One the answer leaves out counts as unknown.
    private func finish(_ done: WifiForgetDone, ids: [String]) async {
        let rows: [WifiForgetDone.Row] = ids.compactMap { id in
            guard let n = networks.first(where: { $0.id == id }) else { return nil }
            var row = done.results.first { $0.id == id }
                ?? WifiForgetDone.Row(id: id, name: n.name, state: .unknown, message: "")
            row.name = n.name
            return row
        }
        picked = []; networks = []
        state = .done(rows)
        generation += 1
        let g = generation
        let at = now()
        guard let list = try? await read(), g == generation, case .done = state else { return }
        fresh = (list, at)
    }

    /// Leaves the result for the list, which is read now when it did not come.
    public func closeReport() async {
        guard case .done = state else { return }
        if let f = fresh {
            generation += 1
            fresh = nil
            apply(f.list, at: f.at)
            refreshAge()
        } else {
            await load()
        }
    }
}
