import Foundation

/// The words of the message about a dangerous action of an agent. Every text an agent wrote goes through
/// `clean` or `command` before it is kept, and views draw it verbatim.
public enum AgentWarningText {
    struct Phrase { var past, tried, now, maybe: String }

    /// What each high rule of the engine means, in the past and for an action that did not succeed. A rule whose
    /// sentence carries a detail has words that are true for all its cases.
    static let phrases: [String: Phrase] = [
        "secret-read": Phrase(past: "read keys, passwords or cookies", tried: "tried to read keys, passwords or cookies",
                              now: "is reading keys, passwords or cookies",
                              maybe: "may have read keys, passwords or cookies"),
        "secret-sent": Phrase(past: "sent a secret to another computer",
                              tried: "tried to send a secret to another computer",
                              now: "is sending a secret to another computer",
                              maybe: "may have sent a secret to another computer"),
        "run-download": Phrase(past: "downloaded a program and ran it", tried: "tried to download a program and run it",
                              now: "is downloading a program and running it",
                              maybe: "may have downloaded a program and run it"),
        "big-delete": Phrase(past: "deleted a whole folder or disk", tried: "tried to delete a whole folder or disk",
                              now: "is deleting a whole folder or disk",
                              maybe: "may have deleted a whole folder or disk"),
        "history-rewritten": Phrase(past: "rewrote or deleted a branch on a remote",
                                    tried: "tried to rewrite or delete a branch on a remote",
                              now: "is rewriting or deleting a branch on a remote",
                              maybe: "may have rewritten or deleted a branch on a remote"),
        "security-off": Phrase(past: "turned off or reset a protection of the Mac",
                               tried: "tried to turn off or reset a protection of the Mac",
                              now: "is turning off or resetting a protection of the Mac",
                              maybe: "may have turned off or reset a protection of the Mac"),
        "own-rules": Phrase(past: "changed the settings or instructions of an agent",
                            tried: "tried to change the settings or instructions of an agent",
                              now: "is changing the settings or instructions of an agent",
                              maybe: "may have changed the settings or instructions of an agent"),
        "starts-itself": Phrase(past: "set something to start by itself", tried: "tried to set something to start by itself",
                              now: "is setting something to start by itself",
                              maybe: "may have set something to start by itself"),
        "no-questions": Phrase(past: "started an agent that asks no questions",
                               tried: "tried to start an agent that asks no questions",
                              now: "is starting an agent that asks no questions",
                              maybe: "may have started an agent that asks no questions"),
        "hidden-code": Phrase(past: "ran code that was hidden by encoding",
                              tried: "tried to run code that was hidden by encoding",
                              now: "is running code that was hidden by encoding",
                              maybe: "may have run code that was hidden by encoding"),
    ]
    static let unknown = Phrase(past: "did something that needs a look", tried: "tried to do something that needs a look",
                                now: "is doing something that needs a look",
                                maybe: "may have done something that needs a look")

    public static func knows(rule: String) -> Bool { phrases[rule] != nil }

    public static func phrase(rule: String, outcome: AgentWarningOutcome = .ended) -> String {
        let p = phrases[rule] ?? unknown
        switch outcome {
        case .running: return p.now
        case .ended: return p.past
        case .failed, .refused: return p.tried
        case .unknown: return p.maybe
        }
    }

    /// The phrase as a line of its own, in the list of what Preen no longer asks about.
    public static func listed(rule: String) -> String {
        let p = phrase(rule: rule)
        return p.prefix(1).uppercased() + p.dropFirst()
    }

    public static func advice(rule: String) -> String {
        switch rule {
        case "secret-sent": "What was sent cannot be called back. Replace the keys and passwords in it."
        case "big-delete": "Look whether something you need is gone; the Trash does not hold it."
        case "starts-itself", "security-off", "own-rules":
            "Look at what it changed and take it back if you did not ask for it."
        case "run-download": "Pause it and look at what it started."
        default: ""
        }
    }

    public static let failedLine = "It did not succeed."

    public static func outcome(_ o: AgentWarningOutcome) -> String {
        switch o {
        case .running: "Still running."
        case .ended: "It ended without an error."
        case .failed, .refused: failedLine
        case .unknown: ""
        }
    }

    public static func several(_ n: Int) -> String { "\(n) actions need a look" }

    public static func holds(agent: String, programs: Int?) -> String {
        let who = agent.isEmpty ? "The agent" : agent
        guard let n = programs, n > 0 else { return "Pause holds \(who) and the programs it started." }
        return "Pause holds \(who) and the \(n == 1 ? "1 program" : "\(n) programs") it started."
    }

    public static func dontAsk(project: String) -> String { "Do not ask again for this in \(project)" }
    public static let dontAskThese = "Do not ask again for these"

    /// The words of the box: one project is named.
    public static func dontAsk(_ m: AgentWarningMessage) -> String {
        let projects = Set(m.items.map(\.project).filter { !$0.isEmpty })
        return projects.count == 1 ? dontAsk(project: projects.first ?? "") : dontAskThese
    }

    // The message's own words.
    public static let skip = "Skip"
    public static let leavePaused = "Leave Paused"
    public static let show = "Show in Timeline"
    public static let ok = "Close"

    public static func isPaused(agent: String) -> String { (agent.isEmpty ? "The agent" : agent) + " is paused" }
    public static func andMore(_ n: Int) -> String { AgentControlText.andMore(n) }

    /// The name of a line's Pause for VoiceOver.
    public static func pause(agent: String, project: String) -> String {
        let who = agent.isEmpty ? "the agent" : agent
        return project.isEmpty ? "Pause \(who)" : "Pause \(who) in \(project)"
    }

    /// How long ago an action started: a message is about moments, so the first minute is counted.
    public static func ago(_ d: Date, now: Date) -> String {
        let s = Int(max(0, now.timeIntervalSince(d)))
        guard s < 60 else { return AgentLogText.ago(d, now: now) }
        return s == 1 ? "1 second ago" : "\(s) seconds ago"
    }

    /// What VoiceOver says when the message appears.
    public static func spoken(_ m: AgentWarningMessage) -> String {
        let advice = m.count == 1 ? m.items.first?.advice ?? "" : ""
        return advice.isEmpty ? m.title : m.title + ". " + advice
    }

    // The notification.
    public static func projectLine(_ names: [String]) -> String {
        names.isEmpty ? "Open Preen to see it." : "Project: " + names.joined(separator: ", ")
    }

    // Settings.
    public static let section = "Agents"
    public static let ask = "Ask when an agent does something dangerous"
    public static let showAs = "Show as"
    public static let asMessage = "Message"
    public static let asNotification = "Notification"
    public static let pauseAtOnce = "Pause at once for dangerous actions"
    public static let pauseAtOnceDetail = "Preen pauses the agent as soon as it sees the action. The action itself is already done."
    public static let notAsked = "Preen no longer asks about these"
    public static let askAgain = "Ask Again"
    public static let askAgainAll = "Ask Again for All"

    // The menu bar panel.
    public static let menuTitle = "Agents"
    public static func needLook(_ n: Int) -> String { n == 1 ? "1 action needs a look" : several(n) }
    public static func paused(_ n: Int) -> String { "\(n) paused" }
    public static func atWork(_ n: Int) -> String { "\(n) at work" }

    // Quitting.
    public static func quitTitle(_ n: Int) -> String {
        n == 1 ? "1 session is still paused" : "\(n) sessions are still paused"
    }
    public static func quitText(_ n: Int) -> String {
        n == 1 ? "It stays paused until you continue it." : "They stay paused until you continue them."
    }
    public static let continueAndQuit = "Continue Them and Quit"
    public static let quit = "Quit"
    public static let cancel = "Cancel"
    public static func quitCut(_ names: [String]) -> String {
        "The network of " + AgentControlText.names(names) + " stays cut."
    }
    public static let notQuitTitle = "Preen did not quit"
    public static func stillPaused(_ held: [AgentControlHeld]) -> String {
        "Still paused: " + AgentControlText.names(held.map { $0.title.isEmpty ? $0.agent : $0.title }) + "."
    }

    public static func pausedNow(_ agent: String) -> String { "Preen paused \(agent)." }
    public static func notPaused(_ agent: String, why: String) -> String {
        "Preen could not pause \(agent)." + (why.isEmpty ? "" : " " + clean(why))
    }

    /// An agent's text on one line, without control characters or any direction mark.
    public static func clean(_ s: String, limit: Int = AgentLogText.lineLimit) -> String {
        let marks: Set<Unicode.Scalar> = ["\u{200E}", "\u{200F}", "\u{061C}"]
        let line = AgentLogText.oneLine(s, limit: limit)
        return String(String.UnicodeScalarView(line.unicodeScalars.filter { !marks.contains($0) }))
    }

    /// At most three lines of a command; an ellipsis says that there is more.
    public static func command(_ s: String) -> String {
        // Only the start of a very long text is split at all.
        let head = String(String.UnicodeScalarView(s.unicodeScalars.prefix(4000)))
        let lines = head.split(whereSeparator: \.isNewline)
        var out = lines.prefix(3).map { clean(String($0)) }
        if lines.count > 3 || head.unicodeScalars.count < s.unicodeScalars.count {
            // Nothing but line breaks at the start leaves no line to mark.
            if out.isEmpty { return "…" }
            out[out.count - 1] += " …"
        }
        return out.joined(separator: "\n")
    }
}
