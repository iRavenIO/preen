import SwiftUI
import PreenKit

/// The Updates page: "Preen's data" first, then "Apps" when the engine looks for newer versions.
struct UpdatesPage: View {
    let apps: UpdatesModel?
    let server: ServerModel
    var auto: AutoUpdates?
    var own: SelfUpdate?
    @State var showsApps = false

    var body: some View {
        VStack(spacing: 0) {
            ChipRow {
                ChipChoice(title: DataPageText.title, chosen: !showsApps || apps == nil) { showsApps = false }
                if apps != nil {
                    ChipChoice(title: DataPageText.apps, chosen: showsApps) { showsApps = true }
                }
            }
            .padding(.horizontal, Metrics.pageEdge).padding(.top, Gap.s)
            if showsApps, let apps {
                UpdatesView(model: apps, auto: auto, own: own).id(ObjectIdentifier(apps))
            } else {
                Scroller {
                    DataPageView(server: server).padding(.horizontal, Metrics.pageEdge).padding(.vertical, Gap.s)
                }
            }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
    }
}

struct DataPageView: View {
    let server: ServerModel
    /// The clock of the page.
    var now: () -> Date = { Date() }
    var calendar = Calendar.current
    var locale = Locale.current
    @Environment(\.staticRender) private var staticRender

    var body: some View {
        let page = DataPage.make(server, now: now(), calendar: calendar, locale: locale)
        VStack(alignment: .leading, spacing: Gap.l) {
            if server.choosable {
                SettingsSection(DataPageText.server) {
                    SettingsRow(page.host, detail: page.managed ? ServerText.managed : nil) { EmptyView() }
                }
            }
            SettingsSection(DataPageText.account) {
                SettingsRow(page.accountLine) {
                    if page.offersAccount {
                        Button(DataPageText.account) { server.showsAccount = true }.buttonStyle(ChipButtonStyle())
                    }
                }
            }
            SettingsSection(DataPageText.lastLook) {
                SettingsRow(page.sentence, detail: times(page)) {
                    Button(DataPageText.checkNow) { Task { await server.updates?.update(byHand: true) } }
                        .buttonStyle(ChipButtonStyle()).disabled(!page.canCheck)
                }
                if let on = page.byItself {
                    SettingsRow(DataPageText.byItself) {
                        SettingsSwitch(DataPageText.byItself,
                                       isOn: Binding(get: { on }, set: { server.updates?.byItself = $0 }))
                    }
                }
            }
            if !page.installed.isEmpty {
                SettingsSection(DataPageText.kinds) { items(page.installed) }
            }
            if !page.missing.isEmpty {
                SettingsSection(DataPageText.missing) {
                    SettingsRow(page.why) { EmptyView() }
                    items(page.missing)
                }
            }
        }
        .task(id: server.account?.user?.id) { if !staticRender { await server.refreshData() } }
    }

    private func times(_ page: DataPage) -> String? {
        let parts = [page.last.map { "Last look: \($0)." }, page.next.map { "Next look: \($0)." }].compactMap { $0 }
        return parts.isEmpty ? nil : parts.joined(separator: " ")
    }

    private func items(_ items: [DataPage.Item]) -> some View {
        ForEach(items) { item in
            SettingsRow(item.name, detail: item.detail) { EmptyView() }
                .accessibilityElement(children: .combine)
        }
    }
}

/// One plain sentence about data that is missing, with the way to the account.
struct MissingDataLine: View {
    let words: String
    @Environment(ServerModel.self) private var server: ServerModel?

    var body: some View {
        HStack(spacing: Gap.s) {
            Text(words).font(Typo.caption).foregroundStyle(Palette.secondary)
                .fixedSize(horizontal: false, vertical: true)
            if let server, server.account?.user == nil {
                Button(DataPageText.account) { server.showsAccount = true }.buttonStyle(ChipButtonStyle())
            }
        }
        .frame(maxWidth: .infinity)
        .padding(.vertical, Gap.xs)
    }
}
