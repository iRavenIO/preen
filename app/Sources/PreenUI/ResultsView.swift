import SwiftUI
import PreenKit

struct ResultsView: View {
    let model: ModuleModel
    @State private var showNotes = false
    @State private var showInfo = false

    var body: some View {
        let rows = model.groupRows
        let ok = rows.filter { $0.state == .ok }
        let total = ok.reduce(Int64(0)) { $0 + $1.size }
        let items = ok.reduce(0) { $0 + $1.itemCount }
        let largest = max(1, ok.map(\.size).max() ?? 1)
        VStack(spacing: 0) {
            Scroller {
                VStack(alignment: .leading, spacing: Gap.l) {
                    VStack(alignment: .leading, spacing: Gap.xs) {
                        HStack(spacing: Gap.xs + 2) {
                            Image(systemName: "checkmark.circle.fill").foregroundStyle(Palette.good)
                                .accessibilityHidden(true)
                            Text("Scan complete").foregroundStyle(Palette.secondary)
                        }
                        .font(Typo.heading)
                        HStack(alignment: .firstTextBaseline, spacing: Gap.s) {
                            Text(Format.size(total)).font(Typo.display).foregroundStyle(Palette.text).monospacedDigit()
                            Text("found").font(.system(size: 20, weight: .medium, design: .rounded))
                                .foregroundStyle(Palette.secondary)
                        }
                        Text("\(Format.count(items, "item", "items")) in \(Format.count(ok.count, "group", "groups")). Choose what to clean. Nothing is removed until you press the button below.")
                            .font(.system(size: 14)).foregroundStyle(Palette.secondary)
                    }
                    .accessibilityElement(children: .combine)
                    if !model.unreadNotes.isEmpty { notes }
                    if !model.infoNotes.isEmpty { infoNotes }
                    LazyVGrid(columns: [GridItem(.adaptive(minimum: 250), spacing: Gap.m)], spacing: Gap.m) {
                        ForEach(rows) { row in GroupTile(model: model, row: row, share: Double(row.size) / Double(largest)) }
                    }
                }
                .padding(.horizontal, Gap.xl).padding(.vertical, Gap.l)
            }
            Divider().overlay(Palette.hairline)
            ActionBar(model: model)
        }
    }

    private var infoNotes: some View {
        VStack(alignment: .leading, spacing: Gap.s) {
            Button { showInfo.toggle() } label: {
                HStack(spacing: Gap.xs) {
                    Image(systemName: showInfo ? "chevron.down" : "chevron.right").font(.system(size: 10, weight: .bold))
                    Text(Format.count(model.infoNotes.count, "note", "notes"))
                }
                .font(Typo.buttonSmall).foregroundStyle(Palette.secondary)
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            if showInfo {
                ForEach(Array(model.infoNotes.enumerated()), id: \.offset) { _, n in
                    Text(NoteText.info(n, size: Format.size))
                        .font(.system(size: 12, design: .monospaced)).foregroundStyle(Palette.secondary)
                        .lineLimit(3).truncationMode(.middle)
                }
            }
        }
    }

    private var notes: some View {
        VStack(alignment: .leading, spacing: Gap.s) {
            Button { showNotes.toggle() } label: {
                HStack(spacing: Gap.xs) {
                    Image(systemName: "exclamationmark.triangle.fill").font(.system(size: 11)).accessibilityHidden(true)
                    Image(systemName: showNotes ? "chevron.down" : "chevron.right").font(.system(size: 10, weight: .bold))
                    Text(Format.count(model.unreadNotes.count, "place could not be fully read", "places could not be fully read"))
                }
                .font(Typo.buttonSmall).foregroundStyle(Palette.warn)
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            if showNotes {
                ForEach(Array(model.unreadNotes.enumerated()), id: \.offset) { _, n in
                    Text(NoteText.line(n, size: Format.size))
                        .font(.system(size: 12, design: .monospaced)).foregroundStyle(Palette.secondary)
                        .lineLimit(2).truncationMode(.middle)
                }
            }
        }
    }
}

struct GroupTile: View {
    let model: ModuleModel
    let row: GroupRow
    /// This group's size as a fraction of the largest group's, for the bar.
    var share: Double = 0
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @State private var hover = false
    var body: some View {
        let usable = row.state == .ok
        VStack(alignment: .leading, spacing: Gap.s) {
            HStack(alignment: .top) {
                Text(row.title).font(Typo.heading)
                    .foregroundStyle(Palette.text).lineLimit(2)
                Spacer(minLength: Gap.s)
                if usable && row.tickable {
                    Button { model.toggleGroup(row.id) } label: { TickBox(state: row.tick) }
                        .buttonStyle(.plain)
                        .recordFrame("tile-tick:\(row.id)")
                        .accessibilityLabel("Select \(row.title)")
                        .accessibilityValue(row.tick == .on ? "All selected" : row.tick == .mixed ? "Some selected" : "None selected")
                }
            }
            Text(Format.size(row.size)).font(.system(size: 30, weight: .bold, design: .rounded))
                .foregroundStyle(Palette.text).monospacedDigit()
            if usable {
                Capsule().fill(Palette.chip).frame(height: 4)
                    .overlay(alignment: .leading) {
                        GeometryReader { g in
                            Capsule().fill(Palette.accent).frame(width: max(4, g.size.width * min(1, max(0, share))))
                        }
                    }
                    .accessibilityHidden(true)
            }
            if let t = row.stateText {
                if row.state == .noAccess {
                    StatusChip(text: t, symbol: "lock.fill", tint: Palette.warn)
                } else {
                    Text(t).font(Typo.body).foregroundStyle(Palette.secondary)
                }
            } else {
                Text(Format.count(row.itemCount, "item", "items") + (row.selectedCount > 0
                     ? ", \(row.selectedCount) selected (\(Format.size(row.selectedSize)))" : ""))
                    .font(Typo.body).foregroundStyle(Palette.secondary).lineLimit(2)
            }
            ForEach(row.notes, id: \.self) { n in
                ReasonLine(text: n)
            }
            Spacer(minLength: Gap.xs)
            Button("Review") { model.openReview(group: row.id) }
                .buttonStyle(ChipButtonStyle()).disabled(!usable)
        }
        .padding(Gap.m)
        .frame(maxWidth: .infinity, minHeight: 170, alignment: .topLeading)
        // A click anywhere on a usable tile opens the review, as the Review
        // button does. The tick and the button keep their own clicks.
        .contentShape(Rectangle())
        .onTapGesture { if usable { model.openReview(group: row.id) } }
        .tile()
        .overlay(RoundedRectangle(cornerRadius: Radius.tile, style: .continuous)
            .fill(Color.white.opacity(hover && usable ? 0.05 : 0)).allowsHitTesting(false))
        .onHover { hover = $0 }
        .animation(reduceMotion ? nil : .easeOut(duration: 0.14), value: hover)
        .opacity(usable ? 1 : 0.8)
        .accessibilityElement(children: .contain)
    }
}

/// The bottom bar: free space, the dry-run switch, Start Over and the main button.
struct ActionBar: View {
    let model: ModuleModel
    var body: some View {
        HStack(spacing: Gap.m) {
            VStack(alignment: .leading, spacing: Gap.xs) {
                DryRunSwitch(model: model)
                RemovalChoice(model: model)
                Text(freeText).font(Typo.caption).foregroundStyle(Palette.secondary)
            }
            Spacer()
            Button("Start Over") { model.startOver() }.buttonStyle(ChipButtonStyle())
            Button { Task { await model.clean() } } label: { Text(label) }
                .buttonStyle(PermanentAwareStyle(warning: model.choosesPermanent && !model.dryRun))
                .disabled(model.selectedCount == 0)
                .accessibilityLabel(label)
                .recordFrame("main-button")
        }
        .padding(.horizontal, Gap.xl).padding(.vertical, Gap.m)
        .background(Color.black.opacity(0.12))
    }

    private var label: String {
        let verb = model.dryRun ? "Dry run" : (model.choosesPermanent ? "Delete permanently" : "Clean")
        return model.selectedCount == 0 ? verb : "\(verb) \(Format.size(model.selectedSize))"
    }

    private var freeText: String {
        var s = "Free space: \(Format.size(model.free.raw))"
        if let p = model.free.withPurgeable, p > model.free.raw { s += " (\(Format.size(p)) with purgeable)" }
        return s
    }
}

/// The main button: the warning colour while a real clean deletes for good, the usual one otherwise.
struct PermanentAwareStyle: ButtonStyle {
    var warning: Bool
    func makeBody(configuration: Configuration) -> some View {
        StyledButton(configuration: configuration, kind: warning ? .warning : .primary)
    }
}
