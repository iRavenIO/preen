import Foundation

/// The words of strict mode: the switch of the Firewall screen, the question panel and the menu's line.
public enum StrictText {
    public static let title = "Ask before an app connects"
    public static let note = "Preen asks only while it is open. An app with no rule waits for your answer. "
        + "Apple's own programs and your local network are not asked about."
    public static let filterNotOn = "Preen cannot ask now, because the network filter is not on."
    public static let firewallOff = "Preen asks again when the firewall is on."
    public static let unknownMaker = "Preen could not confirm who made this app."
    public static let allow = "Allow"
    public static let block = "Block"
    public static let always = "Always"
    public static let makesRule = "Your answer becomes a firewall rule."
    public static let show = "Show"

    /// The quiet lines under the switch.
    public static func lines(strict: Bool, filterOn: Bool, firewallOn: Bool) -> [String] {
        var out = [note]
        if strict && !filterOn { out.append(filterNotOn) }
        if strict && !firewallOn { out.append(firewallOff) }
        return out
    }

    /// The most characters of a name and of a host shown: the panel keeps its height whatever an app calls itself.
    static let nameLength = 48
    static let hostLength = 80

    /// Safe to show, and cut in the middle when long.
    static func clip(_ s: String, _ most: Int) -> String {
        let safe = DisplayText.safe(s).trimmingCharacters(in: .whitespacesAndNewlines)
        guard safe.count > most else { return safe }
        let head = most / 2
        return "\(safe.prefix(head))…\(safe.suffix(most - head - 1))"
    }

    public static func name(_ raw: String) -> String {
        let n = clip(raw, nameLength)
        return n.isEmpty ? "An app" : n
    }

    public static func title(_ ask: FwAsk) -> String {
        "\(name(ask.name)) wants to \(ask.direction == "in" ? "accept a connection" : "connect")"
    }

    public static func to(_ ask: FwAsk) -> String {
        // The readable form only when both forms fit, so that the "xn--" one is never cut off.
        let host = ask.host ?? ""
        let both = Punycode.shown(host)
        var target = clip(both.count <= hostLength ? both : host, hostLength)
        if target.isEmpty { target = clip(ask.address, hostLength) }
        if target.isEmpty { target = "an unknown address" }
        var country = clip(ask.countryName ?? "", nameLength)
        if country.isEmpty { country = clip(ask.country ?? "", nameLength) }
        let way = ask.direction == "in" ? "from" : "to"
        return country.isEmpty ? "\(way) \(target)" : "\(way) \(target) (\(country))"
    }

    /// Nil for the two ports of the web when the app connects out. For "in" the port is this Mac's and always said.
    public static func port(_ ask: FwAsk) -> String? {
        if ask.direction == "in" { return "on port \(ask.port)" }
        return ask.port == 80 || ask.port == 443 ? nil : "port \(ask.port)"
    }

    public static func answerLine(_ ask: FwAsk, always: Bool) -> String {
        always ? makesRule : "Your answer holds until \(name(ask.name)) quits."
    }

    public static let noAnswer = "With no answer it is blocked this time, and asked again next time."

    /// The questions behind the one shown; nil with none.
    public static func more(_ n: Int) -> String? {
        n < 1 ? nil : n == 1 ? "1 more app waits." : "\(n) more apps wait."
    }

    public static func secondsLeft(_ n: Int) -> String { n == 1 ? "1 second left" : "\(n) seconds left" }

    public static func waits(_ ask: FwAsk) -> String { "\(name(ask.name)) waits for your answer" }
}
