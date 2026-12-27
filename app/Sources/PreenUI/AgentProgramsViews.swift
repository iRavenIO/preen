import SwiftUI
import PreenKit

// The page Programs and Network of a session: the tree and the hosts `AgentProgramsModel` says, and the details of
// one program. Nothing here opens a file, signals a program or touches the disk, and every text is drawn verbatim.

struct AgentProgramsPage: View {
    let model: AgentSessionModel
    var searchFocused: Binding<Bool>

    /// From this width on the two lists stand side by side.
    static let sideBySide: CGFloat = 1100

    @State private var jump = AgentRunPage.Jump()
    @State private var focus = 0
    @State private var wide = true

    private var programs: AgentProgramsModel { model.programsPage }

    var body: some View {
        VStack(alignment: .leading, spacing: Gap.s) {
            switch programs.state {
            case .loading: note(AgentLogText.loading, nil)
            case .empty:
                note(AgentLogText.noPrograms, AgentNoteSymbol.programs)
                quietLines.frame(maxWidth: .infinity)
            case .failed(let message):
                note(message, AgentNoteSymbol.failed) {
                    Button(AgentLogText.tryAgain) { programs.load.retry() }
                        .buttonStyle(PillButtonStyle(prominent: false)).recordFrame("programs-retry")
                }
            case .ready: ready
            }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .top)
        .onAppear { model.programsSeen() }
        .onDisappear { model.programsHidden() }
        // The keyboard comes back to the tree when the details close.
        .onChange(of: programs.openedID) { _, id in
            if id == nil { focus += 1 }
            show()
        }
    }

    private func note(_ text: String, _ symbol: String?, @ViewBuilder button: () -> some View = { EmptyView() }) -> some View {
        AgentNote(text, symbol: symbol, mark: "programs-note", action: button)
    }

    private var quietLines: some View {
        VStack(alignment: .leading, spacing: 0) {
            ForEach(Array(programs.notes().enumerated()), id: \.offset) { n, line in
                Text(verbatim: line).font(Typo.caption).foregroundStyle(Palette.secondary)
                    .fixedSize(horizontal: false, vertical: true).testMark("programs-quiet:\(n)", line)
            }
        }
    }

    @ViewBuilder private var ready: some View {
        HStack(spacing: Gap.s) {
            SearchField(prompt: AgentLogText.searchPrograms,
                        text: Binding(get: { programs.filter.search }, set: { programs.setSearch($0) }),
                        focus: searchFocused)
                .frame(minWidth: 180, maxWidth: 260)
                .recordFrame("programs-search")
            AgentFilterChip(title: AgentLogText.runningOnly, on: programs.filter.running, name: "programs-running") {
                programs.toggleRunning()
            }
            AgentFilterChip(title: AgentLogText.notInTheLogOnly, on: programs.filter.unlogged, name: "programs-unlogged") {
                programs.toggleUnlogged()
            }
            if let host = programs.chosenHost { hostChip(host) }
            Spacer(minLength: 0)
        }
        quietLines
        GeometryReader { g in
            if g.size.width >= Self.sideBySide {
                HStack(alignment: .top, spacing: Gap.sm) {
                    // The room of the heading "Network", so that both cards start at one height.
                    VStack(alignment: .leading, spacing: Gap.xxs) {
                        Text(verbatim: AgentLogText.networkTitle).font(Typo.captionStrong).hidden().accessibilityHidden(true)
                        tree
                    }
                    network.frame(width: 430)
                }
            } else {
                VStack(spacing: Gap.s) {
                    tree
                    // The hosts take what they need, but never most of the page.
                    network.frame(height: min(CGFloat(max(1, programs.hosts.count)) * AgentStepRowView.height + 30,
                                              max(90, g.size.height * 0.36)), alignment: .top)
                }
            }
        }
    }

    private func hostChip(_ host: AgentLogHost) -> some View {
        let name = AgentLogText.hostName(host)
        return Button { programs.choose(host: nil) } label: {
            HStack(spacing: Gap.tight) {
                Text(verbatim: name).lineLimit(1).truncationMode(.middle)
                Image(systemName: "xmark").accessibilityHidden(true)
            }
        }
        .buttonStyle(ChipButtonStyle())
        .accessibilityLabel(Text(verbatim: "\(name). \(AgentLogText.removeHostFilter)"))
        .recordFrame("programs-host-clear")
        .testMark("programs-host", name)
    }

    @ViewBuilder private var tree: some View {
        let lines = programs.lines
        if lines.isEmpty {
            note(AgentLogText.noProgramsForFilter, AgentNoteSymbol.filter)
        } else {
            AgentLineList(total: lines.count, jump: jump, anchor: nil,
                          place: { id in lines.firstIndex { $0.id == id } }) { range in
                ForEach(lines[range.clamped(to: lines.indices)]) { line in
                    AgentProgramRowView(line: line, now: programs.readAt, selected: programs.selected == line.id,
                                        first: line.id == lines.first?.id, wide: wide,
                                        toggle: { focus += 1; programs.toggle(line.id) }) { open(line) }
                        .equatable()
                }
            } foot: {
            } over: { _ in
            }
            .background(KeyCatcher(focusToken: focus, onKey: key))
            .background(GeometryReader { g in
                Color.clear.onChange(of: g.size.width >= 760, initial: true) { _, is_ in wide = is_ }
            })
            .agentCard(lines: lines.count)
            .frame(minHeight: 90)
            .recordFrame("programs-list")
            .testMark("programs-lines", "\(lines.count)")
        }
    }

    private var network: some View {
        let hosts = programs.hosts
        return VStack(alignment: .leading, spacing: Gap.xxs) {
            Text(AgentLogText.networkTitle).font(Typo.captionStrong).foregroundStyle(Palette.text)
                .accessibilityAddTraits(.isHeader)
            if hosts.isEmpty {
                Text(AgentLogText.noHosts).font(Typo.caption).foregroundStyle(Palette.secondary)
                    .testMark("programs-no-hosts", AgentLogText.noHosts)
                Spacer(minLength: 0)
            } else {
                AgentLineList(total: hosts.count, jump: AgentRunPage.Jump(), anchor: nil, place: { _ in nil }) { range in
                    let part = range.clamped(to: hosts.indices)
                    ForEach(Array(zip(part, hosts[part])), id: \.0) { at, host in
                        let key = AgentHostKey(host)
                        AgentHostRowView(host: host, selected: programs.filter.host == key, first: at == 0) {
                            programs.choose(host: key)
                        }
                    }
                } foot: {
                } over: { _ in
                }
                .agentCard(lines: hosts.count)
                .recordFrame("programs-hosts")
            }
        }
    }

    private func open(_ line: AgentProgramLine) {
        focus += 1
        if line.isGroup { programs.toggle(line.id) } else { programs.open(line.id) }
    }

    private func show() {
        if let id = programs.selected { jump = AgentRunPage.Jump(id: id, count: jump.count + 1) }
    }

    private func key(_ key: AgentKey) {
        switch key {
        case .up: programs.key(.up)
        case .down: programs.key(.down)
        case .left: programs.key(.left)
        case .right: programs.key(.right)
        case .enter:
            if let line = programs.selectedLine { open(line) }
            return
        }
        show()
    }
}

/// A program, or equal programs, on one line.
struct AgentProgramRowView: View, Equatable {
    nonisolated static func == (a: Self, b: Self) -> Bool {
        a.line == b.line && a.selected == b.selected && a.now == b.now && a.first == b.first && a.wide == b.wide
    }

    /// A program its agent did not write down is worth knowing, not a fault: the word stays calm.
    static let noteColour = Palette.secondary

    let line: AgentProgramLine
    let now: Date
    let selected: Bool
    /// The edge of the card is the line above the first one.
    var first = false
    /// A narrow list leaves out the time.
    var wide = true
    let toggle: () -> Void
    let action: () -> Void
    @State private var hover = false

    private var p: AgentLogProgram { line.program }

    private var spoken: String {
        var words: [String]
        if case .group(_, let count, let unlogged) = line.kind {
            words = [AgentLogText.timesOver(AgentLogText.programName(p), count),
                     unlogged > 0 ? AgentLogText.notInLogCount(unlogged) : ""]
        } else {
            words = [AgentLogText.programVoice(p, now: now)]
        }
        words.append("level \(line.depth + 1)")
        if let open = line.open { words.append(open ? "open" : "closed") }
        return words.filter { !$0.isEmpty }.joined(separator: ", ")
    }

    var body: some View {
        HStack(spacing: Gap.xs) {
            disclosure.frame(width: 14)
            Button(action: action) {
                HStack(spacing: Gap.s) {
                    if case .group(_, let count, let unlogged) = line.kind {
                        name(AgentLogText.timesOver(AgentLogText.programName(p), count))
                        Spacer(minLength: Gap.s)
                        if unlogged > 0 { note(AgentLogText.notInLogCount(unlogged)) }
                    } else {
                        name(AgentLogText.programName(p))
                        Text(verbatim: AgentLogText.programCommand(p)).font(Typo.caption)
                            .foregroundStyle(Palette.secondary).lineLimit(1).truncationMode(.middle)
                        Spacer(minLength: Gap.s)
                        facts.layoutPriority(2)
                    }
                }
                .frame(height: AgentStepRowView.height)
                .contentShape(Rectangle())
            }
            .buttonStyle(PressableStyle())
            .accessibilityElement(children: .ignore)
            .accessibilityLabel(Text(verbatim: spoken))
            .accessibilityAddTraits(selected ? [.isButton, .isSelected] : .isButton)
            .accessibilityAction { action() }
        }
        .padding(.leading, Gap.xs + CGFloat(min(line.depth, 10)) * Gap.m).padding(.trailing, Gap.xs)
        .background(RoundedRectangle(cornerRadius: Radius.status).fill(selected ? Palette.chosen : hover ? Palette.rowHover : .clear))
        .overlay(alignment: .top) { if !first { Palette.hairline.frame(height: 1) } }
        .onHover { hover = $0 }
        .recordFrame("program:\(line.id)")
        .testMark("program:\(line.id)", spoken)
        .testMark("program-selected:\(line.id)", selected ? "yes" : "no")
    }

    private func name(_ text: String) -> some View {
        Text(verbatim: text).font(Typo.body).foregroundStyle(Palette.text).lineLimit(1).fixedSize()
    }

    private func note(_ text: String) -> some View {
        Text(verbatim: text).font(Typo.caption).foregroundStyle(Self.noteColour).lineLimit(1).fixedSize()
    }

    private var facts: some View {
        HStack(spacing: Gap.s) {
            if p.unlogged { note(AgentLogText.notInAgentsLog) }
            if !p.shared.isEmpty { note(AgentLogText.sharedSession) }
            // Columns of one width, so that the values stand under each other.
            Group {
                Text(verbatim: p.hosts.isEmpty ? "" : AgentLogText.hostCount(p.hosts.count + p.moreHosts))
                    .frame(width: 64, alignment: .trailing)
                if wide { Text(verbatim: AgentLogText.programStarted(p)).frame(width: 112, alignment: .trailing) }
                Text(verbatim: AgentLogText.programDuration(p, now: now)).frame(width: 64, alignment: .trailing)
                Text(verbatim: AgentLogText.programState(p)).foregroundStyle(p.running ? Palette.text : Palette.secondary)
                    .frame(width: 80, alignment: .leading)
            }
            .font(Typo.caption.monospacedDigit()).foregroundStyle(Palette.secondary).lineLimit(1)
        }
    }

    @ViewBuilder private var disclosure: some View {
        if let open = line.open {
            Button(action: toggle) {
                Image(systemName: open ? "chevron.down" : "chevron.right").font(Typo.small)
                    .foregroundStyle(Palette.secondary)
                    .frame(width: 14, height: AgentStepRowView.height).contentShape(Rectangle())
            }
            .buttonStyle(PressableStyle())
            .accessibilityLabel(Text(verbatim: open ? "Close" : "Open"))
            .recordFrame("program-open:\(line.id)")
        } else {
            Color.clear.frame(height: 1)
        }
    }
}

/// A host on one line.
struct AgentHostRowView: View {
    let host: AgentLogHost
    let selected: Bool
    var first = false
    let action: () -> Void
    @State private var hover = false

    var body: some View {
        let key = AgentHostKey(host).id
        let spoken = AgentLogText.hostVoice(host)
        Button(action: action) {
            HStack(spacing: Gap.s) {
                Text(verbatim: AgentLogText.hostName(host)).font(Typo.body).foregroundStyle(Palette.text)
                    .lineLimit(1).truncationMode(.middle)
                Spacer(minLength: Gap.xs)
                // Fixed least widths, so that the numbers stand in columns.
                Group {
                    Text(verbatim: AgentLogText.hostPort(host)).frame(minWidth: 62, alignment: .trailing)
                    Text(verbatim: AgentLogText.programCount(host.programs)).frame(minWidth: 68, alignment: .trailing)
                    Text(verbatim: AgentLogText.times(host.first, host.last)).frame(minWidth: 84, alignment: .trailing)
                }
                .font(Typo.caption.monospacedDigit()).foregroundStyle(Palette.secondary).lineLimit(1).fixedSize()
            }
            .padding(.horizontal, Gap.xs)
            .frame(height: AgentStepRowView.height)
            .background(RoundedRectangle(cornerRadius: Radius.status).fill(selected ? Palette.chosen : hover ? Palette.rowHover : .clear))
            .overlay(alignment: .top) { if !first { Palette.hairline.frame(height: 1) } }
            .contentShape(Rectangle())
        }
        .buttonStyle(PressableStyle())
        .onHover { hover = $0 }
        .help(Text(verbatim: AgentLogText.line(host.address, limit: 120)))
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(Text(verbatim: spoken))
        .accessibilityAddTraits(selected ? [.isButton, .isSelected] : .isButton)
        .accessibilityAction { action() }
        .recordFrame("host:\(key)")
        .testMark("host:\(key)", spoken)
    }
}

/// The details of one program.
struct AgentProgramSheet: View {
    let model: AgentProgramsModel
    let showInTimeline: (AgentLogProgram) -> Void
    @Environment(\.agentCopy) private var copy

    var body: some View {
        GeometryReader { g in
            DialogOverlay(width: min(640, g.size.width - 2 * Gap.l), edgeMargin: Gap.xl) {
                VStack(alignment: .leading, spacing: Gap.m) {
                    if let p = model.opened {
                        header(p)
                        Scroller {
                            VStack(alignment: .leading, spacing: Gap.sm) { details(p) }
                                .frame(maxWidth: .infinity, alignment: .leading)
                        }
                    }
                }
            }
        }
    }

    private func header(_ p: AgentLogProgram) -> some View {
        HStack(alignment: .top, spacing: Gap.s) {
            VStack(alignment: .leading, spacing: Gap.xxs) {
                Text(verbatim: AgentLogText.programName(p)).font(Typo.dialogTitle).foregroundStyle(Palette.text)
                    .lineLimit(1).truncationMode(.middle).accessibilityAddTraits(.isHeader)
                    .testMark("program-sheet", AgentLogText.programName(p))
                if let start = p.start {
                    Text(verbatim: AgentLogText.moment(start)).font(Typo.caption.monospacedDigit())
                        .foregroundStyle(Palette.secondary).lineLimit(1)
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            AgentStepArrow(symbol: "chevron.left", words: AgentLogText.previousStep, frame: "sheet-previous", key: .leftArrow) {
                model.openPrevious()
            }
            .disabled(!model.hasPrevious)
            AgentStepArrow(symbol: "chevron.right", words: AgentLogText.nextStep, frame: "sheet-next", key: .rightArrow) {
                model.openNext()
            }
            .disabled(!model.hasNext)
            if !p.action.isEmpty {
                Button(AgentLogText.showInTimeline) { showInTimeline(p) }
                    .fixedSize().recordFrame("sheet-timeline")
            }
            Button(AgentLogText.close) { model.closeDetails() }
                .keyboardShortcut(.cancelAction)
                .dialogFirstFocus()
                .recordFrame("sheet-close")
        }
        .buttonStyle(ChipButtonStyle())
    }

    private func pairs(_ p: AgentLogProgram) -> [(String, String)] {
        [("Start", p.start.map { AgentLogText.moment($0) } ?? ""),
         ("End", p.running ? "" : p.endUnknown ? AgentLogText.endNotSeen : p.end.map { AgentLogText.moment($0) } ?? ""),
         ("State", p.running ? AgentLogText.running : p.endUnknown ? "" : AgentLogText.programEnd(p)),
         (AgentLogText.pidTitle, "\(p.pid)")].filter { !$0.1.isEmpty }
    }

    @ViewBuilder private func details(_ p: AgentLogProgram) -> some View {
        Grid(alignment: .topLeading, horizontalSpacing: Gap.m, verticalSpacing: Gap.xxs) {
            ForEach(pairs(p), id: \.0) { name, value in
                GridRow {
                    Text(verbatim: name).foregroundStyle(Palette.secondary)
                    Text(verbatim: value).foregroundStyle(Palette.text).textSelection(.enabled)
                        .testMark("program-fact:\(name)", value)
                }
            }
            if let parent = model.openedParent {
                GridRow {
                    Text(verbatim: AgentLogText.startedBy).foregroundStyle(Palette.secondary)
                    Button { model.openParent() } label: { Text(verbatim: AgentLogText.programName(parent)) }
                        .buttonStyle(ChipButtonStyle())
                        .recordFrame("program-parent")
                }
            }
        }
        .font(Typo.caption)
        if p.unlogged { quiet(AgentLogText.notInAgentsLog) }
        if !p.shared.isEmpty { quiet(AgentLogText.sharedSession) }
        text(AgentLogText.pathTitle, p.path, mark: "path")
        if !p.folder.isEmpty { text(AgentLogText.folderTitle, p.folder, mark: "folder") }
        if !p.args.isEmpty { text(AgentLogText.argumentsTitle, p.args, mark: "args") }
        if p.cut { quiet(AgentLogText.argumentsCut) }
        if p.masked { quiet(AgentLogText.masked) }
        if !p.hosts.isEmpty { hosts(p) }
    }

    private func quiet(_ text: String) -> some View {
        Text(verbatim: text).font(Typo.caption).foregroundStyle(AgentProgramRowView.noteColour)
            .fixedSize(horizontal: false, vertical: true)
    }

    private func title(_ text: String) -> some View {
        Text(verbatim: text).font(Typo.captionStrong).foregroundStyle(Palette.secondary)
    }

    @ViewBuilder private func text(_ name: String, _ value: String, mark: String) -> some View {
        HStack {
            title(name)
            Spacer()
            Button(AgentLogText.copy) { copy(AgentLogText.block(value)) }
                .buttonStyle(ChipButtonStyle())
                .recordFrame("sheet-copy:\(mark)")
        }
        AgentLongText(text: value, mark: mark)
            .padding(Gap.s).frame(maxWidth: .infinity, alignment: .leading)
            .background(RoundedRectangle(cornerRadius: Radius.small, style: .continuous).fill(Palette.well))
    }

    @ViewBuilder private func hosts(_ p: AgentLogProgram) -> some View {
        title(AgentLogText.hostsTitle)
        VStack(alignment: .leading, spacing: Gap.xxs) {
            ForEach(Array(p.hosts.enumerated()), id: \.offset) { n, h in
                let words = [AgentLogText.hostName(h), AgentLogText.hostPort(h), AgentLogText.times(h.first, h.last)]
                    .filter { !$0.isEmpty }.joined(separator: " · ")
                Text(verbatim: words).font(Typo.caption.monospacedDigit()).foregroundStyle(Palette.text)
                    .textSelection(.enabled).testMark("program-host:\(n)", words)
            }
            if p.moreHosts > 0 { quiet(AgentLogText.moreHosts(p.moreHosts)) }
        }
    }
}
