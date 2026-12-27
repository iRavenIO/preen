import AppKit
import Foundation
import Testing

/// Every symbol the app asks for by name exists on this Mac. A name that does not exist draws nothing, and nobody is told.
@Suite struct SymbolTests {
    private static let sources = URL(fileURLWithPath: #filePath)
        .deletingLastPathComponent().deletingLastPathComponent().deletingLastPathComponent().appendingPathComponent("Sources")

    /// The names in one file: a word given to `systemName:` or to something called a symbol, and every name with a dot in
    /// a line, or in the block of a declaration, that speaks of symbols, icons or glyphs.
    static func names(in text: String) -> Set<String> {
        var found: Set<String> = []
        var depth = 0, block: Int?
        for line in text.split(separator: "\n", omittingEmptySubsequences: false).map(String.init) {
            if line.trimmingCharacters(in: .whitespaces).hasPrefix("//") { continue }
            let bare = line.replacing(#/"[^"]*"/#, with: "")
            let speaks = bare.contains(#/systemName:|systemImage:|[sS]ymbol|[gG]lyph|[iI]con/#)
            for m in line.matches(of: #/(?:systemName|systemImage|\w*[sS]ymbol): "([a-z0-9.]+)"/#) { found.insert(String(m.1)) }
            if speaks || block != nil {
                // What follows a comparison is a word of the app, and so is the key of a table.
                for m in line.matches(of: #/(== |!= )?"([a-z0-9]+(?:\.[a-z0-9]+)+)"(:)?/#) where m.1 == nil && m.3 == nil {
                    found.insert(String(m.2))
                }
            }
            let change = bare.reduce(0) { $0 + ("{[".contains($1) ? 1 : "}]".contains($1) ? -1 : 0) }
            if block == nil, speaks, change > 0, bare.contains(#/\b(?:var|func|let|enum|struct)\b/#) { block = depth }
            depth += change
            if let b = block, depth <= b { block = nil }
        }
        return found
    }

    @Test func everySymbolOfTheAppExists() throws {
        let files = try #require(FileManager.default.enumerator(at: Self.sources, includingPropertiesForKeys: nil))
            .compactMap { $0 as? URL }.filter { $0.pathExtension == "swift" }
        var asked: [String: String] = [:]
        for file in files {
            for name in Self.names(in: try String(contentsOf: file, encoding: .utf8)) { asked[name] = file.lastPathComponent }
        }
        #expect(asked.count > 80, "the search finds the names: \(asked.count)")
        for (name, file) in asked.sorted(by: { $0.key < $1.key }) {
            #expect(NSImage(systemSymbolName: name, accessibilityDescription: nil) != nil, "\(file) asks for \(name)")
        }
    }

    @Test func aNameInAChoiceIsFound() {
        let line = #"Image(systemName: chosen ? "largecircle.circle" : "circle")"#
        #expect(Self.names(in: line) == ["largecircle.circle"])
    }
}
