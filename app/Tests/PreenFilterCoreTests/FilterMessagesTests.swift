import Testing

@testable import PreenFilterCore

private func decode(_ text: String) -> FilterHelperMessage? { .decode([UInt8](text.utf8)) }
private func text(_ r: FilterRequest) -> String { String(decoding: r.encoded(), as: UTF8.self) }

private let good = [
    #"{"type":"filter_hello","team":"ABCDE12345","identifiers":["a.b"]}"#,
    #"{"type":"filter_rules","generation":1,"part":0,"last":true,"strict":false,"ask":true,"rules":[{"id":"0000000000000001","action":"block","kind":"app","value":"","direction":"both","bundle_id":"a.b","team":"ABCDE12345"}]}"#,
    #"{"type":"filter_present","present":true}"#,
    #"{"type":"filter_answer","question":3,"answer":"block"}"#,
    #"{"type":"filter_records_ok","batch":2}"#,
    #"{"type":"error","code":"replaced","message":"a newer filter is connected"}"#,
]

@Suite struct FilterMessagesTests {
    @Test func requests() {
        #expect(text(.hello(build: "12")) == #"{"build":"12","op":"filter_hello","protocol":1}"#)
        #expect(text(.state(.on, rules: 7)) == #"{"op":"filter_state","rules":7,"state":"on"}"#)
        #expect(text(.askEnd(4)) == #"{"op":"filter_ask_end","question":4}"#)
        let q = Question(
            id: 1, name: "Bad\u{202E}name\n", bundleID: "a b", team: nil, host: "ex\u{200B}ample.com",
            address: [1, 2, 3, 4], port: 443, canAlways: false, way: .inbound)
        #expect(
            text(.ask(q))
                == #"{"address":"1.2.3.4","can_always":false,"direction":"in","host":"example.com","name":"Badname","op":"filter_ask","port":443,"question":1}"#
        )
        let record = FlowRecord(flow(), blocked: true, by: "answer", time: 5)
        #expect(
            text(.records(RecordBatch(id: 2, records: [record], dropped: 3)))
                == #"{"batch":2,"dropped":3,"op":"filter_records","records":[{"address":"93.184.216.34","blocked":true,"bundle_id":"com.example.app","by":"answer","bytes_in":0,"bytes_out":0,"direction":"out","name":"Example","port":443,"proto":"tcp","team":"ABCDE12345","time":5}]}"#
        )
    }

    @Test func longNames() {
        #expect(cleanText(String(repeating: "é", count: 200), max: 255).utf8.count == 254)
        var code = app()
        code.name = "\u{2066}\u{0000}"
        #expect(shownName(code) == "com.example.app")
    }

    @Test func accepted() {
        for message in good { #expect(decode(message) != nil, "\(message)") }
        #expect(decode(good[0]) == .hello(OwnCode(team: "ABCDE12345", identifiers: ["a.b"])))
        #expect(decode(good[3]) == .answer(question: 3, allow: false))
        #expect(decode(#"{"type":"error","code":"a","message":"😀 \u00e9"}"#) == .error(code: "a", message: "😀 é", question: nil))
        #expect(
            decode(#"{"type":"error","code":"busy","message":"m","question":7}"#)
                == .error(code: "busy", message: "m", question: 7))
        #expect(decode(#"{"type":"error","code":"busy","message":"m","question":"7"}"#) == nil)
    }

    @Test func refused() {
        for message in good {
            let tail = String(message.dropFirst())
            #expect(decode(#"{"extra":1,"# + tail) == nil, "unknown field \(message)")
            #expect(decode(#"{"type":"error","# + tail) == nil, "key twice \(message)")
            #expect(decode(message + "x") == nil)
            #expect(decode(String(message.dropLast())) == nil)
            #expect(decode(message + String(repeating: " ", count: filterMaxMessage)) == nil, "too long")
        }
        let wrong: [(Int, String, String)] = [
            (0, "ABCDE12345", "abc"), (0, #"["a.b"]"#, "[]"), (0, #"["a.b"]"#, #"["a b"]"#), (0, #"["a.b"]"#, "[1]"),
            (1, #""generation":1"#, #""generation":0"#), (1, #""generation":1"#, #""generation":"1""#),
            (1, #""part":0"#, #""part":-1"#), (1, #""part":0"#, #""part":0.5"#), (1, #""part":0"#, #""part":00"#),
            (1, #""last":true"#, #""last":1"#), (1, #""strict":false,"#, ""), (1, #""action":"block""#, #""action":"drop""#),
            (1, #""kind":"app""#, #""kind":"domain""#), (1, #""value":"","#, ""), (1, #""team":"ABCDE12345""#, #""team":null"#),
            (1, #""team":"ABCDE12345""#, #""note":"x""#), (1, #""direction":"both""#, #""direction":"up""#),
            (1, #""id":"0000000000000001""#, #""id":"0000000000000001","id":"0000000000000002""#),
            (2, "true", #""true""#), (3, "3", "true"), (3, "block", "always"), (4, "2", "[2]"),
            (5, "replaced", String(repeating: "a", count: 65)), (5, "newer", #"\u202e"#), (5, "newer", #"\ud800"#),
            (5, "error", "monitor_ok"),
        ]
        for (i, from, to) in wrong {
            let message = good[i].replacingOccurrences(of: from, with: to)
            #expect(message != good[i])
            #expect(decode(message) == nil, "\(message)")
        }
        for message in ["", "[]", "{}", #"{"type":1}"#, String(repeating: "[", count: 60000)] {
            #expect(decode(message) == nil)
        }
    }
}
