import Foundation
@testable import PreenKit

/// Made-up data for the pictures and clicks of the quit to uninstall and of the
/// permissions, shaped like the engine's recorded streams
/// (core/serve/testdata/uninstall): the same fields, under made-up apps.
extension Recorded {
    static let uninstallCaps = [quitToUninstallCapability, permissionsCapability]

    static let mailQuit = QuitPlanBody(appKey: "k3", name: "Mail Plus", bundleID: "com.example.mailplus",
                                       running: ["Mail Plus"], ask: ["Mail Plus"],
                                       jobs: [JobBody(label: "com.example.mailplus.helper", kind: "launch-agent")])

    static let mailSettings = SettingsPlanBody(
        appKey: "k3", name: "Mail Plus", bundleID: "com.example.mailplus",
        reset: [SettingsResetBody(key: "kTCCServiceCamera", service: "Camera", plain: "Camera"),
                SettingsResetBody(key: "kTCCServiceScreenCapture", service: "ScreenCapture", plain: "Screen recording"),
                SettingsResetBody(key: "kTCCServiceAccessibility", service: "Accessibility", plain: "Accessibility")],
        stop: [JobBody(label: "com.example.mailplus.helper", kind: "launch-agent")],
        left: [SettingsLeftBody(plain: "Location Services", pane: "location"),
               SettingsLeftBody(plain: "Notifications", pane: "notifications")])

    /// The plan of an uninstall of the running app "Mail Plus".
    static func quitPlanStep(settings: Bool = true, quits: [QuitPlanBody]? = nil) -> ScreenEngine.Step {
        .event(.planReady(PlanReadyEvent(requestID: "x", plan: "p1",
            accepted: ["k3-bundle", "k3-support"].map { AcceptedBody(item: $0, action: "trash", needsQuit: true) },
            quits: quits ?? [mailQuit], settings: settings ? [mailSettings] : [])))
    }

    static func stillOpenEvent(_ n: Int = 1, force: Bool = true, again: Bool = true, seconds: Int = 94) -> EngineEvent {
        .quitPending(QuitPendingEvent(appKey: "k3", name: "Mail Plus", running: ["Mail Plus"], mainRunning: true,
                                      forceOK: force, tryAgainLeft: again, expiresInSeconds: seconds, pending: n))
    }

    static func stillOpen(_ n: Int = 1, force: Bool = true, again: Bool = true, seconds: Int = 94) -> ScreenEngine.Step {
        .event(.quitPending(QuitPendingEvent(appKey: "k3", name: "Mail Plus", running: ["Mail Plus"], mainRunning: true,
                                             forceOK: force, tryAgainLeft: again, expiresInSeconds: seconds, pending: n)))
    }

    // MARK: Permissions

    private static func row(_ id: String, _ plain: String, group: String? = nil, service: String, state: String = "allowed",
                            app: (String, String, String)? = nil, client: String = "", remove: String = "tccutil", pane: String = "",
                            section: String = "app", source: String = "tcc-person", role: String = "", target: String = "",
                            kind: String = "bundle") -> PermRowBody {
        PermRowBody(id: id, source: source, service: service, plain: plain, group: group ?? plain, role: role, target: target,
                    state: state, client: client.isEmpty ? (app?.2 ?? "") : client, clientKind: kind, section: section,
                    appKey: app?.0 ?? "", app: app?.1 ?? "", appID: app?.2 ?? "", match: app == nil ? "" : "id", remove: remove, pane: pane)
    }

    static let pixel = ("k1", "Pixel Studio", "com.example.pixelstudio")
    static let mail = ("k3", "Mail Plus", "com.example.mailplus")
    static let oldNotes = ("k2", "Old Notes", "com.example.oldnotes")
    static let quiet = ("k6", "Quiet Helper", "com.example.quiethelper")

    static let permissionRows: [PermRowBody] = [
        row("r1", "Camera", service: "kTCCServiceCamera", app: pixel, pane: "camera"),
        row("r2", "Camera", service: "kTCCServiceCamera", state: "denied", app: mail, pane: "camera"),
        row("r3", "Camera", service: "kTCCServiceCamera", app: oldNotes, pane: "camera"),
        row("r4", "Microphone", service: "kTCCServiceMicrophone", app: pixel, pane: "microphone"),
        row("r5", "Microphone", service: "kTCCServiceMicrophone", app: mail, pane: "microphone"),
        row("r6", "Screen recording", group: "Screen and system audio recording", service: "kTCCServiceScreenCapture", app: pixel,
            pane: "screen-recording", source: "tcc-system"),
        row("r7", "Screen recording", group: "Screen and system audio recording", service: "kTCCServiceScreenCapture", state: "limited", app: quiet,
            pane: "screen-recording", source: "tcc-system"),
        row("r8", "Accessibility", service: "kTCCServiceAccessibility", app: mail, pane: "accessibility", source: "tcc-system"),
        row("r9", "Automation", service: "kTCCServiceAppleEvents", app: mail, pane: "automation", role: "controls", target: "Pixel Studio"),
        row("r10", "Location Services", service: "location", state: "has-settings", app: pixel, remove: "settings", pane: "location", source: "location"),
        row("r11", "Notifications", service: "notifications", state: "has-settings", app: mail, remove: "settings", pane: "notifications", source: "notifications"),
        row("r12", "Camera", service: "kTCCServiceCamera", client: "com.gone.editor", pane: "camera", section: "gone"),
        row("r13", "Microphone", service: "kTCCServiceMicrophone", client: "render-helper", pane: "microphone", section: "untied", kind: "path"),
    ]

    static let permissionApps: [PermAppBody] = [pixel, mail, oldNotes, quiet].map {
        PermAppBody(appKey: $0.0, name: $0.1, id: $0.2, path: "/Applications/\($0.1).app")
    }

    static func permissionsList(unreadable: Bool = false) -> PermissionsEvent {
        let rows = unreadable ? permissionRows.filter { $0.source != "tcc-person" && $0.source != "tcc-system" } : permissionRows
        let groups = Dictionary(grouping: rows, by: \.group)
        let by = groups.keys.sorted().map { g in
            PermGroupBody(group: g, services: Array(Set(groups[g]!.map(\.service))), rows: groups[g]!.map(\.id))
        }
        let reason = PermSourceBody(name: "tcc-person", state: "unknown", reason: "no-access", detail: "Give Preen Full Disk Access to see them")
        let sources = unreadable
            ? [reason, PermSourceBody(name: "tcc-system", state: "unknown", reason: "no-access"),
               PermSourceBody(name: "location"), PermSourceBody(name: "notifications"), PermSourceBody(name: "startup")]
            : [PermSourceBody(name: "tcc-person"), PermSourceBody(name: "tcc-system"), PermSourceBody(name: "location"),
               PermSourceBody(name: "notifications"), PermSourceBody(name: "startup")]
        return PermissionsEvent(requestID: "x", snapshot: "snap1", taken: "2026-11-13T10:00:00Z", sources: sources,
                                apps: permissionApps, rows: rows, byService: by,
                                gone: rows.filter { $0.section == "gone" }.map(\.id), untied: rows.filter { $0.section == "untied" }.map(\.id),
                                fullDiskAccessNeeded: unreadable,
                                notes: ["Local Network permissions cannot be read by Preen. Open System Settings, Privacy and Security, Local Network to see them."])
    }

    static func resetDry(_ services: [(String, String)], refused: [(String, String)] = []) -> ScreenEngine.Step {
        let done = services.map { ResetItemBody(key: $0.0, service: $0.1, bundleID: "com.example.pixelstudio", state: "done",
                                                detail: "dry run: nothing was run", would: "tccutil reset \($0.1) com.example.pixelstudio") }
        let no = refused.map { ResetItemBody(key: $0.0, service: $0.0, state: "refused", reason: $0.1) }
        return .event(.permissionsResetDone(PermissionsResetDoneEvent(dryRun: true, app: "Pixel Studio", appKey: "k1", items: done + no)))
    }

    static func resetReal(_ services: [(String, String, String)]) -> ScreenEngine.Step {
        .event(.permissionsResetDone(PermissionsResetDoneEvent(app: "Pixel Studio", appKey: "k1",
            items: services.map { ResetItemBody(key: $0.0, service: $0.1, bundleID: "com.example.pixelstudio", state: "done", ran: true, verified: $0.2, pane: "screen-recording") })))
    }
}
