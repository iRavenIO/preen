import SwiftUI
import PreenKit

// The page Files of a session: the tree `AgentFilesModel` says. Nothing here touches the disk, and every name is
// drawn verbatim.

struct AgentFilesPage: View {
    let model: AgentSessionModel
    var searchFocused: Binding<Bool>

    @State private var jump = AgentRunPage.Jump()
    @State private var focus = 0
    @State private var wide = true

    private var files: AgentFilesModel { model.filesPage }

    var body: some View {
        VStack(alignment: .leading, spacing: Gap.s) {
            switch files.state {
            case .loading: note(AgentLogText.loading, nil)
            case .empty:
                note(model.span == nil ? AgentLogText.noFiles : AgentLogText.noFilesInSpan, AgentNoteSymbol.files)
            case .failed(let message):
                note(message, AgentNoteSymbol.failed) {
                    Button(AgentLogText.tryAgain) { files.load.retry() }
                        .buttonStyle(PillButtonStyle(prominent: false)).recordFrame("files-retry")
                }
            case .ready: ready
            }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .top)
        .onAppear { model.filesSeen() }
        .onDisappear { model.filesHidden() }
    }

    private func note(_ text: String, _ symbol: String?, @ViewBuilder button: () -> some View = { EmptyView() }) -> some View {
        AgentNote(text, symbol: symbol, mark: "files-note", action: button)
    }

    @ViewBuilder private var ready: some View {
        HStack(spacing: Gap.s) {
            SearchField(prompt: AgentLogText.searchFiles,
                        text: Binding(get: { files.search }, set: { files.setSearch($0) }), focus: searchFocused)
                .frame(minWidth: 180, maxWidth: 260)
                .recordFrame("files-search")
            AgentFilterChip(title: AgentLogText.changedOnly, on: files.changedOnly, name: "files-changed") {
                files.setChangedOnly(!files.changedOnly)
            }
            if files.hasNotInLog {
                AgentFilterChip(title: AgentLogText.notInTheLogOnly, on: files.notInLogOnly, name: "files-unlogged") {
                    files.setNotInLogOnly(!files.notInLogOnly)
                }
            }
            Spacer(minLength: 0)
            if let ref = model.ref {
                Button(AgentHoldText.open) { Task { await model.hold.open(AgentControlKey(ref)) } }
                    .buttonStyle(ChipButtonStyle()).fixedSize()
                    .recordFrame("agent-hold-open")
            }
        }
        ForEach(files.notes, id: \.self) { line in
            Text(verbatim: line).font(Typo.caption).foregroundStyle(Palette.secondary)
                .fixedSize(horizontal: false, vertical: true).testMark("files-quiet", line)
        }
        if files.lines.isEmpty {
            note(AgentLogText.noFilesForFilter, AgentNoteSymbol.filter)
        } else {
            list
        }
    }

    private var list: some View {
        let lines = files.lines
        return AgentLineList(total: lines.count, jump: jump, anchor: nil,
                             place: { id in lines.firstIndex { $0.id == id } }) { range in
            ForEach(lines[range.clamped(to: lines.indices)]) { line in
                AgentFileRowView(line: line, selected: files.selected == line.id, first: line.id == lines.first?.id, wide: wide) { open(line) }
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
        .recordFrame("files-list")
        .testMark("files-lines", "\(lines.count)")
    }

    private func open(_ line: AgentFileLine) {
        focus += 1
        switch line.kind {
        case .folder: files.toggle(line.id)
        case .file:
            files.select(line.id)
            Task { await model.showFile(line) }
        case .counted: files.select(line.id)
        case .group: break
        }
    }

    private func key(_ key: AgentKey) {
        switch key {
        case .up: files.key(.up)
        case .down: files.key(.down)
        case .left: files.key(.left)
        case .right: files.key(.right)
        case .enter:
            if let line = files.selectedLine { open(line) }
            return
        }
        if let id = files.selected { jump = AgentRunPage.Jump(id: id, count: jump.count + 1) }
    }
}

/// A folder or a file on one line.
struct AgentFileRowView: View, Equatable {
    /// A key moves the selection over a long tree; only the two lines it touches are drawn again.
    nonisolated static func == (a: Self, b: Self) -> Bool {
        a.line == b.line && a.selected == b.selected && a.first == b.first && a.wide == b.wide
    }

    let line: AgentFileLine
    let selected: Bool
    /// The edge of the card is the line above the first one.
    var first = false
    /// A narrow list leaves out the time.
    var wide = true
    let action: () -> Void
    @State private var hover = false

    var body: some View {
        if line.kind == .group {
            Text(verbatim: line.name).font(Typo.captionStrong).foregroundStyle(Palette.secondary)
                .padding(.horizontal, Gap.xs)
                .frame(maxWidth: .infinity, alignment: .leading)
                .frame(height: AgentStepRowView.height)
                .accessibilityAddTraits(.isHeader)
                .testMark("file:\(line.id)", line.name)
        } else {
            row
        }
    }

    private var row: some View {
        let sums = line.sums
        let name = line.shownName
        let failed = sums.failed > 0 ? AgentLogText.failedCount(sums.failed) : ""
        let words = [sums.counts, sums.lines, sums.times(), failed].filter { !$0.isEmpty }.joined(separator: ", ")
        let spoken = [name, kindWord, line.note, words, sums.marked > 0 ? AgentLogText.needLook(sums.marked) : "",
                      sums.high > 0 ? AgentLogText.high(sums.high) : ""].filter { !$0.isEmpty }.joined(separator: ", ")
        return Button(action: action) {
            HStack(spacing: Gap.s) {
                marker.frame(width: 16)
                AgentLogCardView.agentText(name).font(Typo.body).foregroundStyle(Palette.text)
                    .lineLimit(1).truncationMode(.middle).layoutPriority(1)
                if !line.note.isEmpty {
                    Text(verbatim: line.note).font(Typo.caption).foregroundStyle(Palette.secondary)
                        .lineLimit(1).truncationMode(.tail)
                }
                Spacer(minLength: Gap.s)
                // Columns of one width, so that the values stand under each other.
                Group {
                    // A counted folder has its number in its name already.
                    let counted = line.kind == .counted
                    Text(verbatim: counted ? "" : AgentLogText.fileCounts(reads: sums.reads, changes: 0))
                        .frame(width: 64, alignment: .trailing)
                    Text(verbatim: counted ? "" : AgentLogText.fileCounts(reads: 0, changes: sums.changes))
                        .frame(width: 76, alignment: .trailing)
                    Text(verbatim: sums.lines).frame(width: 104, alignment: .trailing)
                    if wide { Text(verbatim: sums.times()).frame(width: 136, alignment: .trailing) }
                    HStack(spacing: Gap.s) {
                        if !failed.isEmpty {
                            AgentSignWords(symbol: AgentRisk.failedSymbol, words: failed, colour: Palette.bad)
                        }
                        if sums.high > 0 {
                            AgentSignWords(.high, AgentLogText.high(sums.high))
                        } else if sums.marked > 0 {
                            AgentSignWords(.look, AgentLogText.needLook(sums.marked))
                        }
                    }
                    .fixedSize().frame(minWidth: 124, alignment: .leading)
                }
                .font(Typo.caption.monospacedDigit()).foregroundStyle(Palette.secondary).lineLimit(1)
            }
            .padding(.leading, Gap.xs + CGFloat(min(line.depth, 10)) * Gap.m).padding(.trailing, Gap.xs)
            .frame(height: AgentStepRowView.height)
            .background(RoundedRectangle(cornerRadius: Radius.status).fill(selected ? Palette.chosen : hover ? Palette.rowHover : .clear))
            .overlay(alignment: .top) { if !first { Palette.hairline.frame(height: 1) } }
            .contentShape(Rectangle())
        }
        .buttonStyle(PressableStyle())
        .onHover { hover = $0 }
        .help(Text(verbatim: AgentLogText.line(line.fullPath, limit: 1024)))
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(Text(verbatim: spoken))
        .accessibilityAddTraits(selected ? [.isButton, .isSelected] : .isButton)
        .accessibilityAction { action() }
        .recordFrame("file:\(line.id)")
        .testMark("file:\(line.id)", spoken)
        .testMark("file-selected:\(line.id)", selected ? "yes" : "no")
    }

    private var kindWord: String {
        if case .folder(let open) = line.kind { return open ? "folder, open" : "folder, closed" }
        if line.kind == .counted { return "folder, counted" }
        return line.sums.changes > 0 ? "changed" : "read"
    }

    /// A triangle for a folder; for a file a pencil when it was changed and a page when it was only read.
    @ViewBuilder private var marker: some View {
        if case .folder(let open) = line.kind {
            Image(systemName: open ? "chevron.down" : "chevron.right").font(Typo.small)
                .foregroundStyle(Palette.secondary)
        } else if line.kind == .counted {
            Image(systemName: "folder").font(Typo.small).foregroundStyle(Palette.secondary)
        } else {
            Image(systemName: AgentLogText.kind(line.sums.changes > 0 ? "file_change" : "file_read").symbol)
                .font(Typo.small).foregroundStyle(Palette.secondary)
        }
    }
}
