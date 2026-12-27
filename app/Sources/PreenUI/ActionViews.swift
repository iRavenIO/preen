import AppKit
import SwiftUI
import PreenKit

/// A command for the person to run in Terminal: monospaced, wrapped and never
/// cut, with a Copy Command button. The window runs nothing.
struct CopyCommandView: View {
    let command: String
    /// Names the command for a screen reader: "Copy the command for com.example.daemon".
    var about = ""
    /// The command that was copied last. "Copied" shows only for this text.
    @State private var copiedCommand: String?
    private var copied: Bool { copiedCommand == command }

    var body: some View {
        VStack(alignment: .leading, spacing: Gap.xs) {
            Text(command).font(Typo.pathLarge).foregroundStyle(Palette.text)
                .textSelection(.enabled).fixedSize(horizontal: false, vertical: true)
                .padding(.horizontal, Gap.s).padding(.vertical, Gap.xs)
                .frame(maxWidth: .infinity, alignment: .leading)
                .background(RoundedRectangle(cornerRadius: Radius.status, style: .continuous).fill(Palette.well))
            Button(copied ? StartupText.copied : StartupText.copy) {
                Clipboard.copy(command)
                copiedCommand = command
            }
            .buttonStyle(ChipButtonStyle())
            .recordFrame("copy-command")
            .accessibilityLabel(about.isEmpty ? "Copy the command" : "Copy the command for \(about)")
        }
    }
}

/// One item that asks first, in the question: what it is, where it goes, and
/// its own switch. The switch starts off. Nothing turns several on at once.
struct AskSwitchRow: View {
    let item: Confirmation
    let on: Bool
    /// What a yes does to this item, in one line.
    let goes: String
    let set: (Bool) -> Void

    private var name: String {
        (!item.label.isEmpty ? item.label : item.title.isEmpty ? Format.name(item.path) : item.title).shownName
    }

    var body: some View {
        HStack(alignment: .center, spacing: Gap.m) {
            if AppIcon.isBundle(item.path) { AppIcon(path: item.path, name: name, size: Metrics.appIcon) }
            VStack(alignment: .leading, spacing: 2) {
                Text(name).font(Typo.rowTitle).foregroundStyle(Palette.text).lineLimit(1)
                Text(item.path.shownPath).font(Typo.path).foregroundStyle(Palette.tertiary)
                    .lineLimit(1).truncationMode(.middle).help(item.path.shownPath)
                if let c = item.commandLine {
                    Text(item.tool.isEmpty ? "Runs \(CommandText.unnamedTool): " + c : "Runs: " + c).font(Typo.path)
                        .foregroundStyle(Palette.secondary).fixedSize(horizontal: false, vertical: true)
                }
                Text(goes).font(Typo.small).foregroundStyle(Palette.secondary)
            }
            Spacer(minLength: Gap.s)
            Text(Format.size(item.size)).font(Typo.rowFigure).foregroundStyle(Palette.text).monospacedDigit()
            Button { set(!on) } label: {
                HStack(spacing: Gap.s) {
                    ToggleCapsule(on: on)
                    Text(on ? "Clean" : "Leave").font(Typo.buttonSmall).foregroundStyle(on ? Palette.text : Palette.secondary)
                        .frame(width: 40, alignment: .leading)
                }
                .contentShape(Rectangle())
            }
            .buttonStyle(PressableStyle())
            .recordFrame("ask:\(item.itemID)")
            .accessibilityLabel("Clean \(name)")
            .accessibilityValue(on ? "On" : "Off")
        }
        .padding(Gap.sm)
        .background(RoundedRectangle(cornerRadius: Radius.small, style: .continuous).fill(Palette.row))
        .accessibilityElement(children: .contain)
    }
}

/// The list of the items that ask first, with a line that says what the
/// switches mean. It is shown by the one question of a clean.
struct AskSwitchList: View {
    let items: [Confirmation]
    let isOn: (String) -> Bool
    let goes: (Confirmation) -> String
    let set: (String, Bool) -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: Gap.s) {
            Text(items.count == 1 ? "This one asks first. It stays unless you switch it on."
                                  : "These ask first. Each stays unless you switch it on.")
                .font(Typo.captionStrong).foregroundStyle(Palette.secondary)
            let rows = VStack(spacing: Gap.xs) {
                ForEach(items, id: \.itemID) { c in
                    AskSwitchRow(item: c, on: isOn(c.itemID), goes: goes(c)) { set(c.itemID, $0) }
                }
            }
            if items.count > 3 { Scroller { rows }.frame(height: 230) } else { rows }
        }
    }
}

/// The line beside the choice, or under the main button of a page without it, while Delete Permanently is on.
struct PermanentCaption: View {
    var body: some View {
        HStack(spacing: Gap.tight) {
            Image(systemName: "exclamationmark.triangle").font(Typo.icon(.xs)).accessibilityHidden(true)
            Text(RemovalText.buttonCaption)
        }
        .font(Typo.small).foregroundStyle(Palette.warn)
    }
}

/// Words for what a yes does to an item that asks first.
enum AskText {
    static func goes(_ c: Confirmation, dryRun: Bool, permanent: Bool) -> String {
        if dryRun { return "Nothing is removed in a dry run." }
        if c.viaFinder { return "macOS asks for an administrator password. It goes to the Trash." }
        if c.remove == "command" { return "Removed by its own tool. It cannot be put back." }
        if c.remove == "delete" { return "Deleted. It cannot be put back." }
        return permanent ? "It goes to the Trash even though Delete Permanently is on." : "Goes to the Trash. You can put it back."
    }
}

/// The line that says Preen's helper stopped, with the Restart button that
/// starts it again. Without a restart on offer the line stands alone.
struct StoppedBanner: View {
    let text: String
    let canRestart: Bool
    let restart: () async -> Void
    var body: some View {
        VStack(alignment: .leading, spacing: Gap.s) {
            Banner(kind: .bad, text: text)
            if canRestart {
                Button(EngineText.restartButton) { Task { await restart() } }
                    // The page keeps its own main button: this one is not filled.
                    .buttonStyle(PillButtonStyle(prominent: false))
                    .recordFrame("stopped-restart")
            }
        }
    }
}
