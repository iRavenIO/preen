import Testing
import PreenMonitorCore

@Suite struct MonitorStartupTests {
    @Test func bothClientsAreOnAndNothingIsRetried() {
        let step = MonitorStartup.step(programs: nil, holds: nil)
        #expect(step.state == .on)
        #expect(step.retryAfter == nil)
    }

    @Test(arguments: [
        (ClientFailure?.some(.noAccess), ClientFailure?.some(.noAccess)), (nil, .noAccess),
        (.noAccess, .other), (.other, .noAccess),
    ])
    func missingAccessAsksForItAndRetries(programs: ClientFailure?, holds: ClientFailure?) {
        let step = MonitorStartup.step(programs: programs, holds: holds)
        #expect(step.state == .needsAccess)
        #expect(step.retryAfter == 30_000_000_000)
    }

    // A monitor that lacks either client never says it is on.
    @Test(arguments: [
        (ClientFailure?.some(.other), ClientFailure?.some(.other)), (.other, nil), (nil, .other),
    ])
    func anyOtherFailureIsAFaultAndRetries(programs: ClientFailure?, holds: ClientFailure?) {
        let step = MonitorStartup.step(programs: programs, holds: holds)
        #expect(step.state == .fault)
        #expect(step.retryAfter == MonitorStartup.retryNanoseconds)
    }

    @Test func buildNumber() {
        #expect(MonitorStartup.build("42") == "42")
        #expect(MonitorStartup.build(nil) == "0")
        #expect(MonitorStartup.build("") == "0")
        #expect(MonitorStartup.build(7) == "0")
    }
}

@Test func aMissingFollowClientIsTriedAgainAndChangesNoState() {
    let step = MonitorStartup.step(programs: nil, holds: nil, follows: false)
    #expect(step.state == .on && step.retryAfter == MonitorStartup.retryNanoseconds)
}
