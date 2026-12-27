import SwiftUI
import PreenKit

/// The Extensions page in three parts: the plug-ins of the module, then the extensions of apps and of browsers.
/// Every choice is made by `ModuleModel` and `ExtensionsModel`.
struct ExtensionsView: View {
    @Bindable var model: ModuleModel
    var app: AppModel?
    @State private var searchFocused = false
    @Environment(\.staticRender) private var staticRender

    private var query: String { model.reviewQuery }

    var body: some View {
        VStack(spacing: 0) {
            header
            Scroller {
                LazyVStack(alignment: .leading, spacing: Metrics.rowGap) {
                    plugIns
                    if let list = model.extensionsList {
                        ExtensionListParts(list: list, app: app, query: query) { Task { await refresh() } }
                    }
                }
                .padding(.horizontal, Metrics.pageEdge).padding(.vertical, Gap.s)
            }
            footer
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        // A picture shows the page as it is: it reads nothing.
        .task {
            guard !staticRender else { return }
            async let scan: Void = scanIfNeeded()
            if let list = model.extensionsList, !list.loaded, !list.reading { await list.readList() }
            await scan
        }
        .onChange(of: model.fullScanRuns) { _, runs in
            if !runs, !staticRender { Task { await scanIfNeeded() } }
        }
    }

    private func scanIfNeeded() async {
        if model.state == .start, !model.fullScanRuns { await model.scan() }
    }

    private func refresh() async {
        async let scan: Void = model.scan()
        await model.extensionsList?.readList()
        await scan
    }

    private var header: some View {
        ListPageHead(title: ExtensionsText.title, lead: ExtensionsText.lead) {
            if case .results = model.state {
                Button(OverviewText.scanAgainButton) { Task { await refresh() } }
                    .buttonStyle(ChipButtonStyle()).recordFrame("extensions-rescan")
            }
        } tools: {
            ListTools {
            } sort: {
                SortChoice(choices: [ReviewSort.size, .name], chosen: $model.reviewSort)
            } search: {
                SearchField(prompt: ExtensionsText.search, text: $model.reviewQuery, focus: $searchFocused)
                    .recordFrame("extensions-search")
            }
        }
    }

    // MARK: Plug-ins

    private var shown: [ItemBody] {
        let found = query.isEmpty ? model.items : model.items.filter { i in
            [ExtensionsText.plugInName(i), i.developer].contains { $0.localizedCaseInsensitiveContains(query) }
        }
        return found.sorted {
            if model.reviewSort != .name, $0.sizeOnDisk != $1.sizeOnDisk { return $0.sizeOnDisk > $1.sizeOnDisk }
            return ExtensionsText.plugInName($0).localizedCaseInsensitiveCompare(ExtensionsText.plugInName($1)) == .orderedAscending
        }
    }

    @ViewBuilder private var plugIns: some View {
        SectionTitle(title: ExtensionsText.plugIns)
        // A folder macOS keeps closed is said once, with the way to open it.
        if model.listedNotes.contains(where: { $0.reason == "no-access" }) {
            HStack(spacing: Gap.s) {
                ReasonLine(text: ExtensionsText.plugInsNeedAccess, tier: .note)
                    .testMark("extensions-no-access", ExtensionsText.plugInsNeedAccess)
                Button("Allow Access") { FirstLaunchView.openSettings() }
                    .buttonStyle(ChipButtonStyle()).fixedSize().recordFrame("extensions-allow-access")
            }
        }
        ForEach(Array(model.listedNotes.filter { $0.reason != "no-access" }.enumerated()), id: \.offset) { _, n in
            ExtensionLine(NoteText.line(n, size: Format.size).shownPath)
        }
        switch model.state {
        case .start:
            ExtensionLine(model.fullScanRuns ? OverviewText.fullScanRunning : ExtensionsText.notScanned)
            Button(OverviewText.scanAgainButton) { Task { await model.scan() } }
                .buttonStyle(ChipButtonStyle()).disabled(model.fullScanRuns).recordFrame("extensions-scan")
        case .scanning:
            HStack(spacing: Gap.s) {
                Spinner().scaleEffect(0.4).frame(width: 20, height: 20).accessibilityHidden(true)
                ExtensionLine(ExtensionsText.looking)
                Button("Stop") { Task { await model.cancel() } }
                    .buttonStyle(ChipButtonStyle()).disabled(model.isStopping).recordFrame("extensions-stop")
            }
        default:
            if model.items.contains(where: \.needsHelper), !model.helperReady {
                HelperNeeded(text: ExtensionsText.needsHelper, frame: "extensions-helper", helper: model.helperModel())
            }
            if model.rootPartMissing, model.items.contains(where: \.needsHelper) { ExtensionLine(ExtensionsText.helperReadyNow) }
            if model.items.isEmpty, model.listedNotes.isEmpty {
                ExtensionLine(ExtensionsText.noPlugIns).testMark("extensions-plugins", "empty")
            } else if shown.isEmpty, !model.items.isEmpty {
                ExtensionLine(ExtensionsText.noMatch)
            }
            ListCard(shown, id: \.id) { PlugInRow(model: model, item: $0) }
        }
    }

    /// What the button does, with the size of what is ticked.
    private var actionLabel: String {
        let size = model.selectedCount == 0 ? "" : " " + Format.size(model.selectedSize)
        return (model.dryRun ? "Dry Run" : ExtensionsText.remove) + size
    }

    @ViewBuilder private var footer: some View {
        if case .results = model.state, !model.items.isEmpty {
            BottomBar(first: ExtensionsText.selected(model.selectedCount, Format.size(model.selectedSize))) {
                DryRunSwitch(model: model)
                Button { Task { await model.clean() } } label: { Text(actionLabel) }
                    .buttonStyle(PillButtonStyle())
                    .disabled(model.selectedCount == 0)
                    .recordFrame("extensions-remove")
            }
        }
    }
}

private struct ExtensionLine: View {
    let text: String
    init(_ text: String) { self.text = text }
    var body: some View {
        Text(text).font(Typo.caption).foregroundStyle(Palette.secondary).fixedSize(horizontal: false, vertical: true)
    }
}

private struct PlugInRow: View {
    let model: ModuleModel
    let item: ItemBody

    var body: some View {
        let name = ExtensionsText.plugInName(item)
        let can = model.canSelect(item)
        let facts = [ExtensionsText.plugInKind(item.kind), DisplayText.safe(item.version), ExtensionsText.place(item)]
            .filter { !$0.isEmpty }.joined(separator: " · ")
        HStack(spacing: Gap.m) {
            TickButton(state: model.isSelected(item) ? .on : .off, enabled: can, label: name,
                       value: model.isSelected(item) ? "Selected" : "Not selected") { model.toggle(item) }
                .recordFrame("tick:\(item.id)")
            VStack(alignment: .leading, spacing: Gap.xxs) {
                Text(name).font(Typo.rowTitle).foregroundStyle(Palette.text).lineLimit(1).truncationMode(.middle)
                Text(facts).font(Typo.small).foregroundStyle(Palette.secondary).lineLimit(1).truncationMode(.tail)
                if !item.developer.isEmpty {
                    Text(DisplayText.safe(ExtensionsText.developer(item.developer))).font(Typo.small).foregroundStyle(Palette.tertiary)
                        .lineLimit(1).truncationMode(.middle)
                }
                if let reason = model.unselectableReason(item) { ReasonLine(text: reason, tier: .note) }
            }
            Spacer(minLength: Gap.s)
            Text(Format.size(item.sizeOnDisk)).font(Typo.rowFigure).foregroundStyle(Palette.text)
                .monospacedDigit().fixedSize()
        }
        .padding(.horizontal, Gap.m).padding(.vertical, Gap.cozy)
        .rowCard()
        .rowTap(enabled: can) { model.toggle(item) }
        .rowMenu(path: item.path) { Task { await model.addToIgnore(item) } }
        .recordFrame("row:\(item.id)")
        .help(item.shownPath)
    }
}

/// The parts for the extensions of apps and of browsers.
private struct ExtensionListParts: View {
    let list: ExtensionsModel
    var app: AppModel?
    let query: String
    let refresh: () -> Void

    var body: some View {
        if let gone = list.engineGone {
            StoppedBanner(text: gone, canRestart: list.canRestart) { await list.restart() }
        }
        if list.dropped > 0 {
            ExtensionLine(ExtensionsText.notShown(list.dropped)).testMark("extensions-dropped", "\(list.dropped)")
        }
        if let problem = list.problem {
            ExtensionLine(problem).testMark("extensions-problem", problem)
            Button(ExtensionsText.listAgain) { Task { await list.readList() } }
                .buttonStyle(ChipButtonStyle()).recordFrame("extensions-list-again")
        }
        SectionTitle(title: ExtensionsText.apps).padding(.top, Gap.m)
        ExtensionLine(ExtensionsText.appsIntro)
        if !list.note.isEmpty { ExtensionLine(list.note).testMark("extensions-note", list.note) }
        if list.reading, !list.loaded {
            ExtensionLine(ExtensionsText.reading)
        }
        let apps = list.appGroups(query: query)
        if list.loaded, apps.isEmpty {
            ExtensionLine(query.isEmpty ? ExtensionsText.noApps : ExtensionsText.noMatch).testMark("extensions-apps", "empty")
        }
        ForEach(apps) { group in
            appHeader(group)
            ListCard(group.rows) { AppExtensionRow(list: list, row: $0) }
        }
        SectionTitle(title: ExtensionsText.browsers).padding(.top, Gap.m)
        ExtensionLine(ExtensionsText.browsersIntro)
        let browsers = list.browserGroups(query: query)
        if list.loaded, browsers.isEmpty {
            ExtensionLine(query.isEmpty ? ExtensionsText.noBrowsers : ExtensionsText.noMatch).testMark("extensions-browsers", "empty")
        }
        ForEach(Array(browsers.enumerated()), id: \.element.id) { index, group in
            browserHeader(group, first: index == 0 || browsers[index - 1].key != group.key)
            ListCard(group.rows) { BrowserExtensionRow(row: $0, app: app) }
        }
    }

    private func appHeader(_ group: ExtensionGroup) -> some View {
        HStack(spacing: Gap.s) {
            Text(group.title).font(Typo.rowTitle).foregroundStyle(Palette.text).lineLimit(1).truncationMode(.middle)
                .accessibilityAddTraits(.isHeader)
            Spacer(minLength: 0)
            if !group.key.isEmpty {
                ShowAppButton(app: app, path: group.key, name: group.title)
            }
        }
        .padding(.top, Gap.s)
    }

    @ViewBuilder private func browserHeader(_ group: ExtensionGroup, first: Bool) -> some View {
        Text(group.title).font(Typo.rowTitle).foregroundStyle(Palette.text).lineLimit(1).truncationMode(.middle)
            .accessibilityAddTraits(.isHeader).padding(.top, Gap.s)
        if first {
            HStack(spacing: Gap.s) {
                ExtensionLine(ExtensionsText.howToRemove(group.key))
                Spacer(minLength: 0)
                if let path = ExtensionsText.appPath(group.key) {
                    Button(ExtensionsText.showBrowser(group.key)) { FinderReveal.show(path: path) }
                        .buttonStyle(ChipButtonStyle()).fixedSize()
                        .recordFrame("extensions-show-browser:\(group.key)")
                }
            }
        }
    }
}

private struct ShowAppButton: View {
    var app: AppModel?
    let path: String
    let name: String

    var body: some View {
        Button(ExtensionsText.showApp) {
            if app?.showExtensionApp(path: path) != true { FinderReveal.show(path: path) }
        }
        .buttonStyle(ChipButtonStyle()).fixedSize()
        .accessibilityLabel("\(ExtensionsText.showApp) \(name)")
        .recordFrame("extensions-show-app:\(path)")
    }
}

private func facts(_ parts: String...) -> String { parts.filter { !$0.isEmpty }.joined(separator: " · ") }

private struct AppExtensionRow: View {
    let list: ExtensionsModel
    let row: ExtensionRow

    var body: some View {
        HStack(spacing: Gap.m) {
            VStack(alignment: .leading, spacing: Gap.xxs) {
                Text(row.name).font(Typo.rowTitle).foregroundStyle(Palette.text).lineLimit(1).truncationMode(.middle)
                Text(facts(ExtensionsText.kind(row), row.version, ExtensionsText.developer(row.developer))).font(Typo.small)
                    .foregroundStyle(Palette.secondary).lineLimit(1).truncationMode(.tail)
                if list.changing == row.id { ExtensionLine(ExtensionsText.changing) }
                if let line = list.lines[row.id] { ReasonLine(text: line, tier: .note) }
            }
            Spacer(minLength: Gap.s)
            control
        }
        .padding(.horizontal, Gap.m).padding(.vertical, Gap.cozy)
        .rowCard(interactive: false)
        .recordFrame("row:\(row.id)")
    }

    @ViewBuilder private var control: some View {
        if row.state == .unknown {
            Text(ExtensionsText.notKnown).font(Typo.small).foregroundStyle(Palette.secondary).fixedSize()
                .testMark("ext-switch:\(row.id)", "unknown")
            Button(ExtensionsText.checkAgain) { Task { await list.readList() } }
                .buttonStyle(ChipButtonStyle()).disabled(list.reading || list.isChanging).fixedSize()
                .accessibilityLabel("\(ExtensionsText.checkAgain) \(row.name)")
                .recordFrame("ext-check:\(row.id)")
        } else if row.state == .notSet {
            Text(ExtensionsText.notSet).font(Typo.small).foregroundStyle(Palette.secondary)
                .fixedSize(horizontal: false, vertical: true)
                .testMark("ext-switch:\(row.id)", "default")
            if row.canSwitch {
                choice(ExtensionsText.turnOn, on: true)
                choice(ExtensionsText.turnOff, on: false)
            }
        } else if row.canSwitch {
            let on = row.state == .on
            Button { Task { await list.set(row.id, on: !on) } } label: { ToggleCapsule(on: on).contentShape(Rectangle()) }
                .buttonStyle(PressableStyle(ringed: true))
                .disabled(!list.canToggle(row))
                .opacity(list.canToggle(row) ? 1 : PartSize.off)
                .accessibilityLabel("\(row.name), \(ExtensionsText.kind(row))")
                .accessibilityValue(ExtensionsText.state(row.state))
                .testMark("ext-switch:\(row.id)", (on ? "on" : "off") + (list.canToggle(row) ? "" : " waiting"))
                .recordFrame("ext-toggle:\(row.id)")
        } else {
            Text(ExtensionsText.state(row.state)).font(Typo.small).foregroundStyle(Palette.secondary).fixedSize()
        }
    }

    private func choice(_ title: String, on: Bool) -> some View {
        Button(title) { Task { await list.set(row.id, on: on) } }
            .buttonStyle(ChipButtonStyle()).disabled(!list.canToggle(row)).fixedSize()
            .accessibilityLabel("\(title) \(row.name)")
            .recordFrame("ext-\(on ? "on" : "off"):\(row.id)")
    }
}

private struct BrowserExtensionRow: View {
    let row: ExtensionRow
    var app: AppModel?

    var body: some View {
        HStack(spacing: Gap.m) {
            VStack(alignment: .leading, spacing: Gap.xxs) {
                Text(row.name).font(Typo.rowTitle).foregroundStyle(Palette.text).lineLimit(1).truncationMode(.middle)
                let line = facts(row.version, ExtensionsText.developer(row.developer), row.app.isEmpty ? "" : ExtensionsText.appName(row.app))
                if !line.isEmpty {
                    Text(line).font(Typo.small).foregroundStyle(Palette.secondary).lineLimit(1).truncationMode(.tail)
                }
                if let flag = ExtensionsText.flag(row.flag) {
                    HStack(spacing: Gap.s) {
                        ReasonLine(text: flag, tier: row.flag == "malware" ? .failed : .note).testMark("ext-flag:\(row.id)", flag)
                        if let app, app.hasProtection {
                            Button(ExtensionsText.openMalware) { app.chooseScreen(AppModel.protectionID) }
                                .buttonStyle(ChipButtonStyle()).recordFrame("ext-malware:\(row.id)")
                        }
                    }
                }
            }
            Spacer(minLength: Gap.s)
            // A state nobody read is not shown.
            if row.state != .unknown {
                Text(ExtensionsText.state(row.state)).font(Typo.small).foregroundStyle(Palette.secondary).fixedSize()
                    .testMark("ext-state:\(row.id)", ExtensionsText.state(row.state))
            }
            if !row.app.isEmpty { ShowAppButton(app: app, path: row.app, name: ExtensionsText.appName(row.app)) }
        }
        .padding(.horizontal, Gap.m).padding(.vertical, Gap.cozy)
        .rowCard(interactive: false)
        .recordFrame("row:\(row.id)")
    }
}
