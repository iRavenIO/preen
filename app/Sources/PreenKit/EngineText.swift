import Foundation

/// What the person reads when Preen's background helper stops. The word
/// "engine" is never shown: the person meets Preen and its helper.
public enum EngineText {
    public static let stopped = "Preen's helper stopped. Restart it to go on."
    public static let restartButton = "Restart"
    /// For an error that has no words of the engine.
    public static let helperUnreachable = "Preen's helper could not be reached."

    /// An expired scan: the same words on every screen.
    public static let scanTooOldTitle = "This scan is too old"
    public static let scanTooOld = "Preen only cleans from a recent scan, so nothing is removed by mistake. Nothing was removed."
    public static let scanAgainButton = "Scan Again"
    /// A yes that waited too long. The scan is still good: the person presses Clean again.
    public static let planTooOld = "Nothing was removed. Too much time passed after your yes. Press Clean again."
    /// The same, where the screen needs a new scan first.
    public static let planTooOldNewScan = "Nothing was removed. Too much time passed after your yes. Scan again."

    /// Why the helper ended, in one sentence that also says what to do.
    public static func exitMessage(_ e: EngineExit) -> String {
        (e.bySignal ? "Preen's helper was stopped by the system." : "Preen's helper stopped unexpectedly.") + " Restart it to go on."
    }
}
