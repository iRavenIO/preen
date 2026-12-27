import Foundation

/// The app that stayed open after the request to quit, as the question on the
/// screen holds it. `pending` is the number of the engine's question: every
/// answer carries it.
public struct PendingQuitCard: Equatable, Sendable {
    public var plan: String
    public var appKey: String
    public var name: String
    public var running: [String]
    public var mainRunning: Bool
    public var forceOK: Bool
    public var tryAgainLeft: Bool
    public var pending: Int
    /// When the engine stops waiting and skips the app.
    public var expiresAt: Date

    public init(_ p: QuitPendingEvent, now: Date) {
        plan = p.plan; appKey = p.appKey; name = p.name; running = p.running; mainRunning = p.mainRunning
        forceOK = p.forceOK; tryAgainLeft = p.tryAgainLeft; pending = p.pending
        expiresAt = now.addingTimeInterval(TimeInterval(max(0, p.expiresInSeconds)))
    }

    /// Whole seconds left, never below zero.
    public func secondsLeft(now: Date) -> Int { max(0, Int(expiresAt.timeIntervalSince(now).rounded(.up))) }
}

/// The Force Quit confirmation: it is about one question of the engine.
public struct ForceDialog: Equatable, Sendable {
    public var plan: String
    public var appKey: String
    public var name: String
    public var pending: Int
}

/// What the person sees while an uninstall run quits apps.
public struct UninstallRun: Equatable, Sendable {
    /// Apps Preen is asking to quit, with the line shown for each.
    public var asking: [AskingLine] = []
    /// What has been done so far, one line for each step, with how well it went.
    public var steps: [UninstallLine] = []
    /// The same lines, as words only.
    public var done: [String] { steps.map(\.text) }
    public var card: PendingQuitCard?
    public var forceDialog: ForceDialog?
    /// The answer that is on its way to the engine. While it is, no other is sent.
    public var answering: QuitAnswer?
    /// A sentence about an answer the engine did not take. Shown once.
    public var notice: String?

    public struct AskingLine: Equatable, Sendable, Identifiable {
        public var appKey: String
        public var text: String
        public var id: String { appKey }
    }

    public var isEmpty: Bool { asking.isEmpty && steps.isEmpty && card == nil && notice == nil }
}
