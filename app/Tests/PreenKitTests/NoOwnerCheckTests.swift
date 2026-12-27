import Foundation
import Testing
@testable import PreenKit

/// A model that was given no check approves nothing, and no source but the app asks the Mac itself.
@Suite struct NoOwnerCheckTests {
    @Test func aModelWithoutACheckApprovesNothing() async {
        #expect(await NoOwnerCheck().confirm(reason: "turn the firewall off") == .unavailable)
        #expect(OwnerCheckResult.unavailable.line != nil)
    }

    @Test func noModelReachesForTouchIDByItself() throws {
        let kit = URL(fileURLWithPath: #filePath).deletingLastPathComponent().deletingLastPathComponent()
            .deletingLastPathComponent().appendingPathComponent("Sources/PreenKit")
        let files = try FileManager.default.contentsOfDirectory(at: kit, includingPropertiesForKeys: nil)
            .filter { $0.pathExtension == "swift" && $0.lastPathComponent != "OwnerCheck.swift" }
        #expect(files.count > 50)
        for f in files {
            let text = try String(contentsOf: f, encoding: .utf8)
            #expect(!text.contains("LocalOwnerCheck(") && !text.contains("LocalOwnerCheck.init"), "\(f.lastPathComponent)")
        }
    }
}
