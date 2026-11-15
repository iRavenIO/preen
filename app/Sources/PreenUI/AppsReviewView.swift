import SwiftUI
import PreenKit

/// The review screen of the applications module: one row per app, with its
/// parts under a disclosure, and the leftovers of removed apps. It lists apps
/// and sends the choices to `ModuleModel`; it decides nothing.
struct AppsReviewView: View {
    let model: ModuleModel

    var body: some View {
        let entries = model.appEntries
        let apps: [AppRow] = entries.compactMap { if case .app(let r) = $0 { r } else { nil } }
        let leftovers: [ItemBody] = entries.compactMap { if case .leftover(let i) = $0 { i } else { nil } }
        let others = model.unplacedParts
        VStack(spacing: 0) {
            header
            if entries.isEmpty && (others.isEmpty || model.appFilter != .all) {
                Text(emptyText).font(.system(size: 15, design: .rounded)).foregroundStyle(Palette.secondary)
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
            } else {
                Scroller {
                    RowStack {
                        if let n = model.planNotice { Banner(kind: .warning, text: n).padding(.bottom, Gap.xs) }
                        if !model.notes.isEmpty { notes }
                        ForEach(apps) { AppRowView(model: model, row: $0) }
                        if !leftovers.isEmpty {
                            LeftoverHeader(model: model, count: leftovers.count,
                                           bytes: leftovers.reduce(0) { $0 + $1.sizeOnDisk })
                            ForEach(leftovers, id: \.id) { LeftoverRowView(model: model, item: $0) }
                        }
                        if model.appFilter == .all, !others.isEmpty {
                            Text("Other items").font(.system(size: 15, weight: .semibold, design: .rounded))
                                .foregroundStyle(Palette.text).padding(.top, Gap.m).padding(.horizontal, Gap.m)
                            Text("Parts of apps that the scan found but could not place under one app. They are ticked one by one.")
                                .font(.system(size: 12)).foregroundStyle(Palette.secondary).padding(.horizontal, Gap.m)
                            ForEach(others, id: \.id) { LeftoverRowView(model: model, item: $0) }
                        }
                    }
                    .padding(.horizontal, Gap.l).padding(.vertical, Gap.s)
                }
            }
            Divider().overlay(Palette.tileStroke)
            footer
        }
    }

    private var emptyText: String {
        switch model.appFilter {
        case .all: "No apps were found."
        case .unused: "No app has gone unopened for six months. An app whose last opening is unknown is not counted."
        case .leftovers: "No leftovers of removed apps were found."
        }
    }

    private var header: some View {
        VStack(alignment: .leading, spacing: Gap.s) {
            Text(model.title).font(.system(size: 24, weight: .semibold, design: .rounded)).foregroundStyle(Palette.text)
            Text("Tick an app to move it and its data to the Trash. Reset moves only its data and keeps the app.")
                .font(.system(size: 13, design: .rounded)).foregroundStyle(Palette.secondary)
            HStack(spacing: Gap.s) {
                HStack(spacing: Gap.xs) {
                    ForEach(AppFilter.allCases) { f in
                        ChipChoice(title: f.rawValue, chosen: model.appFilter == f) { model.appFilter = f }
                    }
                }
                Spacer(minLength: Gap.m)
                Text("Sort by").font(.system(size: 12)).foregroundStyle(Palette.secondary)
                HStack(spacing: Gap.xs) {
                    ForEach(AppSort.allCases) { s in
                        ChipChoice(title: s.rawValue, chosen: model.appSort == s) { model.appSort = s }
                    }
                }
            }
        }
        .padding(.horizontal, Gap.l).padding(.top, Gap.l).padding(.bottom, Gap.s)
        .frame(maxWidth: .infinity, alignment: .leading)
    }

    /// The scan's notes for the module, in the command line's sentences.
    private var notes: some View {
        VStack(alignment: .leading, spacing: 2) {
            Text(Format.count(model.notes.count, "note from the scan", "notes from the scan"))
                .font(.system(size: 12, weight: .semibold)).foregroundStyle(Palette.warn)
            ForEach(Array(model.notes.enumerated()), id: \.offset) { _, n in
                Text(NoteText.line(n, size: Format.size)).font(.system(size: 12)).foregroundStyle(Palette.secondary)
                    .fixedSize(horizontal: false, vertical: true)
            }
        }
        .padding(Gap.m).frame(maxWidth: .infinity, alignment: .leading)
        .background(RoundedRectangle(cornerRadius: Radius.small, style: .continuous).fill(Palette.warn.opacity(0.1)))
        .padding(.bottom, Gap.xs)
    }

    private var footer: some View {
        HStack(spacing: Gap.m) {
            VStack(alignment: .leading, spacing: Gap.xs) {
                DryRunSwitch(model: model)
                Text(model.selectedCount == 0 ? "Nothing selected"
                     : "\(Format.count(model.selectedCount, "item", "items")) selected, \(Format.size(model.selectedSize))")
                    .font(.system(size: 12)).foregroundStyle(Palette.secondary)
            }
            Spacer()
            Button("Back") { model.closeReview() }.buttonStyle(ChipButtonStyle()).keyboardShortcut(.cancelAction)
            Button { Task { await model.clean() } } label: { Text(actionLabel) }
                .buttonStyle(PillButtonStyle())
                .disabled(model.selectedCount == 0)
                .accessibilityLabel(actionLabel)
        }
        .padding(.horizontal, Gap.l).padding(.vertical, Gap.m)
    }

    private var actionLabel: String {
        let size = model.selectedCount == 0 ? "" : " " + Format.size(model.selectedSize)
        return (model.dryRun ? "Dry run" : "Move to Trash") + size
    }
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

/// A choice among a few, drawn as a pill.
struct ChipChoice: View {
    let title: String
    let chosen: Bool
    let action: () -> Void
    var body: some View {
        // The padding and the pill are in the label: the whole pill takes the click.
        Button(action: action) {
            Text(title)
                .font(.system(size: 12, weight: .medium, design: .rounded))
                .foregroundStyle(Palette.text)
                .padding(.horizontal, Gap.m - 2).padding(.vertical, Gap.xs + 2)
                .background(Capsule().fill(chosen ? AnyShapeStyle(Palette.accent) : AnyShapeStyle(Palette.chip)))
                .contentShape(Capsule())
        }
        .buttonStyle(.plain)
        .accessibilityAddTraits(chosen ? .isSelected : [])
    }
}

/// "Last opened 8 months ago" or "Last opened: unknown".
enum AppDates {
    static func lastOpened(_ date: Date?, now: Date) -> String {
        guard let date else { return "Last opened: unknown" }
        if now.timeIntervalSince(date) < 60 { return "Last opened just now" }
        let f = RelativeDateTimeFormatter()
        f.unitsStyle = .full
        return "Last opened " + f.localizedString(for: date, relativeTo: now)
    }
}

struct AppRowView: View {
    @Environment(\.renderNow) private var renderNow
    let model: ModuleModel
    let row: AppRow

    private func toggleParts() {
        if model.expandedApps.contains(row.id) { model.expandedApps.remove(row.id) } else { model.expandedApps.insert(row.id) }
    }

    var body: some View {
        let tick = model.uninstallTick(row)
        let isOpen = model.expandedApps.contains(row.id)
        let reset = model.isReset(row)
        VStack(alignment: .leading, spacing: Gap.s) {
            HStack(alignment: .top, spacing: Gap.m) {
                Button { model.toggleUninstall(row) } label: { TickBox(state: tick.state, enabled: tick.enabled) }
                    .buttonStyle(.plain).disabled(!tick.enabled)
                    .recordFrame("uninstall:\(row.name)")
                    .accessibilityLabel("Uninstall \(row.name)")
                    .accessibilityValue(tick.state == .on ? "Selected" : "Not selected")
                VStack(alignment: .leading, spacing: 2) {
                    Text(row.name).font(.system(size: 15, weight: .semibold, design: .rounded))
                        .foregroundStyle(Palette.text).lineLimit(1)
                    Text(row.bundleID.isEmpty ? "No bundle id" : row.bundleID)
                        .font(.system(size: 11, design: .monospaced)).foregroundStyle(Palette.secondary).lineLimit(1)
                    Text(AppDates.lastOpened(row.lastOpened, now: renderNow ?? Date()))
                        .font(.system(size: 12)).foregroundStyle(Palette.secondary)
                    if let why = tick.reason {
                        Text(why).font(.system(size: 12, weight: .medium)).foregroundStyle(Palette.warn)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                    if reset {
                        Text("Reset chosen: \(Format.count(model.selectedCount(of: row), "item", "items")), the app stays")
                            .font(.system(size: 12, weight: .medium)).foregroundStyle(Palette.good)
                    }
                }
                Spacer(minLength: Gap.s)
                VStack(alignment: .trailing, spacing: Gap.xs) {
                    Text(Format.size(row.size)).font(.system(size: 15, weight: .semibold, design: .rounded))
                        .foregroundStyle(Palette.text).monospacedDigit()
                    Button { model.toggleReset(row) } label: {
                        HStack(spacing: Gap.xs) {
                            if reset { Image(systemName: "checkmark").font(.system(size: 10, weight: .bold)) }
                            Text("Reset")
                        }
                        .font(.system(size: 12, weight: .medium, design: .rounded)).foregroundStyle(Palette.text)
                        .padding(.horizontal, Gap.m - 2).padding(.vertical, Gap.xs + 2)
                        .background(Capsule().fill(reset ? AnyShapeStyle(Palette.accent) : AnyShapeStyle(Palette.chip)))
                        .contentShape(Capsule())
                    }
                    .buttonStyle(.plain).disabled(!model.canReset(row)).opacity(model.canReset(row) ? 1 : 0.4)
                    .recordFrame("reset:\(row.name)")
                    .accessibilityLabel("Reset \(row.name)")
                    .accessibilityValue(reset ? "Selected" : "Not selected")
                    .help("Move only this app's data to the Trash and keep the app.")
                }
                Button { toggleParts() } label: {
                    Image(systemName: isOpen ? "chevron.down" : "chevron.right")
                        .font(.system(size: 12, weight: .bold)).foregroundStyle(Palette.secondary)
                        .frame(width: 24, height: 24).contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .recordFrame("chevron:\(row.name)")
                .accessibilityLabel(isOpen ? "Hide the parts of \(row.name)" : "Show the parts of \(row.name)")
            }
            // A click anywhere on the row outside its buttons does what the
            // chevron does. The tick, Reset and the chevron keep their clicks.
            .contentShape(Rectangle())
            .onTapGesture { toggleParts() }
            if isOpen {
                VStack(alignment: .leading, spacing: Gap.xs) {
                    ForEach(row.items, id: \.id) { AppPartRow(model: model, item: $0) }
                }
                .padding(.leading, TickBox.target + Gap.m)
            }
        }
        .padding(.horizontal, Gap.m).padding(.vertical, Gap.s)
        .background(RoundedRectangle(cornerRadius: Radius.small, style: .continuous).fill(Palette.row))
    }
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
                Button { model.toggle(item) } label: { TickBox(state: model.isSelected(item) ? .on : .off, enabled: can) }
                    .buttonStyle(.plain).disabled(!can)
                    .accessibilityLabel("\(AppText.part(item.part)) of \(item.appName)")
                    .accessibilityValue(model.isSelected(item) ? "Selected" : "Not selected")
            } else {
                Color.clear.frame(width: TickBox.target, height: TickBox.target)
            }
            VStack(alignment: .leading, spacing: 2) {
                HStack(spacing: Gap.s) {
                    Text(AppText.part(item.part)).font(.system(size: 13, weight: .medium, design: .rounded))
                        .foregroundStyle(Palette.text)
                    let how = AppText.match(item.match)
                    if !how.isEmpty { Text(how).font(.system(size: 11)).foregroundStyle(Palette.secondary) }
                    if item.appDefault && item.part != "bundle" {
                        Text("ticked with the app").font(.system(size: 11)).foregroundStyle(Palette.secondary)
                    }
                }
                Text(item.path).font(.system(size: 11, design: .monospaced)).foregroundStyle(Palette.secondary)
                    .lineLimit(1).truncationMode(.middle)
                ForEach(AppText.remarks(item), id: \.self) { r in
                    Text(r).font(.system(size: 12)).foregroundStyle(Palette.warn)
                        .fixedSize(horizontal: false, vertical: true)
                }
                if AppText.isSystem(item) { SystemFileNote(item: item) }
            }
            Spacer(minLength: Gap.s)
            Text(Format.size(item.sizeOnDisk)).font(.system(size: 12, weight: .medium)).foregroundStyle(Palette.text)
                .monospacedDigit()
        }
        .padding(.vertical, 2)
    }
}

/// The heading of the leftovers, with the tick that takes the `review` ones.
struct LeftoverHeader: View {
    let model: ModuleModel
    let count: Int
    let bytes: Int64
    var body: some View {
        let state = model.tick(forGroup: "leftovers")
        HStack(spacing: Gap.m) {
            Button { model.toggleGroup("leftovers") } label: { TickBox(state: state) }.buttonStyle(.plain)
                .accessibilityLabel("Select the leftovers marked review")
                .accessibilityValue(state == .on ? "All selected" : state == .mixed ? "Some selected" : "None selected")
            VStack(alignment: .leading, spacing: 2) {
                Text("Leftovers of removed apps").font(.system(size: 15, weight: .semibold, design: .rounded))
                    .foregroundStyle(Palette.text)
                Text("\(Format.count(count, "item", "items")), \(Format.size(bytes)). The tick takes the ones marked review; the others are ticked one by one.")
                    .font(.system(size: 12)).foregroundStyle(Palette.secondary)
            }
            Spacer()
        }
        .padding(.top, Gap.m).padding(.horizontal, Gap.m)
    }
}

struct LeftoverRowView: View {
    @Environment(\.renderNow) private var renderNow
    let model: ModuleModel
    let item: ItemBody
    var body: some View {
        let can = model.canSelect(item)
        HStack(alignment: .top, spacing: Gap.m) {
            if AppText.isSystem(item) {
                Color.clear.frame(width: TickBox.target, height: TickBox.target)
            } else {
                Button { model.toggle(item) } label: { TickBox(state: model.isSelected(item) ? .on : .off, enabled: can) }
                    .buttonStyle(.plain).disabled(!can)
                    .accessibilityLabel("\(item.appName.isEmpty ? item.displayName : item.appName), \(AppText.part(item.part))")
                    .accessibilityValue(model.isSelected(item) ? "Selected" : "Not selected")
            }
            VStack(alignment: .leading, spacing: 2) {
                Text(AppText.visible(item.appName.isEmpty ? item.displayName : item.appName))
                    .font(.system(size: 14, weight: .semibold, design: .rounded)).foregroundStyle(Palette.text).lineLimit(1)
                Text(AppText.part(item.part)).font(.system(size: 12)).foregroundStyle(Palette.secondary)
                Text(item.path).font(.system(size: 11, design: .monospaced)).foregroundStyle(Palette.secondary)
                    .lineLimit(1).truncationMode(.middle)
                ForEach(AppText.remarks(item), id: \.self) { r in
                    Text(r).font(.system(size: 12)).foregroundStyle(Palette.warn).fixedSize(horizontal: false, vertical: true)
                }
                if AppText.isSystem(item) { SystemFileNote(item: item) }
            }
            Spacer(minLength: Gap.s)
            VStack(alignment: .trailing, spacing: 2) {
                Text(Format.size(item.sizeOnDisk)).font(.system(size: 14, weight: .semibold, design: .rounded))
                    .foregroundStyle(Palette.text).monospacedDigit()
                Text(Format.relative(item.lastUsed, now: renderNow ?? Date())).font(.system(size: 11))
                    .foregroundStyle(Palette.secondary)
            }
        }
        .padding(.horizontal, Gap.m).padding(.vertical, Gap.s)
        .background(RoundedRectangle(cornerRadius: Radius.small, style: .continuous).fill(Palette.row))
    }
}

/// What a file of an app under /Library says: it needs an administrator, and
/// the command line removes it. The commands are text that can be selected and
/// copied; nothing in the window runs them.
struct SystemFileNote: View {
    let item: ItemBody
    var body: some View {
        let note = AppText.systemNote(item)
        VStack(alignment: .leading, spacing: 2) {
            Text(note.text).font(.system(size: 12)).foregroundStyle(Palette.secondary)
                .fixedSize(horizontal: false, vertical: true)
            ForEach(note.commands, id: \.self) { c in
                Text(c).font(.system(size: 11, design: .monospaced)).foregroundStyle(Palette.text)
                    .textSelection(.enabled).fixedSize(horizontal: false, vertical: true)
            }
        }
        .accessibilityElement(children: .contain)
    }
}
