import SwiftUI
import PreenKit

/// The review screen of the applications module: one row per app, with its
/// parts under a disclosure, and the leftovers of removed apps. It lists apps
/// and sends the choices to `ModuleModel`; it decides nothing.
struct AppsReviewView: View {
    /// The search text, the filter and the sort are the model's, so they
    /// outlive this view.
    @Bindable var model: ModuleModel
    @State private var showNotes = false
    @State private var searchFocused = false
    /// Tells a test whether this is still the same view after a dialog came and went.
    @State private var instance = UUID().uuidString
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    private var query: String { model.appQuery }

    var body: some View {
        let listing = model.appListing
        let allApps = listing.allApps
        let apps = listing.apps
        let leftovers = listing.leftovers
        let others = listing.others
        let leftoverNames = listing.leftoverNames
        VStack(spacing: 0) {
            header
            // The leftover permissions are listed under Permissions: here is a card that leads there.
            if model.appFilter == .leftovers, let perms = model.permissions, perms.leftoversEnabled {
                LeftoverPermissionsLink(model: perms) { model.appFilter = .permissions }.padding(.bottom, Gap.s)
            }
            if model.appFilter == .permissions, let perms = model.permissions {
                PermissionsView(model: perms)
            } else if listing.entriesEmpty && (others.isEmpty || model.appFilter != .all) {
                Text(emptyText).font(Typo.lead).foregroundStyle(Palette.secondary)
                    .multilineTextAlignment(.center).padding(Gap.xl)
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
            } else {
                Scroller {
                    RowStack {
                        if let n = model.planNotice { Banner(kind: .note, text: n).padding(.bottom, Gap.xs) }
                        if model.rootPartMissing {
                            RootPartLine { Task { await model.scan() } }.padding(.bottom, Gap.xs)
                        }
                        if !model.listedNotes.isEmpty { notes }
                        if !query.isEmpty {
                            Text(apps.isEmpty ? "No app matches the search."
                                 : "\(apps.count) of \(Format.count(allApps.count, "app", "apps")) match the search.")
                                .font(Typo.caption).foregroundStyle(Palette.secondary).padding(.horizontal, Gap.xs)
                        }
                        ForEach(apps) { AppRowView(model: model, row: $0) }
                        if !leftovers.isEmpty {
                            LeftoverHeader(model: model, count: leftovers.count,
                                           bytes: leftovers.reduce(0) { $0 + $1.sizeOnDisk })
                            ForEach(leftovers, id: \.id) { LeftoverRowView(model: model, item: $0, name: leftoverNames[$0.id]) }
                        }
                        if model.appFilter == .all, !others.isEmpty {
                            SectionTitle(title: "Not sure which app",
                                         detail: "Files Preen found but could not tie to one app. Select each yourself.")
                                .padding(.top, Gap.m).padding(.horizontal, Gap.xs)
                            ForEach(others, id: \.id) { LeftoverRowView(model: model, item: $0, name: leftoverNames[$0.id]) }
                        }
                    }
                    .padding(.horizontal, Gap.l).padding(.vertical, Gap.s)
                }
            }
            Divider().overlay(Palette.hairline)
            // The permissions list has nothing to select or clean: it keeps only the way back.
            if model.appFilter == .permissions, model.permissions != nil { backBar } else { footer }
        }
        .testMark("apps-review-instance", instance)
        .disabled(model.permissions?.reset != nil)
        .overlay {
            if let perms = model.permissions, let r = perms.reset { ResetPermissionsDialog(model: perms, state: r) }
        }
    }

    private var emptyText: String {
        switch model.appFilter {
        case .all: "No apps were found."
        case .unused: "No app has been left unopened for six months. An app whose last opening is unknown is not counted."
        case .leftovers: "Nothing was left behind by deleted apps."
        case .permissions: "No permissions were read."
        }
    }

    private var filterGroup: some View {
        SegmentedGroup {
            ForEach(AppFilter.allCases.filter { $0 != .permissions || model.permissions != nil }) { f in
                ChipChoice(title: f.title, chosen: model.appFilter == f) { model.appFilter = f }
            }
        }
        .fixedSize(horizontal: true, vertical: false)
    }

    @ViewBuilder private var sortChoice: some View {
        if model.appFilter != .permissions {
            Text("Sort by").font(Typo.caption).foregroundStyle(Palette.secondary)
            SegmentedGroup {
                ForEach(AppSort.allCases) { s in
                    ChipChoice(title: s.rawValue, chosen: model.appSort == s) { model.appSort = s }
                }
            }
            .fixedSize(horizontal: true, vertical: false)
        }
    }

    private var header: some View {
        VStack(alignment: .leading, spacing: Gap.cozy) {
            HStack(alignment: .firstTextBaseline, spacing: Gap.m) {
                CategoryTile(CategorySymbol.module(model.id), size: TileSide.header)
                Text(ModuleNames.name(for: model.id, fallback: model.title)).font(Typo.title).foregroundStyle(Palette.text)
                Spacer(minLength: Gap.m)
                SearchField(prompt: "Search apps", text: $model.appQuery, focus: $searchFocused,
                            onEscape: { model.closeReview() })
                    .frame(maxWidth: 290)
                    .recordFrame("apps-search")
            }
            Text("Select an app to uninstall it. Choose Reset to remove only its data and keep the app. Both go to the Trash.")
                .font(Typo.body).foregroundStyle(Palette.secondary)
            // One line when the window is wide; when it is narrow the sort choice takes a line of its own.
            ViewThatFits(in: .horizontal) {
                HStack(spacing: Gap.s) {
                    filterGroup
                    Spacer(minLength: Gap.m)
                    sortChoice
                }
                VStack(alignment: .leading, spacing: Gap.s) {
                    filterGroup
                    HStack(spacing: Gap.s) { sortChoice }
                }
            }
        }
        .padding(.horizontal, Gap.l).padding(.top, Gap.s).padding(.bottom, Gap.m)
        .frame(maxWidth: .infinity, alignment: .leading)
    }

    /// The scan's notes for the module: one quiet line, closed at first. Each
    /// note is a sentence; its path is a tooltip.
    private var notes: some View {
        VStack(alignment: .leading, spacing: Gap.xs) {
            Button {
                withMotion(.snappy, reduce: reduceMotion) { showNotes.toggle() }
            } label: {
                HStack(spacing: Gap.xs) {
                    Image(systemName: "chevron.right").font(Typo.icon(.xs, .bold))
                        .rotationEffect(.degrees(showNotes ? 90 : 0))
                        .motion(.snappy, value: showNotes)
                    Image(systemName: "info.circle").font(Typo.icon(.s)).accessibilityHidden(true)
                    Text(Format.count(model.listedNotes.count, "thing", "things") + " Preen did not list")
                    Text(showNotes ? "Hide" : "Show").foregroundStyle(Palette.lilac)
                }
                .font(Typo.buttonSmall).foregroundStyle(Palette.secondary)
                .contentShape(Rectangle())
            }
            .buttonStyle(PressableStyle())
            .recordFrame("apps-notes")
            .accessibilityValue(showNotes ? "Open" : "Closed")
            if showNotes {
                ForEach(Array(model.listedNotes.enumerated()), id: \.offset) { _, n in
                    Text(Self.noteSentence(n)).font(Typo.caption).foregroundStyle(Palette.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                        .help(n.path)
                }
                .transition(reduceMotion ? .opacity : .reveal)
            }
        }
        .padding(.horizontal, Gap.xs).padding(.bottom, Gap.xs)
        .frame(maxWidth: .infinity, alignment: .leading)
    }

    /// A note as a sentence with a capital: the path that opens it is dropped (it is the tooltip).
    static func noteSentence(_ n: NoteBody) -> String {
        var line = NoteText.line(n, size: Format.size)
        let prefix = AppText.visible(n.path) + ": "
        if !n.path.isEmpty, line.hasPrefix(prefix) { line = String(line.dropFirst(prefix.count)) }
        return ResultText.sentence(fromDetail: line)
    }

    private var backBar: some View {
        HStack {
            Spacer()
            Button("Back") { model.closeReview() }.buttonStyle(PillButtonStyle(prominent: false))
                .keyboardShortcut(searchFocused ? nil : KeyboardShortcut.cancelAction)
                .recordFrame("apps-back")
        }
        .padding(.horizontal, Gap.l).padding(.vertical, Gap.m)
        .background(Palette.well)
    }

    private var footer: some View {
        HStack(spacing: Gap.m) {
            VStack(alignment: .leading, spacing: Gap.xs) {
                DryRunSwitch(model: model)
                RemovalChoice(model: model)
                Text(model.selectedCount == 0 ? "Nothing selected"
                     : "\(Format.count(model.selectedCount, "item", "items")) selected, \(Format.size(model.selectedSize))")
                    .font(Typo.caption).foregroundStyle(Palette.secondary).monospacedDigit()
            }
            Spacer()
            Button("Back") { model.closeReview() }.buttonStyle(PillButtonStyle(prominent: false))
                // While the search field has the keyboard, Escape is the field's: it clears the text.
                .keyboardShortcut(searchFocused ? nil : KeyboardShortcut.cancelAction)
                .recordFrame("apps-back")
            VStack(alignment: .trailing, spacing: Gap.xs) {
                Button { Task { await model.clean() } } label: { Text(actionLabel) }
                    .buttonStyle(PermanentAwareStyle(warning: model.choosesPermanent && !model.dryRun))
                    .disabled(model.selectedCount == 0)
                    .accessibilityLabel(actionLabel)
                    .recordFrame("apps-main-button")
                if model.choosesPermanent && !model.dryRun { PermanentCaption() }
            }
        }
        .padding(.horizontal, Gap.l).padding(.vertical, Gap.m)
        .background(Palette.well)
    }

    private var actionLabel: String { model.appActionLabel }
}

/// The rows of the list: built as they scroll into view, or all at once when a
/// test draws the screen to an image (a lazy stack has no height there).
struct RowStack<Content: View>: View {
    @Environment(\.staticRender) private var staticRender
    @ViewBuilder var content: Content
    var body: some View {
        if staticRender {
            VStack(alignment: .leading, spacing: Gap.xs) { content }
        } else {
            LazyVStack(alignment: .leading, spacing: Gap.xs) { content }
        }
    }
}

/// "Last opened 8 months ago" or "Last opened: unknown".
enum AppDates {
    static func lastOpened(_ date: Date?, now: Date) -> String {
        guard let date else { return "Last opened: unknown" }
        if now.timeIntervalSince(date) < 60 { return "Last opened just now" }
        return "Last opened " + RelativeText.format(date, now: now)
    }
}

struct AppRowView: View {
    @Environment(\.renderNow) private var renderNow
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    let model: ModuleModel
    let row: AppRow

    private func toggleParts() {
        withMotion(.snappy, reduce: reduceMotion) {
            if model.expandedApps.contains(row.id) { model.expandedApps.remove(row.id) } else { model.expandedApps.insert(row.id) }
        }
    }

    var body: some View {
        let tick = model.uninstallTick(row)
        let isOpen = model.expandedApps.contains(row.id)
        let reset = model.isReset(row)
        VStack(alignment: .leading, spacing: 0) {
            HStack(alignment: .center, spacing: Gap.m) {
                TickButton(state: tick.state, enabled: tick.enabled, label: "Uninstall \(row.name)",
                           value: tick.state == .on ? "Selected" : "Not selected") { model.toggleUninstall(row) }
                    .recordFrame("uninstall:\(row.name)")
                AppIcon(path: row.bundle?.path ?? "", name: row.name)
                VStack(alignment: .leading, spacing: 3) {
                    Text(row.name).font(Typo.rowTitle)
                        .foregroundStyle(Palette.text).lineLimit(1)
                    Text(AppDates.lastOpened(row.lastOpened, now: renderNow ?? Date()))
                        .font(Typo.caption).foregroundStyle(Palette.secondary)
                    if tick.opensFirst {
                        HStack(spacing: Gap.s) {
                            StatusChip(text: "Open", symbol: "circle.fill", tint: Palette.info)
                            Text("Preen will ask it to quit first.").font(Typo.caption).foregroundStyle(Palette.secondary)
                        }
                        .accessibilityElement(children: .combine)
                    } else if let why = tick.reason {
                        ReasonLine(text: why, tier: rootTier)
                    }
                    if let admin = row.administrator {
                        // The app goes to the administrator's helper: said quietly, with who signed it when that is known.
                        Text(AppRootText.adminLine(admin)).font(Typo.caption).foregroundStyle(Palette.secondary)
                            .fixedSize(horizontal: false, vertical: true)
                            .accessibilityIdentifier("app-admin:\(row.id)")
                        if let signed = row.signedLine {
                            Text(signed).font(Typo.caption).foregroundStyle(Palette.secondary).lineLimit(1)
                        }
                    }
                    if row.holdsSystemExtension, let path = row.bundle?.path {
                        // Design 6.6: the Finder is the supported way, then the page that lists the extensions.
                        HStack(spacing: Gap.s) {
                            Button(AppRootText.showInFinder) { FinderReveal.show(path: path) }
                                .buttonStyle(ChipButtonStyle())
                                .recordFrame("show-in-finder:\(row.name)")
                            Button(AppRootText.openExtensions) { PrivacySettings.open(AppRootText.backgroundItemsPane) }
                                .buttonStyle(ChipButtonStyle())
                                .recordFrame("open-extensions:\(row.name)")
                        }
                        .padding(.top, 2)
                    }
                    if reset {
                        StatusChip(text: "Reset: \(Format.count(model.selectedCount(of: row), "item", "items")). The app stays.",
                                   symbol: "checkmark.circle.fill", tint: Palette.good)
                    }
                }
                Spacer(minLength: Gap.s)
                Text(Format.size(row.size)).font(Typo.statValue)
                    .foregroundStyle(Palette.text).monospacedDigit()
                    .frame(minWidth: 70, alignment: .trailing)
                Button { model.toggleReset(row) } label: {
                    HStack(spacing: Gap.xs) {
                        if reset { Image(systemName: "checkmark").font(Typo.icon(.xs, .bold)) }
                        Text("Reset")
                    }
                    .font(Typo.buttonSmall).foregroundStyle(reset ? Palette.onAccent : Palette.text)
                    .padding(.horizontal, Gap.sm).padding(.vertical, Gap.tight)
                    .background(Capsule().fill(reset ? AnyShapeStyle(Palette.accent) : AnyShapeStyle(Palette.chip)))
                    .overlay(Capsule().strokeBorder(Palette.hairline, lineWidth: 1))
                    .contentShape(Capsule())
                }
                .buttonStyle(PressableStyle()).disabled(!model.canReset(row)).opacity(model.canReset(row) ? 1 : 0.4)
                .recordFrame("reset:\(row.name)")
                .accessibilityLabel("Reset \(row.name)")
                .accessibilityValue(reset ? "Reset chosen" : "Not chosen")
                .help("Remove only this app's data and keep the app.")
                Button { toggleParts() } label: {
                    Image(systemName: "chevron.right")
                        .font(Typo.icon(.m, .bold)).foregroundStyle(Palette.secondary)
                        .rotationEffect(.degrees(isOpen ? 90 : 0))
                        .motion(.snappy, value: isOpen)
                        .frame(width: 24, height: 24).contentShape(Rectangle())
                }
                .buttonStyle(PressableStyle())
                .recordFrame("chevron:\(row.name)")
                .accessibilityLabel(isOpen ? "Hide the parts of \(row.name)" : "Show the parts of \(row.name)")
                .help(isOpen ? "Hide the parts" : "Show the parts")
            }
            // The header's own padding is inside the click: the edges of the row take it too.
            .padding(.horizontal, Gap.m).padding(.vertical, Gap.cozy)
            // A click anywhere on the row outside its buttons does what the
            // chevron does; the second click of a double click is ignored, so
            // the parts do not open and close again. The tick, Reset and the
            // chevron keep their clicks.
            .rowTap { toggleParts() }
            .help(row.bundleID.isEmpty ? "No app ID" : "App ID: \(row.bundleID)")
            if isOpen {
                VStack(alignment: .leading, spacing: Gap.xs) {
                    Divider().overlay(Palette.hairline).padding(.bottom, Gap.xs)
                    ForEach(row.items, id: \.id) { AppPartRow(model: model, item: $0) }
                    if let perms = model.permissions { AppPermissionsSection(model: model, row: row, permissions: perms) }
                }
                .padding(.leading, TickBox.target + Gap.m + Gap.m).padding(.trailing, Gap.m).padding(.bottom, Gap.cozy)
                .transition(reduceMotion ? .opacity : .reveal)
            }
        }
        .rowCard()
        .rowMenu(path: row.bundle?.path ?? "", leaveOut: leaveOut)
        .recordFrame("app-row:\(row.id)")
    }

    /// How the line under the tick looks: a lock for what macOS or another account keeps, a note otherwise.
    private var rootTier: ReasonTier {
        guard let b = row.bundle, !b.blocked.isEmpty else { return .note }
        return ["macos", "other-person"].contains(b.blocked) ? .locked : .caution
    }

    /// Leaves the app out of future scans. Only an app with a bundle has a path to leave out.
    private var leaveOut: (() -> Void)? {
        guard let b = row.bundle, !b.path.isEmpty else { return nil }
        return { Task { await model.addToIgnore(b) } }
    }
}

/// How a part was tied to its app, in plain short words. The weaker match
/// (by name only) is a warning chip, so it is told apart at a glance.
enum TieWords {
    static func plain(_ match: String) -> String {
        switch match {
        case "name": AppText.match("name")
        default: ""
        }
    }
    static func isWeak(_ match: String) -> Bool { match == "name" }
}

/// One part of an app: what it is, how it was tied to the app, its size and
/// path, and what the engine says about it.
struct AppPartRow: View {
    let model: ModuleModel
    let item: ItemBody

    var body: some View {
        // The app itself has its tick on the app's row. It has one of its own
        // only when the engine marks it never-auto: it then needs its own yes.
        // A file under /Library has none: this program lists it and never moves it.
        let tickable = (item.part != "bundle" || item.risk == "never-auto") && !AppText.isSystem(item)
        let can = model.canSelect(item)
        HStack(alignment: .top, spacing: Gap.s) {
            if tickable {
                TickButton(state: model.isSelected(item) ? .on : .off, enabled: can,
                           label: "\(AppText.part(item.part)) of \(item.appName)",
                           value: model.isSelected(item) ? "Selected" : "Not selected") { model.toggle(item) }
            } else {
                Color.clear.frame(width: TickBox.target, height: TickBox.target)
            }
            VStack(alignment: .leading, spacing: 3) {
                HStack(spacing: Gap.s) {
                    Text(AppText.part(item.part)).font(Typo.bodyMedium)
                        .foregroundStyle(Palette.text)
                    let how = TieWords.plain(item.match)
                    if TieWords.isWeak(item.match) {
                        StatusChip(text: how, symbol: "questionmark.circle", tint: Palette.secondary)
                    } else if !how.isEmpty {
                        Text(how).font(Typo.small).foregroundStyle(Palette.secondary)
                    }
                    if item.appDefault && item.part != "bundle" {
                        HStack(spacing: Gap.xs) {
                            Image(systemName: "link").font(Typo.icon(.xs, .bold)).accessibilityHidden(true)
                            Text("Goes with the app")
                        }
                        .font(Typo.small).foregroundStyle(Palette.lilac)
                    }
                }
                Text(item.shownPath).font(Typo.path).foregroundStyle(Palette.tertiary)
                    .lineLimit(1).truncationMode(.middle)
                    .help(item.shownPath)
                ForEach(model.asksAppToQuitFirst(item)
                        ? ["Preen will ask the app to quit first."]
                        : AppText.remarks(item), id: \.self) { r in
                    ReasonLine(text: r, tier: model.asksAppToQuitFirst(item) ? .note : RemarkTier.of(r, item: item))
                }
                if AppText.isSystem(item) { SystemFileNote(item: item, rootPartMissing: model.rootPartMissing) }
                if let n = model.permanentNote(for: item) { PermanentNote(text: n) }
            }
            Spacer(minLength: Gap.s)
            Text(Format.size(item.sizeOnDisk)).font(Typo.buttonSmall).foregroundStyle(Palette.text)
                .monospacedDigit()
        }
        .padding(.vertical, 2)
        // A click on the part's row ticks it, when it can be ticked.
        .rowTap(enabled: tickable && can) { model.toggle(item) }
        .rowMenu(path: item.path)
        .recordFrame("part-row:\(item.id)")
    }
}

/// The heading of the leftovers, with the tick that takes the `review` ones.
struct LeftoverHeader: View {
    let model: ModuleModel
    let count: Int
    let bytes: Int64
    var body: some View {
        let state = model.tick(forGroup: "leftovers")
        HStack(spacing: Gap.s) {
            TickButton(state: state, label: "Select the usual leftovers",
                       value: state == .on ? "All selected" : state == .mixed ? "Some selected" : "None selected") {
                model.toggleGroup("leftovers")
            }
            SectionTitle(title: "Left by deleted apps", count: count,
                         detail: "\(Format.size(bytes)). Select All takes the usual ones. Large ones, and ones that may hold documents, you select yourself.")
            Spacer()
        }
        .padding(.top, Gap.m).padding(.horizontal, Gap.xs)
    }
}

struct LeftoverRowView: View {
    @Environment(\.renderNow) private var renderNow
    let model: ModuleModel
    let item: ItemBody
    /// The name chosen over the whole list, so two leftovers never share one.
    var name: String? = nil
    var body: some View {
        let can = model.canSelect(item)
        let name = self.name ?? AppText.leftoverName(item)
        HStack(alignment: .center, spacing: Gap.m) {
            if AppText.isSystem(item) {
                Color.clear.frame(width: TickBox.target, height: TickBox.target)
            } else {
                TickButton(state: model.isSelected(item) ? .on : .off, enabled: can,
                           label: "\(name), \(AppText.part(item.part))",
                           value: model.isSelected(item) ? "Selected" : "Not selected") { model.toggle(item) }
            }
            CategoryTile(CategorySymbol.group("leftovers"), size: Metrics.appIconSmall)
            VStack(alignment: .leading, spacing: 3) {
                Text(name)
                    .font(Typo.rowTitle).foregroundStyle(Palette.text).lineLimit(1)
                    .help(item.shownName)
                Text(AppText.part(item.part)).font(Typo.caption).foregroundStyle(Palette.secondary)
                Text(item.shownPath).font(Typo.path).foregroundStyle(Palette.tertiary)
                    .lineLimit(1).truncationMode(.middle).help(item.shownPath)
                ForEach(AppText.remarks(item), id: \.self) { r in
                    ReasonLine(text: r, tier: RemarkTier.of(r, item: item))
                }
                if AppText.isSystem(item) { SystemFileNote(item: item, rootPartMissing: model.rootPartMissing) }
                if let n = model.permanentNote(for: item) { PermanentNote(text: n) }
            }
            Spacer(minLength: Gap.s)
            VStack(alignment: .trailing, spacing: 2) {
                Text(Format.size(item.sizeOnDisk)).font(Typo.rowFigure)
                    .foregroundStyle(Palette.text).monospacedDigit()
                Text(Format.relative(item.lastUsed, now: renderNow ?? Date())).font(Typo.small)
                    .foregroundStyle(Palette.secondary)
            }
        }
        .padding(.horizontal, Gap.m).padding(.vertical, Gap.cozy)
        .rowCard()
        // A click anywhere on the row ticks it, when it can be ticked.
        .rowTap(enabled: !AppText.isSystem(item) && can) { model.toggle(item) }
        .rowMenu(path: item.path, leaveOut: AppText.isSystem(item) ? nil : { Task { await model.addToIgnore(item) } })
        .recordFrame("leftover-row:\(item.id)")
    }
}

/// What a file of an app under /Library says: it needs an administrator, and
/// the command line removes it. The commands are text that can be selected and
/// copied; nothing in the window runs them.
struct SystemFileNote: View {
    let item: ItemBody
    var rootPartMissing = false
    var body: some View {
        let note = AppText.systemNote(item, rootPartMissing: rootPartMissing)
        VStack(alignment: .leading, spacing: 2) {
            ReasonLine(text: note.text, tier: .locked)
            ForEach(note.commands, id: \.self) { c in
                CopyCommandView(command: c, about: item.appName.isEmpty ? item.displayName : item.appName)
            }
        }
        .accessibilityElement(children: .contain)
    }
}

/// How serious a remark under an app part is, from the item the remark is
/// about. A fact is a note; a part that could not be read, and a part that is
/// held back until something is done, are cautions.
enum RemarkTier {
    static func of(_ text: String, item: ItemBody) -> ReasonTier {
        if item.partial && text.hasPrefix("Part of it could not be read") { return .caution }
        if !item.blocked.isEmpty, text == AppText.remarks(item).last { return .caution }
        return .note
    }
}
