import Foundation

/// The words of the page Programs and Network. Names, paths and arguments are data: the views draw them verbatim.
extension AgentLogText {
    public static let programsTab = "Programs and Network"
    public static let networkTitle = "Network"
    public static let searchPrograms = "Search programs and hosts"
    public static let runningOnly = "Running"
    public static let notInTheLog = "Not in the log"
    public static let notInAgentsLog = "Not in the agent's own log"
    public static let sharedSession = "Shared with another session"
    public static let endNotSeen = "End not seen"
    public static let running = "Running"
    public static let ended = "Ended"
    public static let noPrograms = "No program of this session was seen."
    public static let noProgramsForFilter = "No program for this filter."
    public static let noHosts = "No host was seen."
    public static let listSource = "Preen looks every 2 seconds. Programs that ended sooner can be missing."
    public static let monitorSource = "Every program is recorded, also the short ones."
    public static let monitorLost = "The monitor stopped. Preen looks every 2 seconds."
    public static let partSource = "For part of this session every program was recorded; for the rest Preen looked "
        + "every 2 seconds."
    public static let programsCut = "Only the newest 5,000 programs are shown."
    public static let removeHostFilter = "Show the programs of every host"
    public static let pathTitle = "Path"
    public static let folderTitle = "Folder"
    public static let argumentsTitle = "Arguments"
    public static let argumentsCut = "The arguments are cut."
    public static let startedBy = "Started by"
    public static let pidTitle = "ID of the process"
    public static let hostsTitle = "Hosts"

    /// How the programs of the page were found. A lost monitor never says that every program is recorded.
    public static func sourceLine(_ source: String, since: Date?, lost: Bool, timeZone: TimeZone = .current) -> String {
        if lost { return monitorLost }
        switch source {
        case "monitor": return monitorSource
        case "list": return listSource
        case "both":
            guard let since else { return partSource }
            return "Since \(times(since, since, timeZone: timeZone)) every program is recorded; before that "
                + "Preen looked every 2 seconds."
        default: return ""
        }
    }
    /// The end of a program in its details: with its code when the monitor told one that is not 0.
    public static func programEnd(_ p: AgentLogProgram) -> String {
        if let code = p.exit, code != 0 { return "Ended with code \(code)" }
        return ended
    }
    public static func programsSince(_ d: Date, timeZone: TimeZone = .current) -> String {
        "Programs are recorded since \(clock(d, date: true, timeZone: timeZone))."
    }
    public static func programsLeftOut(_ n: Int) -> String {
        n == 1 ? "1 program was not recorded." : "\(n) programs were not recorded."
    }
    public static func hostCount(_ n: Int) -> String { n == 1 ? "1 host" : "\(n) hosts" }
    public static func programCount(_ n: Int) -> String { n == 1 ? "1 program" : "\(n) programs" }
    public static func moreHosts(_ n: Int) -> String { n == 1 ? "1 more host" : "\(n) more hosts" }
    public static func timesOver(_ name: String, _ n: Int) -> String { "\(name), \(n) times" }
    public static func notInLogCount(_ n: Int) -> String { "\(n) not in the agent's own log" }

    /// The name of a host, its address when it has none.
    public static func hostName(_ h: AgentLogHost) -> String {
        line(h.host.isEmpty ? h.address : h.host, limit: 120)
    }
    public static func hostPort(_ h: AgentLogHost) -> String { portProto(h.port, h.proto) }
    private static func portProto(_ port: Int, _ proto: String) -> String {
        FirewallText.portProto(port, line(proto, limit: 16))
    }

    public static func programName(_ p: AgentLogProgram) -> String { line(p.name, limit: 80) }
    /// The arguments behind the name; the path when there are none.
    public static func programCommand(_ p: AgentLogProgram) -> String { line(p.args.isEmpty ? p.path : p.args) }

    public static func programStarted(_ p: AgentLogProgram, timeZone: TimeZone = .current) -> String {
        p.start.map { "started " + clock($0, timeZone: timeZone) } ?? ""
    }
    /// Until `now` for one that runs. Nothing when nobody saw it end.
    public static func programDuration(_ p: AgentLogProgram, now: Date) -> String {
        programSeconds(p, now: now).map(duration) ?? ""
    }
    static func programSeconds(_ p: AgentLogProgram, now: Date) -> TimeInterval? {
        guard !p.endUnknown, let a = p.start, let b = p.running ? now : p.end else { return nil }
        return max(0, b.timeIntervalSince(a))
    }
    public static func programState(_ p: AgentLogProgram) -> String {
        p.running ? running : p.endUnknown ? endNotSeen : ended
    }

    /// What VoiceOver says for one program.
    public static func programVoice(_ p: AgentLogProgram, now: Date, timeZone: TimeZone = .current) -> String {
        [programName(p), programCommand(p), programStarted(p, timeZone: timeZone),
         programSeconds(p, now: now).map(spokenDuration) ?? "", programState(p),
         p.unlogged ? notInAgentsLog : "", p.shared.isEmpty ? "" : sharedSession,
         p.hosts.isEmpty ? "" : hostCount(p.hosts.count + p.moreHosts)]
            .filter { !$0.isEmpty }.joined(separator: ", ")
    }

    public static func hostVoice(_ h: AgentLogHost, timeZone: TimeZone = .current) -> String {
        [hostName(h), "port " + hostPort(h), programCount(h.programs), times(h.first, h.last, timeZone: timeZone)]
            .filter { !$0.isEmpty }.joined(separator: ", ")
    }
}
