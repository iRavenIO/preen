import AppKit
import CoreGraphics
import PreenKit
import PreenUI
import SwiftUI

/// The ask panel under Preen's item in the menu bar (design 22). One card at a time; at most three wait, and an older
/// one that does not fit is dropped and counts as "left". The panel does not make Preen active and does not show the
/// main window. "Allow" goes through the watcher to the Firewall model, which asks the owner check before any rule:
/// no timeout, setting or panel allows a site by itself.
@MainActor
final class AskPanelController {
    /// How many cards wait behind the one shown.
    static let waiting = 3
    /// The space between the menu bar and the panel.
    static let below: CGFloat = 6
    /// The inset from the screen's corner when Preen's item is not shown.
    static let inset: CGFloat = 12
    static let fade: TimeInterval = 0.2
    static let slide: CGFloat = 10

    private let alerts: AlertWatcher
    private var panel: NSPanel?
    private var host: NSHostingView<AnyView>?
    private var current: FwAskCard?
    private var queue: [FwAskCard] = []
    private var countdown = AskCountdown()
    private var timer: Timer?
    private var hovering = false
    /// True while an "Allow" waits for the owner check and the helper.
    private var checking = false
    private var refusal: String?
    private var closing = false
    /// The person's Reduce Motion setting, as the panel's view last read it: no slide when it is on.
    private var reduceMotion = false

    init(alerts: AlertWatcher) { self.alerts = alerts }

    /// Takes new cards: newest first, at most `waiting` behind the one shown. Shows the first when none is shown.
    func offer(_ cards: [FwAskCard]) {
        for c in cards where c.id != current?.id && !queue.contains(where: { $0.id == c.id }) { queue.append(c) }
        queue.sort { $0.group.newestSeq > $1.group.newestSeq }
        // A card that never got its turn is dropped without a quiet time: the person did not see it.
        while queue.count > Self.waiting { queue.removeLast() }
        if current == nil && !closing { showNext() }
    }

    // MARK: Showing and leaving

    private func showNext() {
        guard current == nil, !queue.isEmpty else { return }
        current = queue.removeFirst()
        countdown = AskCountdown()
        refusal = nil
        hovering = false
        render()
        present()
        startTimer()
    }

    private func render() {
        guard let card = current else { return }
        let view = FirewallAskPanelView(
            card: card, fraction: countdown.fraction, refusal: refusal, busy: checking,
            allow: { [weak self] stop in self?.allow(stop: stop) },
            deny: { [weak self] in self?.deny() },
            hover: { [weak self] on in self?.hovering = on })
            .id(card.id)
            .fixedSize()
        let probe = ReduceMotionProbe(report: { [weak self] on in self?.reduceMotion = on }) { view }
        if let host {
            host.rootView = AnyView(probe)
        } else {
            host = NSHostingView(rootView: AnyView(probe))
        }
    }

    private func makePanel() -> NSPanel {
        let p = NSPanel(contentRect: NSRect(x: 0, y: 0, width: FirewallAskPanelView.width, height: 200),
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
        if p.contentView !== host { p.contentView = host }
        host.layoutSubtreeIfNeeded()
        let size = host.fittingSize
        let target = Self.frame(for: size)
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

    /// Under Preen's item, right edges aligned, `below` points under the menu bar; without the item, the top right
    /// of the main screen, `inset` points in.
    private static func frame(for size: NSSize) -> NSRect {
        let item = NSApp.windows.first {
            NSStringFromClass(type(of: $0)).contains("NSStatusBarWindow") && $0.frame.width > 0 && $0.isVisible
        }
        if let item {
            let f = item.frame
            var x = f.maxX - size.width
            if let vf = (item.screen ?? NSScreen.main)?.visibleFrame {
                x = min(max(x, vf.minX + inset), vf.maxX - size.width)
            }
            return NSRect(x: x, y: f.minY - below - size.height, width: size.width, height: size.height)
        }
        let vf = NSScreen.main?.visibleFrame ?? NSRect(x: 0, y: 0, width: 1440, height: 900)
        return NSRect(x: vf.maxX - inset - size.width, y: vf.maxY - inset - size.height,
                      width: size.width, height: size.height)
    }

    /// Fades the panel out, then shows the next card.
    private func leave() {
        stopTimer()
        current = nil
        refusal = nil
        guard let p = panel, p.isVisible else { showNext(); return }
        closing = true
        NSAnimationContext.runAnimationGroup({ ctx in
            ctx.duration = Self.fade
            p.animator().alphaValue = 0
        }, completionHandler: { [weak self] in
            MainActor.assumeIsolated {
                guard let self else { return }
                self.closing = false
                if self.current == nil { p.orderOut(nil) }
                self.showNext()
            }
        })
    }

    // MARK: The answers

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
        }
    }

    /// Any answer but done: the panel stays with its words, and its time starts again.
    private func refused(_ words: String) {
        refusal = words
        countdown = AskCountdown()
        render()
        // The line makes the panel taller: it keeps its top under the menu bar.
        if let p = panel, let host, p.isVisible {
            host.layoutSubtreeIfNeeded()
            p.setFrame(Self.frame(for: host.fittingSize), display: true)
        }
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

    private func tick() {
        guard let card = current else { stopTimer(); return }
        let anyInput = CGEventType(rawValue: ~0)!
        let idle = CGEventSource.secondsSinceLastEventType(.combinedSessionState, eventType: anyInput)
        let done = countdown.tick(dt: AskCountdown.tickEvery, present: idle < AskCountdown.presentWithin,
                                  held: hovering || checking)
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
