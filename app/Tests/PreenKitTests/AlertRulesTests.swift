import Foundation
import Testing
@testable import PreenKit

struct AlertRulesTests {
    let t0 = Date(timeIntervalSince1970: 1_800_000_000)
    let gb: UInt64 = 1_000_000_000
    func at(_ minutes: Double) -> Date { t0.addingTimeInterval(minutes * 60) }
    func disk(_ s: inout AlertState, _ m: Double, _ free: UInt64, _ set: AlertSettings = AlertSettings()) -> AlertOutcome {
        s.evaluate(AlertInput(now: at(m), freeBytes: free), settings: set)
    }
    func mem(_ s: inout AlertState, _ m: Double, _ p: String, _ set: AlertSettings = AlertSettings()) -> AlertOutcome {
        s.evaluate(AlertInput(now: at(m), pressure: p), settings: set)
    }

    @Test func lowDiskFiresOncePerCrossing() {
        var s = AlertState()
        #expect(disk(&s, 0, 20 * gb).post.isEmpty)
        let o = disk(&s, 1, 9 * gb)
        #expect(o.post.count == 1)
        #expect(o.post[0].kind == .lowDisk && o.post[0].target == .cleanup)
        #expect(o.post[0].body == "Your startup disk has 9.0 GB free. Preen can show what takes the space.")
        #expect(disk(&s, 2, 8 * gb).post.isEmpty)
        #expect(disk(&s, 3, 9 * gb).conditionsOn == [.lowDisk])
    }

    @Test func lowDiskRearmsTwoGBAbove() {
        var s = AlertState()
        _ = disk(&s, 0, 9 * gb)
        #expect(disk(&s, 1, 11 * gb).post.isEmpty)       // above, but not 2 GB above
        #expect(disk(&s, 2, 9 * gb).post.isEmpty)        // still the same crossing
        #expect(disk(&s, 3, 12 * gb).post.isEmpty)       // re-armed here
        #expect(disk(&s, 4, 9 * gb).post.count == 1)
    }

    @Test func lowDiskRepeatsAfterTwelveHoursBelowHalf() {
        var s = AlertState()
        _ = disk(&s, 0, 9 * gb)
        #expect(disk(&s, 12 * 60 - 1, 4 * gb).post.isEmpty)
        #expect(disk(&s, 12 * 60, 6 * gb).post.isEmpty)  // 12 h but not below half
        let o = disk(&s, 12 * 60 + 1, 4 * gb)
        #expect(o.post.count == 1)
        #expect(disk(&s, 12 * 60 + 2, 4 * gb).post.isEmpty)
    }

    @Test func lowDiskThresholdAndDisabled() {
        var set = AlertSettings()
        set.diskThresholdGB = 5
        var s = AlertState()
        let o0 = disk(&s, 0, 7 * gb, set)
        #expect(o0.post.isEmpty && o0.conditionsOn.isEmpty)
        set.diskThresholdGB = 7
        #expect(disk(&s, 1, 4 * gb, set).post.isEmpty == false)
        set.diskThresholdGB = 33  // not a choice: reads as 10
        #expect(set.diskThresholdGB == 10)
        var off = AlertSettings(); off.lowDisk = false
        var s2 = AlertState()
        let o = disk(&s2, 0, 3 * gb, off)
        #expect(o.post.isEmpty)
        #expect(o.conditionsOn == [.lowDisk])
    }

    @Test func memoryCriticalTwoInARow() {
        var s = AlertState()
        #expect(mem(&s, 0, "critical").post.isEmpty)
        #expect(mem(&s, 0.5, "normal").post.isEmpty)
        #expect(mem(&s, 1, "critical").post.isEmpty)     // streak was broken
        let o = mem(&s, 1.5, "critical")
        #expect(o.post.count == 1)
        #expect(o.post[0].kind == .memoryPressure && o.post[0].target == .memory)
        #expect(o.post[0].body == "Memory is under pressure. Quitting an app that uses a lot of it helps most.")
        #expect(mem(&s, 2, "critical").post.isEmpty)
        #expect(mem(&s, 2, "critical").conditionsOn == [.memoryPressure])
    }

    @Test func memoryWarningTenMinutes() {
        var s = AlertState()
        #expect(mem(&s, 0, "warning").post.isEmpty)
        #expect(mem(&s, 9.9, "warning").post.isEmpty)
        #expect(mem(&s, 9.9, "warning").conditionsOn.isEmpty)
        #expect(mem(&s, 10, "warning").post.count == 1)
    }

    @Test func memoryWarningResetByNormal() {
        var s = AlertState()
        _ = mem(&s, 0, "warning")
        _ = mem(&s, 5, "normal")
        #expect(mem(&s, 12, "warning").post.isEmpty)     // the ten minutes start again
    }

    @Test func memoryRearmNeedsFiveMinutesNormalAndCapOneHour() {
        var s = AlertState()
        _ = mem(&s, 0, "critical"); #expect(mem(&s, 1, "critical").post.count == 1)
        // normal for only 4 minutes, then pressure again
        _ = mem(&s, 2, "normal"); _ = mem(&s, 6, "normal")
        _ = mem(&s, 7, "critical")
        #expect(mem(&s, 8, "critical").post.isEmpty)
        // normal for 5 minutes: re-armed, but the hour cap holds
        _ = mem(&s, 10, "normal"); _ = mem(&s, 15, "normal")
        _ = mem(&s, 16, "critical")
        #expect(mem(&s, 17, "critical").post.isEmpty)
        // the cap ends while the condition lasts
        #expect(mem(&s, 61, "critical").post.count == 1)
        #expect(mem(&s, 62, "critical").post.isEmpty)
    }

    @Test func memoryDisabledAndUnknownReading() {
        var off = AlertSettings(); off.memoryPressure = false
        var s = AlertState()
        _ = mem(&s, 0, "critical", off)
        let o = mem(&s, 1, "critical", off)
        #expect(o.post.isEmpty && o.conditionsOn == [.memoryPressure])
        #expect(mem(&s, 2, "").conditionsOn.isEmpty)
    }

    @Test func threatFiresOncePerNewKey() {
        var s = AlertState()
        func look(_ k: Set<String>) -> AlertOutcome { s.evaluate(AlertInput(now: t0, threatKeys: k)) }
        #expect(look([]).post.isEmpty)
        let o = look(["a"])
        #expect(o.post.count == 1 && o.post[0].target == .protection)
        #expect(o.post[0].body == "Preen found 1 harmful item. Open Preen to choose what to do.")
        #expect(look(["a"]).post.isEmpty)
        #expect(look(["a"]).conditionsOn == [.threatFound])
        let two = look(["a", "b", "c"])
        #expect(two.post.count == 1)
        #expect(two.post[0].body == "Preen found 2 harmful items. Open Preen to choose what to do.")
        #expect(look([]).post.isEmpty)
        #expect(look(["a", "b"]).post.isEmpty)           // a key seen before never fires again
    }

    @Test func keptKeyNeverFires() {
        var s = AlertState()
        _ = s.evaluate(AlertInput(now: t0, agentKeys: ["k"]))
        // the person keeps it: it leaves the input, then the scan lists it again
        _ = s.evaluate(AlertInput(now: t0, agentKeys: []))
        #expect(s.evaluate(AlertInput(now: t0, agentKeys: ["k"])).post.isEmpty)
    }

    @Test func agentFlagged() {
        var s = AlertState()
        let o = s.evaluate(AlertInput(now: t0, agentKeys: ["x", "y"]))
        #expect(o.post.count == 1)
        #expect(o.post[0].kind == .agentFlagged && o.post[0].target == .agentCheck)
        #expect(o.post[0].body == "An AI agent file has text that may be an attack. Open Preen to see it.")
        #expect(s.evaluate(AlertInput(now: t0, agentKeys: ["x", "y"])).post.isEmpty)
        #expect(s.evaluate(AlertInput(now: t0, agentKeys: ["x", "z"])).post.count == 1)
    }

    @Test func findingsDisabledStillCountAsSeen() {
        var off = AlertSettings(); off.threatFound = false
        var s = AlertState()
        let o = s.evaluate(AlertInput(now: t0, threatKeys: ["a"]), settings: off)
        #expect(o.post.isEmpty && o.conditionsOn == [.threatFound])
        #expect(s.evaluate(AlertInput(now: t0, threatKeys: ["a"])).post.isEmpty)
    }

    @Test func firewallFiresOncePerFailure() {
        var s = AlertState()
        func look(_ r: FirewallReading, _ set: AlertSettings = AlertSettings()) -> AlertOutcome {
            s.evaluate(AlertInput(now: t0, firewall: r), settings: set)
        }
        #expect(look(.running).post.isEmpty)
        let o = look(.failed)
        #expect(o.post.count == 1 && o.post[0].target == .firewall)
        #expect(o.post[0].body == "The firewall is off: its rules could not be loaded.")
        #expect(look(.failed).post.isEmpty)
        #expect(look(.unknown).conditionsOn.isEmpty)
        #expect(look(.failed).post.isEmpty)              // unknown did not re-arm
        #expect(look(.failed).conditionsOn == [.firewallStopped])
        _ = look(.running)
        #expect(look(.failed).post.count == 1)
        _ = look(.running)
        var off = AlertSettings(); off.firewallStopped = false
        let d = look(.failed, off)
        #expect(d.post.isEmpty && d.conditionsOn == [.firewallStopped])
    }

    // MARK: firewall stopped (fed from the helper's state)

    private func fwRead(enabled: Bool = true, active: Bool, error: String? = nil) -> FirewallReading {
        FirewallReading(FwState(requestID: "x", enabled: enabled, active: active, error: error))
    }

    @Test func firewallStoppedAlertsOnceWhenRulesFail() {
        var s = AlertState()
        let failed = fwRead(active: false, error: "pfctl: syntax error")
        #expect(failed == .failed)
        let first = s.evaluate(AlertInput(now: t0, firewall: failed))
        #expect(first.post.count == 1)
        #expect(first.post[0].title == "The firewall is off")
        #expect(first.post[0].body == "The firewall is off: its rules could not be loaded.")
        #expect(first.post[0].target == .firewall)
        #expect(s.evaluate(AlertInput(now: at(1), firewall: failed)).post.isEmpty)
        #expect(FirewallReading(nil) == .unknown)
        // A firewall that waits for its rules, with no error, says nothing.
        #expect(fwRead(active: false) == .unknown)
    }

    @Test func firewallStoppedAlertsAgainAfterWorking() {
        var s = AlertState()
        let failed = fwRead(active: false, error: "x"), working = fwRead(active: true)
        #expect(s.evaluate(AlertInput(now: t0, firewall: failed)).post.count == 1)
        #expect(s.evaluate(AlertInput(now: at(1), firewall: working)).post.isEmpty)
        #expect(s.evaluate(AlertInput(now: at(2), firewall: failed)).post.count == 1)
    }

    @Test func firewallTurnedOffByThePersonNeverAlerts() {
        var s = AlertState()
        let off = fwRead(enabled: false, active: false, error: "old failure")
        #expect(off == .unknown)
        let o = s.evaluate(AlertInput(now: t0, firewall: off))
        #expect(o.post.isEmpty && o.conditionsOn.isEmpty)
    }

    @Test func firewallStoppedRespectsItsSwitch() {
        var s = AlertState()
        var off = AlertSettings(); off.firewallStopped = false
        let o = s.evaluate(AlertInput(now: t0, firewall: .failed), settings: off)
        #expect(o.post.isEmpty && o.conditionsOn == [.firewallStopped])
        #expect(s.evaluate(AlertInput(now: at(1), firewall: .failed)).post.isEmpty)
    }

    // MARK: trash is large

    private let gib: Int64 = 1_000_000_000
    private func trash(_ s: inout AlertState, _ m: Double, _ bytes: Int64, _ set: AlertSettings = AlertSettings()) -> AlertOutcome {
        s.evaluate(AlertInput(now: at(m), trashBytes: bytes), settings: set)
    }

    @Test func trashLargeAlertsAtTwoGigabytes() {
        var s = AlertState()
        #expect(AlertState.trashLargeBytes == 2 * gib)
        let under = trash(&s, 0, 2 * gib - 1)
        #expect(under.post.isEmpty && under.conditionsOn.isEmpty)
        let o = trash(&s, 1, 2 * gib)
        #expect(o.conditionsOn == [.trashLarge])
        #expect(o.post.count == 1 && o.post[0].kind == .trashLarge && o.post[0].target == .trash)
        #expect(o.post[0].title == "The Trash is large")
        #expect(o.post[0].body == "It holds \(SizeText.format(2 * gib)). Open Preen to empty it.")
    }

    @Test func trashLargeAlertsAgainOnlyAfterFallingUnderOneGigabyte() {
        var s = AlertState()
        #expect(trash(&s, 0, 3 * gib).post.count == 1)
        #expect(trash(&s, 1, 3 * gib).post.isEmpty)
        #expect(trash(&s, 2, 1 * gib + 10).post.isEmpty)   // not under 1 GB yet
        #expect(trash(&s, 3, 3 * gib).post.isEmpty)
        #expect(trash(&s, 4, gib - 1).post.isEmpty)
        #expect(trash(&s, 5, 2 * gib).post.count == 1)
    }

    @Test func trashLargeRespectsItsSwitch() {
        var s = AlertState()
        var off = AlertSettings(); off.trashLarge = false
        let o = trash(&s, 0, 5 * gib, off)
        #expect(o.post.isEmpty && o.conditionsOn == [.trashLarge])
        // The crossing counted as seen: turning the switch on does not post for the same Trash.
        #expect(trash(&s, 1, 5 * gib).post.isEmpty)
        #expect(AlertSettings().trashLarge)
    }

    @Test func settingsRoundTripAndDefaults() {
        let store = MemoryPreferenceStore()
        #expect(AlertSettings.load(from: store) == AlertSettings())
        var s = AlertSettings(); s.diskThresholdGB = 20; s.agentFlagged = false
        s.save(to: store)
        #expect(AlertSettings.load(from: store) == s)
        #expect(AlertSettings.load(from: store).diskThresholdGB == 20)
        for k in AlertKind.allCases { #expect(AlertSettings().isEnabled(k)) }
    }

    @Test func gbText() {
        #expect(AlertState.gbText(9_990_000_000) == "9.9")
        #expect(AlertState.gbText(10_400_000_000) == "10")
        #expect(AlertState.gbText(400_000_000) == "0.4")
    }
}
