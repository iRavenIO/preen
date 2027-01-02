import Foundation
import Testing
@testable import PreenKit

@Suite struct AppStoreUpdatesTests {
    @Test func theSettingIsReadAndNeverGuessed() throws {
        let folder = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: folder) }
        let file = folder.appendingPathComponent("s.plist")
        for (content, want) in [(["AutoUpdate": true] as [String: Any], true as Bool?), (["AutoUpdate": false], false), (["Other": true], nil), (["AutoUpdate": "x"], nil)] {
            try PropertyListSerialization.data(fromPropertyList: content, format: .xml, options: 0).write(to: file)
            #expect(AppStoreUpdates.automatic(at: file.path) == want)
        }
        try Data("no plist".utf8).write(to: file)
        #expect(AppStoreUpdates.automatic(at: file.path) == nil)
        #expect(AppStoreUpdates.automatic(at: folder.appendingPathComponent("none").path) == nil)
        #expect(Set([true, false, nil].map(AppStoreUpdates.words)).count == 3)
    }
}
