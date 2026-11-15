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
        VStack(alignment: .leading, spacing: Gap.s) {
            Text("Preen")
                .font(.system(size: 22, weight: .bold, design: .rounded))
                .foregroundStyle(Palette.text)
                .padding(.bottom, Gap.m)
            ForEach(app.modules, id: \.id) { m in
                SidebarRow(title: m.title, chosen: m.id == app.selectedModuleID) { app.selectedModuleID = m.id }
            }
            if app.hasMemory {
                SidebarRow(title: "Memory", chosen: app.memorySelected) { app.selectedModuleID = AppModel.memoryID }
            }
            if app.hasStartup {
                SidebarRow(title: StartupText.title, chosen: app.startupSelected) { app.selectedModuleID = AppModel.startupID }
            }
            Spacer()
            if !app.engineVersion.isEmpty {
                Text("Engine \(app.engineVersion)").font(.system(size: 11)).foregroundStyle(Palette.secondary)
            }
        }
        .padding(Gap.m)
        .frame(width: Metrics.sidebarWidth)
        .frame(maxHeight: .infinity, alignment: .top)
        .background { if plain { Palette.sidebarFallback } else { Rectangle().fill(.ultraThinMaterial) } }
    }
}

/// One choice of the sidebar: a module, or the Memory screen.
struct SidebarRow: View {
    let title: String
    let chosen: Bool
    let choose: () -> Void

    var body: some View {
        Button(action: choose) {
            Text(title)
                .font(.system(size: 15, weight: .medium, design: .rounded))
                .foregroundStyle(Palette.text)
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding(.horizontal, Gap.m).padding(.vertical, Gap.s + 2)
                .background(RoundedRectangle(cornerRadius: Radius.small, style: .continuous)
                    .fill(chosen ? Palette.chip : Color.clear))
                // A plain button only takes clicks where something is drawn: without
                // this, a click past the end of the title (the row's centre for a
                // short title) fell through and the row never opened.
                .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityAddTraits(chosen ? .isSelected : [])
    }
}

struct ModuleHost: View {
    let app: AppModel
    var body: some View {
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
