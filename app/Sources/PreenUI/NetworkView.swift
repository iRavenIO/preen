import SwiftUI
import PreenKit

/// The Network screen: the header with its one quiet line, the map when it is installed, then one card per app.
/// With the history the map shows its places and the list one card per app since recording began; Clear History
/// is the one change, after a confirmation.
struct NetworkView: View {
    @Environment(ServerModel.self) private var server: ServerModel?
    private var signedIn: Bool { server?.account?.user != nil }
    let model: NetworkModel
    /// The firewall, when the engine offers it: each remote line then has Block.
    var firewall: FirewallModel? = nil
    /// The window's model, for "Uninstall…" and "Remove…" on an open card; nil leaves them out.
    var app: AppModel? = nil
    /// The line whose Block sheet is open, with its choices.
    @State private var blocking: [FirewallChoice]?
    @State private var blockingApp: FwApp?
    /// The quiet line after a rule was added from this page.
    @State private var blockedLine: String?
    @State private var query: String
    @State private var sort: NetworkSort
    @Environment(\.openSettings) private var openSettings

    init(model: NetworkModel, firewall: FirewallModel? = nil, app: AppModel? = nil, query: String = "",
         sort: NetworkSort = .recent) {
        self.model = model; self.firewall = firewall; self.app = app
        _query = State(initialValue: query)
        _sort = State(initialValue: sort)
    }

    var body: some View {
        ZStack {
            PageLoad(moduleID: AppModel.networkID, status: NetworkText.reading, answered: model.firstAnswerCame) {
                Scroller {
                    VStack(alignment: .leading, spacing: Gap.l) {
                        header
                        content
                    }
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .padding(.horizontal, Metrics.pageEdge).pageTop().padding(.bottom, Gap.l)
                }
            }
            .disabled(blocking != nil || model.sheet != nil || model.clearAsked)
            if let sheet = model.sheet {
                NetworkHistorySheet(model: model, sheet: sheet)
            }
            if model.clearAsked {
                NetworkClearSheet(model: model)
            }
            if let firewall, let choices = blocking {
                FirewallBlockSheet(model: firewall, choices: choices, app: blockingApp) { done in
                    blocking = nil
                    if let done { blockedLine = done }
                }
            }
        }
        // The top: a page shorter than the window must not stand in its middle.
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .top)
        .onAppear { model.start(for: NetworkModel.networkScreen) }
        .onDisappear { model.stop(for: NetworkModel.networkScreen) }
        .task {
            // The Internet switches need the firewall's state.
            if model.history, let firewall, firewall.current == nil { await firewall.load() }
        }
    }

    /// The record switch belongs to the history, once the engine told its state.
    private var recordState: String? {
        model.phase == .shown && model.history && model.live != nil ? model.recordState : nil
    }

    private var header: some View {
        VStack(alignment: .leading, spacing: Gap.xs) {
            PageHead(title: NetworkText.title,
                     lead: NetworkText.subtitle) {
                if let state = recordState { recordSwitch(state) }
            }
            if let state = recordState {
                // While it records, the line below says so and the note is the help of the switch.
                if state != "on" {
                    let note = NetworkText.recordNote(state, since: model.live?.recordOffSince)
                    quiet(note).testMark("network-record-note", note)
                }
                if let line = model.recordLine { quiet(line).testMark("network-record-line", line) }
            }
            if model.phase == .shown, let line = model.recordingLine {
                quiet(line).testMark("network-recording", line)
            }
            // A list that is old says so at the top; the other notes stand at the end of the page.
            if model.refreshFailed { notes }
            if let blockedLine {
                quiet(blockedLine).testMark("fw-blocked", "quiet")
            }
        }
    }

    @ViewBuilder private var notes: some View {
        if model.phase == .shown, let line = model.notesLine {
            quiet(line).testMark("network-notes", line)
        }
    }

    /// The end of the page: what the helper would add, with its action, then the notes.
    @ViewBuilder private var ending: some View {
        let helper = model.helperWouldRecord && !(model.history && model.live != nil)
        if helper || (model.notesLine != nil && !model.refreshFailed) {
            VStack(alignment: .leading, spacing: Gap.s) {
                if helper { helperLine }
                if !model.refreshFailed { notes }
            }
        }
    }

    /// What the helper would add, with its action.
    private var helperLine: some View {
        HStack(spacing: Gap.sm) {
            // No width of its own, so that the action stands right after the words.
            Text(NetworkText.installHelperToRecord).font(Typo.caption).foregroundStyle(Palette.secondary)
                .fixedSize(horizontal: false, vertical: true)
                .testMark("network-helper-line", NetworkText.installHelperToRecord)
            Button(SystemText.setUp) { openSettings() }
                .buttonStyle(ChipButtonStyle())
                .fixedSize()
                .accessibilityLabel("Set up Preen's helper")
                .recordFrame("network-set-up-helper")
        }
    }

    private func quiet(_ text: String) -> some View {
        Text(text).font(Typo.caption).foregroundStyle(Palette.secondary)
            .frame(maxWidth: Metrics.readable, alignment: .leading)
            .fixedSize(horizontal: false, vertical: true)
    }

    private func recordSwitch(_ state: String) -> some View {
        let on = state == "on"
        return Button { Task { await model.setRecord(!on) } } label: {
            HStack(spacing: Gap.s) {
                Text(NetworkText.recordSwitch).font(Typo.buttonSmall).foregroundStyle(Palette.text)
                ToggleCapsule(on: on)
            }
            .contentShape(Rectangle())
        }
        .buttonStyle(PressableStyle(ringed: true))
        .disabled(model.recordBusy)
        .opacity(model.recordBusy ? 0.45 : 1)
        .fixedSize()
        .help(NetworkText.recordNote(state, since: model.live?.recordOffSince))
        .accessibilityLabel(NetworkText.recordSwitch)
        .accessibilityValue(on ? "On" : "Off")
        .testMark("network-record", state)
        .recordFrame("network-record")
    }

    /// The room of a page with nothing to show, so that its sentence stands in the middle and not under the title.
    static let emptyHeight: CGFloat = 360

    /// Without a connection the map and its key would be empty.
    static func showsMap(_ model: NetworkModel) -> Bool {
        !model.points.isEmpty || (model.history ? !model.apps.isEmpty : !model.groups.isEmpty)
    }

    /// Search and sort, when there is a list to search.
    @ViewBuilder private var tools: some View {
        if model.phase == .shown, model.history ? !model.apps.isEmpty : !model.groups.isEmpty {
            ListTools {
                EmptyView()
            } sort: {
                SortChoice(choices: model.history ? NetworkSort.allCases : [.recent, .name], chosen: $sort)
            } search: {
                SearchField(prompt: NetworkText.searchPrompt, text: $query)
            }
        }
    }

    @ViewBuilder private var content: some View {
        switch model.phase {
        case .idle, .loading:
            HStack(spacing: Gap.m) {
                Spinner().scaleEffect(0.5).frame(width: 24, height: 24)
                Text(NetworkText.loading).font(Typo.caption).foregroundStyle(Palette.secondary)
            }
        case .failed(let message):
            EmptyState(symbol: "network.slash", title: message, detail: NetworkText.failedDetail, button: NetworkText.tryAgain,
                       mark: "network-failed") { Task { await model.retry() } }
                .frame(minHeight: Self.emptyHeight)
        case .shown:
            // The map takes space only when it is drawn.
            if !model.countriesKnown {
                MissingDataLine(words: NetworkText.countriesUnknown(signedIn: signedIn))
                    .testMark("network-no-countries", "shown")
            } else if firewall?.shapesMissing == true || model.map?.available == false {
                MissingDataLine(words: NetworkText.mapMissing(signedIn: signedIn))
                    .testMark("network-no-map", "shown")
            } else if let map = model.map, map.available, Self.showsMap(model) {
                NetworkMapView(map: map, points: model.points, places: model.history ? model.places : nil,
                               geoBlocked: firewall?.geoBlocked ?? [], shapes: firewall?.shapes ?? [:],
                               moreLine: firewall?.geoBlockedMoreLine)
            }
            if model.history {
                VStack(alignment: .leading, spacing: Gap.sm) {
                    tools
                    NetworkLiveList(model: model, firewall: firewall, app: app, query: query, sort: sort, block: firewall == nil ? nil : { line, group in
                        blockedLine = nil
                        blockingApp = FirewallMath.app(of: group)
                        blocking = FirewallMath.choices(for: line, in: group)
                    })
                }
                if model.live != nil {
                    HStack(alignment: .center, spacing: Gap.s) {
                        if model.helperWouldRecord { helperLine }
                        Spacer(minLength: Gap.m)
                        if model.offersShowAll(firewall: firewall) {
                            Button { model.showAll.toggle() } label: {
                                Text(model.showAll ? NetworkText.showFewer : NetworkText.showAll)
                            }
                            .buttonStyle(ChipButtonStyle())
                            .fixedSize()
                            .recordFrame("network-show-all")
                            .testMark("network-show-all", model.showAll ? NetworkText.showFewer : NetworkText.showAll)
                        }
                        Button { model.askClear() } label: { Text(NetworkText.clearHistory) }
                            .buttonStyle(ChipButtonStyle())
                            .fixedSize()
                            .disabled(model.clearing)
                            .recordFrame("network-clear")
                    }
                    .padding(.top, Gap.xs)
                    if let line = model.clearLine {
                        Text(line).font(Typo.caption).foregroundStyle(Palette.secondary)
                    }
                }
            } else if model.groups.isEmpty {
                EmptyState(symbol: "network", title: NetworkText.empty, detail: NetworkText.emptyDetail, mark: "network-empty")
                    .frame(minHeight: Self.emptyHeight)
            } else {
                let groups = NetworkListing.groups(model.groups, query: query, sort: sort)
                VStack(alignment: .leading, spacing: Gap.sm) {
                    tools
                    if groups.isEmpty {
                        Text(NetworkText.noMatch(query)).font(Typo.body).foregroundStyle(Palette.secondary)
                            .testMark("network-no-match", "shown")
                    }
                    ListCard(groups) { g in
                        NetworkGroupView(group: g, block: firewall == nil ? nil : { line in
                            blockedLine = nil
                            blockingApp = FirewallMath.app(of: g)
                            blocking = FirewallMath.choices(for: line, in: g)
                        })
                    }
                }
            }
            ending
        }
    }
}

/// How the Network list is ordered: as the engine lists it, by name, or by the data moved.
enum NetworkSort: String, CaseIterable {
    case recent = "Recent", name = "Name", data = "Data"
}

/// What the search and the sort leave of the lists. A search looks at the app's name and at its hosts and addresses.
enum NetworkListing {
    static func apps(_ apps: [NetLiveApp], query: String, sort: NetworkSort) -> [NetLiveApp] {
        let found = apps.filter { a in
            matches(query, [a.name] + a.recent.flatMap { [$0.host ?? "", $0.ip] })
        }
        switch sort {
        case .recent: return found
        case .name: return found.sorted { $0.name.localizedStandardCompare($1.name) == .orderedAscending }
        case .data: return found.sorted { $0.bytes > $1.bytes }
        }
    }

    static func groups(_ groups: [NetGroup], query: String, sort: NetworkSort) -> [NetGroup] {
        let found = groups.filter { g in matches(query, [g.name] + g.lines.flatMap { [$0.host ?? ""] + $0.ips }) }
        return sort == .name ? found.sorted { $0.name.localizedStandardCompare($1.name) == .orderedAscending } : found
    }

    private static func matches(_ query: String, _ values: [String]) -> Bool {
        let q = query.trimmingCharacters(in: .whitespaces)
        return q.isEmpty || values.contains { $0.localizedCaseInsensitiveContains(q) }
    }
}

/// The widths of the columns, the same in every card so they line up.
enum NetworkColumns {
    static let place: CGFloat = 150
    static let port: CGFloat = 90
    static let kind: CGFloat = 110
}

/// One app and its connections, as one row of the card.
struct NetworkGroupView: View {
    let group: NetGroup
    /// Opens the Block sheet for a line; nil without the firewall.
    var block: ((NetLine) -> Void)? = nil

    var body: some View {
        VStack(alignment: .leading, spacing: Gap.sm) {
            HStack(spacing: Gap.s) {
                AppIcon(path: group.appPath, name: group.name, size: TileSide.group)
                Text(DisplayText.safe(group.name)).font(Typo.heading).foregroundStyle(Palette.text).lineLimit(1)
                Text(NetworkText.connections(group.rows.count)).font(Typo.caption).foregroundStyle(Palette.secondary)
                    .monospacedDigit()
                Spacer(minLength: 0)
            }
            .accessibilityElement(children: .combine)
            VStack(alignment: .leading, spacing: Gap.xs) {
                ForEach(group.lines) { l in
                    NetworkLineView(line: l, block: block.map { b in { b(l) } })
                }
            }
        }
        .padding(Gap.m)
        .frame(maxWidth: .infinity, alignment: .leading)
    }
}

/// One line: host, address, country, port and kind, and how many connections it stands for.
struct NetworkLineView: View {
    let line: NetLine
    /// Opens the Block sheet; nil without the firewall.
    var block: (() -> Void)? = nil

    var body: some View {
        HStack(alignment: .center, spacing: Gap.m) {
            VStack(alignment: .leading, spacing: 3) {
                HStack(spacing: Gap.s) {
                    Text(DisplayText.safe(NetworkText.host(line))).font(Typo.rowTitle)
                        .foregroundStyle(line.host?.isEmpty == false ? Palette.text : Palette.secondary)
                        .lineLimit(1).truncationMode(.middle)
                        .help(DisplayText.safe(NetworkText.host(line)))
                    if let times = NetworkText.times(line.count) {
                        Text(times).font(Typo.tag).monospacedDigit().foregroundStyle(Palette.secondary)
                            .padding(.horizontal, 6).padding(.vertical, 1)
                            .background(Capsule().fill(Palette.chip))
                            .fixedSize()
                    }
                }
                Text(NetworkText.addresses(line)).font(Typo.path).foregroundStyle(Palette.tertiary)
                    .lineLimit(1).truncationMode(.middle).textSelection(.enabled)
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            Text(DisplayText.safe(NetworkText.place(line))).font(Typo.caption).foregroundStyle(Palette.secondary)
                .lineLimit(1).frame(width: NetworkColumns.place, alignment: .leading)
            Text(DisplayText.safe(NetworkText.port(line))).font(Typo.caption).foregroundStyle(Palette.secondary)
                .monospacedDigit().lineLimit(1).frame(width: NetworkColumns.port, alignment: .leading)
            Text(NetworkText.kind(line)).font(Typo.caption).foregroundStyle(Palette.secondary)
                .lineLimit(1).frame(width: NetworkColumns.kind, alignment: .leading)
            if let block, FirewallMath.canBlock(line) {
                Button(action: block) { Text(FirewallText.blockButton) }
                    .buttonStyle(ChipButtonStyle())
                    .fixedSize()
                    .accessibilityLabel("\(FirewallText.blockButton) \(DisplayText.safe(NetworkText.host(line)))")
                    .testMark("fw-block:\(line.id)", "shown")
                    .recordFrame("network-block:\(line.id)")
            }
        }
        .padding(.vertical, Gap.xs)
        .frame(maxWidth: .infinity, minHeight: Metrics.row, alignment: .leading)
        .accessibilityElement(children: block == nil ? .combine : .contain)
    }
}
