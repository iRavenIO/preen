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
        case "container": "App data folder"
        case "scripts": "Scripts"
        case "saved-state": "Saved windows"
        case "logs": "Logs"
        case "web-data": "Web data"
        case "preferences": "Preferences"
        case "launch-agent": "Background item"
        case "system": "File for all users"
        case "": "Item"
        default: part
        }
    }

    /// How a part was tied to its app, in plain words.
    public static func match(_ match: String) -> String {
        switch match {
        case "name": "Found by name only. Check it is this app's."
        default: ""
        }
    }

    /// Why a part is not selected with its app.
    public static func holds(_ holds: String) -> String {
        switch holds {
        case "": ""
        case "documents": "may hold your documents. Select it yourself"
        case "large": "very large. Select it yourself"
        default: "belongs to \"\(holds)\" of another module. Select it yourself"
        }
    }

    /// The name of a leftover: its app's name, else the last part of its ID written
    /// as a name ("com.gone.virtualbox" is "Virtualbox"). The full ID is for a tooltip.
    public static func leftoverName(_ item: ItemBody) -> String {
        let raw = item.appName.isEmpty ? item.displayName : item.appName
        let parts = raw.split(separator: ".")
        let looksLikeID = parts.count >= 3 && !raw.contains(" ")
        guard looksLikeID, let last = parts.last else { return visible(raw) }
        return visible(String(last).prefix(1).uppercased() + last.dropFirst())
    }

    /// The raw id or name a leftover is named from.
    private static func leftoverRaw(_ item: ItemBody) -> String { item.appName.isEmpty ? item.displayName : item.appName }

    /// The names of a list of leftovers. Two leftovers of different ids that would
    /// get the same name ("Helper") are told apart by the last two parts of the id
    /// ("one.helper", "two.helper"). Leftovers of one id keep one name.
    public static func leftoverNames(_ items: [ItemBody]) -> [String: String] {
        var idsOfName: [String: Set<String>] = [:]
        for it in items { idsOfName[leftoverName(it), default: []].insert(leftoverRaw(it)) }
        var out: [String: String] = [:]
        for it in items {
            let name = leftoverName(it)
            guard (idsOfName[name]?.count ?? 0) > 1 else { out[it.id] = name; continue }
            let parts = leftoverRaw(it).split(separator: ".")
            out[it.id] = parts.count >= 2 ? visible(parts.suffix(2).joined(separator: ".")) : name
        }
        return out
    }

    // MARK: System files

    /// The sentence for the plan's reason `needs-admin` on a file of an app
    /// under /Library. The command line says the same words.
    public static let systemFileSentence =
        "This file is for all users of the Mac. It needs an administrator, so Preen only lists it."

    /// True for a file of an app under /Library. It has no tick: this program
    /// lists it and never removes it.
    public static func isSystem(_ item: ItemBody) -> Bool { item.part == "system" }

    /// A word quoted for a shell when it holds anything but letters, digits
    /// and a few safe signs.
    public static func shellQuote(_ s: String) -> String {
        let safe = !s.isEmpty && s.unicodeScalars.allSatisfy {
            $0.value < 128 && (CharacterSet.alphanumerics.contains($0) || "_./:@%+=,-".unicodeScalars.contains($0))
        }
        return safe ? s : "'" + s.replacingOccurrences(of: "'", with: "'\\''") + "'"
    }

    /// The command lines of Preen's command line that remove the file of an
    /// app that is gone, in the order to run them: stop-daemon for a launch
    /// daemon, then remove-system-file. They are text to read and copy; the
    /// window never runs them. A file of an installed app has none: it goes
    /// after the app is uninstalled.
    public static func systemCommands(_ item: ItemBody, enginePath: String? = nil) -> [String] {
        guard isSystem(item), AppList.isLeftover(item), !item.app.isEmpty else { return [] }
        let id = shellQuote(item.app)
        var out: [String] = []
        let url = URL(fileURLWithPath: item.path)
        if url.deletingLastPathComponent().path.hasSuffix("/Library/LaunchDaemons") {
            let label = url.lastPathComponent.hasSuffix(".plist") ? String(url.lastPathComponent.dropLast(6)) : url.lastPathComponent
            out.append(EngineCommand.sudo("root stop-daemon \(id) \(shellQuote(label))", enginePath: enginePath))
        }
        out.append(EngineCommand.sudo("root remove-system-file \(id) \(shellQuote(item.path))", enginePath: enginePath))
        return out
    }

    /// What a row of a system file says about it, and the commands to show
    /// under it. The text is the lead-in of the commands.
    /// With a ready helper and a scan that had no root part (`rootPartMissing`), a new scan removes the file as
    /// administrator: the text says so and no command is shown.
    public static func systemNote(_ item: ItemBody, rootPartMissing: Bool = false, enginePath: String? = nil) -> (text: String, commands: [String]) {
        let cmds = systemCommands(item, enginePath: enginePath)
        if rootPartMissing, !cmds.isEmpty { return (AppRootText.needsHelperLine(ready: true), []) }
        if cmds.isEmpty {
            return ("Needs an administrator. Preen lists it but does not remove it.", [])
        }
        return ("Needs an administrator. Run this in Terminal:", cmds)
    }

    // MARK: Reasons

    /// The same, with the engine's remark: a part left because its app was not
    /// uninstalled is worded from the remark when there is one.
    public static func reason(_ reason: String, detail: String, isBundle: Bool) -> String? {
        if reason == "app-incomplete", !detail.isEmpty { return ResultText.sentence(fromDetail: detail) }
        if reason == "quit-refused" || reason == "this-session" { return UninstallText.refusal(reason: reason, detail: detail) }
        return Self.reason(reason, isBundle: isBundle)
    }

    /// The sentence the command line has for a reason of the applications
    /// module, or nil. `isBundle` says whether the item is the app itself:
    /// some reasons are worded only for a bundle.
    public static func reason(_ reason: String, isBundle: Bool) -> String? {
        switch reason {
        case "macos": return AppRootText.macos
        case "other-person": return AppRootText.otherPerson
        case "shared":
            return "Other apps use this folder. It stays unless you uninstall all of them now."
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
            case "needs-admin": return systemFileSentence
            case "other-device": return "This folder is on another disk than the one it was found on, so Preen leaves it alone."
            case "changed": return "This folder changed after the scan, so Preen left it alone. Scan again."
            case "protected": return "This folder is protected, so Preen never touches it."
            default: return nil
            }
        }
        switch reason {
        case "needs-admin": return "Preen cannot move this app by itself. Move it to the Trash in Finder."
        case "system-extension": return "This app holds a system extension. Remove it in Finder, so that macOS removes the extension too."
        case "no-id": return "This app has no app ID, so its data cannot be told from other data. Move it to the Trash in Finder."
        case "apple": return "This is an Apple app. Preen never moves it."
        case "protected": return "Preen never moves this app. It is listed so that nothing found is hidden."
        case "other-device": return "This app is on another disk than its folder. Move it to the Trash in Finder."
        case "bundle-unknown": return "Preen could not look inside this app. Scan again, or move it to the Trash in Finder."
        case "changed": return "This app is not the one the scan saw. Scan again."
        default: return nil
        }
    }

    /// What a bundle that only the Finder can move says about itself: the
    /// command line says the same words.
    public static let viaFinderNote = "Asks for an administrator password"

    /// The question's second part for such a bundle, in the same words as the
    /// command line.
    public static let viaFinderConfirm = "macOS should ask for an administrator password. The app should go to your Trash."

    /// What an item of the module says about itself in a list: why it cannot
    /// be ticked, or why it is ticked on its own. Empty strings are left out.
    /// The order is the command line's.
    public static func remarks(_ item: ItemBody) -> [String] {
        var out: [String] = []
        if isSystem(item) {
            // It can never be ticked here, so there is no "asked about one at a
            // time"; the row's note says what to do.
            if item.partial { out.append("Part of it could not be read") }
            if !item.blockedBy.isEmpty { out.append(item.blockedBy.prefix(1).uppercased() + item.blockedBy.dropFirst()) }
            return out
        }
        if item.risk == "never-auto" { out.append(RiskText.asksFirst) }
        if item.viaFinder { out.append(viaFinderNote) }
        if item.partial { out.append("Part of it could not be read") }
        let h = holds(item.holds)
        if !h.isEmpty { out.append(h.prefix(1).uppercased() + h.dropFirst()) }
        if item.appKey.isEmpty, item.appKeys.count > 1 {
            out.append("Used by \(item.appKeys.count) apps. Kept unless both go")
        }
        if item.needsHelper { out.append("An administrator must remove this app"); return out }
        switch item.blocked {
        case "": break
        case "owner-running":
            out.append(item.blockedBy.isEmpty ? "Its app is open. Quit it to clean this." : "\(item.blockedBy) is open. Quit it to clean this.")
        case "owner-unknown":
            out.append("Preen cannot tell whether its app is open")
        default:
            out.append(reason(item.blocked, isBundle: item.part == "bundle") ?? "Blocked: \(item.blocked)")
        }
        return out
    }

    /// Why an app cannot be ticked for uninstall, from its bundle item alone.
    /// Nil when the engine marks the bundle as ticked with its app.
    public static func uninstallBlocked(bundle: ItemBody?, helperReady: Bool = false) -> String? {
        guard let b = bundle else { return "Preen found no app to uninstall, only its data" }
        if b.needsHelper { return AppRootText.needsHelperLine(ready: helperReady) }
        if (b.appDefault || b.viaFinder) && b.blocked.isEmpty && !b.partial { return nil }
        // An app that goes to the administrator's helper is chosen like any other.
        if b.administrator != nil && b.blocked.isEmpty && !b.partial { return nil }
        if let said = AppRootText.blocked(b.blocked, appName: visible(b.appName), by: b.blockedBy) { return said }
        switch b.blocked {
        case "owner-running": return b.blockedBy.isEmpty ? "Its app is open. Quit it to uninstall." : "\(b.blockedBy) is open. Quit it to uninstall."
        case "owner-unknown": return "Preen cannot tell whether its app is open"
        case "":
            if b.partial { return "Part of the app could not be read, so Preen cannot uninstall it" }
            if b.risk == "never-auto" {
                return "A security app. Preen asks first, so select it in its parts below."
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
        case "system-held":
            return said(detail + ". Preen does not offer them")
        default:
            return nil
        }
    }

    /// Text read from disk made safe to show: a control character, a
    /// bidirectional override or isolate and a zero-width space become a
    /// question mark. The joiners of Persian and of emoji stay.
    public static func visible(_ s: String) -> String { DisplayText.safe(s) }
}
