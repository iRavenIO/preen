import Testing

@testable import PreenMonitorCore

private func path(_ text: String, truncated: Bool = false) -> String? {
    usablePath(Array(text.utf8), truncated: truncated)
}

@Suite struct PathBytesTests {
    @Test func aValidNameIsUsableAlsoWithTheReplacementCharacter() {
        #expect(path("/a/b") == "/a/b")
        #expect(path("/a\u{FFFD}b") == "/a\u{FFFD}b")
    }

    @Test func brokenCutAndForeignBytesAreNotUsable() {
        #expect(usablePath([0x2F, 0x61, 0xFF], truncated: false) == nil)
        #expect(usablePath([0x2F, 0xC3], truncated: false) == nil)
        #expect(usablePath([0x2F, 0x61, 0, 0x62], truncated: false) == nil)
        #expect(path("/a", truncated: true) == nil)
        #expect(path("a/b") == nil)
        #expect(path("") == nil)
    }

    @Test func aNameJoinsItsDirectoryWithOneSlash() {
        #expect(joinedPath(directory: "/a", name: Array("b".utf8)) == "/a/b")
        #expect(joinedPath(directory: "/", name: Array("b".utf8)) == "/b")
        #expect(joinedPath(directory: "/a/", name: Array("b".utf8)) == "/a/b")
        #expect(joinedPath(directory: nil, name: Array("b".utf8)) == nil)
        #expect(joinedPath(directory: "/a", name: [0xFF]) == nil)
        #expect(joinedPath(directory: "/a", name: Array("b/c".utf8)) == nil)
        #expect(joinedPath(directory: "/a", name: [UInt8]()) == nil)
    }

    @Test func aMappedWriteCountsOnlyWhereTheFieldExists() {
        #expect(closeMayHaveChanged(modified: true, messageVersion: 1, mappedWritable: false))
        #expect(closeMayHaveChanged(modified: false, messageVersion: 6, mappedWritable: true))
        #expect(!closeMayHaveChanged(modified: false, messageVersion: 6, mappedWritable: false))
        #expect(!closeMayHaveChanged(modified: false, messageVersion: 5, mappedWritable: true))
    }
}
