import Foundation

/// A session, as the engine takes it for Pause, Continue and Stop.
public struct AgentControlKey: Hashable, Sendable {
    public var agent, session: String

    public init(agent: String, session: String) { self.agent = agent; self.session = session }
    public init(_ ref: AgentLogSessionRef) { agent = ref.agent; session = ref.session }
}

/// What the buttons of a session are.
public struct AgentControlButtons: Equatable, Sendable {
    public var pause = false
    public var pauseEnabled = false
    public var resume = false
    public var stop = false
    /// Why Pause cannot work, shown as a quiet line and as the help of the button.
    public var why: String?

    public init(paused: Bool, control: AgentLogCanControl?, agent: String = "") {
        if paused {
            resume = true; stop = true
            return
        }
        guard let control else { return }
        if control.pause {
            pause = true; pauseEnabled = true; stop = true
            return
        }
        switch control.reason {
        case "shared", "unknown":
            pause = true
            why = AgentControlText.refused(control.reason, action: .pause, titles: [])
        // It passes, so the button stays: the engine judges again when it is pressed.
        case "busy", "changed":
            pause = true; pauseEnabled = true; stop = true
        default:
            break
        }
    }
}

/// One program of the answer, for Details.
public struct AgentControlDetail: Equatable, Sendable {
    public var name: String
    public var pid: Int
    public var word: String
}

/// What an action ended with, in words.
public struct AgentControlAnswer: Equatable, Sendable {
    public var lines: [String]
    /// Only when something failed or still lives.
    public var warning = false
    /// Filled when a program was left alone or did not do as asked.
    public var details: [AgentControlDetail] = []

    public var spoken: String { lines.joined(separator: " ") }
}

public enum AgentControlText {
    public static let paused = "Paused"
    public static let pause = "Pause"
    public static let resume = "Continue"
    public static let stop = "Stop…"
    public static let stopButton = "Stop"
    public static let cancel = "Cancel"
    public static let pauseInstead = "Pause Instead"
    public static let details = "Details"
    public static let detailsTitle = "Programs"
    public static let close = "Close"
    public static let show = "Show"
    public static let stopTitle = "Stop this session?"
    public static let damaged = "The note of paused programs was damaged."
    public static let cutItem = "Cut Its Network"
    public static let uncutItem = "Give Its Network Back"
    public static let cutChip = "Network cut"
    public static let giveBack = "Give Back"
    public static let moreMenu = "More"
    public static let cutLine = "New connections are blocked, except to this Mac. Work it handed to another app is not "
        + "reached. Open connections can live on; Pause holds them."
    /// The line under a session whose network is cut. Without the monitor the programs are found by looking, and
    /// one can be gone before the next look.
    public static func cutNote(monitor: String) -> String {
        monitor == "on" ? cutLine : cutLine + " Without the monitor, a program that detaches at once can be missed."
    }
    static let namedInALine = 3

    public static func cutTitle(_ n: Int) -> String {
        n == 1 ? "1 session has its network cut" : "\(n) sessions have their network cut"
    }

    public static func historyCut(agent: String?) -> String {
        let name = AgentLogText.oneLine(agent ?? "", limit: 60)
        return "Network cut for " + (name.isEmpty ? "an agent" : name)
    }

    public static func progress(_ a: AgentControlAction) -> String {
        switch a {
        case .pause: "Pausing…"
        case .resume: "Continuing…"
        case .stop: "Stopping…"
        case .cut: "Cutting its network…"
        case .uncut: "Giving its network back…"
        }
    }

    public static func stopQuestion(agent: String, count: Int?) -> String {
        let who = agent.isEmpty ? "the agent" : AgentLogText.oneLine(agent, limit: 60)
        let now = count.flatMap { $0 > 0 ? ", \($0) now" : nil } ?? ""
        return "Preen ends \(who) and the programs it started\(now). A program that has not ended after 5 seconds "
            + "is ended by force. This cannot be undone. Work that is not saved is lost. The files stay as they are."
    }

    public static func heldTitle(_ n: Int) -> String {
        n == 1 ? "1 session is paused" : "\(n) sessions are paused"
    }

    public static func since(_ date: Date, timeZone: TimeZone = .current) -> String {
        "since " + AgentLogText.clock(date, date: true, timeZone: timeZone)
    }

    public static func andMore(_ n: Int) -> String { "and \(n) more" }

    /// The action did not come back, so what it did is not known.
    public static func lost(_ message: String) -> String {
        "It is not known whether this worked. " + AgentLogText.oneLine(message)
    }

    private static func programs(_ n: Int) -> String { n == 1 ? "1 program" : "\(n) programs" }

    /// Three names, then how many more.
    static func names(_ list: [String]) -> String {
        let shown = list.prefix(namedInALine).map { AgentLogText.line($0, limit: 60) }.joined(separator: ", ")
        let more = list.count - namedInALine
        return more > 0 ? shown + " " + andMore(more) : shown
    }

    public static func refused(_ reason: String, action: AgentControlAction, titles: [String], agent: String = "") -> String {
        let network = action == .cut || action == .uncut
        switch reason {
        case "off": return network ? "Turn on the log to cut the network." : "Turn on the log to use Pause and Stop."
        case "not_running": return "This session is not running."
        case "shared":
            let verb = switch action {
            case .pause: "pause"
            case .resume: "continue"
            case .stop: "stop"
            case .cut: "cut off"
            case .uncut: "give the network back to"
            }
            let line = "Two sessions fit the same program, so Preen does not know which one to \(verb)."
            let known = titles.filter { !$0.isEmpty }.map { "“" + AgentLogText.line($0, limit: 60) + "”" }
            return known.isEmpty ? line : line + " " + known.joined(separator: " and ")
        case "busy": return "Preen is already working on this. Try again in a moment."
        case "changed": return "The program changed meanwhile, so nothing was touched."
        case "no_helper": return "This needs Preen's helper. Turn it on in Settings."
        case "no_filter": return "This needs Preen's network filter. Turn it on in Firewall."
        case "unknown": return "Preen could not tell what belongs to this session, so nothing was touched."
        default:
            let who = agent.isEmpty ? "The session" : AgentLogText.line(agent, limit: 40)
            let what = switch action {
            case .pause: "was not paused"
            case .resume: "was not continued"
            case .stop: "was not stopped"
            case .cut: "was not cut off"
            case .uncut: "did not get the network back"
            }
            return "\(who) \(what). Nothing was changed."
        }
    }

    /// Why a program was left alone.
    static func spared(_ reason: String) -> String {
        switch reason {
        case "app": "an app with its own window"
        case "terminal": "a terminal program that can hold other work"
        case "preen": "part of Preen"
        case "other_user": "another person's program"
        case "changed": "it changed meanwhile"
        default: ""
        }
    }

    static func word(outcome: String, reason: String) -> String {
        switch outcome {
        case "paused": return "paused"
        case "continued": return "goes on"
        case "ended": return "ended"
        case "forced": return "ended by force"
        case "still_there": return "still running"
        case "gone": return "was already gone"
        case "failed": return "failed"
        case "spared":
            let why = spared(reason)
            return why.isEmpty ? "left alone" : "left alone: " + why
        default: return AgentLogText.line(outcome, limit: 40)
        }
    }

    static let allGone = "Its programs had already ended."

    public static func answer(_ r: AgentLogControlResult, action: AgentControlAction,
                              titles: [String] = [], agent: String = "") -> AgentControlAnswer {
        if r.state == "refused" {
            return AgentControlAnswer(lines: [refused(r.reason, action: action, titles: titles, agent: agent)])
        }
        let c = r.counts
        var lines: [String] = []
        switch r.state {
        case "paused":
            lines.append("Paused. \(programs(c.paused)) \(c.paused == 1 ? "is" : "are") held.")
        case "continued":
            lines.append(c.continued == 0 && c.gone > 0 ? allGone : "Goes on.")
        case "stopped" where c.ended + c.forced == 0 && c.gone > 0:
            lines.append(allGone)
        case "stopped":
            let forced = c.forced > 0 ? ", \(c.forced) of them by force" : ""
            lines.append("Stopped. \(programs(c.ended + c.forced)) ended\(forced).")
        case "cut":
            lines.append("Its network is cut. \(programs(c.cut)).")
        case "uncut":
            lines.append("Its network is back.")
        case "partly" where action == .cut:
            lines.append("Its network is cut. \(programs(c.cut)).")
            lines.append("Not all could be cut off.")
        case "partly":
            let what = action == .stop ? "be stopped" : action == .resume ? "go on" : "be paused"
            lines.append("Not all could \(what).")
        default:
            lines.append("Preen could not tell what happened.")
        }
        for (outcome, label) in [("failed", "Failed"), ("still_there", "Still running")] {
            let list = r.names.filter { $0.outcome == outcome }.map(\.name)
            if !list.isEmpty { lines.append("\(label): \(names(list))") }
        }
        let left = r.names.filter { $0.outcome == "spared" }
        var reasons = ["app", "terminal", "preen", "other_user", "changed"]
        for p in left where !reasons.contains(p.reason) { reasons.append(p.reason) }
        for reason in reasons {
            let list = left.filter { $0.reason == reason }.map(\.name)
            guard !list.isEmpty else { continue }
            let why = spared(reason)
            lines.append("Left alone: \(names(list))" + (why.isEmpty ? "" : " (\(why))"))
        }
        if r.incomplete {
            // The engine sets this also when it could not save which programs are paused.
            switch action {
            case .resume: lines.append("Preen could not save its list of paused programs.")
            case .stop: lines.append("Not every program may have been reached. Stop again.")
            case .pause: lines.append("Not every program may have been reached. Pause again.")
            default: lines.append("Not every program may have been reached.")
            }
        }
        if r.needsFg { lines.append("Type fg in its terminal to go on.") }
        if r.damaged { lines.append(damaged) }
        var out = AgentControlAnswer(lines: lines, warning: c.failed > 0 || c.stillThere > 0)
        if c.spared > 0 || c.failed > 0 || c.stillThere > 0 {
            out.details = r.names.prefix(50).map {
                AgentControlDetail(name: AgentLogText.line($0.name, limit: 120), pid: $0.pid,
                                   word: word(outcome: $0.outcome, reason: $0.reason))
            }
        }
        return out
    }
}
