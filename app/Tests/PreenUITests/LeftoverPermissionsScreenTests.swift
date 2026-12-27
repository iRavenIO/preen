import Foundation
import SwiftUI
import Testing
@testable import PreenKit
@testable import PreenUI

/// Pictures of leftover permissions and command line tools in the Permissions filter, and of the pane keys
/// they open. The engine is a script: nothing is read, reset or opened. Pictures go to PREEN_SCREENS_DIR.
@Suite(.serialized) @MainActor
struct LeftoverPermissionsScreenTests {
    private static let caps = Recorded.uninstallCaps + [permissionsLeftoversCapability]

    private func scene(_ v: Recorded.LeftoverVariant, filter: AppFilter = .permissions) async -> (AppModel, ModuleModel) {
        let e = ScreenEngine()
        e.script("scan", Recorded.appsScan())
        e.script("permissions", [.event(.permissions(Recorded.leftoverPermissionsList(v)))])
        e.helloResult = HelloEvent(requestID: "h", protocolVersion: 1, version: "0.1.0", modules: Recorded.appsHello, capabilities: Self.caps)
        let app = AppModel(client: e, now: { TestClock().date }, preferences: Preferences(store: MemoryPreferenceStore()), ownerCheck: UIOwnerCheck())
        await app.start()
        app.selectedModuleID = "applications"
        let m = app.selectedModule!
        await m.scan()
        m.openReview(group: "installed-apps")
        m.appFilter = filter
        await app.permissions?.refresh()
        return (app, m)
    }

    @Test func leftoverPermissionsAndCommandLineTools() async throws {
        let (app, _) = await scene(.full)
        let p = try #require(app.permissions)
        #expect(p.leftoverRows.count == 5 && p.toolRows.count == 2)
        #expect(p.goneRows.isEmpty && p.untiedRows.isEmpty)
        try await snapshot("leftover-01-permissions-leftovers", window(app), tall: true)
    }

    @Test func commandLineToolsOnTheirOwn() async throws {
        let (app, _) = await scene(.toolsOnly)
        let p = try #require(app.permissions)
        #expect(p.leftoverRows.isEmpty && p.toolRows.count == 2 && p.leftoversUnknownLine == nil)
        try await snapshot("leftover-02-command-line-tools", window(app), tall: true)
    }

    @Test func anUnknownSourceIsASentenceAndNeverAnEmptyList() async throws {
        let (app, _) = await scene(.unknown)
        let p = try #require(app.permissions)
        #expect(p.leftoverRows.isEmpty && p.leftoversUnknownLine != nil && p.unreadSources.count == 2)
        try await snapshot("leftover-03-unknown-source", window(app), tall: true)
    }

    @Test func anIncompleteIndexShowsItsReasonAndNoRows() async throws {
        let (app, _) = await scene(.indexIncomplete)
        let p = try #require(app.permissions)
        #expect(p.leftoverRows.isEmpty && p.leftoversReasonText != nil)
        try await snapshot("leftover-04-index-incomplete", window(app), tall: true)
    }

    @Test func theLeftoversFilterLeadsToThePermissionsFilter() async throws {
        let (app, m) = await scene(.full, filter: .leftovers)
        #expect(app.permissions?.leftoverCount == 5 && m.appFilter == .leftovers)
        try await snapshot("leftover-05-leftovers-filter-link", window(app), tall: true)
    }

    @Test func withoutTheCapabilityNothingNewShows() async throws {
        let e = ScreenEngine()
        e.script("scan", Recorded.appsScan())
        e.script("permissions", [.event(.permissions(Recorded.leftoverPermissionsList(.full)))])
        e.helloResult = HelloEvent(requestID: "h", protocolVersion: 1, version: "0.1.0", modules: Recorded.appsHello, capabilities: Recorded.uninstallCaps)
        let app = AppModel(client: e, preferences: Preferences(store: MemoryPreferenceStore()), ownerCheck: UIOwnerCheck())
        await app.start()
        await app.permissions?.refresh()
        #expect(app.permissions?.leftoversEnabled == false && app.permissions?.showsLeftovers == false)
        #expect(app.permissions?.goneRows.count == 4, "the other lists keep their rows")
    }

    @Test func theLeftoverPanesAreSystemSettingsAddressesFromTheTableOnly() {
        for key in ["app-management", "extensions", "vpn", "full-disk-access", "accessibility", "camera", "microphone", "privacy"] {
            #expect(PrivacySettings.table[key] != nil, "\(key) is in the table")
        }
        #expect(PrivacySettings.address(for: "app-management") == "x-apple.systempreferences:com.apple.preference.security?Privacy_AppBundles")
        #expect(PrivacySettings.address(for: "extensions").hasPrefix("x-apple.systempreferences:"))
        #expect(PrivacySettings.address(for: "vpn").hasPrefix("x-apple.systempreferences:"))
        // Login Items opens through its own call; an unknown key falls back to the Privacy page.
        #expect(PrivacySettings.address(for: "monitor-extension").hasSuffix("system_extension.endpoint_security.extension-point"))
        #expect(PrivacySettings.address(for: "filter-extension").hasSuffix("system_extension.network_extension.extension-point"))
        #expect(PrivacySettings.table["login-items"] == nil)
        #expect(PrivacySettings.address(for: "login-items") == PrivacySettings.fallback)
        #expect(PrivacySettings.address(for: "no-such-pane") == PrivacySettings.fallback)
        for (_, address) in PrivacySettings.table { #expect(address.hasPrefix("x-apple.systempreferences:")) }
    }
}
