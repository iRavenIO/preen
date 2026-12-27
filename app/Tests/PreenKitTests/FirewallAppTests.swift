import Foundation
import Testing
@testable import PreenKit

// Rules for one app: the choices of the Block sheet, the kinds of the Add Rule sheet, and the app read from a bundle.

struct FirewallAppTests {
    private let safari = FwApp(bundleID: "com.apple.Safari", name: "Safari")

    @Test func theChoicesForOneAppNameItAndLeaveOutTheCountry() {
        let group = NetGroup(key: "com.apple.Safari", name: "Safari", bundleID: "com.apple.Safari", rows: [])
        let line = NetLine(host: "www.example.org", ips: ["93.184.216.34"], country: "us", port: 443,
                           proto: "tcp", direction: "outgoing", count: 1)
        let all = FirewallMath.choices(for: line, in: group)
        #expect(FirewallMath.app(of: group) == safari)
        let only = FirewallMath.choices(all, only: safari)
        #expect(only.map(\.id) == ["host", "domain", "ip", "range"])
        #expect(only.allSatisfy { $0.rule.app == safari && $0.rule.action == "block" && $0.rule.direction == "out" })
        #expect(only.map(\.rule.value) == Array(all.map(\.rule.value).prefix(4)))
        #expect(all.allSatisfy { $0.rule.app == nil }, "the choices for every app stay as they are")
    }

    @Test func aGroupWithoutAUsableIdentifierHasNoApp() {
        for id in [nil, "", "with space", "naïve.app", String(repeating: "a", count: 256)] as [String?] {
            #expect(FirewallMath.app(of: NetGroup(key: "x", name: "sshd", bundleID: id, rows: [])) == nil)
        }
        #expect(FirewallMath.app(of: NetGroup(key: "x", name: "", bundleID: "com.a", rows: []))?.name == "com.a")
    }

    @Test func onlyWithARunningFilterAndTheFirewallOn() {
        func state(_ on: Bool, _ f: FwFilter?) -> FwState {
            var s = FwState(requestID: "x", enabled: on, active: on, rules: [], lists: [])
            s.filter = f
            return s
        }
        #expect(state(true, FwFilter(connected: true)).canLimitToApp)
        #expect(!state(false, FwFilter(connected: true)).canLimitToApp)
        #expect(!state(true, nil).canLimitToApp)
        for word in [FwFilter.Word.off, .fault, .noRules] {
            #expect(!state(true, FwFilter(connected: true, state: word)).canLimitToApp)
        }
    }

    @Test func theKindsForOneApp() {
        #expect(FirewallText.addKindsForApp.map(\.kind) == ["app", "domain", "host", "ip", "range", "port"])
    }

    @Test func anAllowNeedsATeamOrApple() {
        #expect(safari.canBeAllowed && FwApp(bundleID: "com.a", teamID: "ABCDE12345", name: "A").canBeAllowed)
        #expect(!FwApp(bundleID: "com.a", name: "A").canBeAllowed)
        #expect(!FwApp(bundleID: "com.a", teamID: "", name: "A").canBeAllowed)
        #expect(!FwApp(bundleID: "com.applet.x", name: "A").canBeAllowed)
    }

    @Test func readsAnAppFromItsBundle() throws {
        let dir = FileManager.default.temporaryDirectory.appendingPathComponent("preen-app-\(UUID().uuidString)")
        defer { try? FileManager.default.removeItem(at: dir) }
        func bundle(_ name: String, _ info: [String: Any]) throws -> String {
            let b = dir.appendingPathComponent("\(name).app")
            try FileManager.default.createDirectory(at: b.appendingPathComponent("Contents"), withIntermediateDirectories: true)
            try PropertyListSerialization.data(fromPropertyList: info, format: .xml, options: 0)
                .write(to: b.appendingPathComponent("Contents/Info.plist"))
            return b.path
        }
        let mail = try bundle("Mail", ["CFBundleIdentifier": "com.example.mail", "CFBundleName": "Example Mail"])
        #expect(FwApp.read(bundle: mail) == FwApp(bundleID: "com.example.mail", name: "Example Mail"))
        let plain = try bundle("Plain", ["CFBundleIdentifier": "com.example.plain"])
        #expect(FwApp.read(bundle: plain)?.name == "Plain")
        #expect(FwApp.read(bundle: try bundle("Bad", ["CFBundleIdentifier": "no good"])) == nil)
        #expect(FwApp.read(bundle: try bundle("None", ["CFBundleName": "None"])) == nil)
        #expect(FwApp.read(bundle: dir.appendingPathComponent("Missing.app").path) == nil)
    }
}
