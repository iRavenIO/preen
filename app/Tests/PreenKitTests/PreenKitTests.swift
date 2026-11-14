import Foundation
import Testing
@testable import PreenKit

@Test func engineLivesInHelpers() {
    let bundle = Bundle(path: "/Applications/Preen.app") ?? .main
    let url = PreenKit.engineURL(in: bundle)
    #expect(url.path.hasSuffix("Contents/Helpers/preen"))
}

@Test func versionIsSet() {
    #expect(!PreenKit.version.isEmpty)
}

@Test func operationsLogIsInTheRecordsFolder() {
    let url = PreenKit.operationsLogURL(home: URL(fileURLWithPath: "/Users/someone"))
    #expect(url.path == "/Users/someone/Library/Application Support/preen/operations.jsonl")
}
