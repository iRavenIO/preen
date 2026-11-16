import Testing
@testable import PreenKit

@Suite struct ModuleNamesTests {
    @Test func theNamesAreTheOnesTheOwnerChose() {
        #expect(ModuleNames.name(for: "cleanup", fallback: "Cleanup") == "Junk Files")
        #expect(ModuleNames.name(for: "applications", fallback: "Applications") == "Apps")
        #expect(ModuleNames.name(for: "developer", fallback: "Developer") == "Code and Builds")
        #expect(ModuleNames.name(for: "virtual-machines", fallback: "x") == "Virtual Machines")
        #expect(ModuleNames.name(for: "ai-models", fallback: "x") == "AI Models")
        #expect(ModuleNames.name(for: "memory", fallback: "x") == "Memory")
        #expect(ModuleNames.name(for: "startup", fallback: "x") == "Startup")
    }

    @Test func anUnknownModuleKeepsTheEnginesName() {
        #expect(ModuleNames.name(for: "new-module", fallback: "New") == "New")
        #expect(ModuleNames.name(for: "new-module", fallback: "") == "new-module")
        #expect(ModuleNames.name(for: "files", fallback: "Files") == "Large Files")
    }

    @Test func theSidebarHasTheSectionsInOrder() {
        let all = ["cleanup", "applications", "files", "memory", "startup", "developer", "virtual-machines", "ai-models"]
        let layout = ModuleNames.layout(available: all)
        #expect(layout.map(\.title) == ["Space", "Speed", "For Developers"])
        #expect(layout[0].ids == ["cleanup", "applications", "files"])
        #expect(layout[1].ids == ["memory", "startup"])
        #expect(layout[2].ids == ["developer", "virtual-machines", "ai-models"])
    }

    @Test func aSectionWithNoRowIsDroppedAndNoModuleIsLeftOut() {
        let layout = ModuleNames.layout(available: ["developer", "cleanup", "new-module"])
        #expect(layout.map(\.title) == ["Space", "For Developers", "More"])
        #expect(layout.flatMap(\.ids) == ["cleanup", "developer", "new-module"])
    }

    @Test func theOverviewWillStandFirstWithoutASection() {
        // The table has an untitled first section for it. Until "overview" is in it, nothing is drawn.
        #expect(ModuleNames.sections.first?.title == nil)
        #expect(ModuleNames.layout(available: ["cleanup"]).first?.title == "Space")
    }
}
