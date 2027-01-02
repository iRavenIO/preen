import Foundation

/// The scans that run on a schedule, and the updates of apps. The updates come last: a download can take long.
public enum ScheduleKind: String, Codable, CaseIterable, Sendable {
    case protectionQuick, agentCheck, cleanupSize, appUpdates

    /// The scans only measure. The updates change apps, so their switch stands on the page Updates, behind a question.
    public static let scans: [ScheduleKind] = [.protectionQuick, .agentCheck, .cleanupSize]
}

public enum ScheduleFrequency: String, Codable, Sendable {
    case off, daily, weekly
}

/// One schedule: off, daily or weekly, at a time of day. `weekday` follows `Calendar` (1 is Sunday).
public struct ScheduleSetting: Codable, Equatable, Sendable {
    public var frequency: ScheduleFrequency
    public var hour: Int
    public var minute: Int
    public var weekday: Int

    public init(_ frequency: ScheduleFrequency, hour: Int = 12, minute: Int = 0, weekday: Int = 2) {
        self.frequency = frequency; self.hour = hour; self.minute = minute; self.weekday = weekday
    }

    var components: DateComponents {
        var c = DateComponents()
        c.hour = min(max(hour, 0), 23)
        c.minute = min(max(minute, 0), 59)
        if frequency == .weekly { c.weekday = min(max(weekday, 1), 7) }
        return c
    }

    /// The latest slot at or before `date`.
    func latestSlot(atOrBefore date: Date, _ cal: Calendar) -> Date? {
        guard frequency != .off else { return nil }
        return cal.nextDate(after: date.addingTimeInterval(1), matching: components,
                            matchingPolicy: .nextTime, direction: .backward)
    }

    /// The first slot after `date`.
    func firstSlot(after date: Date, _ cal: Calendar) -> Date? {
        guard frequency != .off else { return nil }
        return cal.nextDate(after: date, matching: components, matchingPolicy: .nextTime)
    }
}

/// The schedules and how they are kept.
public struct ScanSchedules: Codable, Equatable, Sendable {
    public static let storeKey = "scanSchedules"
    public static let lastRunKey = "scanLastRuns"
    static let lateAfter: TimeInterval = 24 * 3600

    public var protectionQuick = ScheduleSetting(.daily, hour: 12, minute: 0)
    public var agentCheck = ScheduleSetting(.daily, hour: 12, minute: 15)
    public var cleanupSize = ScheduleSetting(.weekly, hour: 12, minute: 30, weekday: 2)
    /// Off until the person said yes.
    public var appUpdates = ScheduleSetting(.off, hour: 13, minute: 0)

    public init() {}

    /// A saved value without a newer schedule keeps the person's other ones; the missing one takes its default.
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        let d = ScanSchedules()
        protectionQuick = try c.decodeIfPresent(ScheduleSetting.self, forKey: .protectionQuick) ?? d.protectionQuick
        agentCheck = try c.decodeIfPresent(ScheduleSetting.self, forKey: .agentCheck) ?? d.agentCheck
        cleanupSize = try c.decodeIfPresent(ScheduleSetting.self, forKey: .cleanupSize) ?? d.cleanupSize
        appUpdates = try c.decodeIfPresent(ScheduleSetting.self, forKey: .appUpdates) ?? d.appUpdates
    }

    public subscript(kind: ScheduleKind) -> ScheduleSetting {
        get {
            switch kind {
            case .protectionQuick: return protectionQuick
            case .agentCheck: return agentCheck
            case .cleanupSize: return cleanupSize
            case .appUpdates: return appUpdates
            }
        }
        set {
            switch kind {
            case .protectionQuick: protectionQuick = newValue
            case .agentCheck: agentCheck = newValue
            case .cleanupSize: cleanupSize = newValue
            case .appUpdates: appUpdates = newValue
            }
        }
    }

    /// The schedules due now. The caller checks once a minute, passes the time each scan last ran and the
    /// time the app started. A schedule is due when its latest slot at or before `now` is after its last
    /// run, so a Mac that slept through many slots gives one run. A slot that fell before `launch` (the
    /// app was not running) counts only when it was more than a day before `launch`; otherwise the
    /// schedule waits for its next slot. A scan that never ran waits for its next slot too. Off is never due.
    public func due(now: Date, lastRun: [ScheduleKind: Date], launch: Date,
                    calendar: Calendar = .current) -> [ScheduleKind] {
        ScheduleKind.allCases.filter { kind in
            let s = self[kind]
            guard let slot = s.latestSlot(atOrBefore: now, calendar) else { return false }
            let last = lastRun[kind]
            if let last, slot <= last { return false }
            // A run in the hour before a slot covers it: the hour that repeats when the clocks go back
            // must not run a daily scan twice.
            if let last, slot.timeIntervalSince(last) <= 3600 { return false }
            if slot > launch { return true }
            // The slot fell before the app started: a missed run.
            guard let last, let missed = s.firstSlot(after: last, calendar) else { return false }
            return launch.timeIntervalSince(missed) > Self.lateAfter
        }
    }

    public static func load(from store: PreferenceStore) -> ScanSchedules {
        guard let text = store.string(forKey: storeKey),
              let v = try? JSONDecoder().decode(ScanSchedules.self, from: Data(text.utf8)) else { return ScanSchedules() }
        return v
    }

    public func save(to store: PreferenceStore) {
        let enc = JSONEncoder()
        enc.outputFormatting = [.sortedKeys]
        if let d = try? enc.encode(self), let t = String(data: d, encoding: .utf8) { store.set(t, forKey: Self.storeKey) }
    }

    /// The time each scan last ran, kept as seconds since 1970.
    public static func loadLastRuns(from store: PreferenceStore) -> [ScheduleKind: Date] {
        guard let text = store.string(forKey: lastRunKey),
              let raw = try? JSONDecoder().decode([String: Double].self, from: Data(text.utf8)) else { return [:] }
        var out: [ScheduleKind: Date] = [:]
        for (k, v) in raw { if let kind = ScheduleKind(rawValue: k) { out[kind] = Date(timeIntervalSince1970: v) } }
        return out
    }

    public static func saveLastRuns(_ runs: [ScheduleKind: Date], to store: PreferenceStore) {
        let raw = Dictionary(uniqueKeysWithValues: runs.map { ($0.key.rawValue, $0.value.timeIntervalSince1970) })
        if let d = try? JSONEncoder().encode(raw), let t = String(data: d, encoding: .utf8) { store.set(t, forKey: lastRunKey) }
    }
}
