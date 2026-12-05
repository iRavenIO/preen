import Foundation
import Testing
@testable import PreenKit

private func list(_ id: String, _ category: String, on: Bool = true, available: Bool = true, name: String = "",
                  builtin: Bool = true, action: String = "block", domains: Int = 10) -> FwList {
    FwList(id: id, on: on, available: available, name: name, domains: domains, category: category, action: action,
           builtin: builtin)
}

private func state(_ lists: [FwList], kept: Int? = nil, skipped: Int? = nil) -> FwState {
    FwState(requestID: "x", enabled: true, active: true, lists: lists, kept: kept, skipped: skipped)
}

private func page(_ seqs: [Int], next: String = "") -> FwLogPage {
    FwLogPage(requestID: "x", requests: seqs.map {
        NetRequest(seq: $0, at: Date(timeIntervalSince1970: 1_800_000_000), ip: "203.0.113.\($0)", blocked: true)
    }, next: next)
}

/// Design section 17: the lists by category, own lists, export and the log, as the window reads and sends them.
@Suite @MainActor
struct FirewallListsTests {
    @Test func testFwListDecodesNewFieldsAndOldEngine() throws {
        let new = #"{"id":"u-0123456789ab","on":true,"available":true,"name":"Work","source":"","licence":"","domains":3,"version":1,"category":"custom","action":"allow","builtin":false,"default":true}"#
        let l = try JSONDecoder().decode(FwList.self, from: Data(new.utf8))
        #expect(l == FwList(id: "u-0123456789ab", on: true, available: true, name: "Work", domains: 3, category: "custom",
                            action: "allow", builtin: false, isDefault: true))
        #expect(l.allows)
        let old = try JSONDecoder().decode(FwList.self, from: Data(#"{"id":"malware","on":false}"#.utf8))
        #expect(old.category == "" && old.action == "block" && old.builtin && !old.isDefault && old.available)
        #expect(old == FwList(id: "malware", on: false))
    }

    @Test func testFwStateDecodesKeptSkipped() throws {
        let line = #"{"type":"fw_state","request_id":"i1","enabled":true,"engine":"pf","active":true,"rules":[],"lists":[],"cut":false,"truncated":false,"kept":2001,"skipped":1}"#
        guard case .fwState(let s) = try EngineEvent.decode(line: Data(line.utf8)) else { Issue.record("not fw_state"); return }
        #expect(s.kept == 2001 && s.skipped == 1)
        let plain = #"{"type":"fw_state","request_id":"7","enabled":false,"lists":[]}"#
        guard case .fwState(let p) = try EngineEvent.decode(line: Data(plain.utf8)) else { Issue.record("not fw_state"); return }
        #expect(p.kept == nil && p.skipped == nil)
    }

    @Test func testFwLogPageDecodes() throws {
        let line = #"{"type":"fw_log","request_id":"l1","requests":[{"seq":2,"at":1800000000,"ip":"8.8.4.4","port":443,"proto":"TCP","direction":"outgoing","bytes_in":0,"bytes_out":0,"blocked":true,"blocked_by":"malware","blocked_list":"malware","app":"com.apple.mail","name":"Mail"}],"next":"c-2"}"#
        let e = try EngineEvent.decode(line: Data(line.utf8))
        guard case .fwLog(let p) = e else { Issue.record("not fw_log: \(e)"); return }
        #expect(e.requestID == "l1" && e.isTerminal)
        #expect(p.next == "c-2")
        #expect(p.requests.count == 1)
        #expect(p.requests[0].blockedList == "malware" && p.requests[0].blockedRule == nil)
        #expect(p.requests[0].name == "Mail" && p.requests[0].app == "com.apple.mail")
        let x = try EngineEvent.decode(line: Data(#"{"type":"fw_exported","request_id":"e1","count":12}"#.utf8))
        guard case .fwExported(let ex) = x else { Issue.record("not fw_exported: \(x)"); return }
        #expect(ex.count == 12 && x.isTerminal)
    }

    @Test func testListRequestsEncodeFieldNames() throws {
        let cases: [(EngineRequest, String)] = [
            (.fwListImport(path: "/abs/file.txt", name: "Work", action: "block"),
             #"{"action":"block","name":"Work","path":"/abs/file.txt","request_id":"1","type":"fw_list_import"}"#),
            (.fwListRemove(id: "u-0123456789ab"), #"{"id":"u-0123456789ab","request_id":"1","type":"fw_list_remove"}"#),
            (.fwListExport(id: "malware", path: "/abs/Malware.hosts.txt"),
             #"{"id":"malware","path":"/abs/Malware.hosts.txt","request_id":"1","type":"fw_list_export"}"#),
            (.fwCategory(category: "content", on: true), #"{"category":"content","on":true,"request_id":"1","type":"fw_category"}"#),
            (.fwLog(filter: "", before: "", limit: 100), #"{"before":"","filter":"","limit":100,"request_id":"1","type":"fw_log"}"#),
            (.fwLog(filter: "list:u-0123456789ab", before: "c-9", limit: 900),
             #"{"before":"c-9","filter":"list:u-0123456789ab","limit":200,"request_id":"1","type":"fw_log"}"#),
        ]
        for (req, want) in cases {
            #expect(String(decoding: try req.encoded(id: "1"), as: UTF8.self) == want)
        }
    }

    @Test func testGroupsOrderAndEmptyCategories() {
        let lists = [list("trackers", "ads"), list("malware", "security"), list("u-1", "custom", builtin: false),
                     list("phishing", "security")]
        let g = FirewallLists.groups(of: lists)
        #expect(g.map(\.heading) == ["Security", "Ads and trackers", "Your lists"], "no content list: left out")
        #expect(g[0].lists.map(\.id) == ["malware", "phishing"], "the engine's order inside a group")
        let none = FirewallLists.groups(of: [list("malware", "security")])
        #expect(none.map(\.heading) == ["Security", "Your lists"], "Your lists is always there")
        #expect(none[1].lists.isEmpty)
        // An older engine: no category; the catalogue places the built-in ids.
        let old = FirewallLists.groups(of: [FwList(id: "trackers", on: true), FwList(id: "malware", on: false)])
        #expect(old.map(\.heading) == ["Security", "Ads and trackers", "Your lists"])
        let odd = FirewallLists.groups(of: [FwList(id: "later", on: true)])
        #expect(odd.last?.heading == "Other lists", "a list of no known category is never hidden")
    }

    @Test func testCategoryOnIgnoresUnavailable() {
        let g = FwListGroup(category: "content", heading: "Content",
                            lists: [list("social", "content", on: true), list("adult", "content", on: false, available: false)])
        #expect(FirewallLists.categoryOn(g))
        #expect(FirewallLists.categoryCount(g) == "1 of 1 on")
        var off = g
        off.lists[0].on = false
        #expect(!FirewallLists.categoryOn(off))
        let empty = FwListGroup(category: "content", heading: "Content", lists: [list("adult", "content", available: false)])
        #expect(!FirewallLists.categoryOn(empty), "nothing there: off")
    }

    @Test func testLogFiltersOrder() {
        let lists = [list("malware", "security"), list("u-b", "custom", name: "Zeta", builtin: false),
                     list("trackers", "ads"), list("u-a", "custom", name: "alpha", builtin: false)]
        let f = FirewallLists.logFilters(for: lists)
        #expect(f.map(\.id) == ["", "rules", "cat:security", "cat:ads", "cat:content", "cat:custom",
                                "list:malware", "list:trackers", "list:u-a", "list:u-b"])
        #expect(f.map(\.title).prefix(6) == ["All", "Your rules", "Security", "Ads and trackers", "Content", "Your lists"])
        #expect(f[8].title == "alpha" && f[6].title == "Known malware hosts")
    }

    @Test func testBlockedByTextListRuleFallback() {
        let lists = [list("malware", "security", name: "Malware")]
        let base = NetRequest(seq: 1, at: Date(), host: "bad.example", ip: "203.0.113.1", blocked: true,
                              blockedBy: "bad.example (malware)")
        var byList = base; byList.blockedList = "malware"
        #expect(FirewallLists.blockedByText(byList, lists: lists) == "by Malware")
        var byRule = base; byRule.blockedRule = "0123456789abcdef"; byRule.blockedList = ""
        #expect(FirewallLists.blockedByText(byRule, lists: lists) == "by rule 0123456789abcdef")
        #expect(FirewallLists.blockedByText(base, lists: lists) == "by bad.example (malware)")
        var nothing = base; nothing.blockedBy = nil
        #expect(FirewallLists.blockedByText(nothing, lists: lists) == nil)
    }

    @Test func testBlockedByTextRemovedList() {
        var r = NetRequest(seq: 1, at: Date(), ip: "203.0.113.1", blocked: true, blockedBy: "x")
        r.blockedList = "u-0123456789ab"
        #expect(FirewallLists.blockedByText(r, lists: [list("malware", "security")]) == "by a removed list")
    }

    @Test func testImportOutcomeTexts() async {
        #expect(FirewallText.added(kept: 2, skipped: 0) == "Added 2 names.")
        #expect(FirewallText.added(kept: 1, skipped: 1) == "Added 1 name. 1 line was skipped.")
        #expect(FirewallText.added(kept: 20, skipped: 3) == "Added 20 names. 3 lines were skipped.")
        let e = ScriptedEngine()
        e.script("fw_list", [.event(.fwState(state([])))])
        let own = list("u-0123456789ab", "custom", name: "Work", builtin: false, domains: 20)
        e.scriptEach("fw_list_import", [[.event(.fwState(state([own], kept: 20, skipped: 0)))],
                                        [.event(.fwState(state([own], kept: 20, skipped: 3)))]])
        let owner = FakeOwnerCheck(.approved)
        let m = FirewallModel(client: e, ownerCheck: owner, lists: true)
        await m.load()
        #expect(await m.importList(path: "/abs/a.txt", name: " Work ", action: "block") == .done)
        #expect(m.listsLine == "Added 20 names.")
        #expect(e.requests.last == .fwListImport(path: "/abs/a.txt", name: "Work", action: "block"))
        #expect(await m.importList(path: "/abs/a.txt", name: "Work", action: "allow") == .done)
        #expect(m.listsLine == "Added 20 names. 3 lines were skipped.")
        #expect(owner.reasons == [OwnerText.firewallListAdd, OwnerText.firewallListAdd])
        e.script("fw_list_import", [.fail(.engine(code: "bad-request", message: "the file holds no names"))])
        #expect(await m.importList(path: "/abs/b.txt", name: "B", action: "block") == .badRequest("the file holds no names"))
    }

    @Test func testLogModelDropsStaleAnswer() async {
        let e = ScriptedEngine()
        e.scriptEach("fw_log", [[.hold], [.event(.fwLog(page([7])))]])
        let log = FirewallLogModel(client: e, lists: [])
        let first = Task { await log.load() }
        while !e.requests.contains(.fwLog(filter: "", before: "", limit: FirewallLogModel.page)) { await Task.yield() }
        await log.setFilter("rules")
        #expect(log.rows.map(\.seq) == [7])
        e.releaseHeld(at: 0, events: [.fwLog(page([1, 2, 3]))])
        await first.value
        #expect(log.filter == "rules")
        #expect(log.rows.map(\.seq) == [7], "the answer for All came late and is dropped")
        #expect(log.phase == .ready)
    }

    @Test func testLogModelAppendsNextPage() async {
        let e = ScriptedEngine()
        e.scriptEach("fw_log", [[.event(.fwLog(page([9, 8], next: "c-8")))], [.event(.fwLog(page([7, 6])))]])
        let log = FirewallLogModel(client: e, lists: [], filter: "cat:security")
        await log.load()
        #expect(log.rows.map(\.seq) == [9, 8] && log.next == "c-8")
        await log.loadMore()
        #expect(log.rows.map(\.seq) == [9, 8, 7, 6])
        #expect(log.next == "")
        #expect(e.requests == [.fwLog(filter: "cat:security", before: "", limit: 100),
                               .fwLog(filter: "cat:security", before: "c-8", limit: 100)])
        await log.loadMore()
        #expect(e.requests.count == 2, "no next page: nothing asked")
    }

    @Test func testNoCapabilityHidesManaging() async throws {
        let e = ScriptedEngine()
        e.script("fw_list", [.event(.fwState(state([FwList(id: "malware", on: true)])))])
        let m = FirewallModel(client: e, ownerCheck: FakeOwnerCheck(.approved))
        await m.load()
        #expect(!m.hasLists)
        #expect(await m.setCategory("security", on: false) != .done)
        #expect(await m.removeList(id: "u-0123456789ab") != .done)
        #expect(e.requests == [.fwList], "nothing of the lists is sent")
    }
}
