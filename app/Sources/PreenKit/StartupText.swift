import Foundation

/// All the words of the Startup screen. Where the command line has a sentence
/// (core/cmd/preen/startup_texts.go) the window means the same, in fewer words.
/// The engine decides every state, lock and reason; these only word them.
public enum StartupText {
    /// The capability of the engine's hello that says the whole Mac's startup items come through the helper.
    public static let rootCapability = "startup-root"

    // MARK: Screen

    public static let title = "Startup"
    public static let subtitle = "What starts when this Mac starts or when you log in."
    /// The status line of the loading state on the first open.
    public static let reading = "Reading the startup items…"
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
        case administrator = "Administrator"
        case running = "Running"
        case off = "Off"
        case unknown = "Status unknown"
        case broken = "Broken"
        case missing = "Program missing"
    }

    public static func chips(_ row: StartupRowBody) -> [Chip] {
        var out: [Chip] = []
        if isRoot(row) { out.append(.administrator) }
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

    /// The one state a row carries as its label: what is wrong first, then whether it is on, then that it runs.
    public static func stateChip(_ row: StartupRowBody) -> Chip? {
        let all = chips(row)
        return [Chip.broken, .missing, .unknown, .off, .running].first(where: all.contains)
    }

    /// The other facts of the row as one quiet line: "Administrator, running". Nil when the label says it all.
    public static func otherStates(_ row: StartupRowBody) -> String? {
        let label = stateChip(row)
        // "its program is missing" stands below as the reason: not twice.
        let said = brokenWhy(row).contains("program is missing")
        let words = chips(row).filter { $0 != label && !($0 == .missing && said) }.map(\.rawValue)
        guard let first = words.first else { return nil }
        return ([first] + words.dropFirst().map { $0.lowercased() }).joined(separator: ", ")
    }

    // MARK: Administrator rows

    /// True for a row of the whole Mac that the helper read: it is changed as administrator, by what its `actions` list.
    public static func isRoot(_ row: StartupRowBody) -> Bool { row.by == "administrator" }

    /// "Signed by <name>", "Not signed", or nil when the engine did not check or could not tell.
    public static func signedLine(_ row: StartupRowBody) -> String? {
        let name = visible(row.signedBy)
        switch row.signature {
        case "unsigned": return "Not signed"
        case "apple": return "Signed by Apple"
        case "developer-id", "app-store": return name.isEmpty ? nil : "Signed by \(name)"
        case "ad-hoc": return "Signed, but not by a developer"
        case "broken": return "Its signature is broken"
        default: return nil
        }
    }

    /// The permissions in the order the window names them first.
    static let grantOrder = ["Full Disk Access", "Accessibility", "Input Monitoring", "Screen Recording", "App Management",
                             "Developer Tools", "Camera", "Microphone"]

    /// The sentence of one grant: "Its program has Full Disk Access."
    static func grantSentence(_ g: StartupGrant) -> String {
        let who = g.from == "app" ? "Its app" : "Its program"
        let name = visible(g.name)
        switch g.state {
        case "allowed": return "\(who) has \(name)."
        case "denied": return "\(who) is denied \(name)."
        case "limited": return "\(who) has limited \(name)."
        default: return "\(who) has settings for \(name)."
        }
    }

    /// What the row's program and app may do: the first three grants in the order of `grantOrder`, then "and N more", or
    /// the unknown line when a privacy list could not be read. Nil when there is nothing to say.
    public static func grantsLine(_ row: StartupRowBody) -> String? {
        if row.grantsState == "unknown" { return "What it may do: unknown. \(PermissionsText.unknownSentence(reasons: [row.grantsReason].filter { !$0.isEmpty }))" }
        guard !row.grants.isEmpty else { return nil }
        func rank(_ g: StartupGrant) -> Int { grantOrder.firstIndex(of: g.name) ?? grantOrder.count }
        let sorted = row.grants.enumerated().sorted { a, b in
            if rank(a.element) != rank(b.element) { return rank(a.element) < rank(b.element) }
            if a.element.from != b.element.from { return a.element.from == "program" }
            return a.offset < b.offset
        }.map(\.element)
        var parts = sorted.prefix(3).map(grantSentence)
        if sorted.count > 3 { parts.append("and \(sorted.count - 3) more.") }
        return parts.joined(separator: " ")
    }

    /// For a root row that offers no Remove although it is broken: why, in words. Nil otherwise.
    public static func removeNote(_ row: StartupRowBody) -> String? {
        guard isRoot(row), row.broken, row.whyNot.isEmpty, !row.actions.contains("remove") else { return nil }
        if let who = appNames(row).first { return "Remove is not offered: it goes with its app. Uninstall \(who) to remove it." }
        if row.programState == "present" { return "Remove is not offered: its program is still there. Switch it off, or uninstall its app." }
        return nil
    }

    /// Why a root row has no control at all, in words.
    static func noControlText(_ row: StartupRowBody) -> String {
        if row.noAction == "name" { return "Its file name is not its label, so Preen offers no action for it." }
        if row.broken, let who = appNames(row).first { return "Goes with its app. Uninstall \(who) to remove it." }
        if row.broken, row.programState == "present" { return "Its program is still there: switch it off, or uninstall its app." }
        return "macOS offers no way to change this item."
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
        row.broken ? row.brokenWhy.prefix(1).uppercased() + row.brokenWhy.dropFirst() : ""
    }

    // MARK: Locks

    /// A lock in words. A reason without words gets the plain fallback sentence, never the code.
    public static func lock(_ reason: String) -> String {
        switch reason {
        case "apple": "Part of macOS or Apple. Preen leaves it alone."
        case "preen": "Part of Preen or what runs it."
        case preenLoginLock: preenLoginLine
        case "protected": "A security tool, password manager or VPN. Change it in that tool."
        case "this-session": "It runs this session, or Preen cannot tell. Switching it off could end the session."
        case "loaded-elsewhere": "macOS loaded it from another file than the one listed."
        case "link": "Its file is a link, and Preen does not follow links."
        case "state-unknown": "Preen could not read its state and does not act on a guess."
        case "index-unsure": "The list of installed apps is not complete, so Preen cannot tell who owns it."
        case "no-session": "There is no login session for this user."
        case "not-yours": "Its file is not owned by you."
        case "managed": "An organisation manages this item, so Preen does not change it."
        default: ResultText.unknownReason
        }
    }

    /// The lock reasons the window has words for.
    public static let lockCodes = ["apple", "preen", "protected", "this-session", "loaded-elsewhere", "link",
                                   "state-unknown", "index-unsure", "no-session", "not-yours", "managed"]

    /// The answers of a change that the window has words for.
    public static let answerCodes = ["changed", "not-offered", "disable-failed", "stop-failed", "enable-failed",
                                     "load-failed", "unverified", "cancelled", "log-failed", "trash-failed",
                                     "changed-during-trash", "shape", "bad-label", "not-root", "writable", "hard-links", "too-big",
                                     "program-unknown", "folder-not-safe", "program-not-safe", "with-app", "person-action",
                                     "unreadable", "needs-root", "no-person", "gone", "wrong-name", "plist", "label",
                                     "not-file-or-folder", "run-error", "load-unknown"]

    /// Reasons the window words that the engine's list of reasons does not hold yet: the relay's own refusals and the
    /// helper's `program-present`.
    public static let relayCodes = ["app-known", "app-unsure", "program-present", "no-answer", "busy", "no-helper", "bad-reply"]

    // MARK: What can be done

    /// What the window offers for one row. The engine's `change` and `why_not`
    /// decide; this only turns them into a choice of controls.
    public enum Control: Equatable, Sendable {
        /// A switch, and perhaps Remove.
        case person(toggle: StartupAction?, remove: Bool)
        /// A row of the whole Mac read by the helper: what its `actions` list, and nothing else. A removal runs as administrator.
        case root(toggle: StartupAction?, remove: Bool)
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

    /// Preen's own bundle id. Its login item carries it as its label or its app.
    public static let preenBundleID = "dev.koushamad.preen"
    /// The code of the lock on Preen's own login item. It is Preen's, not the engine's.
    public static let preenLoginLock = "preen-login"
    public static let preenLoginLine = "Preen starts itself at login. Turn this off in Settings."

    /// True for the item that starts Preen itself at login: a login item or background item of Preen's bundle id.
    /// The decision never looks at a display name.
    public static func isPreenOwn(label: String, kind: String, app: String = "", apps: [String] = []) -> Bool {
        guard kind == "app-service" || kind == "login-helper" else { return false }
        return label == preenBundleID || app == preenBundleID || apps.contains(preenBundleID)
    }

    public static func isPreenOwn(_ row: StartupRowBody) -> Bool {
        isPreenOwn(label: row.label, kind: row.kind, app: row.app, apps: row.apps)
    }

    public static let unknownItem = "Preen does not know this kind of item, so it offers no action."

    public static func control(_ row: StartupRowBody) -> Control {
        if isPreenOwn(row) { return .locked(preenLoginLock) }
        if !row.whyNot.isEmpty { return .locked(row.whyNot) }
        if isRoot(row) {
            guard row.kind == "agent" || row.kind == "daemon" else { return .info(unknownItem) }
            let toggle: StartupAction? = row.actions.contains("disable") ? .disable : (row.actions.contains("enable") ? .enable : nil)
            let remove = row.actions.contains("remove")
            return toggle != nil || remove ? .root(toggle: toggle, remove: remove) : .info(noControlText(row))
        }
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
                ? "It does nothing. You can turn it off in System Settings, Login Items."
                : "macOS offers no way to change this item.")
        }
    }

    /// The `sudo preen root` line for a daemon, or nil when the label has a
    /// character that would need care in a shell.
    public static func sudoCommand(_ row: StartupRowBody, _ action: StartupAction, enginePath: String? = nil) -> String? {
        let verb: String
        switch action {
        case .disable: verb = "disable-daemon"
        case .enable: verb = "enable-daemon"
        case .remove: return nil
        }
        guard isShellSafe(row.label) else { return nil }
        return EngineCommand.sudo("root \(verb) \(row.label)", enginePath: enginePath)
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
            // The verb goes by the number that is shown.
            out.append(hidden.joined(separator: " and ") + (hidden.count == 1 && hidden[0].hasPrefix("1 ") ? " is not shown." : " are not shown."))
        }
        if !n.openAtLogin.isEmpty { out.append(DisplayText.safe(n.openAtLogin)) }
        if !n.indexIncomplete.isEmpty {
            out.append("Preen could not read the full list of installed apps, so some items may show no app: "
                       + visible(n.indexIncomplete.joined(separator: "; ")))
        }
        if n.loginRecordsUnread > 0 {
            out.append(n.loginRecordsUnread == 1 ? "1 login item could not be read."
                                                  : "\(n.loginRecordsUnread) login items could not be read.")
        }
        // The helper's own rows could not be read: one quiet line in the window's words. The engine's sentence for it is not repeated.
        if !n.rootReason.isEmpty { out.append(rootReasonLine(n.rootReason)) }
        out.append(contentsOf: n.lines.map(visible).filter { n.rootReason.isEmpty || !$0.hasPrefix("The startup items of the whole Mac could not be read as administrator") })
        return out
    }

    /// Why the administrator's rows are missing, in a sentence.
    public static func rootReasonLine(_ code: String) -> String {
        let why: String
        switch code {
        case "busy": why = "the helper is busy with another job"
        case "no-answer": why = "the helper did not answer in time"
        case "no-helper": why = "the helper is not ready"
        case "bad-reply": why = "the helper's answer was not one Preen can use"
        case "not-admin": why = "you are not an administrator of this Mac"
        case "older-than-before": why = "this copy of Preen is older than one that ran here before"
        default: why = "the helper could not read them"
        }
        return "The startup items of the whole Mac could not be read as administrator: \(why). The items in your own folders are listed as before."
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
        if isRoot(row) { return rootConfirmLines(row, action) }
        var out: [String] = []
        switch action {
        case .disable: out.append("It stops \(program(row)).")
        case .enable: out.append("It starts \(program(row)).")
        case .remove: out.append("It stops \(program(row)). Its file goes to the Trash, so you can put it back.")
        }
        if hasApp(row) { out.append("Part of \(appNames(row).joined(separator: ", ")).") }
        if row.oneWay, action == .disable { out.append(oneWayLine) }
        return out
    }

    /// Said in the confirmation of a switch off for a row that Preen cannot switch on again.
    public static let oneWayLine = "Preen cannot switch it on again: its program is not the system's own."

    /// True when the program of a row is a helper tool of an app that is gone, and goes to the Trash with the plist.
    static func hasHelperTool(_ row: StartupRowBody) -> Bool {
        !row.goneApp.isEmpty && row.programState == "present" && row.program.hasPrefix("/Library/PrivilegedHelperTools/")
    }

    /// The lines of the confirmation of a row of the whole Mac: what is changed, which app, which program stops, and what happens to
    /// the file. A removal goes to the Trash, and Preen can restore it.
    static func rootConfirmLines(_ row: StartupRowBody, _ action: StartupAction) -> [String] {
        var out: [String] = []
        switch action {
        case .disable: out.append("It stops \(program(row)).")
        case .enable: out.append("It starts \(program(row)).")
        case .remove:
            out.append("It stops \(program(row)).")
            out.append("It goes to your Trash; Preen can restore it.")
            if hasHelperTool(row) { out.append("Its helper tool goes to your Trash too, after its file.") }
        }
        if hasApp(row) { out.append("Part of \(appNames(row).joined(separator: ", ")).") }
        else if !row.goneApp.isEmpty { out.append("Its app, \(visible(row.goneApp)), is no longer on this Mac.") }
        // Who it is for: a daemon is for every user of this Mac.
        if row.kind == "daemon" { out.append("This changes it for every user of this Mac. Preen's helper does it as administrator.") }
        if row.oneWay, action == .disable { out.append(oneWayLine) }
        return out
    }

    /// The warnings of a confirmation.
    public static func confirmWarnings(_ row: StartupRowBody, _ action: StartupAction) -> [String] {
        if isRoot(row) { return rootConfirmWarnings(row, action) }
        var out: [String] = []
        if action != .enable, row.running == "yes" { out.append("It is running now and will be stopped.") }
        if action != .enable, hasApp(row) {
            // After a removal there is no switch.
            let back = action == .remove ? "put the file back from the Trash" : "switch it on again"
            out.append("Some apps need their items to work. If \(appNames(row).joined(separator: " or ")) stops working properly, \(back).")
        }
        if row.scope == "all-users" {
            out.append("This changes it only for you. Other users on this Mac are not changed.")
        }
        switch action {
        case .remove:
            if hasApp(row) { out.append("The app may write the file again the next time it starts.") }
        case .disable:
            if !row.oneWay { out.append("You can switch it on again here.") }
        case .enable:
            out.append("It is switched on and loaded now.")
        }
        return out
    }

    static func rootConfirmWarnings(_ row: StartupRowBody, _ action: StartupAction) -> [String] {
        var out: [String] = []
        if action != .enable, row.running == "yes" { out.append("It is running now and will be stopped.") }
        if action != .enable, hasApp(row) {
            let back = action == .remove ? "restore it with Preen" : "switch it on again"
            out.append("Some apps need their items to work. If \(appNames(row).joined(separator: " or ")) stops working properly, \(back).")
        }
        if row.kind == "agent" {
            // An agent of the folder for all users: its switch is yours, its removal stops it only in your session.
            if action == .remove { out.append("It keeps running for other users who are logged in, until they log out.") }
            else { out.append("This changes it only for you. Other users on this Mac are not changed.") }
        }
        switch action {
        case .remove: if hasApp(row) { out.append("The app may write the file again the next time it starts.") }
        case .disable: if !row.oneWay { out.append("You can switch it on again here.") }
        case .enable: out.append("It is switched on and loaded now.")
        }
        return out
    }

    // MARK: Outcomes

    /// A sentence of the engine or of the system with a full stop at its end, so that a sentence joined after it starts clean.
    public static func stopped(_ s: String) -> String {
        let t = s.trimmingCharacters(in: .whitespaces)
        guard let last = t.last else { return t }
        return ".!?".contains(last) ? t : t + "."
    }

    /// Said when a read ended with no list, and nothing says the helper is the cause.
    public static let unreadList = "The startup items could not be read. Try Refresh."
    /// Said when a change got no answer. The list is read again by itself.
    public static let noAnswer = "The change got no answer. Look at the list below before you try again."

    /// The engine's own detail line under a result, as it sends it: a complete sentence. Nothing is added or changed
    /// here, and nothing matches its words. A refusal has its reason in words already, so its detail is
    /// shown only for a reason the window has no words for.
    public static func detailLine(_ d: StartupDoneEvent, text: String) -> String {
        let line = visible(d.detail).trimmingCharacters(in: .whitespaces)
        guard !line.isEmpty else { return "" }
        if d.state == "refused" {
            let known = answerCodes.contains(d.reason) || lockCodes.contains(d.reason) || d.reason == "changed"
            if known { return "" }
        }
        return line
    }

    public static let outOfDate = "The list was out of date, so nothing was changed."
    /// The same, once the list has been read again.
    public static let outOfDateRead = "The list was out of date, so nothing was changed. The list below is read again: choose the item again."

    public static func changeFailed(code: String, message: String) -> String {
        // The answer was lost, so it is not known whether the change was made.
        if code == "no-answer" || code == "bad-reply" {
            return "It is not known what changed: the helper's answer was lost. Look at the list again."
        }
        let known = StartupText.answerCodes.contains(code) || StartupText.lockCodes.contains(code)
        if !known, ResultText.isSentence(message) { return "The change was not made. \(ResultText.sentence(fromDetail: message))" }
        return "The change was not made. \(reason(code))"
    }

    /// The reason of a refusal or failure in a sentence.
    public static func reason(_ r: String) -> String {
        switch r {
        case "changed": "It changed after the scan."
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
        case "bad-label": "The label is not one Preen may pass on, so nothing was done."
        case "not-root": "Its file is not owned by the administrator, so Preen does not touch it."
        case "writable": "Its file can be changed by other users, so Preen does not touch it."
        case "hard-links": "Its file has more than one link, so Preen does not move it."
        case "too-big": "Its file is larger than Preen reads, so it was left alone."
        case "program-unknown": "Preen cannot tell what it runs, so it cannot judge it."
        case "folder-not-safe": "A folder on the way to its file can be changed by other users, so Preen left it alone."
        case "program-not-safe": "Its program, or the folder of its program, can be replaced by other users, so Preen left it alone."
        case "with-app": "It goes with its app. Uninstall the app to remove it."
        case "person-action": "You switch this item on and off for yourself, so the helper does not do it."
        case "unreadable": "The startup items of the whole Mac could not be read again, so nothing was changed."
        case "needs-root": "This needs an administrator."
        case "no-person": "Preen could not tell which user to act for."
        case "gone": "The file is not there any more."
        case "wrong-name": "Its file name is not the name this action needs."
        case "plist": "Its file could not be read."
        case "label": "The name inside its file is not the file's name."
        case "not-file-or-folder": "It is not a plain file."
        case "run-error": "macOS could not be asked to do it."
        case "load-unknown": "Preen cannot tell whether it is loaded."
        case "app-known": "Its app is installed on this Mac, so Preen does not remove it."
        case "app-unsure": "Preen could not tell whether its app is installed, so it did not remove it."
        case "program-present": "Its program is still there, so it is not removed. Switch it off, or uninstall its app."
        case "no-answer": "The helper did not answer in time, so it is not known what changed. Look at the list again."
        case "busy": "The helper was busy with another job, so nothing was changed."
        case "no-helper": "The helper is not ready, so nothing was changed."
        case "bad-reply": "The helper's answer was not one Preen can use, so it is not known what changed. Look at the list again."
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
        // A change was sent and its answer was lost: it may have been made.
        case ("no-helper", _), ("no-answer", _), ("bad-reply", _), ("cancelled", _):
            return "It is not known what changed for \(name): the helper's answer was lost. Look at the list again."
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
