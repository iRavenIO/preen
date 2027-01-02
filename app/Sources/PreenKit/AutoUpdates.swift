import Foundation
import Observation

/// Why the updates wait, although their time has come.
public enum UpdateHold: String, Sendable { case offline, metered, battery }

/// The power and the connection of the Mac, as far as a download that nobody asked for at that moment minds them.
public protocol UpdateConditions: Sendable {
    func hold() async -> UpdateHold?
}

/// What became of one app that was updated by itself, or why it was not.
public struct AutoUpdateEntry: Codable, Equatable, Sendable {
    public var path: String
    public var name: String
    public var from: String
    public var to: String
    public var date: Date
    /// The words of `UpdateDone`.
    public var state: String
    public var reason: String
}

/// An update that is downloaded and checked, and waits until its app is closed.
public struct ReadyUpdate: Codable, Equatable, Sendable {
    public var path: String
    public var name: String
    public var version: String
    /// The person was told of this version.
    public var told = false
    /// The person chose "Later": only the page names it from then on.
    public var later = false
}

/// The updates that run by themselves, once a day after one yes. They use the list and the requests of the page
/// Updates, so both always show the same. An app that is open is never closed here: its update waits, and the person
/// chooses. A major upgrade and an app that was left out are not touched.
@MainActor @Observable
public final class AutoUpdates {
    public static let historyKey = "autoUpdateHistory"
    public static let readyKey = "autoUpdateReady"
    public static let leftOutKey = "autoUpdateLeftOut"
    static let historyLimit = 50
    /// How long after the end of an app its update begins: one that starts itself again is left alone.
    public static let afterQuit: Duration = .seconds(10)

    /// The newest first.
    public private(set) var history: [AutoUpdateEntry]
    public private(set) var ready: [ReadyUpdate]
    /// The apps the person left out, by path, with their names.
    public private(set) var leftOut: [String: String]
    /// Why the last run waits; nil when it does not.
    public private(set) var hold: UpdateHold?
    /// The question before the first run.
    public private(set) var asking = false
    /// True while apps are updated by themselves or by "Quit and Install".
    public private(set) var working = false
    /// What "Quit and Install" could not do.
    public private(set) var note: String?

    public let scans: ScanScheduler
    /// Posts the message about updates that are ready, or about an app that did not quit.
    @ObservationIgnored public var post: (@MainActor (PostedAlert) async -> Void)?
    @ObservationIgnored private let updates: @MainActor () -> UpdatesModel?
    @ObservationIgnored private let conditions: any UpdateConditions
    @ObservationIgnored private let store: any PreferenceStore
    @ObservationIgnored private let now: @Sendable () -> Date
    /// An app ended while something ran here: its update is looked at afterwards.
    @ObservationIgnored private var again = false

    /// Preen's own update, after the apps: the last step of a run, because it may end Preen.
    @ObservationIgnored public var ownUpdate: (@MainActor () async -> Void)?

    public init(scans: ScanScheduler, updates: @escaping @MainActor () -> UpdatesModel?, conditions: any UpdateConditions,
                store: any PreferenceStore, now: @escaping @Sendable () -> Date = Date.init) {
        self.scans = scans; self.updates = updates; self.conditions = conditions; self.store = store; self.now = now
        history = Self.read([AutoUpdateEntry].self, Self.historyKey, store) ?? []
        ready = Self.read([ReadyUpdate].self, Self.readyKey, store) ?? []
        leftOut = Self.read([String: String].self, Self.leftOutKey, store) ?? [:]
        scans.setRunner(.appUpdates) { [weak self] in await self?.run() ?? true }
    }

    private static func read<T: Decodable>(_ type: T.Type, _ key: String, _ store: any PreferenceStore) -> T? {
        store.string(forKey: key).flatMap { try? JSONDecoder().decode(type, from: Data($0.utf8)) }
    }

    private func save(_ value: some Encodable, _ key: String) {
        if let d = try? JSONEncoder().encode(value) { store.set(String(decoding: d, as: UTF8.self), forKey: key) }
    }

    // MARK: The switch

    public var isOn: Bool { scans.schedules.appUpdates.frequency != .off }

    public var hour: Int {
        get { scans.schedules.appUpdates.hour }
        set { scans.schedules.appUpdates.hour = newValue }
    }

    /// Turning it on asks first; turning it off does not.
    public func set(_ on: Bool) {
        if on { asking = !isOn; return }
        asking = false
        scans.schedules.appUpdates.frequency = .off
        hold = nil
        keep([])
    }

    public func back() { asking = false }

    /// The one yes. The first run begins at once.
    public func confirm() async {
        guard asking else { return }
        asking = false
        scans.schedules.appUpdates.frequency = .daily
        _ = await scans.runNow(.appUpdates)
    }

    // MARK: The apps that are left out

    public func leaveOut(_ row: UpdateRow) {
        guard !row.path.isEmpty else { return }
        leftOut[row.path] = row.name
        save(leftOut, Self.leftOutKey)
        keep(ready.filter { $0.path != row.path })
    }

    public func takeIn(_ path: String) {
        leftOut[path] = nil
        save(leftOut, Self.leftOutKey)
    }

    /// Whether the daily run may update this app.
    public func includes(_ row: UpdateRow) -> Bool {
        row.state == .newer && !row.major && !row.path.isEmpty && leftOut[row.path] == nil
    }

    // MARK: The runs

    /// The daily run. False when it was put off, so that the next look at the schedules tries again. An app that
    /// could not be updated is tried the next day.
    func run() async -> Bool {
        guard isOn else { return true }
        guard !working, let updates = updates(), updates.canInstall, updates.canCheck else { return false }
        hold = await conditions.hold()
        guard hold == nil, updates.canCheck, !working else { return false }
        working = true
        await updates.check()
        guard updates.problem == nil else { await end(); await ownUpdate?(); return true }
        let before = Dictionary(ready.map { ($0.path, $0) }, uniquingKeysWith: { a, _ in a })
        // What is not found again is installed already, or no longer offered.
        keep(ready.filter { r in updates.rows.contains { $0.path == r.path && includes($0) } })
        for row in updates.rows where includes(row) {
            guard isOn, await install(row, with: updates, before: before[row.path]) else { break }
        }
        await tell()
        await end()
        if isOn, hold == nil { await ownUpdate?() }
        return true
    }

    /// Updates one app when it is closed. False ends the run: the person cancelled, or something else has begun.
    private func install(_ row: UpdateRow, with updates: UpdatesModel, before: ReadyUpdate?) async -> Bool {
        hold = await conditions.hold()
        guard hold == nil, updates.canUpdate(row) else { return hold == nil && !updates.isUpdating && updates.engineGone == nil }
        await updates.install(row, onlyClosed: true)
        guard let done = updates.results[row.id] else { return updates.engineGone == nil }
        if done.state == .unchanged, done.reason == "cancelled" { return false }
        if done.state == .unchanged, done.reason == "open" {
            var r = ReadyUpdate(path: row.path, name: row.name, version: row.wireNewVersion)
            if let before, before.version == r.version { r.told = before.told; r.later = before.later }
            keep(ready.filter { $0.path != row.path } + [r])
            return true
        }
        record(row, done)
        // macOS refuses each other app the same way until the person allows Preen, so nothing more is downloaded.
        return done.reason != "app-management"
    }

    /// Installs what is ready for apps that are closed now: after an app ended, and after a restart of the Mac.
    public func installReady() async {
        guard isOn, !ready.isEmpty else { return }
        guard !working else { again = true; return }
        working = true
        defer { working = false }
        repeat {
            again = false
            guard let updates = await listed(asked: false) else { return }
            for r in ready {
                guard let row = updates.rows.first(where: { $0.path == r.path && includes($0) }) else {
                    keep(ready.filter { $0.path != r.path })
                    continue
                }
                guard await install(row, with: updates, before: r) else { return }
            }
        } while again && !ready.isEmpty
    }

    /// An app ended. Only one whose update is ready is looked at, and only after a moment.
    public func appEnded(_ path: String, wait: Duration = AutoUpdates.afterQuit) async {
        guard isOn, ready.contains(where: { $0.path == path }) else { return }
        try? await Task.sleep(for: wait)
        await installReady()
    }

    /// The button: each app is asked to quit, updated and opened again. One that does not quit stays as it is.
    public func quitAndInstall() async {
        guard !ready.isEmpty, !working else { return }
        working = true
        note = nil
        guard let updates = await listed(asked: true) else {
            note = UpdatesText.readyLater
            await end()
            return
        }
        var stayed: [String] = []
        for r in ready {
            guard let row = updates.rows.first(where: { $0.path == r.path && $0.state == .newer }) else {
                keep(ready.filter { $0.path != r.path })
                continue
            }
            guard updates.canUpdate(row) else { stayed.append(r.name); continue }
            await updates.install(row, onlyClosed: false)
            guard let done = updates.results[row.id] else { stayed.append(r.name); continue }
            if done.state == .unchanged, ["still-running", "cancelled", "protected", "background"].contains(done.reason) {
                if done.reason != "cancelled" { stayed.append(r.name) }
                continue
            }
            record(row, done)
        }
        if !stayed.isEmpty {
            let words = UpdatesText.stayed(stayed)
            note = words
            await post?(PostedAlert(kind: .appUpdates, title: UpdatesText.stayedTitle, body: words, target: .updates))
        }
        await end()
    }

    /// The other button: the updates wait for the end of their apps, and only the page names them.
    public func later() { keep(ready.map { var r = $0; r.later = true; return r }) }

    /// The updates the menu bar names.
    public var offered: [ReadyUpdate] { ready.filter { !$0.later } }

    /// The page's list, made when there is none yet: after a start of Preen the engine knows no row.
    /// What the person asked for does not wait for the power or the connection.
    private func listed(asked: Bool) async -> UpdatesModel? {
        guard let updates = updates(), updates.canInstall else { return nil }
        if updates.checked, ready.allSatisfy({ r in updates.rows.contains { $0.path == r.path } }) { return updates }
        guard updates.canCheck else { return nil }
        if !asked {
            hold = await conditions.hold()
            guard hold == nil else { return nil }
        }
        await updates.check()
        return updates.problem == nil && updates.checked ? updates : nil
    }

    private func end() async {
        working = false
        if again { again = false; await installReady() }
    }

    /// One message for all of them, and none for a version that was named before.
    private func tell() async {
        guard ready.contains(where: { !$0.told }) else { return }
        let names = ready.filter { !$0.later }.map(\.name)
        keep(ready.map { var r = $0; r.told = true; return r })
        await post?(PostedAlert(kind: .appUpdates, title: UpdatesText.readyTitle(names.count), body: UpdatesText.readyBody(names),
                                target: .updates, buttons: [.quitAndInstall, .later]))
    }

    private func keep(_ list: [ReadyUpdate]) {
        guard list != ready else { return }
        ready = list
        save(list, Self.readyKey)
    }

    private func record(_ row: UpdateRow, _ done: UpdateDone) {
        keep(ready.filter { $0.path != row.path })
        let e = AutoUpdateEntry(path: row.path, name: row.name, from: row.version,
                                to: done.state == .installed && !done.version.isEmpty ? done.version : row.newVersion,
                                date: now(), state: done.state.rawValue, reason: done.reason)
        // The same failure of the next day takes the place of the last one.
        let rest = history.filter { $0.state == "installed" || $0.path != e.path || $0.to != e.to }
        history = Array(([e] + rest).prefix(Self.historyLimit))
        save(history, Self.historyKey)
    }
}
