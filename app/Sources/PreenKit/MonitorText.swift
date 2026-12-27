import Foundation

/// The words of real-time protection.
public enum MonitorText {
    public static func line(_ state: MonitorState) -> String {
        switch state {
        case .notBundled: "This copy of Preen has no real-time protection."
        case .notInApplications: "Move Preen to the Applications folder first."
        case .needsHelper: "Real-time protection needs Preen's helper."
        case .off: "Real-time protection is off."
        case .waitingForApproval: "Switch on Preen Monitor in System Settings, under Endpoint Security Extensions. It has a switch of its own."
        case .needsAccess: "Preen Monitor needs Full Disk Access to check files."
        case .starting: "Real-time protection is starting."
        case .on: "Real-time protection is on."
        case .missed: "Some changes were not checked. Scan now to be sure."
        case .stopped: "Real-time protection stopped. Your Mac is not being watched."
        case .afterRestart: "Restart your Mac to finish."
        }
    }

    public static let waiting = "macOS is waiting for your answer in System Settings."
    /// After this long without an answer the buttons are free again. The request stays open.
    static let answerLimit = Duration.seconds(60)

    public static func sentence(for error: MonitorError) -> String {
        switch error {
        case .missingEntitlement: "This copy of Preen is not allowed to use real-time protection."
        case .wrongPlace: line(.notInApplications)
        case .notFound: "macOS did not find the monitor inside Preen."
        case .missingIdentifier: "The monitor inside Preen has no name, so macOS refused it."
        case .duplicate: "macOS found the monitor twice and refused it."
        case .unknownCategory: "macOS does not know this kind of monitor."
        case .badSignature: "The signature of the monitor is not valid."
        case .invalid: "macOS checked the monitor and refused it."
        case .forbidden: "A rule on this Mac does not allow the monitor."
        case .cancelled: "The request was cancelled."
        case .superseded: "A newer request took the place of this one."
        case .needsAuthorization: "macOS needs an administrator to allow this."
        case .newerInstalled: "A newer monitor is already on this Mac."
        case .other: "macOS could not finish the request."
        }
    }

    /// Why Remove Helper left the helper where it is.
    public static func helperStays(_ why: String) -> String {
        "The helper stays, because real-time protection could not be turned off. \(why)"
    }
    public static let busyForRemove = "Real-time protection is being changed. The helper stays. Try again in a moment."
    public static let restartAfterRemove = "Real-time protection turns off after a restart. Restart your Mac to finish."

    /// The reason lines of the owner check.
    public static let turnOnReason = "turn real-time protection on"
    public static let turnOffReason = "turn real-time protection off"
}

extension MonitorText {
    public static let noticeTitle = "Real-time protection"
    public static let stoppedBy = "Stopped by real-time protection"
    public static let foundBy = "Found by real-time protection"
    public static func stopped(_ name: String, family: String) -> String {
        "Preen stopped \(name). It is known malware\(family.isEmpty ? "" : " (\(family))")."
    }
    public static func stoppedCount(_ n: Int) -> String {
        "Preen stopped \(n == 1 ? "1 harmful file" : "\(n) harmful files")."
    }
    public static let startedBy = "Started before the check ended"
    public static let startedLine = "It started before the check ended."
    public static func started(_ name: String, family: String) -> String {
        "\(name) is known malware\(family.isEmpty ? "" : " (\(family))"). It started before the check ended. Quarantine it now."
    }
    public static func startedCount(_ n: Int) -> String {
        "Preen found \(n == 1 ? "1 harmful file" : "\(n) harmful files") that started."
    }
    public static func startedNotice(_ n: Int) -> String {
        "\(startedCount(n)) Quarantine \(n == 1 ? "it" : "them") now."
    }
    public static let offLine = "Real-time protection is off. These files are not held now."
    /// Findings the helper did not list, or has not judged yet. They are not all held.
    public static func more(_ n: UInt64) -> String {
        n == 1 ? "1 more file is not listed." : "\(n) more files are not listed."
    }
    public static func keptFiles(_ n: Int) -> String { "Kept files (\(n))" }
    public static let changedSinceShown = "The file changed since it was shown. Look at it again."
    public static let saveFailed = "Preen could not save the choice."
    public static let keepHarmfulReason = "keep a harmful file"
    public static func actReason(delete: Bool) -> String {
        delete ? "delete a harmful file" : "move a harmful file to the quarantine"
    }
    public static let movedHere = "It was moved here:"
    public static let movedUnknown = "It was moved. Preen does not know where it is now."
    public static let takeOff = "Take Off the List"
    public static let forgetReason = "take a file that Preen stopped off the list"
    public static func forgetTitle(_ name: String) -> String { "Take \(name) off the list?" }
    public static func forgetBody(_ name: String) -> String {
        "Preen forgets \(name). The file may then start, at the latest after the Mac restarts."
    }
    public static let keepReason = "keep a file that Preen stopped"
    public static func harm(_ family: String, held: Bool) -> String {
        (held ? "Known malware" : "Unwanted software") + (family.isEmpty ? "" : " (\(family))")
    }
    public static func found(_ date: Date, now: Date) -> String { "Found \(when(date, now: now))." }
    /// With protection off the stops are over, and the line says so.
    public static func lastStopped(_ count: UInt64, at date: Date, now: Date, off: Bool = false) -> String {
        "Stopped \(count == 1 ? "once" : "\(count) times")\(off ? " while protection was on" : ""), last \(when(date, now: now))."
    }
    /// The time alone would mislead for another day, so that one carries its date.
    private static func when(_ date: Date, now: Date) -> String {
        if Calendar.current.isDate(date, inSameDayAs: now) { return "at \(ProtectText.clock(date))" }
        let f = DateFormatter()
        f.locale = Locale(identifier: "en_US_POSIX")
        f.dateFormat = "d MMMM yyyy"
        return "on \(f.string(from: date)) at \(ProtectText.clock(date))"
    }
    public static func showAll(_ n: Int) -> String { "Show All \(n)" }
    public static func keepTitle(_ name: String) -> String { "Keep \(name)?" }
    public static func keepBody(_ name: String, held: Bool) -> String {
        held ? "\(name) is known malware. If you keep it, Preen lets it start and open again."
            : "Preen lists it under Kept files from then on."
    }
    /// The yes of the question. For harmful software it names what it allows.
    public static func keepButton(held: Bool) -> String { held ? "Keep and Allow It to Run" : ProtectText.choice(.keep) }
    public static let quarantineInstead = "Quarantine Instead"
    public static func kept(_ name: String) -> String { "Kept \(name)." }
    public static let delete = "Delete"
    public static let undo = "Undo"
    public static let done = "Done"
    public static let review = "Review"
    public static let keptUntilRestart = "Preen keeps this until your Mac restarts."
    public static let keptOnlyHere = "Preen keeps this file. The next scan may list it again."
    public static let notListed = "This file is not listed any more."
    public static let keepFailed = "Preen could not keep this file. It is still held."
    public static let undoFailed = "Preen could not take back all of Keep."
}
