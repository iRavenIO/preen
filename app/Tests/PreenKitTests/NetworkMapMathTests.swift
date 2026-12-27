import CoreGraphics
import Foundation
import Testing
@testable import PreenKit

struct NetworkMapMathTests {
    private func close(_ p: CGPoint, _ x: CGFloat, _ y: CGFloat) -> Bool { abs(p.x - x) < 1e-9 && abs(p.y - y) < 1e-9 }

    @Test func testProjectUsesCroppedLatitudes() {
        // The map shows latitudes 84 to -58, 360 wide to 142 high.
        #expect(NetworkMapMath.latTop == 84 && NetworkMapMath.latBottom == -58)
        #expect(NetworkMapMath.aspect == 360.0 / 142.0)
        let size = CGSize(width: 720, height: 284)
        #expect(close(NetworkMapMath.project(lon: -180, lat: 84, in: size), 0, 0))
        #expect(close(NetworkMapMath.project(lon: 180, lat: -58, in: size), 720, 284))
        #expect(close(NetworkMapMath.project(lon: 0, lat: 0, in: size), 360, 168))
        #expect(close(NetworkMapMath.project(lon: 90, lat: 13, in: size), 540, 142))
        #expect(NetworkMapMath.onMap(lat: 84) && NetworkMapMath.onMap(lat: -58) && NetworkMapMath.onMap(lat: 0))
        #expect(!NetworkMapMath.onMap(lat: 85) && !NetworkMapMath.onMap(lat: -60) && !NetworkMapMath.onMap(lat: .nan))
    }

    @Test func testFittedKeepsTheAspect() {
        let a = NetworkMapMath.aspect
        let wide = NetworkMapMath.fitted(CGSize(width: 1000, height: 320))
        #expect(abs(wide.height - 320) < 1e-9 && abs(wide.width - 320 * a) < 1e-9)
        let narrow = NetworkMapMath.fitted(CGSize(width: 500, height: 320))
        #expect(narrow.width == 500 && abs(narrow.height - 500 / a) < 1e-9)
        #expect(NetworkMapMath.fitted(.zero) == .zero)
    }

    @Test func testAntarcticaRingSkipped() {
        let antarctica: [[Double]] = [[-180, -60], [0, -85], [180, -60], [180, -90], [-180, -90]]
        #expect(!NetworkMapMath.drawsRing(antarctica))
        // A ring with one point on the map is drawn; the canvas clips what lies south of it.
        let patagonia: [[Double]] = [[-75, -50], [-65, -56], [-68, -60]]
        #expect(NetworkMapMath.drawsRing(patagonia))
        #expect(NetworkMapMath.drawsRing([[0, 10], [10, 10], [10, 0]]))
        #expect(!NetworkMapMath.drawsRing([]))
        #expect(!NetworkMapMath.drawsRing([[0], [1]]), "pairs without a latitude are not a ring")
    }

    @Test func testPointOutsideLatitudesNotHit() {
        let size = CGSize(width: 720, height: 284)
        let south = NetPlace(key: "s", name: "South Pole", lon: 0, lat: -80, last: Date())
        let north = NetPlace(key: "n", name: "North", lon: 0, lat: 86, last: Date())
        let quito = NetPlace(key: "q", name: "Quito", lon: -78.5, lat: -0.2, last: Date())
        let all = [south, north, quito]
        // Projected, the South Pole lands below the map; even a point at the map's edge does not reach it.
        let below = NetworkMapMath.project(lon: 0, lat: -80, in: size)
        #expect(NetworkMapMath.hit(below, places: all, radius: { _ in 10 }, in: size) == nil)
        let above = NetworkMapMath.project(lon: 0, lat: 86, in: size)
        #expect(NetworkMapMath.hit(above, places: all, radius: { _ in 10 }, in: size) == nil)
        // A point on the map is hit within its full radius plus the slack, not past it.
        let c = NetworkMapMath.project(lon: -78.5, lat: -0.2, in: size)
        #expect(NetworkMapMath.hit(CGPoint(x: c.x + 9.5, y: c.y), places: all, radius: { _ in 6 }, in: size)?.key == "q")
        #expect(NetworkMapMath.hit(CGPoint(x: c.x + 10.5, y: c.y), places: all, radius: { _ in 6 }, in: size) == nil)
    }

    @Test func testLabelAvoidsPoints() {
        let boxes = [CGRect(x: 10, y: 0, width: 50, height: 12), CGRect(x: 100, y: 0, width: 50, height: 12)]
        let frankfurt = CGRect(x: 20, y: 2, width: 6, height: 6)
        #expect(NetworkMapMath.keepLabels(boxes, avoiding: [frankfurt]) == [false, true])
        #expect(NetworkMapMath.keepLabels(boxes) == [true, true])
    }
}

struct MapViewportTests {
    let fit = CGSize(width: 360, height: 142)

    @Test func theZoomStaysBetweenOneAndEight() {
        #expect(MapViewport().zoomed(to: 0.1, in: fit).zoom == 1)
        #expect(MapViewport().zoomed(to: 100, in: fit).zoom == 8)
        #expect(MapViewport().zoomed(to: .nan, in: fit).zoom == 1)
        #expect(MapViewport().zoomed(to: 8, in: fit).zoomed(to: 1, in: fit) == MapViewport())
    }

    @Test func theSpotUnderTheAnchorStays() {
        let anchor = CGPoint(x: 90, y: 71)
        let v = MapViewport().zoomed(to: 4, around: anchor, in: fit)
        #expect(anchor.x - v.offset.width == 360 && anchor.y - v.offset.height == 284)
    }

    @Test func aDragStopsAtTheEdges() {
        #expect(MapViewport().dragged(by: CGSize(width: 50, height: -50), in: fit).offset == .zero)
        let v = MapViewport().zoomed(to: 2, in: fit)
        #expect(v.dragged(by: CGSize(width: 9999, height: 9999), in: fit).offset == .zero)
        #expect(v.dragged(by: CGSize(width: -9999, height: -9999), in: fit).offset == CGSize(width: -360, height: -142))
    }

    @Test func pointsArePerCountryBelowThreeAndPerCityFromThere() {
        #expect(!MapViewport().showsCities)
        #expect(MapViewport().zoomed(to: 3, in: fit).showsCities && MapViewport().zoomed(to: 8, in: fit).showsCities)
        let t = Date(timeIntervalSinceReferenceDate: 0)
        let us = [NetMapCountry(code: "US", name: "United States", lon: -98, lat: 39)]
        var p = NetworkPlaces()
        p.take(NetLiveEvent(epoch: "e", seq: 3, apps: [], events: [
            NetRequest(seq: 1, at: t, ip: "8.8.8.8", country: "US", place: "Boston", lon: -71, lat: 42.4, name: "A"),
            NetRequest(seq: 2, at: t, ip: "8.8.4.4", country: "US", place: "Austin", lon: -97.7, lat: 30.3, blocked: true,
                       name: "B"),
            NetRequest(seq: 3, at: t, ip: "9.9.9.9", place: "Nowhere", lon: 1, lat: 1),
        ]), countries: us, now: t, random: { 0.5 })
        #expect(p.places.count == 3)
        let grouped = p.perCountry(countries: us).places
        #expect(grouped.count == 2)
        let g = grouped["country:US"]
        #expect(g?.times.count == 2 && g?.blocked.count == 1 && g?.lon == -98 && g?.apps.sorted() == ["A", "B"])
    }
}
