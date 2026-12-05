import Foundation

/// Which apps the Network list shows, and where an open card may lead: to the Applications screen to uninstall the
/// app, or to the Startup screen to remove its startup item. Nothing here removes anything; the screens it leads to
/// keep their own confirmations.
extension NetworkModel {
    /// Preen's own bundle id; the helper's starts with it too.
    public static let preenBundleID = "dev.koushamad.preen"

    /// The apps the list shows. Without the firewall's state every app. Else the apps with an Internet switch and
    /// every app with blocked requests, or every app when `showAll` is set. The engine's order is kept.
    public static func listed(apps: [NetLiveApp], firewall: FirewallModel?, showAll: Bool) -> [NetLiveApp] {
        guard !showAll, firewall?.current != nil else { return apps }
        return apps.filter { internetShown($0, firewall: firewall) || $0.blocked > 0 }
    }

    /// How many apps the list leaves out.
    public static func hiddenCount(apps: [NetLiveApp], firewall: FirewallModel?, showAll: Bool) -> Int {
        apps.count - listed(apps: apps, firewall: firewall, showAll: showAll).count
    }

    /// The apps this list shows now.
    public func listed(firewall: FirewallModel?) -> [NetLiveApp] {
        Self.listed(apps: apps, firewall: firewall, showAll: showAll)
    }

    /// How many apps this list leaves out now.
    public func hiddenCount(firewall: FirewallModel?) -> Int {
        Self.hiddenCount(apps: apps, firewall: firewall, showAll: showAll)
    }

    /// True when "Show All" or "Show Fewer" is offered: the firewall's state is known and the short list leaves at
    /// least one app out.
    public func offersShowAll(firewall: FirewallModel?) -> Bool {
        firewall?.current != nil && Self.hiddenCount(apps: apps, firewall: firewall, showAll: false) > 0
    }

    /// True for a path that belongs to macOS: under the folders System, usr (but not usr/local), bin, sbin or
    /// Library/Apple at the root. The path is also checked with "." and ".." taken out.
    public static func isSystemPath(_ path: String) -> Bool {
        let clean = (path as NSString).standardizingPath
        return [path, clean].contains { p in
            func under(_ dir: String) -> Bool { p == dir || p.hasPrefix(dir + "/") }
            if under("/usr") && !under("/usr/local") { return true }
            return ["/System", "/bin", "/sbin", "/Library/Apple"].contains(where: under)
        }
    }

    /// True when the card may lead to the Applications screen: the app has a bundle id that is not Apple's or
    /// Preen's, and a path that ends in ".app" and is not the system's.
    public static func canUninstall(_ app: NetLiveApp) -> Bool {
        guard let bundle = app.bundle, let path = app.path, path.hasSuffix(".app") else { return false }
        if isSystemPath(path) || bundle.hasPrefix("com.apple.") { return false }
        if bundle == preenBundleID || bundle.hasPrefix(preenBundleID + ".") { return false }
        return !HelperPlace.same(path, HelperPlace.applicationsPath)
    }

    /// The one startup item whose program is `path` and that the Startup screen may remove. Nil for an empty or a
    /// system path, for no match, for more than one match, and for a row that offers no removal.
    public static func startupRow(for path: String, in rows: [StartupRowBody]) -> StartupRowBody? {
        guard !path.isEmpty, !isSystemPath(path) else { return nil }
        let matches = rows.filter { $0.program == path }
        guard matches.count == 1, let row = matches.first,
              StartupModel.offers(StartupText.control(row), .remove) else { return nil }
        return row
    }

    /// True when an open card of `app` may need the Startup list to decide on "Remove…".
    public static func mayNeedStartup(_ app: NetLiveApp) -> Bool {
        guard !canUninstall(app), let path = app.path, !path.isEmpty else { return false }
        return !isSystemPath(path)
    }
}

extension AppModel {
    /// The Applications screen's id.
    public static let applicationsID = "applications"

    /// "Uninstall…" on a Network card: shows the Applications screen, starts its scan when it has no result, and
    /// puts the app's name in its search. The person removes the app there, as on any day.
    @discardableResult
    public func showInApplications(_ app: NetLiveApp) -> Bool {
        guard NetworkModel.canUninstall(app), canSwitchScreen,
              let m = modules.first(where: { $0.id == Self.applicationsID }),
              chooseScreen(Self.applicationsID) else { return false }
        let name = app.name
        if m.state == .start {
            m.appQueryAfterReset = name
            m.appQuery = name
            Task { await m.scan() }
        } else {
            m.appQuery = name
        }
        return true
    }

    /// The startup item a Network card may offer to remove, from the Startup list read so far.
    public func startupRow(for app: NetLiveApp) -> StartupRowBody? {
        guard !NetworkModel.canUninstall(app), let path = app.path, let rows = startup?.snapshot?.rows else { return nil }
        return NetworkModel.startupRow(for: path, in: rows)
    }

    /// "Remove…" on a Network card: shows the Startup screen and opens its own confirmation for that row.
    @discardableResult
    public func removeFromStartup(_ app: NetLiveApp) -> Bool {
        guard let su = startup, startupRow(for: app) != nil, canSwitchScreen,
              chooseScreen(Self.startupID) else { return false }
        // The screen may have taken the Overview's list: ask for the row of the list on screen.
        guard let row = startupRow(for: app) else { return false }
        su.ask(.remove, row)
        return su.pending != nil
    }

    /// Reads the Startup list once for the Network screen, quietly, when a card may need it and no list was read.
    public func readStartupForNetwork() async {
        guard let su = startup, let net = network, !net.startupAsked else { return }
        net.startupAsked = true
        guard su.snapshot == nil else { return }
        await su.load()
    }
}
