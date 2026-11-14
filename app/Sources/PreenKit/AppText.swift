import Foundation

/// Words for the applications module. Where the command line has a sentence
/// for a reason, a hold or a note, the same sentence is used here, so the
/// window and the command line say the same thing. The engine decides every
/// reason; these only word them.
public enum AppText {
    // MARK: Parts

    /// What a part of an app is, in plain words.
    public static func part(_ part: String) -> String {
        switch part {
        case "bundle": "The app"
        case "support": "Support files"
        case "caches": "Caches"
        case "container": "Sandbox container"
        case "scripts": "Scripts"
        case "saved-state": "Saved window state"
        case "logs": "Logs"
        case "web-data": "Web data"
        case "preferences": "Preferences"
        case "launch-agent": "Launch agent"
        case "": "Item"
        default: part
        }
    }

    /// How a part was tied to its app, in plain words.
    public static func match(_ match: String) -> String {
        switch match {
        case "bundle": "the app itself"
        case "id": "named with the app's id"
        case "container": "its sandbox container names the app"
        case "name": "named like the app (a weaker match)"
        case "": ""
        default: match
        }
    }

    /// Why a part is not ticked with its app.
    public static func holds(_ holds: String) -> String {
        switch holds {
        case "": ""
        case "documents": "holds documents, so it is ticked on its own"
        case "large": "very large, so it is ticked on its own"
        default: "holds \"\(holds)\" of another module, so it is ticked on its own"
        }
    }

    // MARK: Reasons

    /// The sentence the command line has for a reason of the applications
    /// module, or nil. `isBundle` says whether the item is the app itself:
    /// some reasons are worded only for a bundle.
    public static func reason(_ reason: String, isBundle: Bool) -> String? {
        switch reason {
        case "shared":
            return "Other apps share this folder, so it stays unless the bundle of every one of them is in the same run."
        case "app-incomplete":
            return "Part of this app's data was not moved, so the app itself was left in place and still starts. Fix the cause and clean again."
        case "app-installed":
            return "An app with this id is installed now, so this is not a leftover."
        case "app-unknown":
            return "Preen could not ask macOS whether this app is installed, so the data was left alone. Try again."
        default: break
        }
        if !isBundle {
            switch reason {
            case "other-device": return "This folder is on another volume than the one it was found on, so Preen leaves it alone."
            case "changed": return "This folder changed after the scan, so Preen left it alone. Scan again."
            case "protected": return "This folder is protected, so Preen never touches it."
            default: return nil
            }
        }
        switch reason {
        case "needs-admin": return "Preen cannot move this app by itself. Move it to the Trash in Finder."
        case "system-extension": return "This app holds a system extension. Remove it in Finder, so that macOS removes the extension too."
        case "no-id": return "This app has no bundle id, so its data cannot be told from other data. Move it to the Trash in Finder."
        case "apple": return "This is an Apple app. Preen never moves it."
        case "protected": return "Preen never moves this app. It is listed so that nothing found is hidden."
        case "other-device": return "This app is on another volume than its folder. Move it to the Trash in Finder."
        case "bundle-unknown": return "Preen could not look inside this app. Scan again, or move it to the Trash in Finder."
        case "changed": return "This app is not the one the scan saw. Scan again."
        default: return nil
        }
    }

    /// What an item of the module says about itself in a list: why it cannot
    /// be ticked, or why it is ticked on its own. Empty strings are left out.
    /// The order is the command line's.
    public static func remarks(_ item: ItemBody) -> [String] {
        var out: [String] = []
        if item.risk == "never-auto" { out.append("Asked about one at a time") }
        if item.partial { out.append("Part of it could not be read") }
        let h = holds(item.holds)
        if !h.isEmpty { out.append(h.prefix(1).uppercased() + h.dropFirst()) }
        if item.appKey.isEmpty, item.appKeys.count > 1 {
            out.append("Shared by \(item.appKeys.count) apps")
        }
        switch item.blocked {
        case "": break
        case "owner-running":
            out.append(item.blockedBy.isEmpty ? "Quit its app to clean" : "Quit \(item.blockedBy) to clean")
        case "owner-unknown":
            out.append("Cannot tell whether its app is running")
        default:
            out.append(reason(item.blocked, isBundle: item.part == "bundle") ?? "Blocked: \(item.blocked)")
        }
        return out
    }

    /// Why an app cannot be ticked for uninstall, from its bundle item alone.
    /// Nil when the engine marks the bundle as ticked with its app.
    public static func uninstallBlocked(bundle: ItemBody?) -> String? {
        guard let b = bundle else { return "Preen found no app to move, only its data" }
        if b.appDefault && b.blocked.isEmpty && !b.partial { return nil }
        switch b.blocked {
        case "owner-running": return b.blockedBy.isEmpty ? "Quit its app to clean" : "Quit \(b.blockedBy) to clean"
        case "owner-unknown": return "Cannot tell whether its app is running"
        case "":
            if b.partial { return "Part of the app could not be read, so it cannot be uninstalled" }
            if b.risk == "never-auto" {
                return "A protected kind of app: it needs its own yes, ticked in its parts below"
            }
            return "Cannot be uninstalled right now"
        default:
            return reason(b.blocked, isBundle: true) ?? "Cannot be uninstalled: \(b.blocked)"
        }
    }

    // MARK: Stages

    /// The words for a stage of the applications scan, the same as the
    /// command line prints. Nil for a stage this app does not know.
    public static func stage(_ stage: String) -> String? {
        switch stage {
        case "app-index": "Reading the installed apps..."
        case "matching": "Matching their files..."
        case "measuring": "Measuring what was found..."
        default: nil
        }
    }

    // MARK: Notes

    /// True for a note whose rule belongs to the applications module.
    public static func isAppNote(_ n: NoteBody) -> Bool {
        n.rule == "apps.part" || n.rule == "apps.leftover" || n.rule == "apps.bundle"
    }

    /// The command line's sentence for a note of the module, or nil for a
    /// note that is not the module's or has no sentence there.
    public static func note(_ n: NoteBody) -> String? {
        guard isAppNote(n) else { return nil }
        let detail = visible(n.detail)
        func said(_ rest: String) -> String { n.path.isEmpty ? rest : visible(n.path) + ": " + rest }
        switch n.reason {
        case "bundle-refused":
            return "some apps were left out of the list: " + detail + ". Move them to the Trash in Finder if you want them gone"
        case "no-id-app":
            return said(detail + ". Preen cannot tell whether this is a leftover, so it is not offered")
        case "no-evidence":
            return said(detail + ". Preen does not call it a leftover without that proof")
        case "unreadable":
            return said("could not be read, so it is not offered: " + detail)
        case "no-id":
            return detail
        case "index-incomplete":
            return "no leftovers are offered, because the list of installed apps could not be trusted: " + detail
        case "offered-elsewhere":
            return detail + ", so it is not offered a second time here"
        case "too-recent":
            return said(detail + ". Preen offers them once nothing in them has changed for that long")
        default:
            return nil
        }
    }

    /// Text read from disk made safe to show: a control character, a
    /// bidirectional override or isolate and a zero-width character become a
    /// question mark.
    public static func visible(_ s: String) -> String {
        String(String.UnicodeScalarView(s.unicodeScalars.map { u in
            switch u.properties.generalCategory {
            case .control, .format, .lineSeparator, .paragraphSeparator: "?"
            default: u
            }
        }))
    }
}
