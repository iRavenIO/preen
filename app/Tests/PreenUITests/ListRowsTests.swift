import AppKit
import SwiftUI
import Testing
@testable import PreenKit
@testable import PreenUI

/// What the screen reader finds in a view, each with its label, value, frame and press.
@MainActor
private func readerNodes(in w: NSWindow, until label: String) async throws -> [NSObject] {
    _ = NSApplication.shared.perform(Selector(("accessibilitySetValue:forAttribute:")), with: true, with: "AXEnhancedUserInterface")
    var found: [NSObject] = []
    func walk(_ node: Any, _ depth: Int) {
        guard depth < 40, let o = node as? NSObject else { return }
        found.append(o)
        guard o.responds(to: Selector(("accessibilityChildren"))) else { return }
        for c in o.value(forKey: "accessibilityChildren") as? [Any] ?? [] { walk(c, depth + 1) }
    }
    for _ in 0..<300 where !found.contains(where: { text($0, "accessibilityLabel") == label }) {
        try await Task.sleep(for: .milliseconds(10))
        found = []
        if let v = w.contentView { walk(v, 0) }
    }
    return found
}

@MainActor
private func text(_ o: NSObject, _ key: String) -> String? {
    o.responds(to: Selector((key))) ? o.value(forKey: key) as? String : nil
}

/// The nodes of SwiftUI answer the calls of the screen reader but do not declare `NSAccessibilityProtocol`, so a cast
/// to it finds nothing. These two ask the node itself, by the call or by the name of the action.
@MainActor
private func takes(_ o: NSObject, _ call: Selector, action: NSAccessibility.Action) -> Bool {
    let ask = #selector(NSAccessibilityProtocol.isAccessibilitySelectorAllowed(_:))
    if o.responds(to: call), o.responds(to: ask), let f = o.method(for: ask) {
        typealias Ask = @convention(c) (AnyObject, Selector, Selector) -> Bool
        if unsafeBitCast(f, to: Ask.self)(o, ask, call) { return true }
    }
    let names = Selector(("accessibilityActionNames"))
    guard o.responds(to: names) else { return false }
    return (o.perform(names)?.takeUnretainedValue() as? [String] ?? []).contains(action.rawValue)
}

@MainActor
private func press(_ o: NSObject) -> Bool {
    let call = #selector(NSAccessibilityProtocol.accessibilityPerformPress)
    if o.responds(to: call), let f = o.method(for: call) {
        typealias Press = @convention(c) (AnyObject, Selector) -> Bool
        if unsafeBitCast(f, to: Press.self)(o, call) { return true }
    }
    let perform = Selector(("accessibilityPerformAction:"))
    guard takes(o, call, action: .press), o.responds(to: perform) else { return false }
    _ = o.perform(perform, with: NSAccessibility.Action.press.rawValue)
    return true
}

@MainActor private final class Presses { var opened = 0, reset = 0 }

@Suite(.serialized) @MainActor
struct ListRowsTests {
    @Test func aRowThatOpensIsOneControlAndItsButtonKeepsItsPress() async throws {
        let presses = Presses()
        let recorder = FrameRecorder()
        let row = HStack {
            Text("Pixel Studio").accessibilityHidden(true)
            Spacer()
            Button("Reset") { presses.reset += 1 }.buttonStyle(ChipButtonStyle()).recordFrame("row-reset")
            Image(systemName: "chevron.right").accessibilityHidden(true)
        }
        .padding(.horizontal, Gap.m).frame(width: 400, height: Metrics.rowTwo).rowCard()
        .rowOpens("Pixel Studio", open: false) { presses.opened += 1 }
        .environment(\.clickCount, { 1 })
        let w = try await partWindow(row, size: NSSize(width: 400, height: 100), recorder: recorder)
        defer { w.close() }
        let nodes = try await readerNodes(in: w, until: "Pixel Studio")
        let named = nodes.filter { text($0, "accessibilityLabel") == "Pixel Studio" }
        #expect(named.count == 1, "one control has the name")
        let control = try #require(named.first)
        #expect(text(control, "accessibilityValue") == "Closed")
        #expect((control as? NSAccessibilityElementProtocol)?.accessibilityFrame().width == 400, "it is as wide as the row")
        #expect(press(control))
        try await Task.sleep(for: .milliseconds(100))
        #expect(presses.opened == 1 && presses.reset == 0)
        try await partClick(w, "row-reset", recorder)
        #expect(presses.opened == 1 && presses.reset == 1, "the button in the row keeps its own press")
    }

    /// The menu is not opened here: it would hold the test. Its button must be there and say that it takes a press.
    @Test func theSortKeepsItsPressForTheScreenReader() async throws {
        let recorder = FrameRecorder()
        let sort = SortChoice(choices: NetworkSort.allCases, chosen: .constant(.name))
        let w = try await partWindow(sort, size: NSSize(width: 300, height: 100), recorder: recorder)
        defer { w.close() }
        let nodes = try await readerNodes(in: w, until: "Sort by")
        #expect(nodes.contains { text($0, "accessibilityLabel") == "Sort by" && text($0, "accessibilityValue") == "Name" })
        let pressed = nodes.filter { o in
            guard let role = text(o, "accessibilityRole"),
                  [NSAccessibility.Role.menuButton, .popUpButton, .button].map(\.rawValue).contains(role) else { return false }
            return takes(o, #selector(NSAccessibilityProtocol.accessibilityPerformPress), action: .press)
                || takes(o, #selector(NSAccessibilityProtocol.accessibilityPerformShowMenu), action: .showMenu)
        }
        #expect(!pressed.isEmpty, "\(nodes.compactMap { text($0, "accessibilityRole") })")
    }

    @Test func theSortStandsLeftAndTheSearchRight() async throws {
        for width in [CGFloat(500), 900] {
            let recorder = FrameRecorder()
            let tools = ListTools {
                Color.clear.frame(width: 300, height: Metrics.control).recordFrame("filters")
            } sort: {
                SortChoice(choices: NetworkSort.allCases, chosen: .constant(.recent))
            } search: {
                SearchField(prompt: "Search", text: .constant("")).recordFrame("search")
            }
            let w = try await partWindow(tools, size: NSSize(width: width, height: 200), recorder: recorder)
            defer { w.close() }
            let filters = try #require(recorder.frames["filters"]), sort = try #require(recorder.frames["sort-by"])
            let search = try #require(recorder.frames["search"])
            #expect(filters.maxY < sort.minY && abs(sort.minX) < 1 && abs(filters.minX) < 1, "at \(width)")
            #expect(abs(search.maxX - width) < 1 && abs(search.midY - sort.midY) < 2 && search.minX > sort.maxX, "at \(width)")
        }
    }

    /// The page of a window of 760, 900 and 1200: a dialog keeps 32 to its edges, and the bar shows every button.
    @Test func dialogsAndTheBottomBarFitEveryPage() async throws {
        for page in [CGFloat(696), 680, 980] {
            let recorder = FrameRecorder()
            let dialog = DialogOverlay(width: 720) { Color.clear.frame(height: 80).recordFrame("inside") }
            let w = try await partWindow(dialog, size: NSSize(width: page, height: 400), recorder: recorder)
            defer { w.close() }
            let inside = try #require(recorder.frames["inside"])
            #expect(abs(inside.width - (min(720, page - 2 * Gap.xl) - 2 * Gap.l)) < 1 && abs(inside.midX - page / 2) < 1, "at \(page)")
        }
        for (buttons, high) in [(CGFloat(300), false), (560, true)] {
            let recorder = FrameRecorder()
            let bar = VStack(spacing: 0) {
                Spacer()
                BottomBar { BarLines("Nothing selected") } actions: {
                    Color.clear.frame(width: buttons, height: Metrics.control).recordFrame("buttons")
                }
            }
            let w = try await partWindow(bar, size: NSSize(width: 696, height: 400), recorder: recorder)
            defer { w.close() }
            let place = try #require(recorder.frames["buttons"]), all = try #require(recorder.frames["bottom-bar"])
            #expect(place.minX >= Metrics.pageEdge && place.maxX <= 696 - Metrics.pageEdge + 1)
            #expect((all.height > Metrics.bottomBar) == high, "\(buttons)")
        }
    }

    /// The search and the sort of the apps change nothing in the list of permissions, so they are not shown there.
    @Test func thePermissionsShowNoSearchOfTheApps() async throws {
        let e = ScreenEngine()
        e.script("scan", Recorded.appsScan())
        e.script("permissions", [.event(.permissions(Recorded.leftoverPermissionsList(.full)))])
        e.helloResult = HelloEvent(requestID: "h", protocolVersion: 1, version: "0.1.0", modules: Recorded.appsHello,
                                   capabilities: Recorded.uninstallCaps + [permissionsLeftoversCapability])
        let app = AppModel(client: e, now: { TestClock().date }, preferences: Preferences(store: MemoryPreferenceStore()), ownerCheck: UIOwnerCheck())
        await app.start()
        app.selectedModuleID = "applications"
        let m = try #require(app.selectedModule)
        await m.scan()
        m.openReview(group: "installed-apps")
        await app.permissions?.refresh()
        for filter in [AppFilter.all, .permissions] {
            m.appFilter = filter
            let recorder = FrameRecorder()
            let w = try await partWindow(AppsReviewView(model: m), size: NSSize(width: 760, height: 600), recorder: recorder)
            defer { w.close() }
            #expect((recorder.frames["apps-search"] != nil) == (filter == .all))
            #expect((recorder.frames["sort-by"] != nil) == (filter == .all))
        }
    }
}
