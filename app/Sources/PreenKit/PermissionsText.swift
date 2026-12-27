import Foundation

/// Words for the permissions of apps. The engine decides every state, source
/// and reason; these only word them. A code is never shown.
public enum PermissionsText {
    public static let title = "Permissions"
    public static let sectionTitle = "Permissions and Settings"
    public static let filterTitle = "Permissions"

    /// The state of one permission.
    public static func state(_ s: String) -> String {
        switch s {
        case "allowed": "Allowed"
        case "denied": "Denied"
        case "limited": "Limited"
        case "has-settings": "See System Settings"
        default: "Unknown"
        }
    }

    /// What a row's `remove` says about taking the permission away.
    public static func removal(_ row: PermRowBody) -> String {
        switch row.remove {
        case "tccutil": "Preen can reset this"
        case "with-app": "Removed with the app"
        case "settings": "Change it in System Settings"
        case "needs-admin": "Needs an administrator"
        default: "Preen cannot remove this"
        }
    }

    /// True when the row has a place in System Settings to point at.
    public static func hasPane(_ row: PermRowBody) -> Bool { row.remove == "settings" || row.remove == "needs-admin" }

    /// The plain name of a permission, safe to show. A service macOS does not
    /// describe arrives as its raw key; the key is never shown.
    public static func shown(_ plain: String) -> String {
        let t = DisplayText.safe(plain)
        if t.contains("kTCCService") || t.hasSuffix(" (not described)") { return "A permission macOS does not describe" }
        return t
    }

    /// The name of one row, with the app it controls or is controlled by.
    public static func name(_ row: PermRowBody) -> String {
        let target = DisplayText.safe(row.target)
        let plain = shown(row.plain)
        switch row.role {
        case "controls": return target.isEmpty ? "\(plain): controls other apps" : "\(plain): controls \(target)"
        case "controlled-by": return target.isEmpty ? "Can be controlled by another app" : "Can be controlled by \(target)"
        default: break
        }
        if row.clientKind == "path" { return "\(plain) (a program inside the app)" }
        return plain
    }

    /// The source of a list, in plain words.
    public static func source(_ name: String) -> String {
        switch name {
        case "tcc-person": "Your privacy settings"
        case "tcc-system": "The privacy settings of this Mac"
        case "location": "Location Services"
        case "notifications": "Notifications"
        case "system-extensions": "System extensions"
        case "vpn": "VPN and network extensions"
        case "profiles": "Configuration profiles"
        case "startup": "Login and background items"
        default: "Another list"
        }
    }

    /// Why a source could not be read, in a sentence.
    public static func reason(_ r: String) -> String {
        switch r {
        case "no-access": "Give Preen Full Disk Access to see them."
        case "not-found": "macOS keeps your privacy choices in a place Preen could not find just now."
        // `vault` is the old name of `macos-refuses`.
        case "macos-refuses", "vault": "macOS keeps this list to itself on this version."
        case "link", "not-regular", "wrong-owner", "writable-by-others":
            "The file does not look the way macOS keeps it, so Preen does not read it."
        case "untested-version": "macOS changed this list, and Preen cannot read the new form yet."
        case "wrong-columns", "not-database", "malformed": "The list is not in a form Preen knows."
        case "too-many-rows", "too-large": "The list is larger than Preen reads."
        case "too-slow": "Reading it took too long."
        case "changed": "It changed while Preen read it. Refresh to try again."
        case "cancelled": "The reading was stopped."
        case "ambiguous": "More than one list looks like yours, so Preen did not choose one."
        case "other-device": "The list is on another disk than expected, so Preen does not read it."
        case "moved": "macOS 27 keeps these settings where Preen cannot read them."
        case "root-engine": "Preen does not read your list while it runs as an administrator."
        default: "Preen could not read it."
        }
    }

    /// True when Full Disk Access is the remedy for the reasons the privacy lists could not be read: only `no-access` is.
    /// No reason at all comes from an older engine, which meant it.
    public static func fullDiskAccessHelps(reasons: [String]) -> Bool {
        reasons.isEmpty || reasons.contains("no-access")
    }

    /// The sentence that says why the apps' permissions are shown as unknown. It names Full Disk Access only when that
    /// is the remedy.
    public static func unknownSentence(reasons: [String]) -> String {
        if fullDiskAccessHelps(reasons: reasons) { return "Give Preen Full Disk Access to see them." }
        return reason(reasons.first ?? "")
    }

    /// "Your privacy settings: Give Preen Full Disk Access to see them." The engine's own sentence comes first when it
    /// sends one, so a new reason is worded by the engine; a source with none is worded here.
    public static func sourceLine(_ s: PermSourceBody) -> String {
        var said = DisplayText.safe(s.detail)
        if !said.isEmpty, !".!?".contains(said.last!) { said += "." }
        return "\(source(s.name)): \(said.isEmpty ? reason(s.reason) : said)"
    }

    // MARK: Leftover permissions

    public static let leftoversTitle = "Leftover permissions"
    public static let leftoversDetail = "Grants of apps and tools that are no longer on this Mac."
    public static let leftoversNone = "No leftover permissions were found."
    public static let toolsTitle = "Command line tools"
    public static let toolsDetail = "Programs outside every app that hold a permission. Preen cannot remove these."
    public static let openPermissions = "Open Permissions"

    /// The count of one permission's grants in the group: "2 grants".
    public static func grants(_ n: Int) -> String { n == 1 ? "1 grant" : "\(n) grants" }

    /// Why the group of leftover permissions is not listed, in a sentence.
    public static func leftoversReason(_ r: String) -> String {
        switch r {
        case "index-incomplete":
            "Preen could not read the whole list of installed apps, so it cannot tell which apps are gone. No leftover permissions are listed. Refresh to try again."
        default: "Preen cannot list the leftover permissions now."
        }
    }

    /// The quiet line that says the lists may be short, with the sources it could not read.
    public static func leftoversUnknownLine(_ names: [String]) -> String {
        "These lists may be short. Preen could not read: " + names.joined(separator: "; ") + "."
    }

    /// The name of a tool: the last part of its path. Only the window's text shows it, never a command.
    public static func toolName(_ client: String) -> String {
        let last = (client as NSString).lastPathComponent
        return DisplayText.safe(last.isEmpty ? client : last)
    }

    /// What the window says for a program with a path: macOS has no way for Preen to remove its grant. A program that is
    /// not on this Mac any more is not described as if it were.
    public static func toolGuidance(tool: String, pane: String, missing: Bool = false) -> String {
        if missing {
            return "\(tool) is no longer on this Mac, but macOS still lists it. macOS gives no way for Preen to remove it. Open \(pane), select \(tool) in the list and press the minus button."
        }
        return "\(tool) is a command line tool, so macOS gives no way for Preen to remove it. Open \(pane), select \(tool) in the list and press the minus button."
    }

    /// What the window says for a leftover system extension: Preen cannot remove it either.
    public static let extensionGuidance = "Preen cannot remove a system extension. Open Login Items and Extensions, choose By Category, press the info button next to the kind of extension, then choose Delete Extension where macOS offers it."

    /// What the window says for a leftover VPN configuration.
    public static let vpnGuidance = "Preen cannot remove a VPN configuration. Open VPN in System Settings and remove it there."

    /// What the window says for a leftover of an app that is gone, by its bundle id. Only what is true for every pane:
    /// some panes have no remove, so none is promised.
    public static func bundleGuidance(pane: String) -> String {
        "The app is gone, but macOS still lists it. Open \(pane) in System Settings and switch it off."
    }

    /// The count line of a permission: "4 apps".
    public static func apps(_ n: Int) -> String { n == 1 ? "1 app" : "\(n) apps" }

    /// How old a reading is.
    public static func age(since taken: Date?, now: Date) -> String {
        guard let taken else { return "Not read yet" }
        let s = max(0, Int(now.timeIntervalSince(taken)))
        if s < 10 { return "Read just now" }
        if s < 60 { return "Read \(s) seconds ago" }
        let m = s / 60
        return m == 1 ? "Read 1 minute ago" : "Read \(m) minutes ago"
    }

    /// The line that says the list may be behind.
    public static let mayBeBehind = "The list may be a few minutes behind."

    // MARK: Reset Permissions

    public static let resetButton = "Reset Permissions\u{2026}"
    public static func resetTitle(_ name: String) -> String { "Reset the permissions of \(DisplayText.safe(name))?" }
    /// The title of what a reset did: only "reset" when every permission is gone from the list.
    public static func resetDoneTitle(_ name: String, allGone: Bool) -> String {
        allGone ? "Permissions of \(DisplayText.safe(name)) reset" : "Result for \(DisplayText.safe(name))"
    }
    public static func resetAsk(_ name: String) -> String {
        "\(DisplayText.safe(name)) will ask again the next time it needs these. Until you allow them again, it may not work fully."
    }
    public static let resetNothing = "Preen has no permission of this app that it can reset."
    public static let resetConfirm = "Reset Permissions"

    /// What one item of a dry run says it would do.
    public static func wouldReset(_ i: ResetItemBody, plain: String) -> String { "Reset \(plain)" }

    /// A reason of a reset in words.
    public static func resetReason(_ reason: String, detail: String) -> String {
        switch reason {
        case "not-in-snapshot": "This app does not hold it in this list any more. Refresh the list."
        case "stale": "The list is out of date. Refresh it."
        case "root": "Preen is running as an administrator, and does not reset permissions that way."
        case "changed": "The app is not the one in the list any more. Refresh the list."
        case "no-services": "Nothing was chosen to reset."
        case "reset-failed": "macOS did not take the request."
        case "reset-left": "macOS took the request, but the permission is still listed."
        case "protected": "Preen does not change the permissions of this app. Change them in the app itself."
        case "generic-id": "The app has no id of its own, so Preen does not reset anything for it."
        case "unverified": "macOS took the reset; Preen could not check it."
        case "log-failed": "Preen could not write its log, so nothing was done."
        case "not-run": "It was not run."
        default: ResultText.isSentence(detail) ? ResultText.sentence(fromDetail: detail) : "Preen did not reset it."
        }
    }

    /// The result of one item after a real reset.
    public static func resetOutcome(_ i: ResetItemBody, plain: String) -> String {
        if i.state == "refused" { return "\(plain): not reset. \(resetReason(i.reason, detail: i.detail))" }
        if i.state == "failed" { return "\(plain): not reset. \(resetReason(i.reason.isEmpty ? "reset-failed" : i.reason, detail: i.detail))" }
        switch i.verified {
        case "gone": return "\(plain): reset, and gone from the list."
        case "still-there": return "\(plain): macOS took the request, but it is still listed."
        default: return "\(plain): macOS took the reset; Preen could not check it."
        }
    }

    /// The words for an error answer to a reset or a reading.
    public static func errorText(_ code: String) -> String {
        switch code {
        case "unknown-snapshot": "The list is out of date. Refresh it and try again."
        case "unknown-row": "The app is not in the list any more. Refresh it and try again."
        case "cancelled": "It was stopped before anything was done."
        case "permissions-failed": "Preen could not read the permissions."
        case "permissions-reset-failed": "Preen could not reset the permissions."
        case "unsupported": "This version of Preen's helper cannot do this."
        default: "Preen's helper could not do this."
        }
    }
}
