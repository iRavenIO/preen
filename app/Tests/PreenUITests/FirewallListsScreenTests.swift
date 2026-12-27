import AppKit
import Foundation
import SwiftUI
import Testing
@testable import PreenKit
@testable import PreenUI

/// The lists by category, the Add List sheet, the remove confirmation and the log. The engine is
/// a script: nothing is read or changed, and pf is never touched.
@MainActor
enum FirewallListsScenes {
    static let lists: [FwList] = [
        FwList(id: "malware", on: true, available: true, name: "Malware", source: "URLhaus", licence: "CC0",
               domains: 12_400, category: "security", isDefault: true),
        FwList(id: "phishing", on: true, available: true, name: "Phishing", source: "OpenPhish", licence: "free",
               domains: 3_100, category: "security", isDefault: true),
        FwList(id: "trackers", on: false, available: true, name: "Trackers", source: "EasyPrivacy", licence: "GPL",
               domains: 40_000, category: "ads"),
        FwList(id: "adult", on: false, available: false, domains: 0, category: "content"),
        FwList(id: "u-0123456789ab", on: true, available: true, name: "Work blocks", domains: 120, category: "custom",
               action: "block", builtin: false),
    ]

    static func state(_ lists: [FwList] = lists) -> FwState {
        FwState(requestID: "x", enabled: true, active: true, rules: [], lists: lists)
    }

    static func shown(_ s: FwState = state(), log: [FwLogPage] = []) async -> (AppModel, FirewallModel, ScreenEngine) {
        let e = ScreenEngine()
        e.helloResult = HelloEvent(requestID: "h", protocolVersion: 1, version: "0.1.0", modules: [
            HelloModule(id: "cleanup", title: "Cleanup", summary: "Clear out caches, logs and leftovers that are safe to remove.")
        ], capabilities: ["memory", "startup", "network", "firewall", firewallListsCapability])
        e.script("fw_list", [.event(.fwState(s))])
        if !log.isEmpty { e.script("fw_log", log.map { .event(.fwLog($0)) }) }
        let app = AppModel(client: e, now: { Recorded.now }, memoryTicker: StillTicker(), ownerCheck: UIOwnerCheck())
        await app.start()
        app.selectedModuleID = AppModel.firewallID
        let m = app.firewall!
        await m.load()
        return (app, m, e)
    }

    static func request(_ seq: Int, host: String?, ip: String, list: String? = nil, rule: String? = nil) -> NetRequest {
        var r = NetRequest(seq: seq, at: Recorded.now.addingTimeInterval(TimeInterval(60 * seq - 600)), host: host, ip: ip,
                           country: "US", blocked: true, blockedBy: host, name: "Safari", app: "com.apple.Safari")
        r.blockedList = list
        r.blockedRule = rule
        return r
    }
}

@Suite(.serialized) @MainActor
struct FirewallListsScreenTests {
    private let recorder = FrameRecorder()

    private func host(_ view: some View, size: NSSize = NSSize(width: 1000, height: 1200)) async throws -> NSWindow {
        _ = NSApplication.shared
        let w = NSWindow(contentRect: NSRect(origin: NSPoint(x: -20_000, y: -20_000), size: size),
                         styleMask: [.borderless], backing: .buffered, defer: false)
        w.isReleasedWhenClosed = false
        w.contentView = NSHostingView(rootView: ZStack { Backdrop(); view }.frame(width: size.width, height: size.height)
            .environment(\.renderNow, Recorded.now).environment(\.frameRecorder, recorder).preferredColorScheme(.dark))
        w.orderFrontRegardless()
        w.contentView?.layoutSubtreeIfNeeded()
        try await Task.sleep(for: .milliseconds(350))
        return w
    }

    private func waitFor(_ what: String, _ cond: () -> Bool) async throws {
        try await waitUntil(what) { cond() }
    }

    @Test func testListsSectionByCategory() async throws {
        let (app, m, _) = await FirewallListsScenes.shown()
        #expect(m.hasLists)
        for c in ["security", "ads", "content", "custom"] where !m.isOpen(c) { m.toggleOpen(c) }
        let w = try await host(FirewallView(model: m))
        defer { w.close() }
        try await waitFor("the list groups") { recorder.marks["fw-list-groups"] != nil }
        #expect(recorder.marks["fw-list-groups"] == "Security|Ads and trackers|Content|Custom")
        #expect(recorder.marks["fw-category:security"] == "on" && recorder.marks["fw-category:ads"] == "off")
        #expect(recorder.marks["fw-category:content"] == "off", "a choice can be made before its data is there")
        #expect(recorder.marks["fw-list-row:malware"] == "Malware|12,400 names · URLhaus (CC0)")
        #expect(recorder.marks["fw-list-row:adult"]?.hasSuffix("|No data yet.") == true)
        #expect(recorder.marks["fw-list-row:u-0123456789ab"] == "Work blocks|120 names · Blocks")
        #expect(recorder.frames["firewall-add-list"] != nil)
        #expect(recorder.frames["firewall-list-menu:u-0123456789ab"] != nil)
        #expect(recorder.frames["firewall-list-menu:adult"] == nil, "a built-in list with no data has nothing to export")
        #expect(recorder.marks["fw-no-own-lists"] == nil)
        try await snapshot("firewall-lists-01-section", window(app).environment(\.staticRender, true), tall: true)
    }

    @Test func testGroupWithOneListOffIsMixed() async throws {
        var lists = FirewallListsScenes.lists
        lists[1].on = false
        let (_, m, _) = await FirewallListsScenes.shown(FirewallListsScenes.state(lists))
        let w = try await host(FirewallView(model: m))
        defer { w.close() }
        try await waitFor("the list groups") { recorder.marks["fw-category:security"] != nil }
        #expect(recorder.marks["fw-category:security"] == "mixed", "one list off: mixed, not off")
        #expect(recorder.marks["fw-category-row:security"] == "Security|1 of 2 on|open")
        #expect(recorder.marks["fw-category:ads"] == "off")
        #expect(recorder.marks["fw-category:custom"] == "on")
        #expect(recorder.marks["fw-ask:cat:security"] == "off")
    }

    @Test func testAddListSheet() async throws {
        let (_, m, _) = await FirewallListsScenes.shown()
        let sheet = FirewallListSheet(model: m, path: "/Users/someone/Documents/blocked-sites.txt") {}
        let w = try await host(sheet)
        defer { w.close() }
        try await waitFor("the sheet") { recorder.marks["fw-add-list"] != nil }
        #expect(recorder.marks["fw-add-list"] == "blocked-sites|block|blocked-sites.txt",
                "the file's name is the default name; block is the default")
        #expect(recorder.frames["firewall-add-list-confirm"] != nil && recorder.frames["firewall-add-list-cancel"] != nil)
        try await snapshot("firewall-lists-02-add-sheet", ZStack { Backdrop(); FirewallListSheet(model: m, path: "/Users/someone/Documents/blocked-sites.txt") {} }
            .environment(\.renderNow, Recorded.now).environment(\.staticRender, true))
    }

    @Test func testLogSheetRowsAndFilter() async throws {
        let page = FwLogPage(requestID: "l", requests: [
            FirewallListsScenes.request(3, host: "bad.example", ip: "203.0.113.3", list: "malware"),
            FirewallListsScenes.request(2, host: nil, ip: "203.0.113.2", rule: "0123456789abcdef"),
            FirewallListsScenes.request(1, host: "gone.example", ip: "203.0.113.1", list: "u-ffffffffffff"),
        ], next: "c-1")
        let (_, m, e) = await FirewallListsScenes.shown(log: [page])
        let log = m.makeLog()
        await log.load()
        let w = try await host(FirewallLogSheet(log: log) {})
        defer { w.close() }
        try await waitFor("the rows") { recorder.marks["fw-log-rows"] != nil }
        #expect(recorder.marks["fw-log-rows"] == "3|2|1")
        #expect(recorder.marks["fw-log-row:3"]?.hasSuffix("|Malware") == true)
        #expect(recorder.marks["fw-log-row:2"]?.hasSuffix("|A rule that is gone") == true)
        #expect(recorder.marks["fw-log-row:1"]?.hasSuffix("|A removed list") == true)
        // The next page is read by itself; the script gives the same page again, which adds no row, so only the
        // button reads on.
        try await waitFor("the button") { recorder.marks["fw-log-more"] != nil }
        #expect(log.moreIdle && e.requestTypes.filter { $0 == "fw_log" }.count == 2)
        #expect(recorder.marks["fw-log-filter"] == "")
        let filters = try #require(recorder.marks["fw-log-filters"]).split(separator: "|").map(String.init)
        #expect(Array(filters.prefix(7)) == ["All", "Your rules", "Security", "Ads and trackers", "Content", "Geography", "Custom"])
        #expect(filters.contains("Work blocks"))
        #expect(e.requestTypes.contains("fw_log"))
        try await snapshot("firewall-lists-03-log", ZStack { Backdrop(); FirewallLogSheet(log: log) {} }
            .environment(\.renderNow, Recorded.now).environment(\.staticRender, true))
    }

    @Test func testLogSheetFailedPageShowsShowMore() async throws {
        let page = FwLogPage(requestID: "l", requests: [
            FirewallListsScenes.request(3, host: "bad.example", ip: "203.0.113.3", list: "malware"),
        ], next: "c-3")
        let (_, m, e) = await FirewallListsScenes.shown(log: [page])
        e.scriptEach("fw_log", [[.event(.fwLog(page))],
                                [.event(.error(ErrorEvent(requestID: "l", code: "fw-failed", message: "No answer.")))]])
        let log = m.makeLog()
        await log.load()
        let asked = e.requestTypes.filter { $0 == "fw_log" }.count
        let w = try await host(FirewallLogSheet(log: log) {})
        defer { w.close() }
        try await waitFor("the button") { recorder.marks["fw-log-more"] != nil }
        #expect(log.moreFailed && log.line == "No answer." && log.rows.count == 1)
        try await Task.sleep(for: .milliseconds(200))
        #expect(e.requestTypes.filter { $0 == "fw_log" }.count == asked + 1, "nothing is asked again by itself")
        // A filter change clears the failure.
        await log.setFilter("rules")
        #expect(!log.moreFailed)
    }

    @Test func testLogSheetEmpty() async throws {
        let (_, m, _) = await FirewallListsScenes.shown(log: [FwLogPage(requestID: "l", requests: [], next: "")])
        let log = m.makeLog()
        await log.load()
        let w = try await host(FirewallLogSheet(log: log) {})
        defer { w.close() }
        try await waitFor("the empty line") { recorder.marks["fw-log-empty"] != nil }
        #expect(recorder.marks["fw-log-empty"] == "Nothing was blocked yet.")
        #expect(recorder.marks["fw-log-more"] == nil)
        try await snapshot("firewall-lists-04-log-empty", ZStack { Backdrop(); FirewallLogSheet(log: log) {} }
            .environment(\.renderNow, Recorded.now).environment(\.staticRender, true))
    }

    @Test func testRemoveConfirmationWords() async throws {
        let (_, m, _) = await FirewallListsScenes.shown()
        let own = try #require(m.current?.lists.first { !$0.builtin })
        let w = try await host(FirewallRemoveListSheet(model: m, list: own) {})
        defer { w.close() }
        try await waitFor("the words") { recorder.marks["fw-remove-words"] != nil }
        let want = "\(FirewallText.removeTitle("Work blocks"))|\(FirewallText.removeText(count: 120, allows: false))"
        #expect(recorder.marks["fw-remove-words"] == want)
        #expect(want.contains("Work blocks") && want.contains("120"))
        #expect(recorder.frames["firewall-remove-list-confirm"] != nil && recorder.frames["firewall-remove-list-cancel"] != nil)
        #expect(recorder.marks["fw-error"] == nil, "a calm confirmation")
    }
}
