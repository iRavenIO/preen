import Foundation
import Testing
@testable import PreenKit

/// The ask panel's cards, the watcher's part and the countdown. The engine is a script and the
/// owner check a fake: nothing is read from the Mac and pf is never touched.
private final class AskClock: @unchecked Sendable {
    private let lock = NSLock()
    private var _date: Date
    init(_ d: Date) { _date = d }
    var date: Date {
        get { lock.withLock { _date } }
        set { lock.withLock { _date = newValue } }
    }
}

private let t0 = Date(timeIntervalSince1970: 1_800_000_000)
private let safari = "com.apple.Safari"

private func askGroup(_ destination: String, seq: Int = 1, app: String = safari, appPath: String = "",
                      blockers: [String] = ["list:gambling"]) -> FwBlockedGroup {
    FwBlockedGroup(id: "\(app)\u{1F}\(destination)", appKey: app, appName: "App", appPath: appPath,
                   destination: destination, countries: [], count: 1, newest: t0, newestSeq: seq, blockers: blockers,
                   recent: [NetRequest(seq: seq, at: t0, host: destination, ip: "203.0.113.9", direction: "outgoing",
                                       blocked: true, name: "App", app: app)])
}

private let askLists = [FwList(id: "gambling", on: true, name: "Gambling", category: "content"),
                        FwList(id: "malware", on: true, name: "Malware", category: "security"),
                        FwList(id: "trackers", on: true, name: "Trackers", category: "ads")]
private func askState(enabled: Bool = true) -> FwState {
    FwState(requestID: "x", enabled: enabled, active: enabled, rules: [], lists: askLists)
}

/// A primed `FirewallAskCards` on `clock`: the first reading only learns `known`.
private func primed(_ clock: AskClock, known: [FwBlockedGroup] = []) -> FirewallAskCards {
    var c = FirewallAskCards(now: { clock.date })
    _ = c.take(known, state: askState(), settings: FirewallAskSettings(), firewallOn: true)
    return c
}

@MainActor
@Suite(.timeLimit(.minutes(2))) struct FirewallAskCardsTests {
    @Test func testAskCardsFirstReadingOnlyLearns() {
        let clock = AskClock(t0)
        var c = FirewallAskCards(now: { clock.date })
        let g = askGroup("bet.example")
        #expect(c.take([g], state: askState(), settings: FirewallAskSettings(), firewallOn: true).isEmpty)
        #expect(c.take([g], state: askState(), settings: FirewallAskSettings(), firewallOn: true).isEmpty,
                "a card already there is not new")
        let n = askGroup("poker.example", seq: 2)
        let out = c.take([n, g], state: askState(), settings: FirewallAskSettings(), firewallOn: true)
        #expect(out.map(\.id) == [n.id])
        #expect(out.first?.title == "poker.example was blocked")
        #expect(out.first?.by == "Blocked by Content: Gambling.")
        #expect(c.take([n, g], state: askState(), settings: FirewallAskSettings(), firewallOn: true).isEmpty,
                "a card is new once")
    }

    @Test func testAskCardsOnlyForBrowsers() {
        let clock = AskClock(t0)
        var c = primed(clock)
        let chat = askGroup("bet.example", seq: 1, app: "com.example.Chat")
        let chrome = askGroup("poker.example", seq: 2, app: "com.google.Chrome.helper")
        let out = c.take([chat, chrome], state: askState(), settings: FirewallAskSettings(), firewallOn: true)
        #expect(out.map(\.id) == [chrome.id])
        // The firewall off: no card at all, and the cards count as seen.
        var off = primed(clock)
        #expect(off.take([chrome], state: askState(enabled: false), settings: FirewallAskSettings(), firewallOn: false).isEmpty)
        #expect(off.take([chrome], state: askState(), settings: FirewallAskSettings(), firewallOn: true).isEmpty)
    }

    @Test func testAskCardsOnlyWhenAskIsOn() {
        let clock = AskClock(t0)
        let content = askGroup("bet.example", seq: 1)
        let security = askGroup("evil.example", seq: 2, blockers: ["list:malware"])
        // Content on by default, Security off.
        var c = primed(clock)
        #expect(c.take([content, security], state: askState(), settings: FirewallAskSettings(), firewallOn: true)
            .map(\.id) == [content.id])
        // A list key turns it on for that list.
        var listOn = primed(clock)
        let s1 = FirewallAskSettings(ask: [FirewallAsk.listKey("malware"): true])
        #expect(listOn.take([content, security], state: askState(), settings: s1, firewallOn: true).map(\.id)
            == [security.id, content.id])
        // A name key decides over its list.
        var nameOff = primed(clock)
        let s2 = FirewallAskSettings(ask: [FirewallAsk.nameKey("BET.example"): false, FirewallAsk.listKey("malware"): true])
        #expect(nameOff.take([content, security], state: askState(), settings: s2, firewallOn: true).map(\.id)
            == [security.id])
    }

    @Test func testAskCardsSkipQuietNames() {
        let clock = AskClock(t0)
        var c = primed(clock)
        let s = FirewallAskSettings(quiet: ["bet.example": t0.timeIntervalSince1970 + 60])
        #expect(c.take([askGroup("bet.example")], state: askState(), settings: s, firewallOn: true).isEmpty)
        var later = primed(clock)
        clock.date = t0.addingTimeInterval(61)
        #expect(later.take([askGroup("bet.example")], state: askState(), settings: s, firewallOn: true).count == 1,
                "the quiet time has passed")
    }

    @Test func testAskCardsOncePerDestinationPerMinute() {
        let clock = AskClock(t0)
        var c = primed(clock)
        let a = askGroup("bet.example", seq: 1)
        #expect(c.take([a], state: askState(), settings: FirewallAskSettings(), firewallOn: true).count == 1)
        // The same destination from another browser, thirty seconds later: no card.
        clock.date = t0.addingTimeInterval(30)
        let b = askGroup("bet.example", seq: 2, app: "org.mozilla.firefox")
        #expect(c.take([b, a], state: askState(), settings: FirewallAskSettings(), firewallOn: true).isEmpty)
        clock.date = t0.addingTimeInterval(61)
        let d = askGroup("bet.example", seq: 3, app: "com.brave.Browser")
        #expect(c.take([d, b, a], state: askState(), settings: FirewallAskSettings(), firewallOn: true).map(\.id) == [d.id])
    }

    @Test func aSecondAttemptAtTheSameDestinationIsFreshAgain() {
        let clock = AskClock(t0)
        var c = primed(clock)
        let a = askGroup("bet.example", seq: 1)
        #expect(c.take([a], state: askState(), settings: FirewallAskSettings(), firewallOn: true).count == 1)
        clock.date = t0.addingTimeInterval(61)
        let again = askGroup("bet.example", seq: 2)
        #expect(c.take([again], state: askState(), settings: FirewallAskSettings(), firewallOn: true).map(\.id) == [again.id])
    }

    @Test func aSequenceThatGoesBackIsFresh() {
        let clock = AskClock(t0)
        var c = primed(clock)
        let high = askGroup("bet.example", seq: 500)
        #expect(c.take([high], state: askState(), settings: FirewallAskSettings(), firewallOn: true).count == 1)
        clock.date = t0.addingTimeInterval(61)
        let low = askGroup("bet.example", seq: 3)
        #expect(c.take([low], state: askState(), settings: FirewallAskSettings(), firewallOn: true).map(\.id) == [low.id])
    }

    @Test func theSameAttemptIsNotOfferedTwice() {
        let clock = AskClock(t0)
        var c = primed(clock)
        let a = askGroup("bet.example", seq: 5)
        #expect(c.take([a], state: askState(), settings: FirewallAskSettings(), firewallOn: true).count == 1)
        clock.date = t0.addingTimeInterval(300)
        #expect(c.take([a], state: askState(), settings: FirewallAskSettings(), firewallOn: true).isEmpty)
    }

    @Test func aSecondAttemptWithinAMinuteIsNotOffered() {
        let clock = AskClock(t0)
        var c = primed(clock)
        #expect(c.take([askGroup("bet.example", seq: 1)], state: askState(), settings: FirewallAskSettings(),
                       firewallOn: true).count == 1)
        clock.date = t0.addingTimeInterval(30)
        let second = askGroup("bet.example", seq: 2)
        #expect(c.take([second], state: askState(), settings: FirewallAskSettings(), firewallOn: true).isEmpty)
        clock.date = t0.addingTimeInterval(90)
        #expect(c.take([second], state: askState(), settings: FirewallAskSettings(), firewallOn: true).isEmpty,
                "it counted as seen")
        let third = askGroup("bet.example", seq: 3)
        #expect(c.take([third], state: askState(), settings: FirewallAskSettings(), firewallOn: true).count == 1)
    }

    @Test func theFirstReadingStillOnlyLearns() {
        let clock = AskClock(t0)
        var c = FirewallAskCards(now: { clock.date })
        let a = askGroup("bet.example", seq: 1)
        #expect(c.take([a], state: askState(), settings: FirewallAskSettings(), firewallOn: true).isEmpty)
        #expect(c.take([a], state: askState(), settings: FirewallAskSettings(), firewallOn: true).isEmpty)
        let newer = askGroup("bet.example", seq: 2)
        #expect(c.take([newer], state: askState(), settings: FirewallAskSettings(), firewallOn: true).count == 1)
    }

    @Test func theMarkersAreBounded() {
        let clock = AskClock(t0)
        var c = primed(clock)
        let many = (1...2100).map { askGroup("site\($0).example", seq: $0) }
        _ = c.take(many, state: askState(), settings: FirewallAskSettings(), firewallOn: true)
        // Over 2,000 markers: the next reading keeps only the markers of its own groups.
        let keep = Array(many.prefix(5))
        #expect(c.take(keep, state: askState(), settings: FirewallAskSettings(), firewallOn: true).isEmpty)
        #expect(c.take([many[1999]], state: askState(), settings: FirewallAskSettings(), firewallOn: true).count == 1,
                "a dropped marker makes the group fresh again")
        #expect(c.take(keep, state: askState(), settings: FirewallAskSettings(), firewallOn: true).isEmpty,
                "a kept marker stays")
    }

    @Test func testAskCardsNeedAllowableDestination() {
        let clock = AskClock(t0)
        var c = primed(clock)
        let country = askGroup("DE", seq: 1)
        let range = askGroup("203.0.113.0/24", seq: 2)
        let address = askGroup("203.0.113.9", seq: 3)
        #expect(c.take([country, range, address], state: askState(), settings: FirewallAskSettings(), firewallOn: true)
            .map(\.id) == [address.id])
    }

    @Test func testAskCardsAtMostThree() {
        let clock = AskClock(t0)
        var c = primed(clock)
        let gs = (1...5).map { askGroup("site\($0).example", seq: $0) }
        let out = c.take(gs, state: askState(), settings: FirewallAskSettings(), firewallOn: true)
        #expect(out.map(\.group.destination) == ["site5.example", "site4.example", "site3.example"], "newest first")
        #expect(c.take(gs, state: askState(), settings: FirewallAskSettings(), firewallOn: true).isEmpty,
                "the cards left out count as seen")
    }

    @Test func testIsBrowserMatchesHelpers() {
        #expect(FirewallAsk.isBrowser(askGroup("a.example", app: "com.apple.Safari")))
        #expect(FirewallAsk.isBrowser(askGroup("a.example", app: "com.apple.WebKit.Networking")))
        #expect(FirewallAsk.isBrowser(askGroup("a.example", app: "com.google.Chrome.helper.renderer")))
        #expect(FirewallAsk.isBrowser(askGroup("a.example", app: "com.google.Chrome.canary")))
        #expect(FirewallAsk.isBrowser(askGroup("a.example", app: "company.thebrowser.browser.helper")), "any case")
        #expect(FirewallAsk.isBrowser(askGroup("a.example", app: "com.microsoft.edgemac")))
        #expect(!FirewallAsk.isBrowser(askGroup("a.example", app: "com.google.Chromecast")), "a prefix ends at a dot")
        #expect(!FirewallAsk.isBrowser(askGroup("a.example", app: "com.example.Chat")))
        #expect(!FirewallAsk.isBrowser(askGroup("a.example", app: "")))
        // A path key: the browser's folder, or a helper inside it.
        let helper = "path:/Applications/Google Chrome.app/Contents/Frameworks/Google Chrome Framework.framework/"
            + "Helpers/Google Chrome Helper.app/Contents/MacOS/Google Chrome Helper"
        #expect(FirewallAsk.isBrowser(askGroup("a.example", app: helper)))
        #expect(FirewallAsk.isBrowser(askGroup("a.example", app: "path:/Applications/Firefox.app/Contents/MacOS/firefox")))
        #expect(!FirewallAsk.isBrowser(askGroup("a.example", app: "path:/usr/bin/curl")))
        // A name key alone is no browser; the app's path still counts.
        #expect(!FirewallAsk.isBrowser(askGroup("a.example", app: "name:Safari")))
        #expect(FirewallAsk.isBrowser(askGroup("a.example", app: "name:Safari", appPath: "/Applications/Safari.app")))
    }

    @Test func testCountdownWaitsWhileAwayAndWhileHeld() {
        var c = AskCountdown()
        #expect(c.fraction == 1)
        for _ in 0..<200 { let d = c.tick(dt: 0.25, present: false, held: false); #expect(!d) }
        #expect(c.fraction == 1, "nobody there: it waits")
        for _ in 0..<200 { let d = c.tick(dt: 0.25, present: true, held: true); #expect(!d) }
        #expect(c.fraction == 1, "the pointer over the panel or an open owner check holds it")
        for _ in 0..<20 { _ = c.tick(dt: 0.25, present: true, held: false) }
        #expect(abs(c.fraction - 0.5) < 0.0001)
    }

    @Test func testCountdownEndsAfterTenSecondsPresent() {
        var c = AskCountdown()
        #expect(AskCountdown.length == 10 && AskCountdown.presentWithin == 5 && AskCountdown.tickEvery == 0.25)
        for i in 0..<39 { let d = c.tick(dt: 0.25, present: true, held: false); #expect(!d, "tick \(i)") }
        let last = c.tick(dt: 0.25, present: true, held: false)
        #expect(last)
        #expect(c.fraction == 0 && c.done)
    }
}

// MARK: The watcher

@MainActor private var askKeep: [AnyObject] = []

private func blocked(_ seq: Int, host: String, app: String = safari, list: String = "gambling") -> NetRequest {
    NetRequest(seq: seq, at: t0, host: host, ip: "203.0.113.9", direction: "outgoing", blocked: true, name: "Safari",
               app: app, blockedList: list)
}

private func live(_ seq: Int, _ blocked: [NetRequest] = []) -> Step {
    .event(.netLive(NetLiveEvent(requestID: "x", epoch: "e1", seq: seq, blocked: blocked)))
}

private func fwLives(_ e: ScriptedEngine) -> Int {
    e.requests.filter { if case .netLive = $0 { true } else { false } }.count
}

/// An app with the Firewall and the Network history, its firewall loaded, and a watcher on `clock`.
@MainActor
private func askSetup(_ e: ScriptedEngine, owner: FakeOwnerCheck = FakeOwnerCheck(.approved), clock: MemoryClock = MemoryClock(),
                      poster: FakeAlertPoster = FakeAlertPoster(), vitals: Bool = false) async -> (AlertWatcher, AppModel) {
    e.helloResult = .success(HelloEvent(requestID: "h", protocolVersion: 1, version: "t",
                                        modules: [HelloModule(id: "cleanup", title: "Cleanup")],
                                        capabilities: [firewallCapability, networkCapability, networkHistoryCapability]
                                            + (vitals ? [vitalsCapability] : [])))
    e.script("fw_list", [.event(.fwState(askState()))])
    e.script("net_live", [live(1)])
    let appClock = MemoryClock()
    let app = AppModel(client: e, now: { appClock.date }, memoryTicker: appClock,
                       preferences: Preferences(store: MemoryPreferenceStore()), ownerCheck: owner)
    await app.start()
    await app.firewall?.load()
    let w = AlertWatcher(app: app, client: e, poster: poster, store: MemoryPreferenceStore(), ticker: clock,
                         now: { clock.date })
    askKeep.append(app); askKeep.append(w)
    return (w, app)
}

@MainActor
@Suite(.timeLimit(.minutes(2))) struct FirewallAskWatcherTests {
    @Test func testWatcherAskedCardGetsNoNotice() async throws {
        let e = ScriptedEngine()
        let poster = FakeAlertPoster()
        let (w, app) = await askSetup(e, poster: poster)
        var shown: [[FwAskCard]] = []
        w.askPresenter = { shown.append($0) }
        let net = try #require(app.network)
        await net.refreshLive()
        await w.feedBlocked()
        #expect(shown.isEmpty && poster.posted.isEmpty, "the first reading only learns")
        e.script("net_live", [live(2, [blocked(1, host: "bet.example"),
                                       blocked(2, host: "news.example", app: "com.example.Chat")])])
        await net.refreshLive()
        await w.feedBlocked()
        #expect(shown.map { $0.map(\.group.destination) } == [["bet.example"]])
        #expect(poster.posted.map(\.title) == ["news.example was blocked"], "the asked card gets no notice")
        // Without a presenter no card is taken: the notice comes as before.
        let e2 = ScriptedEngine()
        let p2 = FakeAlertPoster()
        let (w2, app2) = await askSetup(e2, poster: p2)
        let net2 = try #require(app2.network)
        await net2.refreshLive()
        await w2.feedBlocked()
        e2.script("net_live", [live(2, [blocked(1, host: "bet.example")])])
        await net2.refreshLive()
        await w2.feedBlocked()
        #expect(p2.posted.map(\.title) == ["bet.example was blocked"])
    }

    @Test func testWatcherSleepsHalfASecondWhileAsking() async throws {
        #expect(AlertWatcher.everyWhileAsking == .milliseconds(500) && AlertWatcher.every == .seconds(30))
        let e = ScriptedEngine(), clock = MemoryClock()
        e.script("vitals", [.event(.vitals(VitalsEvent(requestID: "v", disk: VitalsEvent.Disk(total: 500_000_000_000, free: 100_000_000_000), pressure: "normal")))])
        let (w, app) = await askSetup(e, clock: clock, vitals: true)
        let fw = try #require(app.firewall)
        #expect(fw.askActive, "Content is on and asks by default")
        w.start()
        defer { w.stop() }
        await waitUntil("the loop sleeps") { clock.sleepers == 1 }
        let first = fwLives(e)
        clock.advance(0.5)
        await waitUntil("a reading after half a second") { clock.sleepers == 1 && fwLives(e) == first + 1 }
        for i in 2...4 {
            clock.advance(0.5)
            await waitUntil("a reading") { clock.sleepers == 1 && fwLives(e) == first + i }
        }
        let vitalsAsks = e.requests.filter { $0 == .vitals(trash: false) }.count
        let trashAsks = e.requests.filter { $0 == .vitals(trash: true) }.count
        #expect(vitalsAsks == 1, "the vitals are read once over 2 seconds of half-second ticks")
        #expect(trashAsks == 1, "the Trash is asked for once, on the first tick, never on a half-second tick")
        // Ask off for Content: the loop goes back to 30 seconds.
        fw.setAsk(FirewallAsk.categoryKey("content"), on: false)
        #expect(!fw.askActive)
        clock.advance(0.5)
        await waitUntil("the loop sleeps") { clock.sleepers == 1 && fwLives(e) == first + 5 }
        clock.advance(0.5)
        for _ in 0..<50 { await Task.yield() }
        #expect(clock.sleepers == 1)
        #expect(fwLives(e) == first + 5, "no reading after half a second while nothing asks")
        clock.advance(29.5)
        await waitUntil("a reading after 30 seconds") { clock.sleepers == 1 && fwLives(e) == first + 6 }
    }

    @Test func testAskDeniedTurnsAskOffForTheName() async throws {
        let e = ScriptedEngine()
        let (w, app) = await askSetup(e)
        let card = FwAskCard(id: "x", group: askGroup("Bet.example"), title: "", by: "")
        w.askDenied(card)
        #expect(app.preferences.firewallAsk.ask == [FirewallAsk.nameKey("bet.example"): false])
        #expect(!e.requests.contains { if case .fwChange = $0 { true } else { false } }, "nothing is sent")
    }

    @Test func testAskLeftQuietsForADay() async throws {
        let e = ScriptedEngine(), clock = MemoryClock()
        let (w, app) = await askSetup(e, clock: clock)
        app.preferences.firewallAsk = FirewallAskSettings(quiet: ["old.example": clock.date.timeIntervalSince1970 - 1])
        w.askLeft(FwAskCard(id: "x", group: askGroup("Bet.example"), title: "", by: ""))
        #expect(app.preferences.firewallAsk.quiet == ["bet.example": clock.date.timeIntervalSince1970 + 86_400],
                "a day for this name; the passed entry is dropped")
        #expect(app.preferences.firewallAsk.ask.isEmpty, "Ask itself is not changed")
        #expect(FirewallAsk.isQuiet(name: "bet.example", now: clock.date.addingTimeInterval(86_399),
                                    in: app.preferences.firewallAsk))
    }

    @Test func testAskAllowGoesThroughOwnerCheck() async throws {
        let e = ScriptedEngine()
        let owner = FakeOwnerCheck(.cancelled)
        let (w, _) = await askSetup(e, owner: owner)
        let card = FwAskCard(id: "x", group: askGroup("bet.example"), title: "", by: "")
        let out = await w.askAllow(card, stop: 0)
        #expect(out == .notApproved(OwnerCheckResult.cancelled.line!))
        #expect(owner.reasons == [OwnerText.firewallAllowFor])
        #expect(!e.requests.contains { if case .fwChange = $0 { true } else { false } }, "not approved adds no rule")
        owner.result = .approved
        e.script("fw_change", [.event(.fwState(askState()))])
        #expect(await w.askAllow(card, stop: 1) == .done)
        #expect(e.requests.contains { if case .fwChange(change: "add", _, _) = $0 { true } else { false } })
    }
}
