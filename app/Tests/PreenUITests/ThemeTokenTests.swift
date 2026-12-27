import AppKit
import Foundation
import SwiftUI
import Testing
import PreenKit
@testable import PreenUI

/// The values of `Theme.swift` against the tokens of the design tokens, the contrast of every pair of text and
/// ground, and no raw colour, corner or duration outside the theme.
@MainActor
struct ThemeTokenTests {
    private struct RGBA: CustomStringConvertible {
        var r, g, b, a: Double
        var description: String { String(format: "#%02X%02X%02X %.2f", Int((r * 255).rounded()),
                                         Int((g * 255).rounded()), Int((b * 255).rounded()), a) }
        func close(to o: RGBA) -> Bool {
            max(abs(r - o.r), abs(g - o.g), abs(b - o.b)) < 0.003 && abs(a - o.a) < 0.006
        }
        /// This colour laid over an opaque ground.
        func over(_ u: RGBA) -> RGBA {
            RGBA(r: r * a + u.r * (1 - a), g: g * a + u.g * (1 - a), b: b * a + u.b * (1 - a), a: 1)
        }
        var luminance: Double {
            func lin(_ c: Double) -> Double { c <= 0.04045 ? c / 12.92 : pow((c + 0.055) / 1.055, 2.4) }
            return 0.2126 * lin(r) + 0.7152 * lin(g) + 0.0722 * lin(b)
        }
    }

    private static func contrast(_ x: RGBA, _ y: RGBA) -> Double {
        let (a, b) = (x.luminance, y.luminance)
        return (max(a, b) + 0.05) / (min(a, b) + 0.05)
    }

    private static func resolve(_ color: Color, dark: Bool) -> RGBA {
        var out = RGBA(r: 0, g: 0, b: 0, a: 0)
        NSAppearance(named: dark ? .darkAqua : .aqua)!.performAsCurrentDrawingAppearance {
            let c = NSColor(color).usingColorSpace(.sRGB)!
            out = RGBA(r: c.redComponent, g: c.greenComponent, b: c.blueComponent, a: c.alphaComponent)
        }
        return out
    }

    private static let repository = URL(fileURLWithPath: #filePath)
        .deletingLastPathComponent().appendingPathComponent("../../..").standardizedFileURL

    /// "#RRGGBB" or "rgba(r,g,b,a)".
    private static func parse(_ s: String) throws -> RGBA {
        if s.hasPrefix("#") {
            let v = try #require(UInt32(s.dropFirst(), radix: 16))
            return RGBA(r: Double(v >> 16 & 0xFF) / 255, g: Double(v >> 8 & 0xFF) / 255, b: Double(v & 0xFF) / 255, a: 1)
        }
        let n = s.dropFirst(5).dropLast().split(separator: ",").compactMap { Double($0) }
        try #require(n.count == 4, "\(s)")
        return RGBA(r: n[0] / 255, g: n[1] / 255, b: n[2] / 255, a: n[3])
    }

    /// The line between two rows is seen on a card, and on the raised panel its own line is.
    @Test func theHairlineIsSeenOnTheRaisedPanel() {
        for dark in [false, true] {
            let ground = Self.resolve(Palette.surfaceDialog, dark: dark)
            #expect(Self.contrast(Self.resolve(Palette.hairlineRaised, dark: dark).over(ground), ground) > 1.3, "dark \(dark)")
        }
    }

    @Test func thePaletteIsTheTokens() throws {
        let url = Self.repository.appendingPathComponent("design/iraven/tokens/tokens.json")
        let root = try #require(try JSONSerialization.jsonObject(with: Data(contentsOf: url)) as? [String: Any])
        let preen = try #require((root["colour"] as? [String: Any])?["preen"] as? [String: [String: String]])
        let names: [(String, Color)] = [
            ("ground", Palette.base), ("side", Palette.side), ("card", Palette.tile), ("raised", Palette.surfaceDialog),
            ("field", Palette.field), ("line", Palette.hairline), ("line-strong", Palette.fieldBorder),
            ("text", Palette.text), ("text-2", Palette.secondary), ("text-3", Palette.tertiary), ("link", Palette.link),
            ("chosen", Palette.chosen), ("accent", Palette.accent), ("accent-hover", Palette.accentHover),
            ("accent-press", Palette.accentPressed), ("on-accent", Palette.onAccent), ("mark", Palette.mark),
            ("data-1", Palette.data1), ("data-2", Palette.data2), ("data-3", Palette.data3), ("data-4", Palette.data4),
            ("good", Palette.good), ("warn", Palette.warn), ("bad", Palette.bad), ("bad", Palette.blocked),
            ("info", Palette.info), ("quiet", Palette.row), ("quiet", Palette.chip), ("quiet-hover", Palette.rowHover),
            ("quiet-hover", Palette.chipHover), ("well", Palette.well), ("scrim", Palette.scrim), ("focus", Palette.focus),
        ]
        for (look, dark) in [("light", false), ("dark", true)] {
            let tokens = try #require(preen[look])
            #expect(Set(names.map(\.0)) == Set(tokens.keys), "every token has its name and no name is without a token")
            for (name, color) in names {
                let want = try Self.parse(try #require(tokens[name], "\(name)"))
                let got = Self.resolve(color, dark: dark)
                #expect(got.close(to: want), "\(look) \(name): \(got), the token is \(want)")
            }
            // The track of tabs: `quiet` in light, `well` in dark.
            let track = try Self.parse(try #require(tokens[dark ? "well" : "quiet"]))
            #expect(Self.resolve(Palette.track, dark: dark).close(to: track), "\(look) track")
        }
    }

    @Test func theKindsAreTheTokens() throws {
        let url = Self.repository.appendingPathComponent("design/iraven/tokens/tokens.json")
        let root = try #require(try JSONSerialization.jsonObject(with: Data(contentsOf: url)) as? [String: Any])
        let kinds = try #require(root["kind"] as? [String: [String: [String: String]]])
        for (look, dark) in [("light", false), ("dark", true)] {
            let tokens = try #require(kinds[look])
            #expect(Set(tokens.keys) == Set(Kind.allCases.map(\.rawValue)))
            for kind in Kind.allCases {
                let t = try #require(tokens[kind.rawValue])
                let ground = Self.resolve(kind.ground, dark: dark), word = Self.resolve(kind.word, dark: dark)
                #expect(ground.close(to: try Self.parse(try #require(t["ground"]))), "\(look) \(kind) ground")
                #expect(word.close(to: try Self.parse(try #require(t["word"]))), "\(look) \(kind) word")
                #expect(Self.contrast(word, ground) >= 4.5, "\(look) \(kind) word on its ground")
                #expect(Self.contrast(word, Self.resolve(Palette.tile, dark: dark)) >= 4.5, "\(look) \(kind) word on a card")
                #expect(Self.contrast(Self.resolve(Palette.text, dark: dark), ground) >= 4.5, "\(look) text on \(kind)")
            }
        }
        // A lane is a chart: it takes a colour of data, never the orange, and never the red of what failed.
        let data = [Palette.data1Hex, Palette.data2Hex, Palette.data4Hex].map { AgentColour.Pair($0) }
        for lane in [AgentColour.requests, AgentColour.model, AgentColour.commands, AgentColour.files,
                     AgentColour.web, AgentColour.servers, AgentColour.helpers] {
            #expect(data.contains(lane))
        }
        #expect(AgentColour.mark(lane: .files, failed: true, high: false) == .init(Palette.badHex))
        // The four fields of the disk map.
        #expect([DiskMapKind.folder, .package, .file, .rest].map(Kind.map) == [.violet, .sea, .green, .slate])
    }

    @Test func textIsReadableOnEveryGround() {
        for (look, dark) in [("light", false), ("dark", true)] {
            func c(_ color: Color) -> RGBA { Self.resolve(color, dark: dark) }
            func check(_ fore: Color, _ ground: RGBA, _ least: Double, _ name: String) {
                let ratio = Self.contrast(c(fore).over(ground), ground)
                #expect(ratio >= least, "\(look) \(name): \(String(format: "%.2f", ratio))")
            }
            let base = c(Palette.base), tile = c(Palette.tile), dialog = c(Palette.surfaceDialog)
            let surfaces = [("base", base), ("tile", tile), ("surfaceDialog", dialog)]
            let states = [("good", Palette.good), ("warn", Palette.warn), ("bad", Palette.bad), ("info", Palette.info)]
            var grounds = surfaces
            for (name, g) in surfaces {
                grounds.append(("row over \(name)", c(Palette.row).over(g)))
                grounds.append(("hover over \(name)", c(Palette.rowHover).over(g)))
                grounds.append(("well over \(name)", c(Palette.well).over(g)))
            }
            for (ground, g) in grounds {
                for (name, color) in [("text", Palette.text), ("secondary", Palette.secondary), ("link", Palette.link)] + states {
                    check(color, g, 4.5, "\(name) on \(ground)")
                }
            }
            // The quietest text and the line icons stand on the sidebar, the ground and a card, also under the pointer.
            for (ground, g) in [("side", c(Palette.side)), ("base", base), ("tile", tile),
                                ("hover over side", c(Palette.chip).over(c(Palette.side))),
                                ("hover over tile", c(Palette.rowHover).over(tile))] {
                for (name, color) in [("text", Palette.text), ("secondary", Palette.secondary), ("tertiary", Palette.tertiary)] {
                    check(color, g, 4.5, "\(name) on \(ground)")
                }
            }
            // What is chosen: its words, its icon, and that it stands out from what it lies on.
            let chosen = c(Palette.chosen)
            for (name, color) in [("text", Palette.text), ("secondary", Palette.secondary), ("bad", Palette.bad), ("warn", Palette.warn)] {
                check(color, chosen, 4.5, "\(name) on chosen")
            }
            check(Palette.mark, chosen, 3, "mark on chosen")
            for (name, g) in [("track", c(Palette.track).over(base)), ("side", c(Palette.side)), ("tile", tile)] {
                #expect(Self.contrast(chosen, g) >= 1.1, "\(look) chosen on \(name): \(Self.contrast(chosen, g))")
            }
            // A state on 12% of itself, also in a row under the pointer.
            for (name, color) in states {
                for (ground, g) in surfaces + [("hover over tile", c(Palette.rowHover).over(tile))] {
                    check(color, c(color.opacity(Palette.stateGround)).over(g), 4.5, "\(name) on 12% of itself over \(ground)")
                }
            }
            for (name, fill) in [("accent", Palette.accent), ("accentHover", Palette.accentHover),
                                 ("accentPressed", Palette.accentPressed)] {
                check(Palette.onAccent, c(fill), 4.5, "onAccent on \(name)")
            }
            // Shapes. `data2` and `data3` are too soft to stand alone: they always have a name or a value beside them.
            for (name, color) in [("mark", Palette.mark), ("fieldBorder", Palette.fieldBorder), ("focus", Palette.focus),
                                  ("data1", Palette.data1), ("data4", Palette.data4)] {
                for (ground, g) in surfaces { check(color, g, 3, "\(name) on \(ground)") }
            }
            // The knob of a switch, on and off, and the tick in its box.
            check(Palette.base, c(Palette.mark), 4.5, "base on mark")
            check(Palette.base, c(Palette.fieldBorder), 3, "base on fieldBorder")
            check(Palette.base, c(Palette.warn), 3, "base on warn")
        }
    }

    /// Lines that may hold a raw value: the file, a piece of the line, and why.
    private static let allowed: [(file: String, text: String, why: String)] = [
        ("Components.swift", ".shadow(color: Palette.dialogShadow, radius: 30", "the shadow below a dialog"),
    ]

    /// The colours of the look before this one. None may come back, in the theme or outside it.
    private static let gone = """
        1B7345 1C8468 1D1027 24594C 25132F 285673 2D1A3B 2F7DB5 3A1C4E 432957 4A3D55 4FC4A8 523766 5B2A78
        5B4384 5E4869 6E5979 6FB4E8 765700 7FDDA8 8652BC 8F7768 8FD6C0 93DDDD 9B80AC 9CC7EA A9DDF0 B49DC2
        B4B8F2 B85F10 B8C7CD B99AE8 CC4A17 CDB4F0 CDB9D8 CDEBE0 CFE6F3 DDBB94 E0AEE8 E3D3F5 E8DFE6 EBD0C4
        F2A65A F6B3C6 F7D060 F7D584 F9F4FB FF8FA3 FFA17B FFB596 FFC08A FFD9C7 FFE4D7 FFF7F3
        """.split(whereSeparator: \.isWhitespace).map(String.init)

    @Test func noColourOfTheOldLookIsLeft() throws {
        let values = try NSRegularExpression(pattern: "(0x|#)(" + Self.gone.joined(separator: "|") + ")\\b", options: .caseInsensitive)
        var found: [String] = []
        for target in ["app/Sources/PreenUI", "app/Sources/Preen"] {
            let folder = Self.repository.appendingPathComponent(target)
            for file in try FileManager.default.contentsOfDirectory(atPath: folder.path).sorted() where file.hasSuffix(".swift") {
                let source = try String(contentsOf: folder.appendingPathComponent(file), encoding: .utf8)
                for (number, line) in source.components(separatedBy: "\n").enumerated()
                where values.firstMatch(in: line, range: NSRange(line.startIndex..., in: line)) != nil {
                    found.append("\(file):\(number + 1): \(line.trimmingCharacters(in: .whitespaces))")
                }
            }
        }
        #expect(Self.gone.count > 40)
        #expect(found.isEmpty, "colours of the old look:\n\(found.joined(separator: "\n"))")
    }

    private static let raw: [String] = [
        #"\bTint\."#, #"\bchipChosen\b"#, #"\baccentMuted\b"#, #"Palette\.selection\b"#,
        #"Color\(red"#, #"Color\(hex"#, #"Color\.white"#, #"\.black\b"#, #"\.white\b"#,
        #"Color\.(red|orange|yellow|green|mint|teal|cyan|blue|indigo|purple|pink|brown|gray|primary|secondary|accentColor)\b"#,
        #"(foregroundStyle|foregroundColor|fill|stroke|tint|background)\(\.(red|orange|yellow|green|blue|purple|pink|gray)\b"#,
        #"NSColor\.[a-z]"#, "LinearGradient", "RadialGradient", "AngularGradient", #"\.shadow\("#,
        #"Material\b"#, #"cornerRadius: *[0-9]"#, #"duration: *[0-9]"#, #"\.font\(\.system\(size:"#,
    ]

    @Test func noRawLookOutsideTheme() throws {
        let expressions = try Self.raw.map { try NSRegularExpression(pattern: $0) }
        var found: [String] = []
        var read = 0
        for target in ["app/Sources/PreenUI", "app/Sources/Preen"] {
            let folder = Self.repository.appendingPathComponent(target)
            for file in try FileManager.default.contentsOfDirectory(atPath: folder.path).sorted()
            where file.hasSuffix(".swift") && file != "Theme.swift" {
                read += 1
                let source = try String(contentsOf: folder.appendingPathComponent(file), encoding: .utf8)
                for (number, line) in source.split(separator: "\n", omittingEmptySubsequences: false).enumerated() {
                    let code = String(line)
                    if code.trimmingCharacters(in: .whitespaces).hasPrefix("//") { continue }
                    let range = NSRange(code.startIndex..., in: code)
                    guard expressions.contains(where: { $0.firstMatch(in: code, range: range) != nil }),
                          !Self.allowed.contains(where: { $0.file == file && code.contains($0.text) }) else { continue }
                    found.append("\(file):\(number + 1): \(code.trimmingCharacters(in: .whitespaces))")
                }
            }
        }
        #expect(read > 50)
        #expect(found.isEmpty, "raw values outside Theme.swift:\n\(found.joined(separator: "\n"))")
    }
}
