import AppKit
import SwiftUI
import PreenKit

// The details of one step. Everything from an agent is plain text: drawn verbatim, never as Markdown or a link.

private struct AgentCopyKey: EnvironmentKey {
    static let defaultValue: @MainActor @Sendable (String) -> Void = { text in
        Clipboard.copy(text)
    }
}

extension EnvironmentValues {
    /// Where Copy puts the text. A test takes it, so that the person's clipboard stays.
    var agentCopy: @MainActor @Sendable (String) -> Void {
        get { self[AgentCopyKey.self] }
        set { self[AgentCopyKey.self] = newValue }
    }
}

struct AgentStepSheet: View {
    let model: any AgentStepDetails
    /// Set in the sheet of the Log; in the one of a Timeline the step is already there.
    var showInTimeline: (@MainActor () -> Void)?
    @Environment(\.agentCopy) private var copy

    var body: some View {
        GeometryReader { g in
            DialogOverlay(width: min(640, g.size.width - 2 * Gap.l), edgeMargin: Gap.xl) {
                VStack(alignment: .leading, spacing: Gap.m) {
                    header
                    Scroller {
                        LazyVStack(alignment: .leading, spacing: Gap.sm) { details }
                            .frame(maxWidth: .infinity, alignment: .leading)
                    }
                }
            }
        }
    }

    private var header: some View {
        HStack(alignment: .top, spacing: Gap.s) {
            VStack(alignment: .leading, spacing: Gap.xxs) {
                if let detail = model.detail {
                    let name = Self.name(detail)
                    Text(verbatim: name).font(Typo.dialogTitle).foregroundStyle(Palette.text)
                        .lineLimit(1).truncationMode(.tail).help(Text(verbatim: name))
                        .accessibilityAddTraits(.isHeader)
                        .testMark("sheet-title", name)
                    HStack(spacing: Gap.s) {
                        AgentKindTag(kind: AgentLogText.stepKind(detail.kind), raw: detail.kind).fixedSize()
                        if let time = detail.time {
                            Text(verbatim: AgentLogText.moment(time)).font(Typo.caption.monospacedDigit())
                                .foregroundStyle(Palette.secondary).lineLimit(1)
                        }
                    }
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            AgentStepArrow(symbol: "chevron.left", words: AgentLogText.previousStep, frame: "sheet-previous", key: .leftArrow) {
                Task { await model.selectPrevious() }
            }
            .disabled(!model.hasPreviousStep)
            AgentStepArrow(symbol: "chevron.right", words: AgentLogText.nextStep, frame: "sheet-next", key: .rightArrow) {
                Task { await model.selectNext() }
            }
            .disabled(!model.hasNextStep)
            if let showInTimeline {
                Button(AgentLogText.showInTimeline) { showInTimeline() }
                    .fixedSize().recordFrame("sheet-timeline")
            }
            Button(AgentLogText.close) { model.closeDetail() }
                .keyboardShortcut(.cancelAction)
                .dialogFirstFocus()
                .recordFrame("sheet-close")
        }
        .buttonStyle(ChipButtonStyle())
    }

    /// What was done, in its first line: the command, else the name of the tool, else the kind.
    static func name(_ d: AgentLogStepDetail) -> String {
        let words = d.command?.text ?? ""
        return [words, d.tool].map { AgentLogText.line($0, limit: 120) }.first { !$0.isEmpty } ?? AgentLogText.stepKind(d.kind)
    }

    @ViewBuilder private var details: some View {
        if let detail = model.detail {
            facts(detail)
            reasons(detail)
            if let command = detail.command {
                block(AgentLogText.commandTitle, command.text, mark: "command",
                      cut: command.cut ? command.length : nil, masked: command.masked)
            } else if !detail.text.isEmpty {
                block(AgentLogText.textTitle, detail.text, mark: "text",
                      cut: detail.cut ? detail.length : nil, masked: detail.masked)
            }
            if !detail.detail.isEmpty {
                block(AgentLogText.moreTitle, detail.detail, mark: "detail", cut: nil, masked: false)
            }
            if let output = detail.output {
                block(AgentLogText.outputTitle, output.text, mark: "output",
                      cut: output.cut ? output.length : nil, masked: output.masked)
            }
            ForEach(Array(detail.changes.enumerated()), id: \.offset) { n, change in
                fileChange(change, n)
            }
            if detail.changesLeft > 0 { quiet(AgentLogText.moreChanges(detail.changesLeft)) }
        } else if let failure = model.detailFailure {
            quiet(failure).testMark("sheet-failure", failure)
        } else {
            quiet(AgentLogText.loading)
        }
    }

    private func quiet(_ text: String) -> some View {
        Text(verbatim: text).font(Typo.caption).foregroundStyle(Palette.secondary)
            .fixedSize(horizontal: false, vertical: true)
    }

    private func pairs(_ d: AgentLogStepDetail) -> [(String, String)] {
        let clock = { (date: Date) in AgentLogText.moment(date) }
        var duration = ""
        if let a = d.time, let b = d.end, b >= a { duration = AgentLogText.duration(b.timeIntervalSince(a)) }
        var tokens = ""
        if let t = d.tokens {
            tokens = "\(AgentLogText.tokens(t.input)) in, \(AgentLogText.tokens(t.output)) out, "
                + "\(AgentLogText.tokens(t.cacheRead)) read and \(AgentLogText.tokens(t.cacheWrite)) written to the cache"
            if let cost = t.cost { tokens += ", " + AgentLogText.cost(cost) }
            if !t.model.isEmpty { tokens += " (\(AgentLogText.line(t.model, limit: 60)))" }
        }
        return [("Start", d.time.map(clock) ?? ""), ("End", d.end.map(clock) ?? ""), ("Duration", duration),
                ("Result", AgentLogText.line(d.result, limit: 40)),
                ("Folder", AgentLogText.line(d.folder, limit: 512)), ("Tokens", tokens),
                ("Source", AgentLogText.stepBy(d.by)),
                ("Refused by", AgentLogText.line(d.refusedBy, limit: 80))].filter { !$0.1.isEmpty }
    }

    private func facts(_ d: AgentLogStepDetail) -> some View {
        Grid(alignment: .topLeading, horizontalSpacing: Gap.m, verticalSpacing: Gap.xxs) {
            ForEach(pairs(d), id: \.0) { name, value in
                GridRow {
                    Text(verbatim: name).foregroundStyle(Palette.secondary)
                    if name == "Result", d.result == "failed" {
                        AgentSignWords(symbol: AgentRisk.failedSymbol, words: AgentLogText.resultName(d.result), colour: Palette.bad)
                            .testMark("sheet-fact:\(name)", AgentLogText.resultName(d.result))
                    } else {
                        Text(verbatim: value).foregroundStyle(Palette.text).textSelection(.enabled)
                            .fixedSize(horizontal: false, vertical: true)
                            .testMark("sheet-fact:\(name)", value)
                    }
                }
            }
        }
        .font(Typo.caption)
    }

    @ViewBuilder private func reasons(_ d: AgentLogStepDetail) -> some View {
        if !d.look.isEmpty {
            VStack(alignment: .leading, spacing: Gap.xxs) {
                Text(AgentLogText.reasonTitle).font(Typo.captionStrong).foregroundStyle(Palette.secondary)
                ForEach(Array(d.look.enumerated()), id: \.offset) { _, look in
                    HStack(alignment: .firstTextBaseline, spacing: Gap.s) {
                        AgentSignWords(look.high ? .high : .look, look.high ? AgentLogText.highRisk : AgentLogText.needsALook)
                        Text(verbatim: AgentLogText.line(look.why, limit: 400)).font(Typo.body)
                            .foregroundStyle(Palette.text).textSelection(.enabled)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                }
            }
            .testMark("sheet-reasons", d.look.map(\.why).joined(separator: "|"))
        }
    }

    private func title(_ text: String, mark: String, copying: String) -> some View {
        HStack {
            Text(verbatim: text).font(Typo.captionStrong).foregroundStyle(Palette.secondary)
            Spacer()
            Button(AgentLogText.copy) { copy(AgentLogText.block(copying)) }
                .buttonStyle(ChipButtonStyle())
                .recordFrame("sheet-copy:\(mark)")
        }
    }

    private func box(_ content: some View) -> some View {
        content.padding(Gap.s).frame(maxWidth: .infinity, alignment: .leading)
            .background(RoundedRectangle(cornerRadius: Radius.small, style: .continuous).fill(Palette.well))
    }

    @ViewBuilder private func block(_ name: String, _ text: String, mark: String, cut: Int64?, masked: Bool) -> some View {
        title(name, mark: mark, copying: text)
        box(AgentLongText(text: text, mark: mark))
        if let cut { quiet(AgentLogText.cutText(cut)).testMark("sheet-cut:\(mark)", AgentLogText.cutText(cut)) }
        if masked { quiet(AgentLogText.masked) }
    }

    @ViewBuilder private func fileChange(_ change: AgentLogFileChange, _ n: Int) -> some View {
        title(AgentLogText.changeTitle + " " + AgentLogText.line(change.path, limit: 120), mark: "change\(n)",
              copying: change.removed + "\n" + change.added)
        box(VStack(alignment: .leading, spacing: 0) {
            if !change.removed.isEmpty {
                AgentLongText(text: change.removed, mark: "removed\(n)", sign: "- ").foregroundStyle(Palette.secondary)
            }
            if !change.added.isEmpty {
                AgentLongText(text: change.added, mark: "added\(n)", sign: "+ ").foregroundStyle(Palette.good)
            }
        })
        if change.cut { quiet(AgentLogText.cutText(change.length)) }
        if change.masked { quiet(AgentLogText.masked) }
    }
}

/// A long text in parts, laid out as they come into view, so that a megabyte does not stop the window.
struct AgentLongText: View {
    nonisolated static let partLength = 2000

    let text: String
    let mark: String
    var sign = ""
    @State private var parts: [String] = []

    var body: some View {
        LazyVStack(alignment: .leading, spacing: 0) {
            ForEach(parts.indices, id: \.self) { i in
                AgentLogCardView.agentText(parts[i]).font(Typo.pathLarge).textSelection(.enabled)
                    .fixedSize(horizontal: false, vertical: true)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .testMark("sheet-part:\(mark):\(i)", parts[i])
            }
        }
        .task(id: text) {
            let text = text, sign = sign
            let made = await Task.detached { Self.split(text, sign: sign) }.value
            guard !Task.isCancelled else { return }
            parts = made
        }
    }

    /// The text made safe, cut at line ends into parts of at most `partLength` characters; a longer line is cut
    /// inside. `sign` stands before every line.
    nonisolated static func split(_ text: String, sign: String = "") -> [String] {
        var parts: [String] = []
        var part = String.UnicodeScalarView()
        var count = 0
        func end() {
            if !part.isEmpty { parts.append(String(part)); part = .init(); count = 0 }
        }
        for line in AgentLogText.block(text).unicodeScalars.split(separator: "\n", omittingEmptySubsequences: false) {
            var rest = line[...]
            repeat {
                let piece = rest.prefix(partLength)
                rest = rest.dropFirst(piece.count)
                if count + piece.count > partLength { end() }
                if !part.isEmpty { part.append("\n") }
                part.append(contentsOf: sign.unicodeScalars)
                part.append(contentsOf: piece)
                count += piece.count + 1
            } while !rest.isEmpty
        }
        end()
        return parts
    }
}
