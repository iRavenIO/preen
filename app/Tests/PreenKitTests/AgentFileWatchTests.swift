import Foundation
import Testing
@testable import PreenKit

private typealias J = AgentsJSON

@MainActor
private final class FakeWatching: FolderWatching {
    var paths: [String] = []
    var changed: (@Sendable ([FolderChange]) -> Void)?
    var starts = 0

    func start(_ paths: [String], changed: @escaping @Sendable ([FolderChange]) -> Void) {
        self.paths = paths; self.changed = changed; starts += 1
    }
    func stop() { paths = [] }
}

private let watched = AgentsWatch(
    folders: ["/Users/test/.claude", "/Users/test/code/app"], files: ["/Users/test/.claude.json"],
    home: ["/Users/test/.claude/CLAUDE.md", "/Users/test/.claude/projects/*/memory/*.md",
           "/Users/test/.claude/hooks/**", "/Users/test/.claude.json"],
    projects: ["/Users/test/code/app"], inside: ["CLAUDE.md", ".claude/commands/**/*.md"],
    skip: ["node_modules"])

@MainActor
private final class Rig {
    let clock = MemoryClock()
    let watching = FakeWatching()
    var busy = false
    var ran = true
    var times: [TimeInterval] = []
    private(set) var watch: AgentFileWatch!
    private let start: Date

    init() {
        let clock = clock
        start = clock.date
        watch = AgentFileWatch(watcher: watching, ticker: clock, now: { clock.date },
                               busy: { [unowned self] in busy },
                               check: { [unowned self] in times.append(clock.date.timeIntervalSince(start)); return ran })
        watch.setEnabled(true)
        watch.take(watched)
    }

    func settle() async { for _ in 0..<100 { await Task.yield() } }

    func change(_ path: String = "/Users/test/.claude/CLAUDE.md") async {
        watching.changed?([FolderChange(path)])
        await settle()
    }

    func pass(_ seconds: Int) async {
        for _ in 0..<seconds { clock.advance(1); await settle() }
    }
}

@MainActor
@Suite struct AgentFileWatchTests {
    @Test func tenSecondsAfterTheLastChange() async {
        let r = Rig()
        #expect(r.watching.paths == watched.folders + watched.files)
        await r.change()
        await r.pass(8)
        await r.change()
        await r.pass(9)
        #expect(r.times.isEmpty)
        await r.pass(1)
        #expect(r.times == [18])
        await r.pass(400)
        #expect(r.times == [18])
    }

    @Test func atTheLatestAMinuteAfterTheFirst() async {
        let r = Rig()
        for _ in 0..<15 {
            await r.change()
            await r.pass(5)
        }
        #expect(r.times == [60])
    }

    @Test func onceInFiveMinutesAndTheRestIsRemembered() async {
        let r = Rig()
        await r.change()
        await r.pass(20)
        await r.change()
        await r.pass(280)
        #expect(r.times == [10])
        await r.pass(20)
        #expect(r.times == [10, 310])
        await r.pass(400)
        #expect(r.times.count == 2)
    }

    @Test func aFileThatIsRewrittenAllTheTimeIsCheckedTwiceAnHour() async {
        let r = Rig()
        for _ in 0..<120 {
            await r.change("/Users/test/.claude.json")
            await r.pass(30)
        }
        #expect(r.times == [10, 1810])
    }

    @Test func aFolderChangeTakesTheFilesWithIt() async {
        let r = Rig()
        await r.change("/Users/test/.claude.json")
        await r.pass(20)
        await r.change("/Users/test/.claude.json")
        await r.pass(80)
        #expect(r.times == [10])
        await r.change()
        await r.pass(209)
        #expect(r.times == [10])
        await r.pass(1)
        #expect(r.times == [10, 310])
        await r.pass(2000)
        #expect(r.times == [10, 310])
    }

    @Test func notBesideARunningCheck() async {
        let r = Rig()
        r.busy = true
        await r.change()
        await r.pass(100)
        #expect(r.times.isEmpty)
        r.busy = false
        await r.pass(10)
        #expect(r.times.count == 1)
    }

    @Test func offWithTheDailyCheck() async {
        let d = MemoryPreferenceStore()
        let scans = ScanScheduler(store: d)
        let r = Rig()
        r.watch.follow(scans)
        await r.change()
        scans.schedules.agentCheck.frequency = .off
        await r.settle()
        #expect(r.watching.paths.isEmpty)
        await r.change()
        await r.pass(400)
        #expect(r.times.isEmpty)
        r.watch.take(watched)
        #expect(r.watching.paths.isEmpty)
        // On again, it starts after the next check.
        scans.schedules.agentCheck.frequency = .daily
        await r.settle()
        #expect(r.watching.paths.isEmpty)
        r.watch.take(watched)
        #expect(!r.watching.paths.isEmpty)
    }

    @Test func sessionHistoryDoesNotCount() async {
        let r = Rig()
        for path in ["/Users/test/.claude/projects/-a/0f.jsonl", "/Users/test/.claude/projects/-a/tool-results/a.txt",
                     "/Users/test/.claude/history.jsonl", "/Users/test/.claude/plans/x.md",
                     "/Users/test/code/app/main.go", "/Users/test/code/app/node_modules/x/CLAUDE.md",
                     "/Users/test/.claude/debug/a.log"] {
            await r.change(path)
        }
        await r.pass(100)
        #expect(r.times.isEmpty)
        for path in ["/Users/test/.claude.json", "/Users/test/.claude/projects/-a/memory/m.md",
                     "/Users/test/.claude/hooks/x/y.sh", "/Users/test/code/app/sub/claude.md",
                     "/Users/test/code/app/.claude/commands/a.md"] {
            #expect(AgentFileWatch.counts(FolderChange(path), watched), "\(path)")
        }
        #expect(AgentFileWatch.counts(FolderChange("/Users/test/.claude/hooks2", movedFolder: true), watched) == false)
        #expect(AgentFileWatch.counts(FolderChange("/Users/test/.claude/projects/-b", movedFolder: true), watched))
        #expect(AgentFileWatch.counts(FolderChange("/Users/test/code/app/x/.claude", movedFolder: true), watched))
        #expect(!AgentFileWatch.counts(FolderChange("/Users/test/code/app/build", movedFolder: true), watched))
        #expect(AgentFileWatch.counts(FolderChange("/Users/test/code/app", mustScan: true), watched))
    }
}

extension AgentFileWatchTests {
    /// A check that hands over what to watch, as the one of the app does.
    @MainActor private final class Start {
        let clock = MemoryClock()
        let watching = FakeWatching()
        var busy = false
        var checks = 0
        private(set) var watch: AgentFileWatch!

        init() {
            watch = AgentFileWatch(watcher: watching, ticker: clock, now: { [clock] in clock.date },
                                   busy: { [unowned self] in busy },
                                   check: { [unowned self] in checks += 1; watch.take(watched); return true })
        }

        func pass(_ seconds: Int) async {
            for _ in 0..<seconds {
                for _ in 0..<100 { await Task.yield() }
                clock.advance(1)
            }
            for _ in 0..<100 { await Task.yield() }
        }
    }

    @Test func aMinuteAfterAStartOneCheckSaysWhatToWatch() async {
        let d = MemoryPreferenceStore()
        let scans = ScanScheduler(store: d)
        let s = Start()
        // The daily check ran an hour ago, so none is due.
        ScanSchedules.saveLastRuns([.agentCheck: Date().addingTimeInterval(-3600)], to: d)
        s.watch.follow(scans)
        await s.pass(59)
        #expect(s.checks == 0 && s.watching.paths.isEmpty)
        await s.pass(1)
        #expect(s.checks == 1 && s.watching.paths == watched.folders + watched.files)
        await s.pass(400)
        #expect(s.checks == 1)
    }

    @Test func theFirstCheckIsNeverBesideAnotherAndNotWhenOff() async {
        let s = Start()
        s.busy = true
        s.watch.setEnabled(true)
        await s.pass(100)
        #expect(s.checks == 0)
        s.busy = false
        await s.pass(10)
        #expect(s.checks == 1)

        let off = Start()
        off.watch.setEnabled(true)
        await off.pass(30)
        off.watch.setEnabled(false)
        await off.pass(100)
        #expect(off.checks == 0)
    }
}
