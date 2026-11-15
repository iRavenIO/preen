import AppKit
import SwiftUI
import PreenKit

/// The whole window: launching, a launch failure, or the sidebar and a module.
public struct RootView: View {
    let app: AppModel
    let autoStart: Bool
    let plainSidebar: Bool

    /// `autoStart` runs `AppModel.start()` when the view appears. `plainSidebar`
    /// swaps the translucent sidebar for a flat colour; image tests use it
    /// because materials do not render outside a window.
    public init(app: AppModel, autoStart: Bool = true, plainSidebar: Bool = false) {
        self.app = app; self.autoStart = autoStart; self.plainSidebar = plainSidebar
    }

    public var body: some View {
        ZStack {
            Backdrop()
            switch app.state {
            case .launching:
                LaunchingView()
            case .failed(let message):
                LaunchFailedView(message: message) { Task { await app.restartEngine() } }
            case .ready:
                if case .firstLaunch(let unreadable) = app.accessScreen {
                    FirstLaunchView(unreadable: unreadable, openSettings: FirstLaunchView.openSettings,
                                    skip: { app.continueWithoutAccess() })
                } else {
                    HStack(spacing: 0) {
                        Sidebar(app: app, plain: plainSidebar)
                            .disabled(app.anyBusy)
                        ModuleHost(app: app)
                    }
                }
                if app.quitting { QuittingNotice() }
            }
        }
        .frame(minWidth: Metrics.minWidth, minHeight: Metrics.minHeight)
        .preferredColorScheme(.dark)
        .environment(\.staticRender, plainSidebar)
        .task { if autoStart { await app.start() } }
        .onReceive(NotificationCenter.default.publisher(for: NSApplication.didBecomeActiveNotification)) { _ in
            if app.state == .ready { Task { await app.recheckAccess() } }
        }
    }
}

struct Sidebar: View {
    let app: AppModel
    var plain: Bool
    @Namespace private var selection

    /// What the sidebar can show: the modules of the engine, and Memory and
    /// Startup when the engine offers them.
    private var available: [String] {
        var ids = app.modules.map(\.id)
        // The Overview is the first row: only when the engine offers it.
        if app.hasOverview { ids.append(AppModel.overviewID) }
        if app.hasMemory { ids.append(AppModel.memoryID) }
        if app.hasStartup { ids.append(AppModel.startupID) }
        return ids
    }

    private func isChosen(_ id: String) -> Bool {
        switch id {
        case AppModel.overviewID where app.hasOverview: app.overviewSelected
        case AppModel.memoryID where app.hasMemory: app.memorySelected
        case AppModel.startupID where app.hasStartup: app.startupSelected
        default: id == app.selectedModuleID && !app.memorySelected && !app.startupSelected
        }
    }

    private func title(_ id: String) -> String {
        ModuleNames.name(for: id, fallback: app.modules.first { $0.id == id }?.title ?? id)
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            brand
            VStack(alignment: .leading, spacing: Gap.xxs) {
                ForEach(Array(ModuleNames.layout(available: available).enumerated()), id: \.offset) { index, section in
                    if let heading = section.title {
                        Text(heading).font(Typo.section).textCase(.uppercase).tracking(0.6)
                            .foregroundStyle(Palette.tertiary)
                            .padding(.horizontal, Gap.cozy).padding(.top, index == 0 ? Gap.xs : Gap.m).padding(.bottom, Gap.xs)
                            .accessibilityAddTraits(.isHeader)
                    } else if index > 0 {
                        Color.clear.frame(height: Gap.s)
                    }
                    ForEach(section.ids, id: \.self) { id in
                        SidebarRow(id: id, title: title(id), chosen: isChosen(id), selection: selection) {
                            app.selectedModuleID = id
                        }
                    }
                }
            }
            .motion(.snappy, value: app.selectedModuleID)
            .padding(.horizontal, Gap.s)
            .frame(maxHeight: .infinity, alignment: .top)
        }
        .frame(width: Metrics.sidebarWidth)
        .frame(maxHeight: .infinity, alignment: .top)
        .background {
            ZStack {
                if plain { Palette.sidebarFallback } else { Rectangle().fill(.ultraThinMaterial) }
                Color.black.opacity(plain ? 0 : 0.28)
            }
        }
        .overlay(alignment: .trailing) { Rectangle().fill(Palette.hairline).frame(width: 1) }
    }

    /// The app's mark and name. The traffic lights of the window sit above it.
    private var brand: some View {
        HStack(spacing: Gap.cozy) {
            BrandMark(side: 28, breathes: false)
            Text("Preen").font(Typo.brand).foregroundStyle(Palette.text)
            Spacer(minLength: 0)
        }
        .padding(.horizontal, Gap.m).padding(.top, Metrics.titleBar + Gap.xs).padding(.bottom, Gap.m)
        .background(alignment: .top) { DragStrip().frame(height: Metrics.titleBar + 40) }
    }
}

/// The app's mark: the accent tile with the sparkle. It breathes while the
/// app starts, and stands still otherwise, with Reduce Motion, and in pictures.
struct BrandMark: View {
    var side: CGFloat
    var breathes: Bool
    @Environment(\.staticRender) private var staticRender
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @State private var big = false

    var body: some View {
        let moves = breathes && !staticRender && !reduceMotion
        let corner = side * 0.29
        ZStack {
            if breathes {
                Circle().fill(RadialGradient(colors: [Palette.pink.opacity(0.35), .clear], center: .center,
                                             startRadius: 0, endRadius: side * 1.3))
                    .frame(width: side * 3, height: side * 3)
                    .opacity(moves ? (big ? 1 : 0.6) : 0.8)
            }
            RoundedRectangle(cornerRadius: corner, style: .continuous).fill(Palette.accent)
                .overlay(RoundedRectangle(cornerRadius: corner, style: .continuous).strokeBorder(Palette.edge, lineWidth: 1))
                .overlay(Sparkle().fill(Palette.text).frame(width: side * 0.54, height: side * 0.54))
                .frame(width: side, height: side)
                .shadow(color: Palette.pink.opacity(0.35), radius: side * 0.22, y: side * 0.07)
                .scaleEffect(moves && big ? 1.04 : 1)
        }
        .animation(moves ? Motion.breatheFast : nil, value: big)
        .onAppear { if moves { big = true } }
        .accessibilityHidden(true)
    }
}

/// One choice of the sidebar: a module, or the Memory or Startup screen. The
/// colour is in its tile; a chosen row is only a little lighter than the rest.
struct SidebarRow: View {
    let id: String
    let title: String
    let chosen: Bool
    var selection: Namespace.ID
    let choose: () -> Void
    @Environment(\.isFocused) private var focused
    @State private var hover = false

    var body: some View {
        let shape = RoundedRectangle(cornerRadius: Radius.small, style: .continuous)
        Button(action: choose) {
            HStack(spacing: Gap.cozy) {
                CategoryTile(CategorySymbol.module(id), size: TileSide.sidebar)
                Text(title).font(chosen ? Typo.sidebarChosen : Typo.sidebar)
                    .foregroundStyle(chosen ? Palette.text : Palette.secondary)
                    .lineLimit(1)
                Spacer(minLength: 0)
            }
            .padding(.horizontal, Gap.cozy)
            .frame(height: Metrics.sidebarRow)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background {
                ZStack {
                    shape.fill(Palette.sidebarHover).opacity(hover && !chosen ? 1 : 0)
                    if chosen {
                        shape.fill(Palette.selection)
                            .overlay(shape.strokeBorder(Palette.selectionStroke, lineWidth: 1))
                            .matchedGeometryEffect(id: "sidebar-selection", in: selection)
                    }
                }
            }
            .overlay(shape.strokeBorder(Palette.focus, lineWidth: 2).opacity(focused ? 1 : 0))
            // A plain button only takes clicks where something is drawn: without
            // this, a click past the end of the title (the row's centre for a
            // short title) fell through and the row never opened.
            .contentShape(Rectangle())
        }
        .buttonStyle(PressableStyle())
        .focusEffectDisabled()
        .onHover { hover = $0 }
        .motion(.hover, value: hover)
        .recordFrame("sidebar:\(id)")
        .accessibilityAddTraits(chosen ? .isSelected : [])
    }
}

struct ModuleHost: View {
    let app: AppModel
    var body: some View {
        VStack(spacing: 0) {
            // The window has no title bar: this strip moves it, and keeps the
            // content clear of the top edge.
            DragStrip().frame(height: Metrics.titleBar)
            content
        }
    }

    @ViewBuilder private var content: some View {
        if app.overviewSelected, let overview = app.overview {
            OverviewView(app: app, model: overview)
        } else if app.memorySelected, let memory = app.memory {
            MemoryView(model: memory)
        } else if app.startupSelected, let startup = app.startup {
            StartupView(model: startup, backToOverview: app.hasOverview ? { app.backToOverview() } : nil,
                        showInApps: app.modules.contains { $0.id == "applications" } ? { app.selectedModuleID = "applications" } : nil)
        } else if let m = app.selectedModule {
            ModuleView(model: m, backToOverview: app.hasOverview ? { app.backToOverview() } : nil).id(m.id)
        } else {
            Text("Choose a module.").foregroundStyle(Palette.secondary).frame(maxWidth: .infinity, maxHeight: .infinity)
        }
    }
}

struct LaunchingView: View {
    var body: some View {
        VStack(spacing: Gap.l) {
            BrandMark(side: 64, breathes: true).frame(width: 96, height: 96)
            Text("Starting Preen").font(Typo.heading).foregroundStyle(Palette.secondary)
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .accessibilityElement(children: .combine)
        .accessibilityLabel("Starting Preen")
    }
}

struct LaunchFailedView: View {
    var message: String
    var retry: () -> Void
    var body: some View {
        VStack(spacing: Gap.l) {
            CategoryTile(CategorySymbol.failed, size: TileSide.message)
            Text("Preen could not start").font(Typo.title).foregroundStyle(Palette.text)
            Text(message).font(Typo.lead).foregroundStyle(Palette.secondary)
                .multilineTextAlignment(.center).frame(maxWidth: 480).textSelection(.enabled)
            Button("Try Again", action: retry).buttonStyle(PillButtonStyle())
        }
        .padding(Gap.xl)
        .frame(maxWidth: .infinity, maxHeight: .infinity)
    }
}

/// Shown while a quit waits for a real run to finish its current item.
struct QuittingNotice: View {
    var body: some View {
        ZStack {
            Palette.scrim.contentShape(Rectangle()).onTapGesture {}
            VStack(spacing: Gap.m) {
                Spinner()
                Text("Finishing the current item").font(Typo.dialogTitle)
                    .foregroundStyle(Palette.text)
                Text("Preen quits after this item.").font(Typo.body)
                    .foregroundStyle(Palette.secondary)
            }
            .padding(Gap.l)
            .background(RoundedRectangle(cornerRadius: Radius.tile, style: .continuous).fill(Palette.surfaceDialog))
        }
    }
}
