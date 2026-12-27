import Foundation

/// One stop of the "Allow…" sheet's slider: how long the allow lasts, and its words.
public struct FwAllowStop: Equatable, Sendable {
    public var seconds: Int64
    public var words: String
}

/// "Allow…" for a blocked destination: the stops, the time the allow ends, the rule it adds, and the
/// lines that name that time. Pure: the clock, the calendar and the locale come in.
public enum FirewallTimedAllow {
    /// The slider's stops, the first one the start.
    public static let stops: [FwAllowStop] = [
        FwAllowStop(seconds: 30 * 60, words: "30 minutes"),
        FwAllowStop(seconds: 3600, words: "1 hour"),
        FwAllowStop(seconds: 2 * 3600, words: "2 hours"),
        FwAllowStop(seconds: 4 * 3600, words: "4 hours"),
        FwAllowStop(seconds: 8 * 3600, words: "8 hours"),
        FwAllowStop(seconds: 24 * 3600, words: "24 hours"),
    ]
    /// The stop the sheet opens on: 30 minutes.
    public static let startStop = 0

    /// The note of the rule the sheet adds.
    public static let note = "Allowed for a while"

    /// The stop at `index`, kept inside the stops.
    public static func stop(_ index: Int) -> FwAllowStop { stops[min(max(index, 0), stops.count - 1)] }

    /// The time the allow ends, in whole seconds since 1970: now plus the stop.
    public static func until(now: Date, stop index: Int) -> Int64 {
        Int64(now.timeIntervalSince1970.rounded(.down)) + stop(index).seconds
    }

    /// The rule "Allow" adds for a group: allow, a domain for a host name or an address for an address, the
    /// destination, the direction of the group's newest request, the note, and the time it ends. Nil when the
    /// destination is neither a host name nor an address.
    public static func newRule(for group: FwBlockedGroup, now: Date, stop index: Int) -> FwNewRule? {
        let value = group.destination.trimmingCharacters(in: .whitespaces)
        let kind: String
        if isAddress(value) { kind = "ip" } else if isHostName(value) { kind = "domain" } else { return nil }
        let direction = group.recent.first?.direction == "incoming" ? "in" : "out"
        return FwNewRule(action: "allow", kind: kind, value: value, direction: direction, note: note,
                         until: until(now: now, stop: index), scope: kind == "domain" ? "host" : nil)
    }

    /// True when the card may offer "Allow…": its destination is a host name or an address.
    public static func canAllow(_ group: FwBlockedGroup) -> Bool {
        let v = group.destination.trimmingCharacters(in: .whitespaces)
        return isAddress(v) || isHostName(v)
    }

    /// The timed rule works on addresses only: it cannot lift a block that the network filter made for an app.
    public static func canAllow(_ group: FwBlockedGroup, rules: [FwRule]) -> Bool {
        guard canAllow(group) else { return false }
        return !group.recent.contains { r in
            let by = r.blockedBy?.trimmingCharacters(in: .whitespaces) ?? ""
            if by == "your answer" || by.hasPrefix("strict mode, ") { return true }
            guard by.isEmpty, let id = r.blockedRule else { return false }
            return rules.contains { $0.id == id && $0.app != nil }
        }
    }

    /// True for an IPv4 or IPv6 address.
    public static func isAddress(_ s: String) -> Bool {
        guard !s.isEmpty, !s.contains("/") else { return false }
        var v4 = in_addr(), v6 = in6_addr()
        return s.withCString { inet_pton(AF_INET, $0, &v4) == 1 || inet_pton(AF_INET6, $0, &v6) == 1 }
    }

    /// True for a host name: labels of letters, digits and hyphens joined by dots, at least two labels, one letter.
    public static func isHostName(_ s: String) -> Bool {
        let t = s.hasSuffix(".") ? String(s.dropLast()) : s
        guard t.count <= 253, t.contains("."), t.contains(where: \.isLetter) else { return false }
        for label in t.split(separator: ".", omittingEmptySubsequences: false) {
            guard !label.isEmpty, label.count <= 63, !label.hasPrefix("-"), !label.hasSuffix("-"),
                  label.allSatisfy({ $0.isASCII && ($0.isLetter || $0.isNumber || $0 == "-" || $0 == "_") })
            else { return false }
        }
        return true
    }

    /// A time as the sheet and the rule row name it: the short time, with the weekday before it when it is not on
    /// the day of `now`.
    public static func timeWords(_ date: Date, now: Date, calendar: Calendar = .current, locale: Locale = .current) -> String {
        let time = DateFormatter()
        time.locale = locale; time.calendar = calendar; time.timeZone = calendar.timeZone
        time.dateStyle = .none; time.timeStyle = .short
        let clock = time.string(from: date)
        if calendar.isDate(date, inSameDayAs: now) { return clock }
        let day = DateFormatter()
        day.locale = locale; day.calendar = calendar; day.timeZone = calendar.timeZone
        day.setLocalizedDateFormatFromTemplate("EEEE")
        return "\(day.string(from: date)) \(clock)"
    }

    /// The sheet's line: "Preen allows it until <time>, then blocks it again."
    public static func untilLine(now: Date, stop index: Int, calendar: Calendar = .current, locale: Locale = .current) -> String {
        let end = Date(timeIntervalSince1970: TimeInterval(until(now: now, stop: index)))
        return "Preen allows it until \(timeWords(end, now: now, calendar: calendar, locale: locale)), then blocks it again."
    }

    /// The words in place of a timed rule's switch: "Allowed until <time>".
    public static func allowedUntil(_ rule: FwRule, now: Date, calendar: Calendar = .current, locale: Locale = .current) -> String {
        let end = Date(timeIntervalSince1970: TimeInterval(rule.until))
        return "Allowed until \(timeWords(end, now: now, calendar: calendar, locale: locale))"
    }

    /// When the next timed rule ends, nil when none waits.
    public static func nextEnd(_ rules: [FwRule], now: Date) -> Date? {
        let t = Int64(now.timeIntervalSince1970.rounded(.down))
        return rules.map(\.until).filter { $0 > t }.min().map { Date(timeIntervalSince1970: TimeInterval($0)) }
    }

    /// The rules the list shows: a timed rule whose time has passed is left out (the next state drops it).
    public static func shown(_ rules: [FwRule], now: Date) -> [FwRule] {
        let t = Int64(now.timeIntervalSince1970.rounded(.down))
        return rules.filter { $0.until <= 0 || $0.until > t }
    }

    // The sheet's words.
    public static let button = "Allow…"
    public static let allow = "Allow"
    public static let close = "Close"
    public static let durationLabel = "For how long"
    public static func title(_ destination: String) -> String { "Allow \(DisplayText.safe(Punycode.shown(destination)))?" }
    /// "Blocked by <blocker line>." The blocker line may end in a full stop already.
    public static func blockedBy(_ blockerLine: String) -> String {
        var t = blockerLine.trimmingCharacters(in: .whitespaces)
        if t.hasPrefix("Blocked by ") { return t.hasSuffix(".") ? t : t + "." }
        if t.hasSuffix(".") { t.removeLast() }
        return "Blocked by \(t)."
    }
}
