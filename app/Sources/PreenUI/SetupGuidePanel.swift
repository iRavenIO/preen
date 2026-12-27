import AppKit
import SwiftUI
import PreenKit

/// What the floating guide shows: the brand mark, the page's title and its numbered lines, and a close button.
struct SetupGuidePanelView: View {
    let guide: SetupGuide
    var close: () -> Void

    var body: some View {
        HStack(alignment: .top, spacing: Gap.sm) {
            BrandMark(side: 28, breathes: false)
            VStack(alignment: .leading, spacing: Gap.xs) {
                Text(guide.title).font(Typo.rowTitle).foregroundStyle(Palette.text)
                    .accessibilityAddTraits(.isHeader)
                ForEach(Array(SetupText.numbered(guide.lines).enumerated()), id: \.offset) { _, line in
                    // The number stands alone, so that a second line begins under the words.
                    let parts = line.split(separator: " ", maxSplits: 1).map(String.init)
                    HStack(alignment: .firstTextBaseline, spacing: Gap.xs) {
                        Text(parts[0]).monospacedDigit()
                        Text(parts.count > 1 ? parts[1] : "").fixedSize(horizontal: false, vertical: true)
                    }
                    .font(Typo.caption).foregroundStyle(Palette.secondary)
                    .accessibilityElement(children: .combine)
                }
            }
            Spacer(minLength: 0)
            Button(action: close) {
                Image(systemName: "xmark").font(Typo.icon(.xs)).foregroundStyle(Palette.secondary)
                    .frame(width: TileSide.list, height: TileSide.list)
            }
            .buttonStyle(PressableStyle(ringed: true))
            .help("Close the guide")
            .accessibilityLabel("Close the guide")
        }
        .padding(Gap.m)
        .frame(width: SetupGuidePanelController.size.width, alignment: .leading)
        .frame(minHeight: SetupGuidePanelController.size.height, alignment: .top)
        .background(RoundedRectangle(cornerRadius: Radius.tile, style: .continuous).fill(Palette.surfaceDialog))
        .overlay(RoundedRectangle(cornerRadius: Radius.tile, style: .continuous).strokeBorder(Palette.hairline, lineWidth: 1))
    }
}

/// A panel that never takes the key and never activates Preen, so System Settings keeps every click.
private final class GuidePanel: NSPanel {
    override var canBecomeKey: Bool { false }
    override var canBecomeMain: Bool { false }
}

/// A small panel above other windows, at the lower right of the main screen, while the person works in System
/// Settings. It is shown by the setup after a button opened System Settings, and goes when the step is done, the
/// setup closes or the person closes it.
@MainActor
final class SetupGuidePanelController {
    static let shared = SetupGuidePanelController()
    static let size = CGSize(width: 320, height: 110)

    private var panel: NSPanel?
    private var shownGuide: SetupGuide?

    func show(guide: SetupGuide, close: @escaping () -> Void) {
        if shownGuide == guide, panel != nil { return }
        hide()
        let host = NSHostingView(rootView: SetupGuidePanelView(guide: guide, close: close))
        let fit = host.fittingSize
        let size = CGSize(width: Self.size.width, height: max(Self.size.height, fit.height))
        let p = GuidePanel(contentRect: CGRect(origin: .zero, size: size),
                           styleMask: [.borderless, .nonactivatingPanel], backing: .buffered, defer: false)
        p.contentView = host
        p.level = .floating
        p.isFloatingPanel = true
        p.becomesKeyOnlyIfNeeded = true
        p.hidesOnDeactivate = false
        p.isOpaque = false
        p.backgroundColor = .clear
        p.hasShadow = true
        p.isReleasedWhenClosed = false
        p.collectionBehavior = [.canJoinAllSpaces, .fullScreenAuxiliary]
        if let area = NSScreen.main?.visibleFrame {
            p.setFrameOrigin(CGPoint(x: area.maxX - size.width - 16, y: area.minY + 16))
        }
        // In front without becoming the key window or activating Preen.
        p.orderFrontRegardless()
        panel = p
        shownGuide = guide
    }

    func hide() {
        panel?.orderOut(nil)
        panel = nil
        shownGuide = nil
    }
}
