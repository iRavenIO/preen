import Foundation

/// The words of what each agent may do.
public enum AgentsAccessText {
    public static let title = "What each agent may do"
    public static let lead = "As its settings files say it. Preen changes nothing here, and does not see what is switched on when an agent starts."
    public static let noAgent = "Preen found no settings of an agent it knows."
    public static let permissions = "Permissions"
    public static let servers = "Tool servers"
    public static let hooks = "Hooks"
    public static let files = "Files"
    public static let off = "Switched off"
    public static let nothingKnown = "Preen cannot tell what this agent may do without asking."
    public static let formUnread = "Preen cannot read the form of this agent's settings file."
    public static let cut = "There is more than Preen read, so something may be missing here."
    public static let partly = "Preen could not read this file, or not in full."
    public static let skipsWarning = "It does not warn before it stops asking."

    /// What was not read, first of all on the card; empty when everything was.
    public static func gaps(_ a: AgentsAccess) -> [String] {
        var out: [String] = []
        if a.formUnread { out.append(formUnread) }
        if !a.notRead.isEmpty {
            out.append("Preen could not read \(a.notRead.count == 1 ? "1 file" : "\(a.notRead.count) files") in full, so something may be missing here.")
        }
        if a.cut { out.append(cut) }
        return out
    }

    public static func words(_ f: AgentsFact) -> String {
        switch (f.permission, f.answer) {
        case (.commands, .yes): "Runs commands without asking"
        case (.commands, .no): "Asks before it runs commands"
        case (.commands, .unknown): "Running commands: Preen cannot tell"
        case (.edits, .yes): "Changes files without asking"
        case (.edits, .no): "Asks before it changes files, or may not"
        case (.edits, .unknown): "Changing files: Preen cannot tell"
        case (.network, .yes): "Uses the network without asking"
        case (.network, .no): "Asks before it uses the network, or may not"
        case (.network, .unknown): "Using the network: Preen cannot tell"
        case (.sandbox, .yes): "Has no sandbox, or can leave it"
        case (.sandbox, .no): "Runs in a sandbox"
        case (.sandbox, .unknown): "Sandbox: Preen cannot tell"
        }
    }

    /// Where an answer comes from; empty when nobody states it.
    public static func source(_ f: AgentsFact) -> String {
        if f.isDefault { return "The agent's own default" }
        guard let scope = f.scope else { return "" }
        return (f.profile.isEmpty ? "" : "Only with the profile \(f.profile) \u{00B7} ") + source(f.file, scope)
    }

    public static func source(_ file: String, _ scope: AgentsScope) -> String {
        switch scope {
        case .user: file
        case .project: "In one project \u{00B7} \(file)"
        case .plugin: "From a plugin \u{00B7} \(file)"
        }
    }

    /// What a server starts or reaches.
    public static func does(_ s: AgentsServer) -> String {
        switch (s.program.isEmpty, s.host.isEmpty) {
        case (false, false): "Starts \(s.program), reaches \(s.host)"
        case (false, true): "Starts \(s.program)"
        case (true, false): "Reaches \(s.host)"
        case (true, true): "Preen cannot tell what it starts"
        }
    }

    public static func words(_ h: AgentsHooks) -> String {
        guard h.count > 0 else { return "There are hooks that Preen could not read" }
        let what = h.count == 1 ? "Runs 1 command by itself" : "Runs \(h.count) commands by itself"
        let when = h.events.isEmpty ? "" : ", at " + h.events.joined(separator: ", ")
        return what + when + (h.unknown ? ". Preen could not read all of them" : "")
    }

    /// An empty list, said so that it never claims more than was read.
    public static func none(_ what: String, _ a: AgentsAccess) -> String {
        a.incomplete ? "Preen saw no \(what), but could not read everything." : "No \(what) in the files Preen read."
    }
    public static func noServers(_ a: AgentsAccess) -> String { none("tool server", a) }
    public static func noHooks(_ a: AgentsAccess) -> String { none("hook", a) }

    public static func notes(_ s: AgentsSettings) -> [String] {
        var rules: [String] = []
        if s.allow > 0 { rules.append("\(s.allow) allowed") }
        if s.ask > 0 { rules.append("\(s.ask) to ask about") }
        if s.deny > 0 { rules.append("\(s.deny) refused") }
        var out = rules.isEmpty ? [] : ["Its rules: " + rules.joined(separator: ", ") + "."]
        if s.trusted > 0 { out.append(s.trusted == 1 ? "Trusts 1 project folder." : "Trusts \(s.trusted) project folders.") }
        if s.skipsWarning { out.append(skipsWarning) }
        return out
    }

    public static func finding(_ s: AgentsSeverity) -> String { "\(AgentsText.severity(s)) risk" }
    public static func showAll(_ n: Int) -> String { "Show All \(n)" }
}
