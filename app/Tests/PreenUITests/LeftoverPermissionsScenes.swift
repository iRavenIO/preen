import Foundation
@testable import PreenKit

/// Made-up readings for the pictures of leftover permissions and command line tools. The ids, paths and
/// names are examples, never the real Mac's.
extension Recorded {
    enum LeftoverVariant { case full, toolsOnly, unknown, indexIncomplete }

    private static func lrow(_ id: String, _ plain: String, group: String? = nil, client: String, kind: String = "bundle", tool: String = "",
                             db: String = "person", pane: String, section: String = "gone", state: String = "allowed",
                             source: String = "tcc-person") -> PermRowBody {
        PermRowBody(id: id, source: source, service: "kTCCService" + plain.replacingOccurrences(of: " ", with: ""), plain: plain,
                    group: group ?? plain, state: state, client: client, clientKind: kind, section: section,
                    appID: kind == "bundle" ? client : "", remove: "settings", pane: pane, tool: tool, db: db, readBy: "person")
    }

    /// Two gone apps, a missing tool, a system extension and a VPN configuration of an app that is gone, and two
    /// command line tools that are present.
    static let leftoverRowsAll: [PermRowBody] = [
        lrow("l1", "Camera", client: "com.example.oldeditor", pane: "camera"),
        lrow("l2", "Microphone", client: "com.example.oldrecorder", pane: "microphone", state: "denied"),
        lrow("l3", "Accessibility", client: "/usr/local/bin/old-sync-tool", kind: "path", tool: "missing", pane: "accessibility",
             section: "untied", source: "tcc-system"),
        lrow("l4", "System extension", group: "System extensions", client: "com.example.oldvpn.extension", db: "extensions",
             pane: "extensions", state: "has-settings", source: "system-extensions"),
        lrow("l5", "VPN or network extension", group: "VPN", client: "com.example.oldvpn", db: "vpn", pane: "vpn",
             state: "has-settings", source: "vpn"),
    ]
    static let toolRowsAll: [PermRowBody] = [
        lrow("t1", "Full disk access", client: "/opt/homebrew/bin/backup-tool", kind: "path", tool: "present", pane: "full-disk-access",
             section: "untied", source: "tcc-system"),
        lrow("t2", "Accessibility", client: "/usr/local/bin/window-helper", kind: "path", tool: "present", pane: "accessibility",
             section: "untied", source: "tcc-system"),
    ]

    static func leftoverPermissionsList(_ v: LeftoverVariant) -> PermissionsEvent {
        // The rows of installed apps are the usual ones, without the gone and untied rows of the old scene.
        let apps = permissionRows.filter { $0.section == "app" }
        var leftovers = leftoverRowsAll, tools = toolRowsAll
        var reason = "", unknown: [String] = []
        var sources = [PermSourceBody(name: "tcc-person", place: "container"), PermSourceBody(name: "tcc-system"),
                       PermSourceBody(name: "location"), PermSourceBody(name: "notifications"), PermSourceBody(name: "startup")]
        switch v {
        case .full: break
        case .toolsOnly: leftovers = []
        case .indexIncomplete:
            reason = "index-incomplete"
            leftovers = []
        case .unknown:
            leftovers = []; tools = []
            unknown = ["tcc-person", "tcc-system"]
            sources = [PermSourceBody(name: "tcc-person", state: "unknown", reason: "not-found",
                                      detail: "Preen could not find your privacy list. It may be in a place macOS keeps closed to Preen.",
                                      place: ""),
                       PermSourceBody(name: "tcc-system", state: "unknown", reason: "no-access", detail: "Give Preen Full Disk Access to see them"),
                       PermSourceBody(name: "location"), PermSourceBody(name: "notifications"), PermSourceBody(name: "startup")]
        }
        // With the index incomplete the engine still reads the rows, and lists none of them as leftovers.
        let held = v == .indexIncomplete ? leftoverRowsAll : leftovers
        let rows = (v == .unknown ? apps.filter { $0.source != "tcc-person" && $0.source != "tcc-system" } : apps) + held + tools
        let groups = Dictionary(grouping: rows, by: \.group)
        let by = groups.keys.sorted().map { g in
            PermGroupBody(group: g, services: Array(Set(groups[g]!.map(\.service))), rows: groups[g]!.map(\.id))
        }
        return PermissionsEvent(requestID: "x", snapshot: "snap1", taken: "2026-11-13T10:00:00Z", sources: sources,
                                apps: permissionApps, rows: rows, byService: by,
                                gone: held.filter { $0.section == "gone" }.map(\.id),
                                untied: (held + tools).filter { $0.section == "untied" }.map(\.id),
                                fullDiskAccessNeeded: v == .unknown,
                                notes: ["Local Network permissions cannot be read by Preen. Open System Settings, Privacy and Security, Local Network to see them."],
                                leftovers: leftovers.map(\.id), tools: tools.map(\.id), leftoversReason: reason, leftoversUnknown: unknown)
    }
}
