import Foundation
import Testing
@testable import PreenKit

private let t0 = Date(timeIntervalSince1970: 1_764_600_000)

private func app(_ key: String, bundle: String? = nil, path: String? = nil, blocked: Int = 0) -> NetLiveApp {
    var a = NetLiveApp(key: key, name: key, bundleID: bundle, path: path, lastAt: t0, requests: 1, recent: [])
    a.blocked = blocked
    return a
}

/// A firewall whose state is read, with no rules.
@MainActor
private func readFirewall() async -> FirewallModel {
    let e = ScriptedEngine()
    e.script("fw_list", [.event(.fwState(FwState(requestID: "x", enabled: true, active: true, rules: [], lists: [])))])
    let fw = FirewallModel(client: e, ownerCheck: FakeOwnerCheck(.approved))
    await fw.load()
    return fw
}

private let safari = app("com.apple.Safari", bundle: "com.apple.Safari", path: "/Applications/Safari.app")
private let chat = app("com.example.Chat", bundle: "com.example.Chat", path: "/Applications/Chat.app")
private let curl = app("curl", path: "/usr/bin/curl")
private let tool = app("tool", path: "/usr/local/bin/tool", blocked: 3)

@MainActor
@Suite struct NetworkListTests {
    @Test func listShowsOnlySwitchableAppsAtFirst() async {
        let fw = await readFirewall()
        let apps = [safari, curl, chat]
        #expect(NetworkModel.listed(apps: apps, firewall: fw, showAll: false).map(\.key) == [safari.key, chat.key])
        #expect(NetworkModel.hiddenCount(apps: apps, firewall: fw, showAll: false) == 1)
        #expect(NetworkText.hiddenApps(1) == "1 more without an Internet switch.")
        #expect(NetworkText.hiddenApps(4) == "4 more without an Internet switch.")
    }

    @Test func listKeepsAppWithBlockedRequests() async {
        let fw = await readFirewall()
        let apps = [curl, tool, safari]
        #expect(NetworkModel.listed(apps: apps, firewall: fw, showAll: false).map(\.key) == [tool.key, safari.key])
        #expect(NetworkModel.hiddenCount(apps: apps, firewall: fw, showAll: false) == 1)
    }

    @Test func showAllShowsEveryApp() async {
        let fw = await readFirewall()
        let apps = [safari, curl, tool, chat]
        #expect(NetworkModel.listed(apps: apps, firewall: fw, showAll: true).map(\.key) == apps.map(\.key))
        #expect(NetworkModel.hiddenCount(apps: apps, firewall: fw, showAll: true) == 0)
        #expect(NetworkText.showAll == "Show All" && NetworkText.showFewer == "Show Fewer")
    }

    @Test func listShowsAllWithoutFirewall() async {
        let apps = [safari, curl, chat]
        #expect(NetworkModel.listed(apps: apps, firewall: nil, showAll: false).map(\.key) == apps.map(\.key))
        // A firewall whose state is not read yet is the same as none.
        let unread = FirewallModel(client: ScriptedEngine(), ownerCheck: FakeOwnerCheck(.approved))
        #expect(NetworkModel.listed(apps: apps, firewall: unread, showAll: false).count == 3)
        #expect(NetworkModel.hiddenCount(apps: apps, firewall: unread, showAll: false) == 0)
    }

    @Test func canUninstallRules() {
        let table: [(NetLiveApp, Bool, String)] = [
            (chat, true, "an app"),
            (safari, false, "an Apple app"),
            (app("x", bundle: "com.example.X", path: "/System/Applications/X.app"), false, "an app under /System/"),
            (app("p", bundle: "dev.koushamad.preen", path: "/Applications/Preen.app"), false, "Preen itself"),
            (app("p2", bundle: "com.example.Copy", path: "/Applications/Preen.app/"), false, "Preen's path"),
            (app("h", bundle: "dev.koushamad.preen.helper", path: "/Applications/Helper.app"), false, "Preen's helper"),
            (app("bare", path: "/usr/local/bin/bare"), false, "a bare program"),
            (app("nobundle", path: "/Applications/NoBundle.app"), false, "no bundle id"),
            (app("nopath", bundle: "com.example.NoPath"), false, "no path"),
        ]
        for (a, want, what) in table {
            #expect(NetworkModel.canUninstall(a) == want, "\(what)")
        }
    }

    @Test func startupRowNeedsOneRemovableMatch() {
        let path = "/Users/someone/Library/Application Support/Tool/agent"
        let removable = StartupRowBody(id: "a", label: "com.example.agent", program: path)
        let notRemovable = StartupRowBody(id: "b", scope: "all-users", label: "com.example.shared", program: path)
        let other = StartupRowBody(id: "c", label: "com.example.other", program: "/Users/someone/bin/other")
        #expect(StartupModel.offers(StartupText.control(removable), .remove))
        #expect(!StartupModel.offers(StartupText.control(notRemovable), .remove))

        #expect(NetworkModel.startupRow(for: path, in: [other]) == nil, "none")
        #expect(NetworkModel.startupRow(for: path, in: [other, removable])?.id == "a", "one removable")
        #expect(NetworkModel.startupRow(for: path, in: [notRemovable]) == nil, "one not removable")
        var twin = removable
        twin.id = "d"
        #expect(NetworkModel.startupRow(for: path, in: [removable, twin]) == nil, "two")
        #expect(NetworkModel.startupRow(for: "", in: [StartupRowBody(id: "e")]) == nil, "no path")
        let system = StartupRowBody(id: "f", program: "/usr/libexec/thing")
        #expect(NetworkModel.startupRow(for: "/usr/libexec/thing", in: [system]) == nil, "a system path")
    }

    @Test func systemPaths() {
        for p in ["/System/Library/CoreServices/x", "/usr/bin/curl", "/usr/libexec/x", "/bin/sh", "/sbin/launchd",
                  "/Library/Apple/System/x", "/usr/local/../bin/x", "/System", "/usr"] {
            #expect(NetworkModel.isSystemPath(p), "\(p)")
        }
        for p in ["/usr/local/bin/tool", "/Applications/Chat.app", "/Library/Application Support/x",
                  "/Users/someone/bin/tool", "/usrx/bin/tool", "/Systemic/x", "/opt/homebrew/bin/x"] {
            #expect(!NetworkModel.isSystemPath(p), "\(p)")
        }
    }
}
