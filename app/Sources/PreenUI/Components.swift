import SwiftUI
import PreenKit

/// The window's background: dark, with the icon's purple to pink gradient.
struct Backdrop: View {
    var body: some View {
        ZStack {
            Palette.base
            Palette.accent.opacity(0.42)
            RadialGradient(colors: [Palette.pink.opacity(0.25), .clear], center: .bottomTrailing,
                           startRadius: 20, endRadius: 520)
        }
        .ignoresSafeArea()
    }
}

struct TileBackground: ViewModifier {
    func body(content: Content) -> some View {
        content
            .background(RoundedRectangle(cornerRadius: Radius.tile, style: .continuous).fill(Palette.tile))
            .overlay(RoundedRectangle(cornerRadius: Radius.tile, style: .continuous)
                .strokeBorder(Palette.tileStroke, lineWidth: 1))
    }
}

extension View {
    func tile() -> some View { modifier(TileBackground()) }
}

/// The one prominent action: a pill with the gradient.
struct PillButtonStyle: ButtonStyle {
    @Environment(\.isEnabled) private var enabled
    var prominent = true
    func makeBody(configuration: Configuration) -> some View {
        configuration.label
            .font(.system(size: 16, weight: .semibold, design: .rounded))
            .foregroundStyle(Palette.text.opacity(enabled ? 1 : 0.4))
            .padding(.horizontal, Gap.l).padding(.vertical, Gap.s + 4)
            .background(Capsule().fill(prominent && enabled ? AnyShapeStyle(Palette.accent) : AnyShapeStyle(Palette.chip)))
            .overlay(Capsule().strokeBorder(Palette.tileStroke, lineWidth: 1))
            .contentShape(Capsule())
            .opacity(configuration.isPressed ? 0.8 : 1)
    }
}

/// A quiet text-and-border button for secondary actions.
struct ChipButtonStyle: ButtonStyle {
    @Environment(\.isEnabled) private var enabled
    func makeBody(configuration: Configuration) -> some View {
        configuration.label
            .font(.system(size: 13, weight: .medium, design: .rounded))
            .foregroundStyle(Palette.text.opacity(enabled ? 1 : 0.35))
            .padding(.horizontal, Gap.m).padding(.vertical, Gap.s - 1)
            .background(Capsule().fill(Palette.chip))
            .contentShape(Capsule())
            .opacity(configuration.isPressed ? 0.75 : 1)
    }
}

/// A tick drawn for this app: empty, ticked or mixed.
struct TickBox: View {
    /// The side of the square that takes a click.
    static let target: CGFloat = 28
    var state: TickState
    var enabled = true
    var body: some View {
        ZStack {
            Circle().fill(state == .off ? Color.clear : Palette.purple)
            Circle().strokeBorder(state == .off ? Palette.secondary : Palette.pink, lineWidth: 1.5)
            if state == .on { Image(systemName: "checkmark").font(.system(size: 11, weight: .bold)) }
            if state == .mixed { Image(systemName: "minus").font(.system(size: 11, weight: .bold)) }
        }
        .frame(width: 22, height: 22)
        .foregroundStyle(Palette.text)
        .opacity(enabled ? 1 : 0.35)
        // The drawing is 22 points; the target is 28 and all of it takes the
        // click, also inside the empty ring of an unticked box. A plain button
        // hits only where its label draws, so this must say so.
        .frame(width: TickBox.target, height: TickBox.target)
        .contentShape(Rectangle())
        .accessibilityHidden(true)
    }
}

/// The dry-run switch, drawn here so it looks the same everywhere.
struct DryRunSwitch: View {
    let model: ModuleModel
    var body: some View {
        let on = model.dryRun
        Button {
            model.dryRun.toggle()
        } label: {
            HStack(spacing: Gap.s) {
                ZStack(alignment: on ? .trailing : .leading) {
                    Capsule().fill(on ? AnyShapeStyle(Palette.accent) : AnyShapeStyle(Palette.chip))
                    Circle().fill(Palette.text).padding(2)
                }
                .frame(width: 38, height: 22)
                Text("Dry run").font(.system(size: 13, weight: .medium, design: .rounded))
                    .foregroundStyle(Palette.text)
            }
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .disabled(!model.canChangeDryRun)
        .opacity(model.canChangeDryRun ? 1 : 0.45)
        .accessibilityLabel("Dry run")
        .accessibilityValue(on ? "On" : "Off")
        .help("A dry run shows what would be removed and removes nothing.")
    }
}

struct Banner: View {
    enum Kind { case info, warning, bad }
    var kind: Kind
    var text: String
    var body: some View {
        let colour: Color = switch kind { case .info: Palette.good; case .warning: Palette.warn; case .bad: Palette.bad }
        HStack(alignment: .top, spacing: Gap.s) {
            Circle().fill(colour).frame(width: 8, height: 8).padding(.top, 5)
            Text(text).font(.system(size: 14, design: .rounded)).foregroundStyle(Palette.text)
                .fixedSize(horizontal: false, vertical: true)
            Spacer(minLength: 0)
        }
        .padding(Gap.m)
        .background(RoundedRectangle(cornerRadius: Radius.small, style: .continuous).fill(colour.opacity(0.16)))
        .overlay(RoundedRectangle(cornerRadius: Radius.small, style: .continuous)
            .strokeBorder(colour.opacity(0.5), lineWidth: 1))
    }
}

/// The module picture, drawn from shapes: a stack of cards and a sparkle.
struct Illustration: View {
    var body: some View {
        ZStack {
            Circle().fill(RadialGradient(colors: [Palette.pink.opacity(0.45), .clear],
                                         center: .center, startRadius: 4, endRadius: 110))
            ForEach(0..<3, id: \.self) { i in
                RoundedRectangle(cornerRadius: 14, style: .continuous)
                    .fill(Palette.accent.opacity(0.35 + 0.25 * Double(i)))
                    .overlay(RoundedRectangle(cornerRadius: 14, style: .continuous)
                        .strokeBorder(Palette.text.opacity(0.35), lineWidth: 1))
                    .frame(width: 104, height: 128)
                    .rotationEffect(.degrees(Double(i - 1) * 11))
                    .offset(x: CGFloat(i - 1) * 14, y: CGFloat(1 - i) * 3)
            }
            Sparkle().fill(Palette.text).frame(width: 46, height: 46).offset(x: 62, y: -52)
            Sparkle().fill(Palette.text.opacity(0.8)).frame(width: 22, height: 22).offset(x: -70, y: 40)
        }
        .frame(width: 240, height: 200)
        .accessibilityHidden(true)
    }
}

/// A four-pointed star.
struct Sparkle: Shape {
    func path(in r: CGRect) -> Path {
        var p = Path()
        let c = CGPoint(x: r.midX, y: r.midY)
        let o = min(r.width, r.height) / 2
        let i = o * 0.22
        for k in 0..<8 {
            let a = Double(k) * .pi / 4 - .pi / 2
            let rad = k % 2 == 0 ? o : i
            let pt = CGPoint(x: c.x + CGFloat(cos(a)) * rad, y: c.y + CGFloat(sin(a)) * rad)
            if k == 0 { p.move(to: pt) } else { p.addLine(to: pt) }
        }
        p.closeSubpath()
        return p
    }
}

/// A slim progress bar.
struct ProgressBar: View {
    var fraction: Double
    var body: some View {
        GeometryReader { g in
            ZStack(alignment: .leading) {
                Capsule().fill(Palette.chip)
                Capsule().fill(Palette.accent).frame(width: max(8, g.size.width * min(1, max(0, fraction))))
            }
        }
        .frame(height: 10)
    }
}

/// A turning arc for work of unknown length.
struct Spinner: View {
    @State private var turn = false
    @Environment(\.staticRender) private var staticRender
    var body: some View {
        Circle().trim(from: 0.05, to: 0.7)
            .stroke(Palette.accent, style: StrokeStyle(lineWidth: 5, lineCap: .round))
            .frame(width: 44, height: 44)
            .rotationEffect(.degrees(turn && !staticRender ? 360 : 0))
            .animation(staticRender ? nil : .linear(duration: 1).repeatForever(autoreverses: false), value: turn)
            .onAppear { if !staticRender { turn = true } }
            .accessibilityLabel("Working")
    }
}

/// A block of monospaced lines, for log tails.
struct LogLines: View {
    var lines: [String]
    var body: some View {
        VStack(alignment: .leading, spacing: 2) {
            ForEach(Array(lines.enumerated()), id: \.offset) { _, l in
                Text(l).font(.system(size: 11, design: .monospaced)).foregroundStyle(Palette.secondary)
                    .lineLimit(2).textSelection(.enabled)
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(Gap.m)
        .background(RoundedRectangle(cornerRadius: Radius.small, style: .continuous).fill(Color.black.opacity(0.3)))
    }
}

private struct StaticRenderKey: EnvironmentKey { static let defaultValue = false }

extension EnvironmentValues {
    /// True only when a test renders a screen to an image: ScrollView and
    /// TextField draw nothing there, so the views use plain stand-ins.
    var staticRender: Bool {
        get { self[StaticRenderKey.self] }
        set { self[StaticRenderKey.self] = newValue }
    }
}

private struct RenderNowKey: EnvironmentKey { static let defaultValue: Date? = nil }

extension EnvironmentValues {
    /// A fixed "now" for relative dates. Only tests set it, so pictures repeat.
    var renderNow: Date? {
        get { self[RenderNowKey.self] }
        set { self[RenderNowKey.self] = newValue }
    }
}

private struct StaticFullHeightKey: EnvironmentKey { static let defaultValue = false }

extension EnvironmentValues {
    /// With `staticRender`: show the whole content instead of clipping it.
    var staticFullHeight: Bool {
        get { self[StaticFullHeightKey.self] }
        set { self[StaticFullHeightKey.self] = newValue }
    }
}

/// A ScrollView that becomes a clipped, top-aligned stack for image tests.
struct Scroller<Content: View>: View {
    @Environment(\.staticRender) private var staticRender
    @Environment(\.staticFullHeight) private var fullHeight
    @ViewBuilder var content: Content
    var body: some View {
        if staticRender && fullHeight {
            VStack(spacing: 0) { content }.frame(maxWidth: .infinity)
        } else if staticRender {
            Color.clear.frame(maxWidth: .infinity, maxHeight: .infinity)
                .overlay(alignment: .top) { content.fixedSize(horizontal: false, vertical: true) }
                .clipped()
        } else {
            ScrollView { content }
        }
    }
}

/// A test hook: it tells a test where a control is on screen, so a click test
/// aims at the control and not at a guess. The app sets no recorder, and the
/// modifier then adds nothing at all.
final class FrameRecorder: @unchecked Sendable {
    /// Frames by name, in the window's space with the origin at the top left.
    var frames: [String: CGRect] = [:]
}

private struct FrameRecorderKey: EnvironmentKey { static let defaultValue: FrameRecorder? = nil }

extension EnvironmentValues {
    var frameRecorder: FrameRecorder? {
        get { self[FrameRecorderKey.self] }
        set { self[FrameRecorderKey.self] = newValue }
    }
}

private struct RecordFrame: ViewModifier {
    @Environment(\.frameRecorder) private var recorder
    let name: String
    func body(content: Content) -> some View {
        if let recorder {
            content.background {
                GeometryReader { g in
                    Color.clear.onChange(of: g.frame(in: .global), initial: true) { _, f in recorder.frames[name] = f }
                }
            }
        } else {
            content
        }
    }
}

extension View {
    func recordFrame(_ name: String) -> some View { modifier(RecordFrame(name: name)) }
}
