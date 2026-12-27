import Foundation

/// One line of the "What will happen" disclosure: where the helper will move one item.
public struct RootStep: Equatable, Sendable, Identifiable {
    public var id: String
    public var path: String
    /// Where it goes. Empty when the dry run did not say.
    public var to: String
    /// What the dry run said when it would not move the item, in words.
    public var note: String

    /// "path, to the Trash at /Users/x/.Trash/name".
    public var line: String { to.isEmpty ? path : "\(path)  \u{2192}  \(to)" }
}

/// What the person reads before a real clean whose plan holds system items. It is
/// made from `plan_ready`: the counts are the engine's, never added up from the rows.
/// This is the one confirmation: it covers the person's part and the system part.
public struct RootPreview: Equatable, Sendable {
    /// Both parts together: what the yes is for.
    public var count: Int
    public var bytes: Int64
    public var personCount: Int
    public var personBytes: Int64
    public var rootCount: Int
    public var rootBytes: Int64
    /// The sentences for the person's own items, as the normal question words them.
    public var personLines: [String]
    /// "As administrator: 2 items, 12.3 kB. They go to your Trash. ..."
    public var rootText: String
    /// The dry run's lines for the system part.
    public var steps: [RootStep]
    /// What the plan left out, with the reason in words.
    public var left: [StayPart]
    /// The sentences the plan states about what it accepts, each once. A plug-in of all accounts can stop the sound.
    public var notes: [String]

    /// Nil when the plan accepts system items but carries no `administrator` block, or one that
    /// disagrees with what it accepts: nothing is shown or run from such a plan.
    public init?(plan: PlanReadyEvent, items byID: [String: ItemBody]) {
        guard let admin = plan.administrator, admin.items == plan.accepted.filter({ $0.by == administratorBy }).count else { return nil }
        rootCount = admin.items
        rootBytes = admin.bytes
        let own = plan.accepted.filter { $0.by != administratorBy }
        personCount = plan.person?.items ?? own.count
        personBytes = plan.person?.bytes ?? own.reduce(0) { $0 + (byID[$1.item]?.sizeOnDisk ?? 0) }
        count = personCount + rootCount
        bytes = personBytes + rootBytes
        // The person's part is worded as the normal question words it, with its closing lines.
        personLines = CleanPrompt(items: own.compactMap { byID[$0.item] }).lines
        rootText = SystemText.rootPart(items: rootCount, bytes: rootBytes)
        steps = admin.dry.map { d in
            let note = d.state == "trashed" || d.state.isEmpty ? "" : ResultText.text(reason: d.reason, detail: d.detail)
            return RootStep(id: d.item, path: d.path.isEmpty ? (byID[d.item]?.path ?? "") : d.path, to: d.trashedTo, note: note)
        }
        var said: [String] = []
        for n in plan.accepted.flatMap(\.notes).map({ DisplayText.safe($0) }) where !said.contains(n) { said.append(n) }
        notes = said
        left = plan.rejected.map { r in
            let it = byID[r.item]
            return StayPart(id: r.item, part: it?.displayName ?? r.item, path: it?.path ?? "", reason: r.reason,
                            text: AppPlan.reasonText(r.reason, detail: r.detail, isBundle: false))
        }.sorted { $0.path < $1.path }
    }

    /// "Clean 12.3 GB?"
    public var title: String { "Clean \(SizeText.format(bytes))?" }
    /// "Clean 12.3 GB".
    public var buttonLabel: String { "Clean \(SizeText.format(bytes))" }
    /// "7 items."
    public var summary: String { count == 1 ? "1 item." : "\(count) items." }
}
