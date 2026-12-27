import Foundation

/// The id of the engine's module of traces: browser history, browser cookies and lists of recent items.
public let privacyModuleID = "privacy"

/// The groups of the module that are a set of files. The Wi-Fi networks are no files and have no items here.
public enum PrivacyGroup {
    public static let history = "browser-history"
    public static let cookies = "browser-cookies"
    public static let recent = "recent-items"
}

extension ItemBody {
    public var isPrivacy: Bool { module == privacyModuleID }

    /// How a row, a question and a report name an item: "Chrome history, Profile 1". The label alone is only the
    /// name of a profile and says nothing about what goes.
    public var privacyName: String {
        label.isEmpty ? title : "\(title), \(label)"
    }

    /// The label a result or a question carries: the whole name for a trace, the engine's label for all else.
    var shownLabel: String { isPrivacy ? privacyName : label }
}

/// The words of the Privacy page. The engine's own words are used wherever it sends them.
public enum PrivacyText {
    public static let intro = "Preen selects nothing here. Look at each line and choose what to remove. Nothing is removed until you press Clean."
    public static let permissionsLink = "See what each app may use"
    /// The line of the first question, before the plan is made.
    public static let nextStep = "The next step shows what this clears."
    public static let trashAnyway = "These items go to the Trash all the same."
    public static let goesToTrash = "These items go to the Trash."
    public static let allowAccess = "Allow Access"

    public static func files(_ n: Int) -> String { n == 1 ? "1 file" : "\(n) files" }

    /// The line under a row's title: the profile, then how many files. A line with no files says only the profile.
    public static func rowDetail(_ item: ItemBody) -> String {
        var parts = item.label.isEmpty ? [] : [DisplayText.safe(item.label)]
        if !item.members.isEmpty { parts.append(files(item.members.count)) }
        return parts.joined(separator: ", ")
    }

    /// The line under a row that cannot be ticked.
    public static func blockedLine(_ item: ItemBody) -> String {
        switch item.blocked {
        case "firefox-history", "hot-journal": DisplayText.safe(item.blockedBy)
        default: "Preen may not move one of its files, so all of it stays."
        }
    }

    /// Reason codes a set of files can end with, or be refused with, and what each means for it.
    public static let reasons: [String: String] = [
        "cancelled": "The clean was stopped before it reached this item.",
        "link": "A link stands where the folder was, so it was left alone.",
        "gone": "These files were already gone.",
        "protected": "Preen does not move one of these files, so nothing was moved.",
        "changed": "The files changed after the scan, so Preen left them alone. Scan again.",
        "open-failed": "Preen could not open the folder safely, so it was left alone.",
        "policy": "The rules do not allow these files to be moved, so they were left alone.",
        "ignored": "It is on the ignore list, so it was left alone.",
        "owner-running": "Its browser is open, so nothing was moved. Quit it and clean again.",
        "owner-unknown": "Preen could not tell whether its browser is open, so it was left alone.",
        "hot-journal": "Its database was not closed properly, so it was left alone.",
        "file-open": "A program still has one of these files open, so nothing was moved.",
        "open-unknown": "Preen could not check that no program uses these files, so nothing was moved.",
        "trash-failed": "A file could not go to the Trash.",
        "changed-during-trash": "A file changed while it went to the Trash, so Preen stopped. Look in the Trash.",
        "log-failed": "Preen could not write its log, so it stopped.",
        "unverified": "It went to the Trash, but Preen was not allowed to look at it there to check it.",
        "panic": "Preen met an unexpected problem with this item. Its log shows what was done.",
        "blocked": "It cannot be cleaned as it is.",
        "partial": "Part of it could not be read, so it was left alone.",
        "needs-confirmation": "It needs a yes of its own, and none was given, so it was left alone.",
    ]

    /// True for a set that moved in part, or left a file in the Trash that changed on the way. It is never done.
    public static func partlyMoved(detail: String) -> Bool {
        detail.hasPrefix("only ") || detail.contains(changedOnTheWay)
    }

    /// The engine's words after the name of a file that changed on its way (TextChangedOnTheWay).
    public static let changedOnTheWay = " changed on the way and is in the Trash"

    /// What the report or the plan says about one item: the sentence for the reason, then the engine's own words. A
    /// set that moved in part says so first, so it never reads as done.
    public static func line(reason: String, detail: String) -> String {
        let said = DisplayText.safe(detail)
        var engine = ResultText.isSentence(said) ? ResultText.sentence(fromDetail: said) : ""
        // A detail that begins with the name of a file keeps its letters.
        if said.contains(changedOnTheWay), !said.hasPrefix("only ") { engine = said + "." }
        if reason.isEmpty { return engine }
        if said.hasPrefix("only ") { return "Only part of it was moved. \(engine)" }
        let base = reasons[reason] ?? ResultText.words(reason: reason)
        return engine.isEmpty ? base : "\(base) \(engine)"
    }
}

/// What the person reads before a set of traces moves, made from the engine's plan and nothing else.
public struct PrivacyPreview: Equatable, Sendable {
    public struct Row: Equatable, Sendable, Identifiable {
        public var id: String
        public var name: String
        public var files: Int
        public var bytes: Int64
    }

    /// One sentence of the plan, once, with the items it is for.
    public struct Note: Equatable, Sendable, Identifiable {
        public var id: String { text }
        public var text: String
        public var names: [String]
    }

    public var rows: [Row] = []
    public var notes: [Note] = []
    /// The items the plan refused, each with its reason.
    public var left: [String] = []
    public var ownerLines: [String] = []
    public var trashLine = ""
    /// Plug-ins are named by their own name and have no count of files.
    public var plugIns = false

    public init(plan: PlanReadyEvent, items: [String: ItemBody], permanent: Bool, ownerNames: [String], plugIns: Bool = false) {
        self.plugIns = plugIns
        var at: [String: Int] = [:]
        for a in plan.accepted {
            let it = items[a.item]
            let name = it.map { plugIns ? ExtensionsText.plugInName($0) : DisplayText.safe($0.privacyName) } ?? "An item"
            rows.append(Row(id: a.item, name: name, files: it?.members.count ?? 0, bytes: it?.sizeOnDisk ?? 0))
            for n in a.notes {
                let text = DisplayText.safe(n)
                if let i = at[text] { notes[i].names.append(name) } else { at[text] = notes.count; notes.append(Note(text: text, names: [name])) }
            }
        }
        left = plan.rejected.map { r in
            let name = items[r.item].map { plugIns ? ExtensionsText.plugInName($0) : DisplayText.safe($0.privacyName) } ?? "An item"
            return "\(name): \(PrivacyText.line(reason: r.reason, detail: r.detail))"
        }
        ownerLines = OwnerQuitText.confirmationLines(names: ownerNames)
        trashLine = permanent ? PrivacyText.trashAnyway : PrivacyText.goesToTrash
    }

    public var title: String {
        if plugIns { return rows.count == 1 ? "Remove this plug-in?" : "Remove these \(rows.count) plug-ins?" }
        return rows.count == 1 ? "Clear this item?" : "Clear these \(rows.count) items?"
    }
    public static let button = "Move to Trash"
}
