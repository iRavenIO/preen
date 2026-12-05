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
              text: "Lists the big and old files in a folder you choose. Nothing is ticked: you pick each file, and what you pick goes to the Trash."),
        Entry(id: "memory", name: "Memory",
              text: "Shows how much memory is used and which apps use the most. You can ask an app to quit to free memory."),
        Entry(id: "startup", name: "Startup",
              text: "Lists what opens when your Mac starts or you log in. You can switch an item off, or remove one that is broken."),
        Entry(id: "network", name: "Network",
              text: "Shows which apps are connected, and to where: each connection with its host, address, country and port, and a world map of the countries. It only reads."),
        Entry(id: "firewall", name: "Firewall",
              text: "Blocks connections by your rules: a domain, a host, an address, a range, a port or a country. The packet filter of macOS applies them through Preen's helper. Each change asks you to confirm it is you."),
        Entry(id: "protection", name: "Protection",
              text: "Looks for malware, adware and suspicious programs. What you pick goes to Preen's quarantine, where you can restore it, or you keep it and Preen does not raise it again."),
        Entry(id: "developer", name: "Code and Builds",
              text: "Finds build folders and the caches of developer tools, so you can free the space they take."),
        Entry(id: "virtual-machines", name: "Virtual Machines",
              text: "Finds the disk files of virtual machines and simulators. They are large, so each one asks first."),
        Entry(id: "ai-models", name: "AI Models",
              text: "Finds the model files that tools downloaded. They are large, so each one asks first."),
    ]

    static let keys = "Command-R scans again. Command-period stops a scan or a clean. Command-F searches the list. Command-1 and the numbers after it open the screens."
}

/// The Help sheet: a card over the window. Escape and Return both close it.
struct HelpView: View {
    let close: () -> Void

    var body: some View {
        DialogOverlay(width: 600) {
            VStack(alignment: .leading, spacing: Gap.m) {
                HStack(spacing: Gap.cozy) {
                    BrandMark(side: 32, breathes: false)
                    Text(HelpText.title).font(Typo.dialogTitle).foregroundStyle(Palette.text)
                }
                Text(HelpText.intro).font(Typo.body).foregroundStyle(Palette.secondary)
                    .fixedSize(horizontal: false, vertical: true)
                Scroller {
                    VStack(alignment: .leading, spacing: Gap.sm) {
                        ForEach(HelpText.screens, id: \.id) { e in
                            VStack(alignment: .leading, spacing: Gap.xxs) {
                                Text(e.name).font(Typo.rowTitle).foregroundStyle(Palette.text)
                                Text(e.text).font(Typo.body).foregroundStyle(Palette.secondary)
                                    .fixedSize(horizontal: false, vertical: true)
                            }
                        }
                        Text(HelpText.keys).font(Typo.caption).foregroundStyle(Palette.secondary)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                }
                .frame(maxHeight: 380)
                HStack {
                    Spacer()
                    Button("Close", action: close)
                        .buttonStyle(PillButtonStyle())
                        .keyboardShortcut(.cancelAction)
                        .dialogFirstFocus()
                        .recordFrame("help-close")
                }
                .returnKeyDoes(close)
            }
        }
    }
}
