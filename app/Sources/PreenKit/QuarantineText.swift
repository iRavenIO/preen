import Foundation

/// The words of the Quarantine list. Everything that comes from the engine goes through `DisplayText.safe`.
public enum QuarantineText {
    public static let title = "Quarantine"
    public static let open = "Open Quarantine"
    public static let empty = "Nothing is in quarantine. What Preen quarantines shows here, and you can put it back."
    public static let loading = "Reading the quarantine"
    public static let putBack = "Put Back"
    public static let cancel = "Cancel"
    public static let close = "Close"
    public static let working = "Putting it back"
    public static let rootNote = "Held by Preen's helper"
    public static let rootUnread = "The helper's quarantine could not be read."
    public static let busy = "Preen is scanning or cleaning. Try again when it is done."

    public static func listFailed(_ said: String) -> String {
        let s = DisplayText.safe(said)
        return s.isEmpty ? "The quarantine could not be read." : "The quarantine could not be read: \(s)"
    }

    /// The item's name: the last part of its path, else the whole path, else a short form of its id.
    public static func name(_ e: ProtectQuarantineEntry) -> String {
        let p = DisplayText.safe(e.path)
        if p.isEmpty { return "Item \(e.id.prefix(8))" }
        let last = (p as NSString).lastPathComponent
        return last.isEmpty ? p : last
    }

    /// The folder it goes back to; empty when the path is not known.
    public static func folder(_ e: ProtectQuarantineEntry) -> String {
        let p = DisplayText.safe(e.path)
        if p.isEmpty { return "" }
        return (p as NSString).deletingLastPathComponent
    }

    public static func from(_ agent: String, title: String) -> String {
        let name = AgentLogText.line(agent, limit: 60)
        let from = "From " + (name.isEmpty ? "an agent" : name)
        return title.isEmpty ? from : "\(from) \u{00B7} \(title)"
    }

    /// Family, size and day, joined by a middle dot.
    public static func detail(_ e: ProtectQuarantineEntry, timeZone: TimeZone = .current) -> String {
        var parts: [String] = []
        let family = DisplayText.safe(e.family)
        if !family.isEmpty { parts.append(family) }
        parts.append(SizeText.format(max(0, e.size)))
        if let day = day(e.time, timeZone) { parts.append(day) }
        return parts.joined(separator: " · ")
    }

    /// The day as it was on this Mac's clock, not in UTC.
    private static func day(_ time: String, _ timeZone: TimeZone) -> String? {
        let plain = ISO8601DateFormatter()
        let fraction = ISO8601DateFormatter()
        fraction.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
        guard let date = plain.date(from: time) ?? fraction.date(from: time) else { return nil }
        let f = DateFormatter()
        f.locale = Locale(identifier: "en_US_POSIX")
        f.timeZone = timeZone
        f.dateFormat = "d MMMM yyyy"
        return f.string(from: date)
    }

    public static func questionTitle(_ name: String) -> String { "Put \(name) back?" }

    public static func questionBody(folder: String, family: String) -> String {
        let f = DisplayText.safe(folder)
        var s = f.isEmpty ? "It goes back to where it was." : "It goes back to \(f)."
        let fam = DisplayText.safe(family)
        if !fam.isEmpty { s += " Preen held it back as \(fam)." }
        return s + " Once it is back, it may run again."
    }

    public static func cannotTitle(_ name: String) -> String { "\(name) cannot be put back" }

    /// Where the item is and where it came from, when it cannot go back.
    public static func cannotBody(folder: String, family: String) -> String {
        let f = DisplayText.safe(folder)
        let fam = DisplayText.safe(family)
        return "It stays in quarantine." + (f.isEmpty ? "" : " It came from \(f).")
            + (fam.isEmpty ? "" : " Preen held it back as \(fam).")
    }

    /// The engine's reason. A place that is taken gets a sentence that says what to do about it.
    public static func cannot(_ line: String, folder: String = "") -> String {
        let s = DisplayText.safe(line)
        if s.contains("the name is taken") {
            let f = DisplayText.safe(folder)
            return "There is already a file with this name in \(f.isEmpty ? "its old folder" : f). Move it or give it another name, then try again."
        }
        return s.isEmpty ? "It cannot be put back." : s
    }

    public static func done(_ name: String) -> String { "\(name) is back where it was." }

    public static func partly(_ name: String, left: Int) -> String {
        "\(name) is back in part: \(left == 1 ? "1 part stayed" : "\(left) parts stayed") in quarantine."
    }

    public static let unconfirmed = "Preen could not confirm this. Look at the list and in the old folder."

    public static func more(_ n: Int) -> String { n == 1 ? "1 more is not listed." : "\(n) more are not listed." }

    public static func failed(_ line: String) -> String {
        let s = DisplayText.safe(line)
        return s.isEmpty ? "It could not be put back." : s
    }
}
