import Foundation

/// The one way a name or a path from disk is made safe to show. A crafted file
/// name must not reverse the text of a question ("Move this item to the
/// Trash?"), hide characters, or break up the screen. What real names need is
/// kept: the zero-width non-joiner and joiner of Persian and of emoji
/// sequences, and the plain left-to-right and right-to-left marks.
public enum DisplayText {
    /// What replaces a character that is not shown.
    public static let placeholder: Character = "?"

    /// True for a scalar that must not reach the screen as it is.
    static func isUnsafe(_ u: Unicode.Scalar) -> Bool {
        switch u.value {
        // Joiners of Persian and emoji, and the direction marks: kept.
        case 0x200C, 0x200D, 0x200E, 0x200F, 0x061C: return false
        // Embeddings, overrides and isolates: they reorder what follows.
        case 0x202A...0x202E, 0x2066...0x2069: return true
        default: break
        }
        switch u.properties.generalCategory {
        case .control, .format, .lineSeparator, .paragraphSeparator: return true
        default: return false
        }
    }

    /// `s` with every unsafe character replaced by `control` (a question mark
    /// unless said otherwise). Text that needs no change is returned as it is.
    public static func safe(_ s: String, control: Character = placeholder) -> String {
        guard s.unicodeScalars.contains(where: isUnsafe) else { return s }
        var out = String.UnicodeScalarView()
        for u in s.unicodeScalars {
            if isUnsafe(u) { out.append(contentsOf: String(control).unicodeScalars) } else { out.append(u) }
        }
        return String(out)
    }

    /// A name for display: safe, on the one line it is shown.
    public static func name(_ s: String) -> String { safe(s) }

    /// A path for display: safe, and no longer than `limit` characters. A
    /// longer one keeps its start and its end and shows "…" between them, so
    /// the end (the name of the file) is always read.
    public static func path(_ s: String, limit: Int = 240) -> String {
        let t = safe(s)
        guard limit > 1, t.count > limit else { return t }
        let keep = limit - 1
        let head = (keep + 1) / 2
        return String(t.prefix(head)) + "…" + String(t.suffix(keep - head))
    }
}
