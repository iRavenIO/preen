import SwiftUI
import PreenKit

/// The confirmation of a real permanent run of a module that lists paths. It is
/// built from the engine's plan: what is deleted for good, what still goes to
/// the Trash, what was left out and why. Its button is armed after the usual
/// delay and is never the default button, so Return cannot answer it.
struct PermanentSheetView: View {
    let model: ModuleModel
    let preview: PermanentPreview

    var body: some View {
        ZStack {
            Palette.scrim.contentShape(Rectangle()).onTapGesture {}
            VStack(alignment: .leading, spacing: Gap.m) {
                Text(preview.title).font(.system(size: 22, weight: .semibold, design: .rounded))
                    .foregroundStyle(Palette.text).fixedSize(horizontal: false, vertical: true)
                if !preview.warning.isEmpty {
                    Text(preview.warning).font(.system(size: 14, weight: .semibold)).foregroundStyle(Palette.warn)
                }
                ForEach(preview.lines, id: \.self) { line in
                    Text(line).font(Typo.body).foregroundStyle(Palette.secondary).fixedSize(horizontal: false, vertical: true)
                }
                if !preview.left.isEmpty {
                    VStack(alignment: .leading, spacing: Gap.xs) {
                        Text("Left out (\(preview.left.count))").font(.system(size: 13, weight: .semibold))
                            .foregroundStyle(Palette.text)
                        ForEach(preview.left.prefix(8)) { StayLine(part: $0) }
                        if preview.left.count > 8 {
                            Text("and \(preview.left.count - 8) more").font(Typo.caption).foregroundStyle(Palette.secondary)
                        }
                    }
                }
                Scroller {
                    RowStack {
                        ForEach(Array(preview.rows.prefix(Metrics.maxListedOutcomes))) { PermanentRowLine(row: $0) }
                        if preview.rows.count > Metrics.maxListedOutcomes {
                            Text("and \(preview.rows.count - Metrics.maxListedOutcomes) more").font(Typo.caption)
                                .foregroundStyle(Palette.secondary)
                        }
                    }
                }
                .frame(maxHeight: 260)
                HStack(spacing: Gap.s) {
                    // Back is the cancel key. There is no default key: Return answers nothing here.
                    Button("Back") { model.backFromPlan() }
                        .buttonStyle(PillButtonStyle(prominent: false)).keyboardShortcut(.cancelAction)
                        .recordFrame("permanent-back")
                    Spacer()
                    Button { Task { await model.confirmPlan() } } label: { Text(preview.buttonLabel) }
                        .buttonStyle(WarningButtonStyle())
                        .disabled(!model.canConfirmPlan)
                        .accessibilityLabel(preview.buttonLabel)
                        .recordFrame("permanent-confirm")
                }
            }
            .dialogCard(width: 640)
        }
        .task {
            // The button works once the sheet has been on screen for a moment.
            try? await Task.sleep(for: .milliseconds(Int(ModuleModel.armAfter * 1000) + 20))
            model.refreshArming()
        }
    }
}

/// One item of the plan, with what happens to it.
struct PermanentRowLine: View {
    let row: PermanentRow
    private var word: String {
        switch row.kind {
        case .forGood: "Deleted for good"
        case .trash: "Goes to the Trash"
        case .deleted: "Deleted as always"
        case .command: "Removed by its tool"
        }
    }
    var body: some View {
        HStack(alignment: .firstTextBaseline, spacing: Gap.s) {
            VStack(alignment: .leading, spacing: 1) {
                Text(row.name).font(.system(size: 13, weight: .medium)).foregroundStyle(Palette.text).lineLimit(1)
                Text(row.path).font(Typo.path).foregroundStyle(Palette.tertiary).lineLimit(1).truncationMode(.middle)
            }
            Spacer(minLength: Gap.s)
            Text(word).font(Typo.small).foregroundStyle(row.kind == .forGood ? Palette.warn : Palette.secondary)
            Text(Format.size(row.bytes)).font(.system(size: 12, weight: .medium)).foregroundStyle(Palette.text).monospacedDigit()
        }
    }
}
