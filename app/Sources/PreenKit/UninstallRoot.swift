import Foundation

/// The words and the arithmetic of the uninstall that the administrator helper finishes (capability
/// `uninstall-root`): the app row, the one confirmation and the result. The engine decides every fact; these only word
/// them and collect them for one app. Nothing is added up that the engine counted.
/// "1 file", "3 files".
private func count(_ n: Int, _ one: String, _ many: String) -> String { n == 1 ? "1 \(one)" : "\(n) \(many)" }

public enum AppRootText {
    /// A bundle macOS keeps: listed, never offered, no button.
    public static let macos = "macOS keeps this app. It cannot be removed."
    public static let otherPerson = "This app belongs to another account on this Mac, so Preen leaves it alone."
    public static let unreadable = "Preen could not read the folders of this app, so it does not offer it."
    public static let startupLocked = "A startup item of this app cannot be switched off by Preen, so the app stays."
    public static let showInFinder = "Show in Finder"
    public static let openExtensions = "Open Login Items and Extensions"
    public static let openAppManagement = "Open App Management"
    public static let openBackgroundItems = "Open Login Items and Extensions"

    /// The row of an app that root owns, or of a system file a gone app left, when the helper is ready and the scan had
    /// no administrator part: a failure of that scan, said as one.
    public static let tookNoPart = "Preen's helper took no part in this scan."

    /// The line of an app that root owns while no root part is linked to it. It cannot be ticked. With the helper ready,
    /// a new scan links it.
    public static func needsHelperLine(ready: Bool) -> String {
        ready ? tookNoPart
              : "An administrator must remove this app. Switch on Preen's helper, then scan again."
    }

    /// The scan note that says the helper is ready now but the scan had no root part. The engine names it; this is the
    /// name the window listens for.
    public static let noRootPartReason = "no-root-part"

    /// The quiet line when the helper became ready after a scan that had no root part.
    public static let helperReadyLine = "Preen's helper took no part in this scan, so apps that need an administrator cannot be removed yet."
    public static let scanAgain = "Try Again"

    /// An app that holds a system extension (design 6.6). macOS removes it only through the Finder.
    public static func systemExtension(_ name: String) -> String {
        "\(name) holds a system extension. macOS removes it only when you drag \(name) to the Trash in the Finder. Then check Login Items and Extensions in System Settings."
    }

    /// The window's sentence for the reason an app is blocked, or nil for a reason this part does not word. `by` is the
    /// engine's own sentence for it, used for the reasons whose sentence depends on the lock.
    public static func blocked(_ reason: String, appName: String, by sentence: String) -> String? {
        switch reason {
        case "macos": return macos
        case "system-extension": return systemExtension(appName)
        case "other-person": return otherPerson
        case "unreadable": return unreadable
        case "startup-locked": return sentence.isEmpty ? startupLocked : startupLockedWith(sentence)
        default: return nil
        }
    }

    private static func startupLockedWith(_ lock: String) -> String { "\(startupLocked) \(ResultText.sentence(fromDetail: lock))" }

    /// "Signed by X", "Not signed" and the like, from the engine's two words. Nil when it is not known.
    public static func signedLine(signature: String, signedBy: String) -> String? {
        let name = AppText.visible(signedBy)
        switch signature {
        case "unsigned": return "Not signed"
        case "apple": return "Signed by Apple"
        case "developer-id", "app-store": return name.isEmpty ? nil : "Signed by \(name)"
        case "ad-hoc": return "Signed, but not by a developer"
        case "broken": return "Its signature is broken"
        default: return nil
        }
    }

    /// The quiet line under an app that goes to the helper: the engine's sentence, else one made from its counts.
    public static func adminLine(_ a: AppAdminBody) -> String {
        if ResultText.isSentence(a.text) { return AppText.visible(a.text) }
        return a.files == 0 ? "The app is removed as administrator."
                            : "The app and \(count(a.files, "file", "files")) are removed as administrator."
    }

    /// "Restore available" or why not, for one item that the helper moves.
    public static func restoreLine(name: String, facts: RestoreFacts?) -> String {
        guard let f = facts else { return "\(name): Restore is not known." }
        if f.available { return "\(name): Restore available." }
        let why = f.why.isEmpty ? "larger than 256 MB" : AppText.visible(f.why)
        return "\(name): Restore not available (\(why)). It stays in your Trash, owned by you."
    }

    /// "Stopped first, as administrator: a, b."
    public static func stopsLine(_ labels: [String]) -> String { "Stopped first, as administrator: \(labels.map(AppText.visible).joined(separator: ", "))." }

    public static let permanentNote = "Everything the administrator moves still goes to the Trash."

    // MARK: The result

    /// The words for an app that ended not uninstalled, from the engine's note: said as sent, with a capital and a stop.
    /// The engine's note as sent. A note that starts with the app's own name keeps its first letter: the name is not capitalised.
    public static func note(_ note: String, appName: String = "") -> String {
        let said = AppText.visible(note)
        if !appName.isEmpty, said.hasPrefix(appName) { return said.hasSuffix(".") ? said : said + "." }
        return ResultText.sentence(fromDetail: said)
    }

    /// `app_done.state` of a real run whose helper call ended without an answer.
    public static let unknownState = "unknown"
    /// The reason for the sentence of App Management: the pane that holds the switch.
    public static let appManagementPane = "app-management"
    public static let backgroundItemsPane = "extensions"

    // MARK: Notes of the scan

    /// The sentence for a scan note of the root part, or nil for a note that is not one of its own. The engine's own
    /// sentence (`detail`) is used as sent when it is one.
    public static func scanNote(reason: String, detail: String) -> String? {
        let known: [String: String] = [
            "app-identity": "The administrator's list and your own list disagree about this app, so what only an administrator can remove is not shown under it.",
            "no-app-row": "Files under /Library belong to an app that is not shown, so they are not shown either.",
            "no-app-link": "Files under /Library belong to an app that is not shown, so they are not shown either.",
            "app-groups": "The administrator part could not read your groups, so no app is offered to it in this scan. Apps are removed without it.",
            AppRootText.noRootPartReason: helperReadyLine,
            "app-known": "Leftovers of removed apps are not shown: macOS still knows the app for your account.",
            "app-unsure": "Leftovers of removed apps are not shown: Preen could not tell whether macOS still knows the app.",
        ]
        guard let fallback = known[reason] else { return nil }
        return ResultText.isSentence(detail) ? ResultText.sentence(fromDetail: AppText.visible(detail)) : fallback
    }
}

extension AppRow {
    /// What goes to the helper when this app is uninstalled. Nil for an app the person's own engine moves.
    public var administrator: AppAdminBody? { bundle?.administrator }

    /// "Signed by X" for an app that goes to the helper, when the engine said who signed it.
    public var signedLine: String? {
        guard let a = administrator else { return nil }
        return AppRootText.signedLine(signature: a.signature, signedBy: a.signedBy)
    }

    /// The reason the helper's side blocks the app, or "". `macos`, `system-extension`, `startup-locked`, `unreadable`, `other-person`.
    public var rootBlockedReason: String {
        guard let b = bundle, !b.blocked.isEmpty, administrator == nil else { return "" }
        return AppRootText.blocked(b.blocked, appName: name, by: b.blockedBy) == nil ? "" : b.blocked
    }

    /// True for an app that holds a system extension: its row has the two buttons of design 6.6.
    public var holdsSystemExtension: Bool { bundle?.blocked == "system-extension" }
}

/// One item that the helper moves, and whether Restore can put it back.
public struct AppRootItem: Equatable, Sendable, Identifiable {
    public var id: String
    public var name: String
    public var path: String
    public var bytes: Int64
    public var isBundle: Bool
    public var restore: RestoreFacts?
    /// Where the dry run says it goes.
    public var to: String
}

/// What the helper does for one app, read from the plan: the one confirmation's lines for the system side.
public struct AppRootPart: Equatable, Sendable {
    /// The person's own side: items and size, to the Trash.
    public var personItems: Int
    public var personBytes: Int64
    public var appBytes: Int64
    public var items: [AppRootItem]
    /// The jobs the helper stops first.
    public var stops: [String]
    /// What the root dry run said besides its steps (extended attributes, a restore that would not work), as sent.
    public var notes: [String]

    public var files: [AppRootItem] { items.filter { !$0.isBundle } }
    public var filesBytes: Int64 { files.reduce(0) { $0 + $1.bytes } }

    /// "Your files: 6 items, 210 MB, to your Trash." Nil when the person's own engine moves nothing of this app.
    public var personLine: String? {
        personItems == 0 ? nil : "Your files: \(count(personItems, "item", "items")), \(SizeText.format(personBytes)), to your Trash."
    }

    /// "As administrator: the app (1.1 GB) and 1 file, to your Trash."
    public var adminLine: String {
        let n = files.count
        let app = "the app (\(SizeText.format(appBytes)))"
        return n == 0 ? "As administrator: \(app), to your Trash."
                      : "As administrator: \(app) and \(count(n, "file", "files")), to your Trash."
    }

    public var stopsLine: String? { stops.isEmpty ? nil : AppRootText.stopsLine(stops) }

    /// One line per item with its Restore word.
    public var restoreLines: [String] { items.map { AppRootText.restoreLine(name: $0.name, facts: $0.restore) } }

    /// The steps of the dry run for this app, for "What will happen".
    public var steps: [RootStep] {
        items.map { RootStep(id: $0.id, path: $0.path, to: $0.to, note: "") }
    }

    /// Reads one app's root part from the plan. Nil when the plan holds nothing of it for the helper.
    static func make(key: String, plan: PlanReadyEvent, byID: [String: ItemBody], acceptedIDs: [String]) -> AppRootPart? {
        guard let admin = plan.administrator else { return nil }
        let mine = plan.accepted.filter { $0.by == administratorBy && byID[$0.item]?.appKey == key }
        guard !mine.isEmpty else { return nil }
        let dry = Dictionary(admin.dry.map { ($0.item, $0) }, uniquingKeysWith: { a, _ in a })
        var items: [AppRootItem] = []
        var appBytes: Int64 = 0
        var notes: [String] = []
        for a in mine {
            guard let it = byID[a.item] else { continue }
            let d = dry[a.item]
            let bundle = it.part == "bundle"
            let path = d?.path.isEmpty == false ? d!.path : it.path
            let bytes = d?.bytes ?? it.sizeOnDisk
            if bundle { appBytes = it.administrator?.bundleBytes ?? bytes }
            let name = (path as NSString).lastPathComponent
            items.append(AppRootItem(id: a.item, name: AppText.visible(name.isEmpty ? it.displayName : name), path: path,
                                     bytes: bytes, isBundle: bundle, restore: a.restore ?? d?.restore, to: d?.trashedTo ?? ""))
            if let d, !d.detail.isEmpty, !notes.contains(d.detail) { notes.append(d.detail) }
        }
        items.sort { ($0.isBundle ? 0 : 1, $0.path) < ($1.isBundle ? 0 : 1, $1.path) }
        let own = acceptedIDs.filter { id in !mine.contains { $0.item == id } }
        let personBytes = own.reduce(Int64(0)) { $0 + (byID[$1]?.sizeOnDisk ?? 0) }
        let stops = admin.stops.first { $0.appKey == key }?.labels ?? byID.values.first { $0.appKey == key && $0.part == "bundle" }?.administrator?.stops ?? []
        if notes.isEmpty, items.contains(where: { $0.restore?.attributes == true }) { notes.append(SystemText.restoreAttributes) }
        return AppRootPart(personItems: own.count, personBytes: personBytes, appBytes: appBytes, items: items, stops: stops, notes: notes)
    }
}
