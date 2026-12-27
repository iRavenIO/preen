import SwiftUI
import PreenKit

/// The Quarantine list in a dialog: what Preen holds back, and Put back for one entry after a question. The
/// question replaces the list in the same dialog. The look is calm: quiet lines only.
struct QuarantineDialog: View {
    let model: QuarantineModel
    let close: () -> Void

    var body: some View {
        DialogOverlay(width: 600) {
            if let q = model.question {
                question(q)
            } else {
                list
            }
        }
    }

    // MARK: The list

    private var listedIDs: Set<String> { Set(model.entries.map(\.id)) }

    /// Outcomes of entries that left the list, in a fixed order.
    private var goneOutcomes: [String] {
        model.outcomes.filter { !listedIDs.contains($0.key) }.sorted { $0.key < $1.key }.map(\.value)
    }

    private var list: some View {
        VStack(alignment: .leading, spacing: Gap.m) {
            Text(QuarantineText.title).font(Typo.dialogTitle).foregroundStyle(Palette.text)
                .accessibilityAddTraits(.isHeader)
                .fixedSize(horizontal: false, vertical: true)
                .testMark("quarantine-title", QuarantineText.title)
            ForEach(goneOutcomes, id: \.self) { line in
                Text(line).font(Typo.caption).foregroundStyle(Palette.secondary)
                    .fixedSize(horizontal: false, vertical: true)
                    .testMark("quarantine-outcome", line)
            }
            if model.isLoading && model.entries.isEmpty {
                HStack(spacing: Gap.s) {
                    Spinner().scaleEffect(0.32).frame(width: 18, height: 18)
                    Text(QuarantineText.loading).font(Typo.body).foregroundStyle(Palette.secondary)
                }
            }
            if let failure = model.failure {
                Text(failure).font(Typo.caption).foregroundStyle(Palette.secondary)
                    .fixedSize(horizontal: false, vertical: true)
            }
            if !model.isLoading && model.failure == nil && model.entries.isEmpty {
                Text(QuarantineText.empty).font(Typo.body).foregroundStyle(Palette.secondary)
                    .testMark("quarantine-empty", QuarantineText.empty)
            }
            if !model.entries.isEmpty {
                Scroller {
                    // The dialog is the card: rows and hairlines only.
                    ListCard(model.entries, bare: true) { e in QuarantineRow(model: model, entry: e) }
                        .padding(.horizontal, -Gap.s)
                }
                .frame(maxHeight: 360)
            }
            if let root = model.rootNotice {
                Text(root).font(Typo.caption).foregroundStyle(Palette.secondary)
                    .fixedSize(horizontal: false, vertical: true)
                    .testMark("quarantine-root-notice", root)
            }
            if model.more > 0 {
                Text(QuarantineText.more(model.more)).font(Typo.caption).foregroundStyle(Palette.secondary)
                    .testMark("quarantine-more", QuarantineText.more(model.more))
            }
            HStack {
                Spacer()
                Button(QuarantineText.close, action: close)
                    .buttonStyle(PillButtonStyle(prominent: false)).keyboardShortcut(.cancelAction)
                    .dialogFirstFocus()
            }
        }
    }

    // MARK: The question

    private func question(_ q: QuarantineModel.Question) -> some View {
        VStack(alignment: .leading, spacing: Gap.m) {
            Text(q.title).font(Typo.dialogTitle).foregroundStyle(Palette.text)
                .accessibilityAddTraits(.isHeader)
                .fixedSize(horizontal: false, vertical: true)
                .testMark("quarantine-question", q.title)
            Text(q.body).font(Typo.body).foregroundStyle(Palette.secondary)
                .fixedSize(horizontal: false, vertical: true)
            if let why = q.whyNot {
                Text(why).font(Typo.body).foregroundStyle(Palette.text)
                    .fixedSize(horizontal: false, vertical: true)
                    .testMark("quarantine-why-not", why)
            }
            if let notice = model.notice {
                Text(notice).font(Typo.caption).foregroundStyle(Palette.secondary)
                    .fixedSize(horizontal: false, vertical: true)
            }
            DialogButtons {
                EmptyView()
            } main: {
                if !q.canPutBack {
                    Button(QuarantineText.close) { model.cancel() }
                        .buttonStyle(PillButtonStyle(prominent: false)).keyboardShortcut(.cancelAction)
                        .dialogFirstFocus()
                } else {
                    // What it brings back may run again: "Cancel" is the main answer and the one of Return.
                    HStack(spacing: Gap.s) {
                        Button { Task { await model.confirm() } } label: { Text(QuarantineText.putBack) }
                            .buttonStyle(WarningButtonStyle())
                            .disabled(model.working != nil)
                        Button(QuarantineText.cancel) { model.cancel() }
                            .buttonStyle(PillButtonStyle()).keyboardShortcut(.cancelAction)
                            .background {
                                Button("") { model.cancel() }.keyboardShortcut(.defaultAction)
                                    .opacity(0).allowsHitTesting(false).accessibilityHidden(true)
                            }
                            .dialogFirstFocus()
                    }
                }
            }
        }
    }
}

/// One entry: its name, family, size and day, the helper's note when it is in the helper's quarantine, and Put back.
struct QuarantineRow: View {
    let model: QuarantineModel
    let entry: ProtectQuarantineEntry

    private var detail: String {
        var s = model.detail(entry)
        if entry.root { s += " · " + QuarantineText.rootNote }
        return s
    }

    private var extra: String? {
        let text = !entry.damaged.isEmpty ? entry.damaged : entry.note
        return text.isEmpty ? nil : DisplayText.safe(text)
    }

    var body: some View {
        VStack(alignment: .leading, spacing: Gap.xs) {
            HStack(alignment: .center, spacing: Gap.s) {
                VStack(alignment: .leading, spacing: 3) {
                    Text(QuarantineText.name(entry)).font(Typo.rowTitle).foregroundStyle(Palette.text)
                        .lineLimit(1).truncationMode(.middle)
                    let folder = QuarantineText.folder(entry)
                    if !folder.isEmpty {
                        Text(folder).font(Typo.path).foregroundStyle(Palette.tertiary)
                            .lineLimit(1).truncationMode(.middle).textSelection(.enabled).help(folder)
                    }
                    Text(detail).font(Typo.caption).foregroundStyle(Palette.secondary)
                        .lineLimit(1).truncationMode(.middle)
                    if let extra {
                        HStack(alignment: .firstTextBaseline, spacing: Gap.xs) {
                            Image(systemName: "info.circle").font(Typo.icon(.s)).accessibilityHidden(true)
                            Text(extra).font(Typo.caption).fixedSize(horizontal: false, vertical: true)
                        }
                        .foregroundStyle(Palette.secondary)
                    }
                }
                Spacer(minLength: Gap.s)
                if model.working == entry.id {
                    HStack(spacing: Gap.s) {
                        Spinner().scaleEffect(0.32).frame(width: 18, height: 18)
                        Text(QuarantineText.working).font(Typo.caption).foregroundStyle(Palette.secondary)
                    }
                } else {
                    Button { Task { await model.begin(entry) } } label: { Text(QuarantineText.putBack) }
                        .buttonStyle(ChipButtonStyle())
                        .fixedSize()
                        .disabled(model.question != nil || model.working != nil)
                        .testMark("quarantine-put-back", entry.id)
                        .accessibilityLabel("\(QuarantineText.putBack) \(QuarantineText.name(entry))")
                }
            }
            if let line = model.outcomes[entry.id] {
                Text(line).font(Typo.caption).foregroundStyle(Palette.secondary)
                    .fixedSize(horizontal: false, vertical: true)
                    .testMark("quarantine-outcome", line)
            }
        }
        .padding(Gap.s).frame(maxWidth: .infinity, minHeight: Metrics.rowTwo, alignment: .leading)
        .rowCard(interactive: false)
        .testMark("quarantine-row", entry.id)
        .testMark("quarantine-detail:\(entry.id)", detail)
    }
}
