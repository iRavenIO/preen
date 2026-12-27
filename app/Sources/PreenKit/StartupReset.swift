import Foundation

/// The end of `startup_reset`: what the reset of the background items list did, or would do.
/// `outcome` is done, failed, refused (macOS did not allow it, nothing changed), unknown (the tool exited non-zero
/// after it may have written) or would_run (a dry run).
public struct StartupResetDoneEvent: Codable, Sendable, Equatable {
    public var requestID: String
    public var dryRun: Bool
    public var outcome: String
    public var exitCode: Int
    public var message: String
    enum CodingKeys: String, CodingKey { case requestID = "request_id", dryRun = "dry_run", outcome, exitCode = "exit_code", message }
    public init(requestID: String = "x", dryRun: Bool, outcome: String, exitCode: Int = 0, message: String = "") {
        self.requestID = requestID; self.dryRun = dryRun; self.outcome = outcome; self.exitCode = exitCode; self.message = message
    }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        requestID = try c.decodeIfPresent(String.self, forKey: .requestID) ?? ""
        dryRun = try c.decodeIfPresent(Bool.self, forKey: .dryRun) ?? false
        outcome = try c.decodeIfPresent(String.self, forKey: .outcome) ?? ""
        exitCode = try c.decodeIfPresent(Int.self, forKey: .exitCode) ?? -1
        message = try c.decodeIfPresent(String.self, forKey: .message) ?? ""
    }
}

/// The words of the reset.
public enum StartupResetText {
    public static let line = "macOS keeps these in its background items list. Preen can reset that list."
    public static let button = "Reset list"
    public static let cancel = "Cancel"
    public static let title = "Reset the background items list?"
    public static let facts = [
        "This resets the background items list for every app on this Mac, not only the broken ones.",
        "Apps that start at login or run in the background will ask again, or show again in Login Items, the next time they open.",
        "Restart the Mac after the reset to finish it.",
    ]
    public static let done = "The background items list was reset. Restart the Mac to finish."
    /// Nothing can be put back, so no Restore is offered.
    public static let notUndoable = "Nothing can be put back."
    /// A failure that did not change the Mac: a quiet line.
    public static func failed(exitCode: Int, message: String) -> String {
        let first = DisplayText.safe(message.split(whereSeparator: \.isNewline).first.map(String.init) ?? "")
        let base = "The list was not reset. The tool stopped with status \(exitCode)."
        return first.isEmpty ? base : "\(base) \(first)"
    }
    /// macOS refused the tool its right: nothing changed. A quiet line that says what the person can do.
    public static let refused = "macOS did not allow the reset, so nothing changed. You can turn these items off in System Settings, Login Items."
    /// The one result in the warning look: the Mac may have changed.
    public static let unknown = "The reset may be partly done. Restart the Mac and look at Login Items."
    public static let wouldRun = "A dry run: Preen would reset the background items list. Nothing was changed."
    public static let noAnswer = "The reset did not get an answer. Restart the Mac and look at Login Items."
    public static let unsupported = "This version of Preen's engine cannot reset the list."
}
