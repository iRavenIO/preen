import Foundation
import Testing
@testable import PreenKit

@Suite struct FirewallDecodeTests {
    @Test func decodesFwState() throws {
        let line = #"""
        {"type":"fw_state","request_id":"7","enabled":true,"engine":"pf","active":false,
         "rules":[{"id":"0123456789abcdef","action":"block","kind":"app","value":"","direction":"out",
                   "app":{"bundle_id":"com.example.App","team_id":"ABCDE12345","name":"Example"},
                   "note":"mine","enforced":false,"reason":"Needs the network filter."},
                  {"id":"fedcba9876543210","action":"allow","kind":"country","value":"DE","direction":"both",
                   "enforced":true}],
         "lists":[{"id":"trackers","on":true},{"id":"malware","on":false}],
         "cut":true,"truncated":true,"error":"pfctl said no"}
        """#.replacingOccurrences(of: "\n", with: "")
        let e = try EngineEvent.decode(line: Data(line.utf8))
        guard case .fwState(let s) = e else { Issue.record("not fw_state: \(e)"); return }
        #expect(e.requestID == "7")
        #expect(e.isTerminal)
        #expect(s.enabled && !s.active && s.cut && s.truncated)
        #expect(s.engine == "pf")
        #expect(s.error == "pfctl said no")
        #expect(s.lists == [FwList(id: "trackers", on: true), FwList(id: "malware", on: false)])
        #expect(s.rules.count == 2)
        #expect(s.rules[0].app == FwApp(bundleID: "com.example.App", teamID: "ABCDE12345", name: "Example"))
        #expect(s.rules[0].note == "mine")
        #expect(!s.rules[0].enforced)
        #expect(s.rules[0].reason == "Needs the network filter.")
        #expect(s.rules[1].action == "allow" && s.rules[1].kind == "country" && s.rules[1].value == "DE")
        #expect(s.rules[1].app == nil && s.rules[1].reason == nil && s.rules[1].enforced)
    }

    @Test func encodesTheFourRequests() throws {
        func object(_ d: Data) throws -> NSDictionary {
            try #require(try JSONSerialization.jsonObject(with: d) as? NSDictionary)
        }
        let cases: [(EngineRequest, String, String)] = [
            (.fwList, "1", #"{"type":"fw_list","request_id":"1"}"#),
            (.fwChange(change: "add", rule: FwNewRule(kind: "domain", value: "example.org"), ruleID: nil), "2",
             #"{"type":"fw_change","request_id":"2","change":"add","rule":{"action":"block","kind":"domain","value":"example.org","direction":"out"}}"#),
            (.fwChange(change: "remove", rule: nil, ruleID: "0123456789abcdef"), "3",
             #"{"type":"fw_change","request_id":"3","change":"remove","rule_id":"0123456789abcdef"}"#),
            (.fwEnable(on: true), "4", #"{"type":"fw_enable","request_id":"4","on":true}"#),
            (.fwLists(list: "trackers", on: true), "5", #"{"type":"fw_lists","request_id":"5","list":"trackers","on":true}"#),
        ]
        for (req, id, want) in cases {
            let got = try req.encoded(id: id)
            #expect(try object(got) == object(Data(want.utf8)), "\(req): \(String(decoding: got, as: UTF8.self))")
        }
    }
}
