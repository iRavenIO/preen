import SwiftUI
import PreenKit

// What each agent may do, one card for each. Every name comes from a file, so it is drawn verbatim. The one warning look is for an agent
// that runs any command now with no question and no sandbox; a finding of a file keeps the sign it has above.

struct AgentsAccessCard: View {
    let model: AgentsModel
    let access: AgentsAccess
    let reveal: (String) -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: Gap.sm) {
            HStack(spacing: Gap.sm) {
                AppIconPlaceholder(name: access.agent, size: TileSide.group).accessibilityHidden(true)
                Text(verbatim: access.agent).font(Typo.rowTitle).foregroundStyle(Palette.text).lineLimit(1)
                    .accessibilityAddTraits(.isHeader)
            }
            let gaps = AgentsAccessText.gaps(access)
            if !gaps.isEmpty {
                VStack(alignment: .leading, spacing: Gap.xxs) {
                    ForEach(gaps, id: \.self) { ReasonLine(text: $0, tier: .note) }
                }
                .testMark("access-gaps:\(access.agent)", gaps.joined(separator: "|"))
            }
            part(AgentsAccessText.permissions) { permissions }
            part(AgentsAccessText.servers) { servers }
            part(AgentsAccessText.hooks) { hooks }
            if !access.files.isEmpty { part(AgentsAccessText.files) { files } }
        }
        .padding(.horizontal, Gap.m).padding(.vertical, Gap.sm)
        .frame(maxWidth: .infinity, alignment: .leading)
        .environment(\.onCard, true)
        .tile()
        .recordFrame("access:\(access.agent)")
    }

    private func part(_ title: String, @ViewBuilder rows: () -> some View) -> some View {
        VStack(alignment: .leading, spacing: Gap.xs) {
            Text(title).font(Typo.captionStrong).foregroundStyle(Palette.secondary).accessibilityAddTraits(.isHeader)
            rows()
        }
    }

    private func quiet(_ text: String, mark: String) -> some View {
        Text(verbatim: text).font(Typo.body).foregroundStyle(Palette.secondary)
            .fixedSize(horizontal: false, vertical: true)
            .testMark("\(mark):\(access.agent)", text)
    }

    @ViewBuilder private var permissions: some View {
        if access.nothingKnown {
            quiet(AgentsAccessText.nothingKnown, mark: "access-nothing-known")
        } else {
            AgentsAccessRows(access.permissions, key: "permissions:\(access.agent)") { i, f in
                AgentsAccessRow(words: AgentsAccessText.words(f), detail: "", source: AgentsAccessText.source(f),
                                risk: access.runsFreely(f) ? .look : nil, faint: f.answer == .unknown,
                                key: "\(access.agent):permission\(i)")
            }
        }
    }

    @ViewBuilder private var servers: some View {
        if access.servers.isEmpty {
            quiet(AgentsAccessText.noServers(access), mark: "access-no-servers")
        } else {
            AgentsAccessRows(access.servers, key: "servers:\(access.agent)") { i, s in
                AgentsAccessRow(words: s.name, detail: AgentsAccessText.does(s) + (s.off ? " \u{00B7} " + AgentsAccessText.off : ""),
                                source: AgentsAccessText.source(s.file, s.scope), faint: s.off,
                                key: "\(access.agent):server\(i)")
            }
        }
    }

    @ViewBuilder private var hooks: some View {
        if access.hooks.isEmpty {
            quiet(AgentsAccessText.noHooks(access), mark: "access-no-hooks")
        } else {
            AgentsAccessRows(access.hooks, key: "hooks:\(access.agent)") { i, h in
                AgentsAccessRow(words: AgentsAccessText.words(h), detail: "", source: AgentsAccessText.source(h.file, h.scope),
                                key: "\(access.agent):hook\(i)")
            }
        }
    }

    private var files: some View {
        AgentsAccessRows(access.files, key: "files:\(access.agent)") { _, file in
            let notes = access.settings.filter { $0.file == file }.flatMap(AgentsAccessText.notes)
                + (access.notRead.contains(file) ? [AgentsAccessText.partly] : [])
            HStack(spacing: Gap.s) {
                VStack(alignment: .leading, spacing: 1) {
                    AgentsPlace(file)
                    ForEach(notes, id: \.self) { note in
                        Text(verbatim: note).font(Typo.caption).foregroundStyle(Palette.secondary)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                }
                .testMark("access-notes:\(access.agent):\(file)", notes.joined(separator: "|"))
                Spacer(minLength: Gap.s)
                if let level = model.accessFinding(access, file) {
                    let sign = AgentsFindings.sign(level)
                    AgentSignWords(symbol: sign.symbol, words: AgentsAccessText.finding(level), colour: sign.colour)
                        .testMark("access-finding:\(access.agent):\(file)", AgentsAccessText.finding(level))
                }
                if let path = model.accessPath(file) {
                    Button(AgentsText.showInFinder) { reveal(path) }
                        .buttonStyle(ChipButtonStyle()).fixedSize()
                        .accessibilityLabel(AgentsText.spoken(AgentsText.showInFinder, file))
                        .recordFrame("access-show:\(access.agent):\(file)")
                }
            }
            .padding(.vertical, Gap.xxs)
        }
    }
}

/// The rows of one part, at most eight until the person asks for all.
private struct AgentsAccessRows<Item, Row: View>: View {
    static var short: Int { 8 }
    /// Without the hairline, so that the eye keeps the line from the name to its file.
    static var rowHeight: CGFloat { 28 }
    let items: [Item]
    let key: String
    let row: (Int, Item) -> Row
    @State private var open = false

    init(_ items: [Item], key: String, @ViewBuilder row: @escaping (Int, Item) -> Row) {
        self.items = items; self.key = key; self.row = row
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            ForEach(Array(items.prefix(open ? items.count : Self.short).enumerated()), id: \.offset) { i, item in
                if i > 0 { Rectangle().fill(Palette.hairline).frame(height: 1).accessibilityHidden(true) }
                row(i, item).frame(minHeight: Self.rowHeight)
            }
            if items.count > Self.short {
                Button(open ? AgentsText.showLess : AgentsAccessText.showAll(items.count)) { open.toggle() }
                    .buttonStyle(ChipButtonStyle())
                    .recordFrame("access-all:\(key)")
                    .padding(.top, Gap.s)
            }
        }
    }
}

/// One line: what it allows, and at the right the file that says so.
private struct AgentsAccessRow: View {
    let words: String
    let detail: String
    let source: String
    var risk: AgentRisk?
    var faint = false
    let key: String

    var body: some View {
        HStack(alignment: .firstTextBaseline, spacing: Gap.s) {
            HStack(alignment: .firstTextBaseline, spacing: Gap.s) {
                if let risk {
                    AgentSignWords(risk, words)
                } else {
                    Text(verbatim: words).font(Typo.body).foregroundStyle(faint ? Palette.secondary : Palette.text)
                        .lineLimit(2).truncationMode(.middle).help(Text(verbatim: words))
                }
                if !detail.isEmpty {
                    Text(verbatim: detail).font(Typo.caption).foregroundStyle(Palette.secondary)
                        .lineLimit(1).truncationMode(.middle).help(Text(verbatim: detail))
                }
            }
            .layoutPriority(1)
            Spacer(minLength: Gap.s)
            Text(verbatim: source).font(Typo.caption).foregroundStyle(Palette.secondary)
                .lineLimit(1).truncationMode(.middle).help(Text(verbatim: source))
                .frame(minWidth: source.isEmpty ? 0 : 140, alignment: .trailing)
        }
        .accessibilityElement(children: .combine)
        .recordFrame("access-row:\(key)")
        .testMark("access-row:\(key)", [risk == nil ? "" : "!", words, detail, source].filter { !$0.isEmpty }.joined(separator: "|"))
    }
}
