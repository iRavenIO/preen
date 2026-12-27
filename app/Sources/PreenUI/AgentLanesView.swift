import AppKit
import SwiftUI
import PreenKit

// The lanes of a session. All marks are drawn in one Canvas, never a view per mark: a session can hold thousands.
// A plain AppKit view over it reads the mouse, the wheel, the pinch and the keys.

/// The action a screen reader is offered on the one lane that holds the chosen mark.
private struct OpensDetails: ViewModifier {
    let action: (() -> Void)?

    func body(content: Content) -> some View {
        if let action { content.accessibilityAction { action() } } else { content }
    }
}

private struct AgentTickKey: EnvironmentKey { static let defaultValue = Duration.seconds(1) }

extension EnvironmentValues {
    /// How often open marks grow. Only tests make it shorter.
    var agentTick: Duration {
        get { self[AgentTickKey.self] }
        set { self[AgentTickKey.self] = newValue }
    }
}

/// The mark chosen with a click or the keys. `index` is where it was in the marks; the id says which it is.
struct ChosenMark: Equatable {
    var lane: LaneKind
    var id: String
    var index: Int
}

/// Where things stand in the drawing, shared by the drawing and the pointer.
struct LaneGeometry {
    static let laneHeight: CGFloat = 20
    /// In a low window the lanes leave the room to the steps.
    static let lowLane: CGFloat = 14
    static let axisHeight: CGFloat = 18
    static let breakHeight: CGFloat = 14
    static let inset: CGFloat = 5

    var width: CGFloat
    var lanes: Int
    var hasBreaks: Bool
    var lane: CGFloat = Self.laneHeight

    var top: CGFloat { hasBreaks ? Self.breakHeight : 0 }
    var plot: CGFloat { max(1, width - 2 * Self.inset) }
    var bottom: CGFloat { top + CGFloat(lanes) * lane }
    var height: CGFloat { bottom + Self.axisHeight }
    func x(_ part: Double) -> CGFloat { Self.inset + CGFloat(part) * plot }
    /// A place of the pointer as a part of what is shown.
    func part(_ x: CGFloat) -> Double { Double(min(1, max(0, (x - Self.inset) / plot))) }
    func laneIndex(_ y: CGFloat) -> Int? {
        let k = Int(floor((y - top) / lane))
        return (0..<lanes).contains(k) ? k : nil
    }

    /// The top and height of one sub-row of a lane.
    func band(lane k: Int, row: Int, rows: Int) -> (y: CGFloat, height: CGFloat) {
        let edge: CGFloat = lane < Self.laneHeight ? 2 : 3
        let room = lane - 2 * edge
        let h = room / CGFloat(rows)
        return (top + CGFloat(k) * lane + edge + CGFloat(row) * h, max(3, h - (rows > 1 ? 1 : 0)))
    }

    /// The frame of a placed mark; nil when it is outside what is shown. A request is a small mark where it
    /// starts: the lines across the lanes show what it covers.
    func frame(_ m: PlacedMark, window: LaneWindow, lane: Int, kind: LaneKind, rows: Int) -> CGRect? {
        if kind == .requests {
            let a = window.position(of: m.x)
            guard a >= 0, a <= 1 else { return nil }
            let row = band(lane: lane, row: 0, rows: 1)
            return CGRect(x: x(a) - (a > 0 ? 4 : 0), y: row.y, width: 8, height: row.height)
        }
        let a = window.position(of: m.x), b = window.position(of: m.x + m.width)
        guard b >= 0, a <= 1 else { return nil }
        let row = band(lane: lane, row: m.row, rows: rows)
        if m.isPoint {
            let d = min(6, row.height)
            return CGRect(x: x(a) - d / 2, y: row.y + (row.height - d) / 2, width: d, height: d)
        }
        let left = x(max(0, a)), right = x(min(1, b))
        return CGRect(x: left, y: row.y, width: max(3, right - left), height: row.height)
    }
}

/// The card of the lanes: the choice of the axis and zoom, then the drawing.
struct AgentLanesCard: View {
    let model: AgentSessionModel
    @Binding var chosen: ChosenMark?
    /// In a low window the choices stand in the menu beside the tabs.
    var low = false
    let showRow: @MainActor (String) -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: Gap.s) {
            if !low { toolbar } else if model.span != nil { AgentSpanLine(model: model) }
            AgentLanesView(model: model, chosen: $chosen, laneHeight: low ? LaneGeometry.lowLane : LaneGeometry.laneHeight,
                           showRow: showRow)
        }
        .padding(.horizontal, Gap.sm).padding(.vertical, Gap.s)
        .tile()
    }

    private var axisChoice: some View {
        SegmentedGroup {
            ForEach(LaneAxis.allCases) { a in
                ChipChoice(title: AgentLogText.axis(a), chosen: model.axis == a) { model.setAxis(a) }
                    .recordFrame("lanes-axis-\(a.rawValue)")
            }
        }
        .fixedSize()
    }

    private var zoom: some View {
        HStack(spacing: Gap.s) {
            Button { model.zoom(by: 1 / 1.5) } label: { Image(systemName: "minus") }
                .accessibilityLabel(AgentLogText.zoomOut).help(AgentLogText.zoomOut).recordFrame("lanes-zoom-out")
            Button { model.zoom(by: 1.5) } label: { Image(systemName: "plus") }
                .accessibilityLabel(AgentLogText.zoomIn).help(AgentLogText.zoomIn).recordFrame("lanes-zoom-in")
            Button(AgentLogText.fit) { model.fit() }.recordFrame("lanes-fit")
        }
        .buttonStyle(ChipButtonStyle())
        .fixedSize()
        .testMark("lanes-window", String(format: "%.3f-%.3f", model.viewport.window.from, model.viewport.window.to))
    }

    private var requestMenu: some View {
        AgentMenu(AgentLogText.selectRequest) { AgentRequestItems(model: model) }
            .recordFrame("lanes-request-menu")
    }

    private var spanLine: some View { AgentSpanLine(model: model) }

    /// One line when there is room, else the line of the span below.
    private var toolbar: some View {
        ViewThatFits(in: .horizontal) {
            HStack(spacing: Gap.s) { axisChoice; spanLine; Spacer(minLength: Gap.s); requestMenu; zoom }
            VStack(alignment: .leading, spacing: Gap.tight) {
                HStack(spacing: Gap.s) { axisChoice; Spacer(minLength: Gap.s); requestMenu; zoom }
                if model.span != nil { spanLine }
            }
        }
    }
}

/// The choices of the lanes in one menu, for a window with little height.
struct AgentLanesMenu: View {
    let model: AgentSessionModel

    var body: some View {
        AgentMenu(AgentLogText.lanesMenu) {
            ForEach(LaneAxis.allCases) { a in
                Toggle(AgentLogText.axis(a), isOn: Binding(get: { model.axis == a }, set: { _ in model.setAxis(a) }))
            }
            Divider()
            Menu(AgentLogText.selectRequest) { AgentRequestItems(model: model) }
            Divider()
            Button(AgentLogText.zoomIn) { model.zoom(by: 1.5) }
            Button(AgentLogText.zoomOut) { model.zoom(by: 1 / 1.5) }
            Button(AgentLogText.fit) { model.fit() }
        }
        .recordFrame("lanes-menu")
        .testMark("lanes-window", String(format: "%.3f-%.3f", model.viewport.window.from, model.viewport.window.to))
    }
}

/// The newest fifty: a menu builds all of its rows at once.
private struct AgentRequestItems: View {
    let model: AgentSessionModel
    var body: some View {
        let all = (model.info?.requests ?? []).filter { !$0.id.isEmpty }
        ForEach(Array(all.enumerated()).suffix(50).reversed(), id: \.element.id) { n, request in
            Button { Task { await model.selectRequest(request.id) } } label: {
                Text(verbatim: "\(n + 1). " + AgentLogText.line(request.text, limit: 60))
            }
        }
    }
}

/// The chosen span and the way back to all, else how to choose one.
private struct AgentSpanLine: View {
    let model: AgentSessionModel
    var body: some View {
        HStack(spacing: Gap.s) {
            if let line = model.spanLine() {
                Text(verbatim: line).font(Typo.caption.monospacedDigit()).foregroundStyle(Palette.text)
                    .lineLimit(1).fixedSize().testMark("lanes-span", line)
                Button(AgentLogText.showAll) { Task { await model.showAll() } }
                    .buttonStyle(ChipButtonStyle()).fixedSize().recordFrame("lanes-show-all")
            } else {
                Text(verbatim: [AgentLogText.dragHint, model.unplacedLine ?? ""].filter { !$0.isEmpty }
                    .joined(separator: " · "))
                    .font(Typo.caption).foregroundStyle(Palette.secondary).lineLimit(1).fixedSize()
            }
        }
    }
}

struct AgentLanesView: View {
    let model: AgentSessionModel
    @Binding var chosen: ChosenMark?
    var laneHeight: CGFloat = LaneGeometry.laneHeight
    let showRow: @MainActor (String) -> Void

    @State private var drag: (from: Double, to: Double)?
    @State private var hover: CGPoint?
    @State private var hoverText = ""
    @State private var focused = false
    @State private var ticks = 0
    @State private var box = InputBox()
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @Environment(\.agentTick) private var tick
    @Environment(\.frameRecorder) private var recorder

    final class InputBox { weak var view: NSView? }

    private static let namesWidth: CGFloat = 112

    var body: some View {
        let layout = model.layout
        let hasBreaks = !layout.breaks.isEmpty
        let height = LaneGeometry(width: 1, lanes: layout.lines.count, hasBreaks: hasBreaks, lane: laneHeight).height
        HStack(alignment: .top, spacing: Gap.s) {
            names(layout, hasBreaks: hasBreaks)
            GeometryReader { g in
                let geometry = LaneGeometry(width: g.size.width, lanes: layout.lines.count, hasBreaks: hasBreaks,
                                            lane: laneHeight)
                ZStack(alignment: .topLeading) {
                    drawing(layout, geometry)
                    LaneInput(box: box, handlers: handlers(geometry))
                    voices(layout, geometry)
                    if let hover, !hoverText.isEmpty { bubble(at: hover, width: g.size.width) }
                }
                .overlay(RoundedRectangle(cornerRadius: Radius.cell).strokeBorder(Palette.focus, lineWidth: 2)
                    .opacity(focused ? 1 : 0).allowsHitTesting(false))
            }
            .recordFrame("lanes-input")
        }
        .frame(height: height)
        // Open marks grow once a second, only while the page is seen; with Reduce Motion they grow with the data.
        .task(id: growing) {
            guard growing else { return }
            while !Task.isCancelled {
                try? await Task.sleep(for: tick)
                guard !Task.isCancelled else { return }
                if box.view?.window?.isVisible == false { continue }
                model.tick()
                ticks += 1
                recorder?.marks["lanes-ticks"] = "\(ticks)"
            }
        }
        .testMark("lanes-names", layout.lines.map { AgentLogText.lane($0.kind) }.joined(separator: "|"))
        .testMark("lanes-chosen", chosen.map { "\($0.lane.rawValue):\($0.id)" } ?? "")
        .testMark("lanes-hover", hoverText)
    }

    private var growing: Bool { !reduceMotion && model.info?.state == "working" && model.layout.hasOpen }

    private func names(_ layout: LaneLayout, hasBreaks: Bool) -> some View {
        VStack(alignment: .leading, spacing: 0) {
            ForEach(layout.lines, id: \.kind) { line in
                HStack(spacing: Gap.tight) {
                    Image(systemName: AgentColour.symbol(line.kind)).font(Typo.icon(.xs)).frame(width: 16)
                    Text(AgentLogText.lane(line.kind)).font(Typo.caption).lineLimit(1)
                }
                .foregroundStyle(Palette.secondary).frame(height: laneHeight)
            }
            // The key of the one colour that is a state: it stands beside the axis, under the names.
            if layout.marks.contains(where: { $0.failed || $0.high }) {
                HStack(spacing: Gap.tight) {
                    RoundedRectangle(cornerRadius: Radius.cell).fill(AgentColour.failed.color).frame(width: 8, height: 12).frame(width: 16)
                    Text(AgentLogText.redMarks).font(Typo.caption).foregroundStyle(Palette.secondary).lineLimit(1)
                }
                .frame(height: LaneGeometry.axisHeight)
            }
        }
        .padding(.top, hasBreaks ? LaneGeometry.breakHeight : 0)
        .frame(width: Self.namesWidth, alignment: .leading)
        .accessibilityHidden(true)
    }

    // MARK: The drawing

    private func drawing(_ layout: LaneLayout, _ g: LaneGeometry) -> some View {
        let window = model.viewport.window
        let chosen = chosen
        let band: ClosedRange<Double>? = drag.map { min($0.from, $0.to)...max($0.from, $0.to) }
            ?? model.span.flatMap { layout.places(of: $0) }
                .map { window.position(of: $0.lowerBound)...window.position(of: $0.upperBound) }
        return Canvas { context, size in
            for k in 0...g.lanes {
                context.fill(Path(CGRect(x: 0, y: g.top + CGFloat(k) * g.lane - 0.5, width: size.width,
                                         height: 1)), with: .color(Palette.hairline))
            }
            var requests = Path()
            for x in layout.requestLines {
                let u = window.position(of: x)
                guard u >= 0, u <= 1 else { continue }
                requests.move(to: CGPoint(x: g.x(u), y: g.top))
                requests.addLine(to: CGPoint(x: g.x(u), y: g.bottom))
            }
            context.stroke(requests, with: .color(Palette.tertiary.opacity(0.55)), lineWidth: 1)
            for gap in layout.breaks {
                let u = window.position(of: gap.x)
                guard u >= 0, u <= 1 else { continue }
                var line = Path()
                line.move(to: CGPoint(x: g.x(u), y: 0))
                line.addLine(to: CGPoint(x: g.x(u), y: g.bottom))
                context.stroke(line, with: .color(Palette.secondary), style: StrokeStyle(lineWidth: 1, dash: [3, 3]))
                context.draw(Text(verbatim: gap.label).font(Typo.small).foregroundStyle(Palette.secondary),
                             at: CGPoint(x: g.x(u) - 4, y: LaneGeometry.breakHeight / 2), anchor: .trailing)
            }
            // One path per colour, so that thousands of marks are few fills.
            var paths = [Path](repeating: Path(), count: LaneKind.allCases.count + 1)
            let red = paths.count - 1
            var ring: CGRect?
            for (k, line) in layout.lines.enumerated() {
                let colour = LaneKind.allCases.firstIndex(of: line.kind) ?? 0
                for m in line.marks {
                    guard let rect = g.frame(m, window: window, lane: k, kind: line.kind, rows: line.rows) else { continue }
                    let mark = layout.marks[m.index]
                    let at = mark.failed || mark.high ? red : colour
                    // A red mark is also taller, so that it is found without its colour.
                    let shape = at == red && !m.isPoint ? rect.insetBy(dx: 0, dy: g.lane < LaneGeometry.laneHeight ? -1 : -2) : rect
                    if m.isPoint {
                        paths[at].addEllipse(in: rect)
                    } else {
                        paths[at].addRoundedRect(in: shape, cornerSize: CGSize(width: 2.5, height: 2.5))
                    }
                    if let chosen, chosen.lane == line.kind, chosen.id == mark.id { ring = rect }
                }
            }
            for (i, kind) in LaneKind.allCases.enumerated() where !paths[i].isEmpty {
                context.fill(paths[i], with: .color(AgentColour.lane(kind).color))
            }
            context.fill(paths[red], with: .color(AgentColour.failed.color))
            if let ring {
                context.stroke(Path(roundedRect: ring.insetBy(dx: -2, dy: -2), cornerRadius: Radius.cell),
                               with: .color(Palette.text), lineWidth: 1.5)
            }
            if let band, band.upperBound >= 0, band.lowerBound <= 1 {
                let a = g.x(max(0, band.lowerBound)), b = g.x(min(1, band.upperBound))
                let rect = CGRect(x: a, y: g.top, width: max(2, b - a), height: g.bottom - g.top)
                context.fill(Path(rect), with: .color(Palette.chosen.opacity(0.5)))
                context.stroke(Path(rect), with: .color(Palette.fieldBorder), lineWidth: 1)
            }
            // A label that would touch the one before it is left out.
            var free = -Double.infinity
            for t in layout.ticks(width: Double(g.plot), window: window) {
                let half = max(t.width, Double(t.label.count) * 7.3) / 2, middle = t.left + t.width / 2
                guard middle - half >= free else { continue }
                free = middle + half + 8
                context.draw(Text(verbatim: t.label).font(Typo.path).foregroundStyle(Palette.secondary),
                             at: CGPoint(x: LaneGeometry.inset + t.left + t.width / 2, y: g.bottom + LaneGeometry.axisHeight / 2 + 1))
            }
        }
        .accessibilityHidden(true)
    }

    private func bubble(at point: CGPoint, width: CGFloat) -> some View {
        let room = min(300, width)
        return Text(verbatim: hoverText).font(Typo.caption).foregroundStyle(Palette.text).lineLimit(2)
            .padding(.horizontal, Gap.s).padding(.vertical, Gap.xs)
            .background(RoundedRectangle(cornerRadius: Radius.status).fill(Palette.surfaceDialog))
            .overlay(RoundedRectangle(cornerRadius: Radius.status).strokeBorder(Palette.hairline))
            .frame(width: room, alignment: .leading)
            .offset(x: min(max(0, point.x + 10), width - room), y: max(0, point.y - 34))
            .allowsHitTesting(false)
            .accessibilityHidden(true)
    }

    // MARK: VoiceOver

    /// Each lane is one element; up and down move from mark to mark and say its words.
    private func voices(_ layout: LaneLayout, _ g: LaneGeometry) -> some View {
        VStack(spacing: 0) {
            ForEach(layout.lines, id: \.kind) { line in
                let value = spoken(line)
                Color.clear.frame(height: g.lane)
                    .accessibilityElement()
                    .accessibilityLabel(AgentLogText.lane(line.kind))
                    .accessibilityValue(Text(verbatim: value))
                    .accessibilityAdjustableAction { direction in adjust(line.kind, forward: direction == .increment) }
                    .modifier(OpensDetails(action: chosen?.lane == line.kind ? { openDetails() } : nil))
                    .testMark("lanes-voice:\(line.kind.rawValue)", value)
            }
        }
        .padding(.top, g.top)
        .allowsHitTesting(false)
    }

    private func spoken(_ line: LaneLine) -> String {
        if let chosen, chosen.lane == line.kind, model.layout.marks.indices.contains(chosen.index),
           model.layout.marks[chosen.index].id == chosen.id {
            return model.words(mark: chosen.index)
        }
        return AgentLogText.marksCount(line.marks.count)
    }

    func adjust(_ lane: LaneKind, forward: Bool) {
        let at = chosen.flatMap { $0.lane == lane ? index(of: $0) : nil }
        if let next = model.layout.neighbor(of: at, in: lane, forward: forward) { choose(next) }
    }

    // MARK: Choosing

    private func index(of mark: ChosenMark) -> Int? {
        let marks = model.layout.marks
        if marks.indices.contains(mark.index), marks[mark.index].id == mark.id, marks[mark.index].lane == mark.lane {
            return mark.index
        }
        return marks.firstIndex { $0.id == mark.id && $0.lane == mark.lane }
    }

    private func choose(_ index: Int) {
        let m = model.layout.marks[index]
        chosen = ChosenMark(lane: m.lane, id: m.id, index: index)
        model.show(mark: index)
    }

    private func reveal(_ index: Int, details: Bool) {
        Task {
            guard let id = await model.reveal(mark: index) else { return }
            showRow(id)
            if details { await model.select(id) }
        }
    }

    private func openDetails() {
        if let chosen, let i = index(of: chosen) { reveal(i, details: true) }
    }

    private func key(_ key: AgentKey) {
        let layout = model.layout
        let lines = layout.lines.filter { !$0.marks.isEmpty }
        if key == .enter { return openDetails() }
        guard let chosen, let at = index(of: chosen), let k = lines.firstIndex(where: { $0.kind == chosen.lane }) else {
            if let first = lines.first?.marks.first { choose(first.index) }
            return
        }
        switch key {
        case .left, .right:
            if let next = layout.neighbor(of: at, in: chosen.lane, forward: key == .right) { choose(next) }
        case .up, .down:
            let other = min(lines.count - 1, max(0, k + (key == .down ? 1 : -1)))
            let x = layout.placed(at)?.x ?? 0
            if other != k, let near = lines[other].marks.min(by: { abs($0.x - x) < abs($1.x - x) }) { choose(near.index) }
        case .enter:
            break
        }
    }

    private func hit(_ point: CGPoint, _ g: LaneGeometry) -> Int? {
        let layout = model.layout
        guard let k = g.laneIndex(point.y), layout.lines.indices.contains(k) else { return nil }
        let line = layout.lines[k]
        let first = g.band(lane: k, row: 0, rows: 1)
        let row = max(0, min(line.rows - 1, Int((point.y - first.y) / (first.height / CGFloat(line.rows)))))
        return layout.hit(line.kind, x: Double(point.x - LaneGeometry.inset), width: Double(g.plot), row: row,
                          window: model.viewport.window)
    }

    private func handlers(_ g: LaneGeometry) -> LaneInput.Handlers {
        LaneInput.Handlers(
            click: { point in
                guard let index = hit(point, g) else { return }
                choose(index)
                reveal(index, details: false)
            },
            drag: { a, b in drag = (g.part(a), g.part(b)) },
            dragEnd: { a, b in
                drag = nil
                Task { await model.drag(from: g.part(a), to: g.part(b)) }
            },
            zoom: { factor, x in model.zoom(by: factor, at: g.part(x)) },
            pan: { points in model.pan(by: Double(points / g.plot)) },
            move: { point in
                guard let point, let index = hit(point, g) else { hover = nil; hoverText = ""; return }
                hover = point
                hoverText = model.words(mark: index)
            },
            key: key,
            focus: { focused = $0 })
    }
}

/// The pointer, wheel, pinch and keys of the lanes. It draws nothing.
struct LaneInput: NSViewRepresentable {
    struct Handlers {
        var click: @MainActor (CGPoint) -> Void = { _ in }
        var drag: @MainActor (CGFloat, CGFloat) -> Void = { _, _ in }
        var dragEnd: @MainActor (CGFloat, CGFloat) -> Void = { _, _ in }
        var zoom: @MainActor (Double, CGFloat) -> Void = { _, _ in }
        var pan: @MainActor (CGFloat) -> Void = { _ in }
        var move: @MainActor (CGPoint?) -> Void = { _ in }
        var key: @MainActor (AgentKey) -> Void = { _ in }
        var focus: @MainActor (Bool) -> Void = { _ in }
    }

    let box: AgentLanesView.InputBox
    let handlers: Handlers

    final class Input: NSView {
        var handlers = Handlers()
        private var start: CGPoint?
        private var dragging = false

        override var isFlipped: Bool { true }
        /// False under a question or a sheet: `.disabled` does not stop an AppKit first responder.
        var enabled = true
        override var acceptsFirstResponder: Bool { enabled }
        override var mouseDownCanMoveWindow: Bool { false }
        override func acceptsFirstMouse(for event: NSEvent?) -> Bool { true }

        private func place(_ event: NSEvent) -> CGPoint { convert(event.locationInWindow, from: nil) }

        override func mouseDown(with event: NSEvent) {
            window?.makeFirstResponder(self)
            // The ring is for the keys: a click needs none.
            handlers.focus(false)
            start = place(event)
            dragging = false
        }

        override func mouseDragged(with event: NSEvent) {
            guard let start else { return }
            let p = place(event)
            if abs(p.x - start.x) > 3 { dragging = true }
            if dragging { handlers.drag(start.x, p.x) }
        }

        override func mouseUp(with event: NSEvent) {
            guard let start else { return }
            let p = place(event)
            if dragging { handlers.dragEnd(start.x, p.x) } else { handlers.click(p) }
            self.start = nil
            dragging = false
        }

        override func scrollWheel(with event: NSEvent) {
            let dx = event.scrollingDeltaX, dy = event.scrollingDeltaY
            // A mouse wheel moves in lines, a trackpad in points.
            let step: CGFloat = event.hasPreciseScrollingDeltas ? 1 : 16
            if event.modifierFlags.contains(.command) {
                handlers.zoom(exp(Double(dy * step) * 0.01), place(event).x)
            } else if abs(dx) > abs(dy) {
                handlers.pan(-dx * step)
            } else if !event.hasPreciseScrollingDeltas {
                handlers.pan(-dy * step)
            } else {
                super.scrollWheel(with: event)
            }
        }

        override func magnify(with event: NSEvent) {
            handlers.zoom(max(0.1, 1 + Double(event.magnification)), place(event).x)
        }

        override func updateTrackingAreas() {
            super.updateTrackingAreas()
            trackingAreas.forEach(removeTrackingArea)
            addTrackingArea(NSTrackingArea(rect: .zero, options: [.mouseMoved, .mouseEnteredAndExited, .activeInKeyWindow,
                                                                  .inVisibleRect], owner: self))
        }

        override func mouseMoved(with event: NSEvent) { handlers.move(place(event)) }
        override func mouseExited(with event: NSEvent) { handlers.move(nil) }

        override func keyDown(with event: NSEvent) {
            guard enabled, let key = AgentKey(event) else { return super.keyDown(with: event) }
            handlers.focus(true)
            handlers.key(key)
        }

        override func becomeFirstResponder() -> Bool {
            // Reached with Tab: no click did it.
            handlers.focus(NSApp.currentEvent?.type == .keyDown)
            return true
        }

        override func resignFirstResponder() -> Bool {
            handlers.focus(false)
            return true
        }
    }

    func makeNSView(context: Context) -> Input {
        let view = Input()
        box.view = view
        return view
    }

    func updateNSView(_ view: Input, context: Context) {
        view.handlers = handlers
        view.enabled = context.environment.isEnabled
    }
}
