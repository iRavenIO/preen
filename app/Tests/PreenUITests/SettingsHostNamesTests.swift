import AppKit
import SwiftUI
import Testing
@testable import PreenKit
@testable import PreenUI

// The Settings window with the "Show host names" switch, drawn in the light look.

@MainActor
private func settingsDraw(_ view: some View) throws -> Data {
    let framed = view.frame(width: SettingsView.width).fixedSize(horizontal: false, vertical: true).preferredColorScheme(.light)
    let r = ImageRenderer(content: framed)
    r.scale = 2
    let cg = try #require(r.cgImage, "no image")
    return try #require(NSBitmapImageRep(cgImage: cg).representation(using: .png, properties: [:]))
}

@Suite(.serialized) @MainActor
struct SettingsHostNamesTests {
    @Test func settingsHostNames() async throws {
        let p = Preferences(store: MemoryPreferenceStore())
        #expect(p.showHostNames)
        #expect(SettingsText.showHostNames == "Show host names")
        #expect(SettingsText.showHostNamesDetail
            == "The helper reads the names of the sites your apps connect to. They are kept in the network history on this Mac until you clear it. The firewall reads them also when this is off.")
        let view = SettingsView(preferences: p).background(Color(nsColor: .windowBackgroundColor))
        var last = try settingsDraw(view)
        var run = 1
        for _ in 0..<30 {
            try await Task.sleep(for: .milliseconds(20))
            let next = try settingsDraw(view)
            run = next == last ? run + 1 : 1
            last = next
            if run >= 3 { break }
        }
        #expect(run >= 3, "the picture never stayed the same")
        #expect(last.count > 5_000, "settings-host-names looks empty (\(last.count) bytes)")
        try ScreenPictures.keep("settings-host-names", view: view.environment(\.staticRender, true).environment(\.staticFullHeight, true).frame(width: SettingsView.width).fixedSize(horizontal: false, vertical: true),
                                scale: 2)
    }
}
