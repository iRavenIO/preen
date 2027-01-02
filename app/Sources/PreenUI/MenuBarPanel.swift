import SwiftUI
import PreenKit

/// What the panel asks of the app that hosts it: show the window, show
/// Settings, quit. The panel itself never touches a window.
public struct MenuBarActions {
    public var openWindow: @MainActor () -> Void
    public var openSettings: @MainActor () -> Void
    public var quit: @MainActor () -> Void
    /// Brings the panel of a waiting question to the front.
    public var showQuestion: @MainActor () -> Void

    public init(openWindow: @escaping @MainActor () -> Void, openSettings: @escaping @MainActor () -> Void,
                quit: @escaping @MainActor () -> Void, showQuestion: @escaping @MainActor () -> Void = {}) {
        self.openWindow = openWindow; self.openSettings = openSettings; self.quit = quit
        self.showQuestion = showQuestion
    }
}

/// The panel under Preen's item in the menu bar: how the Mac is doing, one
/// safe action (Free Up), and buttons that open the window. It removes
/// nothing and starts no clean, no uninstall and no Force Quit.
public struct MenuBarPanel: View {
    let model: MenuBarModel
    let actions: MenuBarActions
    /// The questions of strict mode; nil in a picture or a test without them.
    let strict: StrictModel?

    public static let width: CGFloat = 340

    public init(model: MenuBarModel, actions: MenuBarActions, strict: StrictModel? = nil) {
        self.model = model; self.actions = actions; self.strict = strict
    }

    public var body: some View {
        VStack(alignment: .leading, spacing: Gap.sm) {
            header
            if let ask = strict?.current { questionLine(ask) }
            if !model.alertItems.isEmpty { alertLines }
            if let auto = model.autoUpdates, !auto.offered.isEmpty { AutoUpdatesMenuLine(auto: auto) }
            if let own = model.selfUpdate, own.isOfferedInMenu { SelfUpdateMenuLine(model: own) }
            switch model.engine {
            case .starting: starting
            case .stopped(let text): stopped(text)
            case .ready: figures
            }
            buttons
        }
        .padding(Gap.m)
        .frame(width: Self.width)
        .environment(\.onCard, true)
        .environment(\.onRaised, true)
        .background { Palette.surfaceDialog.ignoresSafeArea() }
        .onAppear { model.panelAppeared() }
        .onDisappear { model.panelDisappeared() }
    }

    // MARK: States

    private var header: some View {
        HStack(spacing: Gap.s) {
            BrandMark(side: 24, breathes: false)
            Text("Preen").font(Typo.tileUnit).foregroundStyle(Palette.text)
            Spacer(minLength: 0)
        }
        .accessibilityElement(children: .combine)
        .accessibilityAddTraits(.isHeader)
    }

    /// A connection waits for an answer: its panel may be behind this one.
    private func questionLine(_ ask: FwAsk) -> some View {
        HStack(spacing: Gap.s) {
            Text(StrictText.waits(ask)).font(Typo.caption).foregroundStyle(Palette.secondary)
                .lineLimit(2).truncationMode(.middle)
                .fixedSize(horizontal: false, vertical: true)
                .frame(maxWidth: .infinity, alignment: .leading)
            Button(StrictText.show) { actions.showQuestion() }
                .buttonStyle(ChipButtonStyle()).fixedSize()
                .recordFrame("menu:question-show")
        }
        .testMark("menu:question", StrictText.waits(ask))
    }

    /// Quiet lines while an alert's condition holds: a small icon and the words, no colour and no box.
    private var alertLines: some View {
        VStack(alignment: .leading, spacing: Gap.xxs) {
            ForEach(model.alertItems, id: \.text) { line in
                if let button = line.button, let target = line.target {
                    HStack(spacing: Gap.s) {
                        alertWords(line.text)
                        Button(button) { go(target) }
                            .buttonStyle(ChipButtonStyle())
                            .fixedSize()
                            .recordFrame("menu:review")
                    }
                } else if let target = line.target {
                    Button { go(target) } label: {
                        HStack(spacing: Gap.s) { alertWords(line.text); chevron }.frame(minHeight: TileSide.list)
                    }
                    .buttonStyle(PressableStyle(ringed: true))
                } else {
                    alertWords(line.text)
                }
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .recordFrame("menu:alerts")
    }

    private func alertWords(_ text: String) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: Gap.s) {
            Image(systemName: "bell").font(Typo.icon(.s)).foregroundStyle(Palette.secondary).accessibilityHidden(true)
            Text(text).font(Typo.caption).foregroundStyle(Palette.text)
                .fixedSize(horizontal: false, vertical: true)
                .frame(maxWidth: .infinity, alignment: .leading)
        }
    }

    private var starting: some View {
        HStack(spacing: Gap.sm) {
            Spinner().scaleEffect(0.5).frame(width: 24, height: 24)
            Text(MenuBarText.starting).font(Typo.body).foregroundStyle(Palette.secondary)
            Spacer(minLength: 0)
        }
        .frame(minHeight: Metrics.rowTwo)
    }

    private func stopped(_ text: String) -> some View {
        // The one useful action stands in the notice and is the main one of the panel then.
        VStack(alignment: .leading, spacing: Gap.sm) {
            HStack(alignment: .top, spacing: Gap.s) {
                Image(systemName: "xmark.octagon").font(Typo.icon(.l)).foregroundStyle(Palette.bad).accessibilityHidden(true)
                Text(text).font(Typo.body).foregroundStyle(Palette.text).fixedSize(horizontal: false, vertical: true)
            }
            .accessibilityElement(children: .combine)
            Button(MenuBarText.restart) { Task { await model.restart() } }
                .buttonStyle(PillButtonStyle())
                .recordFrame("menu:restart")
        }
        .padding(Gap.m).frame(maxWidth: .infinity, alignment: .leading)
        .background(RoundedRectangle(cornerRadius: Radius.small, style: .continuous).fill(Palette.bad.opacity(Palette.stateGround)))
    }

    // MARK: Figures

    /// The rows of the panel, in their order.
    private enum Figure: Hashable { case agents, memory, disk, cpu, battery, network, trash, scan }

    private var shown: [Figure] {
        var rows: [Figure] = []
        if model.agentsRow != nil { rows.append(.agents) }
        if model.hasMemory { rows.append(.memory) }
        rows.append(.disk)
        if model.cpu != nil { rows.append(.cpu) }
        if model.battery != nil { rows.append(.battery) }
        if model.network != nil { rows.append(.network) }
        if model.trash != nil { rows.append(.trash) }
        if model.scan != nil { rows.append(.scan) }
        return rows
    }

    /// One list with a hairline between two rows: the panel itself is the raised surface, so no row has a card.
    private var figures: some View {
        ListCard(shown, id: \.self, bare: true) { figure in
            switch figure {
            case .agents: if let row = model.agentsRow { agentsRow(row) }
            case .memory: memoryRow
            case .disk: diskRow
            case .cpu:
                if let c = model.cpu {
                    plainRow(MenuBarText.cpuTitle, symbol: "cpu", headline: c.headline, detail: c.detail, id: "menu:cpu-row")
                }
            case .battery:
                if let b = model.battery {
                    plainRow(MenuBarText.batteryTitle, symbol: "battery.75percent", headline: b.headline,
                             detail: b.detail, fraction: b.fraction, id: "menu:battery-row")
                }
            case .network: if let n = model.network { networkRow(n) }
            case .trash: if let t = model.trash { trashRow(t) }
            case .scan: if let scan = model.scan { scanRow(scan) }
            }
        }
        // The light of a row reaches a little past its words at both sides.
        .padding(.horizontal, -Gap.s)
    }

    private func go(_ target: MenuTarget) {
        model.choose(target)
        if target == .settings { actions.openSettings() } else { actions.openWindow() }
    }

    /// What every row begins with: its icon in a column of its own, its name, and what it says.
    private func face<Words: View>(_ style: CategoryStyle, _ title: String, opens: Bool, tail: Bool = true,
                                   @ViewBuilder words: () -> Words) -> some View {
        HStack(alignment: .top, spacing: Gap.sm) {
            CategoryTile(style, size: TileSide.list, tone: Palette.secondary)
                .frame(width: TileSide.list, alignment: .leading)
            VStack(alignment: .leading, spacing: Gap.xxs) {
                Text(title).font(Typo.caption).foregroundStyle(Palette.secondary)
                words()
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            // A row that opens nothing keeps the same room at its end, so that all bars end in one line.
            if tail { chevron.frame(height: TileSide.list).opacity(opens ? 1 : 0) }
        }
    }

    private func rowRoom(_ content: some View, interactive: Bool = true) -> some View {
        content.padding(Gap.s).frame(maxWidth: .infinity, alignment: .leading).rowCard(interactive: interactive)
    }

    private func headline(_ text: String) -> some View {
        Text(text).font(Typo.rowTitle.monospacedDigit()).foregroundStyle(Palette.text)
            .fixedSize(horizontal: false, vertical: true)
    }

    private func line(_ text: String, _ colour: Color = Palette.secondary) -> some View {
        Text(text).font(Typo.caption).foregroundStyle(colour).fixedSize(horizontal: false, vertical: true)
    }

    /// A row that opens a screen on a press anywhere on it.
    private func opener<Words: View>(_ style: CategoryStyle, _ title: String, to target: MenuTarget, id: String,
                                     tail: Bool = true, @ViewBuilder words: () -> Words) -> some View {
        Button { go(target) } label: { rowRoom(face(style, title, opens: true, tail: tail, words: words)) }
            .buttonStyle(PanelRowStyle())
            .recordFrame(id)
    }

    /// What the agents do, and "Continue" for the one that is paused.
    private func agentsRow(_ row: MenuAgentsRow) -> some View {
        HStack(spacing: 0) {
            opener(CategorySymbol.module(AppModel.agentsID), AgentWarningText.menuTitle, to: .agents, id: "menu:agents",
                   tail: row.resume == nil) {
                headline(row.text)
            }
            if row.resume != nil {
                Button(AgentControlText.resume) { Task { await model.continueAgent() } }
                    .buttonStyle(ChipButtonStyle())
                    .fixedSize()
                    .recordFrame("menu:agents-continue")
                // The arrow stands at the edge, as on the other rows.
                Button { go(.agents) } label: { chevron.padding(.horizontal, Gap.s).frame(height: TileSide.list).contentShape(Rectangle()) }
                    .buttonStyle(PressableStyle())
                    .accessibilityHidden(true)
            }
        }
        .testMark("menu:agents-text", row.text)
    }

    private var memoryRow: some View {
        VStack(alignment: .leading, spacing: 0) {
            opener(CategorySymbol.module(CategorySymbol.memoryKey), MenuBarText.memoryTitle, to: .memory, id: "menu:memory-row") {
                if let m = model.memory {
                    headline(m.usage)
                    ProgressBar(fraction: m.fraction, tint: Palette.data1).padding(.vertical, Gap.xxs)
                    HStack(spacing: Gap.s) {
                        pressureChip(m)
                        if let swap = m.swap { line(swap) }
                    }
                } else {
                    line(MenuBarText.readingMemory)
                }
            }
            freeUp
                .padding(.leading, Gap.s + TileSide.list + Gap.sm)
                .padding(.trailing, Gap.s).padding(.bottom, Gap.sm)
        }
    }

    private func pressureChip(_ m: MenuMemoryLine) -> some View {
        let tint: Color = switch m.pressure {
        case "normal": Palette.good
        case "critical": Palette.bad
        default: Palette.secondary
        }
        let symbol: String = switch m.pressure {
        case "normal": "checkmark.circle"
        case "warning": "gauge.with.dots.needle.50percent"
        case "critical": "exclamationmark.octagon"
        default: "questionmark.circle"
        }
        return StatusChip(text: m.pressureWord, symbol: symbol, tint: tint)
    }

    private var chevron: some View {
        Image(systemName: "chevron.right").font(Typo.icon(.s)).foregroundStyle(Palette.secondary).accessibilityHidden(true)
    }

    @ViewBuilder private var freeUp: some View {
        let free = model.free
        VStack(alignment: .leading, spacing: Gap.s) {
            HStack(spacing: Gap.s) {
                Button(free == .freeing ? MenuBarText.freeing : MenuBarText.freeUp) { Task { await model.freeUp() } }
                    .buttonStyle(ChipButtonStyle())
                    .disabled(!model.canFreeUp)
                    .help(MenuBarText.freeUpHelp)
                    .recordFrame("menu:free-up")
                if free == .freeing { Spinner().scaleEffect(0.4).frame(width: 20, height: 20) }
            }
            switch free {
            case .available, .freeing: EmptyView()
            case .waiting(let text): line(text)
            case .done(let text):
                line(text, Palette.text)
                line(MenuBarText.temporary)
            case .needsHelper:
                line(MenuBarText.needsHelper)
                Button(MenuBarText.setUpHelper) { go(.settings) }
                    .buttonStyle(ChipButtonStyle())
                    .recordFrame("menu:set-up-helper")
            case .failed(let text): line(text, Palette.text)
            }
        }
    }

    private func diskBar(_ bar: MenuDiskBar) -> some View {
        DiskSpaceBar(bar: bar).recordFrame("menu:disk-bar")
    }

    private var diskRow: some View {
        let d = model.disk
        return opener(CategoryStyle(symbol: "internaldrive"), MenuBarText.diskTitle, to: .cleanup, id: "menu:disk-row") {
            if d.known { headline(d.headline) } else { line(d.headline) }
            if let bar = d.bar { diskBar(bar).padding(.vertical, Gap.xxs) }
            if let detail = d.detail { line(detail) }
            if let text = model.preenCanFreeLine { line(text) }
        }
    }

    /// A row that only shows a figure: no arrow and no light under the pointer.
    private func plainRow(_ title: String, symbol: String, headline words: String, detail: String? = nil,
                          fraction: Double? = nil, id: String) -> some View {
        rowRoom(face(CategoryStyle(symbol: symbol), title, opens: false) {
            headline(words)
            if let fraction { ProgressBar(fraction: fraction, tint: Palette.data1).padding(.vertical, Gap.xxs) }
            if let detail { line(detail) }
        }, interactive: false)
        .accessibilityElement(children: .combine)
        .recordFrame(id)
    }

    /// The Network row: a button that opens the Network screen, or plain text without that screen.
    @ViewBuilder private func networkRow(_ n: MenuNetworkLine) -> some View {
        if n.opensScreen {
            opener(CategoryStyle(symbol: "network"), MenuBarText.networkTitle, to: .network, id: "menu:network-row") {
                headline(n.headline)
                if let apps = n.apps { line(apps) }
            }
            .accessibilityLabel(MenuBarText.networkLabel(n.spoken))
        } else {
            plainRow(MenuBarText.networkTitle, symbol: "network", headline: n.headline, detail: n.apps, id: "menu:network-row")
        }
    }

    private func trashRow(_ t: MenuTrashLine) -> some View {
        HStack(spacing: 0) {
            rowRoom(face(CategoryStyle(symbol: "trash"), MenuBarText.trashTitle, opens: false) { headline(t.headline) },
                    interactive: false)
                .accessibilityElement(children: .combine)
            if t.canReview {
                Button(MenuBarText.review) { go(.trash) }
                    .buttonStyle(ChipButtonStyle())
                    .fixedSize()
                    .padding(.trailing, Gap.s)
                    .recordFrame("menu:trash-review")
            }
        }
        .recordFrame("menu:trash-row")
    }

    private func scanRow(_ s: MenuScanLine) -> some View {
        opener(CategorySymbol.module("overview"), MenuBarText.scanTitle, to: .overview, id: "menu:scan-row") {
            headline(s.title)
            if let detail = s.detail { line(detail) }
        }
    }

    // MARK: Buttons

    /// The one main action, and the ways to the window, to Settings and out. Each has the keys it has in the menus.
    private var buttons: some View {
        VStack(spacing: Gap.s) {
            HStack(spacing: Gap.s) {
                Button { go(.overview) } label: {
                    Text(MenuBarText.openPreen).frame(maxWidth: .infinity)
                }
                .buttonStyle(PillButtonStyle(prominent: false))
                .keyboardShortcut("o", modifiers: .command)
                .recordFrame("menu:open")
                Button {
                    model.choose(.overview)
                    Task { await model.fullScan() }
                    actions.openWindow()
                } label: {
                    Text(model.fullScanRuns ? MenuBarText.showScan : MenuBarText.fullScan).frame(maxWidth: .infinity)
                }
                .buttonStyle(PillButtonStyle(prominent: model.canFullScan && !model.fullScanRuns))
                .disabled(!model.canFullScan)
                .help(model.fullScanRuns ? "" : MenuBarText.fullScanHelp)
                .keyboardShortcut("r", modifiers: .command)
                .recordFrame("menu:full-scan")
            }
            HStack(spacing: Gap.s) {
                Button { go(.settings) } label: {
                    Text(MenuBarText.settings).frame(maxWidth: .infinity)
                }
                .buttonStyle(PillButtonStyle(prominent: false))
                .keyboardShortcut(",", modifiers: .command)
                .recordFrame("menu:settings")
                Button { actions.quit() } label: {
                    Text(MenuBarText.quit).frame(maxWidth: .infinity)
                }
                .buttonStyle(PillButtonStyle(prominent: false))
                .keyboardShortcut("q", modifiers: .command)
                .recordFrame("menu:quit")
            }
        }
    }
}

/// The press of a row of the panel, with this window's focus ring in the shape of the row.
private struct PanelRowStyle: ButtonStyle {
    func makeBody(configuration: Configuration) -> some View { PanelRowBody(configuration: configuration) }
}

private struct PanelRowBody: View {
    let configuration: ButtonStyleConfiguration
    @Environment(\.isFocused) private var focused
    @Environment(\.forceFocusRing) private var forced
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    var body: some View {
        let pressed = configuration.isPressed
        configuration.label
            .contentShape(Rectangle())
            .overlay(RoundedRectangle(cornerRadius: Radius.small, style: .continuous)
                .strokeBorder(Palette.focus, lineWidth: PartSize.ring).opacity(focused || forced ? 1 : 0))
            .focusEffectDisabled()
            .scaleEffect(pressed && !reduceMotion ? Motion.pressScale : 1)
            .motion(.press, value: pressed)
    }
}
