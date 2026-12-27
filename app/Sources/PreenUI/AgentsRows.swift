import SwiftUI
import PreenKit

// The rows of the agent files page and the question before a move. Every text
// that came from a file is drawn verbatim: it is data, never Markdown, a link or a localisation key.

struct AgentsHeading: View {
    let text: String
    init(_ text: String) { self.text = text }
    var body: some View {
        Text(text).font(Typo.heading).foregroundStyle(Palette.text)
            .padding(.top, Gap.sm)
            .accessibilityAddTraits(.isHeader)
            .testMark("agents-heading:\(text)", text)
    }
}

/// A path on one line, cut in the middle, with the whole of it as help.
struct AgentsPlace: View {
    let text: String
    init(_ text: String) { self.text = text }
    var body: some View {
        Text(verbatim: text).font(Typo.pathLarge).foregroundStyle(Palette.text)
            .lineLimit(1).truncationMode(.middle)
            .help(text)
    }
}

/// Where a file behind a link or an `@` line comes from, under its path.
struct AgentsSource: View {
    let realPath: String
    let importedBy: String
    let key: String

    var body: some View {
        if !realPath.isEmpty { note(AgentsText.readFrom(realPath), mark: "agents-real:\(key)") }
        if !importedBy.isEmpty { note(AgentsText.loadedBy(importedBy), mark: "agents-imported:\(key)") }
    }

    private func note(_ text: String, mark: String) -> some View {
        Text(verbatim: text).font(Typo.caption).foregroundStyle(Palette.secondary)
            .lineLimit(1).truncationMode(.middle)
            .help(text)
            .testMark(mark, text)
    }
}

/// Text of a file or a command, in the fixed-width style, at most three lines until "Show More".
struct AgentsExcerpt: View {
    let text: String
    /// Names the button, and what it says aloud.
    let key: String
    let place: String
    @State private var open = false

    /// Three lines hold this much at the smallest window, so that the button always has something to show.
    static let short = 220

    /// A text is laid out by its first letter that has a direction.
    static func rightToLeft(_ text: String) -> Bool {
        for u in text.unicodeScalars {
            switch u.value {
            case 0x0590...0x08FF, 0xFB1D...0xFDFF, 0xFE70...0xFEFF:
                if u.properties.isAlphabetic { return true }
            default:
                if u.properties.isAlphabetic { return false }
            }
        }
        return false
    }

    private var isLong: Bool { text.count > Self.short }

    var body: some View {
        let rtl = Self.rightToLeft(text)
        VStack(alignment: .leading, spacing: Gap.xxs) {
            Text(verbatim: isLong && !open ? String(text.prefix(Self.short)) + "\u{2026}" : text)
                .font(Typo.path).foregroundStyle(Palette.secondary)
                .lineLimit(open ? nil : 3)
                .fixedSize(horizontal: false, vertical: true)
                .frame(maxWidth: .infinity, alignment: .leading)
                .environment(\.layoutDirection, rtl ? .rightToLeft : .leftToRight)
                .recordFrame("agents-excerpt:\(key)")
                .testMark("agents-direction:\(key)", rtl ? "rtl" : "ltr")
            if isLong {
                // A link that ends the text, not one more button of the card.
                Button { open.toggle() } label: {
                    Text(open ? AgentsText.showLess : AgentsText.showMore).font(Typo.captionStrong).underline()
                        .foregroundStyle(Palette.text).contentShape(Rectangle())
                }
                    .buttonStyle(PressableStyle(ringed: true))
                    .accessibilityLabel(AgentsText.spoken(open ? AgentsText.showLess : AgentsText.showMore, place))
                    .recordFrame("agents-more:\(key)")
            }
        }
    }
}

/// The findings of a file or a job: a sign and the severity's word, the reason, and the text it hit.
struct AgentsFindings: View {
    let findings: [AgentsFinding]
    let key: String
    let place: String

    static func sign(_ s: AgentsSeverity) -> (symbol: String, colour: Color) {
        switch s {
        case .high: (AgentRisk.high.symbol, AgentRisk.high.colour)
        case .medium: (AgentRisk.look.symbol, AgentRisk.look.colour)
        case .low: ("info.circle", Palette.secondary)
        }
    }

    var body: some View {
        ForEach(Array(findings.enumerated()), id: \.offset) { i, f in
            VStack(alignment: .leading, spacing: Gap.xs) {
                HStack(alignment: .firstTextBaseline, spacing: Gap.tight) {
                    let sign = Self.sign(f.severity)
                    AgentSignWords(symbol: sign.symbol, words: AgentsText.severity(f.severity), colour: sign.colour)
                    Text(verbatim: AgentsText.line(f)).font(Typo.caption).foregroundStyle(Palette.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                }
                if !f.excerpt.isEmpty { AgentsExcerpt(text: f.excerpt, key: "\(key)#\(i)", place: place) }
            }
        }
    }
}

/// The buttons of one card. The model says which there are.
struct AgentsChoices: View {
    let choices: [AgentsChoice]
    let key: String
    let place: String
    let disabled: Bool
    /// What the person does by hand, at the left of the buttons.
    var hint: String?
    let act: (AgentsChoice) -> Void

    private func title(_ c: AgentsChoice) -> (String, String) {
        switch c {
        case .showInFinder: (AgentsText.showInFinder, "show")
        case .keep: (AgentsText.keep, "keep")
        case .moveToTrash: (AgentsText.moveToTrash, "move")
        case .openStartup: (AgentsText.openStartup, "startup")
        }
    }

    var body: some View {
        if !choices.isEmpty || hint != nil {
            HStack(spacing: Gap.s) {
                if let hint {
                    Text(hint).font(Typo.caption).foregroundStyle(Palette.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                        .testMark("agents-hint:\(key)", hint)
                }
                Spacer(minLength: 0)
                ForEach(Array(choices.enumerated()), id: \.offset) { _, c in
                    let t = title(c)
                    Button(t.0) { act(c) }
                        .buttonStyle(ChipButtonStyle())
                        .disabled(disabled && (c == .keep || c == .moveToTrash))
                        .accessibilityLabel(AgentsText.spoken(t.0, place))
                        .recordFrame("agents-\(t.1):\(key)")
                }
            }
        }
    }
}

struct AgentsFileCard: View {
    let model: AgentsModel
    let file: AgentsFile
    let reveal: (String) -> Void

    private var facts: String {
        var out = [SizeText.format(file.size)]
        if let d = file.modified { out.append(AgentsText.date(d)) }
        return out.joined(separator: " · ")
    }

    var body: some View {
        VStack(alignment: .leading, spacing: Gap.s) {
            VStack(alignment: .leading, spacing: 1) {
                AgentsPlace(file.displayPath)
                AgentsSource(realPath: file.displayRealPath, importedBy: file.importedBy, key: file.id)
                Text(facts).font(Typo.caption).foregroundStyle(Palette.secondary)
            }
            AgentsFindings(findings: file.findings, key: file.id, place: file.displayPath)
            if let n = model.opinionLine(file) {
                let text = AgentsText.flags(n, also: file.hasFinding)
                Text(text).font(Typo.caption).foregroundStyle(Palette.secondary)
                    .testMark("agents-opinion:\(file.id)", text)
            }
            AgentsChoices(choices: model.choices(file), key: file.id, place: file.displayPath,
                          disabled: model.isKeeping || model.move != .none, hint: model.hint(file)) { c in
                switch c {
                case .showInFinder: reveal(file.path)
                case .keep: Task { await model.keep(file) }
                case .moveToTrash: Task { await model.plan(file) }
                case .openStartup: break
                }
            }
        }
        .padding(.horizontal, Gap.m).padding(.vertical, Gap.sm).frame(maxWidth: .infinity, alignment: .leading)
        .rowCard(interactive: false)
        .recordFrame("agents-file:\(file.id)")
    }
}

struct AgentsJobCard: View {
    let model: AgentsModel
    let job: AgentsJob
    let key: String
    let reveal: (String) -> Void

    var body: some View {
        let place = AgentsText.jobPlace(job)
        VStack(alignment: .leading, spacing: Gap.s) {
            VStack(alignment: .leading, spacing: 1) {
                if !job.when.isEmpty {
                    Text(verbatim: AgentsText.when(job)).font(Typo.rowTitle).foregroundStyle(Palette.text)
                        .fixedSize(horizontal: false, vertical: true)
                }
                AgentsPlace(place)
            }
            if !job.command.isEmpty { AgentsExcerpt(text: job.command, key: key, place: place) }
            if job.startsScript {
                Text(AgentsText.scriptNotRead).font(Typo.caption).foregroundStyle(Palette.secondary)
                    .testMark("agents-script:\(key)", AgentsText.scriptNotRead)
            }
            AgentsFindings(findings: job.findings, key: key, place: place)
            AgentsChoices(choices: model.choices(job), key: key, place: place,
                          disabled: model.isKeeping || model.move != .none, hint: model.hint(job)) { c in
                switch c {
                case .showInFinder: reveal(job.path)
                case .keep: Task { await model.keep(job) }
                case .openStartup: model.openStartup()
                case .moveToTrash: break
                }
            }
        }
        .padding(.horizontal, Gap.m).padding(.vertical, Gap.sm).frame(maxWidth: .infinity, alignment: .leading)
        .rowCard(interactive: false)
        .recordFrame("agents-card:\(key)")
    }
}

/// The question before a file goes to the Trash. Confirm works once the question has been on screen for a moment.
struct AgentsMoveDialog: View {
    let model: AgentsModel
    let prompt: AgentsMovePrompt
    let armAfter: TimeInterval
    @State private var armed = false

    var body: some View {
        DialogOverlay(width: 480) {
            VStack(alignment: .leading, spacing: Gap.m) {
                Text(AgentsText.moveQuestion).font(Typo.dialogTitle).foregroundStyle(Palette.text)
                    .accessibilityAddTraits(.isHeader)
                    .testMark("agents-question", AgentsText.moveQuestion)
                VStack(alignment: .leading, spacing: Gap.xs) {
                    ForEach(Array(AgentsText.moveFacts(prompt).enumerated()), id: \.offset) { i, fact in
                        if i == 0 {
                            AgentsPlace(fact)
                        } else {
                            Text(verbatim: fact).font(Typo.body).foregroundStyle(Palette.secondary)
                                .fixedSize(horizontal: false, vertical: true)
                        }
                    }
                }
                HStack(spacing: Gap.s) {
                    Button(AgentsText.cancel) { model.cancel() }
                        .buttonStyle(PillButtonStyle(prominent: false)).keyboardShortcut(.cancelAction)
                        .dialogFirstFocus()
                        .recordFrame("agents-cancel")
                    Spacer()
                    // No default key: Return moves nothing.
                    Button(AgentsText.moveToTrash) { Task { await model.confirm() } }
                        .buttonStyle(PillButtonStyle())
                        .disabled(!armed)
                        .accessibilityLabel(AgentsText.spoken(AgentsText.moveToTrash, prompt.displayPath))
                        .accessibilityHint(armed ? "" : "Available in a moment")
                        .recordFrame("agents-confirm")
                        .testMark("agents-armed", armed ? "yes" : "no")
                }
            }
        }
        .task {
            try? await Task.sleep(for: .milliseconds(Int(armAfter * 1000)))
            armed = !Task.isCancelled
        }
    }
}
