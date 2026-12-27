import SwiftUI
import PreenKit

/// A size shown as large digits and a smaller grey unit ("13.4" and "GB").
/// The digits roll when the value changes, unless Reduce Motion is on.
struct SizeFigure: View {
    enum Style { case hero, tile, row }
    let bytes: Int64
    var style: Style = .hero
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    private var digitFont: Font {
        switch style { case .hero: Typo.hero; case .tile: Typo.tileFigure; case .row: Typo.rowFigure }
    }
    private var unitFont: Font {
        switch style { case .hero: Typo.heroUnit; case .tile: Typo.tileUnit; case .row: Typo.rowFigure }
    }

    var body: some View {
        let p = Format.sizeParts(bytes)
        HStack(alignment: .firstTextBaseline, spacing: style == .row ? Gap.xxs : Gap.tight) {
            // The row figure is in the system font, which keeps one width per digit. The brand's font does not.
            Text(p.digits).font(style == .row ? digitFont.monospacedDigit() : digitFont).foregroundStyle(Palette.text)
                .contentTransition(.numericText(value: Double(bytes)))
            if !p.unit.isEmpty {
                Text(p.unit).font(unitFont).foregroundStyle(Palette.secondary)
            }
        }
        .lineLimit(1)
        .motion(.roll, value: bytes)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(Format.size(bytes))
    }
}

/// A figure that counts up to its value: `numericText` rolls digits but does
/// not count, so the value itself is animated.
struct CountingSize: View, @preconcurrency Animatable {
    var bytes: Double
    var style: SizeFigure.Style = .hero
    var animatableData: Double {
        get { bytes }
        set { bytes = newValue }
    }
    var body: some View {
        SizeFigure(bytes: Int64(max(0, bytes)), style: style)
            .transaction { $0.animation = nil }
    }
}

/// The main size of a screen (Results, Done): large digits that count up from
/// nothing when the screen appears, and roll when the value changes. With
/// Reduce Motion, and in pictures, it shows the value at once.
struct HeroSize: View {
    let bytes: Int64
    @Environment(\.staticRender) private var staticRender
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @State private var shown: Double?

    var body: some View {
        let moves = !staticRender && !reduceMotion
        let value = shown ?? (moves ? 0 : Double(bytes))
        CountingSize(bytes: value)
            .accessibilityElement(children: .ignore)
            .accessibilityLabel(Format.size(bytes))
            .onAppear {
                guard moves else { shown = Double(bytes); return }
                withAnimation(Motion.countUpCurve) { shown = Double(bytes) }
            }
            .onChange(of: bytes) { _, new in
                withAnimation(moves ? Motion.snappy : nil) { shown = Double(new) }
            }
    }
}

/// What a scan shows before it has found anything: "Looking" and three dots
/// that light one after another, instead of "0 bytes".
struct LookingFigure: View {
    @Environment(\.staticRender) private var staticRender
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    var body: some View {
        let moves = !staticRender && !reduceMotion
        HStack(alignment: .firstTextBaseline, spacing: 0) {
            Text("Looking").font(Typo.heroUnit).foregroundStyle(Palette.secondary)
            if moves {
                Dots().padding(.leading, Gap.xxs)
            } else {
                Text("...").font(Typo.heroUnit).foregroundStyle(Palette.secondary)
            }
        }
        .accessibilityElement(children: .ignore)
        .accessibilityLabel("Looking for items")
    }

    private struct Dots: View {
        var body: some View {
            PhaseAnimator([0, 1, 2, 3]) { phase in
                HStack(spacing: 0) {
                    ForEach(0..<3, id: \.self) { i in
                        Text(".").font(Typo.heroUnit).foregroundStyle(Palette.secondary).opacity(phase > i ? 1 : 0.2)
                    }
                }
            } animation: { _ in Motion.dot }
        }
    }
}
