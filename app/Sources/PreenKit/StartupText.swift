import Foundation

/// All the words of the Startup screen. Where the command line has a sentence
/// (core/cmd/preen/startup_texts.go) the window means the same, in fewer words.
/// The engine decides every state, lock and reason; these only word them.
public enum StartupText {
    // MARK: Screen

    public static let title = "Startup"
    public static let subtitle = "What starts when this Mac starts or when you log in."
    public static let reading = "Reading the startup items"
    public static let empty = "No startup items match."
    public static let searchPrompt = "Search by name, app or program"
    public static let refresh = "Refresh"
    public static let openSettings = "Open Login Items Settings"
    public static let copy = "Copy Command"
    public static let copied = "Copied"
    public static let remove = "Remove"
    public static let notesTitle = "Not shown"

    // MARK: Sections, filters, sorting

    public enum Section: String, CaseIterable, Sendable {
        case loginItems, agents, daemons, other

        public var title: String {
            switch self {
            case .loginItems: "Login items"
            case .agents: "Background items for you"
            case .daemons: "Background items for all users"
            case .other: "Other"
            }
        }
    }

    /// The kinds this app knows. A row of any other kind is shown in its own
    /// section, "Other", with no action, so it is never hidden and never
    /// taken for a login item.
    public static let knownKinds = ["agent", "daemon", "app-service", "login-helper"]

    /// The section a row belongs to.
    public static func section(of row: StartupRowBody) -> Section {
        switch row.kind {
        case "agent": .agents
        case "daemon": .daemons
        case "app-service", "login-helper": .loginItems
        default: .other
        }
    }

    public enum Filter: String, CaseIterable, Sendable {
        case all, on, off, broken

        public var title: String {
            switch self {
            case .all: "All"
            case .on: "On"
            case .off: "Off"
            case .broken: "Broken"
            }
        }
    }

    public enum Sort: String, CaseIterable, Sendable {
        case name, app

        public var title: String {
            switch self {
            case .name: "Name"
            case .app: "App"
            }
        }
    }

    // MARK: A row

    /// The name a row goes by: its app, or its label when it has no app.
    public static func name(_ row: StartupRowBody) -> String {
        let n = row.appName.isEmpty ? row.label : row.appName
        return visible(n.isEmpty ? row.id : n)
    }

    /// The program the row runs, or why none is shown.
    public static func program(_ row: StartupRowBody) -> String {
        if row.programHidden { return "program not shown" }
        if row.program.isEmpty { return "no program" }
        if row.script.isEmpty { return visible(row.program) }
        return visible(row.program) + " " + visible(row.script)
    }

    /// The chips of a row, in the order they are drawn.
    public enum Chip: String, Sendable {
        case running = "Running"
        case off = "Off"
        case unknown = "Status unknown"
        case broken = "Broken"
        case missing = "Program missing"
    }

    public static func chips(_ row: StartupRowBody) -> [Chip] {
        var out: [Chip] = []
        if row.running == "yes" { out.append(.running) }
        switch row.enabled {
        case "off": out.append(.off)
        case "on": break
        default: out.append(.unknown)
        }
        if row.broken { out.append(.broken) }
        if row.programState == "missing" { out.append(.missing) }
        return out
    }

    /// The apps a row belongs to: its app, or all of those it was declared for.
    public static func appNames(_ row: StartupRowBody) -> [String] {
        if !row.appName.isEmpty { return [visible(row.appName)] }
        if !row.apps.isEmpty { return row.apps.map(visible) }
        if !row.app.isEmpty { return [visible(row.app)] }
        return []
    }

    /// True when the row belongs to at least one app.
    public static func hasApp(_ row: StartupRowBody) -> Bool { !appNames(row).isEmpty }

    /// True for an item that goes with its app: it is removed by uninstalling the app.
    public static func isWithApp(_ row: StartupRowBody) -> Bool { row.change == "with-app" && row.whyNot.isEmpty }

    /// "App: Alpha", "Apps: A, B", or "App: none".
    public static func appLine(_ row: StartupRowBody) -> String {
        let n = appNames(row)
        return n.isEmpty ? "App: none" : (n.count == 1 ? "App: " : "Apps: ") + n.joined(separator: ", ")
    }

    /// A note for a row whose file could not be read as a whole, from the
    /// engine's own state and detail. "" for a row that is fine.
    public static func stateNote(_ row: StartupRowBody) -> String {
        guard !row.state.isEmpty, row.state != "ok" else { return "" }
        let d = visible(row.detail)
        return d.isEmpty ? "State of its file: \(visible(row.state))." : d
    }

    /// Why the row is broken, in the engine's words, or "".
    public static func brokenWhy(_ row: StartupRowBody) -> String {
        row.broken ? row.brokenWhy : ""
    }

    // MARK: Locks

    /// A lock in words. A reason without words gets the plain fallback sentence, never the code.
    public static func lock(_ reason: String) -> String {
        switch reason {
        case "apple": "Part of macOS or Apple. Preen leaves it alone."
        case "preen": "Part of Preen or what runs it."
        case "protected": "A security tool, password manager or VPN. Change it in that tool."
        case "this-session": "It runs this session, or Preen cannot tell. Switching it off could end the session."
        case "loaded-elsewhere": "macOS loaded it from another file than the one listed."
        case "link": "Its file is a link, and Preen does not follow links."
        case "state-unknown": "Preen could not read its state and does not act on a guess."
        case "index-unsure": "The list of installed apps is not complete, so Preen cannot tell who owns it."
        case "no-session": "There is no login session for this user."
        case "not-yours": "Its file is not owned by you."
        default: ResultText.unknownReason
        }
    }

    /// The lock reasons the window has words for (design section 6).
    public static let lockCodes = ["apple", "preen", "protected", "this-session", "loaded-elsewhere", "link",
                                   "state-unknown", "index-unsure", "no-session", "not-yours"]

    /// The answers of a change that the window has words for.
    public static let answerCodes = ["changed", "not-offered", "disable-failed", "stop-failed", "enable-failed",
                                     "load-failed", "unverified", "cancelled", "log-failed", "trash-failed",
                                     "changed-during-trash", "shape"]

    // MARK: What can be done

    /// What the window offers for one row. The engine's `change` and `why_not`
    /// decide; this only turns them into a choice of controls.
    public enum Control: Equatable, Sendable {
        /// A switch, and perhaps Remove.
        case person(toggle: StartupAction?, remove: Bool)
        /// An administrator's change: the line to run, or nil when the label
        /// is one that cannot be put into a command safely.
        case administrator(command: String?, action: StartupAction?)
        /// A change in System Settings.
        case settings
        /// Nothing can be done here; the line says why.
        case info(String)
        /// Locked, with the lock's reason code.
        case locked(String)
    }

    public static let unknownItem = "Preen does not know this kind of item, so it offers no action."

    public static func control(_ row: StartupRowBody) -> Control {
        if !row.whyNot.isEmpty { return .locked(row.whyNot) }
        // An unknown kind, scope or change value gets words and no action.
        guard knownKinds.contains(row.kind),
              ["you", "administrator", "system-settings", "with-app", "nobody"].contains(row.change),
              ["user", "all-users", "system", ""].contains(row.scope) else { return .info(unknownItem) }
        switch row.change {
        case "you":
            guard row.kind == "agent", row.scope == "user" || row.scope == "all-users" else { return .info(unknownItem) }
            let toggle: StartupAction? = switch row.enabled {
            case "on": .disable
            case "off": .enable
            default: nil
            }
            if toggle == nil { return .locked("state-unknown") }
            // Remove is for a launch agent in your own folder. Other files
            // belong to an administrator.
            return .person(toggle: toggle, remove: row.scope == "user")
        case "administrator":
            guard row.kind == "daemon" else { return .info(unknownItem) }
            let action: StartupAction? = row.enabled == "on" ? .disable : (row.enabled == "off" ? .enable : nil)
            return .administrator(command: action.flatMap { sudoCommand(row, $0) }, action: action)
        case "system-settings":
            guard row.kind == "app-service" || row.kind == "login-helper" else { return .info(unknownItem) }
            return .settings
        case "with-app":
            let who = appNames(row).first
            return .info(who.map { "Part of \($0). Uninstall \($0) to remove it." } ?? "Part of an app. Uninstall the app to remove it.")
        default:
            return .info(row.broken
                ? "It does nothing. macOS gives no way to remove it."
                : "macOS offers no way to change this item.")
        }
    }

    /// The `sudo preen root` line for a daemon, or nil when the label has a
    /// character that would need care in a shell.
    public static func sudoCommand(_ row: StartupRowBody, _ action: StartupAction) -> String? {
        let verb: String
        switch action {
        case .disable: verb = "disable-daemon"
        case .enable: verb = "enable-daemon"
        case .remove: return nil
        }
        guard isShellSafe(row.label) else { return nil }
        return "sudo preen root \(verb) \(row.label)"
    }

    /// A label made of letters, digits, dots, dashes and underscores, and not
    /// starting with a dash, can be copied into a shell as it is.
    public static func isShellSafe(_ s: String) -> Bool {
        guard !s.isEmpty, !s.hasPrefix("-") else { return false }
        return s.unicodeScalars.allSatisfy {
            ($0.value < 128) && (CharacterSet.alphanumerics.contains($0) || $0 == "." || $0 == "-" || $0 == "_")
        }
    }

    public static let administratorNoCommand = "Needs an administrator. Its name cannot be given as a command here."

    public static func administratorLead(_ action: StartupAction?) -> String {
        switch action {
        case .disable: "Needs an administrator to switch it off. Run this in Terminal:"
        case .enable: "Needs an administrator to switch it on. Run this in Terminal:"
        default: "Needs an administrator."
        }
    }

    public static let settingsLead = "Switch it on or off in System Settings, General, Login Items."

    /// Control characters and line breaks in a name from a file are shown as
    /// a plain space, so a name cannot break up the screen.
    public static func visible(_ s: String) -> String {
        DisplayText.safe(String(String.UnicodeScalarView(s.unicodeScalars.map { $0.value < 32 || $0.value == 127 ? " " : $0 })))
    }

    /// The first letter in capitals, for a line of the engine that starts a sentence.
    public static func capitalised(_ s: String) -> String {
        guard let f = s.first else { return s }
        return f.uppercased() + s.dropFirst()
    }

    // MARK: Notes

    /// The lines above the list, from the engine's notes. Every figure is
    /// shown only when the engine says it knows it.
    public static func notes(_ n: StartupNotes) -> [String] {
        var out: [String] = []
        var hidden: [String] = []
        if n.appleJobsKnown, n.appleJobs > 0 { hidden.append(n.appleJobs == 1 ? "1 part of macOS" : "\(n.appleJobs) parts of macOS") }
        if n.staleOverridesKnown, n.staleOverrides > 0 {
            hidden.append(n.staleOverrides == 1 ? "1 old setting that does nothing" : "\(n.staleOverrides) old settings that do nothing")
        }
        if !hidden.isEmpty {
            out.append(hidden.joined(separator: " and ") + (hidden.count == 1 && (n.appleJobs == 1 || n.staleOverrides == 1) ? " is not shown." : " are not shown."))
        }
        if !n.openAtLogin.isEmpty { out.append(n.openAtLogin) }
        if !n.indexIncomplete.isEmpty {
            out.append("Preen could not read the full list of installed apps, so some items may show no app: "
                       + visible(n.indexIncomplete.joined(separator: "; ")))
        }
        if n.loginRecordsUnread > 0 {
            out.append("\(n.loginRecordsUnread) login items could not be read.")
        }
        out.append(contentsOf: n.lines.map(visible))
        return out
    }

    // MARK: Confirmation

    public static func confirmTitle(_ action: StartupAction, name: String) -> String {
        switch action {
        case .disable: "Switch off \(name)?"
        case .enable: "Switch on \(name)?"
        case .remove: "Remove \(name)?"
        }
    }

    public static func confirmButton(_ action: StartupAction) -> String {
        switch action {
        case .disable: "Switch Off"
        case .enable: "Switch On"
        case .remove: "Remove"
        }
    }

    /// The lines of a confirmation, after the item's name: what it is, which
    /// app, which program, and what the action does.
    public static func confirmLines(_ row: StartupRowBody, _ action: StartupAction) -> [String] {
        var out: [String] = []
        switch action {
        case .disable: out.append("It stops \(program(row)).")
        case .enable: out.append("It starts \(program(row)).")
        case .remove: out.append("It stops \(program(row)). Its file goes to the Trash, so you can put it back.")
        }
        if hasApp(row) { out.append("Part of \(appNames(row).joined(separator: ", ")).") }
        return out
    }

    /// The warnings of a confirmation.
    public static func confirmWarnings(_ row: StartupRowBody, _ action: StartupAction) -> [String] {
        var out: [String] = []
        if action != .enable, row.running == "yes" { out.append("It is running now and will be stopped.") }
        if action != .enable, hasApp(row) {
            out.append("Some apps need their items to work. If \(appNames(row).joined(separator: " or ")) stops working properly, switch it on again.")
        }
        if row.scope == "all-users" {
            out.append("This changes it only for you. Other users on this Mac are not changed.")
        }
        switch action {
        case .remove:
            if hasApp(row) { out.append("The app may write the file again the next time it starts.") }
        case .disable:
            out.append("You can switch it on again here.")
        case .enable:
            out.append("It is switched on and loaded now.")
        }
        return out
    }

    // MARK: Outcomes

    public static let outOfDate = "The list was out of date, so nothing was changed."
    /// The same, once the list has been read again.
    public static let outOfDateRead = "The list was out of date, so nothing was changed. The list below is read again: choose the item again."

    public static func changeFailed(code: String, message: String) -> String {
        let known = StartupText.answerCodes.contains(code) || StartupText.lockCodes.contains(code)
        if !known, ResultText.isSentence(message) { return "The change was not made. \(ResultText.sentence(fromDetail: message))" }
        return "The change was not made. \(reason(code))"
    }

    /// The reason of a refusal or failure in a sentence.
    public static func reason(_ r: String) -> String {
        switch r {
        case "changed": "The item is not the one that was listed: it, its file, its app or its state changed."
        case "not-offered": "This action is not offered for this item."
        case "disable-failed": "macOS did not accept the change, so the item is not switched off."
        case "stop-failed": "The program could not be stopped now."
        case "enable-failed": "macOS did not accept the change, so the item is not switched on."
        case "load-failed": "The item is switched on from the next login, but it could not be loaded now."
        case "unverified": "Preen could not read the state afterwards, so it is not known what changed."
        case "cancelled": "The request was stopped before it finished."
        case "log-failed": "Preen could not write its log, so nothing was done."
        case "trash-failed": "The file could not be moved to the Trash and is where it was."
        case "changed-during-trash": "What is in the Trash is not the file that was listed. Look in your Trash."
        case "shape": "This file is not the one kind of file Preen may move."
        default: lock(r)
        }
    }

    /// The first line of the result of a change. A failure is worded by its
    /// reason: what did not happen, and what is known to be so.
    public static func outcome(_ d: StartupDoneEvent, name: String) -> String {
        switch d.state {
        case "done":
            switch d.action {
            case "disable": return "\(name) is switched off."
            case "enable": return "\(name) is switched on."
            case "remove": return "\(name) was moved to your Trash."
            default: return "\(name) was changed."
            }
        case "refused":
            return "\(name) was not changed. \(reason(d.reason))"
        default:
            return failure(d, name: name)
        }
    }

    private static func failure(_ d: StartupDoneEvent, name: String) -> String {
        switch (d.reason, d.action) {
        case ("stop-failed", "disable"):
            return "\(name) is off from the next login, but it still runs now: its program could not be stopped."
        case ("stop-failed", "remove"):
            return "\(name) was not moved to the Trash: its program could not be stopped."
        case ("load-failed", _):
            return "\(name) is switched on from the next login, but it could not be loaded now."
        case ("unverified", _):
            return "It is not known what changed for \(name): Preen could not read its state afterwards."
        case ("trash-failed", _):
            return "\(name) was not moved to the Trash. Its file is where it was."
        case ("changed-during-trash", _):
            return "\(name): what is in the Trash is not the file that was listed. Look in your Trash."
        case ("disable-failed", _), ("enable-failed", _):
            return "\(name) was not \(d.action == "disable" ? "switched off" : "switched on"). \(reason(d.reason))"
        default:
            let what = d.action == "disable" ? "switched off" : (d.action == "enable" ? "switched on" : "moved to the Trash")
            return "\(name) was not \(what). \(reason(d.reason))"
        }
    }

    // MARK: The batch

    public static func batchButton(_ n: Int) -> String { n == 1 ? "Remove 1 Broken Item" : "Remove \(n) Broken Items" }

    public static func batchTitle(_ n: Int) -> String {
        n == 1 ? "Remove 1 broken startup item?" : "Remove \(n) broken startup items?"
    }

    /// The lines of the batch confirmation: each row by name and program, then what happens.
    public static func batchLines(_ rows: [StartupRowBody]) -> [String] {
        var out = [rows.count == 1 ? "This item is stopped and its file goes to the Trash:"
                                   : "These items are stopped and their files go to the Trash:"]
        for r in rows { out.append("\(name(r)): \(program(r))") }
        out.append("Each file goes to the Trash, so you can put it back. Preen checks each item again and leaves it alone if it changed.")
        return out
    }

    /// The line after a batch in which some rows were not as listed.
    public static func batchChanged(_ n: Int, read: Bool) -> String {
        let what = n == 1 ? "1 item was not as it was listed and was left alone." : "\(n) items were not as they were listed and were left alone."
        return read ? what + " The list below is read again." : what
    }

    /// True for a result that says the list is old.
    public static func isOutOfDate(_ d: StartupDoneEvent) -> Bool {
        d.state == "refused" && d.reason == "changed"
    }
}
