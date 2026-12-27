import SwiftUI
import PreenKit

// The sheet "Hold files of this session" over what `AgentHoldModel` says. Nothing here touches the disk, and every
// name is drawn verbatim.

struct AgentHoldDialog: View {
    let model: AgentHoldModel

    @State private var searchFocused = false

    var body: some View {
        if model.confirming {
            DialogOverlay(width: 460) { question }
        } else if let result = model.result {
            DialogOverlay(width: 520) { done(result) }
        } else {
            DialogOverlay(width: 640, edgeMargin: Gap.xl) { sheet }
        }
    }

    private func heading(_ text: String) -> some View {
        Text(verbatim: text).font(Typo.dialogTitle).foregroundStyle(Palette.text)
            .fixedSize(horizontal: false, vertical: true)
            .accessibilityAddTraits(.isHeader)
            .testMark("agent-hold-title", text)
    }

    private func quiet(_ text: String, mark: String, lines: Int? = nil) -> some View {
        Text(verbatim: text).font(Typo.caption).foregroundStyle(Palette.secondary)
            .lineLimit(lines).fixedSize(horizontal: false, vertical: true)
            .testMark(mark, text)
    }

    private func wait(_ text: String) -> some View {
        HStack(spacing: Gap.s) {
            AgentSmallSpinner()
            quiet(text, mark: "agent-hold-wait")
        }
    }

    @ViewBuilder private var running: some View {
        if model.offersPause {
            HStack(spacing: Gap.s) {
                quiet(AgentHoldText.running, mark: "agent-hold-running")
                Spacer(minLength: Gap.s)
                Button(AgentHoldText.pauseFirst) { Task { await model.pauseFirst() } }
                    .buttonStyle(ChipButtonStyle()).fixedSize().disabled(model.pausing)
                    .recordFrame("agent-hold-pause")
            }
            if let line = model.pauseLine { quiet(line, mark: "agent-hold-pause-line") }
        }
    }

    // MARK: The list

    private var sheet: some View {
        let whose = [model.agent, model.sessionTitle].filter { !$0.isEmpty }.joined(separator: " \u{00B7} ")
        return VStack(alignment: .leading, spacing: Gap.s) {
            heading(AgentHoldText.title)
            quiet(whose, mark: "agent-hold-session", lines: 1)
            if model.reading && !model.loaded {
                wait(AgentHoldText.loading)
            } else if let failure = model.failure {
                quiet(failure, mark: "agent-hold-failure")
                Button(AgentHoldText.tryAgain) { Task { await model.readAgain() } }
                    .buttonStyle(ChipButtonStyle()).recordFrame("agent-hold-retry")
            } else if model.loaded {
                running
                if let note = model.note { quiet(note, mark: "agent-hold-note") }
                if model.holdable == 0 { quiet(AgentHoldText.nothing, mark: "agent-hold-nothing") }
                if model.cut { quiet(AgentHoldText.cut, mark: "agent-hold-cut") }
                controls
                if model.rows.isEmpty {
                    if !model.search.isEmpty { quiet(AgentHoldText.noMatch, mark: "agent-hold-no-match") }
                } else {
                    list
                }
            }
            if model.moving { wait(AgentHoldText.moving) }
            buttons
        }
    }

    @ViewBuilder private var controls: some View {
        HStack(spacing: Gap.s) {
            SearchField(prompt: AgentHoldText.search,
                        text: Binding(get: { model.search }, set: { model.setSearch($0) }), focus: $searchFocused,
                        onEscape: { model.close() })
                .frame(minWidth: 160, maxWidth: 260)
                .recordFrame("agent-hold-search")
            if model.holdable > 0 {
                Button(AgentHoldText.tickAll) { model.tickAllMade() }
                    .buttonStyle(ChipButtonStyle()).fixedSize().disabled(model.moving)
                    .recordFrame("agent-hold-all")
            }
            Spacer(minLength: Gap.s)
            if model.holdable > 0 {
                quiet(AgentHoldText.ticked(model.ticks.count, of: model.holdable), mark: "agent-hold-count", lines: 1)
                    .fixedSize()
            }
        }
    }

    private var list: some View {
        let rows = model.rows
        return AgentLineList(total: rows.count, jump: AgentRunPage.Jump(), anchor: nil,
                             place: { id in rows.firstIndex { $0.id == id } }) { range in
            ForEach(rows[range.clamped(to: rows.indices)]) { row in
                AgentHoldRowView(row: row, ticked: model.ticks.contains(row.id), moving: model.moving,
                                 tick: { model.toggle(row.id) }, openGroup: { model.toggleNotHeld() })
            }
        } foot: {
        } over: { _ in
        }
        // A quiet ground: the dialog is the card.
        .background(RoundedRectangle(cornerRadius: Radius.small, style: .continuous).fill(Palette.well))
        .frame(minHeight: 90, maxHeight: max(90, min(380, CGFloat(rows.count) * AgentStepRowView.height + 2 * Gap.xs + 1)))
        .testMark("agent-hold-lines", "\(rows.count)")
        .recordFrame("agent-hold-list")
    }

    private var buttons: some View {
        DialogButtons {
            Button(AgentHoldText.close) { model.close() }
                .buttonStyle(PillButtonStyle(prominent: false))
                .keyboardShortcut(searchFocused ? nil : KeyboardShortcut.cancelAction)
                .dialogFirstFocus()
                .recordFrame("agent-hold-close")
        } main: {
            if model.loaded && model.holdable > 0 {
                let words = AgentHoldText.holdSized(model.ticks.count, size: model.tickedSize)
                Button { model.ask() } label: { Text(verbatim: words) }
                    .buttonStyle(PillButtonStyle()).disabled(!model.canHold)
                    .testMark("agent-hold-button", words)
                    .recordFrame("agent-hold-hold")
            }
        }
    }

    // MARK: The question and the result

    private var question: some View {
        let n = model.ticks.count
        return VStack(alignment: .leading, spacing: Gap.m) {
            heading(AgentHoldText.question(n))
            Text(verbatim: AgentHoldText.questionBody(n, size: model.tickedSize))
                .font(Typo.body).foregroundStyle(Palette.text).fixedSize(horizontal: false, vertical: true)
                .testMark("agent-hold-question", AgentHoldText.questionBody(n, size: model.tickedSize))
            running
            DialogButtons {
                // Cancel is the default: Return never moves a file.
                Button(AgentHoldText.cancel) { model.cancel() }
                    .buttonStyle(PillButtonStyle(prominent: false)).keyboardShortcut(.cancelAction)
                    .dialogFirstFocus()
                    .recordFrame("agent-hold-cancel")
            } main: {
                Button { Task { await model.hold() } } label: { Text(verbatim: AgentHoldText.hold(n)) }
                    .buttonStyle(PillButtonStyle())
                    .recordFrame("agent-hold-confirm")
            }
        }
    }

    private func done(_ result: AgentHoldSummary) -> some View {
        VStack(alignment: .leading, spacing: Gap.m) {
            heading(AgentHoldText.title)
            Text(verbatim: result.headline).font(Typo.body).foregroundStyle(Palette.text)
                .fixedSize(horizontal: false, vertical: true)
                .testMark("agent-hold-result", result.headline)
            if result.loaded { quiet(AgentHoldText.loaded, mark: "agent-hold-loaded") }
            if !result.failed.isEmpty {
                quiet(AgentHoldText.notMoved(result.failed.count), mark: "agent-hold-failed-head")
                Scroller {
                    LazyVStack(alignment: .leading, spacing: Gap.xs) {
                        ForEach(Array(result.failed.enumerated()), id: \.offset) { i, line in
                            quiet(line, mark: "agent-hold-failed-\(i)", lines: 2)
                        }
                    }
                    .frame(maxWidth: .infinity, alignment: .leading)
                }
                .frame(height: min(160, CGFloat(result.failed.count) * 36))
            }
            running
            DialogClose(title: AgentHoldText.done, frame: "agent-hold-done") { model.close() }
        }
    }
}

/// The head of a group or one file, both of one height.
struct AgentHoldRowView: View {
    let row: AgentHoldRow
    let ticked: Bool
    let moving: Bool
    let tick: () -> Void
    let openGroup: () -> Void

    var body: some View {
        Group {
            switch row.kind {
            case .group(let open): head(open)
            case .file: file
            }
        }
        .frame(height: AgentStepRowView.height)
    }

    @ViewBuilder private func head(_ open: Bool) -> some View {
        let words = HStack(spacing: Gap.s) {
            if row.group == .notHeld {
                Image(systemName: open ? "chevron.down" : "chevron.right").font(Typo.small)
                    .foregroundStyle(Palette.secondary).frame(width: TickBox.target)
            }
            Text(verbatim: row.name).font(Typo.captionStrong).foregroundStyle(Palette.text).fixedSize()
            Text(verbatim: row.folder).font(Typo.caption).foregroundStyle(Palette.secondary)
                .lineLimit(1).truncationMode(.tail)
            Spacer(minLength: 0)
        }
        .contentShape(Rectangle())
        let spoken = [row.name, row.folder].filter { !$0.isEmpty }.joined(separator: ". ")
        if row.group == .notHeld {
            Button(action: openGroup) { words }.buttonStyle(PressableStyle())
                .accessibilityElement(children: .ignore)
                .accessibilityLabel(Text(verbatim: "\(spoken), \(open ? "open" : "closed")"))
                .accessibilityAddTraits([.isButton, .isHeader])
                .accessibilityAction { openGroup() }
                .testMark("agent-hold-group-\(row.group.rawValue)", spoken)
                .recordFrame("agent-hold-group-\(row.group.rawValue)")
        } else {
            words.accessibilityElement(children: .ignore)
                .accessibilityLabel(Text(verbatim: spoken))
                .accessibilityAddTraits(.isHeader)
                .testMark("agent-hold-group-\(row.group.rawValue)", spoken)
        }
    }

    private var file: some View {
        let tail = [row.why, row.type, row.size].filter { !$0.isEmpty }
        let spoken = ([row.name, row.folder] + tail + (row.can ? [ticked ? "ticked" : "not ticked"] : []))
            .joined(separator: ", ")
        let line = HStack(spacing: Gap.s) {
            Group {
                if row.can { TickBox(state: ticked ? .on : .off, enabled: !moving) } else { Color.clear }
            }
            .frame(width: TickBox.target, height: TickBox.target)
            AgentLogCardView.agentText(row.name).font(Typo.body).foregroundStyle(Palette.text)
                .lineLimit(1).truncationMode(.middle).layoutPriority(1)
            AgentLogCardView.agentText(row.folder).font(Typo.caption).foregroundStyle(Palette.secondary)
                .lineLimit(1).truncationMode(.middle)
            Spacer(minLength: Gap.s)
            Text(verbatim: tail.joined(separator: " \u{00B7} ")).font(Typo.caption.monospacedDigit())
                .foregroundStyle(Palette.secondary).lineLimit(1).fixedSize()
        }
        .overlay(alignment: .top) { Palette.hairline.frame(height: 1) }
        .contentShape(Rectangle())
        return Group {
            if row.can {
                Button(action: tick) { line }.buttonStyle(PressableStyle()).disabled(moving)
            } else {
                line
            }
        }
        .help(Text(verbatim: "\(row.folder)/\(row.name)"))
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(Text(verbatim: spoken))
        .accessibilityAddTraits(row.can ? (ticked ? [.isButton, .isSelected] : .isButton) : [])
        .accessibilityAction { if row.can { tick() } }
        .recordFrame("agent-hold-file:\(row.id)")
        .testMark("agent-hold-file:\(row.id)", spoken)
    }
}
