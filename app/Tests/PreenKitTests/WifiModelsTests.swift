import Foundation
import Testing
@testable import PreenKit

// The lines of the remembered Wi-Fi networks.

struct WifiModelsTests {
    private func list(_ rows: String) throws -> WifiList {
        let line = #"{"type":"wifi_list","request_id":"1","device":"en1","note":"","networks":["# + rows + "]}"
        guard case .wifiList(let l) = try EngineEvent.decode(line: Data(line.utf8)) else { throw CancellationError() }
        return l
    }
    private func row(_ id: String, _ name: String = "Cafe", selectable: Bool = true, current: String = "no") -> String {
        #"{"id":"\#(id)","name":"\#(name)","selectable":\#(selectable),"reason":"","current":"\#(current)"}"#
    }

    @Test func aListDecodes() throws {
        let l = try list(row("a", " Cafe ") + "," + row("b", current: "unknown"))
        #expect(l.networks.map(\.id) == ["a", "b"] && l.networks[0].name == " Cafe ")
        #expect(l.networks[1].current == .unknown && l.networks[1].selectable)
    }

    @Test func theNetworkInUseIsNeverSelectable() throws {
        #expect(try list(row("a", selectable: true, current: "yes")).networks[0].selectable == false)
    }

    @Test func aListThatIsNotOneIsRefused() {
        #expect(throws: (any Error).self) { try list(row("a") + "," + row("a")) }
        #expect(throws: (any Error).self) { try list(row("")) }
        #expect(throws: (any Error).self) { try list(row("a", current: "maybe")) }
        #expect(throws: (any Error).self) { try list(row("a", String(repeating: "x", count: 5000))) }
        #expect(throws: (any Error).self) { try list((0...1000).map { row("i\($0)") }.joined(separator: ",")) }
    }

    @Test func forgettingSendsIdsOnly() throws {
        let line = try EngineRequest.wifiForget(ids: ["w1", "w2"]).encoded(id: "7")
        let o = try #require(JSONSerialization.jsonObject(with: line) as? [String: Any])
        #expect(o["type"] as? String == "wifi_forget" && o["items"] as? [String] == ["w1", "w2"] && o.count == 3)
    }

    @Test func anAnswerDecodesAndAnUnknownStateIsRefused() throws {
        func line(_ state: String) -> Data {
            Data(#"{"type":"wifi_forget_done","request_id":"2","results":[{"id":"a","name":"Cafe","state":"\#(state)","message":""}]}"#.utf8)
        }
        guard case .wifiForgetDone(let d) = try EngineEvent.decode(line: line("still_there")) else { Issue.record("no answer"); return }
        #expect(d.results.first?.state == .stillThere)
        #expect(throws: (any Error).self) { try EngineEvent.decode(line: line("maybe")) }
    }
}
