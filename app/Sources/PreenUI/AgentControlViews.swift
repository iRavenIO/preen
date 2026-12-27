import SwiftUI
import PreenKit

// Pause, Continue and Stop. These draw what `AgentControlModel` says and decide nothing. Titles and program names
// are drawn verbatim. No shortcut stops anything.

/// The buttons of one session, at the right of its head.
struct AgentControlBar: View {
    let model: AgentControlModel
    let key: AgentControlKey
    let buttons: AgentControlButtons
    /// What "More" offers for the network; nil and there is no "More".
    var cut: AgentControlMenuItem?

    var body: some View {
        let acting = model.running[key]
        HStack(spacing: Gap.s) {
            if let acting {
                AgentSmallSpinner()
                Text(verbatim: AgentControlText.progress(acting)).font(Typo.caption)
                    .foregroundStyle(Palette.secondary).testMark("agent-progress", AgentControlText.progress(acting))
            }
            if buttons.resume {
                Button(AgentControlText.resume) { Task { await model.resume(key) } }
                    .buttonStyle(PillButtonStyle(prominent: false))
                    .recordFrame("agent-continue")
            }
            if buttons.pause {
                Button(AgentControlText.pause) { Task { await model.pause(key) } }
                    .buttonStyle(ChipButtonStyle())
                    .disabled(!buttons.pauseEnabled)
                    .help(Text(verbatim: buttons.why ?? ""))
                    .recordFrame("agent-pause")
                    .testMark("agent-pause-state", buttons.pauseEnabled ? "on" : "off")
            }
            if buttons.stop {
                Button(AgentControlText.stop) { Task { await model.askStop(key, paused: buttons.resume) } }
                    .buttonStyle(DestructiveButtonStyle())
                    .recordFrame("agent-stop")
            }
            if let cut {
                AgentMenu(AgentControlText.moreMenu, action: true) {
                    Button(cut.title) {
                        Task { if cut == .cut { await model.cut(key) } else { await model.uncut(key) } }
                    }
                }
                .testMark("agent-more-menu", cut.title)
                .recordFrame("agent-more-menu")
            }
        }
        .disabled(acting != nil)
        .fixedSize()
    }
}

/// What the last action ended with. A warning look only when something failed or still lives.
struct AgentControlResult: View {
    let model: AgentControlModel
    let key: AgentControlKey
    var mark = "agent-result"

    var body: some View {
        if let answer = model.answers[key] {
            HStack(alignment: .firstTextBaseline, spacing: Gap.s) {
                if answer.warning {
                    Image(systemName: "exclamationmark.triangle").foregroundStyle(Palette.warn)
                        .accessibilityHidden(true)
                }
                VStack(alignment: .leading, spacing: Gap.xxs) {
                    ForEach(Array(answer.lines.enumerated()), id: \.offset) { _, line in
                        Text(verbatim: line).fixedSize(horizontal: false, vertical: true)
                    }
                }
                .font(Typo.caption).foregroundStyle(answer.warning ? Palette.text : Palette.secondary)
                if !answer.details.isEmpty {
                    Button(AgentControlText.details) { model.showDetails(key) }
                        .buttonStyle(ChipButtonStyle()).fixedSize()
                        .recordFrame("agent-details")
                }
                Spacer(minLength: 0)
            }
            .testMark(mark, answer.spoken)
            .testMark(mark + "-look", answer.warning ? "warning" : "quiet")
            .onAppear { AccessibilityNotification.Announcement(answer.spoken).post() }
            .onChange(of: answer) { _, new in AccessibilityNotification.Announcement(new.spoken).post() }
        }
    }
}

/// What is paused, above the cards. This is what remains after Preen was started again.
struct AgentHeldStrip: View {
    let model: AgentControlModel
    let show: @MainActor (AgentLogSessionRef) -> Void

    private static let lines = 3

    var body: some View {
        let held = model.held
        let notice = model.notice(.strip)
        let cuts = model.cuts
        if !held.isEmpty || !cuts.isEmpty || model.damaged || notice.flatMap({ model.answers[$0] }) != nil {
            VStack(alignment: .leading, spacing: Gap.s) {
                if !held.isEmpty {
                    Text(verbatim: AgentControlText.heldTitle(held.count)).font(Typo.rowTitle)
                        .foregroundStyle(Palette.text).accessibilityAddTraits(.isHeader)
                        .testMark("agent-held-title", AgentControlText.heldTitle(held.count))
                }
                ForEach(held.prefix(Self.lines)) { line($0) }
                if held.count > Self.lines {
                    quiet(AgentControlText.andMore(held.count - Self.lines), mark: "agent-held-more")
                }
                if model.damaged { quiet(AgentControlText.damaged, mark: "agent-held-damaged") }
                if !cuts.isEmpty {
                    Text(verbatim: AgentControlText.cutTitle(cuts.count)).font(Typo.rowTitle)
                        .foregroundStyle(Palette.text).accessibilityAddTraits(.isHeader)
                        .testMark("agent-cut-title", AgentControlText.cutTitle(cuts.count))
                }
                ForEach(cuts.prefix(Self.lines)) { cutLine($0) }
                if cuts.count > Self.lines {
                    quiet(AgentControlText.andMore(cuts.count - Self.lines), mark: "agent-cut-more")
                }
                if let notice { AgentControlResult(model: model, key: notice, mark: "agent-held-result") }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            .padding(.horizontal, Gap.m).padding(.vertical, Gap.sm)
            .tile()
            .recordFrame("agent-held-strip")
        }
    }

    private func line(_ h: AgentControlHeld) -> some View {
        let title = h.title.isEmpty ? h.agent : h.title
        let since = h.since.map { AgentControlText.since($0) } ?? ""
        let acting = model.running[h.key]
        return HStack(spacing: Gap.s) {
            VStack(alignment: .leading, spacing: 0) {
                AgentLogCardView.agentText(title).font(Typo.body).foregroundStyle(Palette.text).lineLimit(1)
                Text(verbatim: [h.agent, since].filter { !$0.isEmpty }.joined(separator: " · "))
                    .font(Typo.caption).foregroundStyle(Palette.secondary).lineLimit(1)
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            .testMark("agent-held-line:\(h.key.session)", "\(title), \(since)")
            if let acting {
                AgentSmallSpinner()
                Text(verbatim: AgentControlText.progress(acting)).font(Typo.caption).foregroundStyle(Palette.secondary)
            }
            Button(AgentControlText.resume) { Task { await model.resume(h.key, from: .strip) } }
                .buttonStyle(PillButtonStyle(prominent: false)).fixedSize()
                .disabled(acting != nil)
                .accessibilityLabel(Text(verbatim: "\(AgentControlText.resume) \(title)"))
                .recordFrame("agent-held-continue:\(h.key.session)")
            Button(AgentControlText.show) {
                show(AgentLogSessionRef(agent: h.key.agent, session: h.key.session, parentSession: ""))
            }
            .buttonStyle(ChipButtonStyle()).fixedSize()
            .accessibilityLabel(Text(verbatim: "\(AgentControlText.show) \(title)"))
            .recordFrame("agent-held-show:\(h.key.session)")
        }
    }

    private func cutLine(_ c: AgentControlCut) -> some View {
        let title = c.title.isEmpty ? c.agent : c.title
        let since = c.since.map { AgentControlText.since($0) } ?? ""
        let acting = model.running[c.key]
        return HStack(spacing: Gap.s) {
            VStack(alignment: .leading, spacing: 0) {
                AgentLogCardView.agentText(title).font(Typo.body).foregroundStyle(Palette.text).lineLimit(1)
                Text(verbatim: [c.agent, since].filter { !$0.isEmpty }.joined(separator: " · "))
                    .font(Typo.caption).foregroundStyle(Palette.secondary).lineLimit(1)
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            .testMark("agent-cut-line:\(c.key.session)", "\(title), \(since)")
            if let acting {
                AgentSmallSpinner()
                Text(verbatim: AgentControlText.progress(acting)).font(Typo.caption).foregroundStyle(Palette.secondary)
            }
            Button(AgentControlText.giveBack) { Task { await model.uncut(c.key, from: .strip) } }
                .buttonStyle(PillButtonStyle(prominent: false)).fixedSize()
                .disabled(acting != nil)
                .accessibilityLabel(Text(verbatim: "\(AgentControlText.giveBack) \(title)"))
                .recordFrame("agent-cut-give-back:\(c.key.session)")
            Button(AgentControlText.show) {
                show(AgentLogSessionRef(agent: c.key.agent, session: c.key.session, parentSession: ""))
            }
            .buttonStyle(ChipButtonStyle()).fixedSize()
            .accessibilityLabel(Text(verbatim: "\(AgentControlText.show) \(title)"))
            .recordFrame("agent-cut-show:\(c.key.session)")
        }
    }

    private func quiet(_ text: String, mark: String) -> some View {
        Text(verbatim: text).font(Typo.caption).foregroundStyle(Palette.secondary).testMark(mark, text)
    }
}

/// The question before Stop. Cancel is the default: Return never stops.
struct AgentStopDialog: View {
    let model: AgentControlModel
    let question: AgentStopQuestion

    var body: some View {
        let text = AgentControlText.stopQuestion(agent: question.agent, count: question.count)
        DialogOverlay(width: 460) {
            VStack(alignment: .leading, spacing: Gap.m) {
                Text(verbatim: AgentControlText.stopTitle).font(Typo.dialogTitle).foregroundStyle(Palette.text)
                    .accessibilityAddTraits(.isHeader)
                Text(verbatim: text).font(Typo.body).foregroundStyle(Palette.text)
                    .fixedSize(horizontal: false, vertical: true)
                    .testMark("agent-stop-question", text)
                DialogButtons {
                    Button(AgentControlText.cancel) { model.cancelStop() }
                        .buttonStyle(PillButtonStyle(prominent: false)).keyboardShortcut(.cancelAction)
                        .dialogFirstFocus()
                        .recordFrame("agent-stop-cancel")
                        .background {
                            Button("") { model.cancelStop() }.keyboardShortcut(.defaultAction)
                                .opacity(0).accessibilityHidden(true).allowsHitTesting(false)
                        }
                } main: {
                    HStack(spacing: Gap.s) {
                        if question.offersPause {
                            Button(AgentControlText.pauseInstead) { Task { await model.pauseInstead() } }
                                .buttonStyle(PillButtonStyle(prominent: false))
                                .recordFrame("agent-stop-pause")
                        }
                        Button(AgentControlText.stopButton) { Task { await model.confirmStop() } }
                            .buttonStyle(DestructiveButtonStyle())
                            .recordFrame("agent-stop-confirm")
                    }
                }
            }
        }
    }
}

/// The programs of the last answer. The only place that shows a process number.
struct AgentControlDetailsDialog: View {
    let model: AgentControlModel
    let key: AgentControlKey

    var body: some View {
        let list = model.answers[key]?.details ?? []
        DialogOverlay(width: 460, edgeMargin: Gap.xl) {
            VStack(alignment: .leading, spacing: Gap.m) {
                Text(verbatim: AgentControlText.detailsTitle).font(Typo.dialogTitle).foregroundStyle(Palette.text)
                    .accessibilityAddTraits(.isHeader)
                Scroller {
                    LazyVStack(alignment: .leading, spacing: Gap.xs) {
                        ForEach(Array(list.enumerated()), id: \.offset) { i, p in
                            HStack(spacing: Gap.s) {
                                AgentLogCardView.agentText(p.name).lineLimit(1).truncationMode(.middle)
                                    .frame(maxWidth: .infinity, alignment: .leading)
                                Text(verbatim: "\(p.pid)").monospacedDigit().foregroundStyle(Palette.secondary)
                                Text(verbatim: p.word).foregroundStyle(Palette.secondary).lineLimit(1)
                            }
                            .font(Typo.caption).foregroundStyle(Palette.text)
                            .accessibilityElement(children: .combine)
                            .testMark("agent-detail:\(i)", "\(p.name), \(p.word)")
                        }
                    }
                }
                .frame(maxHeight: 240)
                DialogClose(title: AgentControlText.close, frame: "agent-details-close") { model.closeDetails() }
            }
        }
    }
}
