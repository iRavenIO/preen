import Foundation

/// The lanes of a session, in the order they are drawn. The raw values are the engine's names.
public enum LaneKind: String, CaseIterable, Sendable, Identifiable {
    case requests, model, commands, files, web, servers, helpers, look

    public var id: String { rawValue }
    var position: Int {
        switch self {
        case .requests: 0
        case .model: 1
        case .commands: 2
        case .files: 3
        case .web: 4
        case .servers: 5
        case .helpers: 6
        case .look: 7
        }
    }

    /// The first four are drawn also without marks, the others only with some.
    public var alwaysShown: Bool {
        switch self {
        case .requests, .model, .commands, .files: true
        case .web, .servers, .helpers, .look: false
        }
    }
}

/// How the axis of the lanes is laid out.
public enum LaneAxis: String, CaseIterable, Sendable, Identifiable {
    /// x is time.
    case time
    /// Each request is equally wide, and long idle time between two is cut out.
    case requests
    /// Each call of the model is equally wide.
    case calls

    public var id: String { rawValue }
}

/// One mark as the engine gave it.
public struct LaneMark: Equatable, Sendable {
    public var lane: LaneKind
    /// A request, a call of a model or a step; in `helpers` the helper's session.
    public var id: String
    /// "request", "model", "helper" or a kind of step.
    public var kind: String
    /// "done", "failed", "open" or empty.
    public var result: String
    public var start, end: Date?
    public var high: Bool
    /// How many marks this one stands for.
    public var count: Int

    public init(lane: LaneKind, id: String, kind: String, result: String = "", start: Date? = nil, end: Date? = nil,
                high: Bool = false, count: Int = 1) {
        self.lane = lane; self.id = id; self.kind = kind; self.result = result; self.start = start; self.end = end
        self.high = high; self.count = max(1, count)
    }

    public var failed: Bool { result == "failed" }
    /// Grows to now. A request and a helper have no result, so for them a missing end says it.
    public var open: Bool {
        end == nil && start != nil && (result == "open" || (result.isEmpty && (lane == .requests || lane == .helpers)))
    }

    /// The marks of an `agentlog_lanes` answer. A lane this app does not know is left out.
    public static func all(_ lanes: [AgentLogLane]) -> [LaneMark] {
        lanes.flatMap { l -> [LaneMark] in
            guard let kind = LaneKind(rawValue: l.lane) else { return [] }
            return l.marks.map {
                LaneMark(lane: kind, id: $0.id, kind: $0.kind, result: $0.result, start: $0.start, end: $0.end,
                         high: $0.high, count: $0.n)
            }
        }
    }
}

/// Where one mark stands: `x` and `width` as parts of the axis (0 to 1).
public struct PlacedMark: Equatable, Sendable {
    /// The index in `LaneLayout.marks`.
    public var index: Int
    public var x, width: Double
    /// 0, 1 or 2: marks that overlap stand under each other.
    public var row: Int
    /// No start or no length: drawn as a point.
    public var isPoint: Bool
}

public struct LaneLine: Equatable, Sendable {
    public var kind: LaneKind
    /// By `x`.
    public var marks: [PlacedMark]
    public var rows: Int
}

/// Idle time the Requests view leaves out.
public struct LaneBreak: Equatable, Sendable {
    public var x: Double
    public var from, to: Date
    /// "idle 2h 14m".
    public var label: String { AgentLogText.idle(to.timeIntervalSince(from)) }
}

/// A clock label under the lanes. `left` and `width` are points of the width given.
public struct LaneTick: Equatable, Sendable {
    public var fraction, left, width: Double
    public var label: String
}

/// The part of the axis that is shown.
public struct LaneWindow: Equatable, Sendable {
    public var from, to: Double

    public static let full = LaneWindow(from: 0, to: 1)
    /// The narrowest window: more zoom shows nothing new.
    static let narrowest = 1e-6

    public init(from: Double, to: Double) {
        let width = min(1, max(Self.narrowest, to - from))
        self.from = min(1 - width, max(0, from.isFinite ? from : 0))
        self.to = self.from + width
    }

    public var width: Double { to - from }
    /// A part of the axis as a part of what is shown.
    public func position(of x: Double) -> Double { (x - from) / width }
    /// A part of what is shown as a part of the axis.
    public func part(at u: Double) -> Double { from + u * width }
}

/// The geometry of the lanes. A pure function of the marks, the view and now.
public struct LaneLayout: Equatable, Sendable {
    /// Idle time longer than this many seconds is cut out of the Requests view.
    public static let idleSeconds = 300.0
    public static let maxRows = 3
    /// How far from a mark a click still takes it, in points.
    public static let reach = 6.0

    /// One stretch of the axis where time runs evenly. Times are seconds since the reference date.
    private struct Piece: Equatable, Sendable {
        var t0, t1, x0, x1: Double
    }

    /// What the layout needs of a mark that has a time. Reading a whole mark again for each step is slow.
    private struct Item {
        var index, lane: Int
        var start, end: Double
        var point: Bool
    }

    public let axis: LaneAxis
    public let marks: [LaneMark]
    /// The lanes to draw, in their order.
    public let lines: [LaneLine]
    public let breaks: [LaneBreak]
    /// Where a request starts.
    public let requestLines: [Double]
    /// Marks without any time: not placed.
    public let unplaced: Int
    private let pieces: [Piece]

    public var hasOpen: Bool { marks.contains { $0.open } }
    public var isEmpty: Bool { pieces.isEmpty }

    public static let empty = LaneLayout(marks: [], axis: .time, now: Date(timeIntervalSinceReferenceDate: 0))

    public init(marks: [LaneMark], axis: LaneAxis, now: Date) {
        self.marks = marks
        self.axis = axis
        let nowT = now.timeIntervalSinceReferenceDate
        var items: [Item] = []
        items.reserveCapacity(marks.count)
        var origin = Double.infinity, latest = -Double.infinity
        for i in marks.indices {
            let a = marks[i].start?.timeIntervalSinceReferenceDate, b = marks[i].end?.timeIntervalSinceReferenceDate
            guard let s = a ?? b else { continue }
            let open = b == nil && marks[i].open
            // An end before the start is the start.
            let e = max(s, b ?? (open ? nowT : s))
            items.append(Item(index: i, lane: marks[i].lane.position, start: s, end: e,
                              point: a == nil || (e == s && !open)))
            origin = min(origin, s); latest = max(latest, e)
        }
        unplaced = marks.count - items.count
        // Numbers, not the cases: comparing two cases of a text enum compares their texts, for every mark.
        let requests = LaneKind.requests.position, model = LaneKind.model.position
        let byCalls = axis == .calls

        var pieces: [Piece] = []
        var breaks: [LaneBreak] = []
        var bounds: [Double] = []
        if !items.isEmpty {
            switch axis {
            case .time:
                pieces = [Piece(t0: origin, t1: latest, x0: 0, x1: 1)]
            case .requests:
                var b = [origin]
                for item in items where item.lane == requests { b.append(item.start) }
                b.sort()
                var last = -Double.infinity
                b = b.filter { t in defer { last = t }; return t != last }
                // What happens in each slot: the latest end of anything that started before the next request.
                var worked = [Double](repeating: -.infinity, count: b.count)
                var slot = 0
                for item in items where item.lane != requests {
                    if !((slot + 1 == b.count || b[slot + 1] > item.start) && b[slot] <= item.start) {
                        slot = Self.first(b.count, from: slot) { $0 + 1 == b.count || b[$0 + 1] > item.start }
                    }
                    if item.end > worked[slot] { worked[slot] = item.end }
                }
                var busy = -Double.infinity
                let n = Double(b.count)
                for i in b.indices {
                    let lo = b[i]
                    var hi = i + 1 < b.count ? b[i + 1] : latest
                    if i + 1 < b.count {
                        busy = max(busy, worked[i])
                        let quiet = max(lo, busy)
                        if hi - quiet > Self.idleSeconds {
                            breaks.append(LaneBreak(x: Double(i + 1) / n, from: Date(timeIntervalSinceReferenceDate: quiet),
                                                    to: Date(timeIntervalSinceReferenceDate: hi)))
                            hi = quiet
                        }
                    }
                    pieces.append(Piece(t0: lo, t1: hi, x0: Double(i) / n, x1: Double(i + 1) / n))
                }
            case .calls:
                var b = [origin, latest]
                for item in items where item.lane == model { b.append(item.end) }
                b.sort()
                var last = -Double.infinity
                b = b.filter { t in defer { last = t }; return t != last }
                if b.count == 1 { b.append(b[0]) }
                bounds = b
                let n = Double(b.count - 1)
                for i in 0..<(b.count - 1) {
                    pieces.append(Piece(t0: b[i], t1: b[i + 1], x0: Double(i) / n, x1: Double(i + 1) / n))
                }
            }
        }
        self.pieces = pieces
        self.breaks = breaks

        var byLane = [[PlacedMark]](repeating: [], count: LaneKind.allCases.count)
        // Marks come by time, so the piece of the one before is nearly always the right one.
        var fromStart = 0, fromEnd = 0, fromCall = 0
        for item in items {
            let call = byCalls && item.lane == model
            var x = Self.x(pieces, item.start, isStart: true, hint: &fromStart)
            var width = Self.x(pieces, item.end, isStart: false, hint: &fromEnd) - x
            if width < 0 { width = 0 }
            if call {
                // A call fills its own slot, the one that ends where it ends.
                fromCall = Self.first(bounds.count, from: fromCall) { bounds[$0] >= item.end }
                let piece = pieces[max(0, fromCall - 1)]
                x = piece.x0; width = piece.x1 - piece.x0
            }
            let isPoint = item.point && !call
            byLane[item.lane].append(
                PlacedMark(index: item.index, x: x, width: isPoint ? 0 : width, row: 0, isPoint: isPoint))
        }
        var lines: [LaneLine] = []
        var requestLines: [Double] = []
        for (p, kind) in LaneKind.allCases.enumerated() {
            var list = byLane[p]
            if list.isEmpty && !kind.alwaysShown { continue }
            // The engine gives each lane by time, so most need no sorting.
            var sorted = true
            for j in list.indices.dropFirst() where list[j].x < list[j - 1].x { sorted = false; break }
            if !sorted { list.sort { $0.x != $1.x ? $0.x < $1.x : $0.index < $1.index } }
            var rowEnds: [Double] = []
            for j in list.indices {
                let x = list[j].x
                var row = 0
                while row < rowEnds.count, rowEnds[row] > x + 1e-12 { row += 1 }
                if row == Self.maxRows { row -= 1 }
                // A point takes a little room, so two at one place do not lie on each other.
                let end = x + max(list[j].width, 1e-9)
                if row == rowEnds.count { rowEnds.append(end) } else { rowEnds[row] = max(rowEnds[row], end) }
                list[j].row = row
            }
            if kind == .requests { requestLines = list.map(\.x) }
            lines.append(LaneLine(kind: kind, marks: list, rows: max(1, rowEnds.count)))
        }
        self.lines = lines
        self.requestLines = requestLines
    }

    public func line(_ kind: LaneKind) -> LaneLine? { lines.first { $0.kind == kind } }

    /// The marks of a lane inside a window, as parts of the window, cut at its edges.
    public func visible(_ kind: LaneKind, in window: LaneWindow) -> [PlacedMark] {
        (line(kind)?.marks ?? []).compactMap { m in
            guard m.x + m.width >= window.from, m.x <= window.to else { return nil }
            var out = m
            let a = max(m.x, window.from), b = min(m.x + m.width, window.to)
            out.x = window.position(of: a); out.width = max(0, b - a) / window.width
            return out
        }
    }

    // MARK: Times and places

    public var first: Date? { pieces.first.map { Date(timeIntervalSinceReferenceDate: $0.t0) } }
    public var last: Date? { pieces.last.map { Date(timeIntervalSinceReferenceDate: $0.t1) } }

    /// The place of a time. One inside cut time goes to the next piece for a start, to the one before for an end.
    public func x(at time: Date, isStart: Bool = true) -> Double {
        var hint = 0
        return Self.x(pieces, time.timeIntervalSinceReferenceDate, isStart: isStart, hint: &hint)
    }

    /// The first of `count` places for which `reached` holds, the last when none does. `hint` is tried first.
    private static func first(_ count: Int, from hint: Int, _ reached: (Int) -> Bool) -> Int {
        if reached(hint), hint == 0 || !reached(hint - 1) { return hint }
        var low = 0, high = count - 1
        while low < high {
            let mid = (low + high) / 2
            if reached(mid) { high = mid } else { low = mid + 1 }
        }
        return low
    }

    private static func x(_ pieces: [Piece], _ t: Double, isStart: Bool, hint: inout Int) -> Double {
        let count = pieces.count
        if count == 0 { return 0 }
        if t <= pieces[0].t0 { return pieces[0].x0 }
        if t >= pieces[count - 1].t1 { return pieces[count - 1].x1 }
        if pieces[hint].t1 < t || (hint > 0 && pieces[hint - 1].t1 >= t) {
            hint = Self.first(pieces.count, from: hint) { pieces[$0].t1 >= t }
        }
        let p = pieces[hint]
        if t < p.t0 { return isStart ? p.x0 : pieces[hint - 1].x1 }
        guard p.t1 > p.t0 else { return isStart ? p.x0 : p.x1 }
        return p.x0 + (p.x1 - p.x0) * (t - p.t0) / (p.t1 - p.t0)
    }

    /// The time at a place. Where two pieces meet, a start takes the later one and an end the earlier, so a drag
    /// across whole requests keeps them whole.
    public func time(at x: Double, isStart: Bool) -> Date? {
        guard !pieces.isEmpty else { return nil }
        let n = pieces.count
        let u = min(1, max(0, x.isFinite ? x : 0)) * Double(n)
        var i = Int(u)
        if abs(u - u.rounded()) < 1e-9 { i = Int(u.rounded()) - (isStart ? 0 : 1) }
        let p = pieces[min(n - 1, max(0, i))]
        let part = min(1, max(0, (x - p.x0) / (p.x1 - p.x0)))
        return Date(timeIntervalSinceReferenceDate: p.t0 + (p.t1 - p.t0) * part)
    }

    /// The span a drag chooses, from and to places of the axis in either direction. Nil for no span at all.
    public func span(from a: Double, to b: Double) -> AgentLogSpan? {
        guard a != b, let start = time(at: min(a, b), isStart: true), let end = time(at: max(a, b), isStart: false),
              end > start else { return nil }
        return AgentLogSpan(start, end)
    }

    /// Where a span is drawn.
    public func places(of span: AgentLogSpan) -> ClosedRange<Double>? {
        guard !pieces.isEmpty else { return nil }
        let a = x(at: span.from, isStart: true), b = x(at: span.to, isStart: false)
        return min(a, b)...max(a, b)
    }

    // MARK: Ticks

    /// Clock labels for a width in points, never two that overlap.
    public func ticks(width: Double, window: LaneWindow = .full, timeZone: TimeZone = .current) -> [LaneTick] {
        guard let first, let last, width.isFinite, width > 0 else { return [] }
        let long = last.timeIntervalSince(first) > 86_400
        let label = long ? 92.0 : 56.0
        guard width >= label else { return [] }
        let gap = 12.0
        let count = max(1, min(8, Int(width / (label + gap))))
        var out: [LaneTick] = []
        for i in 0..<count {
            let f = count == 1 ? 0 : Double(i) / Double(count - 1)
            guard let t = time(at: window.part(at: f), isStart: i < count - 1 || count == 1) else { continue }
            let left = min(width - label, max(0, f * width - label / 2))
            if let before = out.last, left < before.left + before.width + 2 { continue }
            out.append(LaneTick(fraction: f, left: left, width: label,
                                label: AgentLogText.clock(t, date: long, timeZone: timeZone)))
        }
        return out
    }

    // MARK: Hit testing and keyboard

    /// The mark of a lane nearest to a point, within `reach`. `x` and `width` are points; a mark of the sub-row
    /// under the pointer wins over one at the same distance, then the narrower one.
    public func hit(_ kind: LaneKind, x: Double, width: Double, row: Int? = nil, window: LaneWindow = .full) -> Int? {
        guard width > 0 else { return nil }
        var best: (distance: Double, otherRow: Int, size: Double, index: Int)?
        for m in visible(kind, in: window) {
            let left = m.x * width, right = (m.x + m.width) * width
            let d = max(0, left - x, x - right)
            guard d <= Self.reach else { continue }
            let c = (d, row == nil || row == m.row ? 0 : 1, right - left, m.index)
            if best == nil || (c.0, c.1, c.2) < (best!.distance, best!.otherRow, best!.size) { best = c }
        }
        return best?.index
    }

    /// The mark after or before one in its lane; with none chosen the first or the last. It stops at the ends.
    public func neighbor(of index: Int?, in kind: LaneKind, forward: Bool) -> Int? {
        guard let list = line(kind)?.marks, !list.isEmpty else { return nil }
        guard let index, let at = list.firstIndex(where: { $0.index == index }) else {
            return forward ? list.first?.index : list.last?.index
        }
        return list[min(list.count - 1, max(0, at + (forward ? 1 : -1)))].index
    }

    public func placed(_ index: Int) -> PlacedMark? {
        guard marks.indices.contains(index) else { return nil }
        return line(marks[index].lane)?.marks.first { $0.index == index }
    }

    /// How long a mark took; nil for a point.
    public func seconds(_ index: Int, now: Date) -> TimeInterval? {
        guard marks.indices.contains(index) else { return nil }
        let m = marks[index]
        guard let s = m.start, let e = m.end ?? (m.open ? now : nil), e > s else { return nil }
        return e.timeIntervalSince(s)
    }
}

/// Zoom and pan. It follows the present until the person moves away from the end.
public struct LaneViewport: Equatable, Sendable {
    public private(set) var window = LaneWindow.full
    public private(set) var following = true

    public init() {}

    public mutating func fit() { window = .full; following = true }

    /// A factor over 1 zooms in. `u` is the place under the pointer, a part of the window: it stays where it is.
    public mutating func zoom(by factor: Double, at u: Double = 0.5) {
        guard factor.isFinite, factor > 0 else { return }
        let fixed = window.part(at: u)
        let width = min(1, max(LaneWindow.narrowest, window.width / factor))
        set(fixed - u * width, width)
    }

    /// Moves by a part of the window; positive is later.
    public mutating func pan(by u: Double) {
        guard u.isFinite else { return }
        set(window.from + u * window.width, window.width)
    }

    /// Brings a place of the axis into the window, for the keyboard.
    public mutating func show(_ x: Double) {
        guard x < window.from || x > window.to else { return }
        set(x - window.width / 2, window.width)
    }

    private mutating func set(_ from: Double, _ width: Double) {
        window = LaneWindow(from: from, to: from + width)
        following = window.to >= 1 - 1e-9
    }

    /// The same times after the axis grew or changed. A window that follows keeps its length at the end.
    public mutating func carry(from old: LaneLayout, to new: LaneLayout) {
        guard window != .full, let oldLast = old.last, let newLast = new.last,
              let a = old.time(at: window.from, isStart: true), let b = old.time(at: window.to, isStart: false) else { return }
        let x0: Double, x1: Double
        if following {
            x0 = new.x(at: newLast.addingTimeInterval(-oldLast.timeIntervalSince(a))); x1 = 1
        } else {
            x0 = new.x(at: a); x1 = new.x(at: b, isStart: false)
        }
        window = LaneWindow(from: x0, to: x1)
    }
}
