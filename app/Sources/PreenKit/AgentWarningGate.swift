import Foundation

/// The keys the message about a dangerous action hears, and only while its panel has the key.
public enum AgentWarningKey: Equatable, Sendable {
    case enter, escape

    /// Return, Enter and Escape without Command, Control or Option. Other keys are not the message's.
    public init?(keyCode: UInt16, modified: Bool) {
        switch keyCode {
        case 36 where !modified, 76 where !modified: self = .enter
        case 53 where !modified: self = .escape
        default: return nil
        }
    }

    /// What the key does in this message. No key stops anything: on the question of Stop, Return is Cancel.
    public func does(_ m: AgentWarningMessage) -> AgentWarningDeed? {
        switch (m.phase, self) {
        case (.pausing, _), (.stopping, _): nil
        case (.confirmStop, _): .cancelStop
        case (_, .escape), (.done, .enter), (.refused, .enter): .skip
        case (.ask, .enter): m.session == nil ? nil : .pause
        case (.paused, .enter): .resume
        }
    }
}

public enum AgentWarningDeed: Equatable, Sendable { case skip, pause, resume, stop, confirmStop, cancelStop, retry }

/// A click or a key meant for another window must not pause, continue or stop anything: for a moment after the
/// message appears or changes, only the clicks that touch no program count.
public struct AgentWarningGate: Sendable {
    public static let wait: TimeInterval = 1
    /// How long Skip takes no click after the next message took the place of one, so that a double click does not
    /// skip it unread.
    public static let between: TimeInterval = 0.5

    private var seen: AgentWarningMessage?
    private var since: Date?
    private var replaced: Date?

    public init() {}

    /// The message is on the screen like this now. A change starts the wait again; the box "Do not ask again"
    /// is the person's own change and does not.
    public mutating func show(_ message: AgentWarningMessage, at now: Date) {
        var m = message
        m.dontAsk = false
        guard m != seen else { return }
        // A message that grew keeps what it listed; the next one shares nothing with it.
        if let seen, Set(seen.hashes).isDisjoint(with: m.hashes) { replaced = now }
        seen = m
        since = now
    }

    public func allows(_ deed: AgentWarningDeed, byKey: Bool = false, at now: Date) -> Bool {
        if !byKey && deed == .skip, let replaced, now.timeIntervalSince(replaced) < Self.between { return false }
        if !byKey && (deed == .skip || deed == .cancelStop) { return true }
        guard let since else { return false }
        return now.timeIntervalSince(since) >= Self.wait
    }

    /// Whether a message can be drawn at all: a locked or sleeping Mac, no screen or no panel means a
    /// notification instead.
    public static func canDraw(awake: Bool, screens: Int, panel: Bool) -> Bool { awake && screens > 0 && panel }
}
