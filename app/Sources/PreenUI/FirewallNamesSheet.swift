import SwiftUI
import PreenKit

/// The names of one list: the list's name and count, a search field, the names in pages of 200 up to
/// 2,000, each with a "Block" and an "Ask" switch, and Done. It searches once on open and 300 ms after the last key;
/// the next page is read when the last row appears. "Block" off adds a lasting allow rule after the owner check; on
/// again removes it. A refusal or a failure is one quiet line.
struct FirewallNamesSheet: View {
    let model: FirewallModel
    @State private var searchFocused = false
    let list: FwList
    let close: () -> Void
    @Environment(\.staticRender) private var staticRender
    @State private var query: String
    @State private var paged: PagedNames
    @State private var line: String?
    @State private var searched = false
    @State private var warning: FirewallAskRequest?

    /// 640 wide; 520 high fits the smallest window.
    static let size = CGSize(width: 640, height: 520)
    /// The pause after the last key before a search is sent.
    static let pause: Duration = .milliseconds(300)

    /// `found` and `line` let a picture show the sheet with an answer.
    init(model: FirewallModel, list: FwList, query: String = "", found: FwListFound? = nil, line: String? = nil,
         close: @escaping () -> Void) {
        self.model = model; self.list = list; self.close = close
        _query = State(initialValue: query)
        let q = query.trimmingCharacters(in: .whitespaces).lowercased()
        _paged = State(initialValue: found.map { PagedNames(query: q, found: $0) } ?? PagedNames())
        _line = State(initialValue: line)
    }

    var body: some View {
        let title = FirewallLists.name(list)
        let count = FirewallText.names(paged.count ?? list.domains)
        let q = query.trimmingCharacters(in: .whitespaces)
        let asked = query.trimmingCharacters(in: .whitespaces).lowercased()
        let result = (paged.query == asked ? paged.matched : nil).flatMap { FirewallText.namesResult(query: q, count: paged.count ?? 0, matched: $0) } ?? ""
        let shownLine = line ?? failedWords
        ZStack {
            DialogOverlay(width: Self.size.width) {
                VStack(alignment: .leading, spacing: Gap.m) {
                    VStack(alignment: .leading, spacing: Gap.xxs) {
                        Text(title).font(Typo.dialogTitle).foregroundStyle(Palette.text)
                            .accessibilityAddTraits(.isHeader)
                            .lineLimit(1).truncationMode(.tail)
                        Text(count).font(Typo.caption).foregroundStyle(Palette.secondary).monospacedDigit()
                    }
                    SearchField(prompt: FirewallText.searchNames, text: $query, focus: $searchFocused, onEscape: { close() })
                        .recordFrame("fw-names-search")
                    if !result.isEmpty {
                        Text(result).font(Typo.caption).foregroundStyle(Palette.secondary)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                    VStack(alignment: .leading, spacing: Gap.xs) {
                        headings
                        if paged.phase == .first && paged.names.isEmpty {
                            ListLoading(status: FirewallText.readingNames)
                        } else {
                            Scroller { rows }
                        }
                    }
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
                    if let line = shownLine {
                        Text(line).font(Typo.caption).foregroundStyle(Palette.secondary)
                            .fixedSize(horizontal: false, vertical: true)
                            .testMark("fw-names-line", line)
                    }
                    HStack {
                        Spacer()
                        Button(FirewallText.done) { close() }
                            .buttonStyle(PillButtonStyle())
                            .keyboardShortcut(searchFocused ? nil : KeyboardShortcut.cancelAction)
                            .recordFrame("fw-names-done")
                    }
                }
                .frame(height: Self.size.height - 2 * Gap.l)
            }
            .disabled(warning != nil)
            if let warning {
                FirewallAskSheet(model: model, request: warning) { self.warning = nil }
            }
        }
        .task(id: query) { await searchAfterPause() }
        .testMark("fw-names-sheet", "\(title)|\(count)|\(result)")
    }

    private var headings: some View {
        HStack(spacing: Gap.m) {
            Text(FirewallText.nameColumn).frame(maxWidth: .infinity, alignment: .leading)
            Text(FirewallAsk.blockColumn).frame(width: Self.switchWidth)
            Text(FirewallAsk.askColumn).frame(width: Self.switchWidth)
        }
        .font(Typo.captionStrong).foregroundStyle(Palette.secondary)
        .padding(.horizontal, Gap.m)
        .accessibilityHidden(true)
    }

    private static let switchWidth: CGFloat = 56

    /// The words of a first page that could not be read.
    private var failedWords: String? {
        if case .failed(let words) = paged.phase { return words }
        return nil
    }

    /// A lazy stack in the window; a plain one in a picture, where a lazy stack draws nothing.
    @ViewBuilder private var rows: some View {
        let names = paged.names
        Group {
            if staticRender {
                VStack(alignment: .leading, spacing: Gap.xxs) { ForEach(names, id: \.self) { row($0) }; footer }
            } else {
                LazyVStack(alignment: .leading, spacing: Gap.xxs) {
                    ForEach(names, id: \.self) { name in
                        row(name).onAppear { if name == paged.names.last { loadMore() } }
                    }
                    footer
                }
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .testMark("fw-names-rows", names.joined(separator: "|"))
    }

    /// Under the rows: the next page being read, a page that failed with "Show More", or the cap.
    @ViewBuilder private var footer: some View {
        if paged.phase == .more {
            ListLoadingRow(status: FirewallText.loadingMore)
        } else if let words = paged.moreFailed {
            VStack(spacing: Gap.xxs) {
                Text(words).font(Typo.caption).foregroundStyle(Palette.secondary)
                    .fixedSize(horizontal: false, vertical: true)
                    .testMark("fw-names-more-failed", words)
                Button { paged.retryMore(); loadMore() } label: {
                    Text(FirewallText.showMore).font(Typo.body).foregroundStyle(Palette.secondary)
                        .frame(maxWidth: .infinity).padding(.vertical, Gap.s).contentShape(Rectangle())
                }
                .buttonStyle(PressableStyle())
                .recordFrame("fw-names-more")
                .testMark("fw-names-more", "shown")
            }
            .frame(maxWidth: .infinity)
        } else if paged.atCap {
            Text(FirewallText.namesCap).font(Typo.caption).foregroundStyle(Palette.secondary)
                .fixedSize(horizontal: false, vertical: true)
                .frame(maxWidth: .infinity, alignment: .center)
                .padding(.vertical, Gap.s)
                .testMark("fw-names-cap", FirewallText.namesCap)
        }
    }

    /// Asks for the next page when one may be asked for. Never in a picture.
    private func loadMore() {
        guard !staticRender, paged.beginMore() else { return }
        let q = paged.query, offset = paged.nextOffset
        Task { take(await model.searchList(id: list.id, query: q, offset: offset), query: q, offset: offset) }
    }

    /// Hands the answer of one page to the state, which drops it when it is old.
    private func take(_ out: Result<FwListFound, FirewallModel.Words>, query q: String, offset: Int) {
        switch out {
        case .success(let f):
            if offset == 0 && q == paged.query { line = nil }
            paged.took(f, for: q)
        case .failure(let w):
            if offset == 0 && q == paged.query { line = nil }
            paged.failed(w.text, for: q, offset: offset)
        }
    }

    private func row(_ name: String) -> some View {
        let shown = DisplayText.safe(Punycode.shown(name))
        let blocked = model.nameBlocked(name)
        let ask = model.askOn(name: name, list: list)
        return HStack(spacing: Gap.m) {
            Text(shown).font(Typo.body).foregroundStyle(Palette.text)
                .lineLimit(1).truncationMode(.middle)
                .textSelection(.enabled)
                .frame(maxWidth: .infinity, alignment: .leading)
            FirewallSwitch(on: blocked, enabled: !model.busy, label: "\(FirewallAsk.blockColumn) \(shown)") { on in
                Task { await setBlocked(name, on: on) }
            }
            .frame(width: Self.switchWidth)
            FirewallSwitch(on: ask, enabled: !model.busy && blocked, label: "\(FirewallAsk.askColumn) \(shown)") { on in
                setAsk(name, shown: shown, on: on)
            }
            .frame(width: Self.switchWidth)
        }
        .padding(.horizontal, Gap.m).padding(.vertical, Gap.xxs)
        .testMark("fw-name-row:\(name)", "block:\(blocked ? "on" : "off")|ask:\(ask ? "on" : "off")")
    }

    private func setBlocked(_ name: String, on: Bool) async {
        switch await model.setNameBlocked(name, on: on, in: list) {
        case .done: line = nil
        case .busy: break
        case .notApproved(let words), .badRequest(let words), .failed(let words): line = words
        }
    }

    /// Turning Ask on for a name of a list outside Content asks first; turning it off never does.
    private func setAsk(_ name: String, shown: String, on: Bool) {
        let key = FirewallAsk.nameKey(name)
        if on && FirewallAsk.needsWarning(category: list.category) {
            warning = FirewallAskRequest(key: key, name: shown, category: list.category)
        } else {
            model.setAsk(key, on: on)
        }
    }

    /// Searches at once on open, then 300 ms after the last key. A newer key cancels the wait and the answer.
    private func searchAfterPause() async {
        guard !staticRender else { return }
        if searched {
            do { try await Task.sleep(for: Self.pause) } catch { return }
        }
        searched = true
        let q = query
        let text = q.trimmingCharacters(in: .whitespaces).lowercased()
        // A name holds only these, so the engine is not asked for anything else.
        let allowed = text.unicodeScalars.allSatisfy {
            CharacterSet.alphanumerics.contains($0) || $0 == "." || $0 == "-" || $0 == "_"
                || $0 == "\u{200C}" || $0 == "\u{200D}"  // inside names of some scripts
        }
        paged.start(query: text)
        guard allowed, text.utf8.count <= 100 else {
            line = nil
            paged.failed(FirewallAsk.badSearch, for: text, offset: 0)
            return
        }
        let out = await model.searchList(id: list.id, query: text)
        // A newer key cancelled this search: its answer is dropped.
        guard !Task.isCancelled, q == query else { return }
        take(out, query: text, offset: 0)
    }
}
