import Foundation
import Testing
@testable import PreenKit

@Suite struct MonitorRowTests {
    /// The line and the buttons of every state.
    @Test func everyStateAgainstTheTable() {
        let table: [MonitorState: (String, [MonitorButton])] = [
            .notBundled: ("This copy of Preen has no real-time protection.", []),
            .notInApplications: ("Move Preen to the Applications folder first.", []),
            .needsHelper: ("Real-time protection needs Preen's helper.", [.installHelper]),
            .off: ("Off", [.turnOn]),
            .waitingForApproval: ("Switch on Preen Monitor in System Settings, under Endpoint Security Extensions. It has a switch of its own.", [.openExtensions, .turnOff]),
            .needsAccess: ("Preen Monitor needs Full Disk Access to check files.", [.openFullDiskAccess, .turnOff]),
            .starting: ("Starting", [.turnOff]),
            .on: ("On", [.turnOff]),
            .missed: ("Some changes were not checked. Scan now to be sure.", [.scan, .turnOff]),
            .stopped: ("Stopped. Your Mac is not being watched.", [.turnOn]),
            .afterRestart: ("Restart your Mac to finish.", []),
        ]
        #expect(table.count == MonitorState.allCases.count)
        for state in MonitorState.allCases {
            let row = MonitorRow(state: state)
            #expect(row.line == table[state]?.0, "\(state)")
            #expect(row.buttons == table[state]?.1, "\(state)")
            #expect(row.warning == (state == .stopped) && row.enabled, "\(state)")
            #expect(!MonitorRow(state: state, busy: true).enabled)
        }
    }

    @Test func titlesAndLabels() {
        #expect(MonitorButton.allCases.map(\.title) == ["Turn On", "Turn Off", "Open System Settings",
                                                        "Open System Settings", "Scan", "Install Helper"])
        #expect(Set(MonitorButton.allCases.map(\.label)).count == MonitorButton.allCases.count)
        #expect(MonitorButton.turnOn.label == "Turn on real-time protection")
    }
}
