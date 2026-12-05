import Foundation

/// How a page opens (design 2026-12-05, section 2): a page that reads something before it can show its content
/// opens on the loading state, for at least `minimum` seconds, until its first answer. A failed read is an answer
/// too, so the loading state never stays for ever.
public enum PageLoadRule {
    /// The title of the loading state.
    public static let title = "Loading"
    /// The shortest time the loading state shows, so a fast answer does not flash.
    public static let minimum: TimeInterval = 0.4

    /// True when the page shows its content.
    /// - Parameters:
    ///   - answered: the page's first answer came (content or a failure).
    ///   - answeredAtOpen: it had already come when the page opened: the content shows at once.
    ///   - openedAt: when the page opened.
    ///   - still: a still picture, or a fixed clock in a test: no wait.
    public static func showsContent(answered: Bool, answeredAtOpen: Bool, openedAt: Date, now: Date, still: Bool) -> Bool {
        guard answered else { return false }
        if answeredAtOpen || still { return true }
        return now.timeIntervalSince(openedAt) >= minimum
    }

    /// The seconds still to wait before the content shows, once the answer came.
    public static func remaining(openedAt: Date, now: Date) -> TimeInterval {
        max(0, minimum - now.timeIntervalSince(openedAt))
    }
}

extension MemoryModel {
    /// True once the first read ended: figures, a failure, or Preen's helper gone.
    public var firstAnswerCame: Bool { snapshot != nil || readFailure != nil || engineGone != nil }
}

extension StartupModel {
    /// True once the first read ended: the list, a failure, or Preen's helper gone.
    public var firstAnswerCame: Bool { snapshot != nil || readFailure != nil || engineGone != nil }
}

extension FirewallModel {
    /// True once the first `fw_state` or its failure came. Without a helper this is the quiet no-helper state.
    public var firstAnswerCame: Bool { state != .loading }
}

extension NetworkModel {
    /// True once the first list came, or failed, and with the history the first `net_live` was asked too.
    public var firstAnswerCame: Bool {
        switch phase {
        case .idle, .loading: false
        case .failed: true
        case .shown: !history || liveTried
        }
    }
}
