import Foundation
import Testing
@testable import PreenKit

// The geometry of the lanes.

private let base = Date(timeIntervalSinceReferenceDate: 800_000_000)
private let utc = TimeZone(identifier: "UTC")!

private func at(_ s: Double) -> Date { base.addingTimeInterval(s) }

private func mark(_ lane: LaneKind, _ id: String, _ start: Double?, _ end: Double? = nil, result: String = "done",
                  high: Bool = false, count: Int = 1) -> LaneMark {
    let kind = lane == .requests ? "request" : lane == .model ? "model" : lane == .helpers ? "helper" : "command"
    return LaneMark(lane: lane, id: id, kind: kind, result: lane == .requests || lane == .model ? "" : result,
                    start: start.map(at), end: end.map(at), high: high, count: count)
}

/// Two requests with 2 h 14 m of nothing between them.
private let twoRequests = [
    mark(.requests, "r1", 0, 8100), mark(.requests, "r2", 8100, 8200),
    mark(.commands, "a", 10, 60), mark(.commands, "b", 8110, 8200),
    mark(.model, "m1", 0, 10), mark(.model, "m2", 8100, 8110),
]

private func layout(_ marks: [LaneMark], _ axis: LaneAxis = .time, now: Double = 9000) -> LaneLayout {
    LaneLayout(marks: marks, axis: axis, now: at(now))
}

private func placed(_ l: LaneLayout, _ id: String, _ lane: LaneKind = .commands) -> PlacedMark? {
    l.line(lane)?.marks.first { l.marks[$0.index].id == id }
}

private func near(_ a: Double, _ b: Double) -> Bool { abs(a - b) < 1e-9 }

@Suite struct SessionLanesTests {
    @Test func noMarksGiveNothingButTheFourLanes() {
        let l = layout([])
        #expect(l.lines.map(\.kind) == [.requests, .model, .commands, .files])
        #expect(l.isEmpty && l.span(from: 0, to: 1) == nil && l.ticks(width: 600).isEmpty)
    }

    @Test func otherLanesShowOnlyWithMarksInAFixedOrder() {
        let l = layout([mark(.look, "l", 1, 2), mark(.web, "w", 1, 2)])
        #expect(l.lines.map(\.kind) == [.requests, .model, .commands, .files, .web, .look])
    }

    @Test func timePlacesMarksByTheirSeconds() throws {
        let l = layout([mark(.commands, "a", 0, 25), mark(.commands, "b", 50, 100)])
        let a = try #require(placed(l, "a")), b = try #require(placed(l, "b"))
        #expect(near(a.x, 0) && near(a.width, 0.25) && near(b.x, 0.5) && near(b.width, 0.5))
    }

    @Test func requestsAreEquallyWideAndIdleTimeIsCutAndNamed() throws {
        let l = layout(twoRequests, .requests)
        #expect(l.requestLines == [0, 0.5])
        #expect(l.breaks.map(\.label) == ["idle 2h 14m"])
        #expect(l.breaks.first?.x == 0.5)
        // The first request's time ends with its work, so its command takes most of the slot.
        let a = try #require(placed(l, "a"))
        #expect(a.width > 0.3)
    }

    @Test func aShortGapAndAGapWithWorkInItAreNotCut() {
        #expect(layout([mark(.requests, "r1", 0, 300), mark(.requests, "r2", 300, 310)], .requests).breaks.isEmpty)
        let busy = twoRequests + [mark(.helpers, "h", 20, 8100)]
        #expect(layout(busy, .requests).breaks.isEmpty)
    }

    @Test func callsAreEquallyWide() throws {
        let l = layout([mark(.model, "m1", 0, 10), mark(.model, "m2", 10, 1000), mark(.commands, "a", 505, 505)], .calls)
        let m1 = try #require(placed(l, "m1", .model)), m2 = try #require(placed(l, "m2", .model))
        #expect(near(m1.x, 0) && near(m1.width, 0.5) && near(m2.x, 0.5) && near(m2.width, 0.5))
        #expect(near(placed(l, "a")?.x ?? -1, 0.75))
    }

    @Test func overlapsTakeSubRowsAndTheRestLieOnTheLast() {
        let l = layout((0..<5).map { mark(.commands, "c\($0)", 0, 10) } + [mark(.commands, "later", 20, 30)])
        #expect(l.line(.commands)?.rows == 3)
        #expect(l.line(.commands)?.marks.map(\.row) == [0, 1, 2, 2, 2, 0])
        // Marks that only touch stay on one row.
        #expect(layout([mark(.commands, "a", 0, 5), mark(.commands, "b", 5, 10)]).line(.commands)?.rows == 1)
    }

    @Test func pointsOpenMarksAndJoinedOnes() throws {
        let l = layout([
            mark(.commands, "open", 0, result: "open"), mark(.commands, "nostart", nil, 50),
            mark(.commands, "nolength", 30, 30), mark(.commands, "joined", 40, 60, result: "failed", high: true, count: 7),
        ], now: 100)
        let open = try #require(placed(l, "open"))
        #expect(near(open.width, 1) && !open.isPoint && l.hasOpen)
        #expect(placed(l, "nostart")?.isPoint == true && placed(l, "nolength")?.isPoint == true)
        let joined = l.marks[try #require(placed(l, "joined")).index]
        #expect(joined.count == 7 && joined.failed && joined.high && !joined.open)
    }

    @Test func aMarkWithoutAnyTimeIsNotPlacedAndCounted() {
        let l = layout([mark(.commands, "a", 10, 20), mark(.commands, "none", nil), mark(.files, "n2", nil),
                        mark(.files, "n3", nil)])
        #expect(l.unplaced == 3)
        #expect(placed(l, "none") == nil && l.line(.files)?.marks.isEmpty == true)
        #expect(near(placed(l, "a")?.x ?? -1, 0))
        #expect(AgentLogText.withoutTime(l.unplaced) == "3 without a time")
    }

    @Test(arguments: LaneAxis.allCases) func hostileTimesStayOnTheAxis(axis: LaneAxis) {
        let odd: [[LaneMark]] = [
            [mark(.commands, "a", 5, 5), mark(.model, "m", 5, 5), mark(.requests, "r", 5, 5)],
            [mark(.commands, "back", 100, 1), mark(.model, "m", 50, 3)],
            [mark(.commands, "far", 1e14, 2e14), mark(.commands, "old", -1e14, 0), mark(.requests, "r", 1e14)],
            [mark(.commands, "open", 1e12, result: "open")],
            [mark(.commands, "none", nil)],
        ]
        for marks in odd {
            let l = layout(marks, axis)
            for line in l.lines {
                for m in line.marks { #expect(m.x >= 0 && m.width >= 0 && m.x + m.width <= 1 + 1e-9) }
            }
            _ = l.ticks(width: 500)
            _ = l.span(from: 0, to: 1)
        }
    }

    @Test func aDragGivesTheTimeUnderItAndComesBackAsPlaces() throws {
        let l = layout([mark(.commands, "a", 0, 100)])
        let s = try #require(l.span(from: 0.6, to: 0.2))
        #expect(s.from == at(20) && s.to == at(60))
        let p = try #require(l.places(of: s))
        #expect(near(p.lowerBound, 0.2) && near(p.upperBound, 0.6))
        #expect(l.span(from: 0.5, to: 0.5) == nil)
        #expect(AgentLogText.span(s, timeZone: utc).hasSuffix("(40s)"))
    }

    @Test func aDragOverWholeRequestsKeepsThemWholeAcrossABreak() throws {
        let l = layout(twoRequests, .requests)
        let first = try #require(l.span(from: 0, to: 0.5))
        #expect(first.from == at(0) && first.to == at(60))
        let second = try #require(l.span(from: 0.5, to: 1))
        #expect(second.from == at(8100) && second.to == at(8200))
        let both = try #require(l.span(from: 0, to: 1))
        #expect(both.from == at(0) && both.to == at(8200))
        // A time inside the cut goes to the next piece for a start and to the one before for an end.
        #expect(l.x(at: at(4000), isStart: true) == 0.5 && l.x(at: at(4000), isStart: false) == 0.5)
    }

    @Test func ticksNeverOverlapAndFitTheWidth() {
        let l = layout([mark(.commands, "a", 0, 3600)])
        for width in [40.0, 60, 130, 300, 640, 2000] {
            let t = l.ticks(width: width, timeZone: utc)
            #expect(t.count <= 8 && (width < 56 ? t.isEmpty : !t.isEmpty))
            #expect(t.allSatisfy { $0.left >= 0 && $0.left + $0.width <= width + 1e-9 })
            #expect(zip(t, t.dropFirst()).allSatisfy { $0.left + $0.width <= $1.left })
        }
        let days = layout([mark(.commands, "a", 0, 200_000)])
        #expect(days.ticks(width: 600, timeZone: utc).allSatisfy { $0.label.count > 8 })
    }

    @Test func aHitTakesTheNearestMarkWithinSixPoints() {
        let l = layout([mark(.commands, "a", 0, 10), mark(.commands, "b", 50, 50), mark(.commands, "c", 90, 100)])
        func id(_ x: Double) -> String? { l.hit(.commands, x: x, width: 1000).map { l.marks[$0].id } }
        #expect(id(50) == "a" && id(105) == "a" && id(107) == nil)
        #expect(id(495) == "b" && id(506) == "b" && id(507) == nil)
        #expect(id(894) == "c")
        #expect(l.hit(.files, x: 50, width: 1000) == nil && l.hit(.commands, x: 50, width: 0) == nil)
        // On top of each other, the sub-row under the pointer wins.
        let two = layout([mark(.commands, "a", 0, 10), mark(.commands, "b", 0, 10)])
        #expect(two.hit(.commands, x: 5, width: 100, row: 1).map { two.marks[$0].id } == "b")
    }

    @Test func theKeyboardWalksALaneAndStopsAtItsEnds() throws {
        let l = layout([mark(.commands, "b", 20, 30), mark(.commands, "a", 0, 10)])
        let first = try #require(l.neighbor(of: nil, in: .commands, forward: true))
        #expect(l.marks[first].id == "a")
        let second = try #require(l.neighbor(of: first, in: .commands, forward: true))
        #expect(l.marks[second].id == "b")
        #expect(l.neighbor(of: second, in: .commands, forward: true) == second)
        #expect(l.neighbor(of: first, in: .commands, forward: false) == first)
        #expect(l.neighbor(of: nil, in: .commands, forward: false) == second)
        #expect(l.neighbor(of: nil, in: .files, forward: true) == nil)
    }

    @Test func wordsForVoiceOver() {
        let failed = mark(.commands, "a", 0, 14, result: "failed")
        #expect(AgentLogText.markWords(failed, seconds: 14) == "Command, failed, 14 seconds")
        #expect(AgentLogText.markWords(failed, text: "npm\ntest", seconds: 14) == "Command, npm test, failed, 14 seconds")
        let look = mark(.look, "a", 0, result: "open", high: true)
        #expect(AgentLogText.markWords(look, seconds: 65) == "Needs a look, Command, high, running, 1 minute 5 seconds")
    }

    @Test func zoomPanAndFit() {
        var v = LaneViewport()
        #expect(v.window == .full && v.following)
        v.zoom(by: 4, at: 0.5)
        #expect(near(v.window.from, 0.375) && near(v.window.width, 0.25) && !v.following)
        v.pan(by: 10)
        #expect(near(v.window.to, 1) && v.following)
        v.pan(by: -10)
        #expect(near(v.window.from, 0) && !v.following)
        v.zoom(by: 0.001)
        #expect(v.window == .full)
        v.zoom(by: .nan); v.pan(by: .infinity)
        #expect(v.window == .full)
        v.fit()
        #expect(v.following)
    }

    @Test func aWindowKeepsWhatIsInsideAndShiftsItToZero() throws {
        let l = layout([mark(.commands, "a", 0, 10), mark(.commands, "b", 40, 60), mark(.commands, "c", 90, 100)])
        let v = l.visible(.commands, in: LaneWindow(from: 0.5, to: 0.75))
        #expect(v.count == 1)
        #expect(near(v[0].x, 0) && near(v[0].width, 0.4))
    }

    @Test func theViewFollowsThePresentUntilThePersonMovesAway() {
        let old = layout([mark(.commands, "a", 0, 100)]), new = layout([mark(.commands, "a", 0, 200)])
        var following = LaneViewport()
        following.zoom(by: 4, at: 1)
        following.carry(from: old, to: new)
        #expect(near(following.window.to, 1) && near(following.window.width, 0.125) && following.following)
        var moved = LaneViewport()
        moved.zoom(by: 4, at: 0)
        moved.carry(from: old, to: new)
        #expect(near(moved.window.from, 0) && near(moved.window.to, 0.125) && !moved.following)
    }

    @Test(.serialized, arguments: LaneAxis.allCases) func fiveThousandMarksLayOutInUnderEightMilliseconds(axis: LaneAxis) {
        var marks: [LaneMark] = []
        for i in 0..<5000 {
            let lane = LaneKind.allCases[i % LaneKind.allCases.count]
            marks.append(mark(lane, "m\(i)", Double(i), Double(i) + 3))
        }
        // The least of several runs, in the processor time of this thread: the machine is shared, and time spent
        // waiting for a processor is not the layout's.
        var least = Duration.seconds(60)
        for _ in 0..<15 {
            let start = clock_gettime_nsec_np(CLOCK_THREAD_CPUTIME_ID)
            let l = layout(marks, axis)
            least = min(least, .nanoseconds(clock_gettime_nsec_np(CLOCK_THREAD_CPUTIME_ID) - start))
            #expect(l.lines.count == 8)
        }
        #expect(least < .milliseconds(8), "\(least)")
    }
}
