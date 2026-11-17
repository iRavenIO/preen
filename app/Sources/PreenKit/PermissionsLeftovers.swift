import Foundation

/// The capability of the engine's hello that says the groups of leftover permissions and of command line tools exist.
public let permissionsLeftoversCapability = "permissions-leftovers"

/// What kind of leftover a row is, which decides what the window can offer for it (design 4.7.1).
public enum LeftoverKind: Equatable, Sendable {
    /// An app that is gone, by its bundle id: the pane button only. Nothing resets it in this version.
    case bundle
    /// A program with a path: macOS gives no way for Preen to remove it, whether the program is present or missing.
    case tool
    /// A system extension of an app that is gone.
    case systemExtension
    /// A VPN configuration of an app that is gone.
    case vpn
}

extension PermissionsModel {
    func inLeftoverGroups(_ id: String) -> Bool {
        guard leftoversEnabled, let s = snapshot else { return false }
        // With a reason there are no leftover rows: the rows stay in the lists they were in, none is dropped.
        return (s.leftoversReason.isEmpty && s.leftovers.contains(id)) || s.tools.contains(id)
    }

    /// The rows that are leftover permissions, in the engine's order. Empty without the capability and when the
    /// engine gives a reason instead.
    public var leftoverRows: [PermRowBody] {
        guard leftoversEnabled, let s = snapshot, s.leftoversReason.isEmpty else { return [] }
        return pick(s.leftovers)
    }

    /// The rows of command line tools: a present program that no app owns. They are not leftovers.
    public var toolRows: [PermRowBody] {
        guard leftoversEnabled, let s = snapshot else { return [] }
        return pick(s.tools)
    }

    /// True when the group of leftover permissions is shown at all: the capability is there and a reading was taken.
    public var showsLeftovers: Bool { leftoversEnabled && snapshot != nil }

    /// The leftovers by permission, with the permissions in the order of the list by permission. Each section is
    /// a permission with the rows of its grants; the count is the number of grants.
    public var leftoverSections: [PermissionSection] { Self.sections(of: leftoverRows, order: snapshot?.byService.map(\.group) ?? []) }

    static func sections(of rows: [PermRowBody], order: [String]) -> [PermissionSection] {
        var titles = order.filter { g in rows.contains { $0.group == g } }
        for r in rows where !titles.contains(r.group) { titles.append(r.group) }
        return titles.map { t in PermissionSection(title: t, rows: rows.filter { $0.group == t }) }
    }

    /// The sentence for why the group is not listed, or nil when it is.
    public var leftoversReasonText: String? {
        guard leftoversEnabled, let r = snapshot?.leftoversReason, !r.isEmpty else { return nil }
        return PermissionsText.leftoversReason(r)
    }

    /// The names (in words) of the sources that could not be read, so that the lists of leftovers may be short.
    public var leftoversUnknownSources: [String] {
        guard leftoversEnabled, let s = snapshot else { return [] }
        return s.leftoversUnknown.map { PermissionsText.source($0) }
    }

    /// The quiet line that says the lists may be short, or nil when every source was read.
    public var leftoversUnknownLine: String? {
        let names = leftoversUnknownSources
        return names.isEmpty ? nil : PermissionsText.leftoversUnknownLine(names)
    }

    /// How many grants the leftover group holds and how many command line tools, for a line in another screen.
    public var leftoverCount: Int { leftoverRows.count }

    public func kind(of row: PermRowBody) -> LeftoverKind {
        if row.clientKind == "path" { return .tool }
        if row.db == "extensions" || row.pane == "extensions" { return .systemExtension }
        if row.db == "vpn" || row.pane == "vpn" { return .vpn }
        return .bundle
    }
}
