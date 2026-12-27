import Foundation
import Observation

/// One permission with the apps that hold it: a section of the view by permission.
public struct PermissionSection: Equatable, Sendable, Identifiable {
    public var id: String { title }
    public var title: String
    public var rows: [PermRowBody]
    /// How many different apps (or clients) the rows come from.
    public var appCount: Int { Set(rows.map { $0.appKey.isEmpty ? "c:" + $0.client : $0.appKey }).count }
}

/// What the dry run said a reset would do, shown in the confirmation.
public struct ResetPreview: Equatable, Sendable {
    /// The id of the reading the dry run was made against. The real request sends this one.
    public var snapshot: String
    public var appKey: String
    public var appName: String
    /// The services of the dry run that would be reset, with their plain names.
    public var wouldReset: [(service: String, plain: String)]
    /// What was refused, in words.
    public var refused: [String]
    /// The services the real request will send: exactly those shown.
    public var services: [String] { wouldReset.map(\.service) }

    public static func == (a: ResetPreview, b: ResetPreview) -> Bool {
        a.snapshot == b.snapshot && a.appKey == b.appKey && a.appName == b.appName && a.refused == b.refused
            && a.wouldReset.map(\.service) == b.wouldReset.map(\.service)
    }
}

/// What a real reset did, line by line.
public struct ResetResult: Equatable, Sendable {
    public var appName: String
    public var lines: [String]
    /// For each line: true when the permission is known to be gone, false when the reset failed or it is still
    /// there, nil when Preen cannot tell.
    public var worked: [Bool?] = []
    public var stillThere: [PermRowBody]
    /// True when every permission asked for was reset and is gone from the list.
    public var allGone: Bool
    public var title: String { PermissionsText.resetDoneTitle(appName, allGone: allGone) }
}

/// Logic of the permissions view. It sends `permissions` and
/// `permissions_reset` requests and keeps what the engine says. It decides
/// nothing about what may be reset: the engine's `remove` and refusals do.
@MainActor
@Observable
public final class PermissionsModel {
    public enum Phase: Equatable, Sendable {
        case idle
        case reading
        case ready
        case failed(String)
    }

    public enum Reset: Equatable, Sendable {
        /// The dry run is being asked.
        case asking(appKey: String, appName: String)
        /// The dry run answered; the person reads what would be reset.
        case confirm(ResetPreview)
        /// The real request is out.
        case running(appName: String)
        case done(ResetResult)
        case failed(appName: String, text: String)
    }

    /// True when the engine's hello listed `permissions-leftovers`: only then the groups of leftover permissions and of
    /// command line tools exist. Set by the window's model.
    public var leftoversEnabled = false

    public private(set) var phase: Phase = .idle
    public private(set) var snapshot: PermissionsEvent?
    public private(set) var takenAt: Date?
    public private(set) var reset: Reset?
    /// Touched when the arming time of the confirmation is over.
    public private(set) var armingTick = 0
    @ObservationIgnored private var resetShownAt: Date?
    /// Counts the resets begun, so that a late answer of an earlier one opens no question.
    @ObservationIgnored private var resetsBegun = 0
    @ObservationIgnored private let client: any EngineService
    @ObservationIgnored let now: @Sendable () -> Date
    @ObservationIgnored private var generation = 0

    public init(client: any EngineService, now: @escaping @Sendable () -> Date = { Date() }) {
        self.client = client; self.now = now
    }

    // MARK: Reading

    /// Takes a reading. Called when the view opens and by Refresh. A second
    /// call while one is out changes nothing.
    public func refresh() async {
        if phase == .reading { return }
        phase = .reading
        generation += 1
        let g = generation
        var callID: String?
        do {
            let call = try await client.permissions()
            callID = call.id
            var got: PermissionsEvent?
            for try await ev in call.events {
                switch ev {
                case .permissions(let p): got = p
                case .error(let e):
                    guard g == generation else { return }
                    if Task.isCancelled { break }
                    phase = .failed(PermissionsText.errorText(e.code)); return
                default: break
                }
            }
            guard g == generation else { return }
            // A read that was cancelled (the view was left) says nothing and tells the engine to stop.
            if Task.isCancelled && got == nil { await stopRead(callID); return }
            if let got { snapshot = got; takenAt = now(); phase = .ready }
            else { phase = .failed("The permissions could not be read. Try Refresh.") }
        } catch {
            guard g == generation else { return }
            if Task.isCancelled { await stopRead(callID); return }
            phase = .failed(Self.describe(error))
        }
    }

    /// A cancelled read: the reading is not marked as failed, and the engine is told to stop.
    private func stopRead(_ id: String?) async {
        phase = .idle
        if let id { try? await client.cancel(id) }
    }

    /// Reads once, when nothing has been read.
    public func loadIfNeeded() async { if snapshot == nil, phase == .idle { await refresh() } }

    public var age: String { PermissionsText.age(since: takenAt, now: now()) }

    public func engineDidExit() {
        generation += 1
        phase = .failed("Preen's helper stopped. Restart it to read the permissions.")
        reset = nil; resetShownAt = nil
    }

    static func describe(_ e: Error) -> String {
        switch e as? EngineError {
        case .engineExited?: return "Preen's helper stopped. Restart it to read the permissions."
        case .engine(let code, _)?: return PermissionsText.errorText(code)
        default: return "Preen's helper could not be reached."
        }
    }

    // MARK: What the list says

    public var rows: [PermRowBody] { snapshot?.rows ?? [] }
    public var notes: [String] { snapshot?.notes ?? [] }
    public var fullDiskAccessNeeded: Bool { snapshot?.fullDiskAccessNeeded ?? false }
    /// The sources that could not be read, each with its reason.
    public var unreadSources: [PermSourceBody] { (snapshot?.sources ?? []).filter { $0.state != "ok" } }
    /// The reasons the two privacy databases could not be read.
    public var privacyReasons: [String] {
        unreadSources.filter { $0.name == "tcc-person" || $0.name == "tcc-system" }.map(\.reason).filter { !$0.isEmpty }
    }
    /// True when Full Disk Access would let Preen read the privacy lists: the button is offered only then.
    public var fullDiskAccessHelps: Bool { PermissionsText.fullDiskAccessHelps(reasons: privacyReasons) }
    /// Why the permissions are unknown, in one sentence that ends with a full stop.
    public var unknownSentence: String { PermissionsText.unknownSentence(reasons: privacyReasons) }
    /// True when a source says its list may be a few minutes behind.
    public var mayBeBehind: Bool { (snapshot?.sources ?? []).contains { $0.mayBeBehind } }

    /// The app of the reading that an app of the scan is. The reading names
    /// its apps with its own keys (`a1`, `a2`), not the scan's, so the bundle id
    /// finds the app. Two copies of an app can share one id: then the folder of
    /// the bundle tells them apart, and with no folder to go by none is chosen.
    public func app(bundleID id: String, path: String = "") -> PermAppBody? {
        guard !id.isEmpty, let apps = snapshot?.apps else { return nil }
        let same = apps.filter { $0.id == id }
        if same.count <= 1 { return same.first }
        return path.isEmpty ? nil : same.first { $0.path == path }
    }

    /// The rows tied to an installed app, in the engine's order: the rows of
    /// the one app of the reading that `app(bundleID:path:)` names.
    public func rows(forBundleID id: String, path: String = "") -> [PermRowBody] {
        guard let a = app(bundleID: id, path: path), !a.appKey.isEmpty else { return [] }
        return rows.filter { $0.section == "app" && $0.appKey == a.appKey }
    }

    /// True when the reading has no word at all about this app: the sources
    /// that hold permissions could not be read, so "none" would be a guess.
    public func isUnknown(bundleID id: String, path: String = "") -> Bool {
        fullDiskAccessNeeded && rows(forBundleID: id, path: path).allSatisfy { $0.source != "tcc-person" && $0.source != "tcc-system" }
    }

    /// The path of an app of the reading, for its icon.
    public func appPath(key: String) -> String { snapshot?.apps.first { $0.appKey == key }?.path ?? "" }

    /// The view by permission: one section per permission, then the apps in it.
    public var sections: [PermissionSection] {
        guard let s = snapshot else { return [] }
        let byID = Dictionary(s.rows.map { ($0.id, $0) }, uniquingKeysWith: { a, _ in a })
        // A row is shown once. The rows of the leftover groups are listed there, whatever section they have: a missing
        // program tied to an installed app by its path is in the group of leftovers and not under the app.
        let tied = Set(s.gone + s.untied).union((s.gone + s.untied + s.leftovers + s.tools).filter { inLeftoverGroups($0) })
        return s.byService.compactMap { g in
            let r = g.rows.compactMap { byID[$0] }.filter { !tied.contains($0.id) }
            return r.isEmpty ? nil : PermissionSection(title: g.group, rows: r)
        }
    }

    /// The apps that are gone and the rows tied to no app. With the leftover groups on, the rows those groups
    /// hold are listed there and not here.
    public var goneRows: [PermRowBody] { pick(snapshot?.gone ?? []).filter { !inLeftoverGroups($0.id) } }
    public var untiedRows: [PermRowBody] { pick(snapshot?.untied ?? []).filter { !inLeftoverGroups($0.id) } }
    func pick(_ ids: [String]) -> [PermRowBody] {
        let byID = Dictionary(rows.map { ($0.id, $0) }, uniquingKeysWith: { a, _ in a })
        return ids.compactMap { byID[$0] }
    }

    /// The rows Preen can reset for an app: those the engine marks `tccutil`.
    public func resettable(bundleID id: String, path: String = "") -> [PermRowBody] {
        rows(forBundleID: id, path: path).filter { $0.remove == "tccutil" }
    }

    // MARK: Reset Permissions

    /// True once the confirmation has been on screen for the arming time.
    public var canConfirmReset: Bool {
        _ = armingTick
        guard case .confirm = reset, let t = resetShownAt else { return false }
        return now().timeIntervalSince(t) >= ModuleModel.armAfter
    }
    public func refreshArming() { armingTick += 1 }

    /// The installed app a row can be reset for, or nil: the row names it with the key of the reading.
    public func resetApp(of row: PermRowBody) -> PermAppBody? {
        guard row.remove == "tccutil", row.section == "app", !row.appKey.isEmpty,
              let a = snapshot?.apps.first(where: { $0.appKey == row.appKey }), !a.id.isEmpty else { return nil }
        return a
    }

    /// Starts a reset: a dry run first. Nothing is reset until `confirmReset`.
    public func beginReset(bundleID: String, path: String = "") async {
        guard reset == nil, let snap = snapshot, let app = app(bundleID: bundleID, path: path) else { return }
        let rows = resettable(bundleID: bundleID, path: path)
        var seen = Set<String>(), services: [String] = []
        for r in rows where seen.insert(r.service).inserted { services.append(r.service) }
        guard !services.isEmpty else { reset = .failed(appName: app.name, text: PermissionsText.resetNothing); return }
        let plain = Dictionary(rows.map { ($0.service, PermissionsText.shown($0.plain)) }, uniquingKeysWith: { a, _ in a })
        reset = .asking(appKey: app.appKey, appName: app.name)
        resetsBegun += 1
        let mine = resetsBegun
        let answer = await send(snapshot: snap.snapshot, app: app.appKey, services: services, dryRun: true)
        guard case .asking = reset, mine == resetsBegun else { return }
        switch answer {
        case .failure(let f): reset = .failed(appName: app.name, text: f.text)
        case .success(let ev):
            var would: [(String, String)] = [], refused: [String] = []
            // A permission is named by a row of the list; a key with no row is never shown as it is.
            let known = Dictionary(self.rows.map { ($0.service, PermissionsText.shown($0.plain)) }, uniquingKeysWith: { a, _ in a })
            for i in ev.items {
                let name = plain[i.key] ?? known[i.key] ?? "A permission"
                if i.state == "done" { would.append((i.key, name)) }
                else { refused.append("\(name): \(PermissionsText.resetReason(i.reason, detail: i.detail))") }
            }
            if ev.state == "refused" && would.isEmpty && refused.isEmpty { refused.append(PermissionsText.resetReason(ev.reason, detail: ev.detail)) }
            reset = .confirm(ResetPreview(snapshot: snap.snapshot, appKey: app.appKey, appName: app.name, wouldReset: would, refused: refused))
            resetShownAt = now()
        }
    }

    /// The person's no. Nothing is sent.
    public func cancelReset() { reset = nil; resetShownAt = nil }
    public func closeResult() { reset = nil; resetShownAt = nil }

    /// The person's yes: one real request for exactly the services the
    /// confirmation showed. It does nothing before the arming time.
    public func confirmReset() async {
        guard canConfirmReset, case .confirm(let preview) = reset, !preview.services.isEmpty else { return }
        reset = .running(appName: preview.appName)
        resetShownAt = nil
        let plain = Dictionary(preview.wouldReset.map { ($0.service, $0.plain) }, uniquingKeysWith: { a, _ in a })
        // The real request is about the reading the dry run was made against, not about a newer one.
        let answer = await send(snapshot: preview.snapshot, app: preview.appKey, services: preview.services, dryRun: false)
        switch answer {
        case .failure(let f): reset = .failed(appName: preview.appName, text: f.text)
        case .success(let ev):
            // Only an answer that says `done` says anything was reset. A refusal has no items to show.
            guard ev.state == "done" else {
                reset = .failed(appName: preview.appName, text: PermissionsText.resetReason(ev.reason.isEmpty ? "reset-failed" : ev.reason, detail: ev.detail))
                return
            }
            let lines = ev.items.map { PermissionsText.resetOutcome($0, plain: plain[$0.key] ?? PermissionsText.shown($0.service)) }
            let left = ev.items.filter { $0.verified == "still-there" }.map { PermRowBody(id: $0.key, service: $0.key, plain: plain[$0.key] ?? PermissionsText.shown($0.service), pane: $0.pane) }
            let allGone = !ev.items.isEmpty && ev.items.allSatisfy { $0.state == "done" && $0.verified == "gone" }
            let worked: [Bool?] = ev.items.map { i in
                if i.state == "done" && i.verified == "gone" { return true }
                return i.state != "done" || i.verified == "still-there" ? false : nil
            }
            reset = .done(ResetResult(appName: preview.appName, lines: lines, worked: worked, stillThere: left, allGone: allGone))
            // The list is read again so that it shows what is there now.
            phase = .idle
            await refresh()
        }
    }

    private func send(snapshot: String, app: String, services: [String], dryRun: Bool) async -> Result<PermissionsResetDoneEvent, SendFailure> {
        do {
            let call = try await client.permissionsReset(snapshot: snapshot, app: app, services: services, dryRun: dryRun)
            var got: PermissionsResetDoneEvent?
            for try await ev in call.events {
                switch ev {
                case .permissionsResetDone(let d): got = d
                case .error(let e): return .failure(SendFailure(text: PermissionsText.errorText(e.code)))
                default: break
                }
            }
            if let got { return .success(got) }
            return .failure(SendFailure(text: "Preen's helper ended the request without an answer."))
        } catch {
            return .failure(SendFailure(text: Self.describe(error)))
        }
    }

    struct SendFailure: Error { var text: String }
}
