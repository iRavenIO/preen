import Foundation

/// All the words of the Overview. They are made from the engine's figures and
/// rules; the window words them and never
/// computes them. No engine code, job argument or environment is ever shown:
/// a reason that has no sentence is shown through the engine's own plain
/// message, or a general sentence. Sizes use `SizeText`, memory uses
/// `MemoryText`, and module names come from `ModuleNames`.
public enum OverviewText {
    // MARK: Screen

    public static let title = "Overview"
    public static let subtitle = "Looks at the whole Mac, step by step, and says what can be freed."
    public static let scanButton = "Scan"
    public static let stopButton = "Stop"
    public static let skipButton = "Skip"
    public static let startOverButton = "Start Over"
    public static let backToSummaryButton = "Back to Summary"
    public static let scanAgainButton = "Scan Again"
    public static let scanning = "Looking at your Mac"
    public static let stalled = "Still scanning. If macOS asks whether Preen may read a folder, choose Allow."

    /// The line under the title of the Start screen when Full Disk Access is missing.
    public static let noAccessLine = "Without Full Disk Access, Preen does not read the Trash, Mail downloads and iOS backups. The scan still covers the rest."

    /// The list of steps the Start screen shows before a scan: the names only.
    public static func startSteps(ids: [String], titles: [String: String]) -> [String] {
        ids.map { stepName($0, fallback: titles[$0] ?? $0) }
    }

    /// The Large Files card of the summary: "<n> large files, <size>".
    public static func largeFilesFound(count n: Int, bytes: Int64) -> String {
        "\(count(n, "large file")), \(size(bytes))"
    }
    public static let largeFilesTitle = "Large Files"
    public static let largeFilesScanning = "Looking for large files\u{2026}"
    public static let largeFilesNone = "No large files found."
    public static let largeFilesNeedAccess = "Preen needs Full Disk Access to look for large files."
    public static let largeFilesNote = "Not part of the clean. Review them one by one on their own screen."
    public static let reviewButton = "Review"

    /// The name of a step: a module's shown name, Memory or Startup.
    public static func stepName(_ id: String, fallback: String) -> String {
        ModuleNames.name(for: id, fallback: fallback)
    }

    // MARK: Plurals

    public static func count(_ n: Int, _ one: String, _ many: String? = nil) -> String {
        n == 1 ? "1 \(one)" : "\(n) \(many ?? one + "s")"
    }

    static func size(_ b: Int64) -> String { SizeText.format(b) }

    static func items(_ c: OverviewCount) -> String { "\(count(c.items, "item")) (\(size(c.size)))" }

    /// The unused period in words: "six months".
    public static func months(_ n: Int) -> String {
        let words = [1: "one", 2: "two", 3: "three", 4: "four", 5: "five", 6: "six", 7: "seven", 8: "eight",
                     9: "nine", 10: "ten", 11: "eleven", 12: "twelve"]
        let w = words[n] ?? "\(n)"
        return n == 1 ? "\(w) month" : "\(w) months"
    }

    // MARK: Steps

    /// How long a step may take, in words.
    public static func limit(of step: String) -> String {
        switch step {
        case "memory": "1 minute"
        case "startup": "5 minutes"
        default: "15 minutes"
        }
    }

    /// The line of one step: live counts while it runs, the result line when
    /// it is done, the reason when it is not.
    public static func stepLine(_ row: OverviewStepRow, rules: OverviewRules = OverviewRules(),
                                quittable: OverviewCount = OverviewCount()) -> String {
        switch row.state {
        case .waiting: return "Waiting"
        case .running:
            if row.id == "memory" || row.id == "startup" { return "Reading" }
            return row.items > 0 ? "Found \(count(row.items, "item")), \(size(row.bytes))" : "Looking"
        case .done:
            return resultLine(row, rules: rules, quittable: quittable)
        case .failed:
            let why = row.errorMessage.isEmpty ? "" : ": \(StartupText.visible(row.errorMessage))"
            return "Could not finish\(why). What it found before is kept; what it had not reached is not listed."
        case .timedOut:
            return "Stopped after \(limit(of: row.id)). What it found is kept; what it had not reached is not listed."
        case .skipped: return "Skipped"
        case .busy: return "Busy: a clean of this module is running"
        case .cancelled: return "Cancelled"
        case .unrecognised: return "Preen's helper reported a state this version of Preen does not know. What it found is kept."
        }
    }

    /// The line of a step the window runs itself: Malware (`protection`) or Large Files (`files`).
    @MainActor public static func windowStepLine(_ row: OverviewStepRow, threats: Int, files: OverviewLargeFiles.Phase?) -> String {
        switch row.state {
        case .waiting: return "Waiting"
        case .running: return "Looking"
        case .skipped: return "Skipped"
        case .failed:
            let why = row.errorMessage.isEmpty ? "" : ": \(StartupText.visible(row.errorMessage))"
            return "Could not finish\(why)."
        case .done where row.id == "protection":
            return threats == 0 ? "Nothing harmful was found." : "Found \(count(threats, "threat"))"
        case .done:
            switch files {
            case .found(let n, let bytes)?: return n == 0 ? largeFilesNone : largeFilesFound(count: n, bytes: bytes)
            case .needsAccess(let words)?: return words
            default: return "Done"
            }
        default: return stepLine(row)
        }
    }

    /// The result line of a step that is done.
    public static func resultLine(_ row: OverviewStepRow, rules: OverviewRules = OverviewRules(),
                                  quittable: OverviewCount = OverviewCount()) -> String {
        guard let f = row.figures else { return "Done" }
        if let s = f.storage { return storageLine(s, quittable: quittable) }
        if let a = f.apps { return appsLine(a, rules: rules) }
        if let m = f.memory { return memoryLine(m, rules: rules) }
        if let s = f.startup { return startupLine(s) }
        return "Done"
    }

    /// `quittable` counts the items held by an open app that Preen can quit: they are not "held", so they are left out.
    static func storageLine(_ s: OverviewStorageFigures, quittable: OverviewCount = OverviewCount()) -> String {
        var parts: [String] = []
        if s.ready.items > 0 { parts.append("\(items(s.ready)) ready to clean") }
        if s.look.items > 0 { parts.append("\(items(s.look)) to look at") }
        let held = OverviewCount(items: max(0, s.blocked.items - quittable.items), size: max(0, s.blocked.size - quittable.size))
        if held.items > 0 { parts.append("\(items(held)) held by a running app") }
        if quittable.items > 0 { parts.append("\(items(quittable)) of open apps Preen can quit") }
        if s.unreadable.items > 0 { parts.append("\(count(s.unreadable.items, "item")) not read in full") }
        if s.unremovable.items > 0 { parts.append("\(count(s.unremovable.items, "item")) that cannot be selected") }
        if s.noAccessGroups > 0 {
            parts.append(s.noAccessGroups == 1 ? "1 group needs Full Disk Access" : "\(s.noAccessGroups) groups need Full Disk Access")
        }
        return parts.isEmpty ? "Nothing found" : parts.joined(separator: "; ")
    }

    static func appsLine(_ a: OverviewAppsFigures, rules: OverviewRules) -> String {
        var parts = ["\(count(a.installed, "app")) installed"]
        if a.unused.items > 0 {
            parts.append("\(count(a.unused.items, "app")) not opened for \(months(rules.unusedMonths)) (\(size(a.unused.size)))")
        }
        if a.leftovers.items > 0 { parts.append("\(count(a.leftovers.items, "leftover")) of removed apps (\(size(a.leftovers.size)))") }
        if !a.indexIncomplete.isEmpty {
            parts.append("the list of installed apps was not complete: \(StartupText.visible(a.indexIncomplete))")
        }
        return parts.joined(separator: "; ")
    }

    static func memoryLine(_ m: OverviewMemoryFigures, rules: OverviewRules) -> String {
        var parts: [String] = []
        if !m.pressure.isEmpty { parts.append("Pressure \(MemoryText.pressure(m.pressure).lowercased())") }
        if m.apps > 0 {
            parts.append("about \(MemoryText.size(m.estimate)) held by \(count(m.apps, "app")) you could quit")
        } else {
            parts.append("no app you could quit holds more than \(share(rules.memoryMinShare)) of memory")
        }
        if m.unread > 0 { parts.append("\(count(m.unread, "process", "processes")) of other users were not read") }
        return parts.joined(separator: "; ")
    }

    static func startupLine(_ s: OverviewStartupFigures) -> String {
        var line = "\(count(s.rows, "item")), \(s.on) on"
        if s.broken == 0 {
            line += "; nothing broken"
        } else {
            line += "; \(s.broken) broken"
            line += s.removable > 0 ? ", \(s.removable) can be removed here" : ", none can be removed here"
        }
        return line
    }

    /// "a tenth" for 0.10, "a fifth" for 0.20, else a percentage.
    static func share(_ s: Double) -> String {
        if abs(s - 0.10) < 0.0001 { return "a tenth" }
        if abs(s - 0.20) < 0.0001 { return "a fifth" }
        return "\(ColumnMath.percent(s))%"
    }

    // MARK: Cards

    /// Why a card has no figures: its step did not end well.
    public static func stateText(_ state: String, error: String, step: String) -> String {
        switch OverviewStepState(rawValue: state) {
        case .failed?:
            let why = error.isEmpty ? "" : ": \(StartupText.visible(error))"
            return "Could not finish\(why). What it had not reached is not listed."
        case .timedOut?: return "Stopped after \(limit(of: step)). What it had not reached is not listed."
        case .skipped?: return "Skipped"
        case .busy?: return "Busy: a clean of this module is running"
        case .cancelled?: return "Cancelled"
        case .unrecognised?: return "Preen's helper reported a state this version of Preen does not know."
        case .waiting?, .running?: return "Not finished"
        case .done?, nil: return ""
        }
    }

    public static func lastOpened(_ iso: String) -> String {
        guard let d = AppList.date(iso) else { return "last opening unknown" }
        let f = DateFormatter()
        f.locale = Locale(identifier: "en_US_POSIX")
        f.timeZone = TimeZone(identifier: "UTC")
        f.dateFormat = "MMMM yyyy"
        return "last opened \(f.string(from: d))"
    }

    /// The words for where a group's items go and how much they ask.
    static func lookGroupLine(_ g: OverviewLookGroup, title: String) -> String {
        var parts = ["\(title): \(size(g.size))"]
        if g.risk == "never-auto" { parts.append("asks first") }
        if g.group == "trash" {
            parts.append("emptying deletes permanently")
        } else if g.toTrash {
            parts.append("goes to the Trash")
        } else if g.remove == "command" {
            parts.append("removed by its own tool")
        } else if g.remove == "delete" {
            parts.append("deleted, not moved to the Trash")
        } else {
            parts.append("some go to the Trash, some are deleted")
        }
        return parts.joined(separator: ", ")
    }

    /// The cards of the summary, in their order. `title`
    /// gives the shown name of a group id.
    public static func cards(_ s: OverviewSummary, groupTitle: (String) -> String,
                             moduleTitle: (String) -> String = { ModuleNames.name(for: $0, fallback: $0) }) -> [OverviewCard] {
        [readyCard(s, moduleTitle: moduleTitle), lookCard(s, groupTitle: groupTitle, moduleTitle: moduleTitle),
         appsCard(s), leftoversCard(s), memoryCard(s), startupCard(s)]
    }

    /// The card of system files: what the helper found, worth a look and never ready to clean, and
    /// what it could not scan. Nil when the helper took no part and nothing needs it.
    public static func systemCard(system: OverviewSystem?, groups: [GroupBody], systemGroupIDs: Set<String>,
                                  groupTitle: (String) -> String) -> OverviewCard? {
        let needs = groups.filter { $0.state == "needs-helper" }
        let partial = groups.filter { $0.state == "incomplete" }
        guard system != nil || !needs.isEmpty || !partial.isEmpty else { return nil }
        var c = OverviewCard(kind: .system, title: "System files")
        if let s = system, s.items > 0 {
            c.headline = "\(size(s.size)) worth a look"
            c.detail = "\(count(s.items, "item")). Preen never ticks system files for you."
            let first = groups.first { $0.items > 0 && systemGroupIDs.contains($0.id) }?.id
            c.review = OverviewReview(screen: "cleanup", group: first)
        } else if system != nil {
            c.headline = "Nothing found in system files"
        } else {
            c.headline = notScanned
        }
        if !needs.isEmpty {
            c.lines.append(OverviewCardLine(text: SystemText.needsHelper, style: .dim))
            c.needsSetUp = true
        }
        for g in partial { c.lines.append(OverviewCardLine(text: "\(groupTitle(g.id)): \(SystemText.incomplete)", style: .warning)) }
        return c
    }

    /// What a card says in place of a zero while none of its steps has ended well.
    static let notScanned = "Not scanned"

    /// True when no storage module was read to its end, so that a zero would say something that is not known.
    private static func notRead(_ st: OverviewStorage) -> Bool {
        !st.modules.isEmpty && st.modules.allSatisfy { $0.state != "done" }
    }

    static func readyCard(_ s: OverviewSummary, moduleTitle: (String) -> String) -> OverviewCard {
        let st = s.storage
        var c = OverviewCard(kind: .ready, title: "Ready to clean")
        c.headline = st.ready.items > 0 ? "\(count(st.ready.items, "item")) \(st.ready.items == 1 ? "is" : "are") safe to clean"
            : notRead(st) ? notScanned : "Nothing is ready to clean"
        // The size is the large number of the page. Only when it is not exact does the card say so.
        c.detail = st.ready.items > 0 && st.ready.about ? "About \(size(st.ready.size))" : nil
        for m in st.ready.modules where m.items > 0 {
            c.lines.append(OverviewCardLine(text: "\(moduleTitle(m.module)): \(size(m.size)) (\(count(m.items, "item")))",
                                            review: OverviewReview(screen: m.module)))
        }
        // A step that did not end well says so instead of showing nothing for it.
        for m in st.modules where m.state != "done" {
            let text = stateText(m.state, error: m.error, step: m.module)
            c.lines.append(OverviewCardLine(text: "\(moduleTitle(m.module)): \(text)", style: .warning,
                                            review: OverviewReview(screen: m.module, adopt: false)))
        }
        for b in st.blocked.by {
            c.lines.append(OverviewCardLine(text: "\(size(b.size)) more after you quit \(StartupText.visible(b.name))", style: .dim))
        }
        if st.blocked.background.items > 0 {
            c.lines.append(OverviewCardLine(
                text: "\(items(st.blocked.background)) held by background processes of macOS", style: .dim))
        }
        if st.blocked.unknownItems > 0 {
            c.lines.append(OverviewCardLine(
                text: "\(count(st.blocked.unknownItems, "item")) (\(size(st.blocked.unknownSize))) whose app Preen could not check",
                style: .dim))
        }
        if st.blocked.otherItems > 0 {
            c.lines.append(OverviewCardLine(
                text: "\(count(st.blocked.otherItems, "item")) (\(size(st.blocked.otherSize))) left alone for another reason",
                style: .dim))
        }
        if st.unreadable.items > 0 {
            c.lines.append(OverviewCardLine(text: "\(count(st.unreadable.items, "item")) not read in full, so not offered", style: .dim))
        }
        if st.unremovable.items > 0 {
            c.lines.append(OverviewCardLine(
                text: "\(count(st.unremovable.items, "item")) listed that cannot be removed from here", style: .dim))
        }
        return c
    }

    static func lookCard(_ s: OverviewSummary, groupTitle: (String) -> String,
                         moduleTitle: (String) -> String) -> OverviewCard {
        let st = s.storage
        var c = OverviewCard(kind: .look, title: "Worth a look")
        c.headline = st.look.items == 0 ? (notRead(st) ? notScanned : "Nothing more to look at")
            : "\(st.look.about ? "About " : "")\(size(st.look.size)) to look at"
        c.detail = st.look.items == 0 ? nil : count(st.look.items, "item")
        for g in st.look.groups {
            c.lines.append(OverviewCardLine(text: lookGroupLine(g, title: groupTitle(g.group)),
                                            review: OverviewReview(screen: g.module, group: g.group)))
        }
        for id in st.noAccess {
            c.lines.append(OverviewCardLine(text: "\(groupTitle(id)): needs Full Disk Access", style: .warning))
        }
        return c
    }

    static func appsCard(_ s: OverviewSummary) -> OverviewCard {
        let a = s.apps
        let period = months(s.rules.unusedMonths)
        var c = OverviewCard(kind: .apps, title: "Apps you may not need")
        if let failed = unavailable(a.state, error: "", step: "applications") {
            c.headline = "Apps were not looked at"
            c.state = .unavailable(failed)
            c.review = OverviewReview(screen: "applications", adopt: false)
            return c
        }
        c.headline = a.unusedCount == 0 ? "No app unused for \(period)"
            : "\(count(a.unusedCount, "app")) not opened for \(period), \(size(a.unusedSize))"
        for u in a.unused.sorted(by: { $0.size > $1.size }) {
            var line = "\(StartupText.visible(u.name)): \(size(u.size)), \(lastOpened(u.lastOpened))"
            if u.needsHelper { line += ", an administrator must remove it" }
            else if u.viaFinder { line += ", asks for an administrator password" }
            c.lines.append(OverviewCardLine(text: line, review: OverviewReview(screen: "applications", group: "unused", appKey: u.appKey)))
        }
        if a.unusedCount > a.unused.count {
            c.lines.append(OverviewCardLine(text: "and \(a.unusedCount - a.unused.count) more", style: .dim,
                                            review: OverviewReview(screen: "applications", group: "unused")))
        }
        if a.noDateCount > 0 {
            c.lines.append(OverviewCardLine(
                text: "\(count(a.noDateCount, "app")) \(a.noDateCount == 1 ? "has" : "have") no last-opened date and \(a.noDateCount == 1 ? "was" : "were") not judged",
                style: .dim))
        }
        if !a.indexIncomplete.isEmpty {
            c.lines.append(OverviewCardLine(
                text: "The list of installed apps was not complete: \(StartupText.visible(a.indexIncomplete))", style: .warning))
        }
        c.note = "An app's size here leaves out its caches and logs, which Junk Files counts. Uninstalling an app is done on the Apps screen, with its own question."
        c.review = OverviewReview(screen: "applications", group: "unused")
        return c
    }

    static func leftoversCard(_ s: OverviewSummary) -> OverviewCard {
        let a = s.apps
        var c = OverviewCard(kind: .leftovers, title: "Leftovers of removed apps")
        if let failed = unavailable(a.state, error: "", step: "applications") {
            c.headline = "Leftovers were not looked at"
            c.state = .unavailable(failed)
            c.review = OverviewReview(screen: "applications", adopt: false)
            return c
        }
        c.headline = a.leftovers.items == 0 ? "No leftovers of removed apps"
            : "\(count(a.leftovers.items, "leftover")), \(size(a.leftovers.size))"
        if a.leftovers.items > 0 { c.review = OverviewReview(screen: "applications", group: "leftovers") }
        return c
    }

    /// How many apps the Memory card names.
    static let memoryApps = 3

    static func memoryCard(_ s: OverviewSummary) -> OverviewCard {
        let m = s.memory
        var c = OverviewCard(kind: .memory, title: "Memory")
        c.review = OverviewReview(screen: "memory", adopt: false)
        if m.state != "done" {
            let why = m.error.isEmpty ? stateText(m.state, error: "", step: "memory") : ""
            c.headline = m.error.isEmpty ? "Memory was not read" : "Memory could not be read: \(StartupText.visible(m.error))"
            c.state = .unavailable(m.error.isEmpty ? why : c.headline)
            return c
        }
        c.headline = m.fine ? "Memory is fine"
            : (m.apps.isEmpty ? "No app you could quit holds much memory"
               : "About \(MemoryText.size(m.estimate)) held by \(count(m.over > 0 ? m.over : m.apps.count, "app")) you could quit")
        if m.apps.isEmpty {
            c.lines.append(OverviewCardLine(
                text: "No app you could quit holds more than \(share(s.rules.memoryMinShare)) of memory.", style: .dim))
        }
        // One line on the state and the three biggest apps. All the rest is on the Memory screen.
        c.detail = "Pressure \(MemoryText.pressure(m.pressure).lowercased())."
            + (m.swapUsed > 0 ? " Swap \(MemoryText.size(m.swapUsed))." : "")
        for a in m.apps.sorted(by: { $0.footprint > $1.footprint }).prefix(memoryApps) {
            let heavy = a.heavy ? ", heavy" : ""
            c.lines.append(OverviewCardLine(text: "\(StartupText.visible(a.name)): \(MemoryText.size(a.footprint))\(heavy)"))
        }
        if m.unread > 0 {
            c.lines.append(OverviewCardLine(
                text: "\(count(m.unread, "process", "processes")) of other users were not read", style: .dim))
        }
        return c
    }

    static func startupCard(_ s: OverviewSummary) -> OverviewCard {
        let st = s.startup
        var c = OverviewCard(kind: .startup, title: "Startup")
        c.review = OverviewReview(screen: "startup", group: "broken")
        if st.state != "done" {
            c.headline = st.error.isEmpty ? "Startup items were not read" : "Startup items could not be read: \(StartupText.visible(st.error))"
            c.state = .unavailable(st.error.isEmpty ? stateText(st.state, error: "", step: "startup") : c.headline)
            return c
        }
        c.headline = st.brokenCount == 0 ? "Nothing broken" : "\(count(st.brokenCount, "broken startup item"))"
        if st.brokenCount > 0 {
            var detail: [String] = []
            // When all of them can, the line on what happens to them says it.
            if st.removableCount > 0 && st.needsAdminCount + st.cannotCount > 0 {
                detail.append("\(st.removableCount) can be removed here")
            }
            if st.needsAdminCount > 0 { detail.append("\(st.needsAdminCount) \(st.needsAdminCount == 1 ? "needs" : "need") an administrator") }
            if st.cannotCount > 0 { detail.append("\(st.cannotCount) can only be listed") }
            c.detail = detail.isEmpty ? nil : detail.joined(separator: "; ")
        }
        return c
    }

    /// What the clean does with the ticked startup items, said once for all of them. Nil when none can be ticked.
    public static func startupFate(_ rows: [OverviewStartupRow]) -> String? {
        let can = rows.filter(\.removable).count, ticked = rows.filter(\.ticked).count
        guard can > 0 else { return nil }
        if ticked == 0 { return can == 1 ? "It is not selected and stays as it is." : "None is selected. They stay as they are." }
        guard ticked == rows.count else {
            return ticked == 1 ? "The selected one is stopped and goes to the Trash." : "The selected ones are stopped and go to the Trash."
        }
        switch ticked {
        case 1: return "It is stopped and goes to the Trash."
        case 2: return "Both are stopped and go to the Trash."
        default: return "All \(ticked) are stopped and go to the Trash."
        }
    }

    /// The reason a step's card has no figures, or nil when the step is done.
    static func unavailable(_ state: String, error: String, step: String) -> String? {
        let t = stateText(state, error: error, step: step)
        return t.isEmpty ? nil : t
    }

    // MARK: Startup rows

    /// What the card says of one broken startup row.
    public static func startupRowStatus(_ r: OverviewBrokenRow, ticked: Bool) -> String {
        switch r.rowOutcome {
        case .removable:
            return ticked ? "Will be moved to your Trash and stopped" : "Left as it is"
        case .needsAdmin:
            return r.command.isEmpty ? "An administrator removes it" : "An administrator removes it: \(EngineCommand.fromEngine(r.command))"
        case .cannotRemove:
            return r.cannotWhy.isEmpty ? "Preen cannot remove it from here" : StartupText.capitalised(r.cannotWhy)
        }
    }

    /// Why a broken row is broken, in the engine's words.
    public static func startupRowWhy(_ r: OverviewBrokenRow) -> String {
        r.brokenWhy.isEmpty ? "It is broken" : StartupText.capitalised(StartupText.visible(r.brokenWhy))
    }

    /// The program of a row, as the Startup list shows it.
    public static func program(_ r: OverviewBrokenRow) -> String {
        r.program.isEmpty ? "no program" : StartupText.visible(r.program)
    }

    // MARK: The main button

    /// The label of the main button, the same in the bar and in the dialog: the size and how many more items, or the one
    /// thing it does. The dialog names every part.
    public static func mainButton(storageCount: Int, storageBytes: Int64, startupRows: Int, threats: Int = 0,
                                  dryRun: Bool) -> String {
        let more = startupRows + threats
        let verb = dryRun ? "Dry Run" : "Clean"
        if storageCount > 0 {
            return "\(verb) \(size(storageBytes))" + (more > 0 ? " and \(more) More \(more == 1 ? "Item" : "Items")" : "")
        }
        switch (startupRows, threats) {
        case (0, 0): return "Nothing Selected"
        case (_, 0): return "\(dryRun ? verb : "Remove") \(count(startupRows, "Startup Item"))"
        case (0, _): return "\(dryRun ? verb : "Quarantine") \(count(threats, "Threat"))"
        default: return "\(verb) \(more) Items"
        }
    }

    /// "a", "a and b", "a, b and c".
    static func joined(_ parts: [String]) -> String {
        guard parts.count > 1, let last = parts.last else { return parts.first ?? "" }
        return parts.dropLast().joined(separator: ", ") + " and " + last
    }

    /// The line beside the main button that says what is selected. The size is in the button.
    public static func selectionLine(storageCount: Int, startupRows: Int, threats: Int = 0) -> String {
        var parts: [String] = []
        if storageCount > 0 { parts.append(count(storageCount, "item")) }
        if startupRows > 0 { parts.append(count(startupRows, "startup item")) }
        if threats > 0 { parts.append(count(threats, "threat")) }
        return parts.isEmpty ? "Nothing is selected" : joined(parts) + " selected"
    }

    /// The same in fewer words, for a narrow window: "14 items selected".
    public static func shortSelectionLine(_ n: Int) -> String { n == 0 ? "Nothing is selected" : "\(count(n, "item")) selected" }

    /// The second line of the bar.
    public static func freeLine(_ bytes: Int64) -> String { "Free space: \(size(bytes))" }
    /// The space with what macOS can free by itself, for the help of the bar and a screen reader. Nil when it adds nothing.
    public static func purgeable(_ bytes: Int64, withPurgeable: Int64?) -> String? {
        guard let p = withPurgeable, p > bytes else { return nil }
        return "\(size(p)) with what macOS can free itself"
    }

    /// The line at the top of a summary after a clean.
    public static let afterCleaning = "After cleaning: what was removed is taken out of these figures. Scan again for a new reading."

    /// The quiet line in the bar while the parts a clean touched are scanned again.
    public static let checkingAgain = "Checking what was cleaned…"

    /// The quiet line under a card whose part could not be scanned again: it shows the earlier reading.
    public static let partNotChecked = "Could not check this part again."

    /// The steps of the scan a card shows. The Threats card belongs to no step.
    public static func cardSteps(_ kind: OverviewCard.Kind) -> Set<String> {
        switch kind {
        case .ready, .look: Set(ModuleModel.overviewStorageModules)
        case .apps, .leftovers: ["applications"]
        case .memory: ["memory"]
        case .startup: ["startup"]
        case .system: Set(ModuleModel.overviewStorageModules + ["applications"])
        case .threats, .network: []
        }
    }

    // MARK: The one confirmation

    /// The question names everything the button does.
    public static func confirmTitle(_ c: OverviewConfirmation) -> String {
        let rows = c.startup.count
        let n = c.storage?.count ?? 0
        let th = c.threats?.count ?? 0
        guard rows + th > 0 else { return c.storage?.title ?? (c.dry ? "Dry run?" : "Clean?") }
        if c.dry && n > 0 {
            var what = [size(c.storage?.bytes ?? 0)]
            if rows > 0 { what.append(count(rows, "startup item")) }
            if th > 0 { what.append(count(th, "threat")) }
            return "Dry run \(joined(what))?"
        }
        var verbs: [String] = []
        if n > 0 { verbs.append("clean \(size(c.storage?.bytes ?? 0))") }
        if rows > 0 { verbs.append("remove \(count(rows, n + th == 0 ? "broken startup item" : "startup item"))") }
        if th > 0 { verbs.append("quarantine \(count(th, "threat"))") }
        return (c.dry ? "Dry run to \(joined(verbs))" : StartupText.capitalised(joined(verbs))) + "?"
    }

    public static func confirmButton(_ c: OverviewConfirmation) -> String {
        mainButton(storageCount: c.storage?.count ?? 0, storageBytes: c.storage?.bytes ?? 0,
                   startupRows: c.startup.count, threats: c.threats?.count ?? 0, dryRun: c.dry)
    }

    /// The confirmation in the groups the dialog draws: one for each thing that happens, then the lines for all of them.
    public static func confirmParts(_ c: OverviewConfirmation) -> OverviewConfirmParts {
        var parts = OverviewConfirmParts()
        // A dry run quits nothing, so it does not say that apps are quit.
        var owners = c.dry ? [] : OwnerQuitText.confirmationLines(names: c.ownerNames)
        if let p = c.storage, p.count > 0 {
            parts.groups = storageGroups(p, dry: c.dry, movesToTrash: p.trashed.count + p.system.count + c.startup.count > 0)
            // The apps that are quit hold these items. The line stands with them, not under the emptied Trash.
            if let i = parts.groups.lastIndex(where: { $0.kind == .storage }) {
                parts.groups[i].lines.append(contentsOf: owners)
                owners = []
            }
        }
        if !c.startup.isEmpty {
            let one = c.startup.count == 1
            let what = c.dry ? "would be stopped and moved to the Trash"
                : one ? "is stopped and goes to the Trash" : "are stopped and go to the Trash"
            parts.groups.append(OverviewConfirmGroup(
                kind: .startup, head: "\(count(c.startup.count, "broken startup item")) \(what)",
                files: c.startup.map {
                    OverviewConfirmFile(name: StartupText.visible($0.name.isEmpty ? $0.label : $0.name),
                                        path: StartupText.visible($0.program))
                }))
        }
        if let t = c.threats, t.count > 0 {
            let what = c.dry ? "would go to quarantine" : t.count == 1 ? "goes to quarantine" : "go to quarantine"
            parts.groups.append(OverviewConfirmGroup(
                kind: .threats, head: "\(count(t.count, "threat")) (\(size(t.bytes))) \(what)",
                files: t.items.map {
                    OverviewConfirmFile(name: DisplayText.safe(($0.path as NSString).lastPathComponent),
                                        family: $0.family.map { DisplayText.safe($0) } ?? "", path: threatPath($0.path))
                }))
        }
        if c.changed {
            parts.rest.append("Preen checked again after your yes, and the answer was not what you were shown. Nothing was removed. This is what is planned now.")
        }
        if c.dry {
            parts.rest.append("Nothing is removed. A dry run only shows what a clean would do.")
        } else {
            if let back = putBackLine(c) { parts.rest.append(back) }
            if c.runCount > 0 { parts.rest.append("Preen checks each item again and leaves it alone if its app is open or it changed.") }
        }
        parts.rest.append(contentsOf: owners)
        return parts
    }

    /// Under the emptied Trash: what this run moves there is not part of the emptying.
    static let trashKeeps = "What this clean moves to the Trash stays there."

    /// One group for each way the storage items go. A dry run has one group: nothing goes anywhere.
    /// `movesToTrash` is true when the run also moves something to the Trash.
    private static func storageGroups(_ p: CleanPrompt, dry: Bool, movesToTrash: Bool) -> [OverviewConfirmGroup] {
        func items(_ part: CleanPrompt.Part) -> String { "\(count(part.count, "item")) (\(size(part.bytes)))" }
        func gone(_ part: CleanPrompt.Part) -> String {
            "\(part.count == 1 ? "It does" : "They do") not go to the Trash and cannot be put back."
        }
        if dry {
            return [OverviewConfirmGroup(kind: .storage, head: "\(count(p.count, "item")) (\(size(p.bytes))) would be cleaned")]
        }
        var out: [OverviewConfirmGroup] = []
        // What cannot be undone stands first. The run deletes only what the scan found in the Trash, item by item, so what
        // the same run moves there is not lost, whichever of the two the engine does first.
        if p.emptied.count > 0 {
            out.append(OverviewConfirmGroup(
                kind: .emptied, head: "The Trash is emptied: \(count(p.emptied.count, "item")) already in it, \(size(p.emptied.bytes)). This cannot be undone.",
                lines: movesToTrash ? [trashKeeps] : []))
        }
        if p.trashed.count > 0 {
            out.append(OverviewConfirmGroup(kind: .storage, head: "\(items(p.trashed)) \(p.trashed.count == 1 ? "goes" : "go") to the Trash"))
        }
        if p.deleted.count > 0 {
            out.append(OverviewConfirmGroup(kind: .storage, head: "\(items(p.deleted)) \(p.deleted.count == 1 ? "is" : "are") deleted",
                                            lines: [gone(p.deleted)]))
        }
        if p.command.count > 0 {
            let how = p.command.count == 1 ? "is removed by its own tool" : "are removed by their own tool"
            out.append(OverviewConfirmGroup(kind: .storage, head: "\(items(p.command)) \(how)", lines: [gone(p.command)]))
        }
        return out
    }

    /// One sentence about putting back, only for what can be put back. With anything in the run that cannot, or that the
    /// helper moves, it names what it speaks of.
    private static func putBackLine(_ c: OverviewConfirmation) -> String? {
        let trashed = c.storage?.trashed.count ?? 0
        let files = trashed + c.startup.count, threats = c.threats?.count ?? 0
        guard files + threats > 0 else { return nil }
        let others = c.storage.map { $0.deleted.count + $0.emptied.count + $0.command.count + $0.system.count } ?? 0
        if others > 0 {
            var what: [String] = []
            let rows = c.startup.count
            if trashed > 0 { what.append("the \(count(trashed, "item")) that \(trashed == 1 ? "goes" : "go") to the Trash") }
            if rows > 0 { what.append("the startup \(rows == 1 ? "item" : "items")") }
            if threats > 0 { what.append("the \(threats == 1 ? "threat" : "threats") from Malware") }
            let space = trashed > 0 ? " The space of the \(count(trashed, "item")) comes back when you empty the Trash." : ""
            return "You can put back \(joined(what)).\(space)"
        }
        let space = trashed > 0 ? " The space comes back when you empty the Trash." : ""
        let them = files + threats == 1 ? "it" : "them"
        if threats == 0 { return "You can put \(them) back.\(space)" }
        return files == 0 ? "You can put \(them) back from Malware."
            : "You can put them back: files from the Trash, threats from Malware.\(space)"
    }

    /// All the lines of the confirmation, in order.
    public static func confirmLines(_ c: OverviewConfirmation) -> [String] {
        let p = confirmParts(c)
        return p.groups.flatMap { g in [g.head] + g.lines + g.files.map(\.line) } + p.rest
    }

    /// The items the plan left out, one line each, with the reason.
    public static func rejectionLines(_ c: OverviewConfirmation) -> [String] {
        var out: [String] = []
        for r in c.rejectedStorage {
            let name = r.title.isEmpty ? r.path : r.title
            out.append("\(name.isEmpty ? "An item" : DisplayText.safe(name)): \(rejectionText(reason: r.reason, detail: r.detail))")
        }
        for r in c.rejectedStartup { out.append("\(DisplayText.safe(r.name)): \(DisplayText.safe(r.text))") }
        if let t = c.threats {
            for i in t.left { out.append(threatLeftLine(i)) }
            if let f = t.failure { out.append(f) }
        }
        return out
    }

    // MARK: Threats

    /// A threat's path with the home written as `~`, as the Overview shows paths.
    public static func threatPath(_ path: String, home: String = NSHomeDirectory()) -> String {
        FilesText.homePath(path, home: home)
    }

    /// A threat the plan left out, with the plan's line.
    static func threatLeftLine(_ i: ProtectPlanItem) -> String {
        let line = i.line.map { DisplayText.safe($0) } ?? ""
        return "\(threatPath(i.path)): \(line.isEmpty ? "It was left alone." : line)"
    }

    /// The name of a finding on the Threats card: the last part of its path, and its family when set.
    public static func threatName(_ f: ProtectFinding) -> String {
        let name = DisplayText.safe((f.path as NSString).lastPathComponent)
        let family = f.family.map { DisplayText.safe($0) } ?? ""
        return family.isEmpty ? name : "\(name) · \(family)"
    }

    public static let threatNotPickable = "Not selected. Review in Malware"
    public static let threatsNote = "Ticked threats go to Preen's quarantine with the clean."
    /// The end of a threat part the person stopped after some threats were handled.
    public static func threatsStoppedSummary(handled: Int, left: Int) -> String { "Stopped. \(handled) handled, \(left) left." }
    public static let threatNotReached = "not handled, you stopped the run"
    public static let threatsStopped = "The run stopped before the threats. They were not touched."
    public static let threatsNotAll = "The threats could not all be handled. Open Malware to see what is left."

    /// The Threats card of the summary. The finding rows with their ticks are drawn by the view from the model.
    @MainActor public static func threatsCard(phase: OverviewThreats.Phase, findings: [ProtectFinding]) -> OverviewCard {
        var c = OverviewCard(kind: .threats, title: "Threats")
        c.review = OverviewReview(screen: AppModel.protectionID, adopt: false)
        switch phase {
        case .scanning:
            c.headline = "Checking…"
            c.detail = "Preen is looking for harmful files."
        case .found where findings.isEmpty:
            c.headline = "No threats"
            c.detail = "Nothing harmful was found."
        case .found:
            c.headline = count(findings.count, "threat")
            c.note = threatsNote
        case .failed(let m):
            c.headline = "Not checked"
            c.state = .unavailable(m)
        case .none:
            c.headline = "Not checked"
            c.detail = "Open Malware to scan."
        }
        return c
    }

    // MARK: Network

    public static let networkTitle = "Network"
    public static let networkOff = "Firewall is off"
    public static let networkOffDetail = "Nothing is blocked."
    /// Before the window has the numbers: nothing is said about what was blocked.
    public static let networkNotRead = "Not read yet"
    public static let networkNotReadDetail = "Open Network to read what was blocked."
    public static let networkSince = "Since Preen started watching."
    public static let networkOther = "Unknown list"

    /// The headline of the Network card while the Firewall is on: "<n> blocked", or "Nothing blocked".
    public static func networkBlocked(_ n: Int, more: Bool = false) -> String {
        n == 0 ? "Nothing blocked" : more ? "At least \(n) blocked" : "\(n) blocked"
    }

    /// One category row of the Network card: "<Category>: <k> on, <m> blocked".
    public static func networkRow(_ name: String, on: Int, blocked: Int) -> String {
        "\(DisplayText.safe(name)): \(on) on, \(blocked) blocked"
    }

    /// The same row before the blocked requests were read.
    public static func networkRow(_ name: String, on: Int) -> String { "\(DisplayText.safe(name)): \(on) on" }

    /// The last row of the Network card, for blocked requests of no known blocker: "Unknown list: <m> blocked".
    public static func networkOtherRow(blocked: Int) -> String { "\(networkOther): \(blocked) blocked" }

    /// The lines of the Threats block of the Done screen.
    public static func threatDoneLines(_ t: OverviewThreatReport) -> [String] {
        var out: [String] = []
        if t.done > 0 {
            if t.dryRun {
                out.append("A dry run: \(count(t.done, "threat")) would move to quarantine.")
            } else {
                out.append(t.done == 1 ? "1 threat moved to quarantine." : "\(t.done) threats moved to quarantine.")
            }
        }
        // Without the run's own total the handled threats are named.
        if t.endedEarly {
            for r in t.results where r.state == "done" { out.append("\(threatPath(r.path)): moved to quarantine.") }
        }
        for r in t.results where r.state == "refused" || r.state == "failed" {
            out.append("\(threatPath(r.path)): \(DisplayText.safe(r.line))")
        }
        for i in t.left { out.append(threatLeftLine(i)) }
        for i in t.notReached { out.append("\(threatPath(i.path)): \(threatNotReached)") }
        if let n = t.notRun { out.append(n) }
        return out
    }

    // MARK: Refusals and reasons

    /// A plan's reason for leaving a storage item out, in words.
    public static func rejectionText(reason: String, detail: String) -> String {
        if let f = FilesText.reason(reason, detail: detail) { return f }
        if let s = AppText.reason(reason, detail: detail, isBundle: false) { return s }
        // The plan's remark is its own short phrase: the sentence says it. A running owner is named.
        if reason == "owner-running" { return ResultText.text(reason: reason, detail: detail) }
        if let s = ResultText.sentence(reason) { return s }
        return ResultText.words(reason: reason, detail: detail)
    }

    /// Why a startup row is left out of the plan.
    public static func startupRejectionText(reason: String, detail: String) -> String {
        switch reason {
        case "unknown-row": return "It is no longer in the list, so it was left alone."
        case "not-broken": return "It is not broken, so it was left alone."
        case "not-removable":
            return detail.isEmpty ? "You cannot remove it alone, so it was left alone." : ResultText.sentence(fromDetail: detail)
        default: return detail.isEmpty ? ResultText.unknownReason : ResultText.sentence(fromDetail: detail)
        }
    }

    /// An error of the engine as one plain sentence. The code is never shown.
    public static func errorText(code: String, message: String) -> String {
        let said = message.isEmpty ? "" : " \(ResultText.sentence(fromDetail: message))"
        switch code {
        case "unsupported": return "This version of Preen does not offer the Overview."
        case "busy": return "Something else is running in Preen. Wait until it is finished, then try again."
        case "unknown-session", "scan-not-finished", "scan-expired": return EngineText.scanTooOld
        case "not-overview-session": return "This scan was not made by the Overview. Scan again."
        case "unknown-target": return "That step has already ended, so there was nothing to skip."
        case "root-plan-mismatch": return SystemText.planMismatch(detail: message)
        case "empty": return "Nothing is selected, so there is nothing to clean."
        case "confirm-mismatch":
            return "The number of startup items did not match the number you were shown, so nothing was changed. Scan again."
        case "unknown-snapshot": return "The startup list is out of date, so nothing was changed. Scan again."
        case "plan-used": return "This plan was already used, so nothing more was changed. Scan again."
        case "plan-expired": return planExpired
        case "unknown-plan": return "Preen's helper no longer knows this plan, so nothing was changed. Scan again."
        case "removal-mismatch": return "The Overview always moves items to the Trash, so nothing was changed."
        case "cancelled": return "The request was cancelled before anything was changed."
        case "bad-request": return "Preen's helper did not accept the request." + said
        case "scan-failed": return "The scan could not run." + said
        case "plan-failed": return "The plan could not be made." + said
        case "run-failed": return "The clean could not run." + said
        default: return said.isEmpty ? "Preen's helper reported a problem." : "Preen's helper reported a problem." + said
        }
    }

    /// "From the Overview scan at 10:42", over a module screen opened from the Overview.
    public static func fromOverview(at date: Date) -> String {
        let f = DateFormatter()
        f.locale = Locale(identifier: "en_US_POSIX")
        f.dateFormat = "HH:mm"
        return "From the Overview scan at \(f.string(from: date))"
    }

    /// Under a module's Scan button while the Overview's full scan runs: the button is off.
    public static let fullScanRunning = "The full scan is running. Its result will show here."
    /// The button on the line over a module screen that shows the Overview's scan: it scans this module alone.
    public static let scanAgain = "Scan Again"
    /// The sidebar row of a screen that scans, for VoiceOver.
    public static func scanningRow(_ name: String) -> String { "\(name), scanning" }

    /// Shown when the Dry run setting changed while the plan was being made.
    public static let settingChanged = "The Dry run setting changed while the plan was made, so the plan was dropped and nothing was changed. Press the button again."
    public static let tooOld = EngineText.scanTooOld
    public static let planExpired = EngineText.planTooOldNewScan

    public static func newScanText(_ reason: OverviewModel.NewScanReason) -> String {
        switch reason {
        case .scanTooOld: tooOld
        case .planExpired: planExpired
        case .startupListOld: errorText(code: "unknown-snapshot", message: "")
        }
    }

    // MARK: Results

    /// The line of one startup row of a run.
    public static func startupOutcomeText(name: String, state: String, reason: String, detail: String) -> String {
        switch state {
        case "done": return "\(name) was moved to your Trash."
        case "would": return "\(name) would be moved to your Trash and stopped."
        case "refused":
            return "\(name) was not changed. \(reasonText(reason, detail: detail))"
        case "failed":
            return "\(name) was not changed: \(reasonText(reason, detail: detail))"
        case "not-run":
            return "\(name) was not reached. \(reasonText(reason, detail: detail))"
        default:
            return "\(name): no result was received."
        }
    }

    static func reasonText(_ reason: String, detail: String) -> String {
        switch reason {
        case "error": return detail.isEmpty ? "The run could not reach its outcome." : ResultText.sentence(fromDetail: detail)
        case "cancelled": return "The run was stopped before it reached this item."
        case "log-failed": return "Preen's log could not be written, so this item and the ones after it were not run."
        case "": return detail.isEmpty ? "" : ResultText.sentence(fromDetail: detail)
        default: return StartupText.reason(reason)
        }
    }

    /// The headline of the Done screen.
    public static func doneTitle(_ r: OverviewReport) -> String {
        if r.isPartial { return r.dryRun ? "The dry run stopped early" : "The clean stopped early" }
        if r.cancelledBeforeRun || r.nothingAccepted { return "Nothing ran" }
        if !r.dryRun && !r.didAnything { return "Nothing was cleaned" }
        let base = r.dryRun ? "Dry run finished" : "Clean finished"
        if r.failedCount > 0 { return "\(base), \(DoneReport.failedWords(r.failedCount))" }
        // Only left alone: no failure, so it is not called a problem.
        if r.problemCount > 0, r.leftAloneCount > 0 { return "\(base). \(DoneReport.leftWords(r.leftAloneCount, dry: r.dryRun))" }
        return base
    }

    /// The line under the large number: what the number is, in the button's words.
    public static func summarySentence(bytes: Int64, canRun: Bool, nothingSelected: Bool, dryRun: Bool) -> String {
        if nothingSelected { return "Nothing is selected, so the button below is off. Tick something to free space." }
        if dryRun { return "That is what a real clean would free." }
        if bytes == 0 && canRun { return "The button below frees no space. Nothing changes until you press it." }
        return "Can be freed. Nothing is removed until you press Clean."
    }

    /// Where what a real run moved to the Trash is. Nil when nothing was moved.
    public static func wayBack(_ r: OverviewReport) -> String? {
        !r.dryRun && r.storage.trashed > 0 ? "What was moved to the Trash is there until you empty it." : nil
    }

    /// The lines of the Done screen: one line for storage, one for startup,
    /// and a warning when the run did not finish.
    public static func doneLines(_ r: OverviewReport) -> [String] {
        var out: [String] = []
        if let w = r.warning { out.append(w) }
        let s = r.storage
        if r.dryRun {
            out.append("Dry run: nothing was removed.")
            if s.deleted + s.trashed > 0 {
                var would: [String] = []
                if s.deleted > 0 { would.append("free about \(size(s.freedBytes))") }
                if s.trashed > 0 { would.append("move \(size(s.trashedBytes)) to the Trash") }
                out.append("A real clean would \(would.joined(separator: " and ")) (\(count(s.deleted + s.trashed, "item"))).")
            }
            if let t = r.startupTotals, t.wouldRemove > 0 {
                out.append("A real clean would move \(count(t.wouldRemove, "startup item")) to the Trash.")
            }
        } else {
            if s.deleted + s.trashed > 0 {
                var bits: [String] = []
                if s.deleted > 0 { bits.append("deleted \(count(s.deleted, "item")) (\(size(s.freedBytes)))") }
                if s.trashed > 0 { bits.append("moved \(count(s.trashed, "item")) (\(size(s.trashedBytes))) to the Trash") }
                out.append(StartupText.capitalised(bits.joined(separator: ", ")) + ".")
            }
            if let t = r.startupTotals, t.removed > 0 {
                out.append("\(count(t.removed, "startup item")) \(t.removed == 1 ? "was" : "were") moved to your Trash.")
            }
        }
        // One count for what was left alone and one for what failed: the same numbers as the counters and the sections.
        if r.leftAloneCount > 0 && !r.nothingAccepted { out.append("\(count(r.leftAloneCount, "item")) left alone. See below why.") }
        if r.failedCount > 0 { out.append("\(count(r.failedCount, "item")) failed.") }
        if let a = s.freeBefore, let b = s.freeAfter, !r.dryRun {
            out.append("Free space: \(size(a.raw)) before, \(size(b.raw)) after.")
        }
        // Threats moved to quarantine are said in their own block, so the run did not remove nothing.
        if (out.isEmpty || (out.count == 1 && r.warning != nil)) && (r.threats?.done ?? 0) == 0 { out.append("Nothing was removed.") }
        return out
    }
}

/// The confirmation as the dialog draws it: the groups, then the lines that hold for all of them.
public struct OverviewConfirmParts: Equatable, Sendable {
    public var groups: [OverviewConfirmGroup] = []
    public var rest: [String] = []

    public func group(_ kind: OverviewConfirmGroup.Kind) -> OverviewConfirmGroup? { groups.first { $0.kind == kind } }
}

/// One thing that happens: a strong line, what must be said with it, and its files by name.
public struct OverviewConfirmGroup: Equatable, Sendable {
    public enum Kind: Equatable, Sendable { case storage, emptied, startup, threats }
    public var kind: Kind
    public var head: String
    public var lines: [String] = []
    public var files: [OverviewConfirmFile] = []
}

/// One file of a group: its name, the family of a threat, and its whole path. The path is empty when there is none.
public struct OverviewConfirmFile: Equatable, Sendable {
    public var name: String
    public var family = ""
    public var path: String

    public var title: String { family.isEmpty ? name : "\(name) (\(family))" }
    public var line: String { path.isEmpty ? title : "\(title): \(path)" }
}

/// One card of the summary.
public struct OverviewCard: Identifiable, Equatable, Sendable {
    public enum Kind: String, Sendable { case ready, threats, network, look, apps, leftovers, memory, startup, system }
    public enum State: Equatable, Sendable {
        case normal
        /// The card's step did not end well: this says why, in place of figures.
        case unavailable(String)
    }
    public var id: String { kind.rawValue }
    public var kind: Kind
    public var title: String
    public var headline = ""
    public var detail: String?
    public var lines: [OverviewCardLine] = []
    /// Small print under the lines.
    public var note: String?
    public var state: State = .normal
    /// Where the card's Review leads, or nil when it leads nowhere.
    public var review: OverviewReview?
    /// The card asks for the helper to be set up: it shows the Set Up button.
    public var needsSetUp = false

    public init(kind: Kind, title: String) { self.kind = kind; self.title = title }
}

public struct OverviewCardLine: Equatable, Sendable {
    public enum Style: Equatable, Sendable { case normal, dim, warning }
    public var text: String
    public var style: Style = .normal
    public var review: OverviewReview?
    public init(text: String, style: Style = .normal, review: OverviewReview? = nil) {
        self.text = text; self.style = style; self.review = review
    }
}

/// Where a card or a line leads. `screen` is a module id, "memory" or
/// "startup". `group` is a group of a storage module, or "unused" or
/// "leftovers" for Applications, or "broken" for Startup. `adopt` is false
/// when the module should open on its own Start screen, as for a step that did
/// not finish.
public struct OverviewReview: Equatable, Sendable {
    public var screen: String
    public var group: String?
    public var appKey: String?
    public var adopt: Bool
    public init(screen: String, group: String? = nil, appKey: String? = nil, adopt: Bool = true) {
        self.screen = screen; self.group = group; self.appKey = appKey; self.adopt = adopt
    }
}
