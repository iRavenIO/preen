import Foundation
import Testing
@testable import PreenKit

@MainActor
@Suite struct PreferencesTests {
    @Test func testShowHostNamesDefaultsToOn() {
        #expect(Preferences().showHostNames)
        let store = MemoryPreferenceStore()
        #expect(Preferences(store: store).showHostNames)
        // A never-set key reads nil, not false.
        #expect(store.object(forKey: Preferences.showHostNamesKey) == nil)
        // Another setting kept as false does not turn it off.
        store.set(false, forKey: Preferences.developerModeKey)
        #expect(Preferences(store: store).showHostNames)
    }

    @Test func testShowHostNamesIsStored() {
        let store = MemoryPreferenceStore()
        let p = Preferences(store: store)
        p.showHostNames = false
        #expect(store.object(forKey: Preferences.showHostNamesKey) as? Bool == false)
        #expect(!Preferences(store: store).showHostNames)
        p.showHostNames = true
        #expect(store.object(forKey: Preferences.showHostNamesKey) as? Bool == true)
        #expect(Preferences(store: store).showHostNames)
    }
}
