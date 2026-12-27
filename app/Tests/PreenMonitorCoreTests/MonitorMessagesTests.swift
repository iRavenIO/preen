import Foundation
import Testing

@testable import PreenMonitorCore

private let id = FileIdentity(device: -5, inode: 18_446_744_073_709_551_615, size: 10, changeSeconds: 7, changeNanoseconds: 8)
private let identity = #""dev":-5,"ino":18446744073709551615,"size":10,"ctime_sec":7,"ctime_nsec":8"#

private func decode(_ text: String) -> HelperMessage? { HelperMessage.decode([UInt8](text.utf8)) }
private func text(_ r: MonitorRequest) -> String { String(decoding: r.encoded(), as: UTF8.self) }

@Suite struct MonitorMessagesTests {
    @Test func requests() {
        #expect(text(.hello(build: "12.1")) == #"{"build":"12.1","op":"monitor_hello","protocol":1}"#)
        #expect(text(.state(.needsAccess, gaps: 3)) == #"{"gaps":3,"op":"monitor_state","state":"needs-access"}"#)
        let fields = #""ctime_nsec":8,"ctime_sec":7,"dev":-5,"ino":18446744073709551615"#
        #expect(text(.check(path: "/a/b", file: id)) == "{\(fields),\"op\":\"monitor_check\",\"path\":\"/a/b\",\"size\":10}")
        #expect(
            text(.changed(path: "/a", file: id, program: false))
                == "{\(fields),\"op\":\"monitor_changed\",\"path\":\"/a\",\"size\":10}")
        #expect(text(.changed(path: "/a", file: nil, program: false)) == #"{"op":"monitor_changed","path":"/a"}"#)
        #expect(
            text(.changed(path: "/a", file: nil, program: true))
                == #"{"op":"monitor_changed","path":"/a","program":true}"#)
        #expect(
            text(.changed(path: "/a", file: id, program: true))
                == "{\(fields),\"op\":\"monitor_changed\",\"path\":\"/a\",\"program\":true,\"size\":10}")
        #expect(
            text(.started(path: "/a", file: id))
                == "{\(fields),\"op\":\"monitor_started\",\"path\":\"/a\",\"size\":10}")
        #expect(
            text(.stopped(path: "/a", file: id, what: .open, rule: .file))
                == "{\"by\":\"file\",\(fields),\"op\":\"monitor_stopped\",\"path\":\"/a\",\"size\":10,\"what\":\"open\"}")
    }

    // The field order is that of the Go structs.
    @Test func repliesAndPushes() {
        #expect(
            decode(#"{"type":"monitor_hello","protocol":1,"build":"9","team":"ABCDE12345","identifiers":["a","b"]}"#)
                == .hello(protocolVersion: 1, build: "9", team: "ABCDE12345", identifiers: ["a", "b"]))
        #expect(
            decode(#"{"type":"monitor_verdict","verdict":"malware","rules":"00000000000000ff","family":"X"}"#)
                == .verdict(.malware, rules: 255, family: "X"))
        #expect(
            decode(#"{"type":"monitor_verdict","verdict":"clean","rules":"ffffffffffffffff"}"#)
                == .verdict(.clean, rules: .max, family: nil))
        #expect(decode(#"{"type":"ok"}"#) == .ok)
        #expect(
            decode(#"{"type":"error","code":"replaced","message":"a newer monitor is connected"}"#)
                == .error(code: "replaced", message: "a newer monitor is connected"))
        let held = HeldFile(path: "/a", file: id, family: "F")
        #expect(
            decode(
                #"{"type":"monitor_table","rules":"0000000000000001","teams":{"T":"F"},"cdhashes":{"ab":"G"},"held":[{"path":"/a",\#(identity),"family":"F"}],"kept":[{\#(identity)}],"part":0,"last":true}"#
            )
                == .table(
                    TablePart(
                        rules: 1, teams: ["T": "F"], cdhashes: ["ab": "G"], held: [held], kept: [id], part: 0,
                        last: true)))
        #expect(decode(#"{"type":"monitor_hold","path":"/a",\#(identity),"family":"F"}"#) == .hold(held))
        #expect(decode(#"{"type":"monitor_release",\#(identity),"new":1}"#) == .release(id))
    }

    @Test func wrongOrMissingFieldsDropTheWholeMessage() {
        let table = #""type":"monitor_table","rules":"0000000000000001","teams":{},"cdhashes":{},"part":0"#
        let bad = [
            "", "{", "[]", #"{"type":"other"}"#,
            #"{"type":"monitor_hello","protocol":1,"build":"9","team":"","identifiers":["a"]}"#,
            #"{"type":"monitor_verdict","verdict":"clean","rules":"ff"}"#,
            #"{"type":"monitor_verdict","verdict":"clean","rules":"+000000000000001"}"#,
            #"{"type":"monitor_verdict","verdict":"fine","rules":"0000000000000001"}"#,
            #"{"type":"monitor_verdict","verdict":"malware","rules":"0000000000000001"}"#,
            #"{"type":"monitor_release","dev":1,"ino":2,"size":3,"ctime_sec":4}"#,
            #"{"type":"monitor_release","dev":1,"ino":-2,"size":3,"ctime_sec":4,"ctime_nsec":0}"#,
            #"{"type":"monitor_release","dev":"1","ino":2,"size":3,"ctime_sec":4,"ctime_nsec":0}"#,
            "{\(table),\"held\":[],\"kept\":[]}",
            "{\(table),\"held\":[],\"last\":true}",
            "{\(table),\"held\":[{\"path\":\"/a\",\(identity),\"family\":\"F\"},{\"path\":\"/b\"}],\"kept\":[],\"last\":true}",
        ]
        for message in bad { #expect(decode(message) == nil, "\(message)") }
    }

    @Test func moreThan64KiBIsDropped() {
        let pad = String(repeating: " ", count: monitorMaxMessage - 13)
        #expect(decode(#"{"type":"ok"}"# + pad) == .ok)
        #expect(decode(#"{"type":"ok"} "# + pad) == nil)
    }

    @Test func pathsThatAreNotSent() {
        #expect(MonitorRequest.canSend(path: "/" + String(repeating: "a", count: 1023)))
        #expect(!MonitorRequest.canSend(path: "/" + String(repeating: "a", count: 1024)))
        #expect(!MonitorRequest.canSend(path: "/a\0b"))
        #expect(!MonitorRequest.canSend(path: ""))
    }
}
