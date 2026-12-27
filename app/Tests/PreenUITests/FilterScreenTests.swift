import AppKit
import SwiftUI
import Testing
import PreenKit
@testable import PreenUI

private final class UIFilterService: FilterService, @unchecked Sendable {
    var isBundled = true
    var inApplications = true
    var install: MonitorInstall = MonitorInstall.none
    var config: FilterConfig = .off
    var calls: [String] = []
    func installed() async -> MonitorInstall { install }
    func activate(needsApproval: @escaping @Sendable () -> Void) async throws -> MonitorOutcome {
        calls.append("activate"); install = .enabled(build: "1"); return .done
    }
    func deactivate() async throws -> MonitorOutcome { calls.append("deactivate"); install = MonitorInstall.none; return .done }
    func configuration() async -> FilterConfig { config }
    func enable() async throws { calls.append("enable"); config = .on }
    func disable() async throws { calls.append("disable"); config = .off }
    func changes() -> AsyncStream<Void> { AsyncStream { $0.finish() } }
}

private struct Yes: OwnerCheck {
    func confirm(reason: String) async -> OwnerCheckResult { .approved }
}

@Suite(.serialized) @MainActor struct FilterScreenTests {
    private func model(_ state: FilterState) async -> FilterModel {
        let s = UIFilterService()
        var helper = HelperState.ready
        var answer = FilterAnswer.filter(FwFilter(connected: true))
        s.install = .enabled(build: "1"); s.config = .on
        switch state {
        case .notBundled: s.isBundled = false; s.install = MonitorInstall.none
        case .notInApplications: s.inApplications = false
        case .needsHelper: s.install = MonitorInstall.none; helper = .notInstalled
        case .helperTooOld: answer = .none
        case .notAdmin: helper = .notAdmin
        case .off: s.install = MonitorInstall.none; s.config = .off
        case .waitingForApproval: s.install = .waitingForApproval
        case .turnedOff: s.install = .disabled
        case .notAllowed: s.config = .off
        case .unknown: s.config = .unknown; answer = .lost
        case .notConnected: answer = .lost
        case .takingRules: answer = .filter(FwFilter(connected: true, rules: false))
        case .fault: answer = .filter(FwFilter(connected: true, state: .fault))
        case .noRules: answer = .filter(FwFilter(connected: true, state: .noRules))
        case .older: s.install = .enabled(build: "0")
        case .newer: s.install = .enabled(build: "2")
        case .on, .turningOn, .afterRestart: break
        }
        if state == .afterRestart { s.install = .uninstalling }
        let h = helper, a = answer
        let m = FilterModel(service: s, ownerCheck: Yes(), helper: { h }, answer: { a }, appBuild: "1", limits: StillTicker())
        await m.refresh()
        return m
    }

    /// Every state that stays on a page, light and dark. "Turning on" only lasts while an action runs.
    @Test func pictures() async throws {
        for state in FilterState.allCases where state != .turningOn {
            let m = await model(state)
            #expect(m.state == state)
            for dark in [false, true] {
                var png: Data?
                NSAppearance(named: dark ? .darkAqua : .aqua)?.performAsCurrentDrawingAppearance {
                    MainActor.assumeIsolated {
                        let view = FilterRowView(filter: m, hasAppRules: true).padding(20)
                            .frame(width: 800, height: 130).background(Backdrop())
                        let r = ImageRenderer(content: view.environment(\.colorScheme, dark ? .dark : .light)
                            .environment(\.staticRender, true))
                        png = r.cgImage.flatMap { NSBitmapImageRep(cgImage: $0).representation(using: .png, properties: [:]) }
                    }
                }
                try ScreenPictures.write("filter-\(state)", dark ? .dark : .light, try #require(png))
            }
        }
    }

    @Test func yellowOnlyForAFaultThatCostsRules() {
        for state in FilterState.allCases {
            #expect(FilterRowView.warning(state, hasAppRules: true) == (state == .fault || state == .noRules || state == .older))
            #expect(!FilterRowView.warning(state, hasAppRules: false))
        }
    }
}
