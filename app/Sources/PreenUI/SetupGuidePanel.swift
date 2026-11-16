import AppKit
import SwiftUI
import PreenKit

/// What the floating guide shows: the brand mark, the step's title and its numbered lines, and a close button.
struct SetupGuidePanelView: View {
    let step: SetupStep
    var close: () -> Void

    var body: some View {
        HStack(alignment: .top, spacing: Gap.sm) {
            BrandMark(side: 28, breathes: false)
            VStack(alignment: .leading, spacing: Gap.xs) {
                Text(SetupText.floatingTitle(step)).font(Typo.rowTitle).foregroundStyle(Palette.text)
                ForEach(Array(SetupText.floatingLines(step).enumerated()), id: \.offset) { _, line in
                    Text(line).font(Typo.caption).foregroundStyle(Palette.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                }
            }
            Spacer(minLength: 0)
            Button(action: close) {
                Image(systemName: "xmark").font(Typo.icon(.xs, .bold)).foregroundStyle(Palette.tertiary)
                    .frame(width: 20, height: 20).contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .accessibilityLabel("Close the guide")
        }
        .padding(Gap.sm)
        .frame(width: SetupGuidePanelController.size.width, alignment: .leading)
        .frame(minHeight: SetupGuidePanelController.size.height, alignment: .top)
        .background(RoundedRectangle(cornerRadius: Radius.tile, style: .continuous).fill(Palette.surfaceDialog))
        .overlay(RoundedRectangle(cornerRadius: Radius.tile, style: .continuous).strokeBorder(Palette.edge, lineWidth: 1))
        .preferredColorScheme(.dark)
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
    private var shownStep: SetupStep?

    func show(step: SetupStep, close: @escaping () -> Void) {
        if shownStep == step, panel != nil { return }
        hide()
        let host = NSHostingView(rootView: SetupGuidePanelView(step: step, close: close))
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
        shownStep = step
    }

    func hide() {
        panel?.orderOut(nil)
        panel = nil
        shownStep = nil
    }
}
