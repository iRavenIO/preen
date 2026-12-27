import SwiftUI
import PreenKit

/// What the page keeps: the files real-time protection was told to leave alone, and the keeps of a scan.
@MainActor
struct ProtectionKept {
    let model: ProtectionModel
    let found: MonitorFoundModel?

    var monitor: [MonitorFoundItem] { found?.kept ?? [] }
    /// The keeps of a scan, without the files real-time protection already lists here.
    var scan: [ProtectKeepEntry] {
        let listed = Set(monitor.map(\.path))
        return model.keepList.filter { $0.path.isEmpty || !listed.contains($0.path) }
    }
    var count: Int { monitor.count + scan.count }
    var isOpen: Bool { found?.showsKept ?? model.showsKept }
    func toggle() {
        if let found { found.showsKept.toggle() } else { model.showsKept.toggle() }
    }
}

/// Opens and closes the kept files. Nothing when there is none.
struct ProtectionKeptButton: View {
    let model: ProtectionModel
    var found: MonitorFoundModel? = nil

    var body: some View {
        let kept = ProtectionKept(model: model, found: found)
        if kept.count > 0 {
            Button { kept.toggle() } label: {
                HStack(spacing: Gap.xs) {
                    Text(MonitorText.keptFiles(kept.count))
                    Image(systemName: kept.isOpen ? "chevron.up" : "chevron.down").font(Typo.icon(.xs)).accessibilityHidden(true)
                }
            }
            .buttonStyle(ChipButtonStyle())
            .fixedSize()
            .accessibilityValue(kept.isOpen ? "open" : "closed")
            .recordFrame("found-kept-files")
            .testMark("found-kept-files", "\(kept.count)")
        }
    }
}

/// The kept files while they are open, in one card, and what the last "Stop Keeping" did.
struct ProtectionKeptFiles: View {
    let model: ProtectionModel
    /// Nil where there is no monitor.
    var found: MonitorFoundModel? = nil

    private enum Entry: Identifiable {
        case monitor(MonitorFoundItem), scan(ProtectKeepEntry)
        var id: String {
            switch self {
            case .monitor(let i): "monitor:\(i.id)"
            case .scan(let e): "scan:\(e.path):\(e.key)"
            }
        }
    }

    var body: some View {
        let kept = ProtectionKept(model: model, found: found)
        if kept.isOpen, kept.count > 0 {
            ListCard(kept.monitor.map(Entry.monitor) + kept.scan.map(Entry.scan)) { entry in
                switch entry {
                case .monitor(let i): monitorRow(i)
                case .scan(let e): scanRow(e)
                }
            }
        }
        if let note = model.keptLine {
            Text(note).font(Typo.caption).foregroundStyle(Palette.secondary)
                .fixedSize(horizontal: false, vertical: true)
                .testMark("protection-kept-line", note)
        }
    }

    /// A moved file cannot be held again: it can leave the list, and the row says where it is.
    private func monitorRow(_ item: MonitorFoundItem) -> some View {
        let folder = !item.moved ? item.folder
            : item.located ? "\(MonitorText.movedHere) \(item.folder)" : MonitorText.movedUnknown
        return row(name: item.name, folder: folder, detail: MonitorText.harm(item.family, held: item.group == "malware"),
                   frame: "found-kept-name:\(item.id)",
                   title: item.moved ? MonitorText.takeOff : ProtectText.stopKeeping,
                   button: item.moved ? "found-forget:\(item.id)" : "found-hold:\(item.id)", off: found?.busy == true) {
            if item.moved { found?.askForget(item) } else { Task { await found?.holdAgain(item) } }
        }
    }

    /// The engine keeps no name and no date for an entry: the path says both name and folder.
    private func scanRow(_ entry: ProtectKeepEntry) -> some View {
        let file = !entry.path.isEmpty
        let name = DisplayText.safe(file ? (entry.path as NSString).lastPathComponent : entry.key)
        let folder = file ? DisplayText.safe((entry.path as NSString).deletingLastPathComponent) : ProtectText.keptNoFile
        let id = file ? entry.path : entry.key
        return row(name: name, folder: folder, detail: nil, frame: "keep-name:\(id)", title: ProtectText.stopKeeping,
                   button: "keep-stop:\(id)", off: false) {
            Task { await model.removeKeep(entry) }
        }
    }

    private func row(name: String, folder: String, detail: String?, frame: String, title: String, button: String,
                     off: Bool, act: @escaping () -> Void) -> some View {
        HStack(alignment: .center, spacing: Gap.s) {
            VStack(alignment: .leading, spacing: 3) {
                line(name, Typo.rowTitle, Palette.text).recordFrame(frame)
                line(folder, Typo.path, Palette.tertiary).textSelection(.enabled)
                if let detail { line(detail, Typo.caption, Palette.secondary) }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            .accessibilityElement(children: .combine)
            Button(title, action: act)
                .buttonStyle(ChipButtonStyle())
                .fixedSize()
                .disabled(off)
                .accessibilityLabel("\(title) \(name)")
                .recordFrame(button)
        }
        .padding(.horizontal, Gap.m).padding(.vertical, Gap.s)
        .rowCard(interactive: false)
    }

    /// One line that never sets the width of the list: a long name or path is cut in the middle.
    private func line(_ text: String, _ font: Font, _ color: Color) -> some View {
        Text(text).font(font).foregroundStyle(color).lineLimit(1).truncationMode(.middle)
    }
}
