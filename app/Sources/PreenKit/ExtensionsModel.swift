import Foundation
import Observation

/// The words of the Extensions page. The engine's note is the one text of the engine shown here.
public enum ExtensionsText {
    public static let title = "Extensions"
    public static let lead = "Add-ons to your Mac, your apps and your browsers. Nothing is selected for you."
    public static let search = "Search by name or developer"

    public static let plugIns = "Plug-ins"
    public static let noPlugIns = "No plug-ins were found in your Library or for all accounts."
    public static let looking = "Looking for plug-ins..."
    public static let notScanned = "The plug-ins have not been looked for yet."
    public static let needsHelper = "Plug-ins for all accounts are moved by Preen's administrator helper."
    public static let helperReadyNow = "The administrator helper is ready. Scan again to choose these."
    public static func needsHelperRow(ready: Bool) -> String {
        ready ? "Scan again to choose this plug-in." : "An administrator must remove this plug-in. Switch on Preen's helper, then scan again."
    }
    public static let yourLibrary = "Your Library"
    public static let allAccounts = "All accounts"
    public static let remove = "Remove"
    public static let nextStep = "The next step shows what goes to the Trash."
    public static let nothingSelected = "Nothing selected"

    public static let apps = "Extensions of apps"
    public static let appsIntro = "Part of an app, and removed with it. Turning one off here is the same as in System Settings."
    public static let noApps = "No extensions of apps were found."
    public static let noApp = "Not part of an app"
    public static let notKnown = "Not known"
    public static let notSet = "Not set. macOS decides."
    public static let turnOn = "Turn On"
    public static let turnOff = "Turn Off"
    public static let checkAgain = "Check Again"
    public static let showApp = "Show App"

    public static let browsers = "Extensions of browsers"
    public static let browsersIntro = "Listed only. Each browser removes its own."
    public static let noBrowsers = "No extensions of browsers were found."
    public static let openMalware = "Open Malware"

    public static let reading = "Reading..."
    public static let noMatch = "Nothing matches the search."
    public static let changing = "Changing..."
    public static let unreadable = "The extensions could not be read."
    public static let plugInsNeedAccess = "Preen cannot read some plug-in folders without Full Disk Access."
    public static let listAgain = "List Again"
    public static let notSent = "Preen could not send the request. Nothing was changed."
    public static let busy = "Preen is still changing another extension. Try again in a moment."
    public static let failed = "Preen could not change this extension."
    public static let notCurrent = "This list is no longer current. Nothing was changed."
    public static let lost = "Preen does not know whether the change was made."
    public static let notMade = "macOS did not make the change."
    public static let quitAlert = "Preen waits for the change to finish, then quits."

    public static func kind(_ row: ExtensionRow) -> String {
        switch row.kind {
        case "quick-look": "Quick Look"
        case "finder": "Finder"
        case "share": "Share menu"
        default: "Extension"
        }
    }

    public static func state(_ state: ExtensionState) -> String {
        switch state {
        case .on: "On"
        case .off: "Off"
        case .notSet: notSet
        case .unknown: notKnown
        }
    }

    /// The developer's name without the team id in front of it.
    public static func developer(_ text: String) -> String {
        text.replacing(#/^[A-Z0-9]{10}: /#, with: "")
    }

    public static func flag(_ flag: String) -> String? {
        switch flag {
        case "": nil
        case "malware": "Flagged as malware"
        case "adware": "Flagged as adware"
        case "pup": "Flagged as potentially unwanted"
        default: "Flagged"
        }
    }

    /// Where the person removes an extension of this browser.
    public static func howToRemove(_ browser: String) -> String {
        switch browser {
        case "Chrome": "Remove it in Chrome: Window, Extensions."
        case "Brave": "Remove it in Brave: open brave://extensions."
        case "Edge": "Remove it in Edge: open edge://extensions."
        case "Firefox": "Remove it in Firefox: Tools, Add-ons and Themes."
        case "Safari": "Turn it off in Safari: Safari, Settings, Extensions. It leaves with its app."
        default: "Remove it in the browser's own list of extensions."
        }
    }

    /// The app of a browser. The path is from this table only, never from a list.
    public static func appPath(_ browser: String) -> String? {
        switch browser {
        case "Chrome": "/Applications/Google Chrome.app"
        case "Brave": "/Applications/Brave Browser.app"
        case "Edge": "/Applications/Microsoft Edge.app"
        case "Firefox": "/Applications/Firefox.app"
        case "Arc": "/Applications/Arc.app"
        case "Safari": "/Applications/Safari.app"
        default: nil
        }
    }

    public static func notShown(_ n: Int) -> String {
        "\(n == 1 ? "1 extension" : "\(n) extensions") could not be shown."
    }

    public static func showBrowser(_ browser: String) -> String { "Show \(browser) in Finder" }

    public static func appName(_ path: String) -> String {
        guard !path.isEmpty else { return noApp }
        let last = (path as NSString).lastPathComponent
        return DisplayText.safe(last.hasSuffix(".app") ? String(last.dropLast(4)) : last)
    }

    // The words of a plug-in.

    public static func plugInKind(_ kind: String) -> String {
        switch kind {
        case "spotlight-importer": "Spotlight importer"
        case "preference-pane": "Preference pane"
        case "quick-look": "Quick Look plug-in"
        case "internet-plug-in": "Internet plug-in"
        case "audio-component": "Audio Unit"
        case "vst": "VST plug-in"
        case "vst3": "VST3 plug-in"
        case "audio-driver": "Audio driver"
        default: "Plug-in"
        }
    }

    public static func plugInName(_ item: ItemBody) -> String {
        DisplayText.safe(item.label.isEmpty ? (item.path as NSString).lastPathComponent : item.label)
    }

    public static func place(_ item: ItemBody) -> String {
        item.path.hasPrefix("/Library/") ? allAccounts : yourLibrary
    }

    public static func selected(_ count: Int, _ size: String) -> String {
        count == 0 ? nothingSelected : "\(count == 1 ? "1 plug-in" : "\(count) plug-ins") selected, \(size)"
    }
}

/// One app and its extensions, or one profile of a browser and its extensions.
public struct ExtensionGroup: Equatable, Sendable, Identifiable {
    public var id: String
    public var title: String
    /// The app's path for a group of an app; the browser's name for a group of a browser.
    public var key: String
    public var rows: [ExtensionRow]
}

/// The extensions of apps and browsers. Reading only reads. The one change is on or off for one row of the newest
/// list, one at a time, and the switch shows what the engine read afterwards, never what was clicked.
@MainActor @Observable
public final class ExtensionsModel {
    public private(set) var rows: [ExtensionRow] = []
    /// The engine's note about what could not be read.
    public private(set) var note = ""
    /// How many rows of the list could not be read.
    public private(set) var dropped = 0
    public private(set) var reading = false
    public private(set) var loaded = false
    /// Why there is no list, in plain words.
    public private(set) var problem: String?
    /// The row whose switch is being changed. While set, every switch waits.
    public private(set) var changing: String?
    /// A quiet line under a row about the last try.
    public private(set) var lines: [String: String] = [:]
    /// Why the helper is gone, after which nothing is sent until it is restarted.
    public private(set) var engineGone: String?

    @ObservationIgnored public var onRestart: (@MainActor () async -> Void)?
    @ObservationIgnored private let client: any EngineService
    /// Both longer than the engine's own limits: ten seconds for each of its six lists, and ten for a change and for
    /// reading it again.
    @ObservationIgnored private let listLimit: Duration
    @ObservationIgnored private let setLimit: Duration
    /// Grows with each new read: an answer of an older one is dropped.
    @ObservationIgnored private var generation = 0
    @ObservationIgnored private var listID: String?
    /// Set when a quit was accepted: no change starts after it.
    @ObservationIgnored private var closed = false

    public init(client: any EngineService, listLimit: Duration = .seconds(120), setLimit: Duration = .seconds(60)) {
        self.client = client; self.listLimit = listLimit; self.setLimit = setLimit
    }

    public var isChanging: Bool { changing != nil }
    public var canRestart: Bool { onRestart != nil }
    public func restart() async { await onRestart?() }

    public func canToggle(_ row: ExtensionRow) -> Bool {
        row.canSwitch && row.state != .unknown && changing == nil && !reading && !closed && engineGone == nil
    }

    // MARK: Grouping and search

    private static func matches(_ row: ExtensionRow, _ query: String, _ extra: String) -> Bool {
        query.isEmpty || [row.name, row.developer, row.browser, row.profile, extra].contains { $0.localizedCaseInsensitiveContains(query) }
    }

    public func appGroups(query: String = "") -> [ExtensionGroup] {
        var at: [String: Int] = [:]
        var out: [ExtensionGroup] = []
        for r in rows where !r.isBrowser {
            let name = ExtensionsText.appName(r.app)
            guard Self.matches(r, query, name) else { continue }
            if let i = at[r.app] { out[i].rows.append(r); continue }
            at[r.app] = out.count
            out.append(ExtensionGroup(id: "app:" + r.app, title: name, key: r.app, rows: [r]))
        }
        return out.sorted { $0.title.localizedCaseInsensitiveCompare($1.title) == .orderedAscending }
    }

    public func browserGroups(query: String = "") -> [ExtensionGroup] {
        var at: [String: Int] = [:]
        var out: [ExtensionGroup] = []
        for r in rows where r.isBrowser {
            guard Self.matches(r, query, r.app.isEmpty ? "" : ExtensionsText.appName(r.app)) else { continue }
            let id = "browser:\(r.browser)\u{0}\(r.profile)"
            if let i = at[id] { out[i].rows.append(r); continue }
            at[id] = out.count
            let browser = r.browser.isEmpty ? "Browser" : r.browser
            out.append(ExtensionGroup(id: id, title: r.profile.isEmpty ? browser : "\(browser), \(r.profile)",
                                      key: r.browser, rows: [r]))
        }
        return out
    }

    // MARK: Reading

    private struct NoAnswer: Error {}
    private struct TooLate: Error {}

    /// Waits for the answer of `call` at most `limit`. A call that takes longer is cancelled.
    private func answer<T: Sendable>(_ call: EngineCall, within limit: Duration,
                                     _ pick: @escaping @Sendable (EngineEvent) -> T?) async throws -> T {
        do {
            return try await withThrowingTaskGroup(of: T.self) { group in
                group.addTask {
                    for try await event in call.events {
                        if case .error(let e) = event { throw EngineError.engine(code: e.code, message: e.message) }
                        if let found = pick(event) { return found }
                    }
                    try Task.checkCancellation()
                    throw NoAnswer()
                }
                group.addTask {
                    try await Task.sleep(for: limit)
                    throw TooLate()
                }
                defer { group.cancelAll() }
                return try await group.next()!
            }
        } catch is TooLate {
            try? await client.cancel(call.id)
            throw TooLate()
        }
    }

    /// Reads the list. A newer read replaces one that still runs.
    public func readList() async {
        guard engineGone == nil, !closed else { return }
        generation += 1
        let g = generation
        if let id = listID { listID = nil; try? await client.cancel(id) }
        reading = true
        do {
            let call = try await client.extensionsList()
            guard g == generation else { try? await client.cancel(call.id); return }
            listID = call.id
            let list: ExtensionList = try await answer(call, within: listLimit) {
                if case .extensionsList(let l) = $0 { l } else { nil }
            }
            guard g == generation else { return }
            rows = list.extensions
            note = list.note
            dropped = list.dropped
            problem = nil
            loaded = true
        } catch {
            guard g == generation else { return }
            rows = []; note = ""; dropped = 0; loaded = false
            problem = ExtensionsText.unreadable
        }
        lines = [:]
        listID = nil
        reading = false
    }

    /// Stops a read. A change that has started is left to end.
    public func cancel() async {
        if let id = listID { try? await client.cancel(id) }
    }

    /// No change starts after a quit was accepted.
    public func close() { closed = true }

    public func engineDidExit() {
        engineGone = EngineText.stopped
        // Nobody will say what became of a change that was running.
        if let id = changing, let i = rows.firstIndex(where: { $0.id == id }) {
            rows[i].state = .unknown
            lines[id] = ExtensionsText.lost
        }
        generation += 1
        listID = nil
        reading = false
    }

    // MARK: Changing

    /// The switch of one row. No question and no proof: it can be undone.
    public func set(_ id: String, on: Bool) async {
        guard let row = rows.first(where: { $0.id == id }), canToggle(row) else { return }
        changing = id
        defer { changing = nil }
        lines[id] = nil
        let g = generation
        let call: EngineCall
        do { call = try await client.extensionSet(item: id, on: on) } catch {
            if g == generation { lines[id] = ExtensionsText.notSent }
            return
        }
        do {
            let done: ExtensionSetDone = try await answer(call, within: setLimit) {
                if case .extensionSetDone(let d) = $0, d.item == id { d } else { nil }
            }
            // The list was read again meanwhile: the answer is about the old one. Read once more for the truth.
            guard g == generation else { await readList(); return }
            guard let i = rows.firstIndex(where: { $0.id == id }) else { return }
            rows[i].state = done.state
            if done.state != .unknown, done.state != (on ? .on : .off) { lines[id] = ExtensionsText.notMade }
        } catch {
            // The list read while the change ran may be older than the change.
            guard g == generation else { await readList(); return }
            switch error {
            case EngineError.engine(let code, _) where code == "busy": lines[id] = ExtensionsText.busy
            case EngineError.engine(let code, _) where code == "extensions-failed" || code == "bad-request" || code == "cancelled":
                lines[id] = ExtensionsText.failed
            case EngineError.engine(let code, _) where code == "unknown-extension":
                await readList()
                lines[id] = nil
                problem = ExtensionsText.notCurrent
            default:
                // No answer: the state is not known until it is read again.
                if let i = rows.firstIndex(where: { $0.id == id }) { rows[i].state = .unknown }
                lines[id] = ExtensionsText.lost
            }
        }
    }
}
