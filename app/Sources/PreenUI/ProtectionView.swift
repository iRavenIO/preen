import SwiftUI
import PreenKit

/// The Protection screen: the start page, the scanning page, the findings in cards with the action in the bottom
/// bar, the confirmation, the result. It holds no decisions: the model asks the engine, and the engine's plan
/// says what will be done.
struct ProtectionView: View {
    /// The model of the full scan.
    private let main: ProtectionModel
    /// What the page shows: the check of one file while there is one, else the full scan.
    private var model: ProtectionModel { main.active }
    /// Set by the window when the Overview exists.
    private let backToOverview: (() -> Void)?
    /// What real-time protection found. Nil where there is no monitor.
    private let found: MonitorFoundModel?
    @State private var asksKeep: MonitorFoundItem?
    @State private var showsQuarantine = false
    @State private var asksMonitor = false
    @State private var dropsHere = false

    init(model: ProtectionModel, backToOverview: (() -> Void)? = nil, found: MonitorFoundModel? = nil) {
        main = model; self.backToOverview = backToOverview; self.found = found
    }

    private var asks: Bool { confirming || keepShown != nil || quarantineShown || monitorCardShown || found?.forgetting != nil }

    /// One dropped item is checked by its path alone.
    private func drop(_ urls: [URL]) -> Bool {
        guard main.offersCheck, !asks else { return false }
        Task { await main.checkItems(ProtectionFilePicker.paths(urls)) }
        return urls.count == 1
    }

    /// The action on one found file, while it has a confirmation or a report to show.
    private var foundAction: ProtectionModel? {
        guard model.phase != .confirming, let action = found?.action,
              action.phase == .confirming || action.phase == .done else { return nil }
        return action
    }
    private var confirming: Bool { model.phase == .confirming || foundAction != nil }
    private var keepShown: MonitorFoundItem? { confirming ? nil : asksKeep }
    private var quarantineShown: Bool { showsQuarantine && !confirming && keepShown == nil }
    private var monitorCardShown: Bool { asksMonitor && !confirming && keepShown == nil }

    private func openQuarantine() {
        showsQuarantine = true
        Task { await main.quarantine.load() }
    }

    /// Changes when the keep list may have changed: a scan or a run ended, or real-time protection kept a file
    /// or let one go.
    private var keepsKey: String { "\(main.phase)|\(model.phase)|\(found?.lastKept?.id ?? "")|\(found?.kept.count ?? 0)" }

    private func readKeeps() async {
        switch model.phase {
        case .idle, .results, .done, .failed: await main.loadKeepList()
        default: break
        }
    }

    var body: some View {
        ZStack {
            screen.disabled(asks)
                .overlay {
                    if dropsHere {
                        RoundedRectangle(cornerRadius: Radius.tile, style: .continuous).strokeBorder(Palette.mark, lineWidth: 2)
                            .padding(Gap.s).allowsHitTesting(false)
                    }
                }
            // One dialog at a time.
            if model.phase == .confirming, let root = model.rootPlan {
                ProtectionHelperConfirmDialog(model: model, plan: root)
            } else if model.phase == .confirming, let plan = model.plan {
                ProtectionConfirmDialog(model: model, plan: plan)
            } else if let found, let action = foundAction {
                MonitorFoundActionDialog(found: found, action: action)
            } else if let found, let item = keepShown {
                MonitorKeepDialog(item: item, cancel: { asksKeep = nil }, quarantine: {
                    asksKeep = nil
                    Task { await found.quarantine(item) }
                }) {
                    asksKeep = nil
                    Task { await found.keep(item) }
                }
            } else if let found, !confirming, let item = found.forgetting {
                MonitorForgetDialog(item: item, cancel: { found.cancelForget() }) {
                    Task { await found.forget(item) }
                }
            } else if quarantineShown {
                QuarantineDialog(model: main.quarantine) {
                    showsQuarantine = false
                    main.quarantine.cancel()
                }
            } else if monitorCardShown {
                MonitorTurnOnDialog(cancel: { asksMonitor = false }) {
                    asksMonitor = false
                    Task { await main.monitor?.turnOn() }
                }
            }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .safeAreaInset(edge: .bottom, spacing: 0) { NewerRulesLine() }
        .modifier(TakesFiles(drop: drop) { dropsHere = $0 && main.offersCheck && !asks })
        // Looks only while this page is shown.
        .task { await main.monitor?.watch() }
        .task(id: keepsKey) { await readKeeps() }
    }

    /// The page's title: the module's name in the sidebar, "Malware".
    static var title: String { ModuleNames.name(for: AppModel.protectionID, fallback: ProtectText.title) }

    @ViewBuilder private var screen: some View {
        switch model.phase {
        case .idle: ProtectionStartView(model: model, openQuarantine: openQuarantine,
                                        askMonitor: { asksMonitor = true }, found: found, askKeep: { asksKeep = $0 })
        case .scanning: ProtectionScanningView(model: model)
        default: page
        }
    }

    /// True while the list of the last scan is shown. The helper's plan started after a run, when the list is
    /// gone: the run's result stays in view.
    private var showsList: Bool {
        switch model.phase {
        case .results, .planning, .confirming, .running:
            return model.result != nil && !((model.helperBusy || model.rootPlan != nil) && model.rootFrom == .done)
        default:
            return false
        }
    }

    private var page: some View {
        VStack(spacing: 0) {
            Scroller {
                VStack(alignment: .leading, spacing: Gap.l) {
                    VStack(alignment: .leading, spacing: Gap.m) {
                        header
                        ProtectionWays(model: main, found: found)
                    }
                    if !model.isCheck, let found { MonitorFoundCard(found: found, askKeep: { asksKeep = $0 }, page: main) }
                    if showsList, !model.isCheck { ProtectionMonitorRow(model: model) { asksMonitor = true } }
                    content
                }
                .padding(.horizontal, Metrics.pageEdge).pageTop().padding(.bottom, Gap.l)
            }
            if showsList && !model.groups.isEmpty {
                ProtectionActionBar(model: model)
            }
        }
    }

    private var header: some View {
        VStack(alignment: .leading, spacing: Gap.xs) {
            PageHead(title: Self.title, lead: showsClean ? "" : verdictLine ?? "") {
                ProtectionQuarantineButton(show: openQuarantine)
                if model.isCheck {
                    Button { main.closeCheck() } label: { Text(ProtectText.checkBack) }
                        .buttonStyle(PillButtonStyle(prominent: false))
                        .disabled(!showsScanAgain)
                        .accessibilityLabel("Back to the last scan")
                        .recordFrame("protection-check-back")
                } else if showsScanAgain, found?.lost == nil {
                    Button { Task { await model.scan() } } label: { Text(ProtectText.scanAgain) }
                        .buttonStyle(PillButtonStyle(prominent: false))
                        .recordFrame("protection-scan-again")
                }
            }
            .testMark("protection-title", Self.title)
            if !showsClean, let quiet = secondLine {
                Text(quiet).font(Typo.caption).foregroundStyle(Palette.secondary)
            }
            if showsList, model.isOutdated {
                Text(ProtectText.stale).font(Typo.caption).foregroundStyle(Palette.secondary)
                    .testMark("protection-outdated", ProtectText.stale)
            }
        }
    }

    /// The best result has a place of its own on the page, with its sign, and is not said twice.
    private var showsClean: Bool { showsList && model.result?.verdict == "clean" && model.groups.isEmpty }

    /// The line under the title after a scan: the verdict and the time of the scan.
    private var verdictLine: String? {
        if model.isCheck {
            if showsList, let r = model.result { return ProtectText.checkVerdict(r, name: model.checkedName, at: model.scannedAt) }
            if case .failed = model.phase { return ProtectText.checkFailed(model.checkedName) }
            return ProtectText.checkActed(model.checkedName)
        }
        guard showsList, let r = model.result else { return nil }
        let verdict = r.verdict == "incomplete" ? ProtectText.incomplete : ProtectText.verdict(r)
        guard let at = model.scannedAt else { return verdict }
        return verdict + " " + ProtectText.scannedAt(at)
    }

    /// For an incomplete scan, how many places or files were not checked in full, said quietly.
    private var secondLine: String? {
        guard !model.isCheck, verdictLine != nil, let r = model.result else { return nil }
        let n = ProtectText.unreadCount(r)
        if r.verdict == "incomplete" { return ProtectText.unread(n) }
        return n > 0 ? ProtectText.couldNotRead(n) : nil
    }

    /// Under "No threats found": what was checked and when.
    private var cleanLine: String? {
        model.isCheck ? verdictLine : model.scannedAt.map { ProtectText.scannedAt($0) }
    }

    private var showsScanAgain: Bool {
        switch model.phase {
        case .results, .done, .failed: true
        default: false
        }
    }

    @ViewBuilder private var content: some View {
        if showsList {
            if showsClean { ProtectionClean(line: cleanLine, quiet: secondLine) }
            ProtectionFindings(model: model)
        } else if case .failed(let message) = model.phase {
            Banner(kind: .note, text: message)
        } else {
            ProtectionDone(model: model)
        }
        if let f = main.keepFailure { Banner(kind: .note, text: f) }
    }
}

// MARK: The start page

/// The start state of the page: `StartView` with the round Scan button, and the last scan under it.
struct ProtectionStartView: View {
    let model: ProtectionModel
    var openQuarantine: () -> Void = {}
    var askMonitor: () -> Void = {}
    var found: MonitorFoundModel? = nil
    var askKeep: (MonitorFoundItem) -> Void = { _ in }

    var body: some View {
        if let found, !found.items.isEmpty { waiting(found) } else { start }
    }

    /// Files wait for an answer: they are the page, and Scan is a plain button beside the title.
    private func waiting(_ found: MonitorFoundModel) -> some View {
        Scroller {
            VStack(alignment: .leading, spacing: Gap.l) {
                PageHead(title: ProtectionView.title, lead: "") {
                    ProtectionQuarantineButton(show: openQuarantine)
                    // The row of a lost file offers "Scan Again": one way to scan at a time.
                    if found.lost == nil {
                        Button { Task { await model.scan() } } label: { Text(ProtectText.scan) }
                            .buttonStyle(PillButtonStyle(prominent: false))
                            .recordFrame("protection-scan")
                    }
                }
                .testMark("protection-title", ProtectionView.title)
                MonitorFoundCard(found: found, askKeep: askKeep, leads: true, page: model)
                ProtectionMonitorRow(model: model, turnOn: askMonitor)
                notes
                ProtectionWays(model: model, found: found)
            }
            .padding(.horizontal, Metrics.pageEdge).pageTop().padding(.bottom, Gap.l)
        }
    }

    private var start: some View {
        StartView(moduleID: AppModel.protectionID, title: ProtectionView.title, summary: ProtectText.startLine,
                  buttonTitle: ProtectText.scan, buttonLabel: ProtectText.scan, buttonFrame: "protection-scan",
                  titleMark: "protection-title", footer: AnyView(VStack(spacing: Gap.m) { footer }.frame(maxWidth: 600).padding(.horizontal, Metrics.pageEdge)), start: { Task { await model.scan() } })
    }

    @ViewBuilder private var footer: some View {
        if let found { MonitorFoundCard(found: found, askKeep: askKeep, page: model) }
        ProtectionMonitorRow(model: model, turnOn: askMonitor)
        notes
        ProtectionWays(model: model, found: found, centred: true, openQuarantine: openQuarantine)
    }

    @ViewBuilder private var notes: some View {
        if let at = model.scannedAt, let verdict = model.lastVerdict {
            Text(ProtectText.lastScan(verdict, at: at)).font(Typo.caption).foregroundStyle(Palette.secondary)
                .accessibilityIdentifier("protection-last-scan")
        }
        if let f = model.keepFailure { Banner(kind: .note, text: f).frame(maxWidth: 480) }
    }
}

/// Opens the list of the quarantine: beside the other buttons of the title, or under the start button.
struct ProtectionQuarantineButton: View {
    let show: () -> Void
    var body: some View {
        Button { show() } label: { Text(QuarantineText.open) }
            .buttonStyle(PillButtonStyle(prominent: false))
            .fixedSize()
            .testMark("protection-quarantine", "button")
    }
}

/// The best result: the sign, the words in the size of a title, the time, and what could not be read.
struct ProtectionClean: View {
    /// The room of the sign, so that the lines stand under the title.
    private static let sign: CGFloat = 28
    var line: String?
    var quiet: String?

    var body: some View {
        VStack(alignment: .leading, spacing: Gap.xs) {
            HStack(alignment: .center, spacing: Gap.sm) {
                Image(systemName: "checkmark.shield").font(Typo.art(24)).foregroundStyle(Palette.good)
                    .frame(width: Self.sign)
                    .accessibilityHidden(true)
                Text(ProtectText.cleanTitle).font(Typo.title).foregroundStyle(Palette.text)
                    .testMark("protection-clean", ProtectText.cleanTitle)
            }
            Group {
                if let line {
                    Text(line).font(Typo.lead).foregroundStyle(Palette.secondary).fixedSize(horizontal: false, vertical: true)
                }
                if let quiet {
                    Text(quiet).font(Typo.caption).foregroundStyle(Palette.secondary).fixedSize(horizontal: false, vertical: true)
                }
            }
            .padding(.leading, Self.sign + Gap.sm)
        }
        .frame(maxWidth: Metrics.readable, alignment: .leading)
        .accessibilityElement(children: .combine)
    }
}

/// The quiet ways of the page, always in this place and order: the quarantine where the title has no room for it, the kept
/// files, the check of one file, and under them the list of the kept files while it is open.
struct ProtectionWays: View {
    let model: ProtectionModel
    var found: MonitorFoundModel? = nil
    var centred = false
    /// Nil where the title of the page has the button.
    var openQuarantine: (() -> Void)? = nil

    var body: some View {
        VStack(alignment: .leading, spacing: Gap.s) {
            HStack(spacing: Gap.s) {
                if let openQuarantine { ProtectionQuarantineButton(show: openQuarantine) }
                ProtectionKeptButton(model: model, found: found)
                if model.offersCheck, found?.lost == nil {
                    Button { ProtectionFilePicker.choose(model) } label: { Text(ProtectText.checkFile) }
                        .buttonStyle(ChipButtonStyle())
                        .fixedSize()
                        .recordFrame("protection-check")
                        .testMark("protection-check", "button")
                }
            }
            .frame(maxWidth: .infinity, alignment: centred ? .center : .leading)
            if let line = model.checkLine {
                Text(line).font(Typo.caption).foregroundStyle(Palette.secondary)
                    .fixedSize(horizontal: false, vertical: true)
                    .frame(maxWidth: .infinity, alignment: centred ? .center : .leading)
                    .testMark("protection-check-line", line)
            }
            ProtectionKeptFiles(model: model, found: found)
        }
    }
}

/// The file, folder or app of a check, from the system's Open panel. It gives a path and nothing else.
enum ProtectionFilePicker {
    @MainActor static func choose(_ model: ProtectionModel) {
        let panel = NSOpenPanel()
        panel.canChooseFiles = true
        panel.canChooseDirectories = true
        panel.allowsMultipleSelection = false
        panel.canCreateDirectories = false
        panel.resolvesAliases = false
        panel.prompt = ProtectText.checkPrompt
        panel.message = ProtectText.checkPanel
        guard panel.runModal() == .OK else { return }
        let paths = paths(panel.urls)
        Task { await model.checkItems(paths) }
    }

    /// The paths of what was chosen or dropped; an address that is no file gives an empty one, which the model refuses.
    static func paths(_ urls: [URL]) -> [String] {
        urls.map { $0.isFileURL ? (($0 as NSURL).filePathURL ?? $0).path : "" }
    }
}

/// The row of real-time protection with this page's scan. Nothing where there is no monitor.
struct ProtectionMonitorRow: View {
    let model: ProtectionModel
    let turnOn: () -> Void

    var body: some View {
        if let monitor = model.monitor {
            MonitorRowView(monitor: monitor, helper: model.helper, turnOn: turnOn,
                           scan: { Task { await model.scan() } })
        }
    }
}

// MARK: The scanning page

/// As the Overview's scanning page: the pulse, the title, the count as the large figure, the folder being checked
/// on one quiet line, and Stop in the bottom bar.
struct ProtectionScanningView: View {
    let model: ProtectionModel

    var body: some View {
        VStack(spacing: 0) {
            Scroller {
                header
                    .frame(maxWidth: 760, alignment: .leading)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .padding(.horizontal, Metrics.pageEdge).pageTop().padding(.bottom, Gap.l)
            }
            bar
        }
    }

    private var header: some View {
        HStack(alignment: .center, spacing: Gap.l) {
            ScanPulse(symbol: "shield")
                .scaleEffect(0.52).frame(width: 130, height: 130)
            VStack(alignment: .leading, spacing: Gap.xs) {
                Text(model.isCheck ? ProtectText.checkingTitle(model.checkedName) : ProtectText.scanningTitle)
                    .font(Typo.title).foregroundStyle(Palette.text).lineLimit(2).truncationMode(.middle)
                    .testMark("protection-scanning", model.checkedName)
                if let p = model.progress {
                    let f = ProtectText.filesFigure(p.files)
                    HStack(alignment: .firstTextBaseline, spacing: Gap.s) {
                        Text(f.digits).font(Typo.hero).foregroundStyle(Palette.text)
                        Text(f.unit).font(Typo.heroUnit).foregroundStyle(Palette.secondary)
                    }
                    .lineLimit(1)
                    .accessibilityElement(children: .combine)
                    .accessibilityLabel(ProtectText.filesChecked(p.files))
                    .accessibilityIdentifier("protection-files")
                } else {
                    LookingFigure()
                }
                // One line that never sets the width of the page: cut in the middle, a space while there is none.
                Text(placeLine).font(Typo.path).foregroundStyle(Palette.secondary)
                    .lineLimit(1).truncationMode(.middle)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .accessibilityIdentifier("protection-place")
            }
            .frame(maxWidth: .infinity, minHeight: 100, alignment: .leading)
        }
    }

    private var placeLine: String {
        guard let place = model.progress?.place, !place.isEmpty else { return " " }
        return ProtectText.checkingPlace(place)
    }

    /// As wide as the word it shows, as on the scan of the Overview: no room is kept for "Stopping".
    private var stop: some View {
        let title = model.isStopping ? "Stopping" : ProtectText.stop
        return Button { Task { await model.stop() } } label: {
            if model.isStopping {
                BusyLabel(title: "", busyTitle: "Stopping\u{2026}", busy: true)
            } else {
                Text(title).lineLimit(1)
            }
        }
        .buttonStyle(PillButtonStyle(prominent: false))
        .disabled(model.isStopping)
        .keyboardShortcut(.cancelAction)
        .accessibilityLabel(title)
        .testMark("stop-label", title)
    }

    private var bar: some View {
        BottomBar(first: model.isCheck ? ProtectText.checkReads : ProtectText.scanChangesNothing) {
            stop.recordFrame("protection-stop")
        }
    }
}

// MARK: The list

enum ProtectionNames {
    /// The name of a finding: the last part of its path, or what the engine calls it when there is no file.
    static func name(path: String, family: String?, fallback: String) -> String {
        if !path.isEmpty { return DisplayText.safe((path as NSString).lastPathComponent) }
        if let family, !family.isEmpty { return DisplayText.safe(family) }
        return DisplayText.safe(fallback)
    }
}

/// The findings, one card per group, then what needs the helper.
struct ProtectionFindings: View {
    let model: ProtectionModel

    private var busy: Bool { model.phase == .planning || model.phase == .running }

    var body: some View {
        VStack(alignment: .leading, spacing: Gap.m) {
            if model.groups.isEmpty, let r = model.result, r.verdict == "clean" || !model.isCheck, let line = ProtectText.lookedAt(r) {
                Text(line).font(Typo.body).foregroundStyle(Palette.secondary)
                    .fixedSize(horizontal: false, vertical: true)
                    .frame(maxWidth: Metrics.readable, alignment: .leading)
                    .testMark("protection-looked-at", line)
            }
            ForEach(model.groups, id: \.0) { group, findings in
                ProtectionGroupCard(model: model, group: group, findings: findings)
            }
            .disabled(busy)
            ProtectionHelperSection(model: model)
            if model.isCheck, let r = model.result {
                lines(ProtectText.notChecked, ProtectText.unreadLines(r), font: Typo.path, mark: "protection-unread")
                lines(ProtectText.checkNotes, ProtectText.noteLines(r), font: Typo.body, mark: "protection-notes")
            }
        }
    }

    /// What a check did not read, and what the engine says about it. A quiet card, nothing when there is none.
    @ViewBuilder private func lines(_ title: String, _ all: [String], font: Font, mark: String) -> some View {
        if !all.isEmpty {
            VStack(alignment: .leading, spacing: Gap.s) {
                SectionTitle(title: title)
                ForEach(all, id: \.self) { line in
                    Text(line).font(font).foregroundStyle(Palette.secondary).textSelection(.enabled)
                        .fixedSize(horizontal: false, vertical: true)
                }
            }
            .padding(Gap.m).frame(maxWidth: .infinity, alignment: .leading).tile()
            .testMark(mark, all.joined(separator: "|"))
        }
    }
}

/// One group as a card. A head carries no warning: only a program that runs now does, on its own row.
struct ProtectionGroupCard: View {
    let model: ProtectionModel
    let group: ProtectGroup
    let findings: [ProtectFinding]

    var body: some View {
        VStack(alignment: .leading, spacing: Gap.sm) {
            SectionTitle(title: ProtectText.groupTitle(group), detail: findings.count == 1 ? "1 item" : "\(findings.count) items")
            ListCard(findings, bare: true) { ProtectionRow(model: model, finding: $0) }
                .padding(.horizontal, -Gap.s)
        }
        .padding(Gap.m)
        .frame(maxWidth: .infinity, alignment: .leading)
        .tile()
    }
}

/// The bottom bar of the list: Quarantine or Delete permanently, and the one action button.
struct ProtectionActionBar: View {
    let model: ProtectionModel

    private var busy: Bool { model.phase == .planning || model.phase == .running }

    private var choice: some View {
        SegmentedGroup {
            ChipChoice(title: ProtectText.choice(.quarantine), chosen: !model.deletePermanently) { model.setDeletePermanently(false) }
            ChipChoice(title: ProtectText.choice(.deletePermanently), chosen: model.deletePermanently) { model.setDeletePermanently(true) }
        }
        .fixedSize(horizontal: true, vertical: false)
        .disabled(busy)
    }

    var body: some View {
        BottomBar {
            if model.showsDryRunSwitch { DryRunSwitch(model: model) }
            ViewThatFits(in: .horizontal) {
                HStack(spacing: Gap.sm) {
                    choice
                    Text(ProtectText.choiceLine(deletePermanently: model.deletePermanently)).font(Typo.small)
                        .foregroundStyle(Palette.secondary).lineLimit(1).fixedSize()
                }
                // No room between the two: the line's own leading parts them, and the bar keeps 8 above and below.
                VStack(alignment: .leading, spacing: 0) {
                    choice
                    Text(ProtectText.choiceLine(deletePermanently: model.deletePermanently)).font(Typo.small)
                        .foregroundStyle(Palette.secondary).lineLimit(2).fixedSize(horizontal: false, vertical: true)
                }
            }
        } actions: {
            if busy && !model.helperBusy {
                HStack(spacing: Gap.s) {
                    Spinner().scaleEffect(0.4).frame(width: 20, height: 20)
                    Text(model.phase == .running ? ProtectText.running : ProtectText.planning)
                        .font(Typo.body).foregroundStyle(Palette.secondary)
                }
            } else if !busy {
                let label = model.actionTitle
                Button { Task { await model.makePlan() } } label: { Text(label) }
                    .buttonStyle(PermanentAwareStyle(warning: model.deletePermanently && !model.ticked.isEmpty))
                    .disabled(!model.canAct)
                    .accessibilityLabel(label)
                    .recordFrame("protection-act")
            }
        }
    }
}

struct ProtectionRow: View {
    let model: ProtectionModel
    let finding: ProtectFinding

    var body: some View {
        let kept = model.kept.contains(finding.id)
        let ticked = model.ticked.contains(finding.id)
        let left = kept ? nil : model.leftAlone(finding)
        HStack(alignment: .center, spacing: Gap.m) {
            // The run leaves this item alone, so words say why. It has a circle only when the helper can take it: the
            // tick is what brings the item to the helper, so the person must be able to take it off. A kept item cannot
            // be chosen: it has no circle either.
            if kept || (left != nil && (left != ProtectionModel.needsHelper || !model.helperReady)) {
                Color.clear.frame(width: TickBox.target, height: TickBox.target).accessibilityHidden(true)
            } else {
                Button { model.toggle(finding.id) } label: { TickBox(state: ticked ? .on : .off, enabled: !kept) }
                    .buttonStyle(.plain)
                    .disabled(kept)
                    .accessibilityLabel(ProtectionNames.name(path: finding.path, family: finding.family, fallback: finding.id))
                    .accessibilityValue(ticked ? "ticked" : "not ticked")
                    .recordFrame("protection-tick:\(finding.id)")
            }
            VStack(alignment: .leading, spacing: 3) {
                HStack(spacing: Gap.s) {
                    Text(ProtectionNames.name(path: finding.path, family: finding.family, fallback: finding.id))
                        .font(Typo.rowTitle).foregroundStyle(Palette.text).lineLimit(1).truncationMode(.middle)
                    // The one warning of the list: this program runs now.
                    if finding.running {
                        StatusChip(text: "Running", symbol: "exclamationmark.triangle", tint: Palette.warn)
                    }
                }
                if !finding.path.isEmpty {
                    Text(DisplayText.safe(finding.path)).font(Typo.path).foregroundStyle(Palette.tertiary)
                        .lineLimit(1).truncationMode(.middle).textSelection(.enabled).help(DisplayText.safe(finding.path))
                }
                let why = ProtectText.why(finding)
                Text(why).font(Typo.caption).foregroundStyle(Palette.text).lineLimit(2)
                    .fixedSize(horizontal: false, vertical: true)
                    .testMark("protection-why:\(finding.id)", why)
                if let rule = ProtectText.rule(finding) {
                    Text(rule).font(Typo.caption).foregroundStyle(Palette.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                        .testMark("protection-rule:\(finding.id)", rule)
                }
                let detail = ProtectText.detail(finding)
                if !detail.isEmpty {
                    Text(detail).font(Typo.caption).foregroundStyle(Palette.secondary).lineLimit(1)
                }
                if let code = left {
                    StatusChip(text: ProtectText.reason(code))
                        .testMark("protection-left:\(finding.id)", ProtectText.reason(code))
                }
            }
            Spacer(minLength: Gap.s)
            if kept {
                Text(ProtectText.isKept).font(Typo.small).foregroundStyle(Palette.secondary)
            }
            // A plain button, not a menu: one choice at a time, and it draws the same in every picture.
            Button(kept ? ProtectText.doNotKeep : ProtectText.choice(.keep)) { model.setKeep(finding.id, !kept) }
                .buttonStyle(ChipButtonStyle())
                .recordFrame("protection-keep:\(finding.id)")
        }
        .padding(.horizontal, Gap.s).padding(.vertical, Gap.s)
        .frame(maxWidth: .infinity, alignment: .leading)
        .rowCard(interactive: false)
    }
}


// MARK: The confirmation

struct ProtectionConfirmDialog: View {
    let model: ProtectionModel
    let plan: ProtectPlanDoneEvent
    /// Set where another model owns the action: its yes and its no, and a line it has to say.
    var confirm: (() async -> Void)? = nil
    var cancel: (() -> Void)? = nil
    var note: String? = nil

    private func yes() {
        Task { if let confirm { await confirm() } else { await model.confirm() } }
    }

    private var acted: [ProtectPlanItem] { plan.items.filter { $0.refused == nil && $0.choice != .keep } }
    private var refused: [ProtectPlanItem] { plan.items.filter { $0.refused != nil } }
    private var kept: [ProtectPlanItem] { plan.items.filter { $0.refused == nil && $0.choice == .keep } }

    /// True when the plan itself deletes something for good. The engine's count decides, not the choice.
    private var deletes: Bool { plan.deleteCount > 0 }
    /// True when the plan has nothing to act on and nothing to keep.
    private var nothingToDo: Bool { acted.isEmpty && kept.isEmpty }

    private var title: String {
        if deletes { return ProtectText.deleteTitle(plan.deleteCount) }
        if nothingToDo { return ProtectText.nothingTitle(refused.count) }
        if acted.isEmpty { return ProtectText.keepTitle(kept.count) }
        return ProtectText.quarantineTitle(acted.count)
    }

    private var button: String {
        // A plan that deletes for good says so on its button, with the plan's own count.
        ProtectText.action(deleted: plan.deleteCount, quarantined: max(0, acted.count - plan.deleteCount), kept: kept.count)
    }

    var body: some View {
        let cancel = self.cancel ?? { model.cancelPlan() }
        DialogOverlay(width: 600) {
            VStack(alignment: .leading, spacing: Gap.m) {
                Text(title).font(Typo.dialogTitle).foregroundStyle(Palette.text).fixedSize(horizontal: false, vertical: true)
                    .accessibilityAddTraits(.isHeader)
                if model.planDry {
                    Text(ProtectText.dryRunQuestion).font(Typo.bodyMedium).foregroundStyle(Palette.text)
                        .testMark("protection-dry-run", ProtectText.dryRunQuestion)
                }
                if deletes {
                    HStack(alignment: .firstTextBaseline, spacing: Gap.xs) {
                        Image(systemName: "exclamationmark.triangle").font(Typo.icon(.l)).accessibilityHidden(true)
                        Text(ProtectText.deleteBody(plan.deleteCount, size: plan.deleteSize)).font(Typo.heading)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                    .foregroundStyle(Palette.warn)
                }
                if acted.count > plan.deleteCount {
                    Text(ProtectText.quarantineBody(acted.count - plan.deleteCount)).font(Typo.body).foregroundStyle(Palette.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                }
                Scroller {
                    VStack(alignment: .leading, spacing: Gap.m) {
                        if !acted.isEmpty { list(acted, showChoice: deletes && plan.deleteCount < acted.count) }
                        if !refused.isEmpty {
                            VStack(alignment: .leading, spacing: Gap.xs) {
                                Text(ProtectText.notDoneTitle).font(Typo.rowTitle).foregroundStyle(Palette.text)
                                list(refused, showChoice: false)
                            }
                        }
                        if !kept.isEmpty {
                            VStack(alignment: .leading, spacing: Gap.xs) {
                                Text(ProtectText.keptTitle(kept.count)).font(Typo.rowTitle).foregroundStyle(Palette.text)
                                list(kept, showChoice: false)
                            }
                        }
                    }
                }
                .frame(maxHeight: 300)
                if let note {
                    Text(note).font(Typo.caption).foregroundStyle(Palette.secondary)
                        .testMark("protection-owner-line", note)
                }
                DialogButtons {
                    // Cancel is the cancel key. There is no default key: Return answers nothing here.
                    Button(ProtectText.cancel, action: cancel)
                        .buttonStyle(PillButtonStyle(prominent: false)).keyboardShortcut(.cancelAction)
                        .dialogFirstFocus()
                        .recordFrame("protection-cancel")
                } main: {
                    if deletes {
                        Button { yes() } label: { Text(button) }
                            .buttonStyle(WarningButtonStyle())
                            .disabled(!model.canConfirmDelete)
                            .accessibilityLabel(button)
                            .accessibilityHint(model.canConfirmDelete ? "" : "Available in a moment")
                            .recordFrame("protection-confirm")
                    } else {
                        Button { yes() } label: { Text(button) }
                            .buttonStyle(PillButtonStyle())
                            .disabled(nothingToDo)
                            .accessibilityLabel(button)
                            .recordFrame("protection-confirm")
                    }
                }
            }
        }
        .task(id: model.armedFrom) {
            // The button works once the confirmation has been on screen for a moment.
            try? await Task.sleep(for: .milliseconds(Int(ModuleModel.armAfter * 1000) + 20))
            model.refreshArming()
        }
    }

    private func list(_ items: [ProtectPlanItem], showChoice: Bool) -> some View {
        VStack(alignment: .leading, spacing: Gap.xs) {
            ForEach(items, id: \.findingID) { item in
                HStack(alignment: .firstTextBaseline, spacing: Gap.s) {
                    VStack(alignment: .leading, spacing: 1) {
                        Text(ProtectionNames.name(path: item.path, family: item.family, fallback: item.findingID))
                            .font(Typo.bodyMedium).foregroundStyle(Palette.text).lineLimit(1)
                        if let target = item.target, !target.isEmpty, target != item.path {
                            Text(DisplayText.safe(target)).font(Typo.path).foregroundStyle(Palette.tertiary)
                                .lineLimit(1).truncationMode(.middle).textSelection(.enabled)
                        } else if !item.path.isEmpty {
                            Text(DisplayText.safe(item.path)).font(Typo.path).foregroundStyle(Palette.tertiary)
                                .lineLimit(1).truncationMode(.middle).textSelection(.enabled)
                        }
                    }
                    Spacer(minLength: Gap.s)
                    if let code = item.refused {
                        Text(ProtectText.refusal(code, line: item.line)).font(Typo.small).foregroundStyle(Palette.secondary)
                            .fixedSize(horizontal: false, vertical: true)
                    } else if showChoice {
                        Text(ProtectText.choice(item.choice)).font(Typo.small)
                            .foregroundStyle(item.choice == .deletePermanently ? Palette.warn : Palette.secondary)
                    }
                }
            }
        }
        .padding(Gap.sm).frame(maxWidth: .infinity, alignment: .leading)
        .background(RoundedRectangle(cornerRadius: Radius.small, style: .continuous).fill(Palette.well))
    }
}

// MARK: The result

/// The sign before a line of the report: done, or something to read.
struct ProtectionResultSign: View {
    let done: Bool
    var body: some View {
        Image(systemName: done ? "checkmark.circle" : "info.circle").font(Typo.icon(.l))
            .foregroundStyle(done ? Palette.good : Palette.secondary)
            .accessibilityHidden(true)
    }
}

struct ProtectionDone: View {
    let model: ProtectionModel

    /// The helper's results of findings that have no row of the person's run: they get a row of their own.
    private var rootOnly: [ProtectRootResultEvent] {
        let mine = Set(model.results.map(\.findingID))
        return model.rootResults.filter { !mine.contains($0.findingID) }
    }

    var body: some View {
        VStack(alignment: .leading, spacing: Gap.m) {
            if model.stoppedEarly {
                Text(ProtectText.stoppedEarly).font(Typo.body).foregroundStyle(Palette.text)
                    .fixedSize(horizontal: false, vertical: true)
                    .testMark("protection-stopped-early", ProtectText.stoppedEarly)
            }
            if let s = model.summary, s.dryRun {
                Text(ProtectText.dryLine(model.results.map { ($0.choice, $0.state) }, done: s.done))
                    .font(Typo.lead).foregroundStyle(Palette.text).fixedSize(horizontal: false, vertical: true)
                    .accessibilityIdentifier("protection-result")
            } else if let s = model.summary {
                HStack(alignment: .firstTextBaseline, spacing: Gap.s) {
                    ProtectionResultSign(done: s.done > 0 && s.refused == 0 && s.failed == 0)
                    Text(ProtectText.doneLine(model.results.map { ($0.choice, $0.state) }, done: s.done, refused: s.refused, failed: s.failed))
                        .font(Typo.lead).foregroundStyle(Palette.text)
                        .fixedSize(horizontal: false, vertical: true)
                        .accessibilityIdentifier("protection-result")
                }
            }
            if let s = model.rootSummary {
                let results = model.rootResults.map { (choice: ProtectChoice.quarantine, state: $0.state) }
                let line = s.dryRun ? ProtectText.dryLine(results, done: s.done)
                    : ProtectText.doneLine(results, done: s.done, refused: s.refused, failed: s.failed)
                Text(model.summary == nil ? line : ProtectText.withHelper(line))
                    .font(model.summary == nil ? Typo.lead : Typo.body).foregroundStyle(Palette.text)
                    .accessibilityIdentifier("protection-helper-result")
            }
            if !model.results.isEmpty || !rootOnly.isEmpty {
                ListCard(rows, id: \.id) { row($0) }
            }
            ProtectionHelperSection(model: model)
        }
    }

    private struct Row { var id: String; var name: String; var line: String; var state: String; var reason: String?; var root: ProtectRootResultEvent? }

    private var rows: [Row] {
        model.results.enumerated().map { i, r in
            Row(id: "run-\(i)", name: ProtectionNames.name(path: r.path, family: nil, fallback: r.findingID), line: r.line,
                state: r.state, reason: r.reason, root: model.rootResults.last { $0.findingID == r.findingID })
        } + rootOnly.enumerated().map { i, r in
            Row(id: "helper-\(i)", name: ProtectionNames.name(path: r.path, family: nil, fallback: r.findingID),
                line: ProtectText.helperLine(line: r.line, code: r.reason), state: r.state, reason: r.reason, root: nil)
        }
    }

    private func row(_ r: Row) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: Gap.s) {
            ProtectionResultSign(done: r.state == "done" || r.root?.state == "done")
            VStack(alignment: .leading, spacing: Gap.xxs) {
                Text(r.name).font(Typo.rowTitle).foregroundStyle(Palette.text).lineLimit(1).truncationMode(.middle)
                if !r.line.isEmpty {
                    Text(DisplayText.safe(r.line)).font(Typo.caption).foregroundStyle(Palette.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                }
                if let root = r.root {
                    Text(ProtectText.helperLine(line: root.line, code: root.reason)).font(Typo.caption)
                        .foregroundStyle(Palette.secondary).fixedSize(horizontal: false, vertical: true)
                }
            }
            Spacer(minLength: Gap.s)
            if r.root == nil, r.state == "refused" || r.state == "failed" {
                Text(ProtectText.reason(r.reason ?? "")).font(Typo.small).foregroundStyle(Palette.secondary)
            }
        }
        .padding(.horizontal, Gap.m).padding(.vertical, Gap.s).frame(minHeight: Metrics.rowTwo)
        .rowCard(interactive: false)
        .accessibilityElement(children: .combine)
    }
}

// MARK: Removal with the helper

/// Under the list: the findings that need Preen's helper, said quietly, and the one button that removes them.
struct ProtectionHelperSection: View {
    let model: ProtectionModel
    @Environment(\.openSettings) private var openSettings

    /// As the row of real-time protection: turn the helper on from here, or send the person to Settings.
    private func setUp() {
        if let helper = model.helper { Task { await helper.installHelper() } } else { openSettings() }
    }

    var body: some View {
        if model.helperBusy {
            HStack(spacing: Gap.s) {
                Spinner().scaleEffect(0.4).frame(width: 20, height: 20)
                Text(model.phase == .running ? ProtectText.helperRunning : ProtectText.planning)
                    .font(Typo.body).foregroundStyle(Palette.secondary)
                if model.phase == .planning {
                    Spacer(minLength: Gap.s)
                    StopButton(title: ProtectText.stop, stopping: model.isStopping) { Task { await model.stop() } }
                        .recordFrame("protection-stop")
                }
            }
        } else if !model.helperPicks.isEmpty || !model.rootNotes.isEmpty {
            VStack(alignment: .leading, spacing: Gap.s) {
                if !model.helperPicks.isEmpty {
                    if model.offersHelperRemoval {
                        HStack(spacing: Gap.m) {
                            Text(ProtectText.helperItems(model.helperPicks.count)).font(Typo.body)
                                .foregroundStyle(Palette.secondary)
                                .accessibilityIdentifier("protection-helper-line")
                            Spacer(minLength: Gap.s)
                            Button { Task { await model.planWithHelper() } } label: { Text(ProtectText.removeWithHelper) }
                                .buttonStyle(PillButtonStyle(prominent: false))
                                .disabled(!model.canRemoveWithHelper)
                                .recordFrame("protection-helper-remove")
                        }
                    } else {
                        HStack(spacing: Gap.m) {
                            Text(ProtectText.helperNeeded(model.helperPicks.count)).font(Typo.body).foregroundStyle(Palette.secondary)
                                .fixedSize(horizontal: false, vertical: true)
                                .accessibilityIdentifier("protection-helper-line")
                            Spacer(minLength: Gap.s)
                            if !model.helperReady {
                                Button { setUp() } label: { Text(ProtectText.setUpHelper) }
                                    .buttonStyle(PillButtonStyle(prominent: false))
                                    .fixedSize()
                                    .disabled(model.helper?.busy == true)
                                    .recordFrame("protection-helper-set-up")
                            }
                        }
                        if !model.helperReady, let message = model.helper?.message {
                            Text(message).font(Typo.caption).foregroundStyle(Palette.secondary)
                                .fixedSize(horizontal: false, vertical: true)
                        }
                    }
                }
                ForEach(Array(model.rootNotes.enumerated()), id: \.offset) { _, item in
                    VStack(alignment: .leading, spacing: 1) {
                        Text(ProtectionNames.name(path: item.target.isEmpty ? item.path : item.target, family: nil,
                                                  fallback: item.findingID))
                            .font(Typo.bodyMedium).foregroundStyle(Palette.text).lineLimit(1)
                        Text(ProtectText.helperLine(line: item.line, code: item.refused)).font(Typo.caption)
                            .foregroundStyle(Palette.secondary).fixedSize(horizontal: false, vertical: true)
                    }
                }
            }
            .padding(Gap.m).frame(maxWidth: .infinity, alignment: .leading).tile()
        }
    }
}

/// The confirmation of the helper's plan. Calm: every fact it must state, in plain words, no warning look.
struct ProtectionHelperConfirmDialog: View {
    let model: ProtectionModel
    let plan: ProtectRootPlanDoneEvent
    var confirm: (() async -> Void)? = nil
    var cancel: (() -> Void)? = nil

    var body: some View {
        let runs = plan.runs
        let refused = plan.refusedItems
        DialogOverlay(width: 600) {
            VStack(alignment: .leading, spacing: Gap.m) {
                Text(ProtectText.helperTitle(runs)).font(Typo.dialogTitle).foregroundStyle(Palette.text)
                    .accessibilityAddTraits(.isHeader)
                    .fixedSize(horizontal: false, vertical: true)
                VStack(alignment: .leading, spacing: Gap.xs) {
                    if model.planDry {
                        Text(ProtectText.dryRunQuestion).font(Typo.bodyMedium).foregroundStyle(Palette.text)
                            .testMark("protection-helper-dry-run", ProtectText.dryRunQuestion)
                    }
                    Text(ProtectText.helperBody(runs)).font(Typo.body).foregroundStyle(Palette.secondary)
                    if let effects = ProtectText.helperEffects(runs) {
                        Text(effects).font(Typo.body).foregroundStyle(Palette.secondary)
                    }
                }
                .fixedSize(horizontal: false, vertical: true)
                if runs.count != 1 {
                    Scroller {
                        VStack(alignment: .leading, spacing: Gap.xs) {
                            ForEach(Array(runs.enumerated()), id: \.offset) { _, item in
                                Text(ProtectText.helperName(item)).font(Typo.bodyMedium).foregroundStyle(Palette.text)
                                    .lineLimit(1).truncationMode(.middle)
                            }
                        }
                        .padding(Gap.sm).frame(maxWidth: .infinity, alignment: .leading)
                        .background(RoundedRectangle(cornerRadius: Radius.small, style: .continuous).fill(Palette.well))
                    }
                    .frame(maxHeight: 160)
                }
                if !refused.isEmpty {
                    Scroller {
                        VStack(alignment: .leading, spacing: Gap.xs) {
                            Text(ProtectText.notDoneTitle).font(Typo.rowTitle).foregroundStyle(Palette.text)
                            ForEach(Array(refused.enumerated()), id: \.offset) { _, item in
                                VStack(alignment: .leading, spacing: 1) {
                                    Text(ProtectionNames.name(path: item.target.isEmpty ? item.path : item.target,
                                                              family: nil, fallback: item.findingID))
                                        .font(Typo.bodyMedium).foregroundStyle(Palette.text).lineLimit(1)
                                    Text(ProtectText.helperLine(line: item.line, code: item.refused)).font(Typo.caption)
                                        .foregroundStyle(Palette.secondary).fixedSize(horizontal: false, vertical: true)
                                }
                            }
                        }
                        .padding(Gap.sm).frame(maxWidth: .infinity, alignment: .leading)
                        .background(RoundedRectangle(cornerRadius: Radius.small, style: .continuous).fill(Palette.well))
                    }
                    .frame(maxHeight: 200)
                }
                if let line = model.ownerLine {
                    Text(line).font(Typo.caption).foregroundStyle(Palette.secondary)
                        .testMark("protection-helper-owner-line", line)
                }
                DialogButtons {
                    // Cancel is the cancel key. There is no default key: Return answers nothing here.
                    Button(ProtectText.cancel) { if let cancel { cancel() } else { model.cancelPlan() } }
                        .buttonStyle(PillButtonStyle(prominent: false)).keyboardShortcut(.cancelAction)
                        .dialogFirstFocus()
                        .recordFrame("protection-helper-cancel")
                } main: {
                    Button { Task { if let confirm { await confirm() } else { await model.confirmWithHelper() } } } label: { Text(ProtectText.remove) }
                        .buttonStyle(PillButtonStyle())
                        .disabled(model.askingOwner)
                        .recordFrame("protection-helper-confirm")
                }
            }
        }
    }
}

/// Takes dropped files. A still drawing leaves it out: the system draws a stand-in over the page for it.
private struct TakesFiles: ViewModifier {
    let drop: ([URL]) -> Bool
    let over: (Bool) -> Void
    @Environment(\.staticRender) private var staticRender

    func body(content: Content) -> some View {
        if staticRender { content } else {
            content.dropDestination(for: URL.self) { urls, _ in drop(urls) } isTargeted: { over($0) }
        }
    }
}
