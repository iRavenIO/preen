import Foundation
@testable import PreenKit

/// Recorded data for the Developer, Virtual Machines and AI Models screens.
/// Made-up, under a made-up home.
extension Recorded {
    static let fourModules: [HelloModule] = [
        HelloModule(id: "cleanup", title: "Cleanup", summary: "Clear out caches, logs and leftovers that are safe to remove."),
        HelloModule(id: "developer", title: "Developer",
                    summary: "Build output, package downloads, simulators and editor caches that the tools fetch or build again.",
                    groups: [
                        HelloModuleGroup(id: "xcode", title: "Xcode"),
                        HelloModuleGroup(id: "simulators", title: "Simulators"),
                        HelloModuleGroup(id: "package-caches", title: "Package caches"),
                        HelloModuleGroup(id: "editor-caches", title: "Editor caches"),
                        HelloModuleGroup(id: "project-build-folders", title: "Project build folders"),
                    ]),
        HelloModule(id: "virtual-machines", title: "Virtual Machines",
                    summary: "The disks of virtual machines and containers, listed one by one and removed only after a yes for each.",
                    groups: [
                        HelloModuleGroup(id: "docker", title: "Docker"),
                        HelloModuleGroup(id: "linux-vms", title: "Linux VMs"),
                        HelloModuleGroup(id: "other-vms", title: "Mac and other VMs"),
                        HelloModuleGroup(id: "android", title: "Android"),
                    ]),
        HelloModule(id: "ai-models", title: "AI Models",
                    summary: "Language and image models downloaded to this Mac, each listed with its size and removed only after a yes.",
                    groups: [
                        HelloModuleGroup(id: "ollama", title: "Ollama"),
                        HelloModuleGroup(id: "lm-studio", title: "LM Studio"),
                        HelloModuleGroup(id: "hugging-face", title: "Hugging Face"),
                        HelloModuleGroup(id: "other-ai-apps", title: "Other apps"),
                    ]),
    ]

    static let searchFolders = [home + "/Code", home + "/Sites"]

    /// An item of the Developer, Virtual Machines or AI Models module.
    static func entry(_ id: String, _ path: String, module: String, group: String, rule: String, title: String,
                      mb: Int64, nominalMB: Int64? = nil, days: Double? = nil, risk: String = "safe",
                      remove: String? = nil, pre: Bool = false, label: String = "", command: [String]? = nil,
                      fromTool: Bool = false, refuses: Bool = false) -> ItemBody {
        ItemBody(id: id, path: path, rule: rule, module: module, group: group, title: title, risk: risk, remove: remove ?? (command == nil ? "delete" : "command"),
                 preselected: pre, sizeOnDisk: mb * 1_000_000, nominalSize: (nominalMB ?? mb) * 1_000_000,
                 lastUsed: days.map(ago), command: command,
                 tool: command == nil ? "" : (rule.hasPrefix("ai.") ? "ollama" : "xcrun"), label: label, sizeFromTool: fromTool, toolRefuses: refuses)
    }

    static func scan(_ items: [ItemBody], _ groups: [GroupBody], notes: [NoteBody] = []) -> [ScreenEngine.Step] {
        items.map { .event(.item(ItemEvent(requestID: "x", item: $0))) } + [
            .event(.scanDone(ScanDoneEvent(requestID: "x", session: "s1", notes: notes, groups: groups,
                                           free: FreeBody(raw: 48_200_000_000, withPurgeable: 61_000_000_000))))
        ]
    }

    // MARK: Developer

    static let developerItems: [ItemBody] = [
        entry("x1", home + "/Library/Developer/Xcode/DerivedData/Notes-abc123", module: "developer", group: "xcode",
              rule: "developer.xcode.derived-data", title: "Derived data", mb: 3_100, days: 12, pre: true),
        entry("x2", home + "/Library/Developer/Xcode/Archives/2026-09-02/Notes.xcarchive", module: "developer",
              group: "xcode", rule: "developer.xcode.archives", title: "Archives", mb: 1_400, days: 70,
              risk: "review", remove: "trash"),
        entry("x3", home + "/Library/Developer/Xcode/iOS DeviceSupport/16.4 (20E247)", module: "developer",
              group: "xcode", rule: "developer.xcode.device-support", title: "Device support", mb: 2_200, days: 150, pre: true),
        entry("s1", home + "/Library/Developer/CoreSimulator/Devices/4F0A1B2C-0000-4000-8000-00000000A001",
              module: "developer", group: "simulators", rule: "developer.simulators.unavailable",
              title: "Unavailable simulators", mb: 1_800, days: 200, pre: true, label: "iPad (9th generation)",
              command: ["--no-cache", "simctl", "delete", "4F0A1B2C-0000-4000-8000-00000000A001"]),
        entry("s2", home + "/Library/Developer/CoreSimulator/Caches/dyld", module: "developer", group: "simulators",
              rule: "developer.simulators.caches", title: "Simulator caches", mb: 640, days: 6, pre: true),
        entry("p1", home + "/.npm/_cacache", module: "developer", group: "package-caches",
              rule: "developer.packages.npm", title: "npm cache", mb: 1_200, days: 3, pre: true),
        entry("p2", home + "/.cargo/registry/cache", module: "developer", group: "package-caches",
              rule: "developer.packages.cargo-registry", title: "Cargo registry", mb: 2_900, days: 20, pre: true),
        entry("e1", home + "/Library/Application Support/Code/CachedData", module: "developer", group: "editor-caches",
              rule: "developer.editors.vscode", title: "VS Code caches", mb: 420, days: 4, pre: true),
    ]

    /// A scan before any search folder is named, with the Go tool missing.
    static let developerGroups: [GroupBody] = [
        GroupBody(id: "xcode", title: "Xcode", rules: ["developer.xcode.derived-data", "developer.xcode.archives", "developer.xcode.device-support"],
                  items: 3, size: 6_700_000_000),
        GroupBody(id: "simulators", title: "Simulators", rules: ["developer.simulators.unavailable", "developer.simulators.caches"],
                  items: 2, size: 2_440_000_000),
        GroupBody(id: "package-caches", title: "Package caches",
                  rules: ["developer.packages.go-modules", "developer.packages.npm", "developer.packages.cargo-registry"],
                  items: 2, size: 4_100_000_000),
        GroupBody(id: "editor-caches", title: "Editor caches", rules: ["developer.editors.vscode"], items: 1, size: 420_000_000),
        GroupBody(id: "project-build-folders", title: "Project build folders", rules: ["developer.build.node-modules"],
                  items: 0, size: 0, state: "empty"),
    ]

    static let developerNotes: [NoteBody] = [
        NoteBody(rule: "developer.packages.go-modules", path: "/usr/local/go/bin/go", reason: "tool-missing"),
        NoteBody(rule: "project-build-folders", reason: "no-roots"),
    ]

    // MARK: Simulators

    static let simulatorItems: [ItemBody] = [
        entry("r1", "/Library/Developer/CoreSimulator/Volumes/iOS_21F79", module: "developer", group: "simulators",
              rule: "developer.simulators.runtimes", title: "Simulator runtimes", mb: 7_900, days: 40, risk: "review",
              label: "iOS 17.5 (21F79)", command: ["--no-cache", "simctl", "runtime", "delete", "8C1E4D10-5B2A-4C7E-9F01-3A6D2B7E5C11"],
              fromTool: true),
        entry("r2", "/Library/Developer/CoreSimulator/Volumes/watchOS_21S355", module: "developer", group: "simulators",
              rule: "developer.simulators.runtimes", title: "Simulator runtimes", mb: 3_400, days: 90, risk: "review",
              label: "watchOS 10.5 (21T575)", command: ["--no-cache", "simctl", "runtime", "delete", "0B7A9C22-1D3E-4F50-8A61-7C4E2D9B3F05"],
              fromTool: true, refuses: true),
        entry("r3", "/Library/Developer/CoreSimulator/Volumes/tvOS_21K69", module: "developer", group: "simulators",
              rule: "developer.simulators.runtimes", title: "Simulator runtimes", mb: 3_100, days: 120, risk: "review",
              label: "tvOS 17.5 (21L569)", command: ["--no-cache", "simctl", "runtime", "delete", "5D2F8E33-9A14-4B6C-A7E2-1F0C8B4D6A92"],
              fromTool: true),
        entry("d1", home + "/Library/Developer/CoreSimulator/Devices/9F2A6C41-3B7D-4E08-B5A9-2C1D8E7F4A63", module: "developer",
              group: "simulators", rule: "developer.simulators.available", title: "Simulators", mb: 1_800, days: 14,
              risk: "review", label: "iPhone 15 Pro (iOS 17.5)",
              command: ["--no-cache", "simctl", "delete", "9F2A6C41-3B7D-4E08-B5A9-2C1D8E7F4A63"]),
        entry("d2", home + "/Library/Developer/CoreSimulator/Devices/4F0A1B2C-0000-4000-8000-00000000A001", module: "developer",
              group: "simulators", rule: "developer.simulators.unavailable", title: "Unavailable simulators", mb: 1_100, days: 200,
              pre: true, label: "iPad (9th generation) (iOS 15.2)",
              command: ["--no-cache", "simctl", "delete", "4F0A1B2C-0000-4000-8000-00000000A001"]),
        entry("c1", home + "/Library/Developer/CoreSimulator/Caches/dyld", module: "developer", group: "simulators",
              rule: "developer.simulators.caches", title: "Simulator caches", mb: 640, days: 6, pre: true),
    ]

    static let simulatorGroups: [GroupBody] = developerGroups.map { g in
        g.id == "simulators"
            ? GroupBody(id: "simulators", title: "Simulators", rules: g.rules, items: 6, size: 18_040_000_000, selected: 2, selectedSize: 1_740_000_000)
            : g
    }

    // MARK: AI models

    static let modelItems: [ItemBody] = [
        entry("o1", home + "/.ollama/models/manifests/registry.ollama.ai/library/llama3/8b", module: "ai-models",
              group: "ollama", rule: "ai.ollama.models", title: "Ollama models", mb: 4_700, days: 9, risk: "never-auto",
              label: "llama3:8b", command: ["rm", "llama3:8b"]),
        entry("o2", home + "/.ollama/models/manifests/registry.ollama.ai/library/mistral/7b", module: "ai-models",
              group: "ollama", rule: "ai.ollama.models", title: "Ollama models", mb: 4_100, days: 75, risk: "never-auto",
              label: "mistral:7b", command: ["rm", "mistral:7b"]),
        entry("o3", home + "/.ollama/models/manifests/registry.ollama.ai/library/codellama/13b", module: "ai-models",
              group: "ollama", rule: "ai.ollama.models", title: "Ollama models", mb: 7_400, days: 160, risk: "never-auto",
              label: "codellama:13b", command: ["rm", "codellama:13b"]),
        entry("o4", home + "/.ollama/models/manifests/registry.ollama.ai/library/qwen2/7b-instruct", module: "ai-models",
              group: "ollama", rule: "ai.ollama.models", title: "Ollama models", mb: 4_400, days: 20, risk: "never-auto",
              label: "qwen2:7b-instruct", command: ["rm", "qwen2:7b-instruct"]),
        entry("m1", home + "/.lmstudio/models/lmstudio-community/Meta-Llama-3-8B-Instruct-GGUF", module: "ai-models",
              group: "lm-studio", rule: "ai.lmstudio.models", title: "LM Studio models", mb: 4_900, days: 33,
              risk: "never-auto", remove: "trash"),
    ]

    static let modelGroups: [GroupBody] = [
        GroupBody(id: "ollama", title: "Ollama", rules: ["ai.ollama.models"], items: 4, size: 20_600_000_000),
        GroupBody(id: "lm-studio", title: "LM Studio", rules: ["ai.lmstudio.models"], items: 1, size: 4_900_000_000),
        GroupBody(id: "hugging-face", title: "Hugging Face", rules: ["ai.huggingface.repositories"], items: 0, size: 0, state: "empty"),
        GroupBody(id: "other-ai-apps", title: "Other apps", rules: ["ai.apps.gpt4all"], items: 0, size: 0, state: "empty"),
    ]

    // MARK: Virtual machines

    static let vmItems: [ItemBody] = [
        entry("v1", home + "/Library/Containers/com.docker.docker/Data/vms/0/data/Docker.raw", module: "virtual-machines",
              group: "docker", rule: "vm.docker.desktop-disk", title: "Docker Desktop disk", mb: 12_400, nominalMB: 64_000,
              days: 2, risk: "never-auto", remove: "trash"),
        entry("v2", home + "/.colima/_lima/colima/diffdisk", module: "virtual-machines", group: "linux-vms",
              rule: "vm.linux.colima", title: "Colima machine", mb: 9_100, nominalMB: 60_000, days: 25,
              risk: "never-auto", remove: "trash"),
        entry("v3", home + "/.lima/default/diffdisk", module: "virtual-machines", group: "linux-vms",
              rule: "vm.linux.lima", title: "Lima instance", mb: 5_300, nominalMB: 100_000, days: 140,
              risk: "never-auto", remove: "trash"),
        entry("v4", home + "/.android/avd/Pixel_8_API_34.avd", module: "virtual-machines", group: "android",
              rule: "vm.android.avd", title: "Android virtual device", mb: 6_200, days: 55, risk: "never-auto", remove: "trash"),
    ]

    static let vmGroups: [GroupBody] = [
        GroupBody(id: "docker", title: "Docker", rules: ["vm.docker.desktop-disk"], items: 1, size: 12_400_000_000),
        GroupBody(id: "linux-vms", title: "Linux VMs", rules: ["vm.linux.colima", "vm.linux.lima"], items: 2, size: 14_400_000_000),
        GroupBody(id: "other-vms", title: "Mac and other VMs", rules: ["vm.other.utm"], items: 0, size: 0, state: "empty"),
        GroupBody(id: "android", title: "Android", rules: ["vm.android.avd"], items: 1, size: 6_200_000_000),
    ]
}
