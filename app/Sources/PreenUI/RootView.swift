import AppKit
import SwiftUI
import PreenKit

/// The whole window: launching, a launch failure, or the sidebar and a module.
public struct RootView: View {
    let app: AppModel
    let autoStart: Bool
    let staticRender: Bool
    @Environment(\.windowWidth) private var fixedWidth
    @State private var scrimShown = false

    /// `autoStart` runs `AppModel.start()` when the view appears. `staticRender`
    /// swaps the translucent sidebar for a flat colour; image tests use it
    /// because materials do not render outside a window.
    public init(app: AppModel, autoStart: Bool = true, staticRender: Bool = false) {
        self.app = app; self.autoStart = autoStart; self.staticRender = staticRender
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
                Group {
                if app.setupShown {
                    SetupView(app: app)
                } else if case .firstLaunch(let unreadable) = app.accessScreen {
                    FirstLaunchView(unreadable: unreadable, openSettings: FirstLaunchView.openSettings,
                                    skip: { app.continueWithoutAccess() })
                } else {
                    Group {
                        if let fixedWidth {
                            columns(rail: fixedWidth < Metrics.railBelow)
                        } else {
                            GeometryReader { g in columns(rail: g.size.width < Metrics.railBelow) }
                        }
                    }
                    .environment(\.findCount, app.findCount)
                }
                }
                // Under Help or the notice of a quit, no key and no reader reaches the page.
                .disabled(app.helpShown || app.quitting)
                if app.helpShown { HelpView { app.helpShown = false }.disabled(app.quitting) }
                if app.quitting { QuittingNotice() }
            }
        }
        .frame(minWidth: Metrics.minWidth, minHeight: Metrics.minHeight)
        // The window has no title bar of its own to see: the content begins at its top edge, not 28 below it.
        .ignoresSafeArea(.container, edges: .top)
        .environment(\.staticRender, staticRender)
        .task { if autoStart { await app.start() } }
        .onReceive(NotificationCenter.default.publisher(for: NSApplication.didBecomeActiveNotification)) { _ in
            if app.state == .ready { Task { await app.recheckAccess() } }
        }
    }

    /// The sidebar and the page. The page keeps its place in both forms, so it keeps its state.
    private func columns(rail: Bool) -> some View {
        HStack(spacing: 0) {
            // Blocked, never silent: each row is dimmed and says why.
            Sidebar(app: app, rail: rail, underScrim: scrimShown)
                .disabled(!app.canSwitchScreen)
            ModuleHost(app: app)
        }
        .onPreferenceChange(ScrimShownKey.self) { scrimShown = $0 }
    }
}

private struct WindowWidthKey: EnvironmentKey { static let defaultValue: CGFloat? = nil }

extension EnvironmentValues {
    /// A test hook: the window's width for a picture of the whole content, where there is no height to measure in.
    var windowWidth: CGFloat? {
        get { self[WindowWidthKey.self] }
        set { self[WindowWidthKey.self] = newValue }
    }
}

struct Sidebar: View {
    let app: AppModel
    /// True in a narrow window: icons only, each name as a help tag and as the label.
    var rail = false
    /// A dialog is open: its scrim dims the sidebar with the rest of the window, so the places do not dim themselves.
    var underScrim = false
    @Environment(ServerModel.self) private var server: ServerModel?
    @Environment(OwnerLockModel.self) private var lock: OwnerLockModel?
    @Namespace private var selection

    private func isChosen(_ id: String) -> Bool {
        switch id {
        case AppModel.overviewID where app.hasOverview: app.overviewSelected
        case AppModel.memoryID where app.hasMemory: app.memorySelected
        case AppModel.startupID where app.hasStartup: app.startupSelected
        case AppModel.maintenanceID where app.hasMaintenance: app.maintenanceSelected
        case updatesPageID where app.hasUpdates: app.updatesSelected
        case AppModel.protectionID where app.hasProtection: app.protectionSelected
        case AppModel.networkID where app.hasNetwork: app.networkSelected
        case AppModel.firewallID where app.hasFirewall: app.firewallSelected
        case AppModel.filesID where app.hasFiles: app.filesSelected
        case AppModel.agentsID where app.hasAgentsSection: app.agentsSelected
        default: id == app.selectedModuleID && !app.memorySelected && !app.startupSelected && !app.protectionSelected
            && !app.networkSelected && !app.firewallSelected && !app.maintenanceSelected && !app.updatesSelected && !app.agentsSelected
        }
    }

    private func title(_ id: String) -> String {
        ModuleNames.name(for: id, fallback: app.modules.first { $0.id == id }?.title ?? id)
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            brand
            // A low window scrolls the places; the name stays.
            Scroller {
                VStack(alignment: .leading, spacing: 0) {
                    ForEach(Array(ModuleNames.layout(available: app.sidebarOrder).enumerated()), id: \.offset) { index, section in
                        if let heading = section.title {
                            sectionName(heading, first: index == 0)
                        } else if index > 0 {
                            Color.clear.frame(height: Gap.s)
                        }
                        ForEach(section.ids, id: \.self) { id in
                            SidebarRow(id: id, title: title(id), chosen: isChosen(id), selection: selection, rail: rail,
                                       blockedReason: app.switchBlockedReason, scanning: app.screenIsScanning(id),
                                       count: id == updatesPageID ? app.updates?.newerCount : nil, dims: !underScrim) {
                                app.chooseScreen(id)
                            }
                        }
                    }
                }
                .motion(.snappy, value: app.selectedModuleID)
                .padding(.horizontal, Gap.s).padding(.bottom, Gap.s)
            }
            if let lock {
                OwnerLockRow(lock: lock, selection: selection, rail: rail, dims: !underScrim)
            }
            if let server {
                AccountRow(server: server, selection: selection, rail: rail, dims: !underScrim)
            }
        }
        .frame(width: rail ? Metrics.railWidth : Metrics.sidebarWidth)
        .frame(maxHeight: .infinity, alignment: .top)
        .background(Palette.side)
        .overlay(alignment: .trailing) { Rectangle().fill(Palette.hairline).frame(width: 1) }
    }

    /// The name of a section; in the rail a thin line that is still read by its name.
    @ViewBuilder private func sectionName(_ heading: String, first: Bool) -> some View {
        if rail {
            Rectangle().fill(Palette.hairline).frame(height: 1)
                .padding(.horizontal, Gap.sm).padding(.vertical, Gap.xs)
                .accessibilityElement()
                .accessibilityLabel(heading)
                .accessibilityAddTraits(.isHeader)
        } else {
            Text(heading).font(Typo.section)
                .foregroundStyle(Palette.tertiary)
                .padding(.horizontal, Gap.cozy).padding(.top, Gap.s)
                .frame(height: Metrics.sidebarSection)
                .accessibilityAddTraits(.isHeader)
        }
    }

    /// The app's mark and name. The traffic lights of the window sit above it. The rail has the mark alone.
    private var brand: some View {
        HStack(spacing: Gap.cozy) {
            BrandMark(side: Metrics.brand, breathes: false)
            if !rail {
                Text("Preen").font(Typo.brand).foregroundStyle(Palette.text)
                Spacer(minLength: 0)
            }
        }
        .frame(maxWidth: .infinity).frame(height: Metrics.brand)
        .padding(.horizontal, rail ? 0 : Gap.m).recordFrame("brand")
        .padding(.top, Metrics.brandTop).padding(.bottom, Gap.s)
        .background(alignment: .top) { DragStrip() }
        .accessibilityElement(children: .ignore)
        .accessibilityLabel("Preen")
    }
}

/// The app's mark: the raven of the Dock icon, mirrored, without its tile. It breathes while the app starts, and stands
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
            BrandRaven(glyph: PreenGlyph(fitted: true, weight: side < 48 ? 1.2 : 1.0))
                .frame(width: side, height: side)
                .scaleEffect(moves && big ? 1.04 : 1)
        }
        .animation(moves ? Motion.breatheFast : nil, value: big)
        .onAppear { if moves { big = true } }
        .accessibilityHidden(true)
    }
}

/// The account at the foot of the sidebar: always there, so that a person finds where to sign in. It opens the window for signing in.
struct AccountRow: View {
    static let id = "account"
    let server: ServerModel
    var selection: Namespace.ID
    var rail = false
    var dims = true

    /// The person's address when signed in, "Sign in" when that is possible now, else "Account".
    static func title(_ server: ServerModel) -> String {
        if let user = server.account?.user { return user.email.isEmpty ? DataPageText.account : user.email }
        if case .ready = server.status, server.account != nil { return AccountViewText.signIn }
        return DataPageText.account
    }

    var body: some View {
        VStack(spacing: 0) {
            Rectangle().fill(Palette.hairline).frame(height: 1)
            SidebarRow(id: Self.id, title: Self.title(server), chosen: false, selection: selection, rail: rail, dims: dims) {
                server.showsAccount = true
            }
            .padding(.horizontal, Gap.s).padding(.vertical, Gap.xs)
        }
    }
}

/// One choice of the sidebar: a module, or the Memory or Startup screen. A line
/// icon and the name; the chosen one has the ground `chosen` and its icon alone `mark`.
/// While switching is blocked the row is dimmed and says why.
struct SidebarRow: View {
    let id: String
    let title: String
    let chosen: Bool
    var selection: Namespace.ID
    var rail = false
    /// Why switching is blocked, or nil.
    var blockedReason: String? = nil
    /// True while the row's screen scans: a small spinner at the right edge says so.
    var scanning: Bool = false
    /// How many newer versions the last check found; nil before one.
    var count: Int? = nil
    var dims = true
    let choose: () -> Void

    var body: some View {
        Button(action: choose) {
            HStack(spacing: Gap.cozy) {
                CategoryTile(CategorySymbol.module(id), size: TileSide.sidebar, tone: chosen ? Palette.mark : Palette.tertiary, centred: true)
                    // In the rail the count and the spinner stand beside the icon, not on it.
                    .overlay(alignment: .topLeading) { if rail { countMark.fixedSize().offset(x: TileSide.sidebar - 1, y: -Gap.xs) } }
                    .overlay(alignment: .bottomTrailing) { if rail { scanMark.scaleEffect(0.7).offset(x: Gap.m, y: Gap.xs) } }
                if !rail {
                    Text(title).font(chosen ? Typo.sidebarChosen : Typo.sidebar)
                        .foregroundStyle(chosen ? Palette.text : Palette.secondary)
                        .lineLimit(1)
                    Spacer(minLength: 0)
                    countMark
                    scanMark
                }
            }
            .padding(.horizontal, rail ? 0 : Gap.cozy)
            .frame(height: Metrics.sidebarRow)
            .frame(maxWidth: .infinity, alignment: rail ? .center : .leading)
        }
        .buttonStyle(SidebarRowStyle(id: id, chosen: chosen, dims: dims, selection: selection))
        .focusEffectDisabled()
        .help(blockedReason ?? (rail ? title : ""))
        .recordFrame("sidebar:\(id)")
        .accessibilityAddTraits(chosen ? .isSelected : [])
        .accessibilityLabel(scanning ? OverviewText.scanningRow(title)
            : (count ?? 0) > 0 ? "\(title), \(UpdatesText.updates(count ?? 0))" : title)
        .accessibilityHint(blockedReason ?? "")
    }

    @ViewBuilder private var countMark: some View {
        if let count, count > 0 {
            Text("\(count)").font(Typo.small).monospacedDigit().foregroundStyle(Palette.secondary)
                .testMark("sidebar-count:\(id)", "\(count)")
        }
    }

    @ViewBuilder private var scanMark: some View {
        if scanning {
            ProgressView().controlSize(.small)
                .accessibilityHidden(true)
                .testMark("sidebar-scanning:\(id)", "shown")
        }
    }
}

/// The look of a sidebar row: the hover, the chosen fill, the press and the
/// keyboard focus ring, drawn here where the button's focus is known. A blocked
/// (disabled) row is dimmed and has no hover.
struct SidebarRowStyle: ButtonStyle {
    let id: String
    let chosen: Bool
    var dims = true
    var selection: Namespace.ID
    func makeBody(configuration: Configuration) -> some View {
        SidebarRowBody(configuration: configuration, id: id, chosen: chosen, dims: dims, selection: selection)
    }
}

private struct SidebarRowBody: View {
    let configuration: ButtonStyleConfiguration
    let id: String
    let chosen: Bool
    let dims: Bool
    var selection: Namespace.ID
    @Environment(\.isFocused) private var focused
    @Environment(\.isEnabled) private var enabled
    @Environment(\.forceFocusRing) private var forced
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @State private var hover = false

    var body: some View {
        let shape = Capsule()
        let pressed = configuration.isPressed
        let ring = (focused || forced) && enabled
        configuration.label
            .background {
                ZStack {
                    shape.fill(Palette.chip).opacity(hover && enabled && !chosen ? 1 : 0)
                    if chosen {
                        shape.fill(Palette.chosen)
                            .matchedGeometryEffect(id: "sidebar-selection", in: selection)
                    }
                }
            }
            .overlay(shape.strokeBorder(Palette.focus, lineWidth: 2).opacity(ring ? 1 : 0))
            // A plain button only takes clicks where something is drawn: without
            // this, a click past the end of the title fell through.
            .contentShape(Rectangle())
            .opacity(enabled || !dims ? 1 : 0.45)
            .scaleEffect(pressed && !reduceMotion ? Motion.pressScale : 1)
            .onHover { hover = $0 }
            .motion(.hover, value: hover)
            .motion(.press, value: pressed)
            .testMark("sidebar-dim:\(id)", enabled ? "clear" : "dimmed")
            .testMark("ring:sidebar:\(id)", ring ? "shown" : "hidden")
    }
}

struct ModuleHost: View {
    @Environment(ServerModel.self) private var server: ServerModel?
    let app: AppModel
    var body: some View {
        content
            .padding(.top, Metrics.pageStrip)
            // The window has no title bar: this strip over the empty top of the page moves it.
            .overlay(alignment: .top) { DragStrip().frame(height: Metrics.titleBar) }
    }

    private func page(_ maintenance: MaintenanceModel) -> some View {
        var openMemory: (@MainActor () -> Void)?
        if app.hasMemory { openMemory = { _ = app.chooseScreen(AppModel.memoryID) } }
        return MaintenanceView(model: maintenance, openMemory: openMemory).id(ObjectIdentifier(maintenance))
    }

    @ViewBuilder private var content: some View {
        if app.overviewSelected, let overview = app.overview {
            OverviewView(app: app, model: overview)
        } else if app.memorySelected, let memory = app.memory {
            MemoryView(model: memory)
        } else if app.startupSelected, let startup = app.startup {
            StartupView(model: startup, backToOverview: app.hasOverview ? { app.backToOverview() } : nil,
                        showInApps: app.modules.contains { $0.id == "applications" } ? { app.showApplicationsFromStartup() } : nil)
        } else if app.maintenanceSelected, let maintenance = app.maintenance {
            page(maintenance)
        } else if app.updatesSelected, let server {
            UpdatesPage(apps: app.updates, server: server, auto: app.autoUpdates, own: app.selfUpdate)
        } else if app.updatesSelected, let updates = app.updates {
            UpdatesView(model: updates, auto: app.autoUpdates, own: app.selfUpdate).id(ObjectIdentifier(updates))
        } else if app.protectionSelected, let protection = app.protection {
            ProtectionView(model: protection, backToOverview: app.hasOverview ? { app.backToOverview() } : nil,
                           found: app.monitorFound)
        } else if app.agentsSelected {
            AgentsScreen(app: app)
        } else if app.networkSelected, let network = app.network {
            NetworkView(model: network, firewall: app.firewall, app: app)
        } else if app.firewallSelected, let firewall = app.firewall {
            FirewallView(model: firewall, network: app.network, helper: app.helper, developer: app.preferences.developerMode)
        } else if app.filesSelected, let files = app.files {
            FilesView(model: files)
        } else if let m = app.selectedModule {
            ModuleView(model: m, backToOverview: app.hasOverview ? { app.backToOverview() } : nil, app: app).id(m.id)
        } else {
            Text("Choose a module.").foregroundStyle(Palette.secondary).frame(maxWidth: .infinity, maxHeight: .infinity)
        }
    }
}

struct LaunchingView: View {
    var body: some View {
        VStack(spacing: Gap.l) {
            BrandMark(side: 64, breathes: true).frame(width: 96, height: 96)
            Text("Starting Preen").font(Typo.dialogTitle).foregroundStyle(Palette.text)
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
                .multilineTextAlignment(.center).frame(maxWidth: Metrics.readable).textSelection(.enabled)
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
            .modifier(DialogCard(width: 360))
        }
    }
}
