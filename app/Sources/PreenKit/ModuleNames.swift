import Foundation

/// The names the window shows for each module, and the order and sections of
/// the sidebar. One table keyed by the module's id: the engine's ids and its
/// own names stay as they are, and so does the command line.
public enum ModuleNames {
    /// One block of the sidebar. A section without a title is a first row that
    /// stands alone (the Overview).
    public struct Section: Equatable, Sendable {
        public let title: String?
        public let ids: [String]
    }

    /// The sidebar, top to bottom. The Overview stands first, alone, and is
    /// drawn only when the window offers it (the engine says it has the capability).
    public static let sections: [Section] = [
        Section(title: nil, ids: ["overview"]),
        Section(title: "Space", ids: ["cleanup", "applications", "files", "extensions"]),
        Section(title: "Speed", ids: ["memory", "startup", "maintenance", "updates", "network"]),
        // Two rows of the same rank: "Malware" (module id `protection`) and "Firewall".
        Section(title: "Protection", ids: ["protection", "firewall", "privacy"]),
        Section(title: "Agents", ids: ["agents"]),
        Section(title: "For Developers", ids: ["developer", "virtual-machines", "ai-models"]),
    ]

    /// The title of the section for a module the table does not know.
    public static let otherSection = "More"

    /// The shown name of each module.
    public static let names: [String: String] = [
        "overview": "Overview",
        "cleanup": "Junk Files",
        "applications": "Apps",
        "files": "Large Files",
        "memory": "Memory",
        "startup": "Startup",
        "maintenance": "Maintenance",
        "updates": "Updates",
        "extensions": "Extensions",
        "network": "Network",
        "firewall": "Firewall",
        "protection": "Malware",
        "developer": "Code and Builds",
        "virtual-machines": "Virtual Machines",
        "ai-models": "AI Models",
        "privacy": "Privacy",
        "agents": "Agents",
    ]

    /// The name to show for a module, or `fallback` (the engine's title) when
    /// the table does not know the id.
    public static func name(for id: String, fallback: String) -> String {
        names[id] ?? (fallback.isEmpty ? id : fallback)
    }

    /// The ids of `available`, arranged into the sidebar's sections: the known
    /// ones in table order, then any the table does not know in one last
    /// section, so no module of the engine is ever left out. Sections with no
    /// row are dropped.
    public static func layout(available: [String]) -> [Section] {
        let have = Set(available)
        var known = Set<String>()
        var out: [Section] = []
        for s in sections {
            let ids = s.ids.filter { have.contains($0) }
            known.formUnion(s.ids)
            if !ids.isEmpty { out.append(Section(title: s.title, ids: ids)) }
        }
        let extra = available.filter { !known.contains($0) }
        if !extra.isEmpty { out.append(Section(title: otherSection, ids: extra)) }
        return out
    }
}
