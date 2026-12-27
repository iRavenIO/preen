import Foundation
import Testing
@testable import PreenKit

// The group "Leftover permissions" and "Command line tools" in the model: the new fields of the engine's
// `permissions` event (its recorded streams), what the model lists, and the words. The engine is a script.
// Nothing is reset: the model sends no request but the reading.

private func leftoverRoot(from file: String = #filePath) -> URL? {
    var dir = URL(fileURLWithPath: file).deletingLastPathComponent()
    for _ in 0..<10 {
        if FileManager.default.fileExists(atPath: dir.appendingPathComponent("core/serve/testdata/uninstall").path) { return dir }
        dir.deleteLastPathComponent()
    }
    return nil
}

private func leftoverFilled(_ line: String) -> String {
    var s = line
    s = s.replacingOccurrences(of: "\"$DATE\"", with: "\"2026-11-13T10:00:00Z\"")
    s = s.replacingOccurrences(of: "$HOME", with: "/Users/test")
    s = s.replacingOccurrences(of: "$SYS", with: "/Users/test/sys")
    s = s.replacingOccurrences(of: "$SNAP", with: "snap1")
    s = s.replacingOccurrences(of: "$APP[0]", with: "k1")
    return s
}

/// The `permissions` event of one recorded stream.
private func leftoverGolden(_ name: String) throws -> PermissionsEvent {
    let root = try #require(leftoverRoot(), "repo root not found")
    let text = try String(contentsOf: root.appendingPathComponent("core/serve/testdata/uninstall/\(name).out.jsonl"), encoding: .utf8)
    for line in text.split(separator: "\n") where !line.isEmpty && !line.hasPrefix("#") {
        if case .permissions(let p) = try EngineEvent.decode(line: Data(leftoverFilled(String(line)).utf8)) { return p }
    }
    throw EngineError.badEvent("no permissions event in \(name)")
}

private func leftoverRow(_ id: String, _ plain: String, client: String, kind: String = "bundle", tool: String = "", db: String = "person",
                         pane: String = "privacy", group: String? = nil, state: String = "allowed") -> PermRowBody {
    PermRowBody(id: id, service: "kTCCService" + plain, plain: plain, group: group ?? plain, state: state, client: client,
                clientKind: kind, section: "gone", appID: kind == "bundle" ? client : "", remove: "settings", pane: pane,
                tool: tool, db: db, readBy: "person")
}

@MainActor
private func leftoverModel(_ event: PermissionsEvent, enabled: Bool = true) async -> (PermissionsModel, ScriptedEngine) {
    let e = ScriptedEngine()
    e.script("permissions", [.event(.permissions(event))])
    let m = PermissionsModel(client: e)
    m.leftoversEnabled = enabled
    await m.refresh()
    return (m, e)
}

/// The ids of every row the model lists anywhere, in every list, sorted. A row shown twice appears twice.
@MainActor
private func shownIDs(_ m: PermissionsModel) -> [String] {
    (m.sections.flatMap(\.rows) + m.leftoverRows + m.toolRows + m.goneRows + m.untiedRows).map(\.id).sorted()
}

struct LeftoverDecodeTests {
    @Test func theNewFieldsOfTheRecordedEventAreRead() throws {
        let p = try leftoverGolden("permissions")
        let byID = Dictionary(p.rows.map { ($0.id, $0) }, uniquingKeysWith: { a, _ in a })
        #expect(p.leftovers == ["r5", "r6"] && p.tools == ["r7"] && p.leftoversReason == "" && p.leftoversUnknown.isEmpty)
        #expect(p.sources.first?.place == "container" && p.sources.first?.name == "tcc-person")
        #expect(byID["r1"]?.serviceKey == "Camera" && byID["r1"]?.db == "person" && byID["r1"]?.readBy == "person" && byID["r1"]?.clientKind == "bundle")
        #expect(byID["r4"]?.tool == "present" && byID["r4"]?.clientKind == "path")
        #expect(byID["r6"]?.tool == "missing" && byID["r7"]?.tool == "present" && byID["r6"]?.db == "system")
    }

    @Test func anUnreadableSourceAndItsLeftoverNoteAreRead() throws {
        let p = try leftoverGolden("permissions-unreadable")
        #expect(p.leftoversUnknown == ["tcc-person", "tcc-system"] && p.leftovers.isEmpty)
        #expect(p.sources.first?.detail == "Give Preen Full Disk Access to see them" && p.sources.first?.place == "container")
    }

    @Test func anOlderEngineWithNoneOfTheNewFieldsStillDecodes() throws {
        let line = #"{"apps":[],"by_service":[],"full_disk_access_needed":false,"gone":["r1"],"notes":[],"request_id":"2","rows":[{"client":"com.x.y","client_kind":"bundle","group":"Camera","id":"r1","plain":"Camera","remove":"settings","section":"gone","service":"kTCCServiceCamera","source":"tcc-person","state":"allowed"}],"snapshot":"s","sources":[{"name":"tcc-person","state":"ok"}],"taken":"t","type":"permissions","untied":[]}"#
        guard case .permissions(let p) = try EngineEvent.decode(line: Data(line.utf8)) else { Issue.record("no event"); return }
        #expect(p.leftovers.isEmpty && p.tools.isEmpty && p.leftoversReason == "" && p.leftoversUnknown.isEmpty)
        #expect(p.rows[0].tool == "" && p.rows[0].db == "" && p.rows[0].readBy == "" && p.rows[0].serviceKey == "" && p.rows[0].removeWhy == "")
        #expect(p.sources[0].place == "")
    }
}

@MainActor
struct LeftoverGroupTests {
    @Test func withTheCapabilityTheGroupsListTheirRowsAndTheOldListsLoseThem() async throws {
        let (m, e) = await leftoverModel(try leftoverGolden("permissions"))
        #expect(m.showsLeftovers)
        #expect(m.leftoverRows.map(\.id) == ["r5", "r6"] && m.toolRows.map(\.id) == ["r7"])
        #expect(m.goneRows.isEmpty && m.untiedRows.isEmpty, "a row is in one list: the leftover rows and the tools are not listed twice")
        #expect(m.leftoverSections.map(\.title) == ["Accessibility", "Camera"], "the permissions in the order of the list by permission")
        #expect(m.leftoverSections.map(\.rows.count) == [1, 1])
        #expect(e.requests.map(\.type) == ["permissions"], "no request but the reading: nothing is reset in this version")
    }

    @Test func withoutTheCapabilityThereIsNoGroupAndNothingChanges() async throws {
        let (m, _) = await leftoverModel(try leftoverGolden("permissions"), enabled: false)
        #expect(!m.showsLeftovers && m.leftoverRows.isEmpty && m.toolRows.isEmpty && m.leftoversReasonText == nil && m.leftoversUnknownLine == nil)
        #expect(m.goneRows.map(\.id) == ["r5"] && m.untiedRows.map(\.id) == ["r6", "r7"], "an older engine's lists are as before")
    }

    @Test func theCapabilityComesFromTheHello() async {
        for (caps, expected) in [([permissionsCapability, permissionsLeftoversCapability], true), ([permissionsCapability], false)] {
            let e = ScriptedEngine()
            e.helloResult = .success(HelloEvent(requestID: "h", protocolVersion: 1, version: "t",
                                                modules: [HelloModule(id: "applications", title: "Applications")], capabilities: caps))
            let app = AppModel(client: e)
            await app.start()
            #expect(app.permissions?.leftoversEnabled == expected)
        }
        #expect(permissionsLeftoversCapability == "permissions-leftovers")
    }

    @Test func theKindOfALeftoverDecidesWhatTheWindowOffers() {
        let m = PermissionsModel(client: ScriptedEngine())
        #expect(m.kind(of: leftoverRow("a", "Camera", client: "com.gone.app")) == .bundle)
        #expect(m.kind(of: leftoverRow("b", "Accessibility", client: "/usr/local/bin/x", kind: "path", tool: "missing")) == .tool)
        #expect(m.kind(of: leftoverRow("c", "Full disk access", client: "/opt/x/y", kind: "path", tool: "present")) == .tool, "present or missing, the same rule")
        #expect(m.kind(of: leftoverRow("d", "System extension", client: "com.gone.ext", db: "extensions", pane: "extensions")) == .systemExtension)
        #expect(m.kind(of: leftoverRow("e", "VPN", client: "com.gone.vpn", db: "vpn", pane: "vpn")) == .vpn)
    }

    @Test func anIncompleteIndexShowsItsReasonAndNoLeftoverRowsAndDropsNoRow() async {
        let ev = PermissionsEvent(requestID: "x", snapshot: "s", rows: [leftoverRow("r1", "Camera", client: "com.gone.app")], gone: ["r1"],
                                  leftovers: ["r1"], leftoversReason: "index-incomplete")
        let (m, _) = await leftoverModel(ev)
        #expect(m.showsLeftovers && m.leftoverRows.isEmpty && m.leftoverSections.isEmpty)
        #expect(m.goneRows.map(\.id) == ["r1"], "the row stays in the list it was in: with a reason nothing is dropped")
        #expect(shownIDs(m) == ["r1"])
        #expect(m.leftoversReasonText?.hasPrefix("Preen could not read the whole list of installed apps") == true)
        #expect(m.leftoversReasonText?.contains("index-incomplete") == false, "the code is never shown")
    }

    @Test func anUnreadableSourceSaysSoAndNeverReadsAsNothingFound() async throws {
        let (m, _) = await leftoverModel(try leftoverGolden("permissions-unreadable"))
        #expect(m.leftoverRows.isEmpty && m.showsLeftovers)
        #expect(m.leftoversUnknownLine == "These lists may be short. Preen could not read: Your privacy settings; The privacy settings of this Mac.")
        // The sources' own sentences are the ones shown, with the engine's wording first.
        #expect(m.unreadSources.map(PermissionsText.sourceLine) == [
            "Your privacy settings: Give Preen Full Disk Access to see them.",
            "The privacy settings of this Mac: Give Preen Full Disk Access to see them."])
    }

    @Test func aNewReasonIsWordedByTheEnginesDetailAndOtherwiseByTheTable() {
        let said = PermSourceBody(name: "tcc-person", state: "unknown", reason: "vault", detail: "The list is in a vault this Mac keeps.", place: "container")
        #expect(PermissionsText.sourceLine(said) == "Your privacy settings: The list is in a vault this Mac keeps.")
        #expect(PermissionsText.reason("vault") == "macOS keeps this list to itself on this version." && PermissionsText.reason("macos-refuses") == PermissionsText.reason("vault"))
        for r in ["not-found", "ambiguous", "vault", "macos-refuses", "other-device", "moved", "root-engine"] {
            let own = PermissionsText.sourceLine(PermSourceBody(name: "tcc-person", state: "unknown", reason: r))
            #expect(own.hasSuffix("."), "\(r): \(own)")
            if r != "moved" { #expect(!own.contains(r), "\(r): \(own)") }
            #expect(!own.hasSuffix(": Preen could not read it."), "\(r) has its own sentence")
        }
    }
}

struct LeftoverTextTests {
    @Test func aToolIsNamedByTheLastPartOfItsPathAndTheGuidanceIsExact() {
        #expect(PermissionsText.toolName("/usr/local/bin/mytool") == "mytool")
        #expect(PermissionsText.toolName("mytool") == "mytool")
        #expect(PermissionsText.toolGuidance(tool: "mytool", pane: "Full Disk Access")
                == "mytool is a command line tool, so macOS gives no way for Preen to remove it. Open Full Disk Access, select mytool in the list and press the minus button.")
        // A tool that is not on this Mac any more is not described as if it were.
        #expect(PermissionsText.toolGuidance(tool: "mytool", pane: "Full Disk Access", missing: true)
                == "mytool is no longer on this Mac, but macOS still lists it. macOS gives no way for Preen to remove it. Open Full Disk Access, select mytool in the list and press the minus button.")
        #expect(PermissionsText.bundleGuidance(pane: "Camera") == "The app is gone, but macOS still lists it. Open Camera in System Settings and switch it off.")
        #expect(!PermissionsText.bundleGuidance(pane: "Camera").contains("remove"), "no remove is promised: some panes have none")
    }

    @Test func theCountsAndTitlesAreThePlainWords() {
        #expect(PermissionsText.leftoversTitle == "Leftover permissions" && PermissionsText.toolsTitle == "Command line tools")
        #expect(PermissionsText.leftoversDetail == "Grants of apps and tools that are no longer on this Mac.")
        #expect(PermissionsText.grants(1) == "1 grant" && PermissionsText.grants(3) == "3 grants")
        #expect(PermissionsText.leftoversReason("something-new") == "Preen cannot list the leftover permissions now.")
        #expect(PermissionsText.extensionGuidance.contains("Delete Extension") && PermissionsText.vpnGuidance.contains("VPN"))
    }
}

@MainActor
struct LeftoverShownOnceTests {
    /// Foo is installed and holds Accessibility for a helper inside its bundle. The helper was deleted: a missing tool
    /// tied to an installed app by its path. The engine puts it in `leftovers`, and its section is `app`.
    private func tiedMissingTool() -> PermissionsEvent {
        var tied = leftoverRow("r2", "Accessibility", client: "/Applications/Foo.app/Contents/MacOS/oldhelper", kind: "path", tool: "missing",
                               pane: "accessibility")
        tied.section = "app"; tied.appKey = "k1"; tied.app = "Foo"; tied.appID = "com.example.foo"
        var own = leftoverRow("r1", "Accessibility", client: "com.example.foo", pane: "accessibility")
        own.section = "app"; own.appKey = "k1"; own.app = "Foo"
        return PermissionsEvent(requestID: "x", snapshot: "s", apps: [PermAppBody(appKey: "k1", name: "Foo", id: "com.example.foo", path: "/Applications/Foo.app")],
                                rows: [own, tied], byService: [PermGroupBody(group: "Accessibility", services: ["kTCCServiceAccessibility"], rows: ["r1", "r2"])],
                                leftovers: ["r2"])
    }

    @Test func aMissingToolInsideAnInstalledAppShowsOnceUnderLeftoversAndNotUnderTheApp() async {
        let (on, _) = await leftoverModel(tiedMissingTool())
        #expect(on.sections.flatMap(\.rows).map(\.id) == ["r1"], "under the permission only the app's own grant")
        #expect(on.leftoverRows.map(\.id) == ["r2"])
        #expect(shownIDs(on) == ["r1", "r2"], "every row once, none dropped")
        // Without the capability the engine's old lists are all there is: the row stays under the app.
        let (off, _) = await leftoverModel(tiedMissingTool(), enabled: false)
        #expect(off.sections.flatMap(\.rows).map(\.id) == ["r1", "r2"] && off.leftoverRows.isEmpty)
        #expect(shownIDs(off) == ["r1", "r2"])
    }

    @Test func everyRowOfTheRecordedEventsIsShownExactlyOnceWithAndWithoutTheCapability() async throws {
        for name in ["permissions", "permissions-unreadable", "permissions-errors", "permissions-reset"] {
            let ev = try leftoverGolden(name)
            // A row that no list by permission holds cannot be shown by this model: the event's own rows are the measure.
            let inGroups = Set(ev.byService.flatMap(\.rows))
            let expected = ev.rows.map(\.id).filter { inGroups.contains($0) || ev.gone.contains($0) || ev.untied.contains($0)
                                                        || ev.leftovers.contains($0) || ev.tools.contains($0) }.sorted()
            for enabled in [true, false] {
                let (m, _) = await leftoverModel(ev, enabled: enabled)
                #expect(shownIDs(m) == expected, "\(name), capability \(enabled)")
                #expect(Set(shownIDs(m)).count == shownIDs(m).count, "\(name): no row twice")
            }
        }
    }
}
