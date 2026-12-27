import AppKit
import SwiftUI
import Testing
import PreenKit
@testable import PreenUI

/// The shared parts: their measures, their states, and one sheet that shows them all. Nothing is scanned or removed.
@Suite @MainActor
struct PartsTests {
    private static let repository = URL(fileURLWithPath: #filePath)
        .deletingLastPathComponent().deletingLastPathComponent().deletingLastPathComponent().deletingLastPathComponent()

    private func image(_ view: some View) throws -> CGImage {
        let r = ImageRenderer(content: view.environment(\.staticRender, true).environment(\.colorScheme, .light))
        r.scale = 1
        _ = r.cgImage
        return try #require(r.cgImage)
    }

    private func png(_ view: some View) throws -> Data {
        try #require(NSBitmapImageRep(cgImage: try image(view.padding(8).background(Color.white)))
            .representation(using: .png, properties: [:]))
    }

    /// A short list in a dialog takes its own height, not the most it may take: no hole stands above or below it.
    @Test func aShortListInADialogHasNoHole() async throws {
        let recorder = FrameRecorder()
        let list = VStack(spacing: 0) {
            Scroller { Color.clear.frame(height: 40).recordFrame("short-list") }.frame(maxHeight: 300).recordFrame("short-room")
            Spacer(minLength: 0)
        }
        .environment(\.inDialog, true)
        let w = try await partWindow(list, size: NSSize(width: 400, height: 500), recorder: recorder)
        defer { w.close() }
        #expect(recorder.frames["short-list"]?.height == 40)
        #expect(recorder.frames["short-room"]?.height == 40)
    }

    @Test func heightsAndCornersComeFromTheTokens() throws {
        let data = try Data(contentsOf: Self.repository.appendingPathComponent("design/iraven/tokens/tokens.json"))
        let tokens = try #require(JSONSerialization.jsonObject(with: data) as? [String: Any])
        let size = try #require(tokens["size"] as? [String: Any])
        let radius = try #require(tokens["radius"] as? [String: Any])
        func n(_ d: [String: Any], _ key: String) -> CGFloat { CGFloat((d[key] as? NSNumber)?.doubleValue ?? -1) }
        #expect(Metrics.control == n(size, "control"))
        #expect(Metrics.row == n(size, "row"))
        #expect(Metrics.rowTwo == n(size, "row-two"))
        #expect(Radius.status == n(radius, "radius-badge"))
        #expect(Radius.small == n(radius, "radius-row"))
        #expect(Radius.tile == n(radius, "radius-card"))
        #expect(Radius.dialog == n(radius, "radius-dialog"))

        for style in [true, false] {
            let large = Button("Clean") {}.buttonStyle(PillButtonStyle(prominent: style))
            #expect(CGFloat(try image(large).height) == Metrics.control)
        }
        #expect(CGFloat(try image(Button("Delete") {}.buttonStyle(WarningButtonStyle())).height) == Metrics.control)
        #expect(CGFloat(try image(Button("Reset") {}.buttonStyle(ChipButtonStyle())).height) == Metrics.control)
        #expect(CGFloat(try image(ChipChoice(title: "All", chosen: true) {}).height) == PartSize.small)
        #expect(CGFloat(try image(SearchField(prompt: "Search", text: .constant("")).frame(width: 200)).height) == Metrics.control)
        #expect(CGFloat(try image(ProgressBar(fraction: 0.5).frame(width: 100)).height) == PartSize.meter)
        #expect(CGFloat(try image(TickBox(state: .on)).width) == PartSize.tickTarget)
        // Fully round: the corner of a main button is bare.
        let button = try image(Button("Clean") {}.buttonStyle(PillButtonStyle()))
        let corner = try #require(NSBitmapImageRep(cgImage: button).colorAt(x: 1, y: 1))
        #expect(corner.alphaComponent == 0)
    }

    @Test func offFocusAndBusyAreDrawnDifferentlyFromRest() throws {
        func button(_ kind: Int, busy: Bool = false) -> some View {
            Button {} label: { BusyLabel(title: "Stop After This Item", busyTitle: "Stopping", busy: busy) }
                .buttonStyle(PillButtonStyle(prominent: kind == 0))
        }
        for kind in 0...1 {
            let rest = try png(button(kind))
            #expect(try png(button(kind).disabled(true)) != rest)
            #expect(try png(button(kind).environment(\.forceFocusRing, true)) != rest)
            #expect(try png(button(kind, busy: true)) != rest)
            #expect(try image(button(kind, busy: true)).width == image(button(kind)).width, "a busy button keeps its width")
        }
        let tick = try png(TickButton(state: .off, label: "Tick", value: "Off") {})
        #expect(try png(TickButton(state: .off, enabled: false, label: "Tick", value: "Off") {}) != tick)
        #expect(try png(TickButton(state: .off, label: "Tick", value: "Off") {}.environment(\.forceFocusRing, true)) != tick)
        #expect(try png(TickBox(state: .mixed)) != png(TickBox(state: .on)))
    }

    /// No button that removes for good is the answer to Return.
    @Test func aDangerousButtonHasNoReturnKey() throws {
        let folder = Self.repository.appendingPathComponent("app/Sources/PreenUI")
        var found = 0
        for file in try FileManager.default.contentsOfDirectory(at: folder, includingPropertiesForKeys: nil)
        where file.pathExtension == "swift" {
            let lines = try String(contentsOf: file, encoding: .utf8).components(separatedBy: "\n")
            for (i, line) in lines.enumerated() where line.contains(".buttonStyle(")
                && ["WarningButtonStyle", "DestructiveButtonStyle", "PermanentAwareStyle"].contains(where: line.contains) {
                found += 1
                // The modifiers of the same button: up to the next button.
                let chain = lines[i..<min(i + 8, lines.count)].prefix { !$0.contains("Button(") && !$0.contains("Button {") }
                #expect(!chain.contains { $0.contains(".defaultAction") || $0.contains("(.return") },
                        "\(file.lastPathComponent):\(i + 1)")
            }
        }
        #expect(found > 3)
    }

    @Test func aRowOpensOnAPressAnywhere() async throws {
        final class Count { var n = 0 }
        let count = Count()
        let recorder = FrameRecorder()
        let size = NSSize(width: 400, height: 80)
        let row = HStack {
            Text("Pixel Studio")
            Spacer()
            Image(systemName: "chevron.right").accessibilityHidden(true)
        }
        .padding(.horizontal, Gap.m).frame(width: size.width, height: Metrics.rowTwo).rowCard()
        .rowTap { count.n += 1 }
        .frame(width: size.width, height: size.height)
        .environment(\.clickCount, { 1 })
        .recordingStill(recorder)
        _ = NSApplication.shared
        let window = NSWindow(contentRect: NSRect(origin: NSPoint(x: -20_000, y: -20_000), size: size),
                              styleMask: [.borderless], backing: .buffered, defer: false)
        window.isReleasedWhenClosed = false
        window.contentView = NSHostingView(rootView: row)
        window.orderFrontRegardless()
        window.contentView?.layoutSubtreeIfNeeded()
        defer { window.close() }
        try await Task.sleep(for: .milliseconds(350))
        try await settle(window, recorder)
        // Its start, its middle, the empty room and its arrow.
        for (i, x) in [6.0, 120, 260, 392].enumerated() {
            try await Mouse.click(window, at: NSPoint(x: x, y: 40), recorder: recorder)
            try await Task.sleep(for: .milliseconds(120))
            #expect(count.n == i + 1, "a press at \(x)")
        }
    }

    /// The first and the last row follow the corners of the card, and no row in it has a ground of its own.
    @Test func theRowsOfAListStandInOneCard() throws {
        let card = ListCard([0, 1, 2], id: \.self) { _ in Color.clear.frame(height: Metrics.row).rowCard() }.frame(width: 200)
        let drawn = try image(card)
        #expect(drawn.height == Int(3 * Metrics.row), "the rows stand together")
        let bitmap = NSBitmapImageRep(cgImage: drawn)
        func alpha(_ x: Int, _ y: Int) throws -> CGFloat { try #require(bitmap.colorAt(x: x, y: y)).alphaComponent }
        for y in [0, drawn.height - 1] { for x in [0, 199] { #expect(try alpha(x, y) == 0, "round corner at \(x), \(y)") } }
        for y in [39, 40, 79, 80] { #expect(try alpha(1, y) == 1, "no gap and no corner between two rows, at \(y)") }
        func colour(_ y: Int) throws -> CGFloat { try #require(bitmap.colorAt(x: 100, y: y)?.usingColorSpace(.sRGB)).greenComponent }
        #expect(try colour(20) > 0.99, "a row is the card itself")
        #expect(try colour(39) < 0.95, "one hairline between two rows")
        #expect(try colour(40) > 0.99)
        // Inside another card the list has no ground.
        let bare = NSBitmapImageRep(cgImage: try image(ListCard([0, 1], id: \.self, bare: true) { _ in
            Color.clear.frame(height: Metrics.row).rowCard()
        }.frame(width: 200)))
        #expect(try #require(bare.colorAt(x: 100, y: 20)).alphaComponent == 0)
        #expect(!CardPlace(first: true, last: true).opened.last)
    }

    @Test func theSheetOfAllPartsIsDrawn() throws {
        try ScreenPictures.keep("parts", view: PartsSheet().environment(\.staticRender, true), scale: 1)
        #expect(try image(PartsSheet()).width == 1200)
    }
}

/// Every shared part in its states: rest, pointer over it, held down, focus by key, off and busy.
private struct PartsSheet: View {
    private let states = ["Rest", "Hover", "Pressed", "Focus", "Off"]

    private func inState(_ i: Int, @ViewBuilder _ part: (Bool) -> some View) -> some View {
        part(i != 4)
            .environment(\.forcedState, i == 1 ? .hover : i == 2 ? .pressed : nil)
            .environment(\.forceFocusRing, i == 3)
            .disabled(i == 4)
            .frame(width: 150, alignment: .leading)
    }

    private func line(_ name: String, @ViewBuilder _ part: @escaping (Bool) -> some View) -> some View {
        HStack(spacing: Gap.m) {
            Text(name).font(Typo.caption).foregroundStyle(Palette.secondary).frame(width: 110, alignment: .leading)
            ForEach(0..<states.count, id: \.self) { i in inState(i, part) }
        }
    }

    private var controls: some View {
        VStack(alignment: .leading, spacing: Gap.sm) {
            HStack(spacing: Gap.m) {
                Color.clear.frame(width: 110, height: 1)
                ForEach(states, id: \.self) { Text($0).font(Typo.captionStrong).frame(width: 150, alignment: .leading) }
            }
            line("Main") { _ in Button("Clean 5.83 GB") {}.buttonStyle(PillButtonStyle()) }
            line("Other") { _ in Button("Start Over") {}.buttonStyle(PillButtonStyle(prominent: false)) }
            line("Danger") { _ in Button("Delete 3 Items") {}.buttonStyle(WarningButtonStyle()) }
            line("Small") { _ in Button("Reset") {}.buttonStyle(ChipButtonStyle()) }
            line("Small danger") { _ in Button("Remove") {}.buttonStyle(DestructiveButtonStyle()) }
            line("Tabs") { _ in SegmentedGroup { ChipChoice(title: "All", chosen: true) {}; ChipChoice(title: "Old", chosen: false) {} } }
            line("Tick off") { on in TickButton(state: .off, enabled: on, label: "Off", value: "Off") {} }
            line("Tick on") { on in TickButton(state: .on, enabled: on, label: "On", value: "On") {} }
            line("Tick mixed") { on in TickButton(state: .mixed, enabled: on, label: "Mixed", value: "Mixed") {} }
            line("Switch") { enabled in
                HStack(spacing: Gap.s) {
                    Button {} label: { ToggleCapsule(on: true) }.buttonStyle(PressableStyle(ringed: true))
                    Button {} label: { ToggleCapsule(on: false) }.buttonStyle(PressableStyle(ringed: true))
                }
                .opacity(enabled ? 1 : PartSize.off)
            }
            line("Search") { _ in SearchField(prompt: "Search", text: .constant("")).frame(width: 140) }
            HStack(spacing: Gap.m) {
                Text("Busy, filled").font(Typo.caption).foregroundStyle(Palette.secondary).frame(width: 110, alignment: .leading)
                Button {} label: { BusyLabel(title: "Stop After This Item", busyTitle: "Stopping", busy: true) }
                    .buttonStyle(PillButtonStyle(prominent: false)).disabled(true)
                SearchField(prompt: "Search", text: .constant("pixel")).frame(width: 180)
                RadioMark(chosen: true)
                RadioMark(chosen: false)
                ProgressBar(fraction: 0.6).frame(width: 160)
                StatusChip(text: "Broken", symbol: "exclamationmark.triangle", tint: Palette.warn)
                StatusChip(text: "Blocked", symbol: "xmark.octagon", tint: Palette.bad)
                StatusChip(text: "On", symbol: "checkmark.circle", tint: Palette.good)
                SectionTitle(title: "Apps", count: 4)
            }
        }
    }

    private func row(_ forced: ForcedState?, _ lines: Int) -> some View {
        HStack(spacing: Gap.sm) {
            TickBox(state: .off)
            VStack(alignment: .leading, spacing: 0) {
                Text("Pixel Studio").font(Typo.rowTitle)
                if lines == 2 { Text("Last opened 1 week ago").font(Typo.caption).foregroundStyle(Palette.secondary) }
            }
            Spacer()
            Text("2.29 GB").font(Typo.figure)
            Image(systemName: "chevron.right").accessibilityHidden(true)
        }
        .padding(.horizontal, Gap.m)
        .frame(height: lines == 2 ? Metrics.rowTwo : Metrics.row)
        .rowCard()
        .environment(\.forcedState, forced)
    }

    private func message(_ kind: MessageView.Kind) -> some View {
        MessageView(context: {
            MessageView.Context(logPath: nil, engineStopped: false, canRestart: false, restart: {}, startOver: {}, scanAgain: {})
        }, kind: kind)
        .frame(width: 370, height: 480)
        .tile()
    }

    var body: some View {
        VStack(alignment: .leading, spacing: Gap.l) {
            controls
            ListCard([0, 1, 2], id: \.self) { i in row(i == 1 ? .hover : nil, i == 0 ? 1 : 2) }
            HStack(spacing: Gap.m) {
                message(.needsNewScan)
                message(.failed(message: "The scan did not finish. Nothing was removed.", tail: ["line"]))
                message(.interrupted(message: "The run stopped before the end. What is left was not touched.", tail: [],
                                     outcomes: [], dryRun: false))
            }
            VStack(spacing: Gap.s) {
                Banner(kind: .note, text: "A note is a quiet line.")
                Banner(kind: .warning, text: "A warning: 2 items were deleted and cannot be put back.")
                Banner(kind: .bad, text: "A failure that changed the Mac.")
            }
            HStack(alignment: .top, spacing: Gap.m) {
                VStack(spacing: Gap.s) {
                    ForEach(0..<2, id: \.self) { i in
                        Button {} label: { Text("Scan").font(Typo.scan).foregroundStyle(Palette.onAccent)
                            .frame(width: Metrics.scanButton, height: Metrics.scanButton) }
                            .buttonStyle(ScanButtonStyle()).padding(PartSize.ringOuter)
                            .environment(\.forceFocusRing, i == 1)
                    }
                }
                VStack(spacing: Gap.m) {
                    ScanPulse(symbol: "sparkles")
                    HStack(spacing: Gap.m) {
                        DoneMark(dryRun: false)
                        DoneMark(dryRun: false, wentWell: false)
                        DoneMark(dryRun: false, wentWell: false, quiet: true)
                        DoneMark(dryRun: true)
                    }
                    LoadingShape(rows: 3).frame(width: 370)
                }
                ZStack {
                    DialogOverlay(width: 420) {
                        VStack(alignment: .leading, spacing: Gap.m) {
                            Text("Clean 18.0 GB?").font(Typo.dialogTitle)
                            Text("7 items go to the Trash.").font(Typo.body).foregroundStyle(Palette.secondary)
                            HStack {
                                Button("Cancel") {}.buttonStyle(PillButtonStyle(prominent: false))
                                Spacer()
                                Button("Clean 18.0 GB") {}.buttonStyle(PillButtonStyle())
                            }
                        }
                    }
                }
                .frame(width: 520, height: 300)
                .clipped()
            }
        }
        .padding(Gap.l)
        .frame(width: 1200, alignment: .leading)
        .foregroundStyle(Palette.text)
        .background(Palette.base)
    }
}
