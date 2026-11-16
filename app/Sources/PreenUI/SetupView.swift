import SwiftUI
import PreenKit

/// The first-run setup: a welcome line and the two things macOS makes a person switch on by hand. Each step
/// is a row with a mark and one button. Both can be skipped, and "Start Using Preen" is always there. Nothing
/// here registers anything by itself: the helper's Install button is the one in Settings, by the same call.
struct SetupView: View {
    let app: AppModel

    var body: some View {
        Scroller(centered: true) {
            VStack(spacing: Gap.l) {
                BrandMark(side: 80, breathes: false).padding(.top, Gap.m)
                Text(SetupText.title).font(Typo.display).foregroundStyle(Palette.text)
                Text(SetupText.welcome).font(Typo.lead).foregroundStyle(Palette.secondary)
                    .multilineTextAlignment(.center)
                    .fixedSize(horizontal: false, vertical: true)
                    .frame(maxWidth: Metrics.readable)
                VStack(spacing: Gap.m) {
                    ForEach(Array(app.setupRows.enumerated()), id: \.offset) { index, row in
                        SetupStepView(row: row, number: index + 1,
                                      press: { press($0) }, skip: { app.skipHelperStep() })
                    }
                }
                .frame(maxWidth: 620)
                Button { app.closeSetup() } label: { Text(SetupText.start).frame(minWidth: 180) }
                    .buttonStyle(PillButtonStyle())
                    .keyboardShortcut(.defaultAction)
                    .accessibilityLabel(SetupText.start)
                    .recordFrame("setup-start")
            }
            .padding(Gap.xl)
            .frame(maxWidth: .infinity)
        }
    }

    private func press(_ button: SetupButton) {
        switch button {
        case .openSystemSettings: FirstLaunchView.openSettings()
        // The same call as Settings: the model checks the place and the signature, then registers.
        case .installHelper: Task { await app.helper?.installHelper() }
        case .openLoginItems: LoginItemsSettings.openPage()
        }
    }
}

/// One step: its mark, its title and text, its one button and a quiet Skip.
struct SetupStepView: View {
    let row: SetupStepRow
    let number: Int
    var press: (SetupButton) -> Void
    var skip: () -> Void

    var body: some View {
        HStack(alignment: .top, spacing: Gap.m) {
            mark.frame(width: 28, height: 28)
            VStack(alignment: .leading, spacing: Gap.s) {
                Text("\(number). \(row.title)").font(Typo.heading).foregroundStyle(Palette.text)
                Text(row.text).font(Typo.body).foregroundStyle(Palette.secondary)
                    .fixedSize(horizontal: false, vertical: true)
                if let button = row.button {
                    Button(button.title) { press(button) }
                        .buttonStyle(PillButtonStyle(prominent: row.mark == .todo))
                        .accessibilityLabel(button.title)
                        .recordFrame("setup-button:\(number)")
                }
                if row.canSkip {
                    Button(SetupText.skip, action: skip)
                        .buttonStyle(.plain)
                        .font(Typo.caption).foregroundStyle(Palette.tertiary)
                        .accessibilityLabel("\(SetupText.skip): \(row.title)")
                        .recordFrame("setup-skip:\(number)")
                }
            }
            Spacer(minLength: 0)
        }
        .padding(Gap.m)
        .frame(maxWidth: .infinity, alignment: .leading)
        .tile()
        .opacity(row.skipped ? 0.8 : 1)
        .accessibilityElement(children: .contain)
        .accessibilityLabel("\(row.title), \(label)")
    }

    private var label: String {
        switch row.mark {
        case .todo: row.skipped ? "skipped" : "to do"
        case .waiting: "waiting"
        case .done: "done"
        }
    }

    @ViewBuilder private var mark: some View {
        switch row.mark {
        case .done:
            Image(systemName: "checkmark.circle.fill").font(Typo.icon(.xxl, .regular)).foregroundStyle(Palette.good)
        case .waiting:
            Image(systemName: "clock.fill").font(Typo.icon(.xxl, .regular)).foregroundStyle(Palette.warn)
        case .todo:
            Image(systemName: "circle").font(Typo.icon(.xxl, .regular)).foregroundStyle(Palette.tertiary)
        }
    }
}
