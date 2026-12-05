import AppKit
import Foundation
import SwiftUI
import Testing
@testable import PreenKit
@testable import PreenUI

/// Design 17.6: the map without Antarctica, with points sized by their share that breathe. Pictures of the Network
/// map and the Firewall map at three moments 1.5 seconds apart, so the breath shows. When PREEN_MAP_LAND names a
/// JSON file `{"land": [[[lon, lat], ...], ...]}` (the rings of the real geomap) it is drawn; else the rough blocks.
@MainActor
enum NetworkMapScenes {
    static func land() -> [[[Double]]] {
        struct File: Decodable { var land: [[[Double]]] }
        if let path = ProcessInfo.processInfo.environment["PREEN_MAP_LAND"], !path.isEmpty,
           let data = FileManager.default.contents(atPath: path),
           let file = try? JSONDecoder().decode(File.self, from: data) {
            return file.land
        }
        return NetworkScenes.land
    }

    /// About eight places of very different shares, two of them red.
    static func places() -> NetworkPlaces {
        let spots: [(String, Double, Double, Int, Int)] = [
            ("Tokyo", 139.7, 35.7, 40, 0), ("Frankfurt", 8.7, 50.1, 18, 0), ("Ashburn", -77.5, 39.0, 9, 0),
            ("London", -0.1, 51.5, 5, 0), ("São Paulo", -46.6, -23.5, 3, 0), ("Sydney", 151.2, -33.9, 1, 0),
            ("Moscow", 37.6, 55.8, 2, 4), ("Lagos", 3.4, 6.5, 0, 1),
        ]
        var seq = 0
        var events: [NetRequest] = []
        for (i, s) in spots.enumerated() {
            for j in 0..<(s.3 + s.4) {
                seq += 1
                events.append(NetRequest(seq: seq, at: Recorded.now.addingTimeInterval(-Double(5 + i * 20 + j)),
                                         host: "h\(seq).example", ip: "203.0.113.\(seq % 250)", country: "US",
                                         place: s.0, lon: s.1, lat: s.2, blocked: j < s.4, name: "App"))
            }
        }
        var p = NetworkPlaces()
        p.take(NetLiveEvent(epoch: "e1", seq: seq, events: events), countries: [], now: Recorded.now, random: { 0.5 })
        // One more tick, so rings move.
        let ticks = spots.prefix(4).enumerated().map { i, s in
            NetRequest(seq: seq + i + 1, at: Recorded.now, host: "t\(i).example", ip: "198.51.100.\(i)", country: "US",
                       place: s.0, lon: s.1, lat: s.2, blocked: false, name: "App")
        } + [NetRequest(seq: seq + 5, at: Recorded.now, host: "bad.example", ip: "198.51.100.9", country: "RU",
                        place: "Moscow", lon: 37.6, lat: 55.8, blocked: true, name: "App")]
        p.take(NetLiveEvent(epoch: "e1", seq: seq + 5, events: ticks), countries: [], now: Recorded.now,
               random: { 0.5 })
        return p
    }

    static func map(_ places: NetworkPlaces, red: Bool, at: Date) -> some View {
        ZStack {
            Backdrop()
            NetworkMapView(map: NetMapEvent(requestID: "m", available: true, countries: [], land: land()),
                           places: places, onlyBlocked: red)
                .padding(24)
        }
        .frame(width: 1100, height: 720)
        .environment(\.renderNow, at)
    }
}

@Suite(.serialized) @MainActor
struct NetworkMapScreenTests {
    @Test func testMapPicturesBreathe() async throws {
        let places = NetworkMapScenes.places()
        #expect(places.places.count == 8)
        #expect(places.all.filter(\.isRed).count == 2)
        let radii = places.radii(at: Recorded.now)
        #expect((radii.values.max() ?? 0) <= 10 && (radii.values.min() ?? 0) >= 2.5)
        for (name, red) in [("network", false), ("firewall", true)] {
            for step in 0..<3 {
                let at = Recorded.now.addingTimeInterval(Double(step) * 1.5)
                try await snapshot("g2-\(name)-map-\(step)", NetworkMapScenes.map(places, red: red, at: at))
            }
        }
    }
}
