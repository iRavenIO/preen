import SwiftUI
import PreenKit

/// The words of the Help sheet: what each screen does, in plain words.
enum HelpText {
    static let title = "Preen Help"
    static let intro = "Preen finds what you can free on your Mac, shows it with sizes, and removes only what you choose."

    struct Entry: Equatable {
        let id: String
        let name: String
        let text: String
    }

    /// One short paragraph per screen, in the order of the sidebar.
    static let screens: [Entry] = [
        Entry(id: "overview", name: "Overview",
              text: "Scans your whole Mac in one go and adds up what can be cleaned. One button cleans what is selected, after one question."),
        Entry(id: "cleanup", name: "Junk Files",
              text: "Finds caches, logs, old installers and other files that are safe to remove. Open a group to look at each item. Nothing is removed until you press Clean and say yes."),
        Entry(id: "applications", name: "Apps",
              text: "Lists your apps with their size and when you last opened them. Uninstall moves an app and its data to the Trash. Reset removes only its data and keeps the app."),
        Entry(id: "files", name: "Large Files",
              text: "Lists the big and old files in a folder you choose. Nothing is ticked: you pick each file, and what you pick goes to the Trash. Folder sizes draws a map or a list of what takes the space, and can show an item in the Finder."),
        Entry(id: "extensions", name: "Extensions",
              text: "Lists plug-ins, and the extensions of apps and browsers. A plug-in you choose goes to the Trash. An extension of an app can be turned off and on. The extensions of browsers are listed only."),
        Entry(id: "memory", name: "Memory",
              text: "Shows how much memory is used and which apps use the most. You can ask an app to quit to free memory."),
        Entry(id: "startup", name: "Startup",
              text: "Lists what opens when your Mac starts or you log in. You can switch an item off, or remove one that is broken."),
        Entry(id: "maintenance", name: "Maintenance",
              text: "Small repairs you start yourself: flush the DNS cache, build the Spotlight index or Launch Services again, and delete Time Machine local snapshots. A deleted snapshot cannot be had back."),
        Entry(id: "updates", name: "Updates",
              text: "Preen's data keeps what Preen knows up to date. Apps looks for newer versions of your apps when you press the button; each app's server sees your internet address. The old version goes to the Trash."),
        Entry(id: "network", name: "Network",
              text: "Shows which apps are connected, and to where: each connection with its host, address, country and port, and a world map of the countries. It keeps a history of the requests; turn off Record network history to stop that."),
        Entry(id: "firewall", name: "Firewall",
              text: "Blocks connections by your rules: a domain, an address, a port, a country. macOS applies them through Preen's helper. A rule for one app needs the network filter. A blocked app can still look up addresses. Each change needs Touch ID or password."),
        Entry(id: "protection", name: "Malware",
              text: "Looks for malware, adware and suspicious programs. What you pick goes to Preen's quarantine, where you can put it back, or you keep it and Preen does not raise it again."),
        Entry(id: "privacy", name: "Privacy",
              text: "Lists the history and cookies of browsers, the lists of recent items and the Wi-Fi networks this Mac remembers. Nothing is selected. Files you choose go to the Trash. A network you forget does not."),
        Entry(id: "agents", name: "Agents",
              text: "Shows what the AI agents on this Mac did, once you turn the record on, and checks the files that tell them what to do. The record stays on this Mac."),
        Entry(id: "developer", name: "Code and Builds",
              text: "Finds build folders and the caches of developer tools, so you can free the space they take."),
        Entry(id: "virtual-machines", name: "Virtual Machines",
              text: "Finds the disk files of virtual machines and simulators. They are large, so each one asks first."),
        Entry(id: "ai-models", name: "AI Models",
              text: "Finds the model files that tools downloaded. They are large, so each one asks first."),
    ]

    /// What the account is for. It belongs to no one screen.
    static let data = Entry(id: "updates", name: "Data and account",
                            text: "Preen works without an account, with the data that came with it. After a sign-in it gets the rest from the server, such as the countries of addresses and more firewall lists, and looks for newer data every day.")

    static let keysTitle = "Keys"

    struct Key: Equatable {
        let keys: String
        let text: String
    }

    static let keys: [Key] = [
        Key(keys: "Command-R", text: "Scans again."),
        Key(keys: "Command-Period", text: "Stops a scan or a clean."),
        Key(keys: "Command-F", text: "Searches the list."),
        Key(keys: "Command-1 to 9", text: "Opens the first nine screens."),
        Key(keys: "Command-Comma", text: "Opens Settings."),
    ]
    static let close = "Close Help"
}

/// The Help sheet: a card over the window. Escape and Return both close it.
struct HelpView: View {
    let close: () -> Void
    /// The list scrolls above this, so that the sheet fits the smallest window.
    private static let listHeight: CGFloat = 320
    @Environment(\.staticFullHeight) private var fullHeight

    var body: some View {
        DialogOverlay(width: 600) {
            VStack(alignment: .leading, spacing: Gap.m) {
                VStack(alignment: .leading, spacing: Gap.s) {
                    Text(HelpText.title).font(Typo.dialogTitle).foregroundStyle(Palette.text)
                        .accessibilityAddTraits(.isHeader)
                    Text(HelpText.intro).font(Typo.body).foregroundStyle(Palette.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                }
                Scroller {
                    VStack(alignment: .leading, spacing: Gap.m) {
                        ForEach(HelpText.screens, id: \.id) { screen($0) }
                        screen(HelpText.data)
                        Rectangle().fill(Palette.hairline).frame(height: 1)
                        keys
                    }
                    .padding(.vertical, Gap.xxs)
                }
                .frame(maxHeight: fullHeight ? nil : Self.listHeight)
                HStack {
                    Spacer()
                    Button(HelpText.close, action: close)
                        .buttonStyle(PillButtonStyle(prominent: false))
                        .keyboardShortcut(.cancelAction)
                        .dialogFirstFocus()
                        .recordFrame("help-close")
                }
                .returnKeyDoes(close)
            }
        }
    }

    private func screen(_ e: HelpText.Entry) -> some View {
        HStack(alignment: .top, spacing: Gap.sm) {
            CategoryTile(CategorySymbol.module(e.id), size: TileSide.list, tone: Palette.secondary)
                .frame(width: TileSide.list, alignment: .leading)
            VStack(alignment: .leading, spacing: Gap.xxs) {
                Text(e.name).font(Typo.rowTitle).foregroundStyle(Palette.text)
                    .accessibilityAddTraits(.isHeader)
                Text(e.text).font(Typo.body).foregroundStyle(Palette.secondary)
                    .fixedSize(horizontal: false, vertical: true)
            }
            .padding(.top, Gap.xxs)
        }
    }

    private var keys: some View {
        VStack(alignment: .leading, spacing: Gap.s) {
            Text(HelpText.keysTitle).font(Typo.rowTitle).foregroundStyle(Palette.text)
                .accessibilityAddTraits(.isHeader)
            Grid(alignment: .leading, horizontalSpacing: Gap.l, verticalSpacing: Gap.s) {
                ForEach(HelpText.keys, id: \.keys) { key in
                    GridRow {
                        Text(key.keys).font(Typo.bodyMedium).foregroundStyle(Palette.text)
                        Text(key.text).font(Typo.body).foregroundStyle(Palette.secondary)
                    }
                    .accessibilityElement(children: .combine)
                }
            }
        }
        .padding(.leading, TileSide.list + Gap.sm)
    }
}
