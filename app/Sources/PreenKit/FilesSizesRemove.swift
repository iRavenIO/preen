import Foundation

// Moving nodes of the Folder sizes tree to the Trash. The engine gives an item id to a node that may go and decides
// again when the plan is made; nothing here names a path or another kind of removal. A folder is asked about on its
// own, and the move waits until every folder's box is on.

/// One line of the question before a move.
public struct SizeQuestionRow: Equatable, Sendable, Identifiable {
    public var id: String
    public var node: Int
    public var name: String
    /// Size, number of files and, for a folder changed this week, when.
    public var detail: String
    public var isFolder: Bool
    /// The place, with the home as ~.
    public var path = ""
    /// "Also leaves ..." for an item of a cloud, else empty.
    public var cloud = ""
    /// What the plan measured: a later plan that says more asks again.
    var size: Int64 = 0
    var entries: Int64 = 0
    var newest: Int64 = 0
    var synced = ""

    /// A folder, and anything that also leaves a cloud, has a box of its own.
    public var needsBox: Bool { isFolder || !synced.isEmpty }
}

public struct SizeQuestion: Equatable, Sendable {
    public var plan: String
    public var rows: [SizeQuestionRow]
    /// The names and reasons of what the plan refused.
    public var refused: [String] = []
    /// The folders whose box is on. It is empty at first.
    public var checked: Set<String> = []
    /// The count the engine asks for when the move is large; 0 otherwise.
    public var countNeeded = 0
    /// True after the first yes of a large move: one more is asked.
    public var secondAsk = false
    public var dryRun: Bool
    /// When this question, or its second yes, was put: a press right after is not taken.
    public var askedAt: Date?
    /// True when it is put again because something changed.
    public var asked = false

    public var canMove: Bool { !rows.isEmpty && rows.allSatisfy { !$0.needsBox || checked.contains($0.id) } }
}

/// What became of the last move: the count, and each item that stayed.
public struct SizeReport: Equatable, Sendable {
    public struct Stayed: Equatable, Sendable {
        public var line: String
        /// True when the move failed; false when it was stopped or left alone.
        public var failed: Bool
    }
    /// The notice this report stands for: a later notice replaces the report.
    public var notice: String
    public var head: String
    public var stayed: [Stayed]
    public var old: Bool
}

public enum SizeRemoveText {
    public static let move = "Move to Trash..."
    public static let confirm = "Move to Trash"
    public static let cancel = "Cancel"
    public static let tick = "Select for the Trash"
    public static let untick = "Remove from the selection"
    public static let space = "The Trash keeps these until it is emptied. The space is free only then."
    public static let again = "This is a large move. Press Move to Trash once more."
    public static let old = "Some of it changed, so the sizes shown are old. Measure again to see the folder as it is now."
    public static let failed = "Preen could not plan this move."
    public static let askedAgain = "It changed while you were asked. Look again."
    public static let busy = "Another clean or update is running. Try again when it has ended."
    public static let tooOld = "The question was open too long. Press Move to Trash again."
    public static let listOld = "This list is too old. Measure the folder again."
    public static let trashRefused = "The Trash did not take it."

    public static func synced(_ code: String) -> String {
        switch code {
        case "": ""
        case "icloud": "Also leaves iCloud and your other devices."
        default: "Also leaves the cloud it syncs with and your other devices."
        }
    }

    public static let dryConfirm = "Dry Run"
    public static let tickEach = "Tick each large item to go on. To leave one out, cancel and untick it in the list."
    public static let whatNow = "Move it in Finder, or try again."

    /// The label of the yes, with the size it moves.
    public static func confirmButton(_ q: SizeQuestion) -> String {
        q.dryRun ? dryConfirm : "Move \(SizeText.format(q.rows.reduce(0) { $0 + $1.size })) to Trash"
    }
    public static let stopped = "You stopped before this one."
    public static let leftAlone = "It was left alone."

    public static func bar(count: Int, bytes: Int64, dryRun: Bool) -> String {
        if count == 0 { return dryRun ? "Dry Run..." : move }
        let n = count == 1 ? "1 item" : "\(count.formatted()) items"
        return dryRun ? "Dry Run \(n), \(SizeText.format(bytes))..." : "Move \(n), \(SizeText.format(bytes)), to Trash..."
    }

    public static func selected(count: Int, bytes: Int64) -> String {
        switch count {
        case 0: "Nothing selected"
        case 1: "1 item selected, \(SizeText.format(bytes)) on disk"
        default: "\(count.formatted()) items selected, \(SizeText.format(bytes)) on disk"
        }
    }

    public static func title(_ q: SizeQuestion) -> String {
        if q.rows.isEmpty { return "Nothing can be moved with these choices." }
        let n = q.rows.count == 1 ? "1 item" : "\(q.rows.count.formatted()) items"
        let words = "move \(n) to the Trash, \(SizeText.format(q.rows.reduce(0) { $0 + $1.size }))?"
        return q.dryRun ? "Dry run: \(words)" : "M" + words.dropFirst()
    }

    /// Why one item stayed, or was refused by the plan. The words are those of every result, with those of the
    /// nodes of a folder added; an unknown code says no more than that it was left alone.
    public static func stayed(reason: String, detail: String = "") -> String {
        switch reason {
        case "cancelled": return stopped
        case "trash-failed": return trashRefused
        case "protected": return "It is protected, so Preen never touches it."
        case "holds-protected": return "It holds a protected place, so it was left alone."
        case "holds-synced": return "It holds a synced folder, so it was left alone."
        case "app-library": return "It is the library of an app, or holds one, so it was left alone."
        case "virtual-machine": return "It is a virtual machine, or holds one, so it was left alone."
        case "other-volume": return "It is on another volume, or holds one, so it was left alone."
        case "cloud-only": return "It is kept in the cloud only, or holds such a file, so it was left alone."
        case "locked": return "It is locked, so it was left alone."
        case "root", "smaller", "app-data", "hidden", "build-folder", "unchecked": return leftAlone
        // The plan's and the run's own words for something that changed under the question.
        case "changed" where !detail.isEmpty && ResultText.isSentence(detail): return DisplayText.safe(detail)
        default: return FilesText.reason(reason, detail: detail) ?? ResultText.sentence(reason) ?? leftAlone
        }
    }

    public static func refusal(code: String, message: String) -> String {
        switch code {
        case "busy": busy
        case "plan-expired", "unknown-plan", "plan-used": tooOld
        case "scan-expired", "unknown-session": listOld
        default: message.isEmpty ? failed : "\(failed) \(DisplayText.safe(message))"
        }
    }

    /// Why a node has no tick, in plain words.
    public static func why(_ n: SizeNode) -> String? {
        switch n.why {
        case "", "root", "smaller": nil
        case "protected": "Protected"
        case "holds-protected": "Holds a protected place"
        case "app-data": "App data"
        case "hidden": "Hidden"
        case "holds-synced": "Holds a synced folder"
        case "app-library": "App library"
        case "virtual-machine": "Virtual machine"
        case "build-folder": "Build folder, see Developer"
        case "other-volume": "Other volume"
        case "cloud-only": "Kept in iCloud only"
        case "partial": "Preen could not look at all of it"
        case "locked": "Locked"
        case "offered-elsewhere": "Offered in \(n.offeredIn)"
        case "unchecked": "Preen could not check whether this can be removed."
        default: "Preen does not remove it"
        }
    }

    public static func moved(_ count: Int, dryRun: Bool) -> String {
        let n = count == 1 ? "1 item" : "\(count.formatted()) items"
        return dryRun ? "Dry run: \(n) would be moved to the Trash. Nothing was changed." : "Moved \(n) to the Trash."
    }
}

extension FilesModel {
    public func canRemove(_ n: SizeNode) -> Bool { !n.itemID.isEmpty }

    public var tickedSizeNodes: [SizeNode] { sizeNodes.filter { sizeTicked.contains($0.id) } }

    /// The bytes of the ticked nodes; one inside another ticked one counts once.
    public var tickedSizeBytes: Int64 {
        var inside = sizeTicked, total: Int64 = 0
        // Parents come before their children.
        for n in sizeNodes {
            if inside.contains(n.parent) { inside.insert(n.id) } else if sizeTicked.contains(n.id) { total += n.onDisk }
        }
        return total
    }

    /// True a moment after the question, or its second yes, was put.
    public var sizeArmed: Bool {
        _ = armingTick
        guard let at = sizeQuestion?.askedAt else { return false }
        return now().timeIntervalSince(at) >= Self.armAfter
    }

    public func toggleSize(_ n: SizeNode) {
        guard state == .list, canRemove(n) else { return }
        sizeNotice = nil; sizeQuestion = nil
        if sizeTicked.remove(n.id) == nil { sizeTicked.insert(n.id) }
    }

    /// Asks the engine for a plan of the ticked nodes and shows what it measured. Nothing is moved.
    public func askSizeRemoval() async {
        guard state == .list, !sizePlanOut, !tickedSizeNodes.isEmpty else { return }
        sizeNotice = nil
        let ids = tickedSizeNodes.map(\.itemID)
        let g = generation, ticks = sizeTicked
        sizePlanOut = true
        let answer = await sizePlan(ids: ids, count: nil)
        sizePlanOut = false
        // The answer is for the list and the ticks it was asked about.
        guard g == generation, state == .list, ticks == sizeTicked else { return }
        switch answer {
        case .ready(let plan): sizeQuestion = sizeQuestion(of: plan)
        case .refused(let text): sizeNotice = text
        }
    }

    private func sizeQuestion(of plan: PlanReadyEvent) -> SizeQuestion? {
        let by = Dictionary(tickedSizeNodes.map { ($0.itemID, $0) }, uniquingKeysWith: { a, _ in a })
        var rows: [SizeQuestionRow] = []
        for a in plan.accepted {
            guard let n = by[a.item], a.action == "trash" else { sizeNotice = SizeRemoveText.failed; return nil }
            var detail = "\(SizeText.format(a.sizeOnDisk)), \(a.entries.formatted()) \(a.entries == 1 ? "file" : "files and folders")"
            if !a.changed.isEmpty { detail += ". \(a.changed)" }
            rows.append(SizeQuestionRow(id: a.item, node: n.id, name: n.name, detail: detail, isFolder: n.kind == "folder",
                                        path: sizePath(n), cloud: SizeRemoveText.synced(a.synced), size: a.sizeOnDisk,
                                        entries: a.entries, newest: a.newest, synced: a.synced))
        }
        let refused = plan.rejected.map { "\(by[$0.item]?.name ?? ""): \(SizeRemoveText.stayed(reason: $0.reason, detail: $0.detail))" }
        let count = plan.files?.countRequired == true ? plan.files?.countNeeded ?? 0 : 0
        return SizeQuestion(plan: plan.plan, rows: rows, refused: refused, countNeeded: count, dryRun: dryRun, askedAt: now())
    }

    /// The place of a node, the home as ~.
    private func sizePath(_ n: SizeNode) -> String {
        let by = Dictionary(sizeNodes.map { ($0.id, $0) }, uniquingKeysWith: { a, _ in a })
        var names: [String] = [], at = n
        while at.parent != 0 {
            names.append(at.name)
            guard let up = by[at.parent] else { break }
            at = up
        }
        var path = folder ?? ""
        for name in names.reversed() { path += path.hasSuffix("/") ? name : "/" + name }
        if path == home || path.hasPrefix(home + "/") { path = "~" + path.dropFirst(home.count) }
        return DisplayText.safe(path)
    }

    public func checkSize(_ id: String, _ on: Bool) {
        if on { sizeQuestion?.checked.insert(id) } else { sizeQuestion?.checked.remove(id) }
    }

    public func cancelSizeQuestion() { sizeQuestion = nil }

    /// The person's yes. Only the button of the question calls it.
    public func moveSizes() async {
        guard state == .list, var q = sizeQuestion, q.canMove else { return }
        guard q.dryRun == dryRun else { sizeQuestion = nil; return }
        guard sizeArmed else { return }
        if q.countNeeded > 0, !q.secondAsk {
            q.secondAsk = true; q.askedAt = now(); sizeQuestion = q
            armingTick += 1
            return
        }
        sizeQuestion = nil
        generation += 1
        let g = generation
        state = .running(done: 0, total: q.rows.count, current: "", dryRun: q.dryRun)
        executeSent = false; cancelRequested = false; currentCallID = nil; runOutcomes = []

        // The yes counts for what was shown: the items are planned again, and one that holds more now is asked
        // about again.
        let again = await sizePlan(ids: q.rows.map(\.id), count: q.countNeeded > 0 ? q.countNeeded : nil)
        guard g == generation, case .running = state else { return }
        if cancelRequested { cancelRequested = false; state = .list; return }
        guard case .ready(let plan) = again else {
            state = .list
            if case .refused(let text) = again { sizeNotice = text }
            return
        }
        let shown = Dictionary(q.rows.map { ($0.id, $0) }, uniquingKeysWith: { a, _ in a })
        let grew = plan.accepted.count != q.rows.count || plan.accepted.contains { a in
            guard let row = shown[a.item], a.action == "trash" else { return true }
            return a.entries > row.entries || a.sizeOnDisk > row.size || a.newest > row.newest
                || (!a.synced.isEmpty && a.synced != row.synced)
        }
        let count = plan.files?.countRequired == true ? plan.files?.countNeeded ?? 0 : 0
        if grew || (count > 0 && count != q.countNeeded) {
            state = .list
            sizeNotice = SizeRemoveText.askedAgain
            sizeQuestion = sizeQuestion(of: plan)
            sizeQuestion?.asked = true
            return
        }
        await runSizes(plan: plan.plan, question: q, generation: g)
    }

    /// The run of a move: the same call id, Stop, Quit and lost helper as every run.
    private func runSizes(plan: String, question q: SizeQuestion, generation g: Int) async {
        var moved: Set<String> = []
        var stayed: [String] = []
        var failed: Set<Int> = []
        var stale = false
        var runError = ""
        let names = Dictionary(q.rows.map { ($0.id, $0.path) }, uniquingKeysWith: { a, _ in a })
        executeSent = true
        do {
            let call = try await client.execute(plan: plan, dryRun: q.dryRun, removal: .trash, confirmedPermanent: nil)
            guard g == generation else { return }
            currentCallID = call.id
            if cancelRequested { try? await client.cancel(call.id) }
            var done = false
            runError = ""
            events: for try await ev in call.events {
                guard g == generation else { return }
                switch ev {
                case .result(let r):
                    runOutcomes.append(ItemOutcome(itemID: r.item, path: r.path.isEmpty ? names[r.item] ?? "" : r.path,
                                                   state: r.state, reason: r.reason, bytes: r.bytes,
                                                   trashedTo: r.trashedTo, detail: r.detail, label: "", action: r.action))
                    guard r.dryRun == q.dryRun else {
                        await interrupt(message: "Preen's helper reported another kind of run than the one asked for.",
                                        dryRun: false, generation: g)
                        return
                    }
                    state = .running(done: runOutcomes.count, total: q.rows.count, current: names[r.item] ?? "",
                                     dryRun: q.dryRun)
                    if r.state == (q.dryRun ? "would-trash" : "trashed") {
                        moved.insert(r.item)
                    } else {
                        if ["changed", "gone", "not-found"].contains(r.reason) { stale = true }
                        let why = SizeRemoveText.stayed(reason: r.reason, detail: r.detail)
                        stayed.append("\(names[r.item] ?? ""): \(why)")
                        if r.state == "failed" { failed.insert(stayed.count - 1) }
                    }
                case .runDone(let d):
                    done = true
                    runError = d.error?.message ?? ""
                    break events
                case .error(let e):
                    guard runOutcomes.isEmpty else {
                        await interrupt(message: e.message, dryRun: q.dryRun, generation: g)
                        return
                    }
                    endSizes(notice: SizeRemoveText.refusal(code: e.code, message: e.message))
                    return
                default: break
                }
            }
            guard g == generation else { return }
            if !done {
                await interrupt(message: "Preen's helper ended the run without a summary.", dryRun: q.dryRun, generation: g)
                return
            }
        } catch {
            guard g == generation else { return }
            if case .engineExited(let e)? = error as? EngineError {
                engineStopped = true
                await interrupt(message: EngineText.exitMessage(e), dryRun: q.dryRun, generation: g)
            } else {
                await interrupt(message: "The connection to Preen's helper failed.", dryRun: q.dryRun, generation: g)
            }
            return
        }
        if !q.dryRun { for row in q.rows where moved.contains(row.id) { dropSizeNode(row.node) } }
        var lines = [SizeRemoveText.moved(moved.count, dryRun: q.dryRun)]
        // What the question named and got no result is said to have none.
        let told = Set(runOutcomes.map(\.itemID))
        for row in q.rows where !told.contains(row.id) {
            stayed.append("\(row.path): No result was received for it.")
            failed.insert(stayed.count - 1)
        }
        lines += stayed
        if !runError.isEmpty { lines.append(DisplayText.safe(runError)) }
        if stale { lines.append(SizeRemoveText.old) }
        let notice = lines.joined(separator: "\n")
        endSizes(notice: notice)
        sizeReport = SizeReport(notice: notice, head: lines[0],
                                stayed: stayed.enumerated().map { .init(line: $0.element, failed: failed.contains($0.offset)) },
                                old: stale)
    }

    private func endSizes(notice: String) {
        executeSent = false; cancelRequested = false; currentCallID = nil
        state = .list
        sizeTicked = []
        sizeNotice = notice
    }

    /// Takes a moved node and what it held out of the tree and out of the sizes of the folders around it, so
    /// that no second walk is needed.
    func dropSizeNode(_ id: Int) {
        guard let gone = sizeNodes.first(where: { $0.id == id }) else { return }
        var out: Set<Int> = [id]
        // Parents come before their children, so one pass finds all of them.
        for n in sizeNodes where out.contains(n.parent) { out.insert(n.id) }
        var nodes = sizeNodes.filter { !out.contains($0.id) }
        var up = gone.parent
        while up != 0, let i = nodes.firstIndex(where: { $0.id == up }) {
            nodes[i].onDisk -= gone.onDisk
            nodes[i].logical -= gone.logical
            nodes[i].cloud -= gone.cloud
            nodes[i].entries -= gone.entries
            up = nodes[i].parent
        }
        sizesVersion += 1
        sizesListOf = nil
        sizeNodes = nodes
        sizeBack = []; sizeForward = []
        sizeTrail = sizeTrail.filter { !out.contains($0) }
    }

    private enum SizePlan { case ready(PlanReadyEvent), refused(String) }

    private func sizePlan(ids: [String], count: Int?) async -> SizePlan {
        let yes = Dictionary(uniqueKeysWithValues: ids.map { ($0, true) })
        do {
            let call = try await client.planFiles(session: session, items: ids, confirmed: yes, confirmedCount: count)
            for try await ev in call.events {
                if case .planReady(let p) = ev { return .ready(p) }
                if case .error(let e) = ev { return .refused(SizeRemoveText.refusal(code: e.code, message: e.message)) }
            }
        } catch {
            if case .engine(let code, let message)? = error as? EngineError {
                return .refused(SizeRemoveText.refusal(code: code, message: message))
            }
        }
        return .refused(SizeRemoveText.failed)
    }
}
