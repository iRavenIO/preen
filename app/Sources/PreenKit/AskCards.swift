import Foundation

/// The cards of blocked sites that wait for the panel. A card that gave its place to a question of strict mode
/// comes back first, with the time it had left.
public struct AskCards {
    public struct Turn {
        public var card: FwAskCard
        public var countdown: AskCountdown
        public var refusal: String?
    }

    /// How many new cards wait; an older one that does not fit is dropped.
    public static let waiting = 3
    private var queue: [FwAskCard] = []
    private var aside: Turn?

    public init() {}

    public var count: Int { queue.count + (aside == nil ? 0 : 1) }

    /// Takes new cards, newest first. `shown` is the one on the screen.
    public mutating func offer(_ cards: [FwAskCard], shown: FwAskCard?) {
        for c in cards where c.id != shown?.id && c.id != aside?.card.id && !queue.contains(where: { $0.id == c.id }) {
            queue.append(c)
        }
        queue.sort { $0.group.newestSeq > $1.group.newestSeq }
        while queue.count > Self.waiting { queue.removeLast() }
    }

    public mutating func setAside(_ card: FwAskCard, countdown: AskCountdown, refusal: String?) {
        aside = Turn(card: card, countdown: countdown, refusal: refusal)
    }

    public mutating func next() -> Turn? {
        if let turn = aside {
            aside = nil
            return turn
        }
        return queue.isEmpty ? nil : Turn(card: queue.removeFirst(), countdown: AskCountdown(), refusal: nil)
    }
}

/// Where the ask panel stands, in screen coordinates: under Preen's item in the menu bar with right edges aligned,
/// else in the top right corner of the screen.
public enum AskPlace {
    /// The space between the menu bar and the panel.
    public static let below: CGFloat = 6
    /// The inset from the screen's edge.
    public static let inset: CGFloat = 12

    public static func frame(size: CGSize, item: CGRect?, visible: CGRect) -> CGRect {
        guard let item else {
            return CGRect(x: visible.maxX - inset - size.width, y: visible.maxY - inset - size.height,
                          width: size.width, height: size.height)
        }
        let x = min(max(item.maxX - size.width, visible.minX + inset), visible.maxX - size.width)
        return CGRect(x: x, y: item.minY - below - size.height, width: size.width, height: size.height)
    }
}

/// What the panel of a strict question shows. It is built again only when this changes: the countdown is compared
/// by its seconds and by the two hundredth part of the bar.
public struct AskShown: Equatable, Sendable {
    public var id: UInt64
    public var step: Int
    public var seconds: Int
    public var always: Bool
    public var line: String?
    public var busy: Bool
    public var canAlways: Bool
    public var more: Int

    public init(id: UInt64, fraction: Double, seconds: Int, always: Bool, line: String?, busy: Bool, canAlways: Bool,
                more: Int) {
        self.id = id; self.step = Int((min(1, max(0, fraction)) * 200).rounded()); self.seconds = seconds
        self.always = always; self.line = line; self.busy = busy; self.canAlways = canAlways; self.more = more
    }
}
