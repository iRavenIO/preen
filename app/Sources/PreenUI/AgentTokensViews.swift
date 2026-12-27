import AppKit
import SwiftUI
import PreenKit

// The page Tokens of a session. It draws what `AgentTokenReport` and `AgentContextChart` say. Every name an agent
// wrote is drawn verbatim.

struct AgentTokensPage: View {
    let model: AgentSessionModel
    let showHelper: (String) -> Void

    var body: some View {
        let report = model.tokenReport
        Group {
            if let report, !report.recorded {
                EmptyState(symbol: "number", title: AgentLogText.notRecorded, detail: AgentLogText.notRecordedMore, mark: "tokens-note")
            } else if let report, report.calls == 0, model.span != nil {
                AgentNote(AgentLogText.noTokensInSpan, symbol: AgentNoteSymbol.tokens, mark: "tokens-note")
            } else if let report {
                Scroller {
                    LazyVStack(alignment: .leading, spacing: Gap.sm) {
                        AgentTokenBarCard(report: report)
                        if !report.models.isEmpty { models(report) }
                        if !report.requests.isEmpty { requests(report) }
                        if !report.helpers.isEmpty { helpers(report) }
                        AgentContextCard(model: model.tokensPage)
                    }
                }
                .frame(minHeight: 90)
                .recordFrame("tokens-page")
            }
        }
        .task(id: report?.recorded) { if report?.recorded == true { model.tokensSeen() } }
        .onDisappear { model.tokensHidden() }
    }

    private func models(_ report: AgentTokenReport) -> some View {
        AgentTokenCard(title: AgentLogText.modelsTitle) {
            ForEach(report.models) { m in
                let words = [m.calls, AgentLogText.tokenCount(m.tokens), m.cost].joined(separator: " · ")
                HStack(spacing: Gap.s) {
                    AgentLogCardView.agentText(m.name.isEmpty ? "Unnamed model" : m.name).font(Typo.body)
                        .foregroundStyle(Palette.text).lineLimit(1).truncationMode(.middle)
                    Spacer(minLength: Gap.s)
                    Text(verbatim: words).font(Typo.caption.monospacedDigit()).foregroundStyle(Palette.secondary)
                        .lineLimit(1).fixedSize()
                }
                .accessibilityElement(children: .combine)
                .testMark("model:\(m.id)", words)
            }
            Text(verbatim: report.costLine).font(Typo.caption).foregroundStyle(Palette.text)
                .fixedSize(horizontal: false, vertical: true).testMark("tokens-cost", report.costLine)
            if !report.unpricedLine.isEmpty {
                Text(verbatim: report.unpricedLine).font(Typo.caption).foregroundStyle(Palette.secondary)
                    .fixedSize(horizontal: false, vertical: true).testMark("tokens-unpriced", report.unpricedLine)
            }
        }
    }

    private func requests(_ report: AgentTokenReport) -> some View {
        AgentTokenCard(title: AgentLogText.byRequest, aside: AgentLogText.costsAreAtAPIPrices) {
            LazyVStack(spacing: 0) {
                ForEach(report.requests) { line in
                    AgentRequestRow(line: line, largest: report.largestRequest) {
                        model.show(.timeline)
                        Task { await model.selectRequest(line.id) }
                    }
                }
            }
        }
    }

    private func helpers(_ report: AgentTokenReport) -> some View {
        AgentTokenCard(title: AgentLogText.helpersTitle) {
            LazyVStack(spacing: 0) {
                ForEach(report.helpers) { line in
                    AgentHelperRow(line: line, largest: report.largestHelper,
                                   go: model.markIndex(helper: line.id) == nil ? nil : { showHelper(line.id) })
                }
            }
            if !report.moreHelpers.isEmpty {
                Text(verbatim: report.moreHelpers).font(Typo.caption).foregroundStyle(Palette.secondary)
                    .testMark("tokens-more-helpers", report.moreHelpers)
            }
        }
    }
}

/// One card of the page with its heading.
struct AgentTokenCard<Content: View>: View {
    let title: String
    var aside = ""
    @ViewBuilder let content: Content

    var body: some View {
        VStack(alignment: .leading, spacing: Gap.s) {
            HStack(alignment: .firstTextBaseline) {
                Text(verbatim: title).font(Typo.rowTitle).foregroundStyle(Palette.text)
                    .accessibilityAddTraits(.isHeader)
                Spacer(minLength: Gap.s)
                Text(verbatim: aside).font(Typo.small).foregroundStyle(Palette.secondary)
            }
            content
        }
        .padding(.horizontal, Gap.m).padding(.vertical, Gap.sm)
        .frame(maxWidth: .infinity, alignment: .leading)
        .agentCard()
    }
}

private struct AgentTokenBarCard: View {
    let report: AgentTokenReport

    var body: some View {
        AgentTokenCard(title: AgentLogText.sessionTokens, aside: AgentLogText.tokenCount(AgentLogText.tokens(report.total))) {
            GeometryReader { g in
                let widths = AgentTokenPart.widths(report.parts.map(\.count), in: g.size.width)
                HStack(spacing: 0) {
                    ForEach(Array(report.parts.enumerated()), id: \.element.id) { i, part in
                        AgentColour.token(part.kind).color.frame(width: widths[i])
                    }
                }
                .frame(width: g.size.width, alignment: .leading)
            }
            .frame(height: 12)
            .background(Palette.chip)
            .clipShape(RoundedRectangle(cornerRadius: Radius.cell))
            .accessibilityHidden(true)
            .recordFrame("tokens-bar")
            LazyVGrid(columns: [GridItem(.adaptive(minimum: 250), alignment: .leading)], alignment: .leading,
                      spacing: Gap.xs) {
                ForEach(report.parts) { part in
                    let words = "\(AgentLogText.tokens(part.count)) · \(part.share)"
                    HStack(spacing: Gap.tight) {
                        RoundedRectangle(cornerRadius: Radius.cell).fill(AgentColour.token(part.kind).color)
                            .frame(width: 9, height: 9).accessibilityHidden(true)
                        Text(verbatim: part.kind.title).font(Typo.caption).foregroundStyle(Palette.text)
                        Text(verbatim: words).font(Typo.caption.monospacedDigit()).foregroundStyle(Palette.secondary)
                    }
                    .lineLimit(1)
                    .accessibilityElement(children: .combine)
                    .testMark("part:\(part.kind.rawValue)", words)
                }
            }
            if !report.cacheLine.isEmpty {
                Text(verbatim: report.cacheLine).font(Typo.caption).foregroundStyle(Palette.secondary)
                    .testMark("tokens-cache", report.cacheLine)
            }
        }
    }
}

/// A bar on the scale of the largest of its list.
private struct AgentShareBar: View {
    let value, largest: Int

    var body: some View {
        let width: CGFloat = 100
        let part = largest > 0 ? CGFloat(value) / CGFloat(largest) : 0
        ZStack(alignment: .leading) {
            Capsule().fill(Palette.chip)
            if value > 0 { Capsule().fill(Palette.data1).frame(width: max(2, width * part)) }
        }
        .frame(width: width, height: 6)
        .accessibilityHidden(true)
    }
}

/// One row of the two lists: a button when there is somewhere to go.
private struct AgentTokenRow<Content: View>: View {
    let name: String
    let spoken: String
    let go: (() -> Void)?
    @ViewBuilder let content: Content
    @State private var hover = false

    var body: some View {
        let row = HStack(spacing: Gap.s) { content }
            .font(Typo.caption.monospacedDigit()).foregroundStyle(Palette.secondary).lineLimit(1)
            .padding(.horizontal, Gap.xs)
            .frame(height: AgentStepRowView.height)
            .background(RoundedRectangle(cornerRadius: Radius.status).fill(hover && go != nil ? Palette.rowHover : .clear))
            .overlay(alignment: .top) { Palette.hairline.frame(height: 1) }
            .contentShape(Rectangle())
        Group {
            if let go {
                Button(action: go) { row }.buttonStyle(PressableStyle()).onHover { hover = $0 }
                    .accessibilityElement(children: .ignore)
                    .accessibilityAddTraits(.isButton)
                    .accessibilityAction { go() }
            } else {
                row.accessibilityElement(children: .ignore)
            }
        }
        .accessibilityLabel(Text(verbatim: spoken))
        .recordFrame(name)
        .testMark(name, spoken)
    }
}

private struct AgentRequestRow: View {
    let line: AgentRequestLine
    let largest: Int
    let go: () -> Void

    var body: some View {
        let text = line.number == 0 ? AgentLogText.beforeFirst : AgentLogText.line(line.text)
        let number = line.number == 0 ? "" : "\(line.number)"
        let tokens = line.tokens.recorded ? AgentLogText.tokens(line.total) : ""
        let cost = line.tokens.recorded ? AgentTokenReport.priced(line.tokens, short: true) : ""
        let actions = AgentLogText.actions(line.actions)
        let spoken = [number.isEmpty ? "" : AgentLogText.requestNumber(line.number), text,
                      tokens.isEmpty ? "" : AgentLogText.tokenCount(tokens), cost, actions]
            .filter { !$0.isEmpty }.joined(separator: ", ")
        AgentTokenRow(name: "request:\(line.id)", spoken: spoken, go: line.choosable ? go : nil) {
            Text(verbatim: number).frame(width: 34, alignment: .trailing)
            AgentLogCardView.agentText(text).font(Typo.body).foregroundStyle(Palette.text)
                .frame(maxWidth: .infinity, alignment: .leading).help(Text(verbatim: text))
            AgentShareBar(value: line.total, largest: largest)
            Text(verbatim: tokens).frame(width: 54, alignment: .trailing)
            Text(verbatim: cost).frame(width: 88, alignment: .trailing)
            Text(verbatim: actions).frame(width: 76, alignment: .trailing)
        }
    }
}

private struct AgentHelperRow: View {
    let line: AgentHelperLine
    let largest: Int
    let go: (() -> Void)?

    var body: some View {
        let tokens = line.tokens.recorded ? AgentLogText.tokens(line.tokens.total) : AgentLogText.notRecorded
        let cost = line.tokens.recorded ? AgentTokenReport.priced(line.tokens, short: true) : ""
        let spoken = [line.title, line.state, line.model,
                      line.tokens.recorded ? AgentLogText.tokenCount(tokens) : tokens, cost, line.duration]
            .filter { !$0.isEmpty }.joined(separator: ", ")
        AgentTokenRow(name: "helper:\(line.id)", spoken: spoken, go: go) {
            // The row's own room at the left is taken back, so that the text begins where the title of the card does.
            AgentLogCardView.agentText(line.title).font(Typo.body).foregroundStyle(Palette.text)
                .frame(maxWidth: .infinity, alignment: .leading).help(Text(verbatim: line.title))
                .padding(.leading, -Gap.xs)
            Text(verbatim: line.state).frame(width: 52, alignment: .leading)
            AgentLogCardView.agentText(line.model).truncationMode(.middle).frame(width: 104, alignment: .leading)
            AgentShareBar(value: line.tokens.total, largest: largest)
            Text(verbatim: line.tokens.recorded ? tokens : "").frame(width: 54, alignment: .trailing)
                .help(Text(verbatim: tokens))
            Text(verbatim: cost).frame(width: 64, alignment: .trailing)
            Text(verbatim: line.duration).frame(width: 52, alignment: .trailing)
        }
    }
}

// MARK: The context

private struct AgentContextCard: View {
    let model: AgentTokensModel

    var body: some View {
        AgentTokenCard(title: AgentLogText.contextTitle) {
            Text(verbatim: AgentLogText.contextExplained).font(Typo.caption).foregroundStyle(Palette.secondary)
                .fixedSize(horizontal: false, vertical: true)
            switch model.state {
            case .ready: AgentContextPlot(chart: model.chart)
            case .loading: note(AgentLogText.loading)
            case .empty: note(AgentLogText.noContext)
            case .failed(let message):
                note(message)
                Button(AgentLogText.tryAgain) { model.load.retry() }
                    .buttonStyle(PillButtonStyle(prominent: false)).recordFrame("context-retry")
                    .frame(maxWidth: .infinity)
            }
        }
    }

    private func note(_ text: String) -> some View {
        Text(verbatim: text).font(Typo.body).foregroundStyle(Palette.secondary).testMark("context-note", text)
            .frame(maxWidth: .infinity, minHeight: 60)
    }
}

/// All points are drawn in one Canvas, never a view per point.
struct AgentContextPlot: View {
    let chart: AgentContextChart
    @State private var hover: Int?
    @State private var compaction = -1

    static let height: CGFloat = 150
    private static let wordWidth: CGFloat = 66

    var body: some View {
        let voice = chart.compactions.indices.contains(compaction)
            ? "\(AgentLogText.compacted). " + chart.words(chart.compactions[compaction]) : chart.summary
        VStack(alignment: .leading, spacing: Gap.xxs) {
            HStack {
                Text(verbatim: AgentLogText.tokenCount(AgentLogText.tokens(chart.top)))
                Spacer()
                if chart.points.contains(where: { $0.window > 0 }) {
                    Text(verbatim: "Dashed line: what the model can hold")
                }
            }
            .font(Typo.small).foregroundStyle(Palette.secondary)
            GeometryReader { g in
                ZStack(alignment: .topLeading) {
                    canvas
                    AgentHoverCatcher { x in
                        hover = x.flatMap { chart.nearest(Double($0 / max(1, g.size.width))) }
                    }
                    if let hover, chart.points.indices.contains(hover) { bubble(hover, width: g.size.width) }
                }
            }
            .frame(height: Self.height)
            HStack {
                Text(verbatim: chart.points.first.map { "Call \($0.call)" } ?? "")
                Spacer()
                Text(verbatim: chart.points.count > 1 ? "Call \(chart.points[chart.points.count - 1].call)" : "")
            }
            .font(Typo.small).foregroundStyle(Palette.secondary)
        }
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(AgentLogText.contextTitle)
        .accessibilityValue(Text(verbatim: voice))
        .accessibilityAdjustableAction { direction in
            guard !chart.compactions.isEmpty else { return }
            let step = direction == .increment ? 1 : -1
            compaction = min(chart.compactions.count - 1, max(0, compaction + step))
        }
        .recordFrame("context-chart")
        .testMark("context-voice", voice)
    }

    private var canvas: some View {
        Canvas { context, size in
            let points = chart.points
            guard !points.isEmpty else { return }
            func x(_ i: Int) -> CGFloat { 2 + CGFloat(chart.x(i)) * (size.width - 4) }
            func y(_ value: Int) -> CGFloat { size.height - CGFloat(value) / CGFloat(chart.top) * (size.height - 2) }
            var line = Path()
            for i in points.indices {
                let p = CGPoint(x: x(i), y: y(points[i].used))
                if i == 0 { line.move(to: p) } else { line.addLine(to: p) }
            }
            if points.count == 1 {
                context.fill(Path(ellipseIn: CGRect(x: x(0) - 3, y: y(points[0].used) - 3, width: 6, height: 6)),
                             with: .color(Palette.data1))
            } else {
                var area = line
                area.addLine(to: CGPoint(x: x(points.count - 1), y: size.height))
                area.addLine(to: CGPoint(x: x(0), y: size.height))
                area.closeSubpath()
                context.fill(area, with: .color(Palette.data1.opacity(0.18)))
                context.stroke(line, with: .color(Palette.data1), lineWidth: 1.5)
            }
            // A step line, and a gap where the window is not known.
            var window = Path()
            var last = 0
            for i in points.indices {
                let w = points[i].window
                if w > 0 {
                    if last == 0 {
                        window.move(to: CGPoint(x: x(i), y: y(w)))
                    } else {
                        window.addLine(to: CGPoint(x: x(i), y: y(last)))
                        window.addLine(to: CGPoint(x: x(i), y: y(w)))
                    }
                    if i == points.count - 1 { window.addLine(to: CGPoint(x: size.width - 2, y: y(w))) }
                }
                last = w
            }
            context.stroke(window, with: .color(Palette.secondary), style: StrokeStyle(lineWidth: 1, dash: [4, 3]))
            let marks = chart.compactions
            for i in marks {
                var mark = Path()
                mark.move(to: CGPoint(x: x(i), y: 0))
                mark.addLine(to: CGPoint(x: x(i), y: size.height))
                context.stroke(mark, with: .color(Palette.secondary), lineWidth: 1)
            }
            // Below the line of the window, which can lie at the very top.
            let lefts = marks.map { Double(min(x($0) + 3, size.width - Self.wordWidth)) }
            for k in AgentContextChart.thinned(lefts, wordWidth: Double(Self.wordWidth)) {
                context.draw(Text(verbatim: AgentLogText.compacted).font(Typo.small).foregroundStyle(Palette.secondary),
                             at: CGPoint(x: lefts[k], y: 4), anchor: .topLeading)
            }
            var base = Path()
            base.move(to: CGPoint(x: 0, y: size.height - 0.5))
            base.addLine(to: CGPoint(x: size.width, y: size.height - 0.5))
            context.stroke(base, with: .color(Palette.hairline), lineWidth: 1)
        }
        .accessibilityHidden(true)
    }

    private func bubble(_ index: Int, width: CGFloat) -> some View {
        let words = chart.words(index)
        let room = min(300, width)
        let x = CGFloat(chart.x(index)) * width
        return Text(verbatim: words).font(Typo.caption).foregroundStyle(Palette.text).lineLimit(2)
            .padding(.horizontal, Gap.s).padding(.vertical, Gap.xs)
            .background(RoundedRectangle(cornerRadius: Radius.status).fill(Palette.surfaceDialog))
            .overlay(RoundedRectangle(cornerRadius: Radius.status).strokeBorder(Palette.hairline))
            .frame(width: room, alignment: x > width / 2 ? .trailing : .leading)
            .offset(x: x > width / 2 ? max(0, x - room - 8) : min(x + 8, width - room), y: Self.height / 3)
            .allowsHitTesting(false)
            .testMark("context-hover", words)
    }
}

/// Says where the pointer is over the chart, and takes no click.
struct AgentHoverCatcher: NSViewRepresentable {
    var onMove: @MainActor (CGFloat?) -> Void

    final class Catcher: NSView {
        var onMove: @MainActor (CGFloat?) -> Void = { _ in }

        override func hitTest(_ point: NSPoint) -> NSView? { nil }
        override func updateTrackingAreas() {
            super.updateTrackingAreas()
            for area in trackingAreas { removeTrackingArea(area) }
            addTrackingArea(NSTrackingArea(rect: .zero, options: [.mouseMoved, .mouseEnteredAndExited,
                                                                  .activeInKeyWindow, .inVisibleRect],
                                           owner: self))
        }
        override func mouseMoved(with event: NSEvent) { onMove(convert(event.locationInWindow, from: nil).x) }
        override func mouseExited(with event: NSEvent) { onMove(nil) }
    }

    func makeNSView(context: Context) -> Catcher { Catcher() }
    func updateNSView(_ view: Catcher, context: Context) { view.onMove = onMove }
}
