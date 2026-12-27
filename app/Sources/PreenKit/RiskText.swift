import Foundation

/// The three risk levels of the engine in plain words, and the lines that say
/// why an item or a group is not selected. No code word ("review",
/// "never-auto") reaches the screen. Safe items carry no label: they are the
/// normal case.
public enum RiskText {
    public static let checkFirst = "Check first"
    public static let asksFirst = "Asks first"

    /// The label of a risk level, or nil for safe.
    public static func label(_ risk: String) -> String? {
        switch risk {
        case "review": checkFirst
        case "never-auto": asksFirst
        default: nil
        }
    }

    /// The tooltip of a label.
    public static func help(_ risk: String) -> String? {
        switch risk {
        case "review": "Check first: you may still want this, so Preen did not select it."
        case "never-auto": "Asks first: Preen asks you about this one on its own before it goes."
        default: nil
        }
    }

    /// The names of the apps a group waits for, in the order met, without repeats.
    private static func waitingApps(_ items: [ItemBody]) -> [String] {
        var out: [String] = []
        for i in items where i.blocked == "owner-running" {
            let n = i.blockedBy.isEmpty ? "its app" : i.blockedBy
            if !out.contains(n) { out.append(n) }
        }
        return out
    }

    /// The line under the name on a tile: how many are selected and how much,
    /// then why the others are not. Nil for a group with no items.
    public static func tileLine(items: [ItemBody], selected: Set<String>) -> String? {
        guard !items.isEmpty else { return nil }
        let chosen = items.filter { selected.contains($0.id) }
        let size = SizeText.format(chosen.reduce(0) { $0 + $1.sizeOnDisk })
        let rest = items.filter { !selected.contains($0.id) }
        var parts: [String] = []
        if chosen.isEmpty, items.allSatisfy({ $0.risk == "never-auto" }) {
            return "\(asksFirst). Select the ones you want."
        }
        // The size stands above this line: it is said again only for a part of the group.
        parts.append(chosen.isEmpty ? "None of \(items.count) selected"
                     : !rest.isEmpty ? "\(chosen.count) of \(items.count) selected, \(size)"
                     : items.count == 1 ? "1 item selected" : items.count == 2 ? "Both items selected" : "All \(items.count) items selected")
        let waiting = rest.filter { $0.blocked == "owner-running" }
        if !waiting.isEmpty {
            let names = waitingApps(waiting)
            let who = names.count == 1 ? names[0] : "\(names.count) apps"
            parts.append("\(waiting.count) \(waiting.count == 1 ? "waits" : "wait") for \(who) to quit")
        }
        let unread = rest.filter { $0.blocked.isEmpty && $0.partial && !$0.isCommandItem }
        if !unread.isEmpty { parts.append("\(unread.count) could not be read in full") }
        let ask = rest.filter { $0.risk == "never-auto" && $0.blocked.isEmpty && !$0.partial }
        if !ask.isEmpty, ask.count < items.count { parts.append("\(ask.count) \(ask.count == 1 ? "asks" : "ask") first") }
        let check = rest.filter { $0.risk == "review" && $0.blocked.isEmpty && !$0.partial }
        if !check.isEmpty { parts.append("\(check.count) to check first") }
        return parts.first! + (parts.count > 1 ? ". " + parts.dropFirst().map { $0.prefix(1).uppercased() + $0.dropFirst() }.joined(separator: ". ") : "") + "."
    }
}
