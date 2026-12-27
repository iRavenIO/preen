import AppKit
import SwiftUI
import PreenKit

/// The check of AI agent files, the page Files and Access of the Agents section. It draws what `AgentsModel` says and decides nothing.
struct AgentsView: View {
    let model: AgentsModel
    var reveal: (String) -> Void = { FinderReveal.show(path: $0) }
    var pickFolder: @MainActor () -> String? = AgentsFolderPicker.choose
    var armAfter: TimeInterval = ModuleModel.armAfter
    /// The choice of the pages stands above this one and keeps the room at the top of the window.
    var underTabs = false
    @Environment(\.pageTop) private var pageTop

    private var question: AgentsMovePrompt? {
        if case .asking(let p) = model.move { p } else { nil }
    }

    var body: some View {
        ZStack {
            VStack(spacing: 0) {
                Scroller {
                    LazyVStack(alignment: .leading, spacing: Gap.sm) {
                        header
                        content
                    }
                    .padding(.horizontal, Metrics.pageEdge).padding(.top, underTabs ? Gap.l : pageTop).padding(.bottom, Gap.l)
                }
                if model.phase == .idle {
                    BottomBar(first: "") { scanButton(AgentsText.scan, prominent: true) }
                }
            }
            .disabled(question != nil)
            if let p = question {
                AgentsMoveDialog(model: model, prompt: p, armAfter: armAfter)
            }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
    }

    // MARK: Header

    private var header: some View {
        VStack(alignment: .leading, spacing: Gap.s) {
            PageHead(title: AgentsText.title, lead: AgentsText.lead) {
                if model.showsDryRunSwitch { drySwitch }
                if model.phase == .results, offersAsk { askButton }
                if model.phase == .results { scanButton(AgentsText.scanAgain, prominent: false) }
            }
            .testMark("agents-title", AgentsText.title)
            if model.phase != .results, let at = model.finishedAt {
                Text(AgentsText.lastScan(at: at)).font(Typo.caption).foregroundStyle(Palette.secondary)
            }
        }
    }

    private var drySwitch: some View {
        let on = model.dryRun
        return Button { model.dryRun.toggle() } label: {
            HStack(spacing: Gap.s) {
                ToggleCapsule(on: on)
                Text("Dry Run").font(Typo.buttonSmall).foregroundStyle(Palette.text)
            }
            .contentShape(Rectangle())
        }
        .buttonStyle(PressableStyle(ringed: true))
        .accessibilityLabel("Dry Run")
        .accessibilityValue(on ? "On" : "Off")
        .recordFrame("agents-dry")
    }

    private func scanButton(_ title: String, prominent: Bool) -> some View {
        Button { Task { await model.scan() } } label: { Text(title) }
            .buttonStyle(PillButtonStyle(prominent: prominent))
            .recordFrame("agents-scan")
    }

    // MARK: States

    @ViewBuilder private var content: some View {
        switch model.phase {
        case .idle:
            projects
        case .scanning:
            HStack(spacing: Gap.sm) {
                AgentSmallSpinner()
                line(AgentsText.scanning, mark: "agents-scanning")
                Spacer(minLength: Gap.s)
                Button(AgentsText.stop) { Task { await model.stop() } }
                    .buttonStyle(PillButtonStyle(prominent: false))
                    .disabled(model.isStopping)
                    .recordFrame("agents-stop")
            }
        case .rulesMissing:
            // Another scan cannot help, so none is offered.
            EmptyState(symbol: "doc.text.magnifyingglass", title: AgentsText.rulesMissing, detail: AgentsText.rulesMissingMore,
                       mark: "agents-rules-missing")
        case .failed(let message):
            EmptyState(symbol: "exclamationmark.triangle", title: message, button: AgentsText.scanAgain, mark: "agents-failed") {
                Task { await model.scan() }
            }
        case .results:
            results
        }
    }

    private func line(_ text: String, mark: String) -> some View {
        Text(verbatim: text).font(Typo.body).foregroundStyle(Palette.secondary)
            .fixedSize(horizontal: false, vertical: true)
            .testMark(mark, text)
    }

    // MARK: Results

    private var summary: [String] {
        guard let c = model.counts else { return [] }
        var out: [String] = []
        if model.toLookAt > 0 { out.append(AgentsText.found(model.toLookAt)) }
        if c.cancelled {
            out.append(AgentsText.stopped)
        } else if c.truncated {
            out.append(AgentsText.truncated)
        } else if model.allClean {
            out.append(model.cleanLine)
        } else if !c.complete || !model.notChecked.isEmpty {
            out.append(AgentsText.incomplete)
        }
        return out + [model.skippedNote].compactMap { $0 } + c.notes
    }

    @ViewBuilder private var results: some View {
        VStack(alignment: .leading, spacing: Gap.xs) {
            // The answer of the page: what was found and when, in one line.
            let answer = (summary + [model.finishedAt.map { AgentsText.lastScan(at: $0) } ?? ""]).filter { !$0.isEmpty }
                .joined(separator: " ")
            Text(verbatim: answer).font(Typo.lead).foregroundStyle(Palette.text)
                .fixedSize(horizontal: false, vertical: true)
                .testMark("agents-summary", answer)
            if offersAsk { line(AgentsText.askNote, mark: "agents-ask-note") }
            if let note = model.keepNote { line(note, mark: "agents-keep-note") }
            ForEach(model.moveLines) { m in
                VStack(alignment: .leading, spacing: 1) {
                    AgentsPlace(m.displayPath)
                    line(m.text, mark: "agents-move-line:\(m.id)")
                }
            }
        }
        .padding(.top, Gap.xxs)
        opinion
        files
        jobs
        access
        notChecked
        kept
        projects
    }

    /// The button stands beside "Scan Again" unless the model works or cannot be asked.
    private var offersAsk: Bool {
        guard model.offersOpinion else { return false }
        switch model.opinion {
        case .idle, .unavailable: return AgentsText.unavailable(model.opinionAvailability) == nil
        case .asking: return false
        case .done: return true
        }
    }

    private var opinionSays: Bool {
        switch model.opinion {
        case .idle, .unavailable: AgentsText.unavailable(model.opinionAvailability) != nil
        case .asking, .done: true
        }
    }

    /// The second opinion: how far it is, or what came of it.
    @ViewBuilder private var opinion: some View {
        if model.offersOpinion, opinionSays {
            VStack(alignment: .leading, spacing: Gap.xs) {
                switch model.opinion {
                case .idle, .unavailable:
                    if let why = AgentsText.unavailable(model.opinionAvailability) {
                        line(why, mark: "agents-unavailable")
                    }
                case .asking(let done, let total):
                    HStack(spacing: Gap.sm) {
                        line(AgentsText.asking(done, of: total), mark: "agents-asking")
                        Button(AgentsText.stop) { model.stopOpinion() }
                            .buttonStyle(ChipButtonStyle())
                            .recordFrame("agents-ask-stop")
                    }
                case .done(let asked, let unanswered, let notAsked):
                    if model.opinionMore > 0 {
                        line(AgentsText.flagsMore(model.opinionMore), mark: "agents-flags-more")
                    } else {
                        line(AgentsText.asked(asked), mark: "agents-asked")
                    }
                    if unanswered > 0 { line(AgentsText.noAnswer(unanswered), mark: "agents-no-answer") }
                    if notAsked > 0 { line(AgentsText.notAsked(notAsked), mark: "agents-not-asked") }
                }
            }
        }
    }

    private var askButton: some View {
        Button(AgentsText.ask) { Task { await model.askOpinion() } }
            .buttonStyle(PillButtonStyle(prominent: false))
            .disabled(!model.canAskOpinion)
            .accessibilityHint(AgentsText.askNote)
            .recordFrame("agents-ask")
    }

    @ViewBuilder private var files: some View {
        let groups = model.groups
        if !groups.isEmpty {
            AgentsHeading(AgentsText.filesTitle)
            ForEach(groups, id: \.agent) { group in
                Text(verbatim: group.agent).font(Typo.rowTitle).foregroundStyle(Palette.text)
                    .lineLimit(1).truncationMode(.middle)
                    .padding(.top, Gap.xs)
                    .accessibilityAddTraits(.isHeader)
                    .testMark("agents-group:\(group.agent)", group.agent)
                ListCard(group.files.filter { $0.hasFinding || model.opinionLine($0) != nil }) { f in
                    AgentsFileCard(model: model, file: f, reveal: reveal)
                }
                let clean = group.files.filter(model.isClean).count
                if clean > 0 {
                    Text(AgentsText.clean(clean)).font(Typo.caption).foregroundStyle(Palette.secondary)
                        .testMark("agents-clean:\(group.agent)", AgentsText.clean(clean))
                }
            }
        }
    }

    @ViewBuilder private var jobs: some View {
        let list = Array(model.jobs.filter { !$0.unreadable }.enumerated())
        if !list.isEmpty {
            AgentsHeading(AgentsText.jobsTitle)
            Text(AgentsText.jobsLead).font(Typo.caption).foregroundStyle(Palette.secondary)
            ListCard(list, id: \.element.id) { entry in
                AgentsJobCard(model: model, job: entry.element, key: "job\(entry.offset)", reveal: reveal)
            }
        }
    }

    /// Under the findings: one card for each agent.
    @ViewBuilder private var access: some View {
        if model.offersAccess {
            AgentsHeading(AgentsAccessText.title)
            line(model.access.isEmpty ? AgentsAccessText.noAgent : AgentsAccessText.lead, mark: "access-lead")
            ForEach(model.access) { a in AgentsAccessCard(model: model, access: a, reveal: reveal) }
        }
    }

    @ViewBuilder private var notChecked: some View {
        let rows = model.notChecked
        if !rows.isEmpty {
            AgentsHeading(AgentsText.notCheckedTitle)
            ListCard(Array(rows.enumerated()), id: \.offset) { entry in
                let r = entry.element
                VStack(alignment: .leading, spacing: 1) {
                    AgentsPlace(r.place)
                    AgentsSource(realPath: r.realPath, importedBy: r.importedBy, key: "row\(entry.offset)")
                    line(r.reason, mark: "agents-not-checked:\(entry.offset)")
                }
                .padding(.horizontal, Gap.m).padding(.vertical, Gap.sm)
            }
        }
    }

    @ViewBuilder private var kept: some View {
        let files = model.keptFiles, jobs = Array(model.keptJobs.enumerated())
        if !files.isEmpty || !jobs.isEmpty {
            AgentsHeading(AgentsText.keptTitle)
            ListCard(files) { f in
                keptRow(f.displayPath, realPath: f.displayRealPath, importedBy: f.importedBy, key: f.id) { Task { await model.raiseAgain(f) } }
            }
            ListCard(jobs, id: \.element.id) { entry in
                let j = entry.element
                keptRow(AgentsText.jobPlace(j), detail: j.command, key: "keptjob\(entry.offset)") { Task { await model.raiseAgain(j) } }
            }
        }
    }

    private func keptRow(_ place: String, detail: String = "", realPath: String = "", importedBy: String = "",
                         key: String, raise: @escaping () -> Void) -> some View {
        HStack(spacing: Gap.s) {
            VStack(alignment: .leading, spacing: 1) {
                AgentsPlace(place)
                AgentsSource(realPath: realPath, importedBy: importedBy, key: key)
                if !detail.isEmpty {
                    Text(verbatim: detail).font(Typo.path).foregroundStyle(Palette.tertiary)
                        .lineLimit(1).truncationMode(.middle).help(detail)
                }
            }
            Spacer(minLength: Gap.s)
            Button(AgentsText.raiseAgain, action: raise)
                .buttonStyle(ChipButtonStyle())
                .disabled(model.isKeeping)
                .accessibilityLabel(AgentsText.spoken(AgentsText.raiseAgain, place))
                .recordFrame("agents-raise:\(key)")
        }
        .padding(.horizontal, Gap.m).padding(.vertical, Gap.sm)
    }

    // MARK: Project folders

    private var projects: some View {
        VStack(alignment: .leading, spacing: Gap.s) {
            AgentsHeading(AgentsText.projectsTitle)
            ListCard(model.projects, id: \.self) { p in
                HStack(spacing: Gap.s) {
                    AgentsPlace(p.shownName)
                    Spacer(minLength: Gap.s)
                    Button(AgentsText.dropProject) { model.dropProject(p) }
                        .buttonStyle(ChipButtonStyle())
                        .accessibilityLabel(AgentsText.spoken(AgentsText.dropProject, p.shownName))
                        .recordFrame("agents-drop:\(p)")
                }
                .padding(.horizontal, Gap.m).frame(minHeight: Metrics.rowTwo)
            }
            Button(AgentsText.addProject) {
                if let p = pickFolder() { model.addProject(p) }
            }
            .buttonStyle(ChipButtonStyle())
            .recordFrame("agents-add-folder")
        }
    }
}

/// The system's Open panel for one project folder. It only reads the path the person picks; the engine decides
/// whether the folder is acceptable.
enum AgentsFolderPicker {
    @MainActor static func choose() -> String? {
        let panel = NSOpenPanel()
        panel.canChooseFiles = false
        panel.canChooseDirectories = true
        panel.allowsMultipleSelection = false
        panel.canCreateDirectories = false
        panel.resolvesAliases = false
        panel.prompt = "Choose"
        return panel.runModal() == .OK ? panel.url?.standardizedFileURL.path : nil
    }
}
