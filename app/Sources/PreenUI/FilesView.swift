import AppKit
import SwiftUI
import PreenKit

/// Shows the screen for the state of the Large Files module. It holds no
/// decisions: every choice is made by `FilesModel`. Files is Trash only, so
/// nothing here offers Delete Permanently.
struct FilesView: View {
    let model: FilesModel
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    private var phase: String {
        switch model.state {
        case .start: "start"
        case .scanning: "scanning"
        case .list, .confirm: "list"
        case .running: "running"
        case .done: "done"
        case .needsNewScan, .failed, .interrupted: "message"
        }
    }

    private var screenTransition: AnyTransition {
        reduceMotion ? .opacity : .opacity.combined(with: .scale(scale: Motion.screenScale))
    }

    private var confirming: Bool { if case .confirm = model.state { true } else { false } }

    var body: some View {
        ZStack {
            screen
                .id(phase)
                .transition(screenTransition)
                .disabled(confirming)
            if case .confirm(let plan) = model.state {
                FilesConfirmView(model: model, plan: plan)
                    .transition(.asymmetric(insertion: .identity, removal: .opacity))
            }
        }
        .animation(reduceMotion ? Motion.fade : Motion.screen, value: phase)
        .animation(reduceMotion ? Motion.fade : Motion.dialogOut, value: confirming)
        .frame(maxWidth: .infinity, maxHeight: .infinity)
    }

    private var messageContext: @MainActor () -> MessageView.Context {
        { [model] in
            MessageView.Context(logPath: model.logPath, engineStopped: model.engineStopped, canRestart: model.canRestart,
                                restart: { await model.restart() }, startOver: { model.startOver() },
                                scanAgain: { model.startOver(); await model.scan() })
        }
    }

    @ViewBuilder private var screen: some View {
        switch model.state {
        case .start:
            FilesStartView(model: model)
        case .scanning(let items, let bytes):
            FilesScanningView(model: model, items: items, bytes: bytes)
        case .list, .confirm:
            FilesListView(model: model)
        case .running(let done, let total, let current, let dryRun):
            FilesRunningView(model: model, done: done, total: total, current: current, dryRun: dryRun)
        case .done(let report):
            DoneView(report: report) { [model] in
                DoneContext(notice: model.notice, logPath: model.logPath, engineStopped: model.engineStopped,
                            canRestart: model.canRestart, restart: { await model.restart() },
                            scanAgain: { model.startOver(); await model.scan() }, done: { model.startOver() },
                            spaceNote: model.doneNote, showsDeleted: false)
            }
        case .needsNewScan:
            MessageView(context: messageContext, kind: .needsNewScan)
        case .failed(let message, let tail):
            MessageView(context: messageContext, kind: .failed(message: message, tail: tail))
        case .interrupted(let message, let tail, let outcomes, let dryRun):
            MessageView(context: messageContext, kind: .interrupted(message: message, tail: tail, outcomes: outcomes, dryRun: dryRun))
        }
    }
}

// MARK: Start

/// The folder, the least size and how long a file has not been opened. The
/// person picks the folder; Preen suggests a few, and the engine still checks it.
struct FilesStartView: View {
    let model: FilesModel

    private var shownFolder: String? {
        guard let f = model.folder else { return nil }
        return FilesText.homePath(f, home: model.home, limit: 70)
    }

    var body: some View {
        Scroller(centered: true) {
            VStack(spacing: Gap.m) {
                ModuleArt(moduleID: model.id).scaleEffect(0.6).frame(width: 156, height: 120)
                VStack(spacing: Gap.s) {
                    Text(ModuleNames.name(for: model.id, fallback: model.title)).font(Typo.display).foregroundStyle(Palette.text)
                    Text(model.summary).font(Typo.lead).foregroundStyle(Palette.secondary)
                        .multilineTextAlignment(.center).frame(maxWidth: 480)
                }
                if let m = model.startMessage {
                    VStack(spacing: Gap.s) {
                        Banner(kind: .note, text: m).recordFrame("files-start-message")
                        if model.startNeedsAccess {
                            Button(FilesText.allowAccess) { FirstLaunchView.openSettings() }.buttonStyle(ChipButtonStyle())
                                .recordFrame("files-start-allow-access")
                        }
                    }
                    .frame(maxWidth: 600)
                }
                settings
                Button { Task { await model.scan() } } label: {
                    Text("Scan").font(Typo.scan).foregroundStyle(Palette.onAccent)
                        .frame(width: Metrics.scanButton, height: Metrics.scanButton)
                }
                .buttonStyle(ScanButtonStyle())
                .disabled(!model.canScan)
                .keyboardShortcut(.defaultAction)
                .accessibilityLabel("Scan")
                .recordFrame("files-scan")
                if model.folder == nil {
                    Text(FilesText.scanNeedsFolder).font(Typo.caption).foregroundStyle(Palette.secondary)
                }
                if model.showsDryRunSwitch { FilesDryRunSwitch(model: model) }
            }
            .padding(Gap.l)
            .frame(maxWidth: .infinity)
        }
    }

    private var settings: some View {
        VStack(alignment: .leading, spacing: Gap.m) {
            VStack(alignment: .leading, spacing: Gap.s) {
                SectionTitle(title: "Folder")
                HStack(spacing: Gap.s) {
                    Image(systemName: "folder.fill").font(Typo.icon(.l, .regular)).foregroundStyle(Palette.lilac)
                        .accessibilityHidden(true)
                    Text(shownFolder ?? FilesText.noFolder).font(shownFolder == nil ? Typo.body : Typo.pathLarge)
                        .foregroundStyle(shownFolder == nil ? Palette.secondary : Palette.text)
                        .lineLimit(1).truncationMode(.middle)
                        .recordFrame("files-folder")
                    Spacer(minLength: Gap.s)
                    Button(model.folder == nil ? FilesText.chooseFolder : FilesText.changeFolder) { FilesFolderPicker.choose(model) }
                        .buttonStyle(ChipButtonStyle())
                        .recordFrame("files-choose-folder")
                }
                HStack(spacing: Gap.s) {
                    Text("Quick choice").font(Typo.caption).foregroundStyle(Palette.tertiary)
                    SegmentedGroup {
                        ForEach(model.quickFolders, id: \.path) { q in
                            ChipChoice(title: q.name, chosen: model.folder == q.path) { model.chooseFolder(q.path) }
                                .recordFrame("files-quick:\(q.name)")
                        }
                    }
                    .fixedSize()
                }
            }
            choice(title: "Larger than") {
                ForEach(FilesText.SizeFloor.allCases) { f in
                    ChipChoice(title: f.title, chosen: model.sizeFloor == f) { model.setSizeFloor(f) }
                        .recordFrame("files-size:\(f.title)")
                }
            }
            choice(title: "Not opened for") {
                ForEach(FilesText.AgeChoice.allCases) { a in
                    ChipChoice(title: a.title, chosen: model.age == a) { model.setAge(a) }
                        .recordFrame("files-age:\(a.title)")
                }
            }
        }
        .padding(Gap.m)
        .frame(maxWidth: 600, alignment: .leading)
        .tile()
        .accessibilityElement(children: .contain)
    }

    private func choice<C: View>(title: String, @ViewBuilder _ content: () -> C) -> some View {
        HStack(spacing: Gap.m) {
            Text(title).font(Typo.bodyMedium).foregroundStyle(Palette.text).frame(width: 100, alignment: .leading)
            SegmentedGroup { content() }.fixedSize()
            Spacer(minLength: 0)
        }
    }
}

/// The folder choice of the Large Files start screen: the system's Open panel,
/// one folder, no files. It only reads the path the person picks; the engine
/// decides whether the folder is acceptable.
enum FilesFolderPicker {
    @MainActor static func choose(_ model: FilesModel) {
        let panel = NSOpenPanel()
        panel.canChooseFiles = false
        panel.canChooseDirectories = true
        panel.allowsMultipleSelection = false
        panel.canCreateDirectories = false
        panel.resolvesAliases = false
        panel.prompt = "Choose"
        panel.message = "Choose a folder to look in for large and old files."
        panel.directoryURL = URL(fileURLWithPath: model.home, isDirectory: true)
        guard panel.runModal() == .OK, let url = panel.url else { return }
        model.chooseFolder(url.standardizedFileURL.path)
    }
}

/// The Dry Run switch of the Large Files start screen. Developer mode only.
struct FilesDryRunSwitch: View {
    let model: FilesModel
    var body: some View {
        let on = model.dryRun
        Button { model.dryRun.toggle() } label: {
            HStack(spacing: Gap.s) {
                ToggleCapsule(on: on)
                Text("Dry Run").font(Typo.buttonSmall).foregroundStyle(Palette.text)
            }
            .contentShape(Rectangle())
        }
        .buttonStyle(PressableStyle())
        .disabled(!model.canChangeDryRun)
        .opacity(model.canChangeDryRun ? 1 : 0.45)
        .accessibilityLabel("Dry Run")
        .accessibilityValue(on ? "On" : "Off")
        .help("A dry run shows what would be moved and moves nothing.")
        .recordFrame("files-dry-run")
    }
}

// MARK: Scanning and running

struct FilesScanningView: View {
    let model: FilesModel
    let items: Int
    let bytes: Int64
    var body: some View {
        VStack(spacing: Gap.m) {
            Spacer(minLength: 0)
            ScanPulse(symbol: ModuleSymbol.art(model.id).main)
            Text("Scanning").font(Typo.title).foregroundStyle(Palette.text)
            if let f = model.folder {
                Text(FilesText.homePath(f, home: model.home, limit: 80)).font(Typo.path).foregroundStyle(Palette.secondary)
                    .lineLimit(1).truncationMode(.middle).frame(maxWidth: 520)
            }
            VStack(spacing: Gap.xs) {
                if items == 0 {
                    LookingFigure()
                } else {
                    SizeFigure(bytes: bytes, style: .hero)
                    Text(Format.count(items, "file found", "files found"))
                        .font(Typo.lead).foregroundStyle(Palette.secondary).monospacedDigit()
                        .contentTransition(.numericText(value: Double(items)))
                        .motion(.roll, value: items)
                }
            }
            .frame(minHeight: 96)
            if let read = model.dupRead {
                Text(FilesText.comparingLine(read: read, left: model.dupLeft)).font(Typo.body).foregroundStyle(Palette.secondary)
                    .monospacedDigit().lineLimit(1)
                    .recordFrame("files-dup-reading")
            }
            if let count = model.sizeCount {
                Text(FilesText.measuringLine(items: count, bytes: model.sizeBytes ?? 0)).font(Typo.body).foregroundStyle(Palette.secondary)
                    .monospacedDigit().lineLimit(1)
                    .recordFrame("files-size-measuring")
            }
            if model.scanLooksStalled {
                VStack(spacing: Gap.s) {
                    Banner(kind: .note, text: OverviewText.stalled)
                    Button("Allow Access") { FirstLaunchView.openSettings() }.buttonStyle(ChipButtonStyle())
                        .recordFrame("files-allow-access")
                }
                .frame(maxWidth: 480)
            }
            StopButton(title: "Stop", stopping: model.isStopping) { Task { await model.cancel() } }
                .padding(.top, Gap.xs)
                .recordFrame("files-scan-stop")
            Spacer(minLength: 0)
        }
        .padding(Gap.xl)
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .scrolling()
        .task {
            while !Task.isCancelled {
                model.refreshStall()
                try? await Task.sleep(for: .seconds(1))
            }
        }
    }
}

struct FilesRunningView: View {
    let model: FilesModel
    let done: Int
    let total: Int
    let current: String
    let dryRun: Bool
    var body: some View {
        let preparing = model.isPreparingPlan
        VStack(spacing: Gap.l) {
            Spacer(minLength: 0)
            ScanPulse(symbol: dryRun ? "doc.text.magnifyingglass" : ModuleSymbol.art(model.id).main)
                .scaleEffect(0.8).frame(width: 200, height: 200)
            Text(preparing ? "Preparing the plan\u{2026}" : (dryRun ? "Dry run in progress" : "Moving to the Trash")).font(Typo.title)
                .foregroundStyle(Palette.text)
            if dryRun && !preparing {
                Text("Nothing is being moved.").font(Typo.lead).foregroundStyle(Palette.secondary)
            }
            if preparing {
                Text("Preen checks each file before it moves anything.").font(Typo.lead).foregroundStyle(Palette.secondary)
                    .multilineTextAlignment(.center).frame(maxWidth: 480).fixedSize(horizontal: false, vertical: true)
            } else {
                VStack(spacing: Gap.s) {
                    ProgressBar(fraction: total == 0 ? 0 : Double(done) / Double(total)).frame(maxWidth: 480)
                    Text("\(done.formatted()) of \(total.formatted())").font(Typo.lead).foregroundStyle(Palette.text).monospacedDigit()
                    Text(current.isEmpty ? " " : DisplayText.path(current)).font(Typo.path)
                        .foregroundStyle(Palette.secondary).lineLimit(1).truncationMode(.middle).frame(maxWidth: 600)
                }
                .accessibilityElement(children: .combine)
                .accessibilityLabel("\(done) of \(total) done")
            }
            StopButton(title: preparing ? "Stop" : "Stop After This Item", stopping: model.isStopping, escapeStops: false) {
                Task { await model.cancel() }
            }
            .recordFrame("files-run-stop")
            Spacer(minLength: 0)
        }
        .padding(Gap.xl)
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .scrolling()
        .testMark("run-phase", preparing ? "preparing" : "running")
    }
}
