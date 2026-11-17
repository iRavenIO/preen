import Foundation
import Testing
@testable import PreenKit

struct ScrollFadeMathTests {
    @Test func aPageThatFitsShowsNoFade() {
        let e = ScrollFadeMath.edges(offset: 0, content: 400, viewport: 500)
        #expect(!e.top && !e.bottom)
        let same = ScrollFadeMath.edges(offset: 0, content: 500.5, viewport: 500)
        #expect(!same.top && !same.bottom, "half a point is not more content")
    }

    @Test func atTheTopOnlyTheBottomFades() {
        let e = ScrollFadeMath.edges(offset: 0, content: 900, viewport: 500)
        #expect(!e.top && e.bottom)
    }

    @Test func inTheMiddleBothFade() {
        let e = ScrollFadeMath.edges(offset: 120, content: 900, viewport: 500)
        #expect(e.top && e.bottom)
    }

    @Test func atTheEndOnlyTheTopFades() {
        let e = ScrollFadeMath.edges(offset: 400, content: 900, viewport: 500)
        #expect(e.top && !e.bottom)
        let beyond = ScrollFadeMath.edges(offset: 430, content: 900, viewport: 500)
        #expect(beyond.top && !beyond.bottom, "a bounce past the end shows no bottom fade")
    }

    @Test func numbersThatAreNotNumbersShowNothing() {
        for (o, c, v) in [(Double.nan, 900.0, 500.0), (0, .infinity, 500), (0, 900, .nan), (0, 900, 0), (0, 900, -5)] {
            let e = ScrollFadeMath.edges(offset: o, content: c, viewport: v)
            #expect(!e.top && !e.bottom)
        }
    }
}

struct WindowFrameMathTests {
    private let screen = CGRect(x: 0, y: 25, width: 1440, height: 875)
    private let minSize = CGSize(width: 900, height: 600)

    @Test func aFrameInsideTheScreenAndAboveTheMinimumStays() {
        let f = CGRect(x: 100, y: 100, width: 1100, height: 740)
        #expect(WindowFrameMath.fit(frame: f, minSize: minSize, visible: screen) == f)
    }

    @Test func aFrameBelowTheMinimumIsGrown() {
        let f = WindowFrameMath.fit(frame: CGRect(x: 100, y: 100, width: 500, height: 300), minSize: minSize, visible: screen)
        #expect(f.width == 900 && f.height == 600 && f.origin.x == 100 && f.origin.y == 100)
    }

    @Test func aFrameOffTheScreenIsMovedBack() {
        let f = WindowFrameMath.fit(frame: CGRect(x: 3000, y: -900, width: 1100, height: 740), minSize: minSize, visible: screen)
        #expect(f.maxX <= screen.maxX && f.minX >= screen.minX && f.minY >= screen.minY && f.maxY <= screen.maxY)
        #expect(f.size == CGSize(width: 1100, height: 740))
    }

    @Test func aFrameBiggerThanTheScreenShrinksToIt() {
        let f = WindowFrameMath.fit(frame: CGRect(x: 0, y: 0, width: 3000, height: 2000), minSize: minSize, visible: screen)
        #expect(f.width == 1440 && f.height == 875)
    }

    @Test func aScreenSmallerThanTheMinimumKeepsTheMinimum() {
        let small = CGRect(x: 0, y: 0, width: 800, height: 500)
        let f = WindowFrameMath.fit(frame: CGRect(x: 50, y: 50, width: 700, height: 400), minSize: minSize, visible: small)
        #expect(f.width == 900 && f.height == 600)
        #expect(f.minX == 0 && f.maxY == 500)
    }

    @Test func numbersThatAreNotNumbersGiveTheMinimumAtTheScreensCorner() {
        let f = WindowFrameMath.fit(frame: CGRect(x: CGFloat.nan, y: 0, width: 900, height: 600), minSize: minSize, visible: screen)
        #expect(f.size == minSize && f.origin == screen.origin)
    }
}
