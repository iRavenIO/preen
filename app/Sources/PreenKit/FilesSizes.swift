import Foundation

// The Folder sizes list of the Files module: the tree of the scanned folder,
// largest first, one folder at a time. The engine measures and orders the
// tree and says which nodes may go; this file keeps it, the person's way through
// it, the ticks and the one question before a move to the Trash.

/// The space of the disk above the Folder sizes list: how full it is, and how much of it the shown folder takes.
public struct SizesDiskLine: Equatable, Sendable {
    public var headline: String
    public var folder: String?
    public var bar: MenuDiskBar
}

extension FilesModel {
    /// Nil when the engine did not say how large the disk is.
    public var sizesDisk: SizesDiskLine? {
        guard sizesScanned, let v = sizesVolume, v.total > 0 else { return nil }
        let b = MenuBarText.diskBar(total: v.total, free: v.free, purgeable: max(0, v.freePurgeable - v.free))
        return SizesDiskLine(
            headline: MenuBarText.diskFree(v.free, of: v.total),
            folder: shownSizeFolder.map { FilesText.sizesOfDisk($0.name, $0.onDisk, of: v.total) },
            bar: MenuDiskBar(used: b.used, purgeable: b.purgeable))
    }

    /// True when the engine cut the tree: deeper folders are shown as one line.
    public var sizesCapped: Bool { notes.contains { $0.rule == filesSizesRule && $0.reason == "size-cap" } }

    /// True when the engine could not measure the folder at all.
    public var sizesFailed: Bool { notes.contains { $0.rule == filesSizesRule && $0.reason == "size-failed" } }

    /// Scans the same folder again with the same choices and measures every folder below it. Only from the list;
    /// the results replace the list's, the Folder sizes list opens on the root.
    public func scanSizes() async {
        guard state == .list else { return }
        await scan(duplicates: false, sizes: true)
    }

    /// Keeps the tree of a finished sizes scan and shows its root.
    func finishSizes(_ nodes: [SizeNode]) {
        sizesVersion += 1
        sizesListOf = nil
        sizeNodes = nodes
        sizeTicked = []; sizeQuestion = nil; sizeNotice = nil
        sizesScanned = true
        list = .sizes
        sizeBack = []; sizeForward = []
        sizeTrail = nodes.first(where: { $0.parent == 0 }).map { [$0.id] } ?? []
    }

    private func sizeNode(_ id: Int) -> SizeNode? { sizeNodes.first { $0.id == id } }

    /// The folder the list shows, or nil before the scan.
    public var shownSizeFolder: SizeNode? { sizeTrail.last.flatMap(sizeNode) }

    /// The folders from the root to the shown one, for the breadcrumb.
    public var sizeCrumbs: [SizeNode] { sizeTrail.compactMap(sizeNode) }

    /// What the shown folder holds, in the engine's order (largest first).
    public var shownSizeChildren: [SizeNode] {
        guard let f = shownSizeFolder else { return [] }
        // The search field belongs to the other lists and is hidden here.
        return sizeNodes.filter { $0.parent == f.id }
    }

    /// True when the list can go into the node: a folder with something listed in it.
    public func canOpen(_ n: SizeNode) -> Bool {
        n.kind == "folder" && sizeNodes.contains { $0.parent == n.id }
    }

    /// Shows what a folder holds.
    public func openSize(_ n: SizeNode) {
        guard canOpen(n) else { return }
        sizeBack.append(sizeTrail); sizeForward = []
        sizeTrail.append(n.id)
    }

    /// Goes back up to a folder of the breadcrumb. Nothing happens for the shown folder.
    public func sizeGo(to crumb: SizeNode) {
        guard let i = sizeTrail.firstIndex(of: crumb.id), i < sizeTrail.count - 1 else { return }
        sizeBack.append(sizeTrail); sizeForward = []
        sizeTrail = Array(sizeTrail[...i])
    }

    public var canSizeGoBack: Bool { !sizeBack.isEmpty }
    public var canSizeGoForward: Bool { !sizeForward.isEmpty }

    /// Returns to the folder shown before.
    public func sizeGoBack() {
        guard let prev = sizeBack.popLast() else { return }
        sizeForward.append(sizeTrail)
        sizeTrail = prev
    }

    /// Undoes a Back.
    public func sizeGoForward() {
        guard let next = sizeForward.popLast() else { return }
        sizeBack.append(sizeTrail)
        sizeTrail = next
    }

    /// The part of the shown folder that a node takes on disk, 0 to 1.
    public func sizeShare(_ n: SizeNode) -> Double {
        guard let total = shownSizeFolder?.onDisk, total > 0 else { return 0 }
        return min(1, max(0, Double(n.onDisk) / Double(total)))
    }
}
