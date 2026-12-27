import SwiftUI

extension View {
    /// Draws a scene with its words about one and a half times as long. The texts stay as they are and no code of the
    /// app changes: each letter gets more room after it, which stands for a language with longer words. A character of
    /// the system font is about half its size wide, so half of that again at the body size (13 pt) is 3.3 points. Small
    /// text grows a little more than that and large titles a little less.
    func longWords() -> some View { tracking(3.3) }
}
