import Foundation

/// The alerts the menu bar item can raise.
public enum AlertKind: String, Codable, CaseIterable, Sendable {
    case lowDisk, memoryPressure, threatFound, agentFlagged, firewallStopped, siteBlocked, trashLarge, agentAction, appUpdates
}

/// The screen a click on an alert opens.
public enum AlertTarget: String, Codable, Sendable {
    case cleanup, memory, protection, agentCheck, firewall
    /// Cleanup with the Trash group in focus.
    case trash
    /// The session of a dangerous action, at its step.
    case agentAction
    /// The page Updates.
    case updates
}

/// A button of a notification. Only the message about updates that are ready has them.
public enum AlertButton: String, Sendable { case quitAndInstall, later }

/// One alert to post now.
public struct PostedAlert: Equatable, Sendable {
    public let kind: AlertKind
    public let title: String
    public let body: String
    public let target: AlertTarget
    /// What the click opens within the screen: for a blocked site, the id of its card of "Blocked". Empty otherwise.
    public var detail: String = ""
    /// Set for an alert that must not take the place of another of its kind.
    public var id: String? = nil
    public var buttons: [AlertButton] = []

    /// What macOS knows the notification by: one per kind, or its own.
    public var identifier: String { "preen.\(id ?? kind.rawValue)" }
}

/// The settings of the alerts: one switch each, all on by default, and the disk threshold.
public struct AlertSettings: Codable, Equatable, Sendable {
    public static let thresholdChoices = [5, 10, 20, 50]
    public static let storeKey = "alertSettings"

    public var lowDisk = true
    public var memoryPressure = true
    public var threatFound = true
    public var agentFlagged = true
    public var firewallStopped = true
    /// "Tell me when a site is blocked".
    public var siteBlocked = true
    /// "Trash is large": the Trash holds 2 GB or more.
    public var trashLarge = true
    private var thresholdGB = 10

    public init() {}

    /// A saved value without a newer switch keeps the person's other switches; the missing one takes its default.
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        let d = AlertSettings()
        lowDisk = try c.decodeIfPresent(Bool.self, forKey: .lowDisk) ?? d.lowDisk
        memoryPressure = try c.decodeIfPresent(Bool.self, forKey: .memoryPressure) ?? d.memoryPressure
        threatFound = try c.decodeIfPresent(Bool.self, forKey: .threatFound) ?? d.threatFound
        agentFlagged = try c.decodeIfPresent(Bool.self, forKey: .agentFlagged) ?? d.agentFlagged
        firewallStopped = try c.decodeIfPresent(Bool.self, forKey: .firewallStopped) ?? d.firewallStopped
        siteBlocked = try c.decodeIfPresent(Bool.self, forKey: .siteBlocked) ?? d.siteBlocked
        trashLarge = try c.decodeIfPresent(Bool.self, forKey: .trashLarge) ?? d.trashLarge
        thresholdGB = try c.decodeIfPresent(Int.self, forKey: .thresholdGB) ?? d.thresholdGB
    }

    /// The disk threshold in GB. A value outside the choices reads as 10.
    public var diskThresholdGB: Int {
        get { Self.thresholdChoices.contains(thresholdGB) ? thresholdGB : 10 }
        set { thresholdGB = newValue }
    }

    public func isEnabled(_ kind: AlertKind) -> Bool {
        switch kind {
        case .lowDisk: return lowDisk
        case .memoryPressure: return memoryPressure
        case .threatFound: return threatFound
        case .agentFlagged: return agentFlagged
        case .firewallStopped: return firewallStopped
        case .siteBlocked: return siteBlocked
        case .trashLarge: return trashLarge
        // Its switches are in the Agents settings, so none is here.
        case .agentAction: return true
        // Its switch is on the page Updates.
        case .appUpdates: return true
        }
    }

    /// Reads the settings from a store; anything missing or unreadable gives the defaults.
    public static func load(from store: PreferenceStore) -> AlertSettings {
        guard let text = store.string(forKey: storeKey),
              let s = try? JSONDecoder().decode(AlertSettings.self, from: Data(text.utf8)) else { return AlertSettings() }
        return s
    }

    public func save(to store: PreferenceStore) {
        let enc = JSONEncoder()
        enc.outputFormatting = [.sortedKeys]
        if let data = try? enc.encode(self), let text = String(data: data, encoding: .utf8) {
            store.set(text, forKey: Self.storeKey)
        }
    }
}

/// The state of the firewall as the helper reports it.
public enum FirewallReading: Equatable, Sendable {
    case running, failed, unknown
    /// The helper could not read the rule file, so the rules are not in force. It never comes from a state.
    case unreadable
    /// Running, after the helper replaced a damaged rule file at that time from "copy" or "default".
    case repaired(Int64, String, Bool)

    /// The reading of a firewall state. Only a firewall the person turned on speaks: running when Preen holds pf
    /// on, failed when it does not and the helper names an error applying the rules. Anything else is unknown.
    public init(_ s: FwState?) {
        guard let s, s.enabled else { self = .unknown; return }
        if s.active {
            self = s.repairedFrom.map { .repaired(s.repaired ?? 0, $0, s.repairUnsaved == true) } ?? .running
            return
        }
        let e = (s.error ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        self = e.isEmpty ? .unknown : .failed
    }
}

/// One look at the Mac. A nil field means "not read this time"; its machine is left alone.
public struct AlertInput: Sendable {
    public var now: Date
    /// Free bytes on the startup volume, without purgeable space.
    public var freeBytes: UInt64?
    /// The memory pressure: "normal", "warning" or "critical".
    public var pressure: String?
    /// The keys of the harmful items a scan found now, the keep list already left out.
    public var threatKeys: Set<String>?
    /// The keys of the high-severity agent findings now, the keep list already left out.
    public var agentKeys: Set<String>?
    public var firewall: FirewallReading
    /// The bytes in the Trash, when the Trash was read this time.
    public var trashBytes: Int64?

    public init(now: Date, freeBytes: UInt64? = nil, pressure: String? = nil, threatKeys: Set<String>? = nil,
                agentKeys: Set<String>? = nil, firewall: FirewallReading = .unknown, trashBytes: Int64? = nil) {
        self.now = now; self.freeBytes = freeBytes; self.pressure = pressure
        self.threatKeys = threatKeys; self.agentKeys = agentKeys; self.firewall = firewall
        self.trashBytes = trashBytes
    }
}

/// What to do after one look.
public struct AlertOutcome: Equatable, Sendable {
    /// The alerts to post now.
    public var post: [PostedAlert] = []
    /// The conditions that hold now, whether or not their alert is on. The panel's alert line uses it.
    public var conditionsOn: Set<AlertKind> = []
}

/// The rules of the alerts, as a value. Time comes in with each look; nothing here sends or waits.
/// A disabled alert never posts; the crossing or finding it would have posted counts as seen.
public struct AlertState: Codable, Equatable, Sendable {
    static let gb: UInt64 = 1_000_000_000
    static let diskRearmMargin = 2 * gb
    static let diskRepeat: TimeInterval = 12 * 3600
    static let warningHold: TimeInterval = 10 * 60
    static let normalHold: TimeInterval = 5 * 60

    static let pressureCap: TimeInterval = 3600
    /// The Trash alert fires at this size (2 GB, as the sizes are shown).
    public static let trashLargeBytes: Int64 = 2_000_000_000
    /// It fires again only after the Trash was seen under this size (1 GB).
    public static let trashRearmBytes: Int64 = 1_000_000_000


    // Low disk
    private var diskArmed = true
    private var diskLastFired: Date?
    // Memory pressure
    private var memArmed = true
    private var memLastFired: Date?
    private var criticalStreak = 0
    private var warningSince: Date?
    private var normalSince: Date?
    // Findings
    private var seenThreats: Set<String> = []
    private var seenAgent: Set<String> = []
    /// The agent keys that held at the last check, so that their line is there after a restart. Hashes only.
    /// Optional so an older saved state still reads.
    private(set) var agentHigh: Set<String>?
    // Firewall
    private var firewallFailed = false
    /// The time of the repair of the rule file already told.
    private var repairTold: Int64?
    // Trash. True after the alert fired, until the Trash was seen under the re-arm size. Optional so an older saved state still reads.
    private var trashHeld: Bool?

    public init() {}

    public mutating func evaluate(_ input: AlertInput, settings: AlertSettings = AlertSettings()) -> AlertOutcome {
        var out = AlertOutcome()
        if let free = input.freeBytes { disk(free, input.now, settings, &out) }
        if let p = input.pressure { memory(p, input.now, settings, &out) }
        if let keys = input.threatKeys { threats(keys, settings, &out) }
        if let keys = input.agentKeys { agent(keys, settings, &out) }
        firewall(input.firewall, settings, &out)
        if let t = input.trashBytes { trash(t, settings, &out) }
        return out
    }

    private func post(_ kind: AlertKind, _ title: String, _ body: String, _ target: AlertTarget, _ out: inout AlertOutcome) {
        out.post.append(PostedAlert(kind: kind, title: title, body: body, target: target))
    }

    // MARK: low disk

    static func gbText(_ bytes: UInt64) -> String {
        let v = Double(bytes) / Double(gb)
        if v >= 10 { return String(Int(v)) }
        return String(format: "%.1f", (v * 10).rounded(.down) / 10)
    }

    private mutating func disk(_ free: UInt64, _ now: Date, _ s: AlertSettings, _ out: inout AlertOutcome) {
        let threshold = UInt64(s.diskThresholdGB) * Self.gb
        let below = free < threshold
        if below { out.conditionsOn.insert(.lowDisk) }
        var fire = false
        if diskArmed {
            if below { fire = true; diskArmed = false; diskLastFired = now }
        } else if free >= threshold + Self.diskRearmMargin {
            diskArmed = true
        } else if free < threshold / 2, let last = diskLastFired, now.timeIntervalSince(last) >= Self.diskRepeat {
            fire = true; diskLastFired = now
        }
        if fire && s.lowDisk {
            post(.lowDisk, "Startup disk is almost full",
                 "Your startup disk has \(Self.gbText(free)) GB free. Preen can show what takes the space.", .cleanup, &out)
        }
    }

    // MARK: memory pressure

    private mutating func memory(_ p: String, _ now: Date, _ s: AlertSettings, _ out: inout AlertOutcome) {
        switch p {
        case "critical":
            criticalStreak += 1; warningSince = warningSince ?? now; normalSince = nil
        case "warning":
            criticalStreak = 0; warningSince = warningSince ?? now; normalSince = nil
        case "normal":
            criticalStreak = 0; warningSince = nil
            normalSince = normalSince ?? now
            if let n = normalSince, now.timeIntervalSince(n) >= Self.normalHold { memArmed = true }
        default:
            return
        }
        let held = warningSince.map { now.timeIntervalSince($0) >= Self.warningHold } ?? false
        let on = criticalStreak >= 2 || held
        if on { out.conditionsOn.insert(.memoryPressure) }
        guard on, memArmed else { return }
        if let last = memLastFired, now.timeIntervalSince(last) < Self.pressureCap { return }
        memArmed = false
        memLastFired = now
        if s.memoryPressure {
            post(.memoryPressure, "Memory is under pressure",
                 "Memory is under pressure. Quitting an app that uses a lot of it helps most.", .memory, &out)
        }
    }

    // MARK: findings

    private mutating func threats(_ keys: Set<String>, _ s: AlertSettings, _ out: inout AlertOutcome) {
        if !keys.isEmpty { out.conditionsOn.insert(.threatFound) }
        let new = keys.subtracting(seenThreats)
        seenThreats.formUnion(keys)
        guard !new.isEmpty, s.threatFound else { return }
        let items = new.count == 1 ? "1 harmful item" : "\(new.count) harmful items"
        post(.threatFound, "Harmful items found", "Preen found \(items). Open Preen to choose what to do.", .protection, &out)
    }

    private mutating func agent(_ keys: Set<String>, _ s: AlertSettings, _ out: inout AlertOutcome) {
        agentHigh = keys
        if !keys.isEmpty { out.conditionsOn.insert(.agentFlagged) }
        let new = keys.subtracting(seenAgent)
        seenAgent.formUnion(keys)
        guard !new.isEmpty, s.agentFlagged else { return }
        post(.agentFlagged, "An AI agent file was flagged",
             "An AI agent file has text that may be an attack. Open Preen to see it.", .agentCheck, &out)
    }


    // MARK: trash

    private mutating func trash(_ bytes: Int64, _ s: AlertSettings, _ out: inout AlertOutcome) {
        if bytes < Self.trashRearmBytes { trashHeld = false }
        guard bytes >= Self.trashLargeBytes else { return }
        out.conditionsOn.insert(.trashLarge)
        guard trashHeld != true else { return }
        trashHeld = true
        if s.trashLarge {
            post(.trashLarge, "The Trash is large", "It holds \(SizeText.format(bytes)). Open Preen to empty it.", .trash, &out)
        }
    }

    // MARK: firewall

    private mutating func firewall(_ r: FirewallReading, _ s: AlertSettings, _ out: inout AlertOutcome) {
        switch r {
        case .unknown: return
        case .running: firewallFailed = false
        case .repaired(let at, let from, let unsaved):
            firewallFailed = false
            // Said once for each repair, in the words of the Firewall page.
            guard repairTold != at else { return }
            repairTold = at
            if s.firewallStopped {
                post(.firewallStopped, FirewallText.repairedTitle(from), FirewallText.repaired(from, unsaved: unsaved), .firewall, &out)
            }
        case .failed, .unreadable:
            out.conditionsOn.insert(.firewallStopped)
            if !firewallFailed {
                firewallFailed = true
                if s.firewallStopped {
                    let why: String
                    if case .unreadable = r { why = FirewallText.rulesUnreadable }
                    else { why = "The firewall is off: its rules could not be loaded." }
                    post(.firewallStopped, "The firewall is off", why, .firewall, &out)
                }
            }
        }
    }
}
