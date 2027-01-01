import Foundation

/// The words of the Updates page. None of the engine's codes is ever shown.
public enum UpdatesText {
    public static let title = "Updates"
    public static let lead = "Newer versions of your other apps. Nothing is checked or installed on its own."
    public static let address = "Preen asks the server of each app for its newest version. The server sees your internet address, as it does when the app checks by itself."
    public static let checkButton = "Check for Updates"
    public static let cancel = "Cancel"
    public static let update = "Update"
    public static let updateInApp = "Update in the app"
    public static let showInFinder = "Show in Finder"
    public static let openSettings = "Open in System Settings"
    public static let checking = "Looking for newer versions..."
    public static let cancelled = "The check was cancelled."
    public static let checkFailed = "Preen could not check for updates. Try again later."
    public static let checkBusy = "Preen is already checking or updating. Try again when it has ended."
    public static let allCurrent = "All your apps are up to date."
    public static let noneNewer = "No newer versions were found."
    public static let noneToInstall = "Nothing that Preen can install."
    public static let proxy = "This Mac uses a proxy, and Preen does not use it, so Preen stopped. Look for updates in the apps themselves."
    public static let major = "This is a major upgrade. It may need a new licence."
    public static let noApps = "No apps were found to check."
    public static let cut = "There are more apps than Preen can show. Only the first ones are listed."
    public static let notCurrent = "This list is no longer current. Nothing was changed. Check for updates again."
    public static let notSent = "Preen could not send the request. Nothing was changed."
    public static let quitAlert = "Preen stops the update if the app has not been asked to quit yet. Otherwise it waits for the update to finish, then quits."

    public static func checking(_ done: Int, of total: Int) -> String {
        total == 0 ? checking : "Checked \(done) of \(total) apps."
    }

    public static func updates(_ n: Int) -> String {
        n == 0 ? "No updates left" : n == 1 ? "1 update" : "\(n) updates"
    }

    public static func apps(_ n: Int) -> String { n == 1 ? "1 app" : "\(n) apps" }

    public static func notShown(_ n: Int) -> String { "\(apps(n)) could not be shown." }

    public static let search = "Search apps"
    public static let noMatch = "No app matches the search."

    /// Where a newer version comes from. Empty when the row does not say.
    public static func from(_ source: String) -> String {
        switch source {
        case "sparkle", "electron": "from the developer"
        case "store": "from the App Store"
        default: ""
        }
    }

    public static func versions(_ row: UpdateRow) -> String {
        row.version.isEmpty ? "New version \(row.newVersion)" : "\(row.version) to \(row.newVersion)"
    }

    public static func groupTitle(_ state: UpdateState) -> String {
        switch state {
        case .newer: title
        case .ownUpdater: "Has its own updater"
        case .newerInApp: "A newer version"
        case .needsNewerMacOS: "Needs a newer macOS"
        case .notForThisMac: "Not for this Mac"
        case .failed: "Could not be checked"
        case .notSecure: "Not checked: not secure"
        case .current: "Up to date"
        case .store: "From the App Store"
        case .cannotCheck: "Preen cannot check"
        }
    }

    public static func groupReason(_ state: UpdateState) -> String {
        switch state {
        case .newer: ""
        case .ownUpdater: "Has its own updater."
        case .newerInApp: "A newer version exists. Look in the app itself."
        case .needsNewerMacOS: "A newer version exists, but it needs a newer macOS. Update macOS to get it."
        case .notForThisMac: "A newer version exists, but not for this Mac."
        case .failed: "The server of the app gave no answer that Preen could read. Try again later, or look in the app itself."
        case .notSecure: "The app asks for its versions over a connection that is not secure, so Preen did not read them. Look in the app itself."
        case .current: "No newer version was found."
        case .store: "Updates come from the App Store."
        case .cannotCheck: "Preen cannot check this app. Look in the app itself."
        }
    }

    // MARK: The confirmation

    public static func confirmTitle(_ name: String) -> String { "Update \(name)?" }

    public static func confirmVersions(_ row: UpdateRow) -> String {
        row.version.isEmpty ? "Version \(row.newVersion) will be installed."
            : "Version \(row.version) is installed. Version \(row.newVersion) will replace it."
    }

    /// The list does not say whether the app runs, so the sentence holds either way.
    public static func confirmBody(_ name: String) -> String {
        "If \(name) is open, it quits and opens again. Your documents and settings stay. The old version goes to the Trash."
    }

    public static func developer(_ name: String) -> String { "Developer: \(name)" }

    public static func downloadSize(_ size: String) -> String { "Download size: \(size)" }

    // MARK: The run

    public static func step(_ step: UpdateStep, name: String, share: Int?) -> String {
        switch step {
        case .download: share.map { "Downloading, \($0)%" } ?? "Downloading..."
        case .check: "Checking the new app..."
        case .quit: "Asking \(name) to quit..."
        case .replace: "Putting the new version in place..."
        case .waiting: "Preen is cleaning. The update starts when that is done."
        case .unknown: "Updating..."
        }
    }

    // MARK: The result

    /// Every reason the engine sends.
    public static let reasons = [
        "needs-admin", "other-volume", "changed", "not-signed", "no-key", "no-archive", "kind", "no-space", "download",
        "not-secure", "signature", "unpack", "licence", "installer", "not-found", "unsafe-content", "team", "gatekeeper",
        "version", "needs-newer-macos", "processor", "cancelled", "failed", "still-running", "protected",
        "app-management", "trash", "broken", "wrong-file", "locked", "background", "other-copy", "other-user", "proxy",
    ]

    /// The reasons that a second try cannot change.
    private static let onlyInApp: Set<String> = [
        "needs-admin", "other-volume", "not-signed", "no-key", "no-archive", "kind", "licence", "installer",
    ]

    public static func isOnlyInApp(_ reason: String) -> Bool { onlyInApp.contains(reason) }

    private static let notUsed = "The download did not pass Preen's checks, so it was not used."

    public static func why(_ reason: String) -> String {
        switch reason {
        case "needs-admin": "This app needs an administrator to change it. Update it in the app itself."
        case "other-volume": "This app is on another disk than your account. Update it in the app itself."
        case "changed": "The app changed since the check. Check for updates again."
        case "not-signed": "This app has no developer signature that Preen can compare. Update it in the app itself."
        case "no-key": "This app has no key for updates that Preen can check. Update it in the app itself."
        case "no-archive": "The developer offers no file that Preen can install. Update it in the app itself."
        case "kind": "The update is a kind of file that Preen does not open. Update it in the app itself."
        case "no-space": "There is not enough free space. Free some space, then try again."
        case "download": "The download did not finish. Check your internet connection, then try again."
        case "not-secure": "The address of the download is not secure, so Preen did not use it. Update it in the app itself."
        case "signature": "\(notUsed) It is not signed with the key of the installed app."
        case "unpack": "Preen could not unpack the download. Try again, or update it in the app itself."
        case "licence": "The download asks you to accept a licence, and only you can do that. Update it in the app itself."
        case "installer": "The update is an installer, which Preen does not run. Update it in the app itself."
        case "not-found": "The download does not hold this app. Update it in the app itself."
        case "unsafe-content": "\(notUsed) It holds something that could harm your Mac."
        case "team": "\(notUsed) The new app is from another developer than the installed one."
        case "gatekeeper": "\(notUsed) macOS did not accept the new app."
        case "version": "The download is not the version that was offered. Check for updates again."
        case "needs-newer-macos": "The new version needs a newer macOS. Update macOS, then try again."
        case "processor": "The new version does not run on the processor of this Mac. Look for another one with the developer."
        case "cancelled": "You cancelled the update. You can start it again."
        case "failed": "Something went wrong during the update. Try again, or update it in the app itself."
        case "still-running": "The app did not quit. Quit it yourself, then try again."
        case "protected": "This app is open and on Preen's list of protected apps, which Preen does not quit. Quit it yourself, then try again."
        case "app-management": "macOS did not let Preen change another app. Allow Preen in System Settings, Privacy & Security, App Management, then try again."
        case "broken": "The app was changed since its developer signed it, so Preen could not compare it with the new one. Try again, or update it in the app itself."
        case "wrong-file": "The server did not give the file the feed names."
        case "locked": "The app is locked. Unlock it in the Finder, under Get Info, then try again."
        case "background": "A part of the app runs in the background and cannot be asked to quit. Quit it yourself, then try again."
        case "other-user": "The app is open in another account of this Mac. Quit it there, then try again."
        case "other-copy": "Another copy of the app is open. Quit it, then try again."
        case "proxy": proxy
        case "trash": "The old version could not go to the Trash. Look at your Trash, then try again."
        default: "Preen could not update this app."
        }
    }

    public static func unchanged(_ reason: String, name: String) -> String { "\(why(reason)) \(name) was not changed." }

    /// What follows every other result when the app ran and was not opened again.
    public static func openYourself(_ done: UpdateDone, name: String) -> String {
        // These reasons already say what to do with the app.
        done.ran && !done.reopened && !["still-running", "protected", "background"].contains(done.reason) ? " Open \(name) yourself." : ""
    }

    /// A quiet line under any result: nothing was lost but a line of the log.
    public static func unnoted(_ done: UpdateDone) -> String? {
        done.unnoted ? "Preen could not write in its log that it opened this app again." : nil
    }

    public static func unknown(_ name: String) -> String {
        "Preen stopped while it changed \(name). Open \(name) to see whether it still works."
    }

    public static func installed(_ done: UpdateDone, name: String, version: String) -> String {
        var out = "\(name) was updated to \(version)."
        if done.inTrash { out += " The old version is in the Trash. To use it again, drag it to Applications." }
        out += openYourself(done, name: name)
        if done.noKey { out += " Preen cannot update it the next time; use the app itself." }
        return out
    }

    public static func leftover(_ name: String) -> String {
        let of = name.isEmpty ? "an app" : name
        return "An earlier update of \(of) left a folder. It may hold the only copy of the old app, so look in it before you delete anything."
    }

    /// The engine's words as a sentence.
    public static func sentence(_ message: String) -> String {
        let t = DisplayText.safe(String(message.prefix(300))).trimmingCharacters(in: .whitespaces)
        guard let first = t.first else { return checkBusy }
        return first.uppercased() + t.dropFirst() + (t.hasSuffix(".") ? "" : ".")
    }
}
