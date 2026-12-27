import Testing
@testable import PreenKit

@Suite struct FirewallPFOffTests {
    /// pf turned off outside Preen: the page says so and never says on.
    @Test func aPfTurnedOffOutsideIsSaidAndNotCalledOn() {
        let s = FwState(enabled: true, engine: "pf", active: false, error: FirewallText.pfOff)
        #expect(FirewallText.isPFOff(s))
        #expect(FirewallText.errorLine(s) == "The firewall is not active: pf was turned off outside Preen.")
        #expect(FirewallText.status(s) == nil)
        #expect(!FirewallText.isPFOff(FwState(enabled: true, engine: "pf", active: false, error: "other")))
        let replaced = FwState(enabled: true, engine: "pf", active: false, error: FirewallText.pfReplaced)
        #expect(FirewallText.errorLine(replaced) == "The firewall is not active: another program replaced the rules of pf.")
        #expect(FirewallText.status(replaced) == nil)
    }
}
