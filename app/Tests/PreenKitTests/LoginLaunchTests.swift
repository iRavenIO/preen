import Testing
@testable import PreenKit

/// A login item in memory: it changes nothing on the Mac.
@MainActor
final class FakeLoginLaunch: LoginLaunchService {
    var state: LoginLaunchState
    var fails = false
    var calls: [String] = []
    init(_ state: LoginLaunchState = .off) { self.state = state }
    struct Refused: Error {}
    func turnOn() throws { calls.append("register"); if fails { throw Refused() }; state = .on }
    func turnOff() throws { calls.append("unregister"); if fails { throw Refused() }; state = .off }
}

@MainActor
struct LoginLaunchTests {
    @Test func theFirstRunFromApplicationsTurnsItOnOnce() {
        let fake = FakeLoginLaunch(), prefs = Preferences(), m = LoginLaunchModel(service: fake)
        m.turnOnOnce(preferences: prefs, installed: true)
        #expect(m.state == .on && prefs.loginLaunchOffered && fake.calls == ["register"])
        m.set(false)
        m.turnOnOnce(preferences: prefs, installed: true)
        #expect(m.state == .off && fake.calls == ["register", "unregister"])
    }

    @Test func aBuildOutsideApplicationsTurnsNothingOn() {
        let fake = FakeLoginLaunch(), prefs = Preferences(), m = LoginLaunchModel(service: fake)
        m.turnOnOnce(preferences: prefs, installed: false)
        #expect(m.state == .off && !prefs.loginLaunchOffered && fake.calls.isEmpty)
    }

    @Test func anItemAlreadyOnIsLeftAlone() {
        let fake = FakeLoginLaunch(.needsApproval), prefs = Preferences(), m = LoginLaunchModel(service: fake)
        m.turnOnOnce(preferences: prefs, installed: true)
        #expect(m.isOn && fake.calls.isEmpty && prefs.loginLaunchOffered)
    }

    @Test func aRefusalIsAQuietLineAndTheStateIsReadBack() {
        let fake = FakeLoginLaunch(), m = LoginLaunchModel(service: fake)
        fake.fails = true
        m.set(true)
        #expect(m.state == .off && m.problem == LoginLaunchText.couldNotTurnOn)
        fake.fails = false
        m.set(true)
        #expect(m.state == .on && m.problem == nil)
    }

    @Test func onlyALaunchSoonAfterStartWithTheItemOnIsALoginLaunch() {
        #expect(LoginLaunchModel.isLoginLaunch(uptime: 30, state: .on))
        #expect(!LoginLaunchModel.isLoginLaunch(uptime: 600, state: .on))
        #expect(!LoginLaunchModel.isLoginLaunch(uptime: 30, state: .off))
        #expect(!LoginLaunchModel.isLoginLaunch(uptime: 30, state: .needsApproval))
    }
}
