import Foundation

/// The one figure the menu bar item can show beside Preen's drawing.
public enum MenuBarFigure: String, CaseIterable, Sendable {
    case none, memory, disk, network

    /// The one key under which the choice is kept.
    public static let key = "menuBarFigure"

    /// A missing or unknown stored value reads as none.
    public init(stored: String?) {
        self = stored.flatMap(MenuBarFigure.init(rawValue:)) ?? .none
    }
}

extension MenuBarText {
    /// The text beside the drawing, or nil when nothing is chosen or there is no reading yet.
    public static func figure(_ kind: MenuBarFigure, memoryUsedFraction: Double?, diskFree: Int64?,
                              downloadBps: Double? = nil) -> String? {
        switch kind {
        case .none:
            return nil
        case .memory:
            guard let f = memoryUsedFraction, f.isFinite else { return nil }
            return "\(Int((min(1, max(0, f)) * 100).rounded()))%"
        case .disk:
            guard let bytes = diskFree else { return nil }
            // The app's size text, rounded to a whole number: "38 GB".
            let text = SizeText.format(max(0, bytes))
            let parts = text.split(separator: " ", maxSplits: 1).map(String.init)
            guard parts.count == 2, let value = Double(parts[0]), parts[1] != "bytes", parts[1] != "byte" else { return text }
            return "\(Int(value.rounded())) \(parts[1])"
        case .network:
            guard let v = downloadBps, v.isFinite else { return nil }
            return "\(downArrow) \(rate(v))"
        }
    }

    /// The arrow before the download rate beside the item.
    public static let downArrow = "\u{2193}"

    /// The accessibility label of the item in the menu bar: the figure, then the alerts. A stopped helper
    /// says only that, with no figure and no alert count.
    public static func itemLabel(alerts: Int, figure: MenuBarFigure = .none, figureText: String? = nil,
                                 stopped: Bool = false) -> String {
        if stopped { return "Preen, stopped" }
        var label = "Preen"
        if let text = figureText {
            switch figure {
            case .none: break
            case .memory: label += ", memory used \(text)"
            case .disk: label += ", \(text) free"
            case .network:
                let rate = text.hasPrefix(downArrow) ? String(text.dropFirst(downArrow.count)).trimmingCharacters(in: .whitespaces) : text
                label += ", download \(rate)"
            }
        }
        switch alerts {
        case ..<1: break
        case 1: label += ", 1 alert"
        default: label += ", \(alerts) alerts"
        }
        return label
    }
}
