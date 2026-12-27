import Foundation

/// A part of an app, or a leftover, that the plan refused or a run did not
/// move, with the reason in words.
public struct StayPart: Equatable, Sendable, Identifiable {
    public var id: String
    /// What kind of part it is, in words.
    public var part: String
    public var path: String
    /// The engine's reason code.
    public var reason: String
    /// The sentence for the reason, or the engine's remark, or the code.
    public var text: String
    /// The same without the engine's remark, for a result that tells the cause once elsewhere. Empty when `text` is
    /// the short form already.
    public var shortText = ""
    /// What the result screen shows under the part.
    public var resultText: String { shortText.isEmpty ? text : shortText }
}

/// What the person asked for one app and what the plan made of it.
public enum AppMode: Equatable, Sendable {
    /// The app and the parts asked for go to the Trash.
    case uninstall
    /// Only data goes to the Trash; the app stays by the person's choice.
    case reset
    /// The person asked for an uninstall and the plan did not accept the app.
    /// Its parts must not run as an uninstall.
    case staysInstalled
}

/// A ticked part that several apps claim. It is never counted under one app.
public struct SharedPart: Equatable, Sendable, Identifiable {
    public var id: String
    public var part: String
    public var path: String
    /// The names of the apps that claim it.
    public var names: [String]
    public var bytes: Int64
    public var accepted: Bool
    /// Why the plan refused it, when it did.
    public var refusal: StayPart?

    /// "Shared by A and B".
    public var label: String {
        let n = names.sorted()
        switch n.count {
        case 0: return "Shared by several apps"
        case 1: return "Shared by \(n[0])"
        default: return "Shared by " + n.dropLast().joined(separator: ", ") + " and " + n[n.count - 1]
        }
    }
}

/// One app named in the confirmation.
public struct AppPlanApp: Equatable, Sendable, Identifiable {
    /// The engine's key for the bundle.
    public var id: String
    public var name: String
    public var appID: String
    /// The bundle's path, or the path of its first part.
    public var path: String
    /// True when another app of the same list has the same shown name, so the
    /// id and path are shown to tell them apart.
    public var showsIdentity = false
    public var mode: AppMode
    /// The ids of the items of this app that the plan accepted.
    public var acceptedIDs: [String]
    public var itemCount: Int
    public var bytes: Int64
    /// Why the plan did not accept the app, when `mode` is `.staysInstalled`.
    public var bundleRefusal: StayPart?
    /// Parts that were asked for and the plan refused.
    public var refused: [StayPart]
    /// Parts of the app that were not asked for.
    public var notSelectedCount: Int
    public var notSelectedBytes: Int64
    /// True when the person said no to moving the app itself, so what is left
    /// is a reset.
    public var bundleDeclined = false

    /// True when at least one part would be accepted, so a reset has something
    /// to do.
    public var resetPossible: Bool { acceptedIDs.contains { $0 != bundleItemID } }
    var bundleItemID = ""
    /// The bundle's size on disk, which the engine's Trash figures include when the app goes to the Trash.
    var bundleBytes: Int64 = 0
    /// For a permanent plan: the engine's own numbers for this app. Nil for a Trash plan.
    public var engineRow: PlanAppTotal?
    /// For a permanent plan: true when the app itself is in the plan and does
    /// not go for good, so it goes to the Trash.
    public var bundleGoesToTrash = false
    /// The plan's action for the app's bundle when it does not go for good: "trash", or the Finder's own action.
    public var bundleAction = ""

    /// What the plan saw of the app's quit, and what it will do about its
    /// permissions and settings. Nil for a plan made without them.
    public var quit: QuitPlanBody?
    public var settings: SettingsPlanBody?
    /// True when the plan accepted the app's bundle with `needs_quit`.
    var needsQuit = false
    /// True when the sheet offers the "Permissions and Settings" tick: an
    /// uninstall, with an engine that can handle them. Never for a reset.
    public var settingsTickable = false
    /// True when the plan was made with this app in `settings_apps`.
    public var settingsOn = false
    /// What the administrator's helper does for this app. Nil for an app the person's own engine moves whole.
    public var root: AppRootPart?

    /// True when the app is open and will be asked to quit first.
    public var willQuit: Bool { mode == .uninstall && (needsQuit || !(quit?.ask.isEmpty ?? true)) }

    /// What the sheet says under the app about its quit, its login items and
    /// its permissions. Empty for a plan made without them.
    public var planLines: [UninstallLine] {
        var out: [UninstallLine] = []
        guard mode != .staysInstalled else { return out }
        var stopped = Set<String>()
        func stop(_ j: JobBody) {
            guard stopped.insert(j.label).inserted else { return }
            out.append(UninstallLine("job:" + j.label, UninstallText.jobLine(j.label), .note))
        }
        if willQuit { out.append(UninstallLine("open", UninstallText.openLine(name), .warn)) }
        // The jobs the run stops are named whether or not the app is open and asked to quit.
        if mode == .uninstall { for j in quit?.jobs ?? [] { stop(j) } }
        guard mode == .uninstall, settingsTickable else { return out }
        guard settingsOn else {
            out.append(UninstallLine("off", UninstallText.settingsOffLine, .note))
            return out
        }
        guard let s = settings else { return out }
        for j in s.stop { stop(j) }
        if s.resetAll {
            out.append(UninstallLine("reset", UninstallText.resetAllLine(s.resetAllText, why: s.why), .note))
        } else if s.reset.isEmpty {
            // "None" is only said when macOS was read: an unreadable list says so.
            out.append(UninstallLine("reset", s.why.isEmpty ? UninstallText.noneToReset : UninstallText.unreadableLine(why: s.why), .note))
        } else {
            out.append(UninstallLine("reset", UninstallText.resetLine(s.reset.map(\.plain)), .note))
        }
        if !s.left.isEmpty {
            out.append(UninstallLine("left", UninstallText.leftLine(s.left.map(\.plain)), .note))
        }
        return out
    }

    /// True when the run resets permissions of this app: an uninstall with the
    /// permissions tick on, and something named to reset.
    public var resetsPermissions: Bool {
        guard mode == .uninstall, settingsTickable, settingsOn, let s = settings else { return false }
        return s.resetAll || !s.reset.isEmpty
    }

    /// "No file of it is left.", said only when nothing else is left for the
    /// person: not when System Settings holds something of it, and not when
    /// its permissions and settings were switched off.
    public var nothingLeftLine: String? {
        guard mode == .uninstall, refused.isEmpty, notSelectedCount == 0 else { return nil }
        if !leftPanes.isEmpty || (settingsTickable && !settingsOn) { return nil }
        return "No file of it is left."
    }

    /// The pages of System Settings that hold what Preen leaves for the person.
    public var leftPanes: [SettingsLeftBody] { settingsOn ? (settings?.left ?? []) : [] }

    /// For a reset that follows a No to moving the app, in a permanent plan: what the
    /// engine's row says happens to the parts. Nil for a Trash plan.
    public var declinedPermanentText: String? {
        guard let r = engineRow, bundleDeclined else { return nil }
        if r.deleteItems > 0 {
            return "You said no to removing the app itself, so it stays installed. This is a reset: the parts listed are deleted permanently and cannot be put back."
        }
        return "You said no to removing the app itself, so it stays installed. This is a reset: only its data is removed, as said above."
    }

    /// The sentences of a permanent plan for this app, from the engine's
    /// numbers: what is deleted for good, what goes to the Trash with it, and
    /// what the app itself does. Empty for a Trash plan.
    public var permanentLines: [String] {
        guard let r = engineRow, mode != .staysInstalled else { return [] }
        var out: [String] = []
        if r.deleteItems > 0 { out.append("Deleted permanently: \(Self.itemsText(r.deleteItems)), \(Self.size(r.deleteBytes)).") }
        // The reason is the plan's own: the action it gave the app's bundle.
        if bundleGoesToTrash {
            out.append(bundleAction == "trash"
                ? "The app goes to the Trash. It is not deleted permanently."
                : "The app goes through the Finder, so it goes to the Trash. It is not deleted permanently.")
        }
        // The engine counts the app itself among what goes to the Trash; the line above already names it.
        let others = r.trashCount - (bundleGoesToTrash ? 1 : 0)
        let otherBytes = max(0, r.trashBytes - (bundleGoesToTrash ? bundleBytes : 0))
        if others > 0 {
            if bundleGoesToTrash && r.deleteItems == 0 {
                out.append("Its data goes with it to the Trash: \(Self.itemsText(others)), \(Self.size(otherBytes)).")
            } else {
                out.append("Goes to the Trash with it: \(Self.itemsText(others)), \(Self.size(otherBytes)).")
            }
        }
        return out
    }

    /// The line that names the app once.
    public var headline: String {
        if let r = engineRow, mode != .staysInstalled {
            let n = r.deleteItems + r.trashCount, b = r.deleteBytes + r.trashBytes
            switch mode {
            case .uninstall: return "Uninstall \(name): \(Self.itemsText(n)), \(Self.size(b))"
            default: return n == 0 ? "Nothing of \(name) is removed" : "Reset \(name): \(Self.itemsText(n)), \(Self.size(b))"
            }
        }
        return switch mode {
        case .uninstall: "Uninstall \(name): \(Self.itemsText(itemCount)), \(Self.size(bytes))"
        case .reset:
            itemCount == 0 ? "Nothing of \(name) goes to the Trash"
                           : "Reset \(name): \(Self.itemsText(itemCount)), \(Self.size(bytes))"
        case .staysInstalled: "\(name) cannot be uninstalled"
        }
    }

    static func itemsText(_ n: Int) -> String { n == 1 ? "1 item" : "\(n) items" }
    static func size(_ b: Int64) -> String { SizeText.format(b) }
}

/// The engine's numbers for a permanent plan, as `plan_ready` gave them. Nothing is added up here.
public struct PermanentFacts: Equatable, Sendable {
    /// The items the plan deletes for good, and their size on disk: the count the yes is for.
    public var count: Int
    public var bytes: Int64
    /// The items that go to the Trash in the same run, and their size.
    public var trashCount: Int
    public var trashBytes: Int64
    /// The row of the parts that several apps claim, which always go to the Trash.
    public var shared: PlanAppTotal?

    public init(plan: PlanReadyEvent) {
        // Whatever a plan deletes by another way is lost just as much, so the yes counts it too.
        let plain = plan.totals.filter { $0.action == "delete" || $0.action == "command" }
        count = plan.permanentItems + plain.reduce(0) { $0 + $1.items }
        bytes = plan.permanentBytes + plain.reduce(0) { $0 + $1.bytes }
        trashCount = plan.trashCount; trashBytes = plan.trashBytes
        shared = plan.apps.first { $0.shared }
    }
}

/// What the confirmation says before anything runs.
public struct AppPlanPreview: Equatable, Sendable {
    public var apps: [AppPlanApp]
    /// Ticked parts that several apps claim, each on its own line.
    public var shared: [SharedPart]
    /// Accepted leftovers, and accepted items that belong to no listed app.
    public var leftoverCount: Int
    public var leftoverBytes: Int64
    /// Leftovers, and items of no listed app, that the plan refused.
    public var otherRefused: [StayPart]
    public var dryRun: Bool
    /// For a permanent plan: the engine's numbers. Nil for a Trash plan.
    public var permanent: PermanentFacts?
    /// True when the plan could not be read: it is a permanent plan and an app
    /// that runs has no row of the engine. Such a plan is never shown or run.
    public var planUnreadable = false
    /// Of the leftovers and other items above, how many the plan deletes for good, in a permanent plan.
    public var leftoverGoodCount = 0
    public var leftoverGoodBytes: Int64 = 0

    /// True for a real run that deletes for good: its yes names what cannot be undone.
    public var isPermanentRun: Bool { permanent != nil && !dryRun }

    /// The apps the plan was made to quit and the apps whose permissions and
    /// settings go with them. A run restates exactly these.
    public var quitApps: [String] = []
    public var settingsApps: [String] = []
    /// The apps that will be asked to quit first.
    public var quitting: [AppPlanApp] { apps.filter(\.willQuit) }

    /// The title of the confirmation: what the run does to the apps.
    public var sheetTitle: String {
        if !canRun {
            let s = stayingInstalled
            return s.count == 1 ? "\(s[0].name) cannot be uninstalled" : "Some apps cannot be uninstalled"
        }
        if let f = permanent, !dryRun {
            return f.count == 0 ? "Nothing here is deleted permanently"
                                : "Delete \(PermanentPreview.items(f.count)) (\(SizeText.format(f.bytes))) permanently?"
        }
        if dryRun { return permanent != nil ? "What a permanent clean would do" : "What a clean would do" }
        if apps.count == 1, apps[0].mode == .uninstall, quitting.isEmpty, permanent == nil { return "Uninstall \(apps[0].name)?" }
        if quitting.count == 1, apps.count == 1, permanent == nil { return UninstallText.quitTitle(quitting[0].name) }
        return Self.question(uninstalls: apps.filter { $0.mode == .uninstall }.count,
                             resets: apps.filter { $0.mode == .reset }.count, other: totalCount)
    }

    /// "Uninstall 2 apps?", "Reset 1 app?", "Uninstall 2 apps and reset 1?", or the count of items.
    static func question(uninstalls u: Int, resets r: Int, other: Int) -> String {
        func count(_ n: Int) -> String { n == 1 ? "1 app" : "\(n) apps" }
        switch (u, r) {
        case (0, 0): return "Clean \(PermanentPreview.items(other))?"
        case (_, 0): return "Uninstall \(count(u))?"
        case (0, _): return "Reset \(count(r))?"
        default: return "Uninstall \(count(u)) and reset \(r)?"
        }
    }

    /// For several apps in one plan: the totals at the top, said once. Nil for one app or none.
    public var totalsLine: String? {
        let n = apps.filter { $0.mode != .staysInstalled }.count
        guard n > 1, canRun else { return nil }
        return "\(n) apps in all: \(totalCount == 1 ? "1 item" : "\(totalCount) items"), \(SizeText.format(totalBytes))."
    }

    /// The sentences under the title of a permanent plan.
    public var introLines: [String] {
        let resets = apps.contains(where: \.resetsPermissions)
        guard let f = permanent else {
            var lines = [dryRun
                ? "Dry run: nothing will be moved. A real clean would move everything to the Trash."
                : (resets ? UninstallText.filesGoToTrash : "Everything goes to the Trash, so you can put it back.")]
            if resets { lines.append(UninstallText.resetCannotBeUndone) }
            return lines
        }
        var out: [String] = []
        if dryRun {
            out.append("Dry run: nothing will be removed. This is what a real permanent clean would do.")
        } else if f.count > 0 {
            out.append(RemovalText.cannotBeUndone)
        }
        if f.trashCount > 0 {
            out.append("These still go to the Trash: \(PermanentPreview.items(f.trashCount)), \(SizeText.format(f.trashBytes)).")
        }
        if apps.contains(where: { $0.root != nil }) { out.append(AppRootText.permanentNote) }
        if resets { out.append(UninstallText.resetCannotBeUndone) }
        return out
    }

    /// The label of the button that goes on. When something is deleted permanently
    /// the yes says so: "Delete 1.03 GB Permanently". "Clean" only when nothing is.
    public var actionLabel: String {
        if dryRun { return "Run Dry Run" }
        let lead = quitting.isEmpty ? "" : "Quit and "
        if let f = permanent { return lead + (f.count == 0 ? "Clean" : "Delete \(SizeText.format(f.bytes)) Permanently") }
        let u = apps.filter { $0.mode == .uninstall }.count, r = apps.filter { $0.mode == .reset }.count
        func count(_ n: Int) -> String { n == 1 ? "1 App" : "\(n) Apps" }
        switch (u, r) {
        case (0, 0): return lead + "Clean \(SizeText.format(totalBytes))"
        case (_, 0): return quitting.isEmpty ? "Uninstall \(count(u))" : (u == 1 ? UninstallText.quitAndUninstall : "\(UninstallText.quitAndUninstall) \(count(u))")
        case (0, _): return "Reset \(count(r))"
        default: return lead + "Clean \(SizeText.format(totalBytes))"
        }
    }

    /// False while any app would stay installed: its parts must not run as an
    /// uninstall, so the person goes back or chooses Reset for it.
    public var canRun: Bool { !apps.contains { $0.mode == .staysInstalled } }
    public var stayingInstalled: [AppPlanApp] { apps.filter { $0.mode == .staysInstalled } }

    public var totalCount: Int {
        apps.reduce(0) { $0 + $1.itemCount } + leftoverCount + shared.filter(\.accepted).count
    }
    public var totalBytes: Int64 {
        apps.reduce(0) { $0 + $1.bytes } + leftoverBytes + shared.filter(\.accepted).reduce(0) { $0 + $1.bytes }
    }
}

/// What a run (or a dry run) did for one app.
public struct AppOutcome: Equatable, Sendable, Identifiable {
    public var id: String
    public var name: String
    public var appID: String
    public var path: String
    public var showsIdentity = false
    public var mode: AppMode
    public var dryRun: Bool
    /// True when the app was uninstalled (its bundle's result is `trashed`), or
    /// a reset moved at least one part and every accepted part.
    public var done: Bool
    /// The reason code of the bundle (uninstall) or of the first part that did
    /// not move (reset). Empty when done.
    public var reason: String
    /// The sentence for the reason.
    public var reasonText: String
    /// How many of its items went to the Trash.
    public var inTrash: Int
    /// True when the app itself went to the Trash (or would, in a dry run).
    public var bundleTrashed = false
    /// How many of its items the run deleted for good (or would, in a dry run).
    public var deletedPermanently = 0
    /// True for a run of a permanent plan.
    public var permanentPlan = false
    /// True when part of the app was deleted for good and the rest is still there: the app is damaged.
    public var damaged = false
    /// The engine's words for it.
    public var damagedDetail = ""
    /// How many accepted items have no result.
    public var unreported: Int
    /// How many items the plan accepted for the app.
    public var acceptedCount: Int
    /// True when the bundle was in the plan and has no result.
    public var bundleUnreported = false
    /// Parts that stay behind: refused by the plan or not moved by the run.
    public var stays: [StayPart]
    public var notSelectedCount: Int
    public var notSelectedBytes: Int64
    /// What the quit, the login items and the permissions of the app came to,
    /// in words. Empty for a run that handled none of them.
    public var lines: [UninstallLine] = []
    /// True when the app was asked to quit and did not, or Preen did not ask:
    /// nothing of it was removed.
    public var leftWhole = false
    /// How the engine says the app ended (`app_done`): `uninstalled`, `would-uninstall` or `not-uninstalled`, and its note
    /// for an app that was not, said as sent.
    public var engineState = ""
    public var engineNote = ""
    /// The page of System Settings that holds what the person does next, for a reason that has one, and what its button says.
    public var paneKey: String?
    public var paneTitle = ""
    /// True when the helper moved part of the app.
    public var byAdministrator = false
    /// The ids of the items the card covers: what the plan accepted and what it refused. The lists below the card
    /// name them with a short reason, since the card tells the cause.
    public var itemIDs: [String] = []

    /// The cause of an app that did not end well, said once: the engine's own sentence when it sent one, else the
    /// sentence of the reason. Empty for an app that ended well.
    public var cause: String {
        // An app that ended well may still have a note: files of it that stayed.
        if done || isUnknown { return engineNote }
        if !reasonText.isEmpty { return reasonText }
        return engineCause.isEmpty ? "" : ResultText.sentence(fromDetail: engineCause)
    }

    /// The cause inside the engine's note "not uninstalled; <cause>". Empty for the plain "not uninstalled".
    var engineCause: String {
        let n = engineNote.trimmingCharacters(in: CharacterSet(charactersIn: ". "))
        let lead = "not uninstalled"
        guard n.lowercased().hasPrefix(lead) else { return n }
        return String(n.dropFirst(lead.count)).trimmingCharacters(in: CharacterSet(charactersIn: ";: "))
    }

    /// The engine's sentence about the jobs it stopped before the app turned out to stay.
    public var stoppedText = ""
    /// The engine's words for why the files stayed, from the result of a part left because the app stayed. Said once.
    public var staysDetail = ""
    /// The paths that stayed on this Mac after the app was uninstalled: files under /Library, and parts that failed after
    /// the bundle moved. Shown once, as a quiet list.
    public var leftOnMac: [String] = []

    /// The second line of the card of an app that did not end well: what was done anyway. The state of its files, then
    /// the jobs that were stopped. Empty for an app that ended well.
    public var afterLine: String {
        guard !done, !isUnknown, !damaged, deletedPermanently == 0, (!bundleUnreported || leftWhole) else { return "" }
        var parts: [String] = []
        let would = dryRun
        if leftWhole && mode == .uninstall {
            parts.append(would ? "It would be left whole." : "It was left whole and nothing of it was removed.")
        } else if permanentPlan && inTrash == 0 && unreported == 0 {
            parts.append(would ? "None of its files would be removed." : "None of its files were removed.")
        } else if inTrash > 0 {
            parts.append(unreported > 0 ? "Some of its files are in the Trash, and no result was received for others."
                                        : (would ? "Some of its files would go to the Trash." : "Its files are in the Trash."))
        } else if unreported > 0 {
            parts.append("No result was received for its items. Preen's log has what was done.")
        } else if ResultText.isSentence(staysDetail) {
            parts.append(ResultText.sentence(fromDetail: staysDetail))
        } else {
            parts.append(would ? "None of its files would be moved." : "None of its files were moved.")
        }
        if !stoppedText.isEmpty { parts.append(ResultText.sentence(fromDetail: stoppedText)) }
        return parts.joined(separator: " ")
    }

    /// True for an app that did not end well but whose run changed nothing on the Mac: a refusal. The window shows it as
    /// a quiet line, not as a warning.
    public var quiet: Bool { !done && !isUnknown && !damaged && inTrash == 0 && deletedPermanently == 0 && unreported == 0 }

    /// A real run whose helper call ended without an answer: what happened to the app is not known.
    public var isUnknown: Bool { engineState == AppRootText.unknownState }

    public var headline: String {
        let would = dryRun
        if isUnknown { return "It is not known whether \(name) was uninstalled" }
        if damaged { return damagedHeadline }
        if leftWhole && mode == .uninstall {
            return would ? "\(name) would not be uninstalled" : "\(name) was not uninstalled"
        }
        if deletedPermanently > 0 { return permanentHeadline }
        switch (mode, done) {
        case (.uninstall, true):
            return would ? "\(name) would be uninstalled and go to the Trash" : "\(name) was uninstalled and is in the Trash"
        case (.reset, true):
            return would ? "\(name) would be reset: its data would go to the Trash" : "\(name) was reset: its data is in the Trash"
        case (.uninstall, false):
            if bundleUnreported { return "\(name) may not be uninstalled" }
            return would ? "\(name) would not be uninstalled" : "\(name) was not uninstalled"
        default:
            if acceptedCount == 0 { return would ? "Nothing of \(name) would be moved" : "\(name) was not reset" }
            return would ? "\(name) would not be fully reset" : "\(name) was not fully reset"
        }
    }

    /// The headline of an app that was partly deleted: the engine's detail, which says it cannot be put back.
    private var damagedHeadline: String {
        let d = damagedDetail.isEmpty
            ? "part of it was deleted and cannot be put back; remove the rest in Finder"
            : damagedDetail
        return "\(name) is damaged: \(d)"
    }

    /// The headline when part of the app was deleted for good.
    private var permanentHeadline: String {
        let would = dryRun
        // The app is named on its own when it is in the Trash, so it is not counted again.
        let others = inTrash - (bundleTrashed ? 1 : 0)
        let rest: String = others > 0
            ? (would ? ", and \(others == 1 ? "1 item would go" : "\(others) items would go") to the Trash"
                     : ", and \(others == 1 ? "1 item went" : "\(others) items went") to the Trash")
            : ""
        if mode == .uninstall && done && bundleTrashed {
            return would ? "\(name) would be uninstalled and go to the Trash; its data would be deleted permanently\(rest)"
                         : "\(name) was uninstalled and is in the Trash; its data was deleted permanently\(rest)"
        }
        switch (mode, done) {
        case (.uninstall, true):
            return would ? "\(name) would be uninstalled and deleted permanently\(rest)" : "\(name) was uninstalled and deleted permanently\(rest)"
        case (.reset, true):
            return would ? "\(name) would be reset: its data would be deleted permanently\(rest)" : "\(name) was reset: its data was deleted permanently\(rest)"
        case (.uninstall, false):
            return would ? "\(name) would not be uninstalled; its data would be deleted permanently\(rest)"
                         : "\(name) was not uninstalled; its data was deleted permanently\(rest)"
        default:
            return would ? "\(name) would not be fully reset; part of its data would be deleted permanently\(rest)"
                         : "\(name) was not fully reset; part of its data was deleted permanently\(rest)"
        }
    }

}

/// Decimal sizes as the window shows them: three significant digits
/// (1.84 GB, 48.2 GB, 620 MB), so figures on one screen line up.
public enum SizeText {
    public static func format(_ bytes: Int64) -> String {
        if bytes < 1_000 { return bytes == 1 ? "1 byte" : "\(max(0, bytes)) bytes" }
        let units = ["KB", "MB", "GB", "TB", "PB"]
        var value = Double(bytes) / 1_000
        var i = 0
        while true {
            let places = value < 10 ? 2 : (value < 100 ? 1 : 0)
            let text = String(format: "%.\(places)f", value)
            if Double(text) ?? 0 < 1_000 || i == units.count - 1 { return "\(text) \(units[i])" }
            value /= 1_000; i += 1
        }
    }
}

public enum AppPlan {
    /// The sentence for a reason of the plan or a run: the command line's, then
    /// the shared table of sentences. A code is never shown.
    static func reasonText(_ reason: String, detail: String, isBundle: Bool) -> String {
        if let s = AppText.reason(reason, detail: detail, isBundle: isBundle) { return s }
        // One path for every reason: the table of sentences, never the code.
        return ResultText.text(reason: reason, detail: detail)
    }

    /// The sentence for a reason with no engine remark after it: what a list under a card shows, since the card tells the
    /// cause once.
    static func shortReasonText(_ reason: String, detail: String, isBundle: Bool) -> String {
        if reason == "quit-refused" || reason == "this-session" { return reasonText(reason, detail: detail, isBundle: isBundle) }
        if let s = AppText.reason(reason, isBundle: isBundle) { return s }
        return ResultText.short(reason: reason, detail: detail)
    }

    private struct Parsed {
        var byID: [String: ItemBody]
        var keys: [String]            // apps named by items that carry their own key, in first-seen order
        var bundle: [String: ItemBody]
        var names: [String: String]   // every app of the scan, by key
    }

    private static func parse(items: [ItemBody], requested: [String]) -> Parsed {
        var byID: [String: ItemBody] = [:]
        for i in items { byID[i.id] = i }
        var bundle: [String: ItemBody] = [:]
        var names: [String: String] = [:]
        for i in items where !i.appKey.isEmpty && i.isAppItem {
            if i.part == "bundle" { bundle[i.appKey] = i }
            if names[i.appKey] == nil || i.part == "bundle", !i.appName.isEmpty { names[i.appKey] = AppText.visible(i.appName) }
        }
        var keys: [String] = []
        for id in requested {
            guard let it = byID[id], it.isAppItem, !AppList.isLeftover(it), !it.appKey.isEmpty else { continue }
            if !keys.contains(it.appKey) { keys.append(it.appKey) }
        }
        return Parsed(byID: byID, keys: keys, bundle: bundle, names: names)
    }

    /// The items of an app that the plan or the run covers: its own parts and
    /// the parts it shares. The bundle is not among them.
    private static func partsOf(_ key: String, in items: [ItemBody]) -> [ItemBody] {
        items.filter { $0.isAppItem && $0.part != "bundle" && !AppList.isLeftover($0)
            && ($0.appKey == key || ($0.appKey.isEmpty && $0.appKeys.contains(key))) }
    }

    /// The confirmation's view of a plan. `declined` holds the keys of apps
    /// whose bundle the person answered No to.
    public static func preview(items: [ItemBody], requested: [String], accepted: [String],
                               rejected: [RejectedBody], dryRun: Bool, declined: Set<String> = [],
                               plan: PlanReadyEvent? = nil, quitApps: [String] = [], settingsApps: [String] = [],
                               uninstallCapable: Bool = false) -> AppPlanPreview {
        let p = parse(items: items, requested: requested)
        let permanentPlan = plan.map { $0.removal == PlanReadyEvent.permanentAction || $0.removal == Removal.deletePermanently.rawValue } ?? false
        let rows = Dictionary((plan?.apps ?? []).filter { !$0.shared }.map { ($0.key, $0) }, uniquingKeysWith: { a, _ in a })
        let actions = Dictionary((plan?.accepted ?? []).map { ($0.item, $0.action) }, uniquingKeysWith: { a, _ in a })
        let asked = Set(requested), ok = Set(accepted)
        let helperAccepted = Set((plan?.accepted ?? []).filter { $0.by == administratorBy }.map(\.item))
        var no: [String: RejectedBody] = [:]
        // An item the person's engine and the helper both refused shows the helper's reason: it is the later and the last word.
        for r in rejected where no[r.item] == nil || r.by == administratorBy { no[r.item] = r }
        func stay(_ it: ItemBody, _ r: RejectedBody) -> StayPart {
            StayPart(id: it.id, part: AppText.part(it.part), path: it.path, reason: r.reason,
                     text: reasonText(r.reason, detail: r.detail, isBundle: it.part == "bundle"),
                     shortText: shortReasonText(r.reason, detail: r.detail, isBundle: it.part == "bundle"))
        }

        var handled = Set<String>()
        var apps: [AppPlanApp] = []
        for key in p.keys {
            let b = p.bundle[key]
            let wantsBundle = b.map { asked.contains($0.id) } ?? false
            var ids: [String] = []
            var bytes: Int64 = 0
            var refused: [StayPart] = []
            var notCount = 0
            var notBytes: Int64 = 0
            var refusal: StayPart?
            if let b, wantsBundle {
                handled.insert(b.id)
                if ok.contains(b.id) { ids.append(b.id); bytes += b.sizeOnDisk }
                else if let r = no[b.id] { refusal = stay(b, r) }
                else {
                    refusal = StayPart(id: b.id, part: AppText.part(b.part), path: b.path, reason: "not-in-plan",
                                       text: "The plan did not include the app.")
                }
            }
            let mine = partsOf(key, in: items)
            for it in mine {
                // A file under /Library is never moved by this program: it always
                // stays behind, with the plan's words for it.
                if AppText.isSystem(it), !it.appKey.isEmpty {
                    handled.insert(it.id)
                    // The helper, run as administrator, accepted it in the one plan: it is part of the uninstall.
                    if ok.contains(it.id), helperAccepted.contains(it.id) { ids.append(it.id); bytes += it.sizeOnDisk; continue }
                    refused.append(no[it.id].map { stay(it, $0) }
                        ?? StayPart(id: it.id, part: AppText.part(it.part), path: it.path, reason: "needs-admin",
                                    text: AppText.systemFileSentence))
                    continue
                }
                if !it.appKey.isEmpty {
                    handled.insert(it.id)
                    if ok.contains(it.id) { ids.append(it.id); bytes += it.sizeOnDisk }
                    else if let r = no[it.id] { refused.append(stay(it, r)) }
                    else if !asked.contains(it.id) { notCount += 1; notBytes += it.sizeOnDisk }
                } else if !asked.contains(it.id) {
                    notCount += 1; notBytes += it.sizeOnDisk
                }
            }
            refused.sort { $0.path < $1.path }
            let first = b ?? mine.first { !$0.appKey.isEmpty }
            let name = AppText.visible(first?.appName ?? "")
            let mode: AppMode = wantsBundle ? (refusal == nil ? .uninstall : .staysInstalled) : .reset
            var app = AppPlanApp(id: key, name: name.isEmpty ? "Unnamed app" : name,
                                 appID: AppText.visible(first?.app ?? ""), path: first?.path ?? "", mode: mode,
                                 acceptedIDs: ids, itemCount: ids.count, bytes: bytes, bundleRefusal: refusal,
                                 refused: refused, notSelectedCount: notCount, notSelectedBytes: notBytes)
            app.bundleItemID = b?.id ?? ""
            app.bundleBytes = b?.sizeOnDisk ?? 0
            app.quit = plan?.quits.first { $0.appKey == key }
            app.settings = plan?.settings.first { $0.appKey == key }
            if let b, let a = plan?.accepted.first(where: { $0.item == b.id }) { app.needsQuit = a.needsQuit }
            app.settingsTickable = uninstallCapable && mode == .uninstall
            app.settingsOn = settingsApps.contains(key)
            app.bundleDeclined = mode == .reset && declined.contains(key)
            if let plan, mode == .uninstall { app.root = AppRootPart.make(key: key, plan: plan, byID: p.byID, acceptedIDs: ids) }
            if permanentPlan {
                app.engineRow = rows[key]
                if mode == .uninstall, let b, let act = actions[b.id], act != PlanReadyEvent.permanentAction {
                    app.bundleGoesToTrash = true
                    app.bundleAction = act
                }
            }
            apps.append(app)
        }
        apps.sort { a, b in
            let c = a.name.localizedCaseInsensitiveCompare(b.name)
            return c == .orderedSame ? a.id < b.id : c == .orderedAscending
        }
        let count = Dictionary(apps.map { ($0.name.lowercased(), 1) }, uniquingKeysWith: +)
        for i in apps.indices where (count[apps[i].name.lowercased()] ?? 0) > 1 { apps[i].showsIdentity = true }

        // Ticked parts that several apps claim, then leftovers and anything
        // else of the module that belongs to no listed app.
        var shared: [SharedPart] = []
        var other = 0
        var otherBytes: Int64 = 0
        var otherRefused: [StayPart] = []
        for id in requested where !handled.contains(id) {
            guard let it = p.byID[id], it.isAppItem || AppList.isLeftover(it) else { continue }
            let names = it.appKeys.compactMap { p.names[$0] }
            if it.appKey.isEmpty, !names.isEmpty, !AppList.isLeftover(it) {
                shared.append(SharedPart(id: id, part: AppText.part(it.part), path: it.path, names: names,
                                         bytes: it.sizeOnDisk, accepted: ok.contains(id), refusal: no[id].map { stay(it, $0) }))
            } else if ok.contains(id) {
                other += 1; otherBytes += it.sizeOnDisk
            } else if let r = no[id] {
                otherRefused.append(stay(it, r))
            }
        }
        shared.sort { $0.path < $1.path }
        otherRefused.sort { $0.path < $1.path }
        var preview = AppPlanPreview(apps: apps, shared: shared, leftoverCount: other, leftoverBytes: otherBytes,
                                     otherRefused: otherRefused, dryRun: dryRun)
        preview.quitApps = quitApps; preview.settingsApps = settingsApps
        if permanentPlan, let plan {
            preview.permanent = PermanentFacts(plan: plan)
            preview.planUnreadable = apps.contains { $0.mode != .staysInstalled && $0.engineRow == nil }
            for id in requested where !handled.contains(id) && ok.contains(id) && actions[id] == PlanReadyEvent.permanentAction {
                guard let it = p.byID[id], it.isAppItem || AppList.isLeftover(it) else { continue }
                preview.leftoverGoodCount += 1; preview.leftoverGoodBytes += it.sizeOnDisk
            }
        }
        return preview
    }

    /// What a run or a dry run did, app by app, from the `result` events. An
    /// app is uninstalled only when its bundle's result is `trashed`. A reset is
    /// done only when it had an accepted part and every accepted part ended
    /// `trashed`. An item with no result is said to have none: after an
    /// interrupted run the app cannot know what happened to it.
    public static func outcomes(items: [ItemBody], requested: [String], accepted: [String],
                                rejected: [RejectedBody], results: [ItemOutcome], dryRun: Bool,
                                declined: Set<String> = [], plan: PlanReadyEvent? = nil,
                                quits: [UninstallQuitEvent] = [], settings: [SettingsDoneEvent] = [],
                                appDone: [AppDoneEvent] = []) -> [AppOutcome] {
        let pv = preview(items: items, requested: requested, accepted: accepted, rejected: rejected,
                         dryRun: dryRun, declined: declined, plan: plan)
        var by: [String: ItemOutcome] = [:]
        for r in results { by[r.itemID] = r }
        let byID = Dictionary(items.map { ($0.id, $0) }, uniquingKeysWith: { a, _ in a })
        var out: [AppOutcome] = []
        for app in pv.apps where app.mode != .staysInstalled {
            var stays = app.refused
            var inTrash = 0, unreported = 0, forGood = 0
            var bundleMoved = false, bundleTrashed = false, bundleUnreported = false
            var bundleWhy = "", partWhy = "", partWords = "", bundleWords = ""
            var damagedDetail = "", isDamaged = false, bundleStopped = "", staysDetail = ""
            var allPartsTrashed = true
            var pane: String?
            var byAdmin = false
            for id in app.acceptedIDs {
                guard let it = byID[id] else { continue }
                let isBundle = it.part == "bundle"
                if let r = by[id], r.isSystem { byAdmin = true }
                guard let r = by[id] else {
                    unreported += 1
                    if isBundle { bundleUnreported = true; bundleWhy = "no-result"; bundleWords = reasonText("no-result", detail: "", isBundle: true) }
                    else {
                        allPartsTrashed = false
                        if partWhy.isEmpty { partWhy = "no-result"; partWords = reasonText("no-result", detail: "", isBundle: false) }
                        stays.append(StayPart(id: id, part: AppText.part(it.part), path: it.path, reason: "no-result",
                                              text: reasonText("no-result", detail: "", isBundle: false)))
                    }
                    continue
                }
                // "changed-to-trash": it was to be deleted and went to the Trash, so it did move.
                if r.state == "trashed" && (r.reason.isEmpty || r.reason == "changed-to-trash") {
                    inTrash += 1
                    if isBundle { bundleMoved = true; bundleTrashed = true }
                    continue
                }
                // An item the run deleted for good counts as gone, as one moved to the Trash does.
                if r.state == "deleted" && r.reason.isEmpty && r.action == PlanReadyEvent.permanentAction {
                    forGood += 1
                    if isBundle { bundleMoved = true }
                    continue
                }
                let why = r.reason.isEmpty ? r.state : r.reason
                var words = reasonText(why, detail: r.detail, isBundle: isBundle)
                if isBundle {
                    if !r.stoppedText.isEmpty { bundleStopped = r.stoppedText }
                    // The helper refused the app because macOS asks first: the person switches Preen on in App Management.
                    if why == "app-management" { pane = AppRootText.appManagementPane }
                    // The helper says an app's own background item still runs: its words, and the page where it is switched off.
                    if why == "owner-running", r.isSystem, ResultText.ownerName(r.detail) == nil, ResultText.isSentence(r.detail) {
                        words = ResultText.sentence(fromDetail: AppText.visible(r.detail))
                        pane = AppRootText.backgroundItemsPane
                    }
                    bundleWhy = why; bundleWords = words
                    // A bundle that failed part way: some of the app is gone for good and it cannot be put back.
                    if r.state == "failed" && r.reason == "incomplete" && r.bytes > 0 { isDamaged = true; damagedDetail = r.detail }
                    continue
                }
                allPartsTrashed = false
                if partWhy.isEmpty { partWhy = why; partWords = words }
                // A part left alone because the app stayed is said once, in the card's line about its files.
                if r.reason == "app-stays", staysDetail.isEmpty { staysDetail = r.detail }
                let fine = r.state == "skipped" && (r.reason == "gone" || r.reason == "ignored" || r.reason == "app-stays")
                if !fine {
                    stays.append(StayPart(id: id, part: AppText.part(it.part), path: it.path, reason: why, text: words,
                                          shortText: shortReasonText(why, detail: r.detail, isBundle: false)))
                }
            }
            stays.sort { $0.path < $1.path }
            let done = app.mode == .uninstall ? bundleMoved : (app.itemCount > 0 && allPartsTrashed && unreported == 0)
            let reason = done ? "" : (app.mode == .uninstall ? bundleWhy : partWhy)
            let words = done ? "" : (app.mode == .uninstall ? bundleWords : partWords)
            var o = AppOutcome(id: app.id, name: app.name, appID: app.appID, path: app.path, mode: app.mode,
                               dryRun: dryRun, done: done, reason: reason, reasonText: words, inTrash: inTrash,
                               unreported: unreported, acceptedCount: app.itemCount, stays: stays,
                               notSelectedCount: app.notSelectedCount, notSelectedBytes: app.notSelectedBytes)
            o.deletedPermanently = forGood
            o.permanentPlan = pv.permanent != nil
            o.bundleTrashed = bundleTrashed
            o.itemIDs = app.acceptedIDs + app.refused.map(\.id)
            if isDamaged && app.mode == .uninstall {
                o.damaged = true
                o.damagedDetail = damagedDetail
            }
            let mine = quits.filter { $0.appKey == app.id }
            o.lines = mine.flatMap { UninstallText.lines($0) } + settings.filter { $0.appKey == app.id }.flatMap { UninstallText.lines($0) }
            o.leftWhole = mine.contains { $0.state == "skipped" || $0.state == "refused" }
            o.showsIdentity = app.showsIdentity
            o.byAdministrator = byAdmin
            if let ev = appDone.last(where: { $0.appKey == app.id }) {
                o.engineState = ev.state
                if !ev.stoppedText.isEmpty { bundleStopped = ev.stoppedText }
                o.leftOnMac = ev.left
                o.engineNote = ev.note.isEmpty ? "" : AppRootText.note(ev.note, appName: app.name)
                // The engine's note says it all: the failed lines of an app with no answer are not listed as parts left behind.
                if o.isUnknown { o.reasonText = ""; o.stays = [] }
            }
            if !done, let pane {
                o.paneKey = pane
                o.paneTitle = pane == AppRootText.appManagementPane ? AppRootText.openAppManagement : AppRootText.openBackgroundItems
            }
            o.stoppedText = bundleStopped
            o.staysDetail = staysDetail
            o.bundleUnreported = bundleUnreported && app.mode == .uninstall
            out.append(o)
        }
        return out
    }
}
