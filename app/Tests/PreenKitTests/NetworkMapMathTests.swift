import CoreGraphics
import Testing
@testable import PreenKit

struct NetworkMapMathTests {
    @Test func testProjectCorners() {
        let size = CGSize(width: 720, height: 360)
        #expect(NetworkMapMath.project(lon: -180, lat: 90, in: size) == CGPoint(x: 0, y: 0))
        #expect(NetworkMapMath.project(lon: 180, lat: -90, in: size) == CGPoint(x: 720, y: 360))
        #expect(NetworkMapMath.project(lon: 0, lat: 0, in: size) == CGPoint(x: 360, y: 180))
        #expect(NetworkMapMath.project(lon: -180, lat: -90, in: size) == CGPoint(x: 0, y: 360))
        #expect(NetworkMapMath.project(lon: 90, lat: 45, in: size) == CGPoint(x: 540, y: 90))
    }

    @Test func testFittedKeepsTwoToOne() {
        #expect(NetworkMapMath.fitted(CGSize(width: 800, height: 320)) == CGSize(width: 640, height: 320))
        #expect(NetworkMapMath.fitted(CGSize(width: 500, height: 320)) == CGSize(width: 500, height: 250))
        #expect(NetworkMapMath.fitted(CGSize(width: 400, height: 200)) == CGSize(width: 400, height: 200))
        #expect(NetworkMapMath.fitted(.zero) == .zero)
    }
}
