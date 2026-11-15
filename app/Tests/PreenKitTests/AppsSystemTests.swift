import Foundation
import Testing
@testable import PreenKit

// Files of apps under /Library: listed, never ticked, and worded with the
// command line's sentence. The items are shaped like the engine's.

private func systemItem(_ id: String, _ path: String, app: String, name: String, key: String,
                        leftover: Bool, by: String = "a support folder for all users") -> ItemBody {
    ItemBody(id: id, path: path, rule: leftover ? "apps.leftover" : "apps.part", module: "applications",
             group: leftover ? "leftovers" : "installed-apps", title: (path as NSString).lastPathComponent,
             risk: "never-auto", remove: "trash", sizeOnDisk: 4096, nominalSize: 4096,
             blocked: "needs-admin", blockedBy: by, appKey: key, app: app, appName: name, part: "system",
             match: leftover ? "" : "id")
}

private func bundleItem(_ key: String, _ name: String, _ id: String) -> ItemBody {
    ItemBody(id: "\(key)-bundle", path: "/Applications/\(name).app", rule: "apps.bundle", module: "applications",
             group: "installed-apps", title: "\(name).app", risk: "review", remove: "trash", sizeOnDisk: 1000,
             appKey: key, app: id, appName: name, part: "bundle", match: "bundle", appDefault: true)
}

@Suite struct AppsSystemTests {
    @Test func theWordsAreTheEnginesAndTheCommandLines() {
        let inApp = systemItem("s1", "/Library/Application Support/com.acme.foo", app: "com.acme.foo", name: "Acme Foo",
                               key: "k1", leftover: false)
        #expect(AppText.part("system") == "System file")
        #expect(AppText.remarks(inApp) == ["A support folder for all users"])
        #expect(AppText.reason("needs-admin", isBundle: false) == AppText.systemFileSentence)
        // The sentence is the command line's, word for word (core/cmd/preen/apps.go).
        #expect(AppText.systemFileSentence ==
                "This file is for all users of the Mac. It needs an administrator, so Preen only lists it. Preen's command line removes it, once its app is gone.")
    }

    @Test func aLeftoverShowsItsCommandsAndAnInstalledAppsFileShowsNone() {
        let daemon = systemItem("d", "/Library/LaunchDaemons/com.gone.tool.plist", app: "com.gone.tool", name: "com.gone.tool",
                                key: "", leftover: true, by: "a launch daemon")
        let support = systemItem("s", "/Library/Application Support/com.gone.tool", app: "com.gone.tool", name: "com.gone.tool",
                                 key: "", leftover: true)
        #expect(AppText.systemCommands(daemon) == [
            "sudo preen root stop-daemon com.gone.tool com.gone.tool",
            "sudo preen root remove-system-file com.gone.tool /Library/LaunchDaemons/com.gone.tool.plist",
        ])
        #expect(AppText.systemCommands(support) == [
            "sudo preen root remove-system-file com.gone.tool '/Library/Application Support/com.gone.tool'",
        ])
        #expect(AppText.systemNote(support).text == "Needs an administrator. Preen's command line removes it:")
        let inApp = systemItem("i", "/Library/LaunchDaemons/com.acme.foo.plist", app: "com.acme.foo", name: "Acme Foo",
                               key: "k1", leftover: false, by: "a launch daemon")
        #expect(AppText.systemCommands(inApp).isEmpty)
        #expect(AppText.systemNote(inApp).text.contains("goes after the app is uninstalled"))
        #expect(AppText.shellQuote("it's") == "'it'\\''s'")
        #expect(AppText.shellQuote("a b") == "'a b'")
        #expect(AppText.shellQuote("a$b") == "'a$b'")
        #expect(AppText.shellQuote("plain-1_2.x") == "plain-1_2.x")
    }

    @Test func aSystemFileSitsUnderItsAppAndCanNeverBeTicked() async {
        let items = [bundleItem("k1", "Acme Foo", "com.acme.foo"),
                     systemItem("s1", "/Library/PrivilegedHelperTools/com.acme.foo", app: "com.acme.foo", name: "Acme Foo",
                                key: "k1", leftover: false, by: "a privileged helper tool")]
        let rows = AppList.apps(from: items).rows
        #expect(rows.count == 1 && rows[0].parts.map(\.id) == ["s1"])
        let e = ScriptedEngine()
        e.script("scan", items.map { Step.event(.item(ItemEvent(requestID: "x", item: $0))) } + [
            .event(.scanDone(ScanDoneEvent(requestID: "x", session: "s", notes: [], groups: [],
                                           free: FreeBody(raw: 1, withPurgeable: 1)))),
        ])
        let m = await MainActor.run {
            ModuleModel(id: "applications", title: "Applications", summary: "s", groups: [], client: e, now: { Date() }, preferences: kitDevPrefs())
        }
        await m.scan()
        await MainActor.run {
            #expect(!m.canSelect(items[1]))
            m.toggle(items[1])
            #expect(m.selected.isEmpty)
            #expect(m.defaultParts(of: m.appRows[0]).isEmpty)
        }
    }

    @Test func theConfirmationCountsASystemFileAsStayingBehind() {
        let items = [bundleItem("k1", "Acme Foo", "com.acme.foo"),
                     ItemBody(id: "p1", path: "/Users/t/Library/Application Support/com.acme.foo", rule: "apps.part",
                              module: "applications", group: "installed-apps", risk: "review", remove: "trash",
                              sizeOnDisk: 10, appKey: "k1", app: "com.acme.foo", appName: "Acme Foo", part: "support",
                              match: "id", appDefault: true),
                     systemItem("s1", "/Library/LaunchDaemons/com.acme.foo.plist", app: "com.acme.foo", name: "Acme Foo",
                                key: "k1", leftover: false, by: "a launch daemon")]
        let pv = AppPlan.preview(items: items, requested: ["k1-bundle", "p1"], accepted: ["k1-bundle", "p1"],
                                 rejected: [], dryRun: true)
        #expect(pv.apps.count == 1)
        let app = pv.apps[0]
        #expect(app.mode == .uninstall && app.itemCount == 2)
        #expect(app.refused.map(\.id) == ["s1"])
        #expect(app.refused[0].reason == "needs-admin" && app.refused[0].text == AppText.systemFileSentence)
        #expect(app.notSelectedCount == 0)
    }
}
