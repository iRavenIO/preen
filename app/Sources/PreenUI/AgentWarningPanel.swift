import AppKit
import SwiftUI
import PreenKit

/// The panel under the menu bar. It never takes the key by itself. Only for the message about a dangerous action
/// can the person's click give it the key, and then it hears Return and Escape.
@MainActor
public final class AskPanel: NSPanel {
    /// Set while the message is shown; nil for the other cards, which no key answers.
    public var keys: ((AgentWarningKey) -> Void)? {
        didSet { becomesKeyOnlyIfNeeded = keys == nil }
    }

    public override var canBecomeKey: Bool { keys != nil }

    public override func sendEvent(_ event: NSEvent) {
        // Taken here, before any control: Return must reach no button, the one of Stop least of all.
        if let keys, event.type == .keyDown,
           let key = AgentWarningKey(keyCode: event.keyCode,
                                     modified: !event.modifierFlags.isDisjoint(with: [.command, .control, .option])) {
            // A key held down since before the message was there decides nothing.
            if !event.isARepeat { keys(key) }
            return
        }
        super.sendEvent(event)
    }
}

/// One appearance of the message: what its buttons and keys send to `AgentWarningModel`, behind the gate of a
/// moment. It decides nothing else. Each action gives its task, or nil when it did not count.
@MainActor
public final class AgentWarningSurface {
    public let warnings: AgentWarningModel
    let now: () -> Date
    /// Show in Timeline went to the model: the window comes to the front.
    private let opened: () -> Void
    /// The content took another height.
    var resized: () -> Void
    private var gate = AgentWarningGate()
    private var last: AgentWarningMessage?

    public init(warnings: AgentWarningModel, now: @escaping () -> Date = { Date() },
                opened: @escaping () -> Void = {}, resized: @escaping () -> Void = {}) {
        self.warnings = warnings; self.now = now; self.opened = opened; self.resized = resized
    }

    /// The last message stays drawn while the panel fades.
    var message: AgentWarningMessage? { warnings.current ?? last }

    /// Called when the message appears and each time it changes.
    public func see() {
        guard let m = warnings.current else { return }
        last = m
        gate.show(m, at: now())
    }

    private func counts(_ deed: AgentWarningDeed, byKey: Bool) -> Bool {
        // A change that was not drawn yet starts the wait as well.
        see()
        return warnings.current != nil && gate.allows(deed, byKey: byKey, at: now())
    }

    /// `line` is the session of one line, for a message of several sessions.
    @discardableResult
    func perform(_ deed: AgentWarningDeed, line: AgentControlKey? = nil, byKey: Bool = false) -> Task<Void, Never>? {
        guard counts(deed, byKey: byKey) else { return nil }
        let warnings = warnings
        switch deed {
        case .skip: warnings.skip()
        case .stop: warnings.stop()
        case .cancelStop: warnings.cancelStop()
        case .retry: Task { await warnings.retry() }
        case .pause: return Task { await warnings.pause(line) }
        case .resume: return Task { await warnings.resume() }
        case .confirmStop: return Task { await warnings.confirmStop() }
        }
        return Task {}
    }

    @discardableResult
    public func key(_ key: AgentWarningKey) -> Task<Void, Never>? {
        see()
        guard let deed = warnings.current.flatMap(key.does) else { return nil }
        return perform(deed, byKey: true)
    }

    /// The window comes to the front with the sheet open; the message stays.
    func holdFiles() {
        if warnings.holdFiles() != nil { opened() }
    }

    func show(_ item: String? = nil) {
        if warnings.showInTimeline(item) != nil { opened() }
    }
}

/// The message about a dangerous action of an agent: what it did, and Skip, Show in Timeline, Stop and Pause. It
/// draws what `AgentWarningModel` says. Every word an agent wrote is drawn verbatim.
public struct AgentWarningPanel: View {
    public static let width: CGFloat = 460
    static let lineHeight: CGFloat = 40
    static let linesSeen = 4
    static let answerHeight: CGFloat = 30

    let surface: AgentWarningSurface
    /// A value of its own, so that a new drawing counts the age again.
    let time: Date

    public init(surface: AgentWarningSurface) {
        self.surface = surface
        time = surface.now()
    }

    private var warnings: AgentWarningModel { surface.warnings }

    public var body: some View {
        if let m = surface.message {
            VStack(alignment: .leading, spacing: Gap.s) {
                head(m)
                content(m)
                buttons(m)
            }
            .environment(\.onCard, true)
            .askPanelChrome(fraction: 0, width: Self.width, hover: { _ in })
            .testMark("aw-panel", title(m))
            .background {
                GeometryReader { g in
                    Color.clear.onChange(of: g.size.height) { surface.resized() }
                }
            }
            .onAppear { surface.see() }
            .onChange(of: warnings.current) { surface.see() }
        }
    }

    private func title(_ m: AgentWarningMessage) -> String {
        switch m.phase {
        case .paused: AgentWarningText.isPaused(agent: m.items.first?.agent ?? "")
        case .confirmStop: AgentControlText.stopTitle
        default: m.title
        }
    }

    private func subtitle(_ m: AgentWarningMessage) -> String? {
        guard m.count == 1 || m.session != nil, let item = m.items.first else { return nil }
        let age = m.count == 1 ? AgentWarningText.ago(item.at, now: time) : ""
        let line = [item.project, item.title, age].filter { !$0.isEmpty }.joined(separator: " · ")
        return line.isEmpty ? nil : line
    }

    private func head(_ m: AgentWarningMessage) -> some View {
        HStack(alignment: .center, spacing: Gap.cozy) {
            CategoryTile(CategorySymbol.modules["agents"] ?? CategorySymbol.fallback, size: 32)
            VStack(alignment: .leading, spacing: 2) {
                Text(verbatim: title(m)).font(Typo.rowTitle).foregroundStyle(Palette.text)
                    .lineLimit(2).fixedSize(horizontal: false, vertical: true)
                    .accessibilityAddTraits(.isHeader)
                if let line = subtitle(m) {
                    Text(verbatim: line).font(Typo.caption).foregroundStyle(Palette.secondary)
                        .lineLimit(1).truncationMode(.middle)
                        .testMark("aw-sub", line)
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
        }
    }

    @ViewBuilder private func content(_ m: AgentWarningMessage) -> some View {
        switch m.phase {
        case .ask, .pausing, .stopping:
            if m.count == 1, let item = m.items.first { single(item) } else { list(m) }
            if let agent = m.session.map({ _ in m.items.first?.agent ?? "" }) {
                quiet(AgentWarningText.holds(agent: agent, programs: m.held), mark: "aw-holds", lines: 2)
            }
            if m.phase != .ask {
                let words = AgentControlText.progress(m.phase == .pausing ? .pause : .stop)
                HStack(spacing: Gap.s) {
                    AgentSmallSpinner()
                    quiet(words, mark: "aw-progress", lines: 1)
                }
            }
            if m.phase == .ask, let line = warnings.cutSaid { quiet(line, mark: "aw-cut-said", lines: 3) }
            if m.phase == .ask, m.canMute { mute(m) }
        case .paused:
            if let line = warnings.heldLine { quiet(line, mark: "aw-held", lines: 6) }
            if let line = warnings.cutSaid { quiet(line, mark: "aw-cut-said", lines: 3) }
        case .confirmStop:
            quiet(AgentControlText.stopQuestion(agent: m.items.first?.agent ?? "", count: m.held),
                  mark: "aw-question", lines: 8)
        case .done(let line), .refused(let line):
            quiet(line, mark: "aw-line", lines: 6)
        }
    }

    @ViewBuilder private func single(_ item: AgentWarningItem) -> some View {
        // Cut at the end only: what is shown is the start of the command, never two ends put together.
        Text(verbatim: item.command).font(Typo.pathLarge).foregroundStyle(Palette.text)
            .lineLimit(3).truncationMode(.tail)
            .fixedSize(horizontal: false, vertical: true)
            .frame(maxWidth: .infinity, alignment: .leading)
            .padding(.horizontal, Gap.cozy).padding(.vertical, Gap.s)
            .background(RoundedRectangle(cornerRadius: Radius.small, style: .continuous).fill(Palette.well))
            .testMark("aw-command", item.command)
        if !item.ending.isEmpty { quiet(item.ending, mark: "aw-ending", lines: 1) }
        if !item.reason.isEmpty { quiet(item.reason, mark: "aw-reason", lines: 3) }
        if !item.advice.isEmpty {
            Text(verbatim: item.advice).font(Typo.body).foregroundStyle(Palette.text)
                .fixedSize(horizontal: false, vertical: true)
                .testMark("aw-advice", item.advice)
        }
    }

    private func list(_ m: AgentWarningMessage) -> some View {
        let rows = m.items.count + (m.more > 0 ? 1 : 0)
        let answers = m.items.prefix(Self.linesSeen).filter { warnings.lineAnswer($0.key) != nil }.count
        return Scroller {
            VStack(alignment: .leading, spacing: 0) {
                ForEach(m.items) { item in line(item, ownPause: m.session == nil, enabled: m.phase == .ask) }
                if m.more > 0 {
                    quiet(AgentWarningText.andMore(m.more), mark: "aw-more", lines: 1)
                        .frame(height: Self.lineHeight, alignment: .leading)
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
        }
        .frame(height: CGFloat(min(rows, Self.linesSeen)) * Self.lineHeight + CGFloat(answers) * Self.answerHeight)
    }

    private func line(_ item: AgentWarningItem, ownPause: Bool, enabled: Bool) -> some View {
        let detail = [item.project, AgentWarningText.ago(item.at, now: time)].filter { !$0.isEmpty }
            .joined(separator: " · ")
        let answer = warnings.lineAnswer(item.key)
        return HStack(spacing: Gap.s) {
            VStack(alignment: .leading, spacing: 2) {
                Text(verbatim: item.headline).font(Typo.body).foregroundStyle(Palette.text)
                    .lineLimit(1).truncationMode(.tail)
                Text(verbatim: detail).font(Typo.caption).foregroundStyle(Palette.secondary)
                    .lineLimit(1).truncationMode(.middle)
                if let answer { quiet(answer, mark: "aw-line-answer-\(item.id)", lines: 2) }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            .accessibilityElement(children: .combine)
            .testMark("aw-line-\(item.id)", item.headline + "|" + detail)
            if ownPause && !item.key.session.isEmpty {
                if warnings.isPaused(item) {
                    quiet(AgentControlText.paused, mark: "aw-line-paused-\(item.id)", lines: 1)
                } else {
                    Button { surface.perform(.pause, line: item.key) } label: {
                        Text(verbatim: AgentControlText.pause)
                    }
                    .buttonStyle(ChipButtonStyle())
                    .disabled(!enabled)
                    .accessibilityLabel(Text(verbatim: AgentWarningText.pause(agent: item.agent, project: item.project)))
                    .recordFrame("aw-line-pause-\(item.id)")
                }
            }
        }
        .frame(height: Self.lineHeight + (answer == nil ? 0 : Self.answerHeight))
    }

    private func mute(_ m: AgentWarningMessage) -> some View {
        let words = AgentWarningText.dontAsk(m)
        return Toggle(isOn: Binding(get: { warnings.current?.dontAsk ?? false }, set: { warnings.dontAskAgain($0) })) {
            Text(verbatim: words).lineLimit(2).truncationMode(.middle)
        }
        .toggleStyle(TickToggleStyle())
        .font(Typo.caption).foregroundStyle(Palette.secondary)
        .testMark("aw-mute-words", words)
        .recordFrame("aw-mute")
    }

    /// One line where the buttons fit, else the way out on the first line and the answers on a second.
    @ViewBuilder private func buttons(_ m: AgentWarningMessage) -> some View {
        Group {
            switch m.phase {
            case .ask, .pausing, .stopping:
                rows(m, skip: AgentWarningText.skip, answers: m.session != nil) {
                    stopButton(AgentControlText.stop, "aw-stop") { surface.perform(.stop) }
                    mainButton(AgentControlText.pause, "aw-pause") { surface.perform(.pause) }
                }
            case .paused:
                // What is safe is filled: to go on after a dangerous action is the person's own step.
                rows(m, skip: nil, answers: true) {
                    stopButton(AgentControlText.stop, "aw-stop") { surface.perform(.stop) }
                    Button { surface.perform(.resume) } label: { Text(verbatim: AgentControlText.resume) }
                        .buttonStyle(PillButtonStyle(prominent: false)).fixedSize().recordFrame("aw-continue")
                    mainButton(AgentWarningText.leavePaused, "aw-skip") { surface.perform(.skip) }
                }
            case .confirmStop:
                HStack(spacing: Gap.s) {
                    Spacer(minLength: 0)
                    mainButton(AgentControlText.cancel, "aw-cancel") { surface.perform(.cancelStop) }
                    stopButton(AgentControlText.stopButton, "aw-stop-confirm") { surface.perform(.confirmStop) }
                }
            case .done, .refused:
                HStack(spacing: Gap.s) {
                    Spacer(minLength: 0)
                    moreMenu()
                    showButton()
                    if warnings.offersRetry {
                        Button { surface.perform(.retry) } label: { Text(verbatim: AgentLogText.tryAgain) }
                            .buttonStyle(PillButtonStyle(prominent: false)).fixedSize().recordFrame("aw-retry")
                    }
                    mainButton(AgentWarningText.ok, "aw-ok") { surface.perform(.skip) }
                }
            }
        }
        .disabled(m.phase == .pausing || m.phase == .stopping)
        .padding(.top, Gap.tight)
    }

    @ViewBuilder private func rows(_ m: AgentWarningMessage, skip: String?, answers: Bool,
                                   @ViewBuilder _ main: () -> some View) -> some View {
        let first = Group {
            if let skip { quietButton(skip, "aw-skip") { surface.perform(.skip) } }
            showButton()
            moreMenu()
        }
        if answers {
            let second = main()
            ViewThatFits(in: .horizontal) {
                HStack(spacing: Gap.s) { first; Spacer(minLength: 0); second }
                VStack(spacing: Gap.s) {
                    HStack(spacing: Gap.s) { first; Spacer(minLength: 0) }
                    HStack(spacing: Gap.s) { Spacer(minLength: 0); second }
                }
            }
        } else {
            HStack(spacing: Gap.s) { first; Spacer(minLength: 0) }
        }
    }

    /// Only what can be done now; a message of several sessions has nothing here.
    @ViewBuilder private func moreMenu() -> some View {
        let cut = warnings.cutChoice
        if warnings.offersHold || cut != nil {
            AgentMenu(AgentHoldText.menu, action: true) {
                if warnings.offersHold { Button(AgentHoldText.menuItem) { surface.holdFiles() } }
                if let cut { Button(cut.title) { Task { await warnings.toggleCut() } } }
            }
            .testMark("aw-more-menu", AgentHoldText.menuItem)
            .testMark("aw-more-cut", cut?.title ?? "")
            .recordFrame("aw-more-menu")
        }
    }

    private func showButton() -> some View {
        quietButton(AgentWarningText.show, "aw-show") { surface.show() }
    }

    private func quietButton(_ words: String, _ name: String, _ action: @escaping () -> Void) -> some View {
        Button(action: action) { Text(verbatim: words) }.buttonStyle(ChipButtonStyle()).fixedSize().recordFrame(name)
    }

    private func mainButton(_ words: String, _ name: String, _ action: @escaping () -> Void) -> some View {
        Button(action: action) { Text(verbatim: words) }.buttonStyle(PillButtonStyle()).fixedSize().recordFrame(name)
    }

    private func stopButton(_ words: String, _ name: String, _ action: @escaping () -> Void) -> some View {
        Button(action: action) { Text(verbatim: words) }.buttonStyle(DestructiveButtonStyle()).fixedSize().recordFrame(name)
    }

    private func quiet(_ text: String, mark: String, lines: Int) -> some View {
        Text(verbatim: text).font(Typo.caption).foregroundStyle(Palette.secondary)
            .lineLimit(lines).fixedSize(horizontal: false, vertical: true)
            .testMark(mark, text)
    }
}
