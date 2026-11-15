import SwiftUI
import PreenKit

struct ResultsView: View {
    let model: ModuleModel
    @State private var showNotes = false
    @State private var showInfo = false

    var body: some View {
        VStack(spacing: 0) {
            Scroller {
                VStack(alignment: .leading, spacing: Gap.l) {
                    VStack(alignment: .leading, spacing: Gap.xs) {
                        Text("Scan complete").font(.system(size: 30, weight: .semibold, design: .rounded))
                            .foregroundStyle(Palette.text)
                        Text("Choose what to clean. Nothing is removed until you press the button below.")
                            .font(.system(size: 15, design: .rounded)).foregroundStyle(Palette.secondary)
                    }
                    if !model.unreadNotes.isEmpty { notes }
                    if !model.infoNotes.isEmpty { infoNotes }
                    LazyVGrid(columns: [GridItem(.adaptive(minimum: 250), spacing: Gap.m)], spacing: Gap.m) {
                        ForEach(model.groupRows) { row in GroupTile(model: model, row: row) }
                    }
                }
                .padding(Gap.xl)
            }
            Divider().overlay(Palette.tileStroke)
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
                .font(.system(size: 13, weight: .medium, design: .rounded)).foregroundStyle(Palette.secondary)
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
                    Image(systemName: showNotes ? "chevron.down" : "chevron.right").font(.system(size: 10, weight: .bold))
                    Text(Format.count(model.unreadNotes.count, "place could not be fully read", "places could not be fully read"))
                }
                .font(.system(size: 13, weight: .medium, design: .rounded)).foregroundStyle(Palette.warn)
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
    var body: some View {
        let usable = row.state == .ok
        VStack(alignment: .leading, spacing: Gap.s) {
            HStack(alignment: .top) {
                Text(row.title).font(.system(size: 16, weight: .semibold, design: .rounded))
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
            if let t = row.stateText {
                Text(t).font(.system(size: 13, weight: .medium, design: .rounded))
                    .foregroundStyle(row.state == .noAccess ? Palette.warn : Palette.secondary)
            } else {
                Text(Format.count(row.itemCount, "item", "items") + (row.selectedCount > 0
                     ? ", \(row.selectedCount) selected (\(Format.size(row.selectedSize)))" : ""))
                    .font(.system(size: 13, design: .rounded)).foregroundStyle(Palette.secondary).lineLimit(2)
            }
            ForEach(row.notes, id: \.self) { n in
                Text(n).font(.system(size: 12, design: .rounded)).foregroundStyle(Palette.warn)
                    .fixedSize(horizontal: false, vertical: true)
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
                Text(freeText).font(.system(size: 12)).foregroundStyle(Palette.secondary)
            }
            Spacer()
            Button("Start Over") { model.startOver() }.buttonStyle(ChipButtonStyle())
            Button { Task { await model.clean() } } label: { Text(label) }
                .buttonStyle(PillButtonStyle())
                .disabled(model.selectedCount == 0)
                .accessibilityLabel(label)
        }
        .padding(.horizontal, Gap.xl).padding(.vertical, Gap.m)
    }

    private var label: String {
        let verb = model.dryRun ? "Dry run" : "Clean"
        return model.selectedCount == 0 ? verb : "\(verb) \(Format.size(model.selectedSize))"
    }

    private var freeText: String {
        var s = "Free space: \(Format.size(model.free.raw))"
        if let p = model.free.withPurgeable, p > model.free.raw { s += " (\(Format.size(p)) with purgeable)" }
        return s
    }
}
