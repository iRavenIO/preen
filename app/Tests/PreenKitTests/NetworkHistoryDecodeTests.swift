import Foundation
import Testing
@testable import PreenKit

@Suite struct NetworkHistoryDecodeTests {
    @Test func decodesNetLive() throws {
        let line = #"""
        {"type":"net_live","request_id":"9","epoch":"e1","seq":42,"since":1764547200,"total_in":1000,"total_out":500,
         "recording":true,"sizes":true,"unreadable":2,
         "apps":[{"key":"com.apple.Safari","name":"Safari","bundle_id":"com.apple.Safari",
                  "path":"/Applications/Safari.app","last_at":1764600000,"requests":7,"bytes_in":900,"bytes_out":400,
                  "open":1,"recent":[{"seq":41,"at":1764600000,"host":"example.org","ip":"93.184.216.34","port":443,
                  "proto":"TCP","direction":"outgoing","country":"US","country_name":"United States",
                  "place":"Los Angeles","lon":-118.2,"lat":34.1,"bytes_in":900,"bytes_out":400}]},
                 {"key":"curl","name":"curl","last_at":1764590000,"requests":1,"bytes_in":100,"bytes_out":100,
                  "open":0,"recent":[]}],
         "events":[{"seq":42,"at":1764600001,"ended":1764600009,"ip":"1.1.1.1","port":53,"proto":"UDP",
                    "direction":"outgoing","bytes_in":-5,"bytes_out":3}]}
        """#.replacingOccurrences(of: "\n", with: "")
        let e = try EngineEvent.decode(line: Data(line.utf8))
        guard case .netLive(let live) = e else { Issue.record("not net_live: \(e)"); return }
        #expect(e.requestID == "9" && e.isTerminal)
        #expect(live.epoch == "e1" && live.seq == 42)
        #expect(live.since == Date(timeIntervalSince1970: 1_764_547_200))
        #expect(live.totalIn == 1000 && live.totalOut == 500 && live.total == 1500)
        #expect(live.recording && live.sizes && live.unreadable == 2)
        #expect(live.apps.map(\.key) == ["com.apple.Safari", "curl"])
        let safari = live.apps[0]
        #expect(safari.bundle == "com.apple.Safari" && safari.path == "/Applications/Safari.app")
        #expect(safari.requests == 7 && safari.bytes == 1300 && safari.open == 1)
        #expect(safari.lastAt == Date(timeIntervalSince1970: 1_764_600_000))
        #expect(safari.recent == [NetRequest(seq: 41, at: Date(timeIntervalSince1970: 1_764_600_000), host: "example.org",
                                             ip: "93.184.216.34", port: 443, proto: "TCP", direction: "outgoing",
                                             country: "US", countryName: "United States", place: "Los Angeles",
                                             lon: -118.2, lat: 34.1, bytesIn: 900, bytesOut: 400)])
        #expect(live.apps[1].bundle == nil && live.apps[1].path == nil && live.apps[1].recent.isEmpty)
        let ev = try #require(live.events.first)
        #expect(ev.ended == Date(timeIntervalSince1970: 1_764_600_009))
        #expect(ev.host == nil && ev.lon == nil && ev.country == nil)
        #expect(ev.bytesIn == 0 && ev.bytesOut == 3, "a size is never negative")

        // The fallbacks: an empty answer decodes.
        let empty = try EngineEvent.decode(line: Data(#"{"type":"net_live","request_id":"1"}"#.utf8))
        guard case .netLive(let none) = empty else { Issue.record("not net_live"); return }
        #expect(none.apps.isEmpty && none.events.isEmpty && none.since == nil && !none.recording && !none.sizes)
    }

    @Test func decodesNetHistory() throws {
        let line = #"""
        {"type":"net_history","request_id":"3","requests":[{"seq":9,"at":1764600000,"host":"a.example","ip":"8.8.8.8",
         "port":443,"proto":"TCP","direction":"outgoing","bytes_in":10,"bytes_out":20},
         {"seq":8,"at":1764590000,"ip":"8.8.4.4","port":443,"proto":"TCP","direction":"outgoing","bytes_in":1,
         "bytes_out":2}],"next":"c-8","dropped_before":1764000000}
        """#.replacingOccurrences(of: "\n", with: "")
        let e = try EngineEvent.decode(line: Data(line.utf8))
        guard case .netHistory(let h) = e else { Issue.record("not net_history: \(e)"); return }
        #expect(e.requestID == "3" && e.isTerminal)
        #expect(h.requests.map(\.seq) == [9, 8])
        #expect(h.next == "c-8")
        #expect(h.droppedBefore == Date(timeIntervalSince1970: 1_764_000_000))
        let end = try EngineEvent.decode(line: Data(#"{"type":"net_history","request_id":"4","requests":[]}"#.utf8))
        guard case .netHistory(let last) = end else { Issue.record("not net_history"); return }
        #expect(last.requests.isEmpty && last.next.isEmpty && last.droppedBefore == nil)
    }

    @Test func encodesTheThreeRequests() throws {
        func object(_ d: Data) throws -> NSDictionary {
            try #require(try JSONSerialization.jsonObject(with: d) as? NSDictionary)
        }
        let cases: [(EngineRequest, String, String)] = [
            (.netLive(after: 0), "1", #"{"type":"net_live","request_id":"1","after":0}"#),
            (.netLive(after: 57), "2", #"{"type":"net_live","request_id":"2","after":57}"#),
            (.netHistory(app: "com.apple.Safari", before: "", limit: 200), "3",
             #"{"type":"net_history","request_id":"3","app":"com.apple.Safari","before":"","limit":200}"#),
            (.netHistory(app: "curl", before: "c-8", limit: 500), "4",
             #"{"type":"net_history","request_id":"4","app":"curl","before":"c-8","limit":200}"#),
            (.netHistoryClear, "5", #"{"type":"net_history_clear","request_id":"5"}"#),
        ]
        for (req, id, want) in cases {
            let got = try req.encoded(id: id)
            #expect(try object(got) == object(Data(want.utf8)), "\(req): \(String(decoding: got, as: UTF8.self))")
        }
    }

    @Test func clientRefusesWithoutCapability() async throws {
        for caps in ["[]", #"["network"]"#, #"["network","network-history"]"#] {
            let log = #"printf '%s\n' "$line" >> "$0.log""#
            let live = #"printf '{"type":"net_live","request_id":"%s","epoch":"e","seq":0,"apps":[],"events":[]}\n' "$id""#
            let page = #"printf '{"type":"net_history","request_id":"%s","requests":[]}\n' "$id""#
            let arms = """
            hello) printf '{"type":"hello","request_id":"%s","protocol":1,"version":"fake","capabilities":\(caps)}\n' "$id"; \(log);;
            net_live) \(log); \(live);;
            net_history) \(log); \(page);;
            net_history_clear) \(log); \(live);;
            """
            let fake = try FakeEngine(arms: arms)
            defer { fake.cleanup() }
            let client = fake.client()
            try await hello(client)
            func refused(_ op: () async throws -> Void) async -> Bool {
                do { try await op(); return false } catch EngineError.engine(let code, _) { return code == "unsupported" } catch { return false }
            }
            let has = caps.contains("network-history")
            let r = [
                await refused { _ = try await client.netLive(after: 0) },
                await refused { _ = try await client.netHistory(app: "curl", before: "", limit: 200) },
                await refused { _ = try await client.netHistoryClear() },
            ]
            #expect(r.allSatisfy { $0 == !has }, "history requests with \(caps): \(r)")
            try await stop(client)
            let written = try String(contentsOf: fake.script.appendingPathExtension("log"), encoding: .utf8)
                .split(separator: "\n").map(String.init)
            let types = written.compactMap { l -> String? in
                guard let r = l.range(of: #""type":""#) else { return nil }
                return String(l[r.upperBound...].prefix { $0 != "\"" })
            }
            let want = ["hello"] + (has ? ["net_live", "net_history", "net_history_clear"] : [])
            #expect(types == want, "what reached the engine with \(caps): \(types)")
        }
    }
}
