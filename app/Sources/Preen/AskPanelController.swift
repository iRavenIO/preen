import AppKit
import CoreGraphics
import PreenKit
import PreenUI
import SwiftUI

/// The ask panel under Preen's item in the menu bar, or in the screen's corner without it. One panel at
/// a time, for a question of strict mode, for the message about a dangerous action of an agent or for a blocked
/// site; `AskOrder` says which is next. The message's 2 minutes stand while it waits for its turn. At most three
/// cards wait, and an older one that does not fit
/// is dropped and counts as "left". The panel does not make Preen active and does not show the main window. "Allow"
/// of a site goes through the watcher to the Firewall model, which asks the owner check before any rule:
/// no timeout, setting or panel allows a site by itself.
@MainActor
final class AskPanelController {
    static let fade: TimeInterval = 0.2
    static let slide: CGFloat = 10

    private let alerts: AlertWatcher
    private let strict: StrictModel
    private let warnings: AgentWarningModel
    private let system: any SystemStateSource
    /// Opens the window, after Show in Timeline.
    private let openWindow: () -> Void
    /// The message about a dangerous action, while it is on the screen.
    private var surface: AgentWarningSurface?
    private var pointerOverWarning = false
    /// The actions of the message VoiceOver was told of.
    private var announced: Set<String> = []
    /// The question of strict mode on the screen.
    private var question: UInt64?
    /// What the panel of the question showed when it was last built; nil while the panel shows something else.
    private var shownQuestion: AskShown?
    private var panel: AskPanel?
    private var host: NSHostingView<AnyView>?
    private var current: FwAskCard?
    private var cards = AskCards()
    private var countdown = AskCountdown()
    private var timer: Timer?
    private var hovering = false
    /// The frame the panel rests in, in screen coordinates; the pointer is tested against it.
    private var restingFrame: NSRect = .zero
    /// True while an "Allow" waits for the owner check and the helper.
    private var checking = false
    private var refusal: String?
    private var closing = false
    /// The person's Reduce Motion setting, as the panel's view last read it: no slide when it is on.
    private var reduceMotion = false

    init(alerts: AlertWatcher, strict: StrictModel, warnings: AgentWarningModel, system: any SystemStateSource,
         openWindow: @escaping () -> Void) {
        self.alerts = alerts; self.strict = strict; self.warnings = warnings
        self.system = system; self.openWindow = openWindow
    }

    /// Tells the agents' message whether it can be drawn, and follows it from now on.
    func start() {
        if panel == nil { panel = makePanel() }
        system.onChange { [weak self] _ in Task { @MainActor in self?.screenChanged() } }
        NotificationCenter.default.addObserver(forName: NSApplication.didChangeScreenParametersNotification,
                                               object: nil, queue: .main) { [weak self] _ in
            MainActor.assumeIsolated { self?.screenChanged() }
        }
        screenChanged()
        watchWarnings()
    }

    private func screenChanged() {
        warnings.canDraw = AgentWarningGate.canDraw(awake: system.isAwake, screens: NSScreen.screens.count,
                                                    panel: panel != nil)
    }

    private func watchWarnings() {
        withObservationTracking { _ = warnings.current } onChange: { [weak self] in
            Task { @MainActor in
                self?.watchWarnings()
                self?.warningChanged()
            }
        }
    }

    private func warningChanged() {
        guard let surface else {
            holdWarning()
            if !closing { showNext() }
            return
        }
        guard let message = warnings.current else { leave(); return }
        surface.see()
        announce(message)
        // What waited can take the message's place now that its phase changed.
        if strict.current != nil || cards.count > 0 { showNext() }
    }

    /// The message's time stands while the pointer is over it, and while it is not on the screen.
    private func holdWarning() {
        warnings.hovering(surface == nil ? warnings.current != nil : pointerOverWarning)
    }

    private func announce(_ message: AgentWarningMessage) {
        let ids = Set(message.items.map(\.id))
        let new = ids.isDisjoint(with: announced)
        announced = ids
        guard new else { return }
        NSAccessibility.post(element: NSApp as Any, notification: .announcementRequested, userInfo: [
            .announcement: AgentWarningText.spoken(message),
            .priority: NSAccessibilityPriorityLevel.high.rawValue,
        ])
    }

    /// The open questions changed. The panel of one that is over closes; a card on the screen stays.
    func questionsChanged() {
        if let question {
            if strict.current?.id != question { leave() } else { refresh() }
        } else if !closing {
            showNext()
        }
    }

    /// From the menu's line: the question's panel comes to the front, in place of a card when one is shown.
    func showQuestion() {
        guard strict.current != nil, !closing else { return }
        if question != nil { panel?.orderFrontRegardless(); return }
        showNext()
        panel?.orderFrontRegardless()
    }

    /// Takes new cards. Shows the first when no panel is shown.
    func offer(_ new: [FwAskCard]) {
        // A card that never got its turn is dropped without a quiet time: the person did not see it.
        cards.offer(new, shown: current)
        if current == nil && question == nil && !closing { showNext() }
    }

    // MARK: Showing and leaving

    private func showNext() {
        let shown: AskOrder.Shown = question != nil ? .question
            : surface != nil ? AskOrder.message(warnings.current?.phase)
            : current != nil ? .card(checking: checking) : .nothing
        switch AskOrder.next(shown: shown, question: strict.current != nil, warning: warnings.current != nil,
                             paused: warnings.current?.phase == .paused, cards: cards.count) {
        case .keep, .nothing: return
        case .warning:
            showWarning()
            return
        case .question:
            guard let id = strict.current?.id else { return }
            if let card = current {
                cards.setAside(card, countdown: countdown, refusal: refusal)
                current = nil
                refusal = nil
            }
            surface = nil
            question = id
            holdWarning()
            hovering = false
            render()
            present()
            strict.presented(id)
            startTimer()
            return
        case .card: break
        }
        // A card that waited is checked again when its turn comes: Ask or the firewall may have gone off meanwhile.
        // A dropped card gets no quiet time: the person never saw it.
        while current == nil, let next = cards.next() {
            guard alerts.askStillWanted(next.card) else { continue }
            current = next.card
            countdown = next.countdown
            refusal = next.refusal
        }
        guard current != nil else {
            if surface == nil && warnings.current != nil { showWarning() }
            return
        }
        surface = nil
        holdWarning()
        hovering = false
        render()
        present()
        startTimer()
    }

    private func showWarning() {
        let new = AgentWarningSurface(
            warnings: warnings, opened: { [weak self] in self?.openWindow() },
            // The content is measured in the middle of a layout: the panel follows right after it.
            resized: { [weak self] in Task { @MainActor in self?.fit() } })
        surface = new
        new.see()
        pointerOverWarning = false
        holdWarning()
        render()
        present()
        if let message = warnings.current {
            announced = []
            announce(message)
        }
        startTimer()
    }

    private func render() {
        if let surface {
            // A new appearance is a new view, so that nothing of the last one is kept.
            set(AgentWarningPanel(surface: surface).id(ObjectIdentifier(surface)).fixedSize())
            return
        }
        if question != nil { renderQuestion(); return }
        guard let card = current else { return }
        let view = FirewallAskPanelView(
            card: card, fraction: countdown.fraction, refusal: refusal, busy: checking,
            allow: { [weak self] stop in self?.allow(stop: stop) },
            deny: { [weak self] in self?.deny() },
            hover: { [weak self] on in self?.hovering = on })
            .id(card.id)
            .fixedSize()
        set(view)
    }

    private func renderQuestion() {
        guard let ask = strict.current, ask.id == question else { return }
        let id = ask.id
        let now = AskShown(id: id, fraction: strict.fraction(id), seconds: strict.secondsLeft(id), always: strict.always,
                           line: strict.line, busy: strict.busy, canAlways: strict.offersAlways(ask),
                           more: strict.questions.count - 1)
        guard now != shownQuestion else { return }
        set(StrictAskPanelView(
            ask: ask, fraction: strict.fraction(id), secondsLeft: strict.secondsLeft(id), always: strict.always,
            line: strict.line, busy: strict.busy, canAlways: strict.offersAlways(ask),
            more: strict.questions.count - 1,
            setAlways: { [weak self] on in self?.strict.setAlways(on, for: id); self?.refresh() },
            answer: { [weak self] allow in self?.answer(id, allow: allow) })
            .id(id)
            .fixedSize())
        shownQuestion = now
    }

    private func set(_ view: some View) {
        shownQuestion = nil
        let probe = ReduceMotionProbe(report: { [weak self] on in self?.reduceMotion = on }) { view }
        if let host {
            host.rootView = AnyView(probe)
        } else {
            host = NSHostingView(rootView: AnyView(probe))
        }
    }

    private func makePanel() -> AskPanel {
        let p = AskPanel(contentRect: NSRect(x: 0, y: 0, width: FirewallAskPanelView.width, height: 200),
                        styleMask: [.borderless, .nonactivatingPanel], backing: .buffered, defer: true)
        p.level = .statusBar
        p.hidesOnDeactivate = false
        p.collectionBehavior = [.canJoinAllSpaces, .fullScreenAuxiliary]
        p.isOpaque = false
        p.backgroundColor = .clear
        p.hasShadow = true
        p.isReleasedWhenClosed = false
        p.becomesKeyOnlyIfNeeded = true
        p.isMovable = false
        return p
    }

    private func present() {
        guard let host else { return }
        let p = panel ?? makePanel()
        panel = p
        // A card that follows the message gives the key back.
        if surface == nil && p.isKeyWindow { p.orderOut(nil) }
        p.keys = surface.map { surface in { key in surface.key(key) } }
        if p.contentView !== host { p.contentView = host }
        host.layoutSubtreeIfNeeded()
        let size = host.fittingSize
        let target = Self.frame(for: size)
        restingFrame = target
        // The layout above read the setting through the view.
        let still = reduceMotion
        var start = target
        if !still { start.origin.y += Self.slide }
        p.setFrame(start, display: false)
        p.alphaValue = 0
        p.orderFrontRegardless()
        NSAnimationContext.runAnimationGroup { ctx in
            ctx.duration = Self.fade
            p.animator().alphaValue = 1
            if !still { p.animator().setFrame(target, display: true) }
        }
    }

    private static func frame(for size: NSSize) -> NSRect {
        // Without the item in the menu bar there is nothing to stand under: the corner.
        let item = !Shared.model.preferences.showInMenuBar ? nil : NSApp.windows.first {
            NSStringFromClass(type(of: $0)).contains("NSStatusBarWindow") && $0.frame.width > 0 && $0.isVisible
        }
        let visible = (item?.screen ?? NSScreen.main)?.visibleFrame ?? NSRect(x: 0, y: 0, width: 1440, height: 900)
        return AskPlace.frame(size: size, item: item?.frame, visible: visible)
    }

    /// Fades the panel out, then shows the next card.
    private func leave() {
        stopTimer()
        current = nil
        question = nil
        surface = nil
        panel?.keys = nil
        refusal = nil
        guard let p: NSPanel = panel, p.isVisible else { showNext(); return }
        closing = true
        NSAnimationContext.runAnimationGroup({ ctx in
            ctx.duration = Self.fade
            p.animator().alphaValue = 0
        }, completionHandler: { [weak self] in
            MainActor.assumeIsolated {
                guard let self else { return }
                self.closing = false
                if self.current == nil && self.question == nil && self.surface == nil { p.orderOut(nil) }
                self.showNext()
            }
        })
    }

    // MARK: The answers

    private func answer(_ id: UInt64, allow: Bool) {
        Task { @MainActor [weak self] in
            guard let self else { return }
            await self.strict.answer(id, allow: allow)
            self.refresh()
        }
        // Shows the buttons as waiting once the answer has begun.
        Task { @MainActor [weak self] in self?.refresh() }
    }

    /// Draws the question again; a new line changes the panel's height, and its top stays under the menu bar.
    private func refresh() {
        guard question != nil else { return }
        renderQuestion()
        fit()
    }

    private func fit() {
        guard let p = panel, let host, p.isVisible else { return }
        host.layoutSubtreeIfNeeded()
        let target = Self.frame(for: host.fittingSize)
        guard target.size != restingFrame.size else { return }
        restingFrame = target
        p.setFrame(target, display: true)
    }

    private func deny() {
        guard let card = current, !checking else { return }
        alerts.askDenied(card)
        leave()
    }

    private func allow(stop: Int) {
        guard let card = current, !checking else { return }
        checking = true
        render()
        Task { @MainActor [weak self] in
            guard let self else { return }
            let out = await self.alerts.askAllow(card, stop: stop)
            self.checking = false
            guard self.current?.id == card.id else { return }
            switch out {
            case .done:
                self.leave()
            case .busy:
                self.refused(FirewallAsk.panelBusy)
            case .notApproved(let words), .badRequest(let words), .failed(let words):
                self.refused(words)
            }
            // A question that came during the owner check gets the panel now.
            if self.current != nil { self.showNext() }
        }
    }

    /// Any answer but done: the panel stays with its words, and its time starts again.
    private func refused(_ words: String) {
        refusal = words
        countdown = AskCountdown()
        render()
        // The line makes the panel taller: it keeps its top under the menu bar.
        fit()
    }

    // MARK: The countdown

    private func startTimer() {
        stopTimer()
        timer = Timer.scheduledTimer(withTimeInterval: AskCountdown.tickEvery, repeats: true) { [weak self] _ in
            MainActor.assumeIsolated { self?.tick() }
        }
    }

    private func stopTimer() {
        timer?.invalidate()
        timer = nil
    }

    /// True while the pointer rests over the panel. Read from the pointer's place, so that a pointer already there
    /// when the card appeared holds the countdown too, though no enter event came.
    private var pointerIsOver: Bool { AskPointer.isOver(NSEvent.mouseLocation, frame: restingFrame) }

    private func tick() {
        if surface != nil {
            pointerOverWarning = pointerIsOver
            holdWarning()
            // Counts the age of the action again.
            render()
            return
        }
        // The helper's time, not the person's presence, ends a question, and ending answers nothing.
        if question != nil {
            strict.expire()
            refresh()
            return
        }
        guard let card = current else { stopTimer(); return }
        let anyInput = CGEventType(rawValue: ~0)!
        let idle = CGEventSource.secondsSinceLastEventType(.combinedSessionState, eventType: anyInput)
        let done = countdown.tick(dt: AskCountdown.tickEvery, present: idle < AskCountdown.presentWithin,
                                  held: hovering || checking || pointerIsOver)
        if done {
            alerts.askLeft(card)
            leave()
        } else {
            render()
        }
    }
}

/// Hands the person's Reduce Motion setting to the controller each time the panel's view is drawn. It only reads.
private struct ReduceMotionProbe<Content: View>: View {
    @Environment(\.accessibilityReduceMotion) private var reduce
    let report: (Bool) -> Void
    @ViewBuilder let content: () -> Content

    var body: some View {
        report(reduce)
        return content()
    }
}
