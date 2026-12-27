import Foundation

/// The words of the Network screen. The engine's own notes (the DB-IP line, the helper line) come from the
/// engine; the screen joins them into its one quiet line.
public enum NetworkText {
    public static let title = "Network"
    public static let subtitle = "Which apps are connected, and to where."
    public static let noName = "no name"
    public static let local = "local"
    public static let empty = "No connections right now."
    public static let emptyDetail = "An app shows here when it connects."
    public static let failedDetail = "Nothing was changed. You can read them again."
    public static let loading = "Reading connections…"
    /// The status line of the loading state on the first open.
    public static let reading = "Reading the connections…"
    /// The first read of one app's recorded requests, in the rows' place.
    public static let readingRequests = "Reading the requests…"
    public static let failed = "Preen could not read the connections."
    public static let tryAgain = "Try Again"
    public static let refreshFailed = "The list could not be refreshed."
    /// The quiet line under the map when the engine cut the list of blocked places.
    public static func blockedPlacesCut(shown: Int, total: Int) -> String {
        "The map shows \(shown) of \(total) blocked places."
    }
    public static let truncated = "Some connections are not shown."
    /// The engine's line when no country data is installed. The screen says it together with the map's line.
    public static let engineNoGeo = "No IP geolocation data is installed, so countries are not shown."

    public static func countriesUnknown(signedIn: Bool) -> String {
        "Preen does not know the countries yet. " + (signedIn ? FirewallText.nextLook : "Sign in to get them.")
    }
    public static func mapMissing(signedIn: Bool) -> String {
        "Preen does not have the map yet. " + (signedIn ? FirewallText.nextLook : "Sign in to get it.")
    }
    /// The one quiet line under the header: the notes that apply, in one line. Missing map or country data is said
    /// in the map's place, not here. The engine's other notes follow as they come (the DB-IP credit stays). Nil when
    /// no note applies.
    public static func notesLine(notes: [String], truncated: Bool, refreshFailed: Bool) -> String? {
        var parts: [String] = []
        for n in notes {
            let t = DisplayText.safe(n).trimmingCharacters(in: .whitespaces)
            if t.isEmpty || t == engineNoGeo || parts.contains(t) { continue }
            parts.append(t)
        }
        if truncated { parts.append(Self.truncated) }
        if refreshFailed { parts.append(Self.refreshFailed) }
        return parts.isEmpty ? nil : parts.joined(separator: " ")
    }

    /// "1 connection" or "N connections".
    public static func connections(_ n: Int) -> String { n == 1 ? "1 connection" : "\(n) connections" }

    /// "×5" on a line that stands for five connections; nil for one.
    public static func times(_ n: Int) -> String? { n > 1 ? "×\(n)" : nil }

    /// The host name, or "no name".
    public static func host(_ row: NetRow) -> String {
        guard let h = row.host, !h.isEmpty else { return noName }
        return h
    }

    /// The host name of a line, or "no name".
    public static func host(_ line: NetLine) -> String {
        guard let h = line.host, !h.isEmpty else { return noName }
        return h
    }

    /// The address line of a line: its one address, or "N addresses".
    public static func addresses(_ line: NetLine) -> String {
        line.ips.count == 1 ? DisplayText.safe(line.ips[0]) : "\(line.ips.count) addresses"
    }

    /// The country with its flag ("🇩🇪 Germany"). Without a country: "local" for a private, loopback or
    /// link-local address, and nothing for any other.
    public static func place(_ row: NetRow) -> String {
        place(country: row.country, name: row.countryName, ips: [row.ip])
    }

    /// The place of a line. "local" only when every address of the line is local.
    public static func place(_ line: NetLine) -> String {
        place(country: line.country, name: line.countryName, ips: line.ips)
    }

    private static func place(country: String?, name: String?, ips: [String]) -> String {
        guard let code = country, !code.isEmpty else {
            return !ips.isEmpty && ips.allSatisfy(NetAddress.isLocal) ? local : ""
        }
        let shown = (name?.isEmpty == false ? name : nil) ?? code
        let flag = flag(code)
        return flag.isEmpty ? shown : "\(flag) \(shown)"
    }

    /// "443 HTTPS", or just the port when there is no service name.
    public static func port(_ row: NetRow) -> String { port(row.port, row.service) }

    public static func port(_ line: NetLine) -> String { port(line.port, line.service) }

    private static func port(_ p: Int, _ service: String?) -> String {
        guard let s = service, !s.isEmpty else { return "\(p)" }
        return "\(p) \(s)"
    }

    /// "TCP outgoing", "TCP incoming", "TCP listening", "UDP outgoing".
    public static func kind(_ row: NetRow) -> String { "\(row.proto) \(row.direction)" }

    public static func kind(_ line: NetLine) -> String { "\(line.proto) \(line.direction)" }

    public static let searchPrompt = "Search apps and hosts"
    public static func noMatch(_ query: String) -> String { "Nothing matches \u{201C}\(query)\u{201D}." }
    public static let zoomIn = "Zoom in"
    public static let zoomOut = "Zoom out"
    public static let zoomFit = "Fit"
    public static func mapZoom(_ zoom: Double) -> String {
        "Zoom \(zoom.formatted(.number.precision(.fractionLength(0...1)).locale(Locale(identifier: "en_US")))) times"
    }

    /// The map's accessibility label.
    public static func mapLabel(_ countries: Int) -> String { "World map, \(countries) countries" }

    // MARK: The history

    public static let noAnswer = "Preen got no answer from the engine."
    public static let sizesNotAvailable = "Sizes are not available on this Mac."
    public static let installHelperToRecord = "Install the helper to record every app, also while Preen is closed."
    public static let openHistory = "Open Log…"
    /// Beside "Open Log…" on an open card: leads to the Applications screen.
    public static let uninstallApp = "Uninstall…"
    /// Beside "Open Log…" on an open card: leads to the Startup screen and its confirmation.
    public static let removeStartup = "Remove…"
    /// Beside "Open Log…" on an open card of a person's own launch agent: shows its file in the Finder.
    public static let showInFinder = "Show in Finder"
    /// Beside "Clear History…": the list then shows every app.
    public static let showAll = "Show All"
    /// The same button while every app is shown.
    public static let showFewer = "Show Fewer"

    /// The quiet line under the list while apps without an Internet switch are hidden.
    public static func hiddenApps(_ n: Int) -> String { "\(n) more without an Internet switch." }
    public static let nothingRecorded = "Nothing recorded yet."
    public static let done = "Done"
    public static let internet = "Internet"
    public static let cutOff = "Cut off from the internet."
    public static let blockedOut = "Outgoing connections are blocked."
    public static let blockedIn = "Incoming connections are blocked."
    public static let clearHistory = "Clear History…"
    public static let recordSwitch = "Record network history"

    /// The help of "Record network history", and the quiet line under the title while it is not on. `since` is when it was turned off, when that is known.
    public static func recordNote(_ state: String, since: Date?) -> String {
        switch state {
        case "on": return "Preen keeps a list of the requests of your apps on this Mac."
        case "off":
            let first = since.map { "Nothing new has been recorded since \(date($0))." } ?? "Nothing new is recorded."
            return "\(first) The live map still works. Blocked requests are not added to the Firewall Log."
        default: return "Preen cannot read this setting. Turn the switch to set it again."
        }
    }
    public static let cancel = "Cancel"
    public static let clear = "Clear"
    public static let columnTime = "Time"
    public static let columnHost = "Host"
    public static let columnAddress = "Address"
    public static let columnPort = "Port"
    public static let columnCountry = "Country"
    public static let columnReceived = "Received"
    public static let columnSent = "Sent"
    public static let historyColumns = [columnTime, columnHost, columnAddress, columnPort, columnCountry, columnReceived,
                                        columnSent]

    /// A date in words: "22 December 2026".
    public static func date(_ d: Date) -> String {
        let f = DateFormatter()
        f.locale = Locale(identifier: "en_US_POSIX")
        f.dateFormat = "d MMMM yyyy"
        return f.string(from: d)
    }

    /// A time of day: "14:05".
    public static func time(_ d: Date) -> String { DateText.time(d) }

    /// When a request was: today the time, yesterday "Yesterday, 14:05", before that the date and the time.
    public static func when(_ d: Date, now: Date = Date(), timeZone: TimeZone = .current) -> String {
        var calendar = Calendar.current
        calendar.timeZone = timeZone
        let days = calendar.dateComponents([.day], from: calendar.startOfDay(for: d),
                                           to: calendar.startOfDay(for: now)).day ?? 0
        let time = DateText.time(d, timeZone: timeZone)
        return days == 0 ? time : days == 1 ? "Yesterday, \(time)" : DateText.dayAndTime(d, now: now, timeZone: timeZone)
    }

    /// A date and a time: "15 January, 08:50".
    public static func dateTime(_ d: Date, now: Date = Date()) -> String { DateText.dayAndTime(d, now: now) }

    /// A size as the Memory page writes it: below 1 GB without decimals, so that amounts under each other compare.
    public static func size(_ bytes: Int64) -> String {
        let b = max(0, bytes)
        if b >= 999_500_000 { return SizeText.format(max(b, 1_000_000_000)) }
        if b >= 999_500 { return "\(max(1, (b + 500_000) / 1_000_000)) MB" }
        if b >= 1_000 { return "\((b + 500) / 1_000) KB" }
        return SizeText.format(b)
    }

    /// How long ago: "just now", "5 min ago", "3 h ago", "2 days ago".
    public static func ago(_ d: Date, now: Date) -> String {
        let s = max(0, now.timeIntervalSince(d))
        if s < 60 { return "just now" }
        if s < 3600 { return "\(Int(s / 60)) min ago" }
        if s < 86_400 { return "\(Int(s / 3600)) h ago" }
        let days = Int(s / 86_400)
        return days == 1 ? "1 day ago" : "\(days) days ago"
    }

    /// The host name of a request, else its address.
    public static func hostOrAddress(_ r: NetRequest) -> String {
        if let h = r.host?.trimmingCharacters(in: .whitespaces), !h.isEmpty { return DisplayText.safe(h) }
        return DisplayText.safe(r.ip)
    }

    /// The place of a request, else its country's name, else its code; "" when none is known.
    public static func placeOrCountry(_ r: NetRequest) -> String {
        for v in [r.place, r.countryName, r.country] {
            if let t = v?.trimmingCharacters(in: .whitespaces), !t.isEmpty { return DisplayText.safe(t) }
        }
        return ""
    }

    /// The country column of the history and of the Firewall Log: the name that came with the request, else the
    /// system's name of its code, else the code.
    public static func country(_ r: NetRequest) -> String {
        let code = r.country?.trimmingCharacters(in: .whitespaces) ?? ""
        let given = r.countryName?.trimmingCharacters(in: .whitespaces) ?? ""
        guard !code.isEmpty || !given.isEmpty else { return "" }
        return DisplayText.safe(FirewallText.countryName(code, given: given))
    }

    /// A closed card's last request: "<host or address> · <place or country> · <time ago>", without the parts that
    /// are not known.
    public static func lastRequest(_ r: NetRequest, now: Date) -> String {
        [hostOrAddress(r), placeOrCountry(r), ago(r.at, now: now)].filter { !$0.isEmpty }.joined(separator: " · ")
    }

    /// The popover's count of the requests within the map's window `W` (seconds): "<n> requests in the last <W in
    /// minutes> min", rounded up, and "in the last minute" when `W` is 60 or less.
    public static func requestsWithin(_ n: Int, window: TimeInterval) -> String {
        let what = n == 1 ? "1 request" : "\(n) requests"
        guard window > 60 else { return what + " in the last minute" }
        return what + " in the last \(Int((window / 60).rounded(.up))) min"
    }

    /// "1 record could not be read." or "N records could not be read."
    public static func unreadable(_ n: Int) -> String {
        n == 1 ? "1 record could not be read." : "\(n) records could not be read."
    }

    /// The history header's quiet line: the recording, its size, and the notes that apply.
    /// What the helper would add is said at the end of the list, with its action.
    public static func recordingLine(_ live: NetLiveEvent) -> String {
        var parts: [String] = []
        let total = size(live.total)
        let records = live.recording && live.record != "off" && live.record != "unknown"
        if let since = live.since {
            parts.append(records ? "Recording since \(date(since)), \(total)."
                                 : "Recording is off. \(total) recorded since \(date(since)).")
        } else {
            parts.append(records ? "Recording, \(total)." : "Recording is off. \(total) recorded.")
        }
        if !live.sizes { parts.append(sizesNotAvailable) }
        if live.unreadable > 0 { parts.append(unreadable(live.unreadable)) }
        return parts.joined(separator: " ")
    }

    /// "<app>: all recorded requests", the title of the history sheet.
    public static func historyTitle(_ app: String) -> String { "\(DisplayText.safe(app)): all recorded requests" }

    /// The last quiet line of the history sheet when older details were dropped.
    public static func droppedBefore(_ d: Date) -> String { "Details before \(date(d)) were dropped to save space." }

    /// The confirmation of Clear History.
    public static func clearQuestion(since: Date?, size bytes: Int64) -> String {
        let when = since.map { " since \(date($0))" } ?? ""
        return "Clear the network history? This removes the recorded requests\(when) (\(size(bytes))). It cannot be undone."
    }

    /// The flag emoji of a two-letter country code, or "" for anything else.
    public static func flag(_ code: String) -> String {
        let upper = code.uppercased()
        guard upper.count == 2 else { return "" }
        var out = ""
        for u in upper.unicodeScalars {
            guard u.value >= 65, u.value <= 90, let s = Unicode.Scalar(0x1F1E6 + u.value - 65) else { return "" }
            out.unicodeScalars.append(s)
        }
        return out
    }

    // MARK: Blocked requests

    /// The quiet word after the host of a blocked request.
    public static let blocked = "Blocked"

    /// The key of the map: what a dot and the blocked sign stand for.
    public static let keyConnected = "Connected"
    public static func keyBlocked(_ n: Int) -> String { "\(blocked), \(n)" }

    /// "<N> blocked" in an app card's header line.
    public static func blockedCount(_ n: Int) -> String { "\(n) blocked" }

    /// One blocked request in a place's popover: "<what> · <app>", or only what when the app is not known.
    public static func blockedItem(_ item: NetBlockedItem) -> String {
        let app = DisplayText.safe(item.app).trimmingCharacters(in: .whitespaces)
        return app.isEmpty ? item.what : "\(item.what) · \(app)"
    }
}
