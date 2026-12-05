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
                if app.setupShown {
                    SetupView(app: app)
                } else if case .firstLaunch(let unreadable) = app.accessScreen {
                    FirstLaunchView(unreadable: unreadable, openSettings: FirstLaunchView.openSettings,
                                    skip: { app.continueWithoutAccess() })
                } else {
                    HStack(spacing: 0) {
                        // Blocked, never silent: each row is dimmed and says why.
                        Sidebar(app: app, plain: plainSidebar)
                            .disabled(!app.canSwitchScreen)
                        ModuleHost(app: app)
                    }
                    .environment(\.findCount, app.findCount)
                }
                if app.helpShown { HelpView { app.helpShown = false } }
                if app.quitting { QuittingNotice() }
            }
        }
        .frame(minWidth: Metrics.minWidth, minHeight: Metrics.minHeight)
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

    private func isChosen(_ id: String) -> Bool {
        switch id {
        case AppModel.overviewID where app.hasOverview: app.overviewSelected
        case AppModel.memoryID where app.hasMemory: app.memorySelected
        case AppModel.startupID where app.hasStartup: app.startupSelected
        case AppModel.protectionID where app.hasProtection: app.protectionSelected
        case AppModel.networkID where app.hasNetwork: app.networkSelected
        case AppModel.firewallID where app.hasFirewall: app.firewallSelected
        case AppModel.filesID where app.hasFiles: app.filesSelected
        default: id == app.selectedModuleID && !app.memorySelected && !app.startupSelected && !app.protectionSelected
            && !app.networkSelected && !app.firewallSelected
        }
    }

    private func title(_ id: String) -> String {
        ModuleNames.name(for: id, fallback: app.modules.first { $0.id == id }?.title ?? id)
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            brand
            VStack(alignment: .leading, spacing: Gap.xxs) {
                ForEach(Array(ModuleNames.layout(available: app.sidebarOrder).enumerated()), id: \.offset) { index, section in
                    if let heading = section.title {
                        Text(heading).font(Typo.section).textCase(.uppercase).tracking(0.6)
                            .foregroundStyle(Palette.tertiary)
                            .padding(.horizontal, Gap.cozy).padding(.top, index == 0 ? Gap.xs : Gap.m).padding(.bottom, Gap.xs)
                            .accessibilityAddTraits(.isHeader)
                    } else if index > 0 {
                        Color.clear.frame(height: Gap.s)
                    }
                    ForEach(section.ids, id: \.self) { id in
                        SidebarRow(id: id, title: title(id), chosen: isChosen(id), selection: selection,
                                   blockedReason: app.switchBlockedReason, scanning: app.screenIsScanning(id),
                                   subItem: ModuleNames.isSubItem(id, in: section)) {
                            app.chooseScreen(id)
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
                if !plain { Palette.sidebarTint }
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

/// The app's mark: the raven of the Dock icon, mirrored, without its tile. Its
/// line runs from violet to cyan. It breathes while the app starts, and stands
/// still otherwise, with Reduce Motion, and in pictures.
struct BrandMark: View {
    var side: CGFloat
    var breathes: Bool
    @Environment(\.staticRender) private var staticRender
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @State private var big = false

    var body: some View {
        let moves = breathes && !staticRender && !reduceMotion
        ZStack {
            if breathes {
                Circle().fill(RadialGradient(colors: [Palette.ravenViolet.opacity(0.35), .clear], center: .center,
                                             startRadius: 0, endRadius: side * 1.3))
                    .frame(width: side * 3, height: side * 3)
                    .opacity(moves ? (big ? 1 : 0.6) : 0.8)
            }
            BrandRaven(glyph: PreenGlyph(fitted: true, weight: side < 48 ? 1.2 : 1.0))
                .frame(width: side, height: side)
                .shadow(color: Palette.ravenViolet.opacity(0.25), radius: side * 0.18, y: side * 0.04)
                .scaleEffect(moves && big ? 1.04 : 1)
        }
        .animation(moves ? Motion.breatheFast : nil, value: big)
        .onAppear { if moves { big = true } }
        .accessibilityHidden(true)
    }
}

/// One choice of the sidebar: a module, or the Memory or Startup screen. The
/// colour is in its tile; a chosen row is only a little lighter than the rest.
/// While switching is blocked the row is dimmed and says why.
struct SidebarRow: View {
    let id: String
    let title: String
    let chosen: Bool
    var selection: Namespace.ID
    /// Why switching is blocked, or nil.
    var blockedReason: String? = nil
    /// True while the row's screen scans: a small spinner at the right edge says so.
    var scanning: Bool = false
    /// True for a row drawn under another one (the Firewall under Protection): it is indented.
    var subItem: Bool = false
    let choose: () -> Void

    /// How far a sub-item is indented.
    static let subIndent: CGFloat = 20

    var body: some View {
        Button(action: choose) {
            HStack(spacing: Gap.cozy) {
                CategoryTile(CategorySymbol.module(id), size: TileSide.sidebar)
                Text(title).font(chosen ? Typo.sidebarChosen : Typo.sidebar)
                    .foregroundStyle(chosen ? Palette.text : Palette.secondary)
                    .lineLimit(1)
                Spacer(minLength: 0)
                if scanning {
                    ProgressView().controlSize(.small)
                        .accessibilityHidden(true)
                        .testMark("sidebar-scanning:\(id)", "shown")
                }
            }
            .padding(.horizontal, Gap.cozy)
            .frame(height: Metrics.sidebarRow)
            .frame(maxWidth: .infinity, alignment: .leading)
        }
        .buttonStyle(SidebarRowStyle(id: id, chosen: chosen, selection: selection))
        .focusEffectDisabled()
        .padding(.leading, subItem ? Self.subIndent : 0)
        .testMark("sidebar-sub:\(id)", subItem ? "indented" : "level")
        .help(blockedReason ?? "")
        .recordFrame("sidebar:\(id)")
        .accessibilityAddTraits(chosen ? .isSelected : [])
        .accessibilityLabel(scanning ? OverviewText.scanningRow(title) : title)
        .accessibilityHint(blockedReason ?? "")
    }
}

/// The look of a sidebar row: the hover, the chosen fill, the press and the
/// keyboard focus ring, drawn here where the button's focus is known. A blocked
/// (disabled) row is dimmed and has no hover.
struct SidebarRowStyle: ButtonStyle {
    let id: String
    let chosen: Bool
    var selection: Namespace.ID
    func makeBody(configuration: Configuration) -> some View {
        SidebarRowBody(configuration: configuration, id: id, chosen: chosen, selection: selection)
    }
}

private struct SidebarRowBody: View {
    let configuration: ButtonStyleConfiguration
    let id: String
    let chosen: Bool
    var selection: Namespace.ID
    @Environment(\.isFocused) private var focused
    @Environment(\.isEnabled) private var enabled
    @Environment(\.forceFocusRing) private var forced
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @State private var hover = false

    var body: some View {
        let shape = RoundedRectangle(cornerRadius: Radius.small, style: .continuous)
        let pressed = configuration.isPressed
        let ring = (focused || forced) && enabled
        configuration.label
            .background {
                ZStack {
                    shape.fill(Palette.sidebarHover).opacity(hover && enabled && !chosen ? 1 : 0)
                    if chosen {
                        shape.fill(Palette.selection)
                            .overlay(shape.strokeBorder(Palette.selectionStroke, lineWidth: 1))
                            .matchedGeometryEffect(id: "sidebar-selection", in: selection)
                    }
                }
            }
            .overlay(shape.strokeBorder(Palette.focus, lineWidth: 2).opacity(ring ? 1 : 0))
            // A plain button only takes clicks where something is drawn: without
            // this, a click past the end of the title fell through.
            .contentShape(Rectangle())
            .opacity(enabled ? 1 : 0.45)
            .scaleEffect(pressed && !reduceMotion ? Motion.pressScale : 1)
            .onHover { hover = $0 }
            .motion(.hover, value: hover)
            .motion(.press, value: pressed)
            .testMark("sidebar-dim:\(id)", enabled ? "clear" : "dimmed")
            .testMark("ring:sidebar:\(id)", ring ? "shown" : "hidden")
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
        } else if app.protectionSelected, let protection = app.protection {
            ProtectionView(model: protection, backToOverview: app.hasOverview ? { app.backToOverview() } : nil,
                           firewall: app.firewall, openFirewall: app.hasFirewall ? { _ = app.selectFirewall() } : nil)
        } else if app.networkSelected, let network = app.network {
            NetworkView(model: network, firewall: app.firewall)
        } else if app.firewallSelected, let firewall = app.firewall {
            FirewallView(model: firewall, network: app.network)
        } else if app.filesSelected, let files = app.files {
            FilesView(model: files)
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
                .keyboardShortcut(.defaultAction)
                .recordFrame("launch-try-again")
        }
        .padding(Gap.xl)
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .scrolling()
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
