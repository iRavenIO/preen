import AppKit
import Foundation
import SwiftUI
import Testing
@testable import PreenKit
@testable import PreenUI

/// The names sheet of a list, the Ask items and the Ask confirmation. The engine is a script:
/// nothing is read or changed on the Mac, and pf is never touched.
@Suite(.serialized) @MainActor
struct FirewallAskScreenTests {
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

    private var malware: FwList { FirewallListsScenes.lists[0] }

    /// The lists of the scenes with one Content list that is on, and one lasting allow rule for a name.
    private func state() -> FwState {
        let lists = FirewallListsScenes.lists + [
            FwList(id: "gambling", on: true, available: true, name: "Gambling", domains: 2_000, category: "content"),
        ]
        let rules = [FwRule(id: "r1", action: "allow", kind: "domain", value: "b.example", note: "Allowed from the list Malware"),
                     FwRule(id: "r2", kind: "domain", value: "x.example")]
        return FwState(requestID: "x", enabled: true, active: true, rules: rules, lists: lists)
    }

    private func names(count: Int, matched: Int, offset: Int = 0, names: [String]) -> ScreenEngine.Step {
        .event(.fwListFound(FwListFound(requestID: "s", list: "malware", count: count, matched: matched, offset: offset,
                                        names: names)))
    }

    @Test func testNamesSheetWithResults() async throws {
        let (_, m, e) = await FirewallListsScenes.shown(state())
        e.script("fw_list_search", [names(count: 12_400, matched: 3,
                                          names: ["a.example", "b.example", "c.example"])])
        let w = try await host(FirewallNamesSheet(model: m, list: malware) {}, size: NSSize(width: 1000, height: 600))
        defer { w.close() }
        try await waitFor("the names") { recorder.marks["fw-names-rows"] == "a.example|b.example|c.example" }
        #expect(recorder.marks["fw-names-sheet"] == "Malware|12,400 names|", "no limit is named")
        #expect(recorder.marks["fw-name-row:a.example"] == "block:on|ask:off", "Security does not ask by default")
        #expect(recorder.marks["fw-name-row:b.example"] == "block:off|ask:off", "a lasting allow rule")
        #expect(recorder.frames["fw-names-search"] != nil && recorder.frames["fw-names-done"] != nil)
        if let done = recorder.frames["fw-names-done"] { #expect(done.maxY <= 600, "the sheet fits the smallest window") }
        #expect(e.requestTypes.filter { $0 == "fw_list_search" }.count == 1, "one search on open")
        #expect(!e.requestTypes.contains("fw_change"), "opening the sheet changes nothing")
    }

    @Test func testNamesSheetWithNoMatch() async throws {
        let (_, m, e) = await FirewallListsScenes.shown(state())
        e.script("fw_list_search", [names(count: 12_400, matched: 0, names: [])])
        let w = try await host(FirewallNamesSheet(model: m, list: malware, query: "zzz") {},
                               size: NSSize(width: 1000, height: 600))
        defer { w.close() }
        try await waitFor("the answer") { recorder.marks["fw-names-sheet"]?.hasSuffix("No name matches.") == true }
        #expect(recorder.marks["fw-names-sheet"] == "Malware|12,400 names|No name matches.")
        #expect(recorder.marks["fw-names-rows"] == "")
    }

    @Test func testNamesSheetWithMoreThanTwoHundred() async throws {
        let (_, m, e) = await FirewallListsScenes.shown(state())
        let many = (0..<200).map { "n\($0).example" }
        e.script("fw_list_search", [names(count: 12_400, matched: 450, names: many)])
        let w = try await host(FirewallNamesSheet(model: m, list: malware, query: "example") {},
                               size: NSSize(width: 1000, height: 600))
        defer { w.close() }
        try await waitFor("the answer") { recorder.marks["fw-names-sheet"]?.contains("450") == true }
        #expect(recorder.marks["fw-names-sheet"] == "Malware|12,400 names|450 matches.")
        #expect(recorder.marks["fw-names-rows"]?.split(separator: "|").count == 200)
        #expect(FirewallText.namesResult(query: "a", count: 9, matched: 1) == "1 match.")
        #expect(FirewallText.namesResult(query: "", count: 150, matched: 150) == nil)
        #expect(FirewallText.namesResult(query: "", count: 12_400, matched: 12_400) == nil)
        #expect(FirewallText.namesResult(query: "a", count: 9, matched: 0) == "No name matches.")
        #expect(FirewallText.namesResult(query: "a", count: 12_400, matched: 4_500) == "4,500 matches.")
    }

    @Test func testNamesSheetReadingFirst() async throws {
        let (_, m, e) = await FirewallListsScenes.shown(state())
        e.script("fw_list_search", [.hold])
        let w = try await host(FirewallNamesSheet(model: m, list: malware) {}, size: NSSize(width: 1000, height: 600))
        defer { w.close(); e.finishHeld() }
        try await waitFor("the loading state") { recorder.marks["list-loading"] != nil }
        #expect(recorder.marks["list-loading"] == "Reading the names…")
        #expect(recorder.marks["fw-names-rows"] == nil, "no empty rows while the first page is read")
    }

    @Test func testNamesSheetLoadsNextPageAtLastRow() async throws {
        let (_, m, e) = await FirewallListsScenes.shown(state())
        e.scriptEach("fw_list_search", [
            [names(count: 12_400, matched: 5, names: ["a.example", "b.example", "c.example"])],
            [names(count: 12_400, matched: 5, offset: 3, names: ["d.example", "e.example"])],
        ])
        let w = try await host(FirewallNamesSheet(model: m, list: malware) {}, size: NSSize(width: 1000, height: 600))
        defer { w.close() }
        try await waitFor("the second page") { recorder.marks["fw-names-rows"]?.hasSuffix("e.example") == true }
        #expect(recorder.marks["fw-names-rows"] == "a.example|b.example|c.example|d.example|e.example")
        #expect(e.requestTypes.filter { $0 == "fw_list_search" }.count == 2, "no page past the end")
        #expect(recorder.marks["fw-names-more"] == nil && recorder.marks["fw-names-cap"] == nil)
    }

    @Test func testNamesSheetFailedPageShowsShowMore() async throws {
        let (_, m, e) = await FirewallListsScenes.shown(state())
        e.scriptEach("fw_list_search", [
            [names(count: 12_400, matched: 5, names: ["a.example", "b.example", "c.example"])],
            [.event(.error(ErrorEvent(requestID: "s", code: "fw-failed", message: "The firewall did not answer.")))],
        ])
        let w = try await host(FirewallNamesSheet(model: m, list: malware) {}, size: NSSize(width: 1000, height: 600))
        defer { w.close() }
        try await waitFor("the failed page") { recorder.marks["fw-names-more"] != nil }
        #expect(recorder.marks["fw-names-more-failed"] == "The firewall did not answer.")
        #expect(recorder.marks["fw-names-rows"] == "a.example|b.example|c.example", "the rows stay")
        try await Task.sleep(for: .milliseconds(200))
        #expect(e.requestTypes.filter { $0 == "fw_list_search" }.count == 2, "nothing is asked again by itself")
    }

    @Test func testAskWarningWords() async throws {
        let (_, m, _) = await FirewallListsScenes.shown(state())
        let cases: [(FirewallAskRequest, String)] = [
            (FirewallAskRequest(key: "cat:security", name: "Security", category: "security"),
             "Ask to allow Security?|These lists hold sites that can harm this Mac or steal passwords. With this on, "
                + "Preen asks when one is blocked and offers to allow it for a while. An allow still needs Touch ID or "
                + "your password."),
            (FirewallAskRequest(key: "list:trackers", name: "Trackers", category: "ads"),
             "Ask to allow Trackers?|These lists hold advertisers and trackers. One page can call many of them, so "
                + "Preen may ask often. An allow still needs Touch ID or your password."),
            (FirewallAskRequest(key: "rule:r2", name: "x.example", category: "custom"),
             "Ask to allow x.example?|With this on, Preen asks when one of these is blocked and offers to allow it "
                + "for a while. An allow still needs Touch ID or your password."),
        ]
        for (req, want) in cases {
            recorder.marks["fw-ask-warning"] = nil
            let w = try await host(FirewallAskSheet(model: m, request: req) {}, size: NSSize(width: 800, height: 600))
            try await waitFor("the warning") { recorder.marks["fw-ask-warning"] != nil }
            #expect(recorder.marks["fw-ask-warning"] == want)
            #expect(recorder.frames["fw-ask-cancel"] != nil && recorder.frames["fw-ask-confirm"] != nil)
            w.close()
        }
        #expect(m.preferences.firewallAsk == FirewallAskSettings(), "showing the warning sets nothing")
    }

    @Test func testAllowRowsSayAllow() async throws {
        let allowList = FwList(id: "u-0123456789ac", on: true, available: true, name: "Safe names", domains: 5,
                               category: "custom", action: "allow", builtin: false)
        let base = state()
        let st = FwState(requestID: "x", enabled: true, active: true, rules: base.rules, lists: base.lists + [allowList])
        let e = ScreenEngine()
        e.script("fw_list", [.event(.fwState(st))])
        let m = FirewallModel(client: e, ownerCheck: UIOwnerCheck(), lists: true, places: true)
        await m.load()
        for c in ["security", "ads", "content", "custom"] where !m.isOpen(c) { m.toggleOpen(c) }
        let w = try await host(FirewallView(model: m), size: NSSize(width: 1000, height: 1800))
        defer { w.close() }
        try await waitFor("the rows") { recorder.frames["firewall-rule:r1"] != nil }
        #expect(recorder.frames["firewall-switch:Allow b.example"] != nil, "an allow rule says Allow")
        #expect(recorder.frames["firewall-switch:Block x.example"] != nil, "a block rule says Block")
        #expect(recorder.frames["firewall-switch:Block b.example"] == nil)
        #expect(recorder.frames["firewall-switch:Allow Safe names"] != nil, "an allow list says Allow")
        #expect(recorder.frames["firewall-switch:Block Safe names"] == nil)
        #expect(recorder.frames["firewall-switch:Block Malware"] != nil, "a block list says Block")
    }

    @Test func testAskSwitchesOnRows() async throws {
        let (_, m, _) = await FirewallListsScenes.shown(state())
        for c in ["security", "ads", "content", "custom"] where !m.isOpen(c) { m.toggleOpen(c) }
        m.setAsk(FirewallAsk.ruleKey("r2"), on: true)
        let w = try await host(FirewallView(model: m), size: NSSize(width: 1000, height: 1600))
        defer { w.close() }
        try await waitFor("the rows") { recorder.marks["fw-list-row:gambling"] != nil }
        #expect(recorder.marks["fw-ask:list:gambling"] == "on", "Content asks by default")
        #expect(recorder.marks["fw-ask:cat:content"] == "on")
        #expect(recorder.marks["fw-ask:list:malware"] == "off")
        #expect(recorder.marks["fw-ask:cat:security"] == "off")
        #expect(recorder.marks["fw-ask:rule:r2"] == "on")
        #expect(recorder.marks["fw-ask:rule:r1"] == "none", "an allow rule offers no Ask")
        #expect(recorder.marks["fw-ask:cat:custom"] == "mixed", "the rule asks, the own list does not")
        #expect(recorder.marks["fw-ask:list:adult"] == "none", "a list with no data offers no Ask")
        #expect(!recorder.marks.keys.contains { $0.hasPrefix("fw-asks:") }, "no quiet word \"asks\"")
        #expect(recorder.frames["firewall-switch:Ask to allow Malware"] != nil)
        #expect(recorder.frames["firewall-switch:Ask to allow Security"] != nil)
        #expect(recorder.frames["firewall-category-menu:security"] == nil, "the group has no Ask menu")
        #expect(recorder.frames["firewall-rule-menu:r2"] == nil, "the rule has no Ask menu")
        #expect(recorder.frames["firewall-list-name:malware"] != nil, "the list's name opens its names")
        #expect(recorder.frames["firewall-list-name:adult"] == nil, "a list with no data offers no names")
    }

    @Test func askingForAGroupSetsTheCategory() async throws {
        let (_, m, _) = await FirewallListsScenes.shown(state())
        m.setAsk(FirewallAsk.listKey("gambling"), on: false)
        m.setAsk(FirewallAsk.nameKey("a.example"), on: false)
        let w = try await host(FirewallView(model: m), size: NSSize(width: 1000, height: 1600))
        defer { w.close() }
        try await waitFor("the content group") { recorder.marks["fw-ask:cat:content"] != nil }
        #expect(recorder.marks["fw-ask:cat:content"] == "off", "the one list that asks turned it off")
        // Content needs no warning: writes the category and drops the list's own choice.
        m.setGroupAsk(category: "content", on: true)
        try await waitFor("the group on") { recorder.marks["fw-ask:cat:content"] == "on" }
        let s = m.preferences.firewallAsk
        #expect(s.ask["list:gambling"] == nil && s.ask["cat:content"] == true)
        #expect(s.ask["name:a.example"] == false, "a name keeps its choice")
        // The warning sheet's Turn On writes a category key, which sets the whole group too.
        m.setAsk(FirewallAsk.ruleKey("r2"), on: true)
        m.setAsk(FirewallAsk.categoryKey("custom"), on: false)
        #expect(m.preferences.firewallAsk.ask["rule:r2"] == nil)
    }
}
