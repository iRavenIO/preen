import Foundation

/// The alerts the menu bar item can raise.
public enum AlertKind: String, Codable, CaseIterable, Sendable {
    case lowDisk, memoryPressure, threatFound, agentFlagged, firewallStopped, siteBlocked
}

/// The screen a click on an alert opens.
public enum AlertTarget: String, Codable, Sendable {
    case cleanup, memory, protection, agentCheck, firewall
}

/// One alert to post now.
public struct PostedAlert: Equatable, Sendable {
    public let kind: AlertKind
    public let title: String
    public let body: String
    public let target: AlertTarget
    /// What the click opens within the screen: for a blocked site, the id of its card of "Blocked". Empty otherwise.
    public var detail: String = ""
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
    /// "Tell me when a site is blocked" (design 21).
    public var siteBlocked = true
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
public enum FirewallReading: Sendable {
    case running, failed, unknown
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

    public init(now: Date, freeBytes: UInt64? = nil, pressure: String? = nil, threatKeys: Set<String>? = nil,
                agentKeys: Set<String>? = nil, firewall: FirewallReading = .unknown) {
        self.now = now; self.freeBytes = freeBytes; self.pressure = pressure
        self.threatKeys = threatKeys; self.agentKeys = agentKeys; self.firewall = firewall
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
    // Firewall
    private var firewallFailed = false

    public init() {}

    public mutating func evaluate(_ input: AlertInput, settings: AlertSettings = AlertSettings()) -> AlertOutcome {
        var out = AlertOutcome()
        if let free = input.freeBytes { disk(free, input.now, settings, &out) }
        if let p = input.pressure { memory(p, input.now, settings, &out) }
        if let keys = input.threatKeys { threats(keys, settings, &out) }
        if let keys = input.agentKeys { agent(keys, settings, &out) }
        firewall(input.firewall, settings, &out)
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
        if !keys.isEmpty { out.conditionsOn.insert(.agentFlagged) }
        let new = keys.subtracting(seenAgent)
        seenAgent.formUnion(keys)
        guard !new.isEmpty, s.agentFlagged else { return }
        post(.agentFlagged, "An AI agent file was flagged",
             "An AI agent file has text that may be an attack. Open Preen to see it.", .agentCheck, &out)
    }

    // MARK: firewall

    private mutating func firewall(_ r: FirewallReading, _ s: AlertSettings, _ out: inout AlertOutcome) {
        switch r {
        case .unknown: return
        case .running: firewallFailed = false
        case .failed:
            out.conditionsOn.insert(.firewallStopped)
            if !firewallFailed {
                firewallFailed = true
                if s.firewallStopped {
                    post(.firewallStopped, "The firewall is off",
                         "The firewall is off: its rules could not be loaded.", .firewall, &out)
                }
            }
        }
    }
}
