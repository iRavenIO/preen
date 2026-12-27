import Foundation
import Testing
@testable import PreenKit

// The Overview's scan ends only when every step has ended (the engine's, then Malware, then Large Files),
// and the summary has a Network card. The engine is a script: nothing on the Mac is scanned or changed.

@MainActor private var waitsKeep: [AppModel] = []

private let wMal = ProtectFinding(id: "f1", path: "/Users/t/Library/x/evil", size: 2_000, sha256: "aa", group: .malware)

private func wThreatsDone() -> EngineEvent {
    .protectScanDone(ProtectScanDoneEvent(requestID: "x", scan: "p1", verdict: "found", findings: [wMal]))
}

private func wFilesDone() -> [EngineEvent] {
    [.scanDone(ScanDoneEvent(requestID: "x", session: "s1", state: "finished", notes: [],
                             groups: [group("large-old", title: "Large and old files", items: 0, size: 0)],
                             free: FreeBody(raw: 1000)))]
}

private func isFilesScan(_ r: EngineRequest) -> Bool { if case .scanFiles = r { true } else { false } }

/// An app with the Overview, Protection and Large Files. `protect` and `files` script the two window steps.
@MainActor
private func wApp(_ e: ScriptedEngine, clock: Clock = Clock(), protect: [Step], files: [Step]) async throws
    -> (AppModel, OverviewModel) {
    let rec = try ovRecording("storage-only")
    var hello = try #require(rec.hello)
    hello.modules = (hello.modules ?? []) + [HelloModule(id: "files", title: "Large Files")]
    e.helloResult = .success(hello)
    ovScript(e, rec)
    e.scriptEach("scan", [rec.steps("2"), files])
    e.script("protect_scan", protect)
    let a = AppModel(client: e, now: { clock.date }, preferences: Preferences(store: MemoryPreferenceStore()))
    await a.start()
    waitsKeep.append(a)
    let m = try #require(a.overview)
    m.ownerCheck = FakeOwnerCheck(.approved)
    #expect(m.threats != nil && m.largeFiles != nil)
    return (a, m)
}

/// Counts the calls of `onSummary` and notes what the model showed at each.
@MainActor
private final class SummaryCalls {
    var count = 0
    var states: [Bool] = []
    var ended: [Set<String>] = []
    init(_ m: OverviewModel) {
        let before = m.onSummary
        m.onSummary = { [weak self, weak m] in
            guard let self, let m else { return }
            self.count += 1
            if case .summary = m.state { self.states.append(true) } else { self.states.append(false) }
            self.ended.append(m.windowStepsEnded)
            before?()
        }
    }
}

private func fwReq(_ seq: Int, list: String? = nil, rule: String? = nil, blocked: Bool = true) -> NetRequest {
    var r = NetRequest(seq: seq, at: Date(timeIntervalSince1970: 1_800_000_000 + Double(seq)), host: "h\(seq).example",
                       ip: "203.0.113.\(seq)", country: "US", countryName: "United States", blocked: blocked,
                       blockedBy: nil, name: nil, app: nil)
    r.blockedList = list
    r.blockedRule = rule
    return r
}

private let fwLists = [
    FwList(id: "malware", on: true, category: "security"),
    FwList(id: "phishing", on: true, category: "security"),
    FwList(id: "cryptomining", on: false, category: "security"),
    FwList(id: "trackers", on: false, category: "ads"),
    FwList(id: "social", on: false, category: "content"),
    FwList(id: "own1", on: true, name: "Work list", category: "custom", builtin: false),
]

@MainActor
@Suite(.timeLimit(.minutes(2))) struct OverviewWaitsTests {
    @Test func testSummaryWaitsForMalwareAndLargeFiles() async throws {
        let e = ScriptedEngine()
        let (_, m) = try await wApp(e, protect: [.hold], files: [.hold])
        let calls = SummaryCalls(m)
        let t = Task { await m.scan() }
        await waitUntil("Malware runs") { m.threats?.phase == .scanning }
        #expect(m.state == .scanning, "the engine's steps ended, Malware runs: still scanning")
        #expect(calls.count == 0)
        e.push(wThreatsDone())
        e.finishHeld()
        await waitUntil("Large Files runs") { m.largeFiles?.phase == .scanning && e.requests.contains(where: isFilesScan) }
        #expect(m.state == .scanning, "Malware ended, Large Files runs: still scanning")
        #expect(calls.count == 0)
        for ev in wFilesDone() { e.push(ev) }
        e.finishHeld()
        await t.value
        #expect(m.state == .summary)
        #expect(calls.count == 1)
        let threats = try #require(m.cards.first { $0.kind == .threats })
        #expect(threats.headline != "Checking…", "a first summary never says it is still checking")
        #expect(m.largeFiles?.phase != .scanning)
    }

    @Test func testScanRowsShowWindowStepsRunningWhileScanning() async throws {
        let e = ScriptedEngine()
        let (_, m) = try await wApp(e, protect: [.hold], files: wFilesDone().map { .event($0) })
        let t = Task { await m.scan() }
        await waitUntil("Malware runs") { m.threats?.phase == .scanning }
        let rows = m.scanRows
        let mal = try #require(rows.first { $0.id == "protection" })
        #expect(mal.state == .running && mal.windowStep && mal.canSkip, "a running window step has its own stop")
        #expect(m.line(for: mal) == "Looking")
        let files = try #require(rows.first { $0.id == "files" })
        #expect(files.state == .waiting && !files.canSkip && m.line(for: files) == "Waiting")
        #expect(rows.filter { $0.state.isEnded }.count == m.steps.count, "the engine's steps are finished, not the window's")
        e.push(wThreatsDone())
        e.finishHeld()
        await t.value
        #expect(m.state == .summary)
        #expect(m.scanRows.allSatisfy { $0.state.isEnded })
    }

    @Test func testFailedMalwareStepStillEndsInSummary() async throws {
        let e = ScriptedEngine()
        let failed = Step.event(.error(ErrorEvent(requestID: "x", code: "internal", message: "The scan broke.")))
        let (_, m) = try await wApp(e, protect: [failed], files: wFilesDone().map { .event($0) })
        await m.scan()
        #expect(m.state == .summary, "a failed window step does not hold the summary back")
        let row = try #require(m.scanRows.first { $0.id == "protection" })
        #expect(row.state == .failed)
        let card = try #require(m.cards.first { $0.kind == .threats })
        #expect(card.headline == "Not checked")
        if case .unavailable(let why) = card.state { #expect(!why.isEmpty) } else { Issue.record("the failure is not said") }
    }

    @Test func testStopDuringMalwareStepGoesToStart() async throws {
        let e = ScriptedEngine()
        e.onCancel = [.error(ErrorEvent(requestID: "x", code: "cancelled", message: ""))]
        let (_, m) = try await wApp(e, protect: [.hold], files: wFilesDone().map { .event($0) })
        let calls = SummaryCalls(m)
        let t = Task { await m.scan() }
        await waitUntil("Malware asked the engine") { m.threats?.phase == .scanning && e.requests.contains(.protectScan) }
        try? await Task.sleep(for: .milliseconds(20))
        await m.cancel()
        await t.value
        #expect(m.state == .start, "Stop during a window step leads to the Start page")
        #expect(calls.count == 0)
        #expect(e.requests.contains { if case .cancel = $0 { true } else { false } }, "the Malware scan was stopped")
        #expect(!e.requests.contains(where: isFilesScan), "Large Files does not start after Stop")
    }

    @Test func testOnSummaryCalledOnceAfterAllSteps() async throws {
        let e = ScriptedEngine()
        let (_, m) = try await wApp(e, protect: [.event(wThreatsDone())], files: wFilesDone().map { .event($0) })
        let calls = SummaryCalls(m)
        await m.scan()
        #expect(calls.count == 1)
        #expect(calls.states == [true])
        #expect(calls.ended == [["protection", "files"]], "both window steps had ended when the summary showed")
    }

    @Test func testNoStallLineWhileWindowStepRuns() async throws {
        let e = ScriptedEngine()
        let clock = Clock()
        let (a, m) = try await wApp(e, clock: clock, protect: [.hold], files: wFilesDone().map { .event($0) })
        let t = Task { await m.scan() }
        await waitUntil("Malware runs") { m.threats?.phase == .scanning }
        clock.advance(15)
        m.refreshStall()
        #expect(!m.scanLooksStalled)
        e.push(.protectProgress(ProtectProgressEvent(requestID: "x", place: "/Users/t/Library", files: 10, read: 4)))
        await waitUntil("the progress shows") { a.protection?.progress != nil }
        m.refreshStall()
        clock.advance(15)
        m.refreshStall()
        #expect(!m.scanLooksStalled, "the window step's own progress counts as a scan event")
        clock.advance(10)
        m.refreshStall()
        #expect(m.scanLooksStalled, "with no progress at all for 20 seconds the line still shows")
        e.push(wThreatsDone())
        e.finishHeld()
        await t.value
        #expect(m.state == .summary && !m.scanLooksStalled)
    }

    // MARK: Network card

    @Test func testNetworkCardCountsPerCategory() {
        let s = FwState(enabled: true, rules: [FwRule(id: "r1", kind: "domain", value: "x.example")], lists: fwLists)
        let reqs = [fwReq(1, list: "malware"), fwReq(2, list: "phishing"), fwReq(3, list: "trackers"),
                    fwReq(4, list: "malware", blocked: false)]
        let rows = OverviewNetwork.rows(state: s, requests: reqs)
        #expect(rows.map(\.text) == ["Security: 2 on, 2 blocked", "Ads and trackers: 0 on, 1 blocked",
                                     "Custom: 2 on, 0 blocked"])
        let c = try? #require(OverviewNetwork.card(state: s, requests: reqs))
        #expect(c?.kind == .network && c?.title == "Network")
        #expect(c?.headline == "3 blocked" && c?.detail == "Since Preen started watching.")
        #expect(c?.lines.map(\.text) == rows.map(\.text) && c?.lines.allSatisfy { $0.style == .dim } == true)
        #expect(c?.review == OverviewReview(screen: AppModel.firewallID, adopt: false))
        let none = OverviewNetwork.card(state: s, requests: [])
        #expect(none?.headline == "Nothing blocked")
        // What blocked something comes first, so that the lines below the number explain it.
        let ads = OverviewNetwork.card(state: s, requests: [fwReq(3, list: "trackers")])
        #expect(ads?.headline == "1 blocked" && ads?.lines.first?.text == "Ads and trackers: 0 on, 1 blocked")
        // Before they were read nothing is said about blocked requests, not even a zero.
        let unread = OverviewNetwork.card(state: s, requests: nil)
        #expect(unread?.headline == "Not read yet" && unread?.lines.map(\.text) == ["Security: 2 on", "Custom: 2 on"])
    }

    @Test func testNetworkCardFirewallOff() {
        let s = FwState(enabled: false, lists: fwLists)
        let c = OverviewNetwork.card(state: s, requests: [fwReq(1, list: "malware")])
        #expect(c?.headline == "Firewall is off" && c?.detail == "Nothing is blocked.")
        #expect(c?.lines.isEmpty == true)
    }

    @Test func testNetworkCardHiddenWithoutFirewall() async throws {
        #expect(OverviewNetwork.card(state: nil, requests: [fwReq(1)]) == nil, "no card while the state is not known")
        let e = ScriptedEngine()
        let (a, m) = try await wApp(e, protect: [.event(wThreatsDone())], files: wFilesDone().map { .event($0) })
        await m.scan()
        #expect(m.state == .summary && !m.cards.isEmpty)
        if let fw = a.firewall {
            #expect(fw.current == nil)
            #expect(!m.cards.contains { $0.kind == .network }, "the Firewall's state is not known: no Network card")
        }
        m.firewall = nil
        #expect(!m.cards.contains { $0.kind == .network }, "no Firewall in this window: no Network card")
    }

    @Test func testNetworkCardRuleCountsAsCustomAndUnknownAsOther() {
        let s = FwState(enabled: true, rules: [FwRule(id: "r1", kind: "domain", value: "x.example"),
                                               FwRule(id: "r2", kind: "ip", value: "203.0.113.9", off: true)],
                        lists: [])
        let reqs = [fwReq(1, rule: "r1"), fwReq(2, rule: "r2"), fwReq(3), fwReq(4, list: "gone-list"),
                    fwReq(5, list: "gambling")]
        let rows = OverviewNetwork.rows(state: s, requests: reqs)
        #expect(rows.map(\.text) == ["Content: 0 on, 1 blocked", "Custom: 1 on, 2 blocked", "Unknown list: 2 blocked"],
                "a rule counts for Custom, a list of the catalogue for its category, no known blocker for Other")
    }
}
