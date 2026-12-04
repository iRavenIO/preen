import SwiftUI
import PreenKit

/// What the panel asks of the app that hosts it: show the window, show
/// Settings, quit. The panel itself never touches a window.
public struct MenuBarActions {
    public var openWindow: @MainActor () -> Void
    public var openSettings: @MainActor () -> Void
    public var quit: @MainActor () -> Void

    public init(openWindow: @escaping @MainActor () -> Void, openSettings: @escaping @MainActor () -> Void,
                quit: @escaping @MainActor () -> Void) {
        self.openWindow = openWindow; self.openSettings = openSettings; self.quit = quit
    }
}

/// The panel under Preen's item in the menu bar: how the Mac is doing, one
/// safe action (Free Up), and buttons that open the window. It removes
/// nothing and starts no clean, no uninstall and no Force Quit.
public struct MenuBarPanel: View {
    let model: MenuBarModel
    let actions: MenuBarActions

    public static let width: CGFloat = 340

    public init(model: MenuBarModel, actions: MenuBarActions) {
        self.model = model; self.actions = actions
    }

    public var body: some View {
        VStack(alignment: .leading, spacing: Gap.s) {
            header
            if !model.alertLines.isEmpty { alertLines }
            switch model.engine {
            case .starting: starting
            case .stopped(let text): stopped(text)
            case .ready: figures
            }
            buttons
        }
        .padding(Gap.m)
        .frame(width: Self.width)
        .background { Backdrop() }
        .onAppear { model.panelAppeared() }
        .onDisappear { model.panelDisappeared() }
    }

    // MARK: States

    private var header: some View {
        HStack(spacing: Gap.cozy) {
            BrandMark(side: 24, breathes: false)
            Text("Preen").font(Typo.rowTitle).foregroundStyle(Palette.text)
            Spacer(minLength: 0)
        }
        .padding(.horizontal, Gap.xs)
        .accessibilityElement(children: .combine)
    }

    /// Quiet lines while an alert's condition holds: no colour, no symbol, no box.
    private var alertLines: some View {
        VStack(alignment: .leading, spacing: Gap.xxs) {
            ForEach(model.alertLines, id: \.self) { line in
                Text(line).font(Typo.caption).foregroundStyle(Palette.secondary)
                    .fixedSize(horizontal: false, vertical: true)
            }
        }
        .padding(.horizontal, Gap.xs)
        .frame(maxWidth: .infinity, alignment: .leading)
        .recordFrame("menu:alerts")
    }

    private var starting: some View {
        HStack(spacing: Gap.sm) {
            Spinner().scaleEffect(0.5).frame(width: 24, height: 24)
            Text(MenuBarText.starting).font(Typo.body).foregroundStyle(Palette.secondary)
            Spacer(minLength: 0)
        }
        .padding(Gap.sm).frame(maxWidth: .infinity, alignment: .leading).tile()
    }

    private func stopped(_ text: String) -> some View {
        VStack(alignment: .leading, spacing: Gap.s) {
            Banner(kind: .bad, text: text)
            Button(MenuBarText.restart) { Task { await model.restart() } }
                .buttonStyle(PillButtonStyle())
                .recordFrame("menu:restart")
        }
    }

    // MARK: Figures

    @ViewBuilder private var figures: some View {
        if model.hasMemory { memoryCard }
        diskCard
        if let c = model.cpu {
            vitalCard(MenuBarText.cpuTitle, symbol: "cpu", tint: Tint.indigo, headline: c.headline, detail: c.detail, id: "menu:cpu-row")
        }
        if let b = model.battery {
            vitalCard(MenuBarText.batteryTitle, symbol: "battery.75percent", tint: Tint.teal, headline: b.headline,
                      detail: b.detail, fraction: b.fraction, id: "menu:battery-row")
        }
        if let n = model.network {
            vitalCard(MenuBarText.networkTitle, symbol: "network", tint: Tint.cyan, headline: n.headline, id: "menu:network-row")
        }
        if let t = model.trash { trashCard(t) }
        if let scan = model.scan { scanCard(scan) }
    }

    private func go(_ target: MenuTarget) {
        model.choose(target)
        if target == .settings { actions.openSettings() } else { actions.openWindow() }
    }

    private var memoryCard: some View {
        VStack(alignment: .leading, spacing: Gap.s) {
            Button { go(.memory) } label: {
                HStack(spacing: Gap.cozy) {
                    CategoryTile(CategorySymbol.module(CategorySymbol.memoryKey), size: TileSide.row)
                    Text(MenuBarText.memoryTitle).font(Typo.rowTitle).foregroundStyle(Palette.text)
                    Spacer(minLength: 0)
                    if let m = model.memory { pressureChip(m) }
                    chevron
                }
            }
            .buttonStyle(PressableStyle())
            .recordFrame("menu:memory-row")
            if let m = model.memory {
                VStack(alignment: .leading, spacing: Gap.tight) {
                    Text(m.usage).font(Typo.statValue).foregroundStyle(Palette.text)
                    ProgressBar(fraction: m.fraction)
                    if let swap = m.swap { Text(swap).font(Typo.caption).foregroundStyle(Palette.secondary) }
                }
            } else {
                Text(MenuBarText.readingMemory).font(Typo.body).foregroundStyle(Palette.secondary)
            }
            freeRow
        }
        .padding(Gap.sm).frame(maxWidth: .infinity, alignment: .leading).tile()
    }

    private func pressureChip(_ m: MenuMemoryLine) -> some View {
        let tint: Color = switch m.pressure {
        case "normal": Palette.good
        case "warning": Palette.secondary
        case "critical": Palette.bad
        default: Palette.tertiary
        }
        let symbol: String = switch m.pressure {
        case "normal": "checkmark.circle.fill"
        case "warning": "gauge.with.dots.needle.50percent"
        case "critical": "exclamationmark.octagon.fill"
        default: "questionmark.circle.fill"
        }
        return StatusChip(text: m.pressureWord, symbol: symbol, tint: tint)
    }

    private var chevron: some View {
        Image(systemName: "chevron.right").font(Typo.icon(.s)).foregroundStyle(Palette.tertiary).accessibilityHidden(true)
    }

    @ViewBuilder private var freeRow: some View {
        let free = model.free
        VStack(alignment: .leading, spacing: Gap.tight) {
            HStack(spacing: Gap.s) {
                Button { Task { await model.freeUp() } } label: {
                    Text(free == .freeing ? MenuBarText.freeing : MenuBarText.freeUp)
                }
                .buttonStyle(ChipButtonStyle())
                .disabled(!model.canFreeUp)
                .help(MenuBarText.freeUpHelp)
                .recordFrame("menu:free-up")
                if free == .freeing { Spinner().scaleEffect(0.32).frame(width: 18, height: 18) }
                Spacer(minLength: 0)
            }
            switch free {
            case .available, .freeing: EmptyView()
            case .waiting(let text):
                line(text, Palette.secondary)
            case .done(let text):
                line(text, Palette.text)
                line(MenuBarText.temporary, Palette.secondary)
            case .needsHelper:
                line(MenuBarText.needsHelper, Palette.secondary)
                Button(MenuBarText.setUpHelper) { go(.settings) }
                    .buttonStyle(ChipButtonStyle())
                    .recordFrame("menu:set-up-helper")
            case .failed(let text):
                line(text, Palette.text)
            }
        }
    }

    private func line(_ text: String, _ colour: Color) -> some View {
        Text(text).font(Typo.caption).foregroundStyle(colour).fixedSize(horizontal: false, vertical: true)
    }

    private var diskCard: some View {
        let d = model.disk
        return Button { go(.cleanup) } label: {
            HStack(alignment: .top, spacing: Gap.cozy) {
                CategoryTile(CategoryStyle(symbol: "internaldrive.fill", tint: Tint.sky), size: TileSide.row)
                VStack(alignment: .leading, spacing: Gap.xxs) {
                    Text(MenuBarText.diskTitle).font(Typo.rowTitle).foregroundStyle(Palette.text)
                    Text(d.headline).font(d.known ? Typo.statValue : Typo.body)
                        .foregroundStyle(d.known ? Palette.text : Palette.secondary)
                    if let detail = d.detail {
                        Text(detail).font(Typo.caption).foregroundStyle(Palette.secondary)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                }
                Spacer(minLength: 0)
                chevron.padding(.top, Gap.xs)
            }
            .padding(Gap.sm).frame(maxWidth: .infinity, alignment: .leading).tile()
        }
        .buttonStyle(PressableStyle())
        .recordFrame("menu:disk-row")
    }

    /// A row that only shows a figure: the same look as the Disk row, with no chevron and no warning colour.
    private func vitalCard(_ title: String, symbol: String, tint: Color, headline: String, detail: String? = nil,
                           fraction: Double? = nil, id: String) -> some View {
        HStack(alignment: .top, spacing: Gap.cozy) {
            CategoryTile(CategoryStyle(symbol: symbol, tint: tint), size: TileSide.row)
            VStack(alignment: .leading, spacing: Gap.xxs) {
                Text(title).font(Typo.rowTitle).foregroundStyle(Palette.text)
                Text(headline).font(Typo.statValue).foregroundStyle(Palette.text)
                    .fixedSize(horizontal: false, vertical: true)
                if let fraction { ProgressBar(fraction: fraction).padding(.vertical, Gap.xxs) }
                if let detail {
                    Text(detail).font(Typo.caption).foregroundStyle(Palette.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                }
            }
            Spacer(minLength: 0)
        }
        .padding(Gap.sm).frame(maxWidth: .infinity, alignment: .leading).tile()
        .accessibilityElement(children: .combine)
        .recordFrame(id)
    }

    private func trashCard(_ t: MenuTrashLine) -> some View {
        HStack(alignment: .top, spacing: Gap.cozy) {
            CategoryTile(CategoryStyle(symbol: "trash.fill", tint: Tint.slate), size: TileSide.row)
            VStack(alignment: .leading, spacing: Gap.xxs) {
                Text(MenuBarText.trashTitle).font(Typo.rowTitle).foregroundStyle(Palette.text)
                Text(t.headline).font(Typo.statValue).foregroundStyle(Palette.text)
                    .fixedSize(horizontal: false, vertical: true)
            }
            Spacer(minLength: 0)
            if t.canReview {
                Button(MenuBarText.review) { go(.trash) }
                    .buttonStyle(ChipButtonStyle())
                    .recordFrame("menu:trash-review")
            }
        }
        .padding(Gap.sm).frame(maxWidth: .infinity, alignment: .leading).tile()
        .recordFrame("menu:trash-row")
    }

    private func scanCard(_ s: MenuScanLine) -> some View {
        Button { go(.overview) } label: {
            HStack(alignment: .top, spacing: Gap.cozy) {
                CategoryTile(CategorySymbol.module("overview"), size: TileSide.row)
                VStack(alignment: .leading, spacing: Gap.xxs) {
                    Text(MenuBarText.scanTitle).font(Typo.rowTitle).foregroundStyle(Palette.text)
                    Text(s.title).font(Typo.statValue).foregroundStyle(Palette.text)
                        .fixedSize(horizontal: false, vertical: true)
                    if let detail = s.detail {
                        Text(detail).font(Typo.caption).foregroundStyle(Palette.secondary)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                }
                Spacer(minLength: 0)
                chevron.padding(.top, Gap.xs)
            }
            .padding(Gap.sm).frame(maxWidth: .infinity, alignment: .leading).tile()
        }
        .buttonStyle(PressableStyle())
        .recordFrame("menu:scan-row")
    }

    // MARK: Buttons

    private var buttons: some View {
        VStack(spacing: Gap.s) {
            HStack(spacing: Gap.s) {
                Button {
                    model.choose(.overview)
                    Task { await model.fullScan() }
                    actions.openWindow()
                } label: {
                    Text(MenuBarText.fullScan).frame(maxWidth: .infinity)
                }
                .buttonStyle(PillButtonStyle())
                .disabled(!model.canFullScan)
                .help(MenuBarText.fullScanHelp)
                .recordFrame("menu:full-scan")
                Button { go(.overview) } label: {
                    Text(MenuBarText.openPreen).frame(maxWidth: .infinity)
                }
                .buttonStyle(PillButtonStyle(prominent: false))
                .recordFrame("menu:open")
            }
            HStack(spacing: Gap.s) {
                Button(MenuBarText.settings) { go(.settings) }
                    .buttonStyle(ChipButtonStyle())
                    .recordFrame("menu:settings")
                Spacer(minLength: 0)
                Button(MenuBarText.quit) { actions.quit() }
                    .buttonStyle(ChipButtonStyle())
                    .recordFrame("menu:quit")
            }
        }
        .padding(.top, Gap.xs)
    }
}
