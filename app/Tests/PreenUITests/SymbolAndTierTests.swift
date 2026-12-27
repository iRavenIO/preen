import AppKit
import SwiftUI
import Testing
@testable import PreenKit
@testable import PreenUI

/// The symbol table, the size figure and the tiers.
@Suite(.serialized) @MainActor
struct SymbolAndTierTests {
    @Test func everySymbolOfTheTableExists() {
        for name in CategorySymbol.allSymbols {
            #expect(NSImage(systemSymbolName: name, accessibilityDescription: nil) != nil, "no symbol named \(name)")
        }
    }

    @Test func everyModuleAndGroupOfTheCatalogueHasItsOwnTile() {
        for id in ["cleanup", "applications", "developer", "virtual-machines", "ai-models", "memory", "startup"] {
            #expect(CategorySymbol.modules[id] != nil, "no tile for the module \(id)")
        }
        for id in ["user-caches", "user-logs", "crash-reports", "browser-caches", "trash", "installers", "mail-downloads", "ios-backups",
                   "xcode", "simulators", "package-caches", "editor-caches", "project-build-folders",
                   "docker", "linux-vms", "other-vms", "android", "ai-assistants", "ollama", "lm-studio", "hugging-face", "other-ai-apps",
                   "installed-apps", "leftovers"] {
            #expect(CategorySymbol.groups[id] != nil, "no tile for the group \(id)")
        }
    }

    @Test func anUnknownIdGetsTheNeutralTileAndNeverNothing() {
        #expect(CategorySymbol.module("no-such-module").symbol == CategorySymbol.fallback.symbol)
        #expect(CategorySymbol.group("no-such-group").symbol == "circle.grid.2x2")
        #expect(CategorySymbol.startup(kind: "no-such-kind").symbol == CategorySymbol.fallback.symbol)
        #expect(CategorySymbol.outcome("no-such-state").symbol == CategorySymbol.fallback.symbol)
    }

    @Test func theTwoScreensThatAreNoModulesUseTheEnginelessKeys() {
        #expect(CategorySymbol.memoryKey == AppModel.memoryID)
        #expect(CategorySymbol.startupKey == AppModel.startupID)
    }

    @Test func aSizeIsSplitIntoDigitsAndUnit() {
        #expect(Format.sizeParts(1_840_000_000) == (digits: "1.84", unit: "GB"))
        #expect(Format.sizeParts(620_000_000) == (digits: "620", unit: "MB"))
        #expect(Format.sizeParts(0) == (digits: "0", unit: "bytes"))
        #expect(Format.sizeParts(1) == (digits: "1", unit: "byte"))
    }

    @Test func everyTierHasItsOwnSymbol() {
        let all: [ReasonTier] = [.note, .caution, .locked, .failed]
        #expect(Set(all.map(\.symbol)).count == 4)
        #expect(ReasonTier.caution.spoken != "" && ReasonTier.failed.spoken != "" && ReasonTier.locked.spoken != "")
    }

    @Test func theMotionCurvesHaveAReduceMotionForm() {
        // A press has nothing left to move; every other curve becomes a plain fade or keeps colour only.
        #expect(Motion.Curve.press.resolved(reduceMotion: true) == nil)
        #expect(Motion.Curve.roll.resolved(reduceMotion: true) == nil)
        #expect(Motion.Curve.screen.resolved(reduceMotion: true) == Motion.fade)
        #expect(Motion.Curve.snappy.resolved(reduceMotion: true) == Motion.fade)
        #expect(Motion.Curve.standard.resolved(reduceMotion: false) == Motion.standard)
    }

    @Test func settingsNamesTheEngineVersion() {
        #expect(SettingsText.engineLine("0.1.0") == "Version 0.1.0")
    }

    @Test func memoryIsLabelledGBAndNeverGiB() {
        #expect(MemoryText.size(17_179_869_184) == "16.0 GB")
        #expect(MemoryText.size(344_064_000) == "328 MB")
        #expect(!MemoryText.size(1_099_511_627_776 * 2).contains("i"))
    }
}
