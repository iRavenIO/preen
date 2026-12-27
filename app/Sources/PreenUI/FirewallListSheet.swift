import AppKit
import SwiftUI
import UniformTypeIdentifiers
import PreenKit

/// Opens the file panel for a new list: one file, never a folder. Nil when the person cancels.
@MainActor
enum FirewallListFilePanel {
    static func choose() -> String? {
        let panel = NSOpenPanel()
        panel.allowsMultipleSelection = false
        panel.canChooseDirectories = false
        panel.canChooseFiles = true
        panel.resolvesAliases = false
        guard panel.runModal() == .OK, let url = panel.url else { return nil }
        return (url.path as NSString).standardizingPath
    }
}

/// Opens the file panel for the app of a rule: one app, from the Applications folder. Nil when the person cancels.
@MainActor
enum FirewallAppPanel {
    static func choose() -> String? {
        let panel = NSOpenPanel()
        panel.allowsMultipleSelection = false
        panel.canChooseDirectories = false
        panel.canChooseFiles = true
        panel.allowedContentTypes = [.applicationBundle]
        panel.directoryURL = URL(fileURLWithPath: "/Applications", isDirectory: true)
        panel.prompt = "Choose"
        guard panel.runModal() == .OK, let url = panel.url else { return nil }
        return url.standardizedFileURL.path
    }
}

/// The Add List sheet: the name, block or allow, the file, and Add. The engine reads the file
/// as the person. A list the engine refuses keeps the sheet open with the engine's words.
struct FirewallListSheet: View {
    let model: FirewallModel
    let close: () -> Void
    @Environment(\.staticRender) private var staticRender
    @State private var path: String?
    @State private var name: String
    @State private var action = "block"
    @State private var refusal: String?

    init(model: FirewallModel, path: String?, name: String? = nil, action: String = "block", refusal: String? = nil,
         close: @escaping () -> Void) {
        self.model = model; self.close = close
        _path = State(initialValue: path)
        _name = State(initialValue: name ?? path.map(FirewallLists.defaultName(forFile:)) ?? "")
        _action = State(initialValue: action)
        _refusal = State(initialValue: refusal)
    }

    private var canAdd: Bool { path != nil && FirewallLists.nameOK(name) && !model.busy }

    var body: some View {
        let file = path.map { URL(fileURLWithPath: $0).lastPathComponent } ?? FirewallText.noFile
        DialogOverlay(width: 520) {
            VStack(alignment: .leading, spacing: Gap.m) {
                Text(FirewallText.addListTitle).font(Typo.dialogTitle).foregroundStyle(Palette.text)
                    .accessibilityAddTraits(.isHeader)
                part(FirewallText.listNameLabel) { field }
                part(FirewallText.actionLabel) {
                    HStack(spacing: Gap.xs) {
                        ChipChoice(title: FirewallText.blockThese, chosen: action == "block") { action = "block" }
                        ChipChoice(title: FirewallText.allowThese, chosen: action == "allow") { action = "allow" }
                    }
                }
                part(FirewallText.fileLabel) {
                    HStack(spacing: Gap.m) {
                        Text(DisplayText.safe(file)).font(Typo.body)
                            .foregroundStyle(path == nil ? Palette.tertiary : Palette.text)
                            .lineLimit(1).truncationMode(.middle)
                            .frame(maxWidth: .infinity, alignment: .leading)
                        Button { choose() } label: { Text(FirewallText.chooseFile) }
                            .buttonStyle(ChipButtonStyle())
                            .recordFrame("firewall-list-choose")
                    }
                }
                Text(FirewallText.formats).font(Typo.caption).foregroundStyle(Palette.secondary)
                    .fixedSize(horizontal: false, vertical: true)
                if let refusal {
                    Text(refusal).font(Typo.body).foregroundStyle(Palette.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                        .testMark("fw-add-list-refusal", refusal)
                }
                DialogButtons {
                    Button(FirewallText.cancel) { close() }
                        .buttonStyle(PillButtonStyle(prominent: false)).keyboardShortcut(.cancelAction)
                        .dialogFirstFocus()
                        .disabled(model.busy)
                        .recordFrame("firewall-add-list-cancel")
                } main: {
                    Button { Task { await submit() } } label: { Text(FirewallText.add) }
                        .buttonStyle(PillButtonStyle())
                        .disabled(!canAdd)
                        .recordFrame("firewall-add-list-confirm")
                }
            }
        }
        .testMark("fw-add-list", "\(name)|\(action)|\(file)")
    }

    private func part<C: View>(_ title: String, @ViewBuilder _ content: () -> C) -> some View {
        VStack(alignment: .leading, spacing: Gap.xs) {
            Text(title).font(Typo.captionStrong).foregroundStyle(Palette.secondary)
            content()
        }
    }

    @ViewBuilder private var field: some View {
        Group {
            if staticRender {
                Text(name.isEmpty ? FirewallText.listNamePrompt : name).font(Typo.body)
                    .foregroundStyle(name.isEmpty ? Palette.tertiary : Palette.text)
            } else {
                TextField("", text: $name).textFieldStyle(.plain).font(Typo.body).fieldHint(FirewallText.listNamePrompt, shown: name.isEmpty)
                    .foregroundStyle(Palette.text)
                    .accessibilityLabel(FirewallText.listNameLabel)
                    .onChange(of: name) { _, new in
                        if new.count > FirewallLists.maxName { name = String(new.prefix(FirewallLists.maxName)) }
                    }
                    .onSubmit { if canAdd { Task { await submit() } } }
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(.horizontal, Gap.m).padding(.vertical, Gap.s)
        .background(RoundedRectangle(cornerRadius: Radius.small, style: .continuous).fill(Palette.chip))
    }

    private func choose() {
        guard let p = FirewallListFilePanel.choose() else { return }
        if name.isEmpty || path.map(FirewallLists.defaultName(forFile:)) == name {
            name = FirewallLists.defaultName(forFile: p)
        }
        path = p
        refusal = nil
    }

    private func submit() async {
        guard let path, canAdd else { return }
        switch await model.importList(path: path, name: name, action: action) {
        case .done: close()
        case .badRequest(let words), .notApproved(let words), .failed(let words): refusal = words
        case .busy: break
        }
    }
}
