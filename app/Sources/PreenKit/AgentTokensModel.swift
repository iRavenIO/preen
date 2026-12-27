import Foundation
import Observation

/// One of the four parts of the tokens of a session.
public struct AgentTokenPart: Equatable, Sendable, Identifiable {
    public enum Kind: String, CaseIterable, Sendable {
        case input, cacheRead, cacheWrite, output

        public var title: String {
            switch self {
            case .input: "New input"
            case .cacheRead: "Read from the cache"
            case .cacheWrite: "Written to the cache"
            case .output: "Output"
            }
        }
    }

    public var id: Kind { kind }
    public var kind: Kind
    public var count: Int
    public var share: String

    public static func all(_ t: AgentLogTokens) -> [AgentTokenPart] {
        let counts = [t.input, t.cacheRead, t.cacheWrite, t.output]
        return zip(Kind.allCases, counts).map {
            AgentTokenPart(kind: $0, count: $1, share: AgentLogText.percent($1, of: t.total) ?? "0%")
        }
    }

    /// The widths of the parts of a bar. A part above zero is never thinner than `least`; the others give up
    /// what it takes.
    public static func widths(_ counts: [Int], in width: Double, least: Double = 2) -> [Double] {
        let sum = Double(counts.reduce(0) { $0 + max(0, $1) })
        guard sum > 0, width > 0 else { return counts.map { _ in 0 } }
        var out = counts.map { Double(max(0, $0)) / sum * width }
        var small: Set<Int> = []
        while true {
            let new = out.indices.filter { counts[$0] > 0 && !small.contains($0) && out[$0] < least }
            if new.isEmpty { return out }
            small.formUnion(new)
            let rest = max(0, width - least * Double(small.count))
            let big = out.indices.filter { !small.contains($0) }.reduce(0.0) { $0 + Double(max(0, counts[$1])) }
            for i in out.indices {
                out[i] = small.contains(i) ? least : big > 0 ? Double(max(0, counts[i])) / big * rest : 0
            }
        }
    }
}

public struct AgentModelLine: Equatable, Sendable, Identifiable {
    public var id: String
    public var name, calls, tokens, cost: String
}

/// One request in the list by request. The text is raw: the row cleans it when it is drawn.
public struct AgentRequestLine: Equatable, Sendable, Identifiable {
    public var id: String
    /// 0 for what came before the first request.
    public var number: Int
    public var text: String
    public var total, actions: Int
    public var tokens: AgentLogTokens
    /// Only a request with a time can be chosen.
    public var choosable: Bool
}

public struct AgentHelperLine: Equatable, Sendable, Identifiable {
    public var id: String
    public var title, state, model: String
    public var tokens: AgentLogTokens
    public var duration: String
}

/// What the page Tokens takes from the figures of the session.
public struct AgentTokenReport: Equatable, Sendable {
    public var recorded = false
    public var total = 0
    /// Of the calls of the session, with the helpers; 0 in a span without one.
    public var calls = 0
    public var parts: [AgentTokenPart] = []
    public var cacheLine = "", costLine = "", unpricedLine = ""
    public var models: [AgentModelLine] = []
    /// Newest first.
    public var requests: [AgentRequestLine] = []
    public var helpers: [AgentHelperLine] = []
    /// "3 more helpers", empty when all are listed.
    public var moreHelpers = ""
    public var largestRequest = 0, largestHelper = 0

    /// `sessionRecorded` says that the whole session has tokens: the engine also says "not recorded" for a span
    /// without a call, and that must not read as an agent that writes none.
    public static func make(_ info: AgentLogSessionInfo, span: AgentLogSpan?, now: Date,
                            sessionRecorded: Bool = false) -> AgentTokenReport {
        var out = AgentTokenReport()
        let t = info.figures.tokens
        out.recorded = t.recorded || (span != nil && sessionRecorded)
        guard t.recorded else { return out }
        out.total = t.total
        out.calls = t.calls
        out.parts = AgentTokenPart.all(t)
        out.cacheLine = AgentLogText.cacheShare(t)
        out.costLine = AgentLogText.costLine(t, pricesRead: info.pricesReadOn)
        out.unpricedLine = t.unpriced > 0 && t.calls > t.unpriced ? AgentLogText.unpricedCalls : ""
        out.models = info.figures.models.map { m in
            AgentModelLine(id: m.model, name: AgentLogText.line(m.model), calls: AgentLogText.callCount(m.tokens.calls),
                           tokens: AgentLogText.tokens(m.tokens.total), cost: priced(m.tokens, short: false))
        }
        var number = 0
        var requests: [AgentRequestLine] = []
        for q in info.requests {
            if !q.id.isEmpty { number += 1 }
            if let span {
                guard let a = q.start, a < span.to, a >= span.from || (q.end ?? .distantFuture) > span.from else {
                    continue
                }
            }
            requests.append(AgentRequestLine(id: q.id, number: q.id.isEmpty ? 0 : number, text: q.text,
                                             total: q.tokens.total, actions: q.actions, tokens: q.tokens,
                                             choosable: !q.id.isEmpty && q.start != nil))
        }
        out.requests = requests.reversed()
        out.helpers = info.helperList.map { h in
            let title = AgentLogText.line(h.title)
            let end = h.end ?? (h.state == "working" ? now : nil)
            var duration = ""
            if let a = h.start, let b = end, b >= a { duration = AgentLogText.duration(b.timeIntervalSince(a)) }
            return AgentHelperLine(id: h.session, title: title.isEmpty ? AgentLogText.helperTitle : title,
                                   state: AgentLogText.state(working: h.state == "working"),
                                   model: AgentLogText.line(h.model), tokens: h.tokens, duration: duration)
        }
        // Only when the list was cut: with a span it can be short for another reason.
        if info.helperList.count >= 200, info.figures.helpers > info.helperList.count {
            out.moreHelpers = AgentLogText.moreHelpers(info.figures.helpers - info.helperList.count)
        }
        out.largestRequest = out.requests.map(\.total).max() ?? 0
        out.largestHelper = out.helpers.map(\.tokens.total).max() ?? 0
        return out
    }

    /// "$4.37 at API prices" for a model, "$4.37" in a row.
    public static func priced(_ t: AgentLogTokens, short: Bool) -> String {
        guard t.calls > t.unpriced else { return AgentLogText.noPrice }
        let long = AgentLogText.cost(t.cost)
        return short ? long.replacingOccurrences(of: " at API prices", with: "") : long
    }
}

/// The calls of the model as the chart draws them.
public struct AgentContextChart: Equatable, Sendable {
    public struct Point: Equatable, Sendable {
        public var call, used, window: Int
        public var model: String
        public var time: Date?
        public var compacted: Bool
    }

    public var points: [Point] = []
    /// Before thinning.
    public var calls = 0
    /// The engine gives no number with a point, so with thinned points the number is near only.
    public var thinned = false
    public var highest = 0, top = 1
    /// Indices into `points`.
    public var compactions: [Int] = []

    public init() {}

    public init(_ context: AgentLogContext) {
        calls = context.calls
        let n = context.points.count
        thinned = calls > n
        var window = 0, model = ""
        points = context.points.enumerated().map { i, p in
            if p.window > 0 { window = p.window }
            if !p.model.isEmpty { model = p.model }
            let call = !thinned || n < 2 ? i + 1 : 1 + Int((Double(i) * Double(calls - 1) / Double(n - 1)).rounded())
            return Point(call: call, used: max(0, p.used), window: window, model: model, time: p.time,
                         compacted: p.compacted)
        }
        highest = points.map(\.used).max() ?? 0
        top = max(1, highest, points.map(\.window).max() ?? 0)
        compactions = points.indices.filter { points[$0].compacted }
    }

    /// Where a point stands, as a part of the width.
    public func x(_ index: Int) -> Double {
        points.count < 2 ? 0.5 : Double(points[index].call - 1) / Double(max(1, points[points.count - 1].call - 1))
    }

    /// The point nearest to a part of the width.
    public func nearest(_ part: Double) -> Int? {
        guard !points.isEmpty else { return nil }
        var low = 0, high = points.count - 1
        while low < high {
            let mid = (low + high) / 2
            if x(mid) < part { low = mid + 1 } else { high = mid }
        }
        return low > 0 && part - x(low - 1) < x(low) - part ? low - 1 : low
    }

    public func words(_ index: Int, timeZone: TimeZone = .current) -> String {
        guard points.indices.contains(index) else { return "" }
        let p = points[index]
        return AgentLogText.contextCall(p.call, about: thinned, time: p.time, used: p.used, window: p.window,
                                        model: p.model, timeZone: timeZone)
    }

    public var summary: String {
        AgentLogText.contextSummary(calls: calls, highest: highest, now: points.last?.used ?? 0,
                                    compactions: compactions.count)
    }

    /// Which of the words stand: from the left, each only when it does not overlap the one before. `lefts` are
    /// where the words would begin.
    public static func thinned(_ lefts: [Double], wordWidth: Double) -> [Int] {
        var out: [Int] = [], end = -Double.infinity
        for (i, left) in lefts.enumerated() where left >= end {
            out.append(i)
            end = left + wordWidth
        }
        return out
    }
}

/// The page Tokens: the context is read from the engine, the rest comes from the figures of the session.
@MainActor @Observable
public final class AgentTokensModel {
    public let load: AgentPageLoader<AgentLogContext>
    public private(set) var chart = AgentContextChart()

    init(client: any EngineService, now: @escaping @Sendable () -> Date, sleep: @escaping AgentLogSleep) {
        load = AgentPageLoader(client: client, now: now, sleep: sleep) { client, ref, span in
            try await client.agentlogContext(agent: ref.agent, session: ref.session, span: span)
        }
        load.changed = { [weak self] in
            guard let self else { return }
            chart = load.value.map(AgentContextChart.init) ?? AgentContextChart()
        }
    }

    func reset() { load.reset() }

    /// The state of the chart.
    public var state: AgentPageState {
        if let value = load.value { return value.points.isEmpty ? .empty : .ready }
        if let failure = load.failure { return .failed(failure) }
        return .loading
    }
}
