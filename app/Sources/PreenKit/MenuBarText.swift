import Foundation

/// The words and figures of the menu bar panel. Memory figures use the same
/// arithmetic and units as the Memory screen; disk and scan figures use the
/// Finder's decimal units, as every other screen does.
public enum MenuBarText {
    public static let memoryTitle = "Memory"
    public static let diskTitle = "Disk"
    public static let scanTitle = "Last scan"

    // MARK: Buttons

    public static let fullScan = "Full Scan"
    /// In its place while a scan runs: the press then only shows the Overview.
    public static let showScan = "Show Scan"
    public static let openPreen = "Open Preen"
    public static let settings = "Settings"
    public static let quit = "Quit Preen"
    public static let freeUp = "Free Up"
    public static let freeing = "Freeing"
    public static let setUpHelper = "Set Up Helper"
    public static let restart = EngineText.restartButton

    public static let freeUpHelp = "Empties the file cache, the same way as Free Up Memory in the window."
    public static let fullScanHelp = "Opens the window and scans the whole Mac. A scan removes nothing."

    // MARK: States of the whole panel

    public static let starting = "Preen is starting."
    public static let readingMemory = "Reading memory"

    // MARK: Memory

    /// The pressure in words. The Memory screen says Warning and Critical;
    /// the panel is short, so it says Raised and High.
    public static func pressure(_ p: String) -> String {
        switch p {
        case "normal": "Normal"
        case "warning": "Raised"
        case "critical": "High"
        default: "Unknown"
        }
    }

    /// A memory size without a useless ".0": "16 GB", "11.2 GB".
    static func memory(_ n: UInt64) -> String {
        let text = MemoryText.size(n)
        return text.replacingOccurrences(of: ".0 ", with: " ")
    }

    /// "11.2 GB of 16 GB used".
    public static func usage(used: UInt64, installed: UInt64) -> String {
        installed == 0 ? "\(memory(used)) used" : "\(memory(used)) of \(memory(installed)) used"
    }

    /// Swap is shown only when it is above zero.
    public static func swap(_ n: UInt64) -> String? { n == 0 ? nil : "Swap: \(memory(n))" }

    // MARK: Alerts

    public static let alertThreatFound = "Preen found harmful items."
    public static let alertAgentFlagged = "An AI agent file was flagged"
    public static let alertLowDisk = "Disk almost full"
    public static let alertMemoryPressure = "Memory under pressure"
    public static let alertFirewallStopped = "The firewall is off: its rules could not be loaded"
    public static let alertTrashLarge = "The Trash is large"

    // MARK: Free Up

    public static let waits = "Free Up waits until the scan or clean is finished."
    public static let needsHelper = "Freeing memory needs Preen's helper."
    public static let temporary = "The effect is temporary."

    public static func freed(before: MemoryStats?, after: MemoryStats?) -> String {
        guard let b = before, let a = after else { return "The file cache was emptied." }
        return "Free memory: \(memory(b.free)) before, \(memory(a.free)) after."
    }

    public static func notFreed(_ reason: String) -> String {
        let r = DisplayText.safe(reason)
        return r.isEmpty ? "The file cache was not emptied." : r
    }

    // MARK: Disk

    public static let diskUnknown = "Free space shows after a scan."
    public static let diskAsOf = "As of the last scan."
    /// A scan older than this no longer says what macOS can free.
    public static let purgeableMaxAge: TimeInterval = 24 * 3600

    /// The Disk row's bar as fractions of its width: the used part, then the part macOS can free.
    /// Each is within 0...1 and together they never pass 1.
    public static func diskBar(total: Int64, free: Int64, purgeable: Int64) -> (used: Double, purgeable: Double) {
        guard total > 0 else { return (0, 0) }
        let t = Double(total)
        let p = max(0, Double(purgeable))
        let used = min(1, max(0, (t - Double(free) - p) / t))
        let pur = min(max(0, p / t), 1 - used)
        return (used, pur)
    }

    /// "38 GB free of 494 GB" when the total is known, else "38 GB free".
    public static func diskFree(_ raw: Int64, of total: Int64? = nil) -> String {
        guard let total, total > 0 else { return "\(SizeText.format(raw)) free" }
        return "\(SizeText.format(raw)) free of \(SizeText.format(total))"
    }

    /// Under this the size check says nothing.
    public static let canFreeMinimum: Int64 = 100_000_000
    /// A check older than this says nothing.
    public static let canFreeMaxAge: TimeInterval = 8 * 24 * 3600

    /// "Preen can free 3.2 GB", from the last size check. Nil when there was none, it found under 100 MB, or
    /// it is older than 8 days.
    public static func preenCanFree(bytes: Int64?, checkedAt: Date?, now: Date) -> String? {
        guard let bytes, let checkedAt, bytes >= canFreeMinimum, now.timeIntervalSince(checkedAt) <= canFreeMaxAge else { return nil }
        return "Preen can free \(SizeText.format(bytes))"
    }

    /// "macOS can free 12.8 GB more", only when purgeable space is known and larger.
    public static func purgeable(raw: Int64, withPurgeable: Int64?) -> String? {
        guard let p = withPurgeable, p > raw else { return nil }
        return "macOS can free \(SizeText.format(p - raw)) more"
    }

    // MARK: The last Overview

    public static let noScan = "No scan yet"
    public static let noScanDetail = "Full Scan looks at the whole Mac."
    public static let scanRunning = "A scan is running"
    public static let scanRunningDetail = "The window shows how far it has got."
    public static let nothingFound = "Nothing found to clean"
    public static let oldScan = "This scan is old. Scan again for current figures."

    public static func found(_ size: Int64, about: Bool) -> String {
        "\(about ? "About " : "")\(SizeText.format(size)) can be cleaned"
    }

    /// How long ago a scan finished, in the plainest words.
    public static func ago(_ seconds: TimeInterval) -> String {
        let s = max(0, seconds)
        if s < 60 { return "Just now" }
        let m = Int(s / 60)
        if m < 60 { return m == 1 ? "1 minute ago" : "\(m) minutes ago" }
        let h = m / 60
        if h < 24 { return h == 1 ? "1 hour ago" : "\(h) hours ago" }
        let d = h / 24
        return d == 1 ? "1 day ago" : "\(d) days ago"
    }

    // MARK: CPU

    public static let cpuTitle = "CPU"
    public static let cpuMeasuring = "Measuring"

    /// "12%", or "Measuring" before the engine has a second sample.
    public static func cpu(_ percent: Double?) -> String {
        guard let p = percent, p.isFinite else { return cpuMeasuring }
        return "\(Int(max(0, p).rounded()))%"
    }

    private static func count(_ n: Int, _ word: String) -> String { n == 1 ? "1 \(word)" : "\(n) \(word)s" }

    /// "Up 2 days 3 hours", "Up 5 hours 12 minutes", "Up 7 minutes".
    public static func uptime(_ seconds: Int64) -> String {
        let m = Int(max(0, seconds) / 60)
        let h = m / 60, d = h / 24
        if d > 0 { return "Up \(count(d, "day")) \(count(h % 24, "hour"))" }
        if h > 0 { return "Up \(count(h, "hour")) \(count(m % 60, "minute"))" }
        return "Up \(count(m, "minute"))"
    }

    // MARK: Battery

    public static let batteryTitle = "Battery"

    /// "80%", "80%, charging", "80%, on battery".
    public static func battery(percent: Int, charging: Bool, onBattery: Bool) -> String {
        let base = "\(max(0, min(100, percent)))%"
        if charging { return base + ", charging" }
        if onBattery { return base + ", on battery" }
        return base
    }

    /// "3 h 10 min", or "45 min" under one hour.
    private static func hoursMinutes(_ minutes: Int) -> String {
        let m = max(0, minutes)
        return m < 60 ? "\(m) min" : "\(m / 60) h \(m % 60) min"
    }

    /// The time left or the time to full, and the condition when it is not Normal. Nil when there is neither.
    public static func batteryDetail(charging: Bool, onBattery: Bool, minutesLeft: Int?, condition: String) -> String? {
        var parts: [String] = []
        if let m = minutesLeft {
            if charging { parts.append("\(hoursMinutes(m)) until full") }
            else if onBattery { parts.append("\(hoursMinutes(m)) left") }
        }
        let c = DisplayText.safe(condition).trimmingCharacters(in: .whitespaces)
        if !c.isEmpty, c.lowercased() != "normal" { parts.append("Battery condition: \(c)") }
        return parts.isEmpty ? nil : parts.joined(separator: ". ")
    }

    // MARK: Trash

    public static let trashTitle = "Trash"
    public static let trashEmpty = "Empty"
    public static let trashNoAccess = "Allow Full Disk Access to see the Trash"
    public static let review = "Review"

    public static func trash(_ bytes: Int64, partial: Bool) -> String {
        partial ? "At least \(SizeText.format(bytes))" : "\(SizeText.format(bytes))"
    }

    // MARK: Network

    public static let networkTitle = "Network"
    public static let networkMeasuring = "Measuring"

    /// One rate: "1.20 MB/s".
    public static func rate(_ v: Double) -> String { "\(SizeText.format(Int64(max(0, v).rounded())))/s" }

    /// "1.20 KB/s down, 300 bytes/s up".
    public static func network(inBps: Double?, outBps: Double?) -> String {
        guard let i = inBps, let o = outBps, i.isFinite, o.isFinite else { return networkMeasuring }
        return "\(rate(i)) down, \(rate(o)) up"
    }

    /// The quiet second line: how many apps have a connection now. Nil when the count is not known.
    public static func networkApps(_ count: Int?) -> String? {
        guard let n = count, n >= 0 else { return nil }
        switch n {
        case 0: return "No app is connected"
        case 1: return "1 app is connected"
        default: return "\(n) apps are connected"
        }
    }

    /// The spoken label of the row when it opens the Network screen.
    public static func networkLabel(_ row: String) -> String { "Network, \(row). Opens the Network screen." }
}
