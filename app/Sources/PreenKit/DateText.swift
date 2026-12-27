import Foundation

/// The one form of a date on the screen: "15 January", with the year when it is another one, and the time as "08:50".
public enum DateText {
    private static func text(_ d: Date, _ form: String, _ zone: TimeZone) -> String {
        let f = DateFormatter()
        f.locale = Locale(identifier: "en_US_POSIX")
        f.timeZone = zone
        f.dateFormat = form
        return f.string(from: d)
    }

    public static func day(_ d: Date, now: Date = Date(), timeZone: TimeZone = .current) -> String {
        var calendar = Calendar(identifier: .gregorian)
        calendar.timeZone = timeZone
        return text(d, calendar.isDate(d, equalTo: now, toGranularity: .year) ? "d MMMM" : "d MMMM yyyy", timeZone)
    }

    public static func time(_ d: Date, timeZone: TimeZone = .current) -> String { text(d, "HH:mm", timeZone) }

    public static func dayAndTime(_ d: Date, now: Date = Date(), timeZone: TimeZone = .current) -> String {
        "\(day(d, now: now, timeZone: timeZone)), \(time(d, timeZone: timeZone))"
    }
}
