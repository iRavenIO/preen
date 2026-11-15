import SwiftUI
import PreenKit

/// The Memory screen. It holds no decisions: the model asks the engine, and
/// the engine decides which app may be quit.
struct MemoryView: View {
    let model: MemoryModel

    var body: some View {
        ZStack {
            screen.disabled(model.dialog != nil)
            if let d = model.dialog {
                MemoryDialog(model: model, dialog: d).id("\(d.row.id) \(d.isForce)")
            }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .onAppear { model.screenAppeared() }
        .onDisappear { model.screenLeft() }
    }

    private var screen: some View {
        Scroller {
            VStack(alignment: .leading, spacing: Gap.l) {
                header
                messages
                if let s = model.snapshot {
                    MemoryFigures(stats: s.stats)
                    MemoryList(model: model, snapshot: s)
                } else if model.readFailure == nil && model.engineGone == nil {
                    HStack(spacing: Gap.m) {
                        Spinner()
                        Text("Reading memory").font(.system(size: 15, design: .rounded)).foregroundStyle(Palette.secondary)
                    }
                    .frame(maxWidth: .infinity, minHeight: 200)
                }
            }
            .padding(.horizontal, Gap.xl).padding(.vertical, Gap.l)
        }
    }

    private var header: some View {
        HStack(alignment: .top) {
            VStack(alignment: .leading, spacing: Gap.xs) {
                Text("Memory").font(Typo.title).foregroundStyle(Palette.text)
                Text(model.snapshot.map { "\(MemoryText.size($0.stats.installed)) installed" } ?? "Reading the figures")
                    .font(.system(size: 14)).foregroundStyle(Palette.secondary)
            }
            Spacer()
            Button { Task { await model.freeUp() } } label: { Text("Free up") }
                .buttonStyle(PillButtonStyle(prominent: false))
                .disabled(model.activity != .idle || model.engineGone != nil)
                .help(MemoryText.freeHelp)
        }
    }

    @ViewBuilder private var messages: some View {
        if let gone = model.engineGone { Banner(kind: .bad, text: gone) }
        if let f = model.readFailure { Banner(kind: .warning, text: f) }
        if let n = model.notice { Banner(kind: .warning, text: n) }
        if case .quitting(let name, let force) = model.activity {
            HStack(spacing: Gap.m) {
                Spinner().scaleEffect(0.6).frame(width: 30, height: 30)
                VStack(alignment: .leading, spacing: Gap.xs) {
                    Text(force ? "Forcing \(name) to end" : "Waiting for \(name) to quit")
                        .font(.system(size: 15, weight: .semibold, design: .rounded)).foregroundStyle(Palette.text)
                    Text(MemoryText.waitingDetail(force: force))
                        .font(.system(size: 12)).foregroundStyle(Palette.secondary)
                }
                Spacer(minLength: 0)
            }
            .padding(Gap.m).frame(maxWidth: .infinity, alignment: .leading).tile()
        }
        if model.activity == .sending {
            HStack(spacing: Gap.m) {
                Spinner().scaleEffect(0.6).frame(width: 30, height: 30)
                Text("Sending the request").font(.system(size: 15, weight: .semibold, design: .rounded))
                    .foregroundStyle(Palette.text)
                Spacer(minLength: 0)
            }
            .padding(Gap.m).frame(maxWidth: .infinity, alignment: .leading).tile()
        }
        if model.activity == .freeing {
            HStack(spacing: Gap.m) {
                Spinner().scaleEffect(0.6).frame(width: 30, height: 30)
                Text("Emptying the file cache").font(.system(size: 15, weight: .semibold, design: .rounded))
                    .foregroundStyle(Palette.text)
                Spacer(minLength: 0)
            }
            .padding(Gap.m).frame(maxWidth: .infinity, alignment: .leading).tile()
        }
        if let o = model.outcome { QuitOutcomeCard(model: model, outcome: o) }
        if let f = model.freeOutcome { FreeOutcomeCard(model: model, outcome: f) }
    }
}

// MARK: Figures

/// The bar of the memory figures and the lines under it.
struct MemoryFigures: View {
    let stats: MemoryStats

    private struct Part: Identifiable {
        var id: String { label }
        var label: String
        var bytes: UInt64
        var colour: Color
    }

    private var parts: [Part] {
        [Part(label: "App memory", bytes: stats.app, colour: Palette.purple),
         Part(label: "Wired", bytes: stats.wired, colour: Palette.pink),
         Part(label: "Compressed", bytes: stats.compressed, colour: Palette.warn),
         Part(label: "Cached files", bytes: stats.cached, colour: Palette.good.opacity(0.75)),
         Part(label: "Free", bytes: stats.free, colour: Palette.chip)]
    }

    var body: some View {
        VStack(alignment: .leading, spacing: Gap.m) {
            bar
            LazyVGrid(columns: [GridItem(.adaptive(minimum: 150), alignment: .leading)], alignment: .leading, spacing: Gap.s) {
                ForEach(parts) { p in
                    HStack(spacing: Gap.s) {
                        Circle().fill(p.colour).frame(width: 10, height: 10)
                        VStack(alignment: .leading, spacing: 0) {
                            Text(p.label).font(Typo.caption).foregroundStyle(Palette.secondary)
                            Text(MemoryText.size(p.bytes)).font(Typo.figure)
                                .foregroundStyle(Palette.text)
                        }
                    }
                }
            }
            Divider().overlay(Palette.hairline)
            HStack(alignment: .top, spacing: Gap.xl) {
                figure("Used", MemoryText.size(stats.used))
                VStack(alignment: .leading, spacing: 0) {
                    Text("Pressure").font(.system(size: 12)).foregroundStyle(Palette.secondary)
                    HStack(spacing: Gap.xs + 2) {
                        Circle().fill(pressureColour).frame(width: 10, height: 10)
                        Text(MemoryText.pressure(stats.pressure))
                            .font(.system(size: 15, weight: .semibold, design: .rounded)).foregroundStyle(Palette.text)
                    }
                }
                .accessibilityElement(children: .combine)
                figure("Swap", "\(MemoryText.size(stats.swapUsed)) of \(MemoryText.size(stats.swapTotal))")
                Spacer(minLength: 0)
            }
            Text(MemoryText.formulas).font(.system(size: 12)).foregroundStyle(Palette.secondary)
                .fixedSize(horizontal: false, vertical: true)
        }
        .padding(Gap.m).frame(maxWidth: .infinity, alignment: .leading).tile()
    }

    private func figure(_ label: String, _ value: String) -> some View {
        VStack(alignment: .leading, spacing: 0) {
            Text(label).font(.system(size: 12)).foregroundStyle(Palette.secondary)
            Text(value).font(.system(size: 15, weight: .semibold, design: .rounded)).foregroundStyle(Palette.text)
        }
        .accessibilityElement(children: .combine)
    }

    private var pressureColour: Color {
        switch stats.pressure {
        case "normal": Palette.good
        case "warning": Palette.warn
        case "critical": Palette.bad
        default: Palette.secondary
        }
    }

    private var bar: some View {
        GeometryReader { g in
            let total = Double(max(stats.installed, 1))
            HStack(spacing: 2) {
                ForEach(parts) { p in
                    Rectangle().fill(p.colour)
                        .frame(width: max(0, g.size.width * min(1, Double(p.bytes) / total) - 2))
                }
                Spacer(minLength: 0)
            }
            .clipShape(Capsule())
            .background(Capsule().fill(Palette.row))
        }
        .frame(height: 18)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel("Memory use")
        .accessibilityValue(parts.map { "\($0.label) \(MemoryText.size($0.bytes))" }.joined(separator: ", "))
    }
}

// MARK: The consumers

struct MemoryList: View {
    let model: MemoryModel
    let snapshot: MemorySnapshot

    var body: some View {
        VStack(alignment: .leading, spacing: Gap.s) {
            SectionTitle(title: "Biggest consumers", count: snapshot.rows.isEmpty ? nil : snapshot.rows.count)
                .padding(.horizontal, Gap.xs)
            if snapshot.rows.isEmpty {
                Text("No consumers were found.").font(Typo.body).foregroundStyle(Palette.secondary)
            }
            VStack(spacing: Gap.xs + 1) {
                ForEach(snapshot.rows) { MemoryRowView(model: model, row: $0) }
            }
            .onHover { model.setPointerOverList($0) }
            if model.listPausedLong {
                ReasonLine(text: "List paused while the pointer is over it", symbol: "pause.circle", tint: Palette.secondary)
            }
            if snapshot.unread > 0 {
                Text(MemoryText.unread(snapshot.unread)).font(Typo.caption).foregroundStyle(Palette.secondary)
                    .padding(.top, Gap.xs)
            }
        }
    }
}

struct MemoryRowView: View {
    let model: MemoryModel
    let row: MemoryRow

    var body: some View {
        let heavy = MemoryText.isHeavy(row)
        HStack(alignment: .center, spacing: Gap.m) {
            // The row's id is the bundle's path for an app; for another process
            // it is not a bundle, and a neutral tile with a letter stands in.
            AppIcon(path: row.id, name: row.name, size: Metrics.appIcon)
            VStack(alignment: .leading, spacing: 3) {
                HStack(spacing: Gap.s) {
                    Text(row.name).font(Typo.rowTitle)
                        .foregroundStyle(Palette.text).lineLimit(1)
                    if heavy {
                        StatusChip(text: "Heavy", symbol: "exclamationmark.triangle.fill", tint: Palette.warn)
                            .accessibilityLabel("Uses more than a fifth of installed memory")
                    }
                }
                if !row.bundleID.isEmpty {
                    Text(row.bundleID).font(Typo.caption).foregroundStyle(Palette.secondary)
                        .lineLimit(1).truncationMode(.middle)
                }
            }
            Spacer(minLength: Gap.s)
            VStack(alignment: .trailing, spacing: 1) {
                Text(MemoryText.size(row.footprint)).font(.system(size: 14, weight: .semibold, design: .rounded))
                    .foregroundStyle(Palette.text).monospacedDigit()
                Text(MemoryText.share(row.share)).font(Typo.caption).monospacedDigit()
                    .foregroundStyle(heavy ? Palette.warn : Palette.secondary)
            }
            .frame(width: 90, alignment: .trailing)
            trailing.frame(width: 190, alignment: .trailing)
        }
        .padding(.horizontal, Gap.m).padding(.vertical, Gap.s + 2)
        .rowCard(tint: heavy ? Palette.warn.opacity(0.08) : nil)
        .accessibilityElement(children: .contain)
    }

    @ViewBuilder private var trailing: some View {
        if row.quittable {
            Button("Quit") { model.askToQuit(row) }
                .buttonStyle(ChipButtonStyle())
                .disabled(!model.canQuit(row))
                .accessibilityLabel("Quit \(row.name)")
        } else {
            HStack(alignment: .firstTextBaseline, spacing: Gap.xs + 2) {
                Image(systemName: "lock.fill").font(.system(size: 10)).foregroundStyle(Palette.tertiary)
                    .accessibilityHidden(true)
                Text(MemoryText.whyNot(row.whyNot)).font(Typo.caption).foregroundStyle(Palette.secondary)
                    .multilineTextAlignment(.trailing).fixedSize(horizontal: false, vertical: true)
            }
        }
    }
}

// MARK: Outcomes

/// Memory before and after a quit or a free, from the engine's own readings.
struct MemoryChange: View {
    var rows: [(String, KeyPath<MemoryStats, UInt64>)]
    var before: MemoryStats
    var after: MemoryStats
    var body: some View {
        VStack(alignment: .leading, spacing: 2) {
            Text("Memory before and after").font(.system(size: 12, weight: .semibold)).foregroundStyle(Palette.secondary)
            ForEach(rows, id: \.0) { label, key in
                HStack(spacing: Gap.s) {
                    Text(label).font(.system(size: 13)).foregroundStyle(Palette.secondary).frame(width: 100, alignment: .leading)
                    Text("\(MemoryText.size(before[keyPath: key])) to \(MemoryText.size(after[keyPath: key]))")
                        .font(.system(size: 13, weight: .medium, design: .rounded)).foregroundStyle(Palette.text)
                }
            }
        }
    }
}

struct QuitOutcomeCard: View {
    let model: MemoryModel
    let outcome: QuitOutcome

    private var colour: Color {
        switch outcome.state {
        case "quit": Palette.good
        case "gone": Palette.secondary
        case "failed": Palette.bad
        default: Palette.warn
        }
    }

    private var symbol: String {
        switch outcome.state {
        case "quit": "checkmark.circle.fill"
        case "gone": "info.circle.fill"
        case "failed": "xmark.octagon.fill"
        default: "exclamationmark.triangle.fill"
        }
    }

    var body: some View {
        VStack(alignment: .leading, spacing: Gap.s) {
            HStack(alignment: .top, spacing: Gap.s) {
                Image(systemName: symbol).font(.system(size: 15)).foregroundStyle(colour).padding(.top, 1)
                    .accessibilityHidden(true)
                Text(outcome.text).font(Typo.rowTitle).foregroundStyle(colour)
                    .fixedSize(horizontal: false, vertical: true)
                Spacer(minLength: Gap.s)
                Button("Dismiss") { model.dismissMessages() }.buttonStyle(ChipButtonStyle())
            }
            if let b = outcome.before, let a = outcome.after {
                MemoryChange(rows: [("Free", \.free), ("Used", \.used), ("Cached files", \.cached)], before: b, after: a)
            }
            if let offer = model.availableForce, offer.rowID == outcome.rowID {
                Divider().overlay(Palette.hairline)
                Text("It did not quit. You can force it to end, which loses any unsaved work in it. This is offered for two minutes.")
                    .font(.system(size: 12)).foregroundStyle(Palette.secondary).fixedSize(horizontal: false, vertical: true)
                Button("Force Quit") { model.askToForce() }
                    .buttonStyle(DestructiveButtonStyle())
                    .accessibilityLabel("Force Quit \(offer.name)")
            }
        }
        .padding(Gap.m).frame(maxWidth: .infinity, alignment: .leading).tile()
    }
}

struct FreeOutcomeCard: View {
    let model: MemoryModel
    let outcome: FreeOutcome

    var body: some View {
        VStack(alignment: .leading, spacing: Gap.s) {
            HStack(alignment: .top) {
                if outcome.kind == .needsAdmin {
                    Image(systemName: "info.circle").font(.system(size: 16)).foregroundStyle(Palette.secondary)
                }
                Text(outcome.text).font(.system(size: 14, weight: outcome.kind == .needsAdmin ? .regular : .semibold, design: .rounded))
                    .foregroundStyle(outcome.kind == .notEmptied ? Palette.warn : Palette.text)
                    .fixedSize(horizontal: false, vertical: true)
                Spacer(minLength: Gap.s)
                Button("Dismiss") { model.dismissMessages() }.buttonStyle(ChipButtonStyle())
            }
            if outcome.kind == .done {
                if let b = outcome.before, let a = outcome.after {
                    MemoryChange(rows: [("Free memory", \.free), ("Cached files", \.cached)], before: b, after: a)
                }
                Text(MemoryText.temporary).font(.system(size: 12)).foregroundStyle(Palette.secondary)
                if !outcome.detail.isEmpty {
                    Text(outcome.detail).font(.system(size: 12)).foregroundStyle(Palette.secondary)
                }
            }
        }
        .padding(Gap.m).frame(maxWidth: .infinity, alignment: .leading).tile()
    }
}

// MARK: The two confirmations

/// Quit and Force Quit each have a confirmation of their own. The button that
/// answers works a moment after the dialog appears, so a double click cannot
/// answer it by accident.
struct MemoryDialog: View {
    let model: MemoryModel
    let dialog: MemoryModel.Dialog

    private var isForce: Bool { dialog.isForce }
    private var row: MemoryRow { dialog.row }

    var body: some View {
        ZStack {
            Palette.scrim.contentShape(Rectangle()).onTapGesture {}
            VStack(alignment: .leading, spacing: Gap.m) {
                Text(isForce ? MemoryText.forceTitle(row.name) : MemoryText.quitTitle(row.name))
                    .font(.system(size: 20, weight: .semibold, design: .rounded)).foregroundStyle(Palette.text)
                HStack(alignment: .center, spacing: Gap.m) {
                    AppIcon(path: row.id, name: row.name, size: Metrics.appIcon)
                    VStack(alignment: .leading, spacing: Gap.xs) {
                        Text(row.name).font(.system(size: 16, weight: .semibold)).foregroundStyle(Palette.text)
                        if !row.bundleID.isEmpty {
                            Text(row.bundleID).font(Typo.caption).foregroundStyle(Palette.secondary)
                        }
                        Text(MemoryText.size(row.footprint)).font(Typo.figure).foregroundStyle(Palette.text)
                    }
                    Spacer(minLength: 0)
                }
                .padding(Gap.m)
                .background(RoundedRectangle(cornerRadius: Radius.small, style: .continuous).fill(Palette.row))
                Text(isForce ? MemoryText.forceDetail : MemoryText.quitDetail)
                    .font(.system(size: 13)).foregroundStyle(isForce ? Palette.warn : Palette.secondary)
                    .fixedSize(horizontal: false, vertical: true)
                HStack(spacing: Gap.s) {
                    Spacer()
                    Button("Cancel") { model.cancelDialog() }
                        .buttonStyle(PillButtonStyle(prominent: false)).keyboardShortcut(.cancelAction)
                    Button { Task { await model.confirmDialog() } } label: { Text(isForce ? "Force Quit" : "Quit") }
                        .buttonStyle(PillButtonStyle())
                        .disabled(!model.canConfirm)
                        .accessibilityLabel(isForce ? "Force Quit \(row.name)" : "Quit \(row.name)")
                }
            }
            .dialogCard(width: 520)
        }
        .task {
            try? await Task.sleep(for: .milliseconds(Int(ModuleModel.armAfter * 1000) + 20))
            model.refreshArming()
        }
    }
}
