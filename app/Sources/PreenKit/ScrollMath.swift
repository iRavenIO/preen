import CoreGraphics
import Foundation

/// The arithmetic of the soft fade at the edges of a scrolling page, and of keeping the window above its
/// smallest size. It lives here, away from the views, so that it can be tested.
public enum ScrollFadeMath {
    /// How far a fade reaches into the page, in points.
    public static let depth = 36.0

    /// Whether more content lies above the visible part and below it. `offset` is how far the content has been
    /// scrolled up (zero at the top). A number that is not finite counts as "nothing more", and a page that
    /// fits shows no fade.
    public static func edges(offset: Double, content: Double, viewport: Double, tolerance: Double = 1) -> (top: Bool, bottom: Bool) {
        guard offset.isFinite, content.isFinite, viewport.isFinite, viewport > 0, content > viewport + tolerance else {
            return (false, false)
        }
        let top = offset > tolerance
        let bottom = content - viewport - offset > tolerance
        return (top, bottom)
    }
}

public enum WindowFrameMath {
    /// A window frame that is at least `minSize` and inside `visible`. A frame that is too small is grown; one that
    /// lies partly or wholly outside the screen is moved back. When `visible` is smaller than `minSize` the
    /// window keeps the minimum and its top left corner stays at the top left of `visible`.
    public static func fit(frame: CGRect, minSize: CGSize, visible: CGRect) -> CGRect {
        guard frame.width.isFinite, frame.height.isFinite, frame.origin.x.isFinite, frame.origin.y.isFinite,
              visible.width > 0, visible.height > 0 else {
            return CGRect(origin: visible.origin, size: minSize)
        }
        var w = max(frame.width, minSize.width), h = max(frame.height, minSize.height)
        w = max(minSize.width, min(w, visible.width)); h = max(minSize.height, min(h, visible.height))
        var x = frame.origin.x, y = frame.origin.y
        if x < visible.minX { x = visible.minX }
        if x + w > visible.maxX { x = visible.maxX - w }
        if y < visible.minY { y = visible.minY }
        if y + h > visible.maxY { y = visible.maxY - h }
        // Too small a screen: keep the top left corner in view.
        if x < visible.minX { x = visible.minX }
        if y + h > visible.maxY { y = visible.maxY - h }
        return CGRect(x: x, y: y, width: w, height: h)
    }
}
