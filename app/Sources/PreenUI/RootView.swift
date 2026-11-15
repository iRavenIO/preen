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
                LaunchFailedView(message: message) { Task { await app.start() } }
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

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            brand
            VStack(alignment: .leading, spacing: 2) {
                ForEach(app.modules, id: \.id) { m in
                    SidebarRow(id: m.id, title: m.title, chosen: m.id == app.selectedModuleID) { app.selectedModuleID = m.id }
                }
                if app.hasMemory || app.hasStartup {
                    Text("System").font(Typo.section).textCase(.uppercase).tracking(0.7)
                        .foregroundStyle(Palette.tertiary)
                        .padding(.horizontal, Gap.m - 6).padding(.top, Gap.m).padding(.bottom, Gap.xs)
                        .accessibilityAddTraits(.isHeader)
                }
                if app.hasMemory {
                    SidebarRow(id: AppModel.memoryID, title: "Memory", chosen: app.memorySelected) {
                        app.selectedModuleID = AppModel.memoryID
                    }
                }
                if app.hasStartup {
                    SidebarRow(id: AppModel.startupID, title: StartupText.title, chosen: app.startupSelected) {
                        app.selectedModuleID = AppModel.startupID
                    }
                }
            }
            .padding(.horizontal, Gap.s + 2)
            .frame(maxHeight: .infinity, alignment: .top)
            if !app.engineVersion.isEmpty {
                Text("Engine \(app.engineVersion)").font(Typo.small).foregroundStyle(Palette.tertiary)
                    .padding(.horizontal, Gap.m).padding(.bottom, Gap.m)
            }
        }
        .frame(width: Metrics.sidebarWidth)
        .frame(maxHeight: .infinity, alignment: .top)
        .background {
            ZStack {
                if plain { Palette.sidebarFallback } else { Rectangle().fill(.ultraThinMaterial) }
                Color.black.opacity(plain ? 0 : 0.16)
            }
        }
        .overlay(alignment: .trailing) { Rectangle().fill(Palette.hairline).frame(width: 1) }
    }

    /// The app's mark and name. The traffic lights of the window sit above it.
    private var brand: some View {
        HStack(spacing: Gap.s + 2) {
            RoundedRectangle(cornerRadius: 8, style: .continuous).fill(Palette.accent)
                .overlay(RoundedRectangle(cornerRadius: 8, style: .continuous).strokeBorder(Palette.edge, lineWidth: 1))
                .overlay(Sparkle().fill(Palette.text).frame(width: 15, height: 15))
                .frame(width: 28, height: 28)
                .shadow(color: Palette.pink.opacity(0.35), radius: 6, y: 2)
                .accessibilityHidden(true)
            Text("Preen").font(.system(size: 20, weight: .bold, design: .rounded)).foregroundStyle(Palette.text)
            Spacer(minLength: 0)
        }
        .padding(.horizontal, Gap.m).padding(.top, Metrics.titleBar + Gap.xs).padding(.bottom, Gap.m)
        .background(alignment: .top) { DragStrip().frame(height: Metrics.titleBar + 40) }
    }
}

/// One choice of the sidebar: a module, or the Memory or Startup screen.
struct SidebarRow: View {
    let id: String
    let title: String
    let chosen: Bool
    let choose: () -> Void
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @Environment(\.isFocused) private var focused
    @State private var hover = false

    var body: some View {
        let shape = RoundedRectangle(cornerRadius: Radius.small - 2, style: .continuous)
        Button(action: choose) {
            HStack(spacing: Gap.s + 2) {
                Image(systemName: ModuleSymbol.sidebar(id)).font(.system(size: 14, weight: .medium))
                    .foregroundStyle(chosen ? Palette.text : Palette.lilac).frame(width: 20)
                    .accessibilityHidden(true)
                Text(title).font(.system(size: 14, weight: chosen ? .semibold : .medium))
                    .foregroundStyle(chosen ? Palette.text : Palette.secondary)
                    .lineLimit(1)
                Spacer(minLength: 0)
            }
            .padding(.horizontal, Gap.s + 2).padding(.vertical, Gap.s + 1)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background {
                ZStack {
                    shape.fill(Palette.accent).opacity(chosen ? 0.75 : 0)
                    shape.fill(Palette.chip).opacity(hover && !chosen ? 1 : 0)
                }
            }
            .overlay(shape.strokeBorder(chosen ? Color.white.opacity(0.22) : Color.clear, lineWidth: 1))
            .overlay(shape.strokeBorder(Palette.focus, lineWidth: 2).opacity(focused ? 1 : 0))
            // A plain button only takes clicks where something is drawn: without
            // this, a click past the end of the title (the row's centre for a
            // short title) fell through and the row never opened.
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .focusEffectDisabled()
        .onHover { hover = $0 }
        .animation(reduceMotion ? nil : .easeOut(duration: 0.14), value: hover)
        .animation(reduceMotion ? nil : .easeOut(duration: 0.2), value: chosen)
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
        if app.memorySelected, let memory = app.memory {
            MemoryView(model: memory)
        } else if app.startupSelected, let startup = app.startup {
            StartupView(model: startup)
        } else if let m = app.selectedModule {
            ModuleView(model: m).id(m.id)
        } else {
            Text("Choose a module.").foregroundStyle(Palette.secondary).frame(maxWidth: .infinity, maxHeight: .infinity)
        }
    }
}

struct LaunchingView: View {
    var body: some View {
        VStack(spacing: Gap.m) {
            Spinner()
            Text("Starting Preen").font(.system(size: 18, weight: .medium, design: .rounded))
                .foregroundStyle(Palette.text)
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
    }
}

struct LaunchFailedView: View {
    var message: String
    var retry: () -> Void
    var body: some View {
        VStack(spacing: Gap.l) {
            AlertMark()
            Text("Preen could not start").font(.system(size: 26, weight: .semibold, design: .rounded))
                .foregroundStyle(Palette.text)
            Text(message).font(.system(size: 15, design: .rounded)).foregroundStyle(Palette.secondary)
                .multilineTextAlignment(.center).frame(maxWidth: 480).textSelection(.enabled)
            Button("Try Again", action: retry).buttonStyle(PillButtonStyle())
        }
        .padding(Gap.xl)
        .frame(maxWidth: .infinity, maxHeight: .infinity)
    }
}

/// A round exclamation mark, drawn here.
struct AlertMark: View {
    var body: some View {
        ZStack {
            Circle().fill(Palette.warn.opacity(0.2))
            Circle().strokeBorder(Palette.warn, lineWidth: 2)
            Text("!").font(.system(size: 34, weight: .bold, design: .rounded)).foregroundStyle(Palette.warn)
        }
        .frame(width: 72, height: 72)
        .accessibilityHidden(true)
    }
}

/// Shown while a quit waits for a real run to finish its current item.
struct QuittingNotice: View {
    var body: some View {
        ZStack {
            Palette.scrim.contentShape(Rectangle()).onTapGesture {}
            VStack(spacing: Gap.m) {
                Spinner()
                Text("Finishing the current item").font(.system(size: 18, weight: .semibold, design: .rounded))
                    .foregroundStyle(Palette.text)
                Text("Preen quits as soon as the engine has stopped.").font(.system(size: 13))
                    .foregroundStyle(Palette.secondary)
            }
            .padding(Gap.l)
            .background(RoundedRectangle(cornerRadius: Radius.tile, style: .continuous).fill(Palette.sidebarFallback))
        }
    }
}
