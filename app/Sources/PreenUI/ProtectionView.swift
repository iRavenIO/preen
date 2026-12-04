import SwiftUI
import PreenKit

/// The Protection screen: scan, the findings by group, pick, confirm, the result.
/// It holds no decisions: the model asks the engine, and the engine's plan says what will be done.
struct ProtectionView: View {
    let model: ProtectionModel
    /// Set by the window when the Overview exists.
    var backToOverview: (() -> Void)? = nil

    var body: some View {
        ZStack {
            screen.disabled(model.phase == .confirming)
            if model.phase == .confirming, let root = model.rootPlan {
                ProtectionHelperConfirmDialog(model: model, plan: root)
            } else if model.phase == .confirming, let plan = model.plan {
                ProtectionConfirmDialog(model: model, plan: plan)
            }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
    }

    private var screen: some View {
        Scroller {
            VStack(alignment: .leading, spacing: Gap.l) {
                header
                content
            }
            .padding(.horizontal, Gap.xl).padding(.vertical, Gap.l)
        }
    }

    private var header: some View {
        HStack(alignment: .top) {
            VStack(alignment: .leading, spacing: Gap.xs) {
                Text(ProtectText.title).font(Typo.title).foregroundStyle(Palette.text)
                if let line = verdictLine {
                    Text(line).font(Typo.lead).foregroundStyle(Palette.secondary)
                        .accessibilityIdentifier("protection-verdict")
                }
                if let quiet = secondLine {
                    Text(quiet).font(Typo.caption).foregroundStyle(Palette.secondary)
                }
            }
            Spacer()
            if showsScanAgain {
                Button { Task { await model.scan() } } label: { Text(ProtectText.scanAgain) }
                    .buttonStyle(PillButtonStyle(prominent: false))
                    .recordFrame("protection-scan-again")
            }
        }
    }

    /// The line under the title after a scan.
    private var verdictLine: String? {
        guard model.phase == .results || model.phase == .planning || model.phase == .running || model.phase == .confirming,
              let r = model.result else { return nil }
        return r.verdict == "incomplete" ? ProtectText.incomplete : ProtectText.verdict(r)
    }

    /// For an incomplete scan, how many places could not be read, said quietly.
    private var secondLine: String? {
        guard verdictLine != nil, let r = model.result, r.verdict == "incomplete" else { return nil }
        return ProtectText.unread(r.notRead.count + r.incomplete.count)
    }

    private var showsScanAgain: Bool {
        switch model.phase {
        case .results, .done, .failed: true
        default: false
        }
    }

    @ViewBuilder private var content: some View {
        switch model.phase {
        case .idle:
            VStack(alignment: .leading, spacing: Gap.m) {
                Text(ProtectText.idle).font(Typo.body).foregroundStyle(Palette.secondary)
                    .fixedSize(horizontal: false, vertical: true)
                Button { Task { await model.scan() } } label: { Text(ProtectText.scan) }
                    .buttonStyle(PillButtonStyle())
                    .recordFrame("protection-scan")
            }
        case .scanning:
            HStack(spacing: Gap.m) {
                Spinner().scaleEffect(0.6).frame(width: 30, height: 30)
                VStack(alignment: .leading, spacing: Gap.xxs) {
                    if let place = model.progress?.place, !place.isEmpty {
                        Text(ProtectText.checking(place)).font(Typo.statValue).foregroundStyle(Palette.text).lineLimit(1)
                    }
                    Text(ProtectText.filesChecked(model.progress?.files ?? 0)).font(Typo.caption)
                        .foregroundStyle(Palette.secondary).monospacedDigit()
                }
                Spacer(minLength: 0)
                Button(ProtectText.stop) { Task { await model.stop() } }
                    .buttonStyle(PillButtonStyle(prominent: false))
                    .recordFrame("protection-stop")
            }
            .padding(Gap.m).frame(maxWidth: .infinity, alignment: .leading).tile()
        case .results, .planning, .confirming, .running:
            // The helper's plan started after a run, when the list is gone: the run's result stays in view.
            if model.result == nil || ((model.helperBusy || model.rootPlan != nil) && model.rootFrom == .done) {
                ProtectionDone(model: model)
            } else {
                ProtectionFindings(model: model)
            }
        case .done:
            ProtectionDone(model: model)
        case .failed(let message):
            Banner(kind: .note, text: message)
        }
        if let f = model.keepFailure { Banner(kind: .note, text: f) }
    }
}

// MARK: The list

enum ProtectionNames {
    /// The name of a finding: the last part of its path, or what the engine calls it when there is no file.
    static func name(path: String, family: String?, fallback: String) -> String {
        if !path.isEmpty { return DisplayText.safe((path as NSString).lastPathComponent) }
        if let family, !family.isEmpty { return DisplayText.safe(family) }
        return DisplayText.safe(fallback)
    }
}

struct ProtectionFindings: View {
    let model: ProtectionModel

    private var busy: Bool { model.phase == .planning || model.phase == .running }

    var body: some View {
        VStack(alignment: .leading, spacing: Gap.l) {
            let groups = model.groups
            ForEach(groups, id: \.0) { group, findings in
                VStack(alignment: .leading, spacing: Gap.s) {
                    SectionTitle(title: ProtectText.groupTitle(group), count: findings.count).padding(.horizontal, Gap.xs)
                    RowStack {
                        ForEach(findings) { ProtectionRow(model: model, finding: $0) }
                    }
                }
            }
            .disabled(busy)
            if !groups.isEmpty { footer }
            ProtectionHelperSection(model: model)
        }
    }

    @ViewBuilder private var footer: some View {
        HStack(spacing: Gap.m) {
            SegmentedGroup {
                ChipChoice(title: ProtectText.choice(.quarantine), chosen: !model.deletePermanently) { model.deletePermanently = false }
                ChipChoice(title: ProtectText.choice(.deletePermanently), chosen: model.deletePermanently) { model.deletePermanently = true }
            }
            .fixedSize(horizontal: true, vertical: false)
            .disabled(busy)
            Spacer(minLength: Gap.s)
            if busy && !model.helperBusy {
                HStack(spacing: Gap.s) {
                    Spinner().scaleEffect(0.4).frame(width: 20, height: 20)
                    Text(model.phase == .running ? ProtectText.running : ProtectText.planning)
                        .font(Typo.body).foregroundStyle(Palette.secondary)
                }
            } else if !busy {
                let label = ProtectText.action(picked: model.ticked.count, kept: model.kept.count,
                                               deletePermanently: model.deletePermanently)
                Button { Task { await model.makePlan() } } label: { Text(label) }
                    .buttonStyle(PillButtonStyle())
                    .disabled(!model.canAct)
                    .accessibilityLabel(label)
                    .recordFrame("protection-act")
            }
        }
        .padding(.top, Gap.s)
    }
}

struct ProtectionRow: View {
    let model: ProtectionModel
    let finding: ProtectFinding

    var body: some View {
        let kept = model.kept.contains(finding.id)
        let ticked = model.ticked.contains(finding.id)
        HStack(alignment: .center, spacing: Gap.m) {
            Button { model.toggle(finding.id) } label: { TickBox(state: ticked ? .on : .off, enabled: !kept) }
                .buttonStyle(.plain)
                .disabled(kept)
                .accessibilityLabel(ProtectionNames.name(path: finding.path, family: finding.family, fallback: finding.id))
                .accessibilityValue(ticked ? "ticked" : "not ticked")
                .recordFrame("protection-tick:\(finding.id)")
            VStack(alignment: .leading, spacing: 3) {
                Text(ProtectionNames.name(path: finding.path, family: finding.family, fallback: finding.id))
                    .font(Typo.rowTitle).foregroundStyle(Palette.text).lineLimit(1).truncationMode(.middle)
                if !finding.path.isEmpty {
                    Text(DisplayText.safe(finding.path)).font(Typo.path).foregroundStyle(Palette.tertiary)
                        .lineLimit(1).truncationMode(.middle).textSelection(.enabled)
                }
                let detail = ProtectText.detail(finding)
                if !detail.isEmpty {
                    Text(detail).font(Typo.caption).foregroundStyle(Palette.secondary).lineLimit(1)
                }
            }
            Spacer(minLength: Gap.s)
            if kept {
                Text(ProtectText.choice(.keep)).font(Typo.small).foregroundStyle(Palette.secondary)
            }
            // A plain button, not a menu: one choice at a time, and it draws the same in every picture.
            Button(kept ? ProtectText.doNotKeep : ProtectText.choice(.keep)) { model.setKeep(finding.id, !kept) }
                .buttonStyle(ChipButtonStyle())
                .recordFrame("protection-keep:\(finding.id)")
        }
        .padding(.horizontal, Gap.m).padding(.vertical, Gap.s)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(RoundedRectangle(cornerRadius: Radius.small, style: .continuous).fill(Palette.row))
    }
}

// MARK: The confirmation

struct ProtectionConfirmDialog: View {
    let model: ProtectionModel
    let plan: ProtectPlanDoneEvent

    private var acted: [ProtectPlanItem] { plan.items.filter { $0.refused == nil && $0.choice != .keep } }
    private var refused: [ProtectPlanItem] { plan.items.filter { $0.refused != nil } }
    private var kept: [ProtectPlanItem] { plan.items.filter { $0.refused == nil && $0.choice == .keep } }

    /// True when the plan itself deletes something for good. The engine's count decides, not the choice.
    private var deletes: Bool { plan.deleteCount > 0 }
    /// True when the plan has nothing to act on and nothing to keep.
    private var nothingToDo: Bool { acted.isEmpty && kept.isEmpty }

    private var title: String {
        if deletes { return ProtectText.deleteTitle(plan.deleteCount) }
        if acted.isEmpty { return ProtectText.keepTitle(kept.count) }
        return ProtectText.quarantineTitle(acted.count)
    }

    private var button: String {
        // A plan that deletes for good says so on its button, with the plan's own count.
        if deletes && acted.count == plan.deleteCount && kept.isEmpty {
            return ProtectText.action(picked: plan.deleteCount, kept: 0, deletePermanently: true)
        }
        if deletes { return "Apply to \(acted.count + kept.count)" }
        return ProtectText.action(picked: acted.count, kept: kept.count, deletePermanently: false)
    }

    var body: some View {
        let cancel = { model.cancelPlan() }
        DialogOverlay(width: 600) {
            VStack(alignment: .leading, spacing: Gap.m) {
                Text(title).font(Typo.dialogTitle).foregroundStyle(Palette.text).fixedSize(horizontal: false, vertical: true)
                if deletes {
                    Text(ProtectText.deleteBody(plan.deleteCount, size: plan.deleteSize)).font(Typo.heading)
                        .foregroundStyle(Palette.warn).fixedSize(horizontal: false, vertical: true)
                }
                if acted.count > plan.deleteCount {
                    Text(ProtectText.quarantineBody).font(Typo.body).foregroundStyle(Palette.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                }
                Scroller {
                    VStack(alignment: .leading, spacing: Gap.m) {
                        if !acted.isEmpty { list(acted, showChoice: deletes) }
                        if !refused.isEmpty {
                            VStack(alignment: .leading, spacing: Gap.xs) {
                                Text(ProtectText.notDoneTitle).font(Typo.rowTitle).foregroundStyle(Palette.text)
                                list(refused, showChoice: false)
                            }
                        }
                        if !kept.isEmpty {
                            VStack(alignment: .leading, spacing: Gap.xs) {
                                Text(ProtectText.keptTitle).font(Typo.rowTitle).foregroundStyle(Palette.text)
                                list(kept, showChoice: false)
                            }
                        }
                    }
                }
                .frame(maxHeight: 300)
                HStack(spacing: Gap.s) {
                    // Cancel is the cancel key. There is no default key: Return answers nothing here.
                    Button(ProtectText.cancel, action: cancel)
                        .buttonStyle(PillButtonStyle(prominent: false)).keyboardShortcut(.cancelAction)
                        .dialogFirstFocus()
                        .recordFrame("protection-cancel")
                    Spacer()
                    if deletes {
                        Button { Task { await model.confirm() } } label: { Text(button) }
                            .buttonStyle(WarningButtonStyle())
                            .accessibilityLabel(button)
                            .recordFrame("protection-confirm")
                    } else {
                        Button { Task { await model.confirm() } } label: { Text(button) }
                            .buttonStyle(PillButtonStyle())
                            .disabled(nothingToDo)
                            .accessibilityLabel(button)
                            .recordFrame("protection-confirm")
                    }
                }
            }
        }
    }

    private func list(_ items: [ProtectPlanItem], showChoice: Bool) -> some View {
        VStack(alignment: .leading, spacing: Gap.xs) {
            ForEach(items, id: \.findingID) { item in
                HStack(alignment: .firstTextBaseline, spacing: Gap.s) {
                    VStack(alignment: .leading, spacing: 1) {
                        Text(ProtectionNames.name(path: item.path, family: item.family, fallback: item.findingID))
                            .font(Typo.bodyMedium).foregroundStyle(Palette.text).lineLimit(1)
                        if let target = item.target, !target.isEmpty, target != item.path {
                            Text(DisplayText.safe(target)).font(Typo.path).foregroundStyle(Palette.tertiary)
                                .lineLimit(1).truncationMode(.middle).textSelection(.enabled)
                        } else if !item.path.isEmpty {
                            Text(DisplayText.safe(item.path)).font(Typo.path).foregroundStyle(Palette.tertiary)
                                .lineLimit(1).truncationMode(.middle).textSelection(.enabled)
                        }
                    }
                    Spacer(minLength: Gap.s)
                    if let code = item.refused {
                        Text(ProtectText.reason(code)).font(Typo.small).foregroundStyle(Palette.secondary)
                    } else if showChoice {
                        Text(ProtectText.choice(item.choice)).font(Typo.small)
                            .foregroundStyle(item.choice == .deletePermanently ? Palette.warn : Palette.secondary)
                    }
                }
            }
        }
        .padding(Gap.sm).frame(maxWidth: .infinity, alignment: .leading)
        .background(RoundedRectangle(cornerRadius: Radius.small, style: .continuous).fill(Palette.row))
    }
}

// MARK: The result

struct ProtectionDone: View {
    let model: ProtectionModel

    /// The helper's results of findings that have no row of the person's run: they get a row of their own.
    private var rootOnly: [ProtectRootResultEvent] {
        let mine = Set(model.results.map(\.findingID))
        return model.rootResults.filter { !mine.contains($0.findingID) }
    }

    var body: some View {
        VStack(alignment: .leading, spacing: Gap.m) {
            if let s = model.summary {
                Text(ProtectText.resultLine(s)).font(Typo.lead).foregroundStyle(Palette.text)
                    .accessibilityIdentifier("protection-result")
            }
            if let s = model.rootSummary {
                Text(ProtectText.resultLine(done: s.done, refused: s.refused, failed: s.failed))
                    .font(model.summary == nil ? Typo.lead : Typo.body).foregroundStyle(Palette.text)
                    .accessibilityIdentifier("protection-helper-result")
            }
            if !model.results.isEmpty || !rootOnly.isEmpty {
                RowStack {
                    ForEach(Array(model.results.enumerated()), id: \.offset) { _, r in
                        row(name: ProtectionNames.name(path: r.path, family: nil, fallback: r.findingID), line: r.line,
                            state: r.state, reason: r.reason,
                            root: model.rootResults.last { $0.findingID == r.findingID })
                    }
                    ForEach(Array(rootOnly.enumerated()), id: \.offset) { _, r in
                        row(name: ProtectionNames.name(path: r.path, family: nil, fallback: r.findingID),
                            line: ProtectText.helperLine(line: r.line, code: r.reason), state: r.state, reason: r.reason,
                            root: nil)
                    }
                }
            }
            ProtectionHelperSection(model: model)
        }
    }

    private func row(name: String, line: String, state: String, reason: String?, root: ProtectRootResultEvent?) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: Gap.s) {
            VStack(alignment: .leading, spacing: 1) {
                Text(name).font(Typo.bodyMedium).foregroundStyle(Palette.text).lineLimit(1)
                if !line.isEmpty {
                    Text(DisplayText.safe(line)).font(Typo.caption).foregroundStyle(Palette.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                }
                if let root {
                    Text(ProtectText.helperLine(line: root.line, code: root.reason)).font(Typo.caption)
                        .foregroundStyle(Palette.secondary).fixedSize(horizontal: false, vertical: true)
                }
            }
            Spacer(minLength: Gap.s)
            if root == nil, state == "refused" || state == "failed" {
                Text(ProtectText.reason(reason ?? "")).font(Typo.small).foregroundStyle(Palette.secondary)
            }
        }
        .padding(.horizontal, Gap.m).padding(.vertical, Gap.s)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(RoundedRectangle(cornerRadius: Radius.small, style: .continuous).fill(Palette.row))
    }
}

// MARK: Removal with the helper

/// Under the list: the findings that need Preen's helper, said quietly, and the one button that removes them.
struct ProtectionHelperSection: View {
    let model: ProtectionModel

    var body: some View {
        if model.helperBusy {
            HStack(spacing: Gap.s) {
                Spinner().scaleEffect(0.4).frame(width: 20, height: 20)
                Text(model.phase == .running ? ProtectText.helperRunning : ProtectText.planning)
                    .font(Typo.body).foregroundStyle(Palette.secondary)
            }
        } else if !model.helperIDs.isEmpty || !model.rootNotes.isEmpty {
            VStack(alignment: .leading, spacing: Gap.s) {
                if !model.helperIDs.isEmpty {
                    if model.offersHelperRemoval {
                        HStack(spacing: Gap.m) {
                            Text(ProtectText.helperItems(model.helperIDs.count)).font(Typo.body)
                                .foregroundStyle(Palette.secondary)
                                .accessibilityIdentifier("protection-helper-line")
                            Spacer(minLength: Gap.s)
                            Button { Task { await model.planWithHelper() } } label: { Text(ProtectText.removeWithHelper) }
                                .buttonStyle(PillButtonStyle(prominent: false))
                                .disabled(!model.canRemoveWithHelper)
                                .recordFrame("protection-helper-remove")
                        }
                    } else {
                        Text(ProtectText.helperNeeded).font(Typo.body).foregroundStyle(Palette.secondary)
                            .accessibilityIdentifier("protection-helper-line")
                    }
                }
                ForEach(Array(model.rootNotes.enumerated()), id: \.offset) { _, item in
                    VStack(alignment: .leading, spacing: 1) {
                        Text(ProtectionNames.name(path: item.target.isEmpty ? item.path : item.target, family: nil,
                                                  fallback: item.findingID))
                            .font(Typo.bodyMedium).foregroundStyle(Palette.text).lineLimit(1)
                        Text(ProtectText.helperLine(line: item.line, code: item.refused)).font(Typo.caption)
                            .foregroundStyle(Palette.secondary).fixedSize(horizontal: false, vertical: true)
                    }
                }
            }
            .padding(.top, Gap.s)
        }
    }
}

/// The confirmation of the helper's plan. Calm: every fact it must state, in plain words, no warning look.
struct ProtectionHelperConfirmDialog: View {
    let model: ProtectionModel
    let plan: ProtectRootPlanDoneEvent

    var body: some View {
        let runs = plan.runs
        let refused = plan.refusedItems
        DialogOverlay(width: 600) {
            VStack(alignment: .leading, spacing: Gap.m) {
                Text(ProtectText.helperTitle(runs.count)).font(Typo.dialogTitle).foregroundStyle(Palette.text)
                    .fixedSize(horizontal: false, vertical: true)
                VStack(alignment: .leading, spacing: Gap.xs) {
                    Text(ProtectText.helperNames(runs)).font(Typo.bodyMedium).foregroundStyle(Palette.text)
                    Text(ProtectText.helperSize(runs)).font(Typo.body).foregroundStyle(Palette.secondary)
                    Text(ProtectText.helperTrashBody).font(Typo.body).foregroundStyle(Palette.secondary)
                    if let stops = ProtectText.helperStops(runs) {
                        Text(stops).font(Typo.body).foregroundStyle(Palette.secondary)
                    }
                    if let off = ProtectText.helperTurnOff(runs) {
                        Text(off).font(Typo.body).foregroundStyle(Palette.secondary)
                    }
                }
                .fixedSize(horizontal: false, vertical: true)
                if !refused.isEmpty {
                    Scroller {
                        VStack(alignment: .leading, spacing: Gap.xs) {
                            Text(ProtectText.notDoneTitle).font(Typo.rowTitle).foregroundStyle(Palette.text)
                            ForEach(Array(refused.enumerated()), id: \.offset) { _, item in
                                VStack(alignment: .leading, spacing: 1) {
                                    Text(ProtectionNames.name(path: item.target.isEmpty ? item.path : item.target,
                                                              family: nil, fallback: item.findingID))
                                        .font(Typo.bodyMedium).foregroundStyle(Palette.text).lineLimit(1)
                                    Text(ProtectText.helperLine(line: item.line, code: item.refused)).font(Typo.caption)
                                        .foregroundStyle(Palette.secondary).fixedSize(horizontal: false, vertical: true)
                                }
                            }
                        }
                        .padding(Gap.sm).frame(maxWidth: .infinity, alignment: .leading)
                        .background(RoundedRectangle(cornerRadius: Radius.small, style: .continuous).fill(Palette.row))
                    }
                    .frame(maxHeight: 200)
                }
                HStack(spacing: Gap.s) {
                    // Cancel is the cancel key. There is no default key: Return answers nothing here.
                    Button(ProtectText.cancel) { model.cancelPlan() }
                        .buttonStyle(PillButtonStyle(prominent: false)).keyboardShortcut(.cancelAction)
                        .dialogFirstFocus()
                        .recordFrame("protection-helper-cancel")
                    Spacer()
                    Button { Task { await model.confirmWithHelper() } } label: { Text(ProtectText.remove) }
                        .buttonStyle(PillButtonStyle())
                        .recordFrame("protection-helper-confirm")
                }
            }
        }
    }
}
