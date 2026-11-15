import Foundation
import Testing
@testable import PreenKit

// MARK: Recorded streams

private func ovRoot(from file: String = #filePath) -> URL? {
    var dir = URL(fileURLWithPath: file).deletingLastPathComponent()
    for _ in 0..<10 {
        if FileManager.default.fileExists(atPath: dir.appendingPathComponent("core/serve/testdata/overview").path) { return dir }
        dir.deleteLastPathComponent()
    }
    return nil
}

/// The placeholders of the engine's recorded streams, filled the same way for
/// the engine's answers and for the requests the app sent.
func ovFill(_ line: String) -> String {
    var s = line
    s = s.replacingOccurrences(of: "\"$SIZE\"", with: "4096")
    s = s.replacingOccurrences(of: "\"$SECONDS\"", with: "900")
    s = s.replacingOccurrences(of: "\"$DATE\"", with: "\"2026-11-13T10:00:00Z\"")
    s = s.replacingOccurrences(of: "$HOME", with: "/Users/test")
    s = s.replacingOccurrences(of: "$SYS", with: "/Users/test/sys")
    s = s.replacingOccurrences(of: "$PLAN", with: "3f9a1c0de2b45a67")
    s = s.replacingOccurrences(of: "$SESSION", with: "9b8c7d6e5f4a3b21")
    s = s.replacingOccurrences(of: "$MEMSNAP", with: "6b6b6b6b6b6b6b6b")
    s = s.replacingOccurrences(of: "$SNAP", with: "5a5a5a5a5a5a5a5a")
    s = s.replacingOccurrences(of: "$UID", with: "501")
    var out = ""
    var rest = Substring(s)
    while let r = rest.range(of: "$ITEM[") ?? rest.range(of: "$APP[") {
        let isItem = rest[r].hasPrefix("$ITEM[")
        out += rest[..<r.lowerBound]
        rest = rest[r.upperBound...]
        let digits = rest.prefix { $0.isNumber }
        rest = rest.dropFirst(digits.count + 1)
        out += isItem ? "a1b2c3d4e5f6000\(digits)" : "app000\(digits)"
    }
    return out + rest
}

/// The id of the n-th item of a recorded stream, as ovFill writes it.
func ovItem(_ n: Int) -> String { "a1b2c3d4e5f6000\(n)" }
let ovSession = "9b8c7d6e5f4a3b21"
let ovSnapshot = "5a5a5a5a5a5a5a5a"
let ovPlanID = "3f9a1c0de2b45a67"

/// One recorded conversation: the engine's events by request id, and the
/// requests that were sent, by request id.
struct OvRecording {
    var events: [String: [EngineEvent]] = [:]
    var requests: [String: [String: Any]] = [:]
    var hello: HelloEvent?

    func steps(_ id: String) -> [Step] { (events[id] ?? []).map { Step.event($0) } }
}

func ovRecording(_ name: String) throws -> OvRecording {
    let root = try #require(ovRoot(), "repo root not found")
    let dir = root.appendingPathComponent("core/serve/testdata/overview")
    var rec = OvRecording()
    let out = try String(contentsOf: dir.appendingPathComponent(name + ".out.jsonl"), encoding: .utf8)
    for line in out.split(separator: "\n") where !line.isEmpty {
        let ev = try EngineEvent.decode(line: Data(ovFill(String(line)).utf8))
        if case .hello(let h) = ev { rec.hello = h }
        rec.events[ev.requestID, default: []].append(ev)
    }
    let inp = try String(contentsOf: dir.appendingPathComponent(name + ".in.jsonl"), encoding: .utf8)
    for line in inp.split(separator: "\n") where !line.isEmpty && !line.hasPrefix("#") {
        let obj = try #require(try JSONSerialization.jsonObject(with: Data(ovFill(String(line)).utf8)) as? [String: Any])
        if let id = obj["request_id"] as? String { rec.requests[id] = obj }
    }
    return rec
}

/// A request as the app encodes it, parsed, so it can be compared with a recorded one.
func ovEncoded(_ r: EngineRequest, id: String) -> [String: Any] {
    guard let data = try? r.encoded(id: id), let o = (try? JSONSerialization.jsonObject(with: data)) as? [String: Any] else {
        Issue.record("the request could not be encoded")
        return [:]
    }
    return o
}

func ovSame(_ a: [String: Any], _ b: [String: Any]?) -> Bool {
    guard let b else { return false }
    return (a as NSDictionary).isEqual(to: b)
}

// MARK: Builders

@MainActor
func ovModel(_ e: ScriptedEngine, rec: OvRecording? = nil, clock: Clock = Clock(), dev: Bool = false) -> OverviewModel {
    OverviewModel(client: e, modules: rec?.hello?.modules ?? [HelloModule(id: "cleanup", title: "Cleanup"), HelloModule(id: "developer", title: "Developer")],
                  now: { clock.date },
                  preferences: dev ? kitDevPrefs() : Preferences(store: MemoryPreferenceStore()))
}

/// Scripts the scan, the plan and the run with the events of three recorded requests.
func ovScript(_ e: ScriptedEngine, _ rec: OvRecording, scan: String = "2", plan: String? = "3", execute: String? = "4") {
    e.script("scan", rec.steps(scan))
    if let plan { e.script("plan", rec.steps(plan)) }
    if let execute { e.script("execute", rec.steps(execute)) }
}

func ovStep(_ id: String, _ state: String, index: Int = 1, figures: OverviewStepFigures? = nil, error: String? = nil) -> EngineEvent {
    .step(StepEvent(requestID: "x", body: StepBody(step: id, title: id, index: index, count: 7, state: state,
                                                   figures: figures, error: error.map { ErrorBody(code: "step-failed", message: $0) })))
}

private func requestsOf(_ e: ScriptedEngine, _ type: String) -> [EngineRequest] { e.requests.filter { $0.type == type } }

@MainActor
private func ovScanned(_ name: String = "with-rows", dev: Bool = false, plan: String? = "3", execute: String? = "4")
    async throws -> (OverviewModel, ScriptedEngine, Clock, OvRecording) {
    let rec = try ovRecording(name)
    let e = ScriptedEngine()
    ovScript(e, rec, plan: plan, execute: execute)
    let clock = Clock()
    let m = ovModel(e, rec: rec, clock: clock, dev: dev)
    await m.scan()
    return (m, e, clock, rec)
}

@MainActor
private func ovItemBody(_ m: OverviewModel, _ n: Int) -> ItemBody {
    guard let it = m.items.first(where: { $0.id == ovItem(n) }) else {
        Issue.record("the scan has no item \(n)")
        return ItemBody(id: "missing")
    }
    return it
}

/// Presses the main button and, once the confirmation is armed, its Yes.
@MainActor
private func ovCleanReal(_ m: OverviewModel, _ clock: Clock) async {
    await m.clean()
    clock.advance(1)
    m.refreshArming()
    await m.confirmPlan()
}

// MARK: Requests and the capability

@MainActor
@Suite(.timeLimit(.minutes(2))) struct OverviewRequestTests {
    @Test func theOverviewRequestsEncodeWithTheirFields() throws {
        func text(_ r: EngineRequest) throws -> String { String(decoding: try r.encoded(id: "5"), as: UTF8.self) }
        #expect(try text(.overviewScan(skip: [])) == #"{"overview":true,"request_id":"5","type":"scan"}"#)
        #expect(try text(.overviewScan(skip: ["memory"])) == #"{"overview":true,"request_id":"5","skip":["memory"],"type":"scan"}"#)
        #expect(try text(.cancelStep(target: "2", step: "developer")) == #"{"request_id":"5","step":"developer","target":"2","type":"cancel"}"#)
        #expect(try text(.overviewExecute(plan: "p", dryRun: true, startupCount: nil)) == #"{"dry_run":true,"plan":"p","request_id":"5","type":"execute"}"#)
        #expect(try text(.overviewExecute(plan: "p", dryRun: false, startupCount: 3))
                == #"{"dry_run":false,"plan":"p","request_id":"5","startup_count":3,"type":"execute"}"#)
        let plan = try text(.overviewPlan(session: "s", items: ["a"], confirmed: ["a": true],
                                          startup: OverviewStartupRequest(snapshot: "n", rows: ["r1", "r2"], count: 2)))
        #expect(plan == #"{"confirmed":{"a":true},"items":["a"],"request_id":"5","scope":"overview","session":"s","startup":{"count":2,"rows":["r1","r2"],"snapshot":"n"},"type":"plan"}"#)
        // The Overview's plan never asks for a removal other than the Trash.
        #expect(!plan.contains("removal"))
    }

    @Test func theRequestsMatchTheEnginesRecordedInputs() throws {
        let root = try #require(ovRoot(), "repo root not found")
        let dir = root.appendingPathComponent("core/serve/testdata/overview")
        let names = try FileManager.default.contentsOfDirectory(atPath: dir.path).filter { $0.hasSuffix(".in.jsonl") }.sorted()
        #expect(names.count == 8)
        var checked = 0
        for n in names {
            let text = try String(contentsOf: dir.appendingPathComponent(n), encoding: .utf8)
            for line in text.split(separator: "\n") where !line.isEmpty && !line.hasPrefix("#") {
                let o = try #require(try JSONSerialization.jsonObject(with: Data(ovFill(String(line)).utf8)) as? [String: Any])
                let id = o["request_id"] as? String ?? ""
                let req: EngineRequest?
                switch o["type"] as? String {
                case "scan" where o["overview"] as? Bool == true && o["modules"] == nil:
                    req = .overviewScan(skip: o["skip"] as? [String] ?? [])
                case "cancel" where o["step"] != nil:
                    req = .cancelStep(target: o["target"] as? String ?? "", step: o["step"] as? String ?? "")
                case "plan" where o["scope"] as? String == "overview" && o["removal"] == nil:
                    var startup: OverviewStartupRequest?
                    if let s = o["startup"] as? [String: Any] {
                        startup = OverviewStartupRequest(snapshot: s["snapshot"] as? String ?? "", rows: s["rows"] as? [String] ?? [],
                                                         count: s["count"] as? Int ?? 0)
                    }
                    req = .overviewPlan(session: o["session"] as? String ?? "", items: o["items"] as? [String] ?? [],
                                        confirmed: o["confirmed"] as? [String: Bool] ?? [:], startup: startup)
                case "execute":
                    req = .overviewExecute(plan: o["plan"] as? String ?? "", dryRun: o["dry_run"] as? Bool ?? false,
                                           startupCount: o["startup_count"] as? Int)
                default:
                    req = nil
                }
                guard let req else { continue }
                #expect(ovSame(ovEncoded(req, id: id), o), "\(n): \(line)")
                checked += 1
            }
        }
        #expect(checked >= 15)
    }

    @Test func theRealClientSendsNoOverviewRequestWithoutTheCapability() async throws {
        for withCapability in [false, true] {
            let dir = FileManager.default.temporaryDirectory.appendingPathComponent("preen-ov-\(UUID().uuidString)")
            try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
            defer { try? FileManager.default.removeItem(at: dir) }
            let log = dir.appendingPathComponent("requests.log")
            let script = dir.appendingPathComponent("engine.sh")
            let caps = withCapability ? #","capabilities":["overview"]"# : ""
            let body = """
            #!/bin/sh
            while IFS= read -r line; do
              printf '%s\\n' "$line" >> "\(log.path)"
              id=$(printf '%s' "$line" | sed -n 's/.*"request_id":"\\([^"]*\\)".*/\\1/p')
              type=$(printf '%s' "$line" | sed -n 's/.*"type":"\\([^"]*\\)".*/\\1/p')
              case "$type" in
              hello) printf '{"type":"hello","request_id":"%s","protocol":1,"version":"fake"\(caps)}\\n' "$id";;
              scan) printf '{"type":"scan_done","request_id":"%s","session":"s","state":"finished"}\\n' "$id";;
              esac
            done

            """
            try body.write(to: script, atomically: true, encoding: .utf8)
            try FileManager.default.setAttributes([.posixPermissions: 0o755], ofItemAtPath: script.path)
            let client = EngineClient(executable: script, grace: .seconds(60))
            _ = try await client.hello()
            if withCapability {
                let call = try await client.scanOverview()
                var n = 0
                for try await _ in call.events { n += 1 }
                #expect(n == 1)
                try await client.cancel(call.id, step: "memory")
            } else {
                var refused = 0
                do { _ = try await client.scanOverview(skip: ["memory"]) } catch { refused += 1 }
                do { try await client.cancel("1", step: "memory") } catch { refused += 1 }
                do { _ = try await client.planOverview(session: "s", items: ["a"]) } catch { refused += 1 }
                do { _ = try await client.executeOverview(plan: "p", dryRun: true) } catch { refused += 1 }
                #expect(refused == 4)
            }
            await client.stop()
            let seen = (try? String(contentsOf: log, encoding: .utf8)) ?? ""
            #expect(seen.contains(#""type":"hello""#))
            #expect(seen.contains(#""overview":true"#) == withCapability, "capability \(withCapability): \(seen)")
            #expect(seen.contains(#""step":"memory""#) == withCapability)
            #expect(!seen.contains(#""scope":"overview""#))
            #expect(!seen.contains(#""startup_count""#))
        }
    }

    @Test func theAppBuildsTheOverviewOnlyWhenTheEngineOffersIt() async throws {
        let rec = try ovRecording("scan")
        let without = ScriptedEngine()
        without.helloResult = .success(HelloEvent(requestID: "h", protocolVersion: 1, version: "t",
                                                  modules: rec.hello?.modules, capabilities: ["memory", "startup"]))
        let a = AppModel(client: without)
        await a.start()
        #expect(!a.hasOverview && a.overview == nil && !a.overviewSelected)
        #expect(a.selectedModuleID == "cleanup")
        #expect(without.requests.filter { $0.type == "scan" }.isEmpty)

        let with = ScriptedEngine()
        with.helloResult = .success(try #require(rec.hello))
        let b = AppModel(client: with)
        await b.start()
        #expect(b.hasOverview && b.overviewSelected && b.selectedModuleID == AppModel.overviewID)
        #expect(b.selectedModule == nil)
        // Choosing the Overview asks nothing of the engine by itself.
        #expect(with.requests.allSatisfy { $0 == .status })
        #expect(b.overview?.startSteps.map(\.name) == ["Junk Files", "Code and Builds", "Virtual Machines", "AI Models", "Apps", "Memory", "Startup"])
    }

    @Test func theOverviewStandsFirstInTheSidebarTable() {
        #expect(ModuleNames.sections.first?.ids == ["overview"])
        #expect(ModuleNames.name(for: "overview", fallback: "x") == "Overview")
        let layout = ModuleNames.layout(available: ["cleanup", "overview", "memory"])
        #expect(layout.first?.title == nil && layout.first?.ids == ["overview"])
        #expect(layout.flatMap(\.ids) == ["overview", "cleanup", "memory"])
    }
}

// MARK: The scan, step by step

@MainActor
@Suite(.timeLimit(.minutes(2))) struct OverviewScanTests {
    @Test func theScanGoesThroughEveryStepAndEndsInTheSummary() async throws {
        let (m, e, _, rec) = try await ovScanned("scan")
        #expect(m.state == .summary)
        #expect(m.steps.map(\.id) == ["cleanup", "developer", "virtual-machines", "ai-models", "applications", "memory", "startup"])
        #expect(m.steps.map(\.title) == ["Junk Files", "Code and Builds", "Virtual Machines", "AI Models", "Apps", "Memory", "Startup"])
        #expect(m.steps.allSatisfy { $0.state == .done })
        #expect(e.requests == [.overviewScan(skip: [])])
        #expect(ovSame(ovEncoded(e.requests[0], id: "2"), rec.requests["2"]))
        #expect(m.items.count == 6)
        #expect(m.summary?.storage.ready.items == 4)
        #expect(m.session == ovSession)
        #expect(m.free.raw == 1000 && m.free.withPurgeable == 2000)
        #expect(m.scanFinishedAt != nil && m.moduleSession?.id == ovSession)
    }

    @Test func theStepLinesAreWordedFromTheEnginesFigures() async throws {
        let (m, _, _, _) = try await ovScanned("scan")
        func line(_ id: String) -> String { m.line(for: m.steps.first { $0.id == id }!) }
        // The recorded sizes are one placeholder each, so every size is the same figure.
        let k = SizeText.format(4096)
        #expect(line("cleanup") == "3 items (\(k)) ready to clean")
        #expect(line("developer") == "1 item (\(k)) ready to clean")
        #expect(line("virtual-machines") == "Nothing found")
        #expect(line("ai-models") == "1 item (\(k)) to look at")
        #expect(line("applications") == "1 app installed")
        #expect(line("memory") == "Pressure normal; no app you could quit holds more than a tenth of memory; 3 processes of other users were not read")
        #expect(line("startup") == "7 items, 7 on; 5 broken, 4 can be removed here")
        for s in m.steps { #expect(!m.line(for: s).contains("step-failed")) }
    }

    @Test func theSelectionIsExactlyTheEnginesPreselectionOfTheFourModules() async throws {
        let (m, _, _, _) = try await ovScanned("scan")
        #expect(m.selection.selected == Set([1, 2, 3, 4].map(ovItem)))
        #expect(m.selectedCount == 4 && m.selectedSize == 4 * 4096)
        // The window's rule and the engine's split agree on the recorded items.
        #expect(m.readyItems.count == m.summary?.storage.ready.items)
        #expect(m.readyItems.map(\.module).sorted() == ["cleanup", "cleanup", "cleanup", "developer"])
        #expect(m.readyTick == .on)
        // A review item, an item that asks first and an app are never ticked.
        #expect(!m.isSelected(ovItemBody(m, 0)))
        #expect(!m.isSelected(ovItemBody(m, 5)))
        // The card tick unticks and ticks every ready item and nothing else.
        m.toggleReady()
        #expect(m.selection.selected.isEmpty && m.readyTick == .off)
        m.toggleReady()
        #expect(m.selection.selected == Set([1, 2, 3, 4].map(ovItem)))
        // An item of Applications cannot be ticked from the Overview.
        m.toggle(ovItemBody(m, 5))
        #expect(!m.isSelected(ovItemBody(m, 5)))
        m.toggle(ovItemBody(m, 0))
        #expect(m.isSelected(ovItemBody(m, 0)))
    }

    @Test func theBrokenRowsStartTickedOnlyWhenThePersonCanRemoveThem() async throws {
        let (m, _, _, _) = try await ovScanned("scan")
        #expect(m.startupRows.map(\.id) == ["r2", "r4", "r5", "r6", "r7"])
        #expect(m.startupRows.map(\.ticked) == [false, true, true, true, true])
        #expect(m.startupRows.map(\.removable) == [false, true, true, true, true])
        #expect(m.tickedRows.map(\.id) == ["r4", "r5", "r6", "r7"])
        let apple = m.startupRows[0]
        #expect(apple.status == "Preen leaves it alone: it belongs to macOS or an Apple app")
        // A row that cannot be removed has no tick to change.
        m.toggleStartupRow("r2")
        #expect(!m.startupRows[0].ticked)
        m.toggleStartupRow("r5")
        #expect(m.tickedRows.map(\.id) == ["r4", "r6", "r7"] && m.startupTick == .mixed)
        m.toggleStartup()
        #expect(m.tickedRows.count == 4 && m.startupTick == .on)
        m.toggleStartup()
        #expect(m.tickedRows.isEmpty && m.startupTick == .off)
    }

    @Test func theCardsAreWordedFromTheSummary() async throws {
        let (m, _, _, _) = try await ovScanned("with-rows")
        let cards = m.cards
        #expect(cards.map(\.kind) == [.ready, .look, .apps, .leftovers, .memory, .startup])
        let k = SizeText.format(4096)
        #expect(cards[0].headline == "\(k) can be freed now" && cards[0].detail == "4 items")
        #expect(cards[0].lines.map(\.text) == ["Junk Files: \(k) (3 items)", "Code and Builds: \(k) (1 item)"])
        #expect(cards[1].headline == "\(k) to look at")
        #expect(cards[1].lines.map(\.text) == ["Hugging Face: \(k), each needs a yes, goes to the Trash"])
        #expect(cards[2].headline == "No app unused for six months")
        #expect(cards[3].headline == "No leftovers of removed apps")
        #expect(cards[4].headline == "No app you could quit holds much memory")
        #expect(cards[5].headline == "5 broken startup items" && cards[5].detail == "4 can be removed here; 1 can only be listed")
        // No engine code, job argument or environment is on any card.
        for c in cards { for t in [c.headline, c.detail ?? "", c.note ?? ""] + c.lines.map(\.text) { #expect(!t.contains("never-auto") && !t.contains("step-failed")) } }
        #expect(m.mainButtonLabel == "Clean \(SizeText.format(4 * 4096)) and Remove 4 Startup Items")
        #expect(m.selectionLine == "4 items (\(SizeText.format(4 * 4096))) and 4 broken startup items selected")
    }

    @Test func aSkippedStepsCardSaysSoAndTheStepLineToo() async throws {
        let rec = try ovRecording("skip")
        let e = ScriptedEngine()
        e.script("scan", rec.steps("2"))
        let m = ovModel(e, rec: rec)
        await m.scan(skipping: ["developer", "memory"])
        #expect(e.requests == [.overviewScan(skip: ["developer", "memory"])])
        #expect(ovSame(ovEncoded(e.requests[0], id: "2"), rec.requests["2"]))
        #expect(m.state == .summary)
        #expect(m.steps.map(\.state) == [.done, .skipped, .done, .done, .done, .skipped, .done])
        #expect(m.line(for: m.steps[1]) == "Skipped" && m.line(for: m.steps[5]) == "Skipped")
        let ready = m.cards[0]
        #expect(ready.lines.contains { $0.text == "Code and Builds: Skipped" && $0.style == .warning && $0.review?.adopt == false })
        #expect(m.cards[4].state == .unavailable("Skipped"))
    }

    @Test func anUnknownStepToSkipIsAPlainSentence() async throws {
        let rec = try ovRecording("skip")
        let e = ScriptedEngine()
        e.script("scan", rec.steps("3"))
        let m = ovModel(e, rec: rec)
        await m.scan(skipping: ["nope"])
        guard case .failed(let message, _) = m.state else { Issue.record("not failed: \(m.state)"); return }
        #expect(message.hasPrefix("The engine did not accept the request."))
        #expect(!message.contains("bad-request"))
    }

    @Test func skipAndStopWhileTheScanRuns() async throws {
        let e = ScriptedEngine()
        e.script("scan", [.event(ovStep("cleanup", "running")), .hold])
        let m = ovModel(e)
        let t = Task { await m.scan() }
        await waitUntil { m.steps.first?.state == .running }
        #expect(m.steps.first?.canSkip == true)
        await m.skip("cleanup")
        #expect(e.requests.contains(.cancelStep(target: "c1", step: "cleanup")))
        // A step that ended cannot be skipped: nothing is sent.
        e.push(ovStep("cleanup", "skipped"))
        await waitUntil { m.steps.first?.state == .skipped }
        let before = e.requests.count
        await m.skip("cleanup")
        #expect(e.requests.count == before)
        // Stop ends the whole scan; no plan can be made from it.
        e.onCancel = [scanDone(state: "cancelled")]
        await m.cancel()
        await finish(t)
        #expect(e.requests.contains(.cancel(target: "c1")))
        #expect(m.state == .start && m.items.isEmpty && !m.canRun)
        await m.clean()
        #expect(requestsOf(e, "plan").isEmpty)
    }

    @Test func liveCountsFollowTheRunningStep() async throws {
        let e = ScriptedEngine()
        e.script("scan", [.event(ovStep("cleanup", "running")), .hold])
        let m = ovModel(e)
        let t = Task { await m.scan() }
        await waitUntil { m.steps.first?.state == .running }
        e.push(.item(ItemEvent(requestID: "x", item: item("a", size: 7))))
        await waitUntil { m.steps.first?.items == 1 }
        #expect(m.line(for: m.steps[0]) == "Found 1 item, 7 bytes")
        e.push(.progress(ProgressEvent(requestID: "x", items: 5, bytes: 50, step: "cleanup", stepItems: 4, stepBytes: 40)))
        await waitUntil { m.steps.first?.items == 4 }
        #expect(m.line(for: m.steps[0]) == "Found 4 items, 40 bytes" && m.scanItems == 5 && m.scanBytes == 50)
        #expect(m.line(for: m.steps[1]) == "Waiting")
        e.onCancel = [scanDone(state: "cancelled")]
        await m.cancel()
        await finish(t)
    }

    @Test func aFailedStepKeepsWhatItFound() async throws {
        let e = ScriptedEngine()
        let figures = OverviewStepFigures(storage: OverviewStorageFigures(ready: OverviewCount(items: 1, size: 100)))
        var summary = OverviewSummary(at: "2026-11-15T10:00:00Z")
        summary.storage = OverviewStorage(
            ready: OverviewReady(items: 1, size: 100, modules: [OverviewModuleCount(module: "cleanup", items: 1, size: 100)]),
            modules: [OverviewModuleState(module: "cleanup", state: "failed", error: "tool boom")])
        summary.apps.state = "done"; summary.memory = OverviewMemory(state: "done", fine: true); summary.startup.state = "done"
        let done = ScanDoneEvent(requestID: "x", session: "s1", state: "finished", groups: [group("g1", items: 1, size: 100)],
                                 free: FreeBody(raw: 1000, withPurgeable: 2000),
                                 overview: OverviewDoneBody(steps: [StepBody(step: "cleanup", title: "Cleanup", index: 1, count: 7, state: "failed",
                                                                            error: ErrorBody(code: "step-failed", message: "tool boom"))],
                                                            summary: summary, startup: nil))
        e.script("scan", [.event(ovStep("cleanup", "running")), .event(.item(ItemEvent(requestID: "x", item: item("a", size: 100)))),
                          .event(ovStep("cleanup", "failed", figures: figures, error: "tool boom")), .event(.scanDone(done))])
        let m = ovModel(e)
        await m.scan()
        #expect(m.state == .summary)
        #expect(m.items.map(\.id) == ["a"] && m.selection.selected == ["a"])
        #expect(m.steps[0].state == .failed)
        #expect(m.line(for: m.steps[0]) == "Could not finish: tool boom. What it found before is kept; what it had not reached is not listed.")
        let ready = m.cards[0]
        #expect(ready.lines.contains { $0.style == .warning && $0.text.hasPrefix("Junk Files: Could not finish: tool boom") })
        #expect(m.canRun)
    }

    @Test func aTimedOutAndABusyStepHaveTheirOwnWords() {
        var r = OverviewStepRow(id: "developer", title: "Code and Builds", index: 2, state: .timedOut)
        #expect(OverviewText.stepLine(r) == "Stopped after 15 minutes. What it found is kept; what it had not reached is not listed.")
        r.id = "memory"
        #expect(OverviewText.stepLine(r).hasPrefix("Stopped after 1 minute."))
        r.id = "startup"
        #expect(OverviewText.stepLine(r).hasPrefix("Stopped after 5 minutes."))
        r.state = .busy
        #expect(OverviewText.stepLine(r) == "Busy: a clean of this module is running")
        r.state = .cancelled
        #expect(OverviewText.stepLine(r) == "Cancelled")
    }

    @Test func theEngineEndingTheScanWithoutAnAnswerFails() async throws {
        let e = ScriptedEngine()
        e.script("scan", [.event(ovStep("cleanup", "running"))])
        let m = ovModel(e)
        await m.scan()
        guard case .failed(let message, _) = m.state else { Issue.record("not failed: \(m.state)"); return }
        #expect(message == "The engine ended the scan without an answer.")
    }

    @Test func theEngineExitingInTheMiddleOfTheScanFails() async throws {
        let e = ScriptedEngine()
        e.script("scan", [.event(ovStep("cleanup", "running")), .hold])
        let m = ovModel(e)
        let t = Task { await m.scan() }
        await waitUntil { m.steps.first?.state == .running }
        e.exitEngine(EngineExit(status: 3))
        await finish(t)
        guard case .failed(let message, _) = m.state else { Issue.record("not failed: \(m.state)"); return }
        #expect(message == "The engine stopped unexpectedly (exit status 3).")
        m.startOver()
        #expect(m.state == .start)
    }
}

// MARK: The main button, the plan and the one confirmation

@MainActor
@Suite(.timeLimit(.minutes(2))) struct OverviewCleanTests {
    @Test func aFullRunFromStartToDoneOnTheRecordedStream() async throws {
        let (m, e, clock, rec) = try await ovScanned("with-rows")
        #expect(!m.dryRun && !m.showsDryRunSwitch)
        // Take the selection to exactly what the recorded request names: one item and three rows.
        for n in [2, 3, 4] { m.toggle(ovItemBody(m, n)) }
        m.toggleStartupRow("r7")
        #expect(m.selection.selected == [ovItem(1)] && m.tickedRows.map(\.id) == ["r4", "r5", "r6"])
        #expect(m.mainButtonLabel == "Clean \(SizeText.format(4096)) and Remove 3 Startup Items")

        await m.clean()
        guard case .confirm(let c) = m.state else { Issue.record("not confirm: \(m.state)"); return }
        // The one confirmation is made from the plan: storage facts and each row by name and program.
        #expect(c.title == "Clean \(SizeText.format(4096)) and remove 3 startup items?")
        #expect(c.buttonLabel == "Clean \(SizeText.format(4096)) and Remove 3 Startup Items")
        #expect(c.storage?.count == 1 && c.storage?.deleted.count == 1)
        #expect(c.startup.map(\.row) == ["r4", "r5", "r6"])
        let lines = c.lines
        #expect(lines.contains("Deleted: 1 item (\(SizeText.format(4096))). Not moved to the Trash, so it cannot be put back."))
        #expect(lines.contains("com.example.gone1: /usr/local/bin/missing1"))
        #expect(lines.contains("com.example.gone2: /usr/local/bin/missing2"))
        #expect(lines.contains("com.example.zsecret: /usr/local/bin/missing4"))
        #expect(!lines.joined().contains("com.gone.helper"))
        // Nothing runs before the yes, and the yes is armed a moment later.
        #expect(requestsOf(e, "execute").isEmpty && !m.canConfirmPlan)
        await m.confirmPlan()
        #expect(requestsOf(e, "execute").isEmpty && m.state == .confirm(c))
        clock.advance(1)
        m.refreshArming()
        await m.confirmPlan()

        guard case .done(let r) = m.state else { Issue.record("not done: \(m.state)"); return }
        #expect(!r.dryRun && !r.isPartial && r.storage.deleted == 1 && r.storage.results.count == 1)
        #expect(r.startup.map(\.state) == ["done", "done", "done"] && r.startupTotals == StartupTotals(removed: 3))
        #expect(r.startup.map(\.name) == ["com.example.gone1", "com.example.gone2", "com.example.zsecret"])
        #expect(r.storage.freeBefore?.raw == 1000 && r.storage.freeAfter?.raw == 2000)
        #expect(OverviewText.doneTitle(r) == "Clean finished")
        let done = OverviewText.doneLines(r)
        #expect(done.contains("3 startup items were moved to your Trash."))
        #expect(done.contains("Free space: \(SizeText.format(1000)) before, \(SizeText.format(2000)) after."))

        // The three requests are the ones the engine recorded, field for field.
        #expect(e.requests.count == 3)
        #expect(ovSame(ovEncoded(e.requests[0], id: "2"), rec.requests["2"]))
        #expect(ovSame(ovEncoded(e.requests[1], id: "3"), rec.requests["3"]))
        #expect(ovSame(ovEncoded(e.requests[2], id: "4"), rec.requests["4"]))
        #expect(e.requests[2] == .overviewExecute(plan: ovPlanID, dryRun: false, startupCount: 3))

        // Back to the summary takes out what was done: display arithmetic, no new scan.
        m.backToSummary()
        #expect(m.state == .summary && m.afterCleaning)
        #expect(!m.items.contains { $0.id == ovItem(1) } && m.startupRows.map(\.id) == ["r2", "r7"])
        #expect(m.cards[0].detail == "3 items")
        #expect(m.cards[5].headline == "2 broken startup items")
        #expect(e.requests.count == 3)
    }

    @Test func aStorageOnlyCleanSendsNoStartupFields() async throws {
        let (m, e, clock, rec) = try await ovScanned("storage-only")
        for n in [2, 3, 4] { m.toggle(ovItemBody(m, n)) }
        m.toggleStartup()
        #expect(m.tickedRows.isEmpty && m.mainButtonLabel == "Clean \(SizeText.format(4096))")
        await ovCleanReal(m, clock)
        guard case .done(let r) = m.state else { Issue.record("not done: \(m.state)"); return }
        #expect(r.startup.isEmpty && r.storage.deleted == 1 && r.startupTotals == StartupTotals())
        #expect(ovSame(ovEncoded(e.requests[1], id: "3"), rec.requests["3"]))
        #expect(ovSame(ovEncoded(e.requests[2], id: "4"), rec.requests["4"]))
        #expect(e.requests[2] == .overviewExecute(plan: ovPlanID, dryRun: false, startupCount: nil))
        #expect(!OverviewText.confirmLines(OverviewConfirmation(storage: CleanPrompt(items: [ovItemBody(m, 1)]), startup: [],
                                                                rejectedStorage: [], rejectedStartup: [])).joined().contains("startup"))
    }

    @Test func aDryRunInDeveloperModeShowsWouldAndNeverRemoved() async throws {
        let (m, e, _, _) = try await ovScanned("refused", dev: true)
        #expect(m.dryRun && m.showsDryRunSwitch)
        #expect(m.mainButtonLabel.hasPrefix("Dry Run: "))
        await m.clean()
        // A dry run asks no confirmation: it plans and runs.
        guard case .done(let r) = m.state else { Issue.record("not done: \(m.state)"); return }
        #expect(e.requests.map(\.type) == ["scan", "plan", "execute"])
        #expect(e.requests[2] == .overviewExecute(plan: ovPlanID, dryRun: true, startupCount: nil))
        #expect(r.dryRun && r.startup.map(\.state) == ["would", "would"])
        #expect(r.startupTotals == StartupTotals(wouldRemove: 2) && r.startupTotals?.removed == 0)
        for o in r.startup { #expect(o.text.hasSuffix("would be moved to your Trash and stopped.") && o.dryRun) }
        let text = OverviewText.doneLines(r).joined(separator: "\n") + r.startup.map(\.text).joined(separator: "\n")
        #expect(!text.contains("removed"), text)
        #expect(OverviewText.doneTitle(r) == "Dry run finished")
        // The plan's refusals are shown with their reasons, not dropped.
        #expect(r.storage.rejections.map(\.reason) == ["not-in-scope", "needs-confirmation"])
        #expect(r.startupRejections.map(\.row) == ["r3", "r2", "r1", "r99"])
        #expect(r.startupRejections.map(\.reason) == ["not-broken", "not-removable", "not-broken", "unknown-row"])
        #expect(r.startupRejections[1].text == "Preen leaves it alone: it belongs to macOS or an Apple app.")
        #expect(r.startupRejections[0].name == "com.example.alpha")
        // A dry run never takes anything out of the figures.
        m.backToSummary()
        #expect(!m.afterCleaning && m.startupRows.count == 5 && m.items.count == 6)
    }

    @Test func theRefusalsAreWordedInThePlanWithoutCodes() async throws {
        // The same recorded plan, shown as the confirmation of a real run.
        let (m, _, _, _) = try await ovScanned("refused")
        await m.clean()
        guard case .confirm(let c) = m.state else { Issue.record("not confirm: \(m.state)"); return }
        #expect(c.startup.map(\.row) == ["r6", "r4"])
        let lines = c.rejectionLines
        #expect(lines.count == 6)
        #expect(lines.contains { $0.contains("Preen leaves it alone") })
        #expect(lines.contains { $0.hasSuffix("It belongs to a part that the Overview does not clean. Clean it on its own screen.") })
        #expect(lines.contains { $0.hasSuffix("It needs a yes of its own, which was not given.") })
        #expect(lines.contains { $0.hasSuffix("It is not broken, so it was left out.") })
        #expect(lines.contains { $0.hasSuffix("It is no longer in the list, so it was left out.") })
        for l in lines { #expect(!l.contains("not-in-scope") && !l.contains("not-removable") && !l.contains("unknown-row")) }
        m.backFromConfirm()
        #expect(m.state == .summary)
    }

    @Test func aRowThatChangedIsReportedAndTheNextRowStillRuns() async throws {
        let (m, e, clock, rec) = try await ovScanned("changed", plan: "3", execute: "5")
        m.toggleReady()
        m.toggleStartupRow("r6"); m.toggleStartupRow("r7")
        #expect(m.selection.selected.isEmpty && m.mainButtonLabel == "Remove 2 Broken Startup Items")
        await ovCleanReal(m, clock)
        guard case .done(let r) = m.state else { Issue.record("not done: \(m.state)"); return }
        #expect(ovSame(ovEncoded(e.requests[1], id: "3"), rec.requests["3"]))
        #expect(ovSame(ovEncoded(e.requests[2], id: "5"), rec.requests["5"]))
        #expect(r.startup.map(\.state) == ["refused", "done"] && r.startupTotals == StartupTotals(removed: 1, refused: 1))
        #expect(r.startup[0].text == "com.example.gone1 was not changed. The item is not the one that was listed: it, its file, its app or its state changed.")
        #expect(r.startup[1].text == "com.example.gone2 was moved to your Trash.")
        let lines = OverviewText.doneLines(r)
        #expect(lines.contains("1 startup item was moved to your Trash."))
        #expect(lines.contains("1 startup item not changed because it changed or is locked."))
        m.backToSummary()
        // Only the row that was removed leaves the summary; the one that changed stays.
        #expect(m.startupRows.map(\.id) == ["r2", "r4", "r6", "r7"])
    }

    @Test func aCountThatIsNotThePlansOwnIsRefusedAndSaidInWords() async throws {
        // The plan request answered with confirm-mismatch (stream "count", request 3).
        do {
            let (m, _, _, _) = try await ovScanned("count", plan: "3", execute: nil)
            await m.clean()
            guard case .failed(let message, _) = m.state else { Issue.record("not failed: \(m.state)"); return }
            #expect(message == "The number of startup items did not match the number you were shown, so nothing was changed. Scan again.")
        }
        // A startup list that is not the Overview's: a new scan is needed.
        do {
            let (m, _, _, _) = try await ovScanned("count", plan: "4", execute: nil)
            await m.clean()
            #expect(m.state == .needsNewScan(.startupListOld))
            #expect(OverviewText.newScanText(.startupListOld) == "The startup list is out of date, so nothing was changed. Scan again.")
        }
        // A real run with another count: nothing ran, and the plan is spent.
        do {
            let (m, e, clock, _) = try await ovScanned("count", plan: "5", execute: "6")
            await ovCleanReal(m, clock)
            guard case .failed(let message, _) = m.state else { Issue.record("not failed: \(m.state)"); return }
            #expect(message.hasPrefix("The number of startup items did not match"))
            #expect(requestsOf(e, "execute").count == 1)
        }
        // A plan that was already used.
        do {
            let (m, _, clock, _) = try await ovScanned("count", plan: "5", execute: "7")
            await ovCleanReal(m, clock)
            #expect(m.state == .needsNewScan(.planExpired))
        }
    }

    @Test func everyRefusalOfTheRecordedStreamsHasAPlainSentence() throws {
        let root = try #require(ovRoot(), "repo root not found")
        let dir = root.appendingPathComponent("core/serve/testdata/overview")
        var codes = Set<String>()
        for f in try FileManager.default.contentsOfDirectory(atPath: dir.path).filter({ $0.hasSuffix(".out.jsonl") }) {
            let text = try String(contentsOf: dir.appendingPathComponent(f), encoding: .utf8)
            for line in text.split(separator: "\n") {
                guard case .error(let e) = try EngineEvent.decode(line: Data(ovFill(String(line)).utf8)) else { continue }
                codes.insert(e.code)
                let sentence = OverviewText.errorText(code: e.code, message: e.message)
                #expect(!sentence.contains(e.code), "\(e.code): \(sentence)")
                #expect(sentence.hasSuffix(".") && sentence.count > 20, "\(e.code): \(sentence)")
            }
        }
        #expect(codes.isSuperset(of: ["bad-request", "unknown-target", "not-overview-session", "empty", "unknown-session",
                                      "confirm-mismatch", "unknown-snapshot", "plan-used"]))
        for code in ["busy", "scan-failed", "scan-expired", "plan-expired", "unknown-plan", "removal-mismatch", "run-failed",
                     "cancelled", "unsupported", "plan-failed", "something-new"] {
            let s = OverviewText.errorText(code: code, message: "")
            // A code that is a word on its own may appear as that word; one written with hyphens never does.
            #expect(s.hasSuffix(".") && (!code.contains("-") || !s.contains(code)), "\(code): \(s)")
        }
        for reason in ["not-in-scope", "needs-confirmation", "owner-running", "partial", "policy", "protected", "shared"] {
            let s = OverviewText.rejectionText(reason: reason, detail: "")
            #expect(s.hasSuffix(".") && (!reason.contains("-") || !s.contains(reason)), "\(reason): \(s)")
        }
    }

    @Test func aScanThatIsTooOldCannotBeCleanedFrom() async throws {
        let (m, e, clock, _) = try await ovScanned("with-rows")
        clock.advance(enginePlanLimit + 1)
        await m.clean()
        #expect(m.state == .needsNewScan(.scanTooOld))
        #expect(OverviewText.newScanText(.scanTooOld) == "This scan is too old to clean from. Scan again.")
        #expect(requestsOf(e, "plan").isEmpty)
    }

    @Test func aPlanWhoseTimeRanOutIsNotRun() async throws {
        let (m, e, clock, rec) = try await ovScanned("with-rows")
        // The engine says the plan lives 30 seconds, as it does when its startup list is older.
        var events = rec.events["3"] ?? []
        for i in events.indices {
            if case .planReady(var p) = events[i] { p.expiresInSeconds = 30; events[i] = .planReady(p) }
        }
        e.script("plan", events.map { Step.event($0) })
        await m.clean()
        guard case .confirm = m.state else { Issue.record("not confirm: \(m.state)"); return }
        clock.advance(31)
        m.refreshArming()
        await m.confirmPlan()
        #expect(m.state == .needsNewScan(.planExpired))
        #expect(OverviewText.newScanText(.planExpired) == "The plan was too old to run, so nothing was changed. Scan again.")
        #expect(requestsOf(e, "execute").isEmpty)
        // Inside its time the same plan runs.
        let (n, f, clock2, _) = try await ovScanned("with-rows")
        await ovCleanReal(n, clock2)
        #expect(requestsOf(f, "execute").count == 1)
    }

    @Test func aRunThatEndsInAnErrorAfterRowsRanIsAPartlyFinishedRun() async throws {
        let (m, e, clock, _) = try await ovScanned("with-rows")
        func row(_ id: String, _ label: String, _ state: String) -> Step {
            .event(.startupResult(StartupResultEvent(requestID: "x", snapshot: ovSnapshot, row: id, label: label, state: state,
                                                      reason: state == "not-run" ? "log-failed" : "")))
        }
        e.script("execute", [row("r4", "com.example.gone1", "done"), row("r5", "com.example.gone2", "done"),
                             row("r6", "com.example.zsecret", "not-run"),
                             .event(.runDone(RunDoneEvent(requestID: "x", summary: SummaryBody(), error: ErrorBody(code: "run-failed", message: "the operations log could not be written"),
                                                          startup: StartupTotals(removed: 2, notRun: 1))))])
        m.toggleStartupRow("r7")
        await ovCleanReal(m, clock)
        guard case .done(let r) = m.state else { Issue.record("not done: \(m.state)"); return }
        #expect(r.isPartial && r.startupTotals == StartupTotals(removed: 2, notRun: 1))
        #expect(OverviewText.doneTitle(r) == "The clean stopped early")
        #expect(r.warning == "The clean stopped early. The clean could not run. The operations log could not be written. What is listed here is what happened before it stopped.")
        let lines = OverviewText.doneLines(r)
        #expect(lines.contains("2 startup items were moved to your Trash."))
        #expect(lines.contains("1 startup item was not reached."))
        #expect(r.startup[2].text.hasPrefix("com.example.zsecret was not reached.") && r.startup[2].text.contains("operations log"))
        // What did go is taken out; what was not reached stays.
        m.backToSummary()
        #expect(m.startupRows.map(\.id) == ["r2", "r6", "r7"])
    }

    @Test func aRunWhoseConnectionEndsShowsWhatRanAndIsNeverResumed() async throws {
        let (m, e, clock, _) = try await ovScanned("with-rows")
        e.script("execute", [.event(.startupResult(StartupResultEvent(requestID: "x", snapshot: ovSnapshot, row: "r4",
                                                                      label: "com.example.gone1", state: "done"))), .hold])
        m.toggleStartupRow("r7")
        await m.clean()
        clock.advance(1)
        m.refreshArming()
        let t = Task { await m.confirmPlan() }
        await waitUntil { if case .running(let d, _, _, _) = m.state { d == 1 } else { false } }
        e.exitEngine(EngineExit(status: 1))
        await finish(t)
        guard case .done(let r) = m.state else { Issue.record("not done: \(m.state)"); return }
        #expect(r.isPartial && r.startup.map(\.row) == ["r4"])
        #expect(r.interrupted?.hasPrefix("The engine stopped unexpectedly (exit status 1).") == true)
        #expect(r.interrupted?.contains("is not resumed") == true)
    }

    @Test func aReportOfTheWrongKindOfRunIsNeverShownAsDone() async throws {
        // A dry run was asked for, and a row comes back as done: it is not a removed row.
        let (m, e, _, _) = try await ovScanned("refused", dev: true)
        e.script("execute", [.event(.startupResult(StartupResultEvent(requestID: "x", snapshot: ovSnapshot, row: "r4",
                                                                      label: "com.example.gone1", state: "done", dryRun: false)))])
        await m.clean()
        guard case .done(let r) = m.state else { Issue.record("not done: \(m.state)"); return }
        #expect(r.interrupted?.hasPrefix("A dry run was asked for, but the engine reported a real run.") == true)
        #expect(r.startup.isEmpty)
    }

    @Test func aPlanThatDeletesForGoodOrAddsSomethingIsNeverShown() async throws {
        let (m, e, _, _) = try await ovScanned("with-rows")
        e.script("plan", [.event(.planReady(PlanReadyEvent(requestID: "x", plan: "p", accepted: [AcceptedBody(item: ovItem(1), action: "delete-permanently")],
                                                           removal: "delete-permanently")))])
        await m.clean()
        guard case .failed(let message, _) = m.state else { Issue.record("not failed: \(m.state)"); return }
        #expect(message.contains("deletes for good"))
        m.startOver()
        await m.scan()
        e.script("plan", [.event(.planReady(PlanReadyEvent(requestID: "x", plan: "p", accepted: [AcceptedBody(item: "not-asked", action: "delete")])))])
        await m.clean()
        guard case .failed(let other, _) = m.state else { Issue.record("not failed: \(m.state)"); return }
        #expect(other.contains("not asked for"))
        #expect(requestsOf(e, "execute").isEmpty)
    }

    @Test func anItemThatAsksFirstIsAskedAboutBeforeThePlan() async throws {
        let (m, e, clock, _) = try await ovScanned("with-rows")
        let ai = ovItemBody(m, 0)
        m.toggle(ai)
        #expect(m.isSelected(ai))
        await m.clean()
        // The question comes first; nothing is sent yet.
        #expect(m.currentConfirmation?.itemID == ai.id && requestsOf(e, "plan").isEmpty && m.isBusy)
        await m.answerConfirmation(itemID: ai.id, yes: true)
        #expect(m.currentConfirmation != nil && requestsOf(e, "plan").isEmpty, "a yes before the question is armed is refused")
        clock.advance(1)
        m.refreshArming()
        e.script("plan", [.event(.planReady(PlanReadyEvent(requestID: "x", plan: ovPlanID,
                                                           accepted: [AcceptedBody(item: ai.id, action: "trash"), AcceptedBody(item: ovItem(1), action: "delete")],
                                                           startup: PlanStartupBody())))])
        await m.answerConfirmation(itemID: ai.id, yes: true)
        guard case .overviewPlan(_, let ids, let confirmed, let startup) = e.requests.last(where: { $0.type == "plan" }) ?? .free else {
            Issue.record("no plan request"); return
        }
        #expect(ids.contains(ai.id) && confirmed == [ai.id: true] && startup?.rows.count == 4)
        guard case .confirm(let c) = m.state else { Issue.record("not confirm: \(m.state)"); return }
        #expect(c.storage?.trashed.count == 1 && c.storage?.deleted.count == 1)
        #expect(c.lines.contains { $0.hasPrefix("Moved to the Trash: 1 item") })
    }

    @Test func aNoToAnItemThatAsksFirstUnticksIt() async throws {
        let (m, e, clock, _) = try await ovScanned("with-rows")
        let ai = ovItemBody(m, 0)
        m.toggle(ai)
        await m.clean()
        clock.advance(1)
        m.refreshArming()
        await m.answerConfirmation(itemID: ai.id, yes: false)
        #expect(!m.isSelected(ai))
        guard case .overviewPlan(_, let ids, let confirmed, _) = e.requests.last(where: { $0.type == "plan" }) ?? .free else {
            Issue.record("no plan request"); return
        }
        #expect(!ids.contains(ai.id) && confirmed.isEmpty)
    }

    @Test func theTrashIsSaidToBeEmptiedWithItsCountAndSize() async throws {
        let (m, e, _, _) = try await ovScanned("with-rows")
        var trash = ovItemBody(m, 2)
        trash.group = "trash"
        m.items = m.items.map { $0.id == trash.id ? trash : $0 }
        e.script("plan", [.event(.planReady(PlanReadyEvent(requestID: "x", plan: ovPlanID,
                                                           accepted: [AcceptedBody(item: trash.id, action: "delete")],
                                                           startup: PlanStartupBody())))])
        await m.clean()
        guard case .confirm(let c) = m.state else { Issue.record("not confirm: \(m.state)"); return }
        #expect(c.lines.contains("Emptied from the Trash: 1 item (\(SizeText.format(4096))). This cannot be undone."))
    }

    @Test func theDryRunSwitchShowsOnlyInDeveloperMode() async throws {
        let (real, _, _, _) = try await ovScanned("scan")
        #expect(!real.dryRun && !real.showsDryRunSwitch && !real.canChangeDryRun)
        #expect(!real.setDryRun(true) && !real.dryRun)
        #expect(!real.mainButtonLabel.contains("Dry Run"))
        let (dev, _, _, _) = try await ovScanned("scan", dev: true)
        #expect(dev.dryRun && dev.showsDryRunSwitch && dev.canChangeDryRun)
        #expect(dev.setDryRun(false) && !dev.dryRun && !dev.mainButtonLabel.contains("Dry Run"))
    }

    @Test func aBusyEngineGivesTheSummaryBackWithAnExplanation() async throws {
        let (m, e, _, _) = try await ovScanned("with-rows")
        e.script("plan", [.event(.error(ErrorEvent(requestID: "x", code: "busy", message: "engine is busy")))])
        await m.clean()
        #expect(m.state == .summary && m.notice == "Something else is running in Preen. Wait until it is finished, then try again.")
        #expect(m.canRun)
    }
}

// MARK: Review into a module with the same session

@MainActor
@Suite(.timeLimit(.minutes(2))) struct OverviewAdoptionTests {
    private func app(_ e: ScriptedEngine, _ rec: OvRecording, clock: Clock = Clock()) async throws -> AppModel {
        e.helloResult = .success(try #require(rec.hello))
        ovScript(e, rec)
        let a = AppModel(client: e, now: { clock.date }, preferences: Preferences(store: MemoryPreferenceStore()))
        await a.start()
        await a.overview?.scan()
        return a
    }

    @Test func aStorageModuleShowsTheOverviewsItemsWithNoNewScan() async throws {
        let rec = try ovRecording("with-rows")
        let e = ScriptedEngine()
        let a = try await app(e, rec)
        let o = try #require(a.overview)
        let scans = e.requests.filter { $0.type == "scan" }.count
        #expect(a.openFromOverview(module: "cleanup") == .opened)
        let m = try #require(a.modules.first { $0.id == "cleanup" })
        #expect(a.selectedModuleID == "cleanup")
        #expect(m.state == .results && m.isFromOverview && !m.hasCleanAction)
        #expect(m.items.map(\.id) == [ovItem(1), ovItem(2), ovItem(4)])
        #expect(m.groupRows.map(\.id).contains("user-caches"))
        #expect(m.groupRows.first { $0.id == "user-caches" }?.itemCount == 2)
        #expect(m.isScanExpired == false && m.fromOverviewLine?.hasPrefix("From the Overview scan at ") == true)
        // No scan request was sent for it.
        #expect(e.requests.filter { $0.type == "scan" }.count == scans)
        #expect(!e.requests.contains(.scan(modules: ["cleanup"])))
        // A tick on the module is the Overview's tick.
        let before = o.selectedSize
        m.toggle(m.items[0])
        #expect(o.selectedSize == before - 4096 && !o.isSelected(m.items[0]) && m.selected == o.selection.selected)
        // The module has no clean action of its own.
        let requests = e.requests.count
        await m.clean()
        #expect(e.requests.count == requests && m.state == .results && m.cleanPrompt == nil)
        // A group opens its review.
        #expect(a.openFromOverview(module: "cleanup", group: "user-logs") == .opened && m.state == .review(group: "user-logs"))
        // Start Over leaves the mode and keeps the Overview's selection.
        m.startOver()
        #expect(m.state == .start && !m.isFromOverview && m.hasCleanAction && m.items.isEmpty)
        #expect(o.selectedCount == 3)
        a.backToOverview()
        #expect(a.overviewSelected)
    }

    @Test func applicationsKeepsItsOwnRunAndItsResultsGoBack() async throws {
        let rec = try ovRecording("with-rows")
        let e = ScriptedEngine()
        let a = try await app(e, rec)
        let o = try #require(a.overview)
        #expect(a.openFromOverview(module: "applications", group: "unused") == .opened)
        let m = try #require(a.modules.first { $0.id == "applications" })
        #expect(m.isFromOverview && m.hasCleanAction && m.appFilter == .unused)
        #expect(m.appEntries.count == 1 && m.items.map(\.id) == [ovItem(5)])
        // Its selection is its own: a tick there does not touch the Overview's.
        #expect(o.selectedCount == 4)
        #expect(m.adoption?.onRunResults != nil && m.adoption?.selection == nil)
        // A dry run changes nothing in the Overview.
        m.adoption?.onRunResults?([ItemOutcome(itemID: ovItem(5), path: "", state: "trashed", reason: "", bytes: 1, trashedTo: "")], true)
        #expect(o.items.contains { $0.id == ovItem(5) } && !o.afterCleaning)
        // A real run's done items are taken out.
        m.adoption?.onRunResults?([ItemOutcome(itemID: ovItem(5), path: "", state: "trashed", reason: "", bytes: 1, trashedTo: "")], false)
        #expect(!o.items.contains { $0.id == ovItem(5) } && o.afterCleaning)
        #expect(a.openFromOverview(module: "applications", group: "leftovers") == .opened && m.appFilter == .leftovers)
    }

    @Test func startupShowsTheSnapshotOfTheScanAndOpensOnTheBrokenFilter() async throws {
        let rec = try ovRecording("with-rows")
        let e = ScriptedEngine()
        let a = try await app(e, rec)
        let s = try #require(a.startup)
        #expect(a.openFromOverview(module: "startup", group: "broken") == .opened)
        #expect(a.startupSelected && s.snapshot?.id == ovSnapshot && s.filter == .broken)
        #expect(s.snapshot?.rows.count == 7 && s.fromOverviewAt != nil)
        await s.screenAppeared()
        #expect(!e.requests.contains(.startup), "no new read")
        #expect(s.removableBrokenRows.map(\.id) == ["r4", "r5", "r6", "r7"] || Set(s.removableBrokenRows.map(\.id)) == ["r4", "r5", "r6", "r7"])
        // The next time the screen appears it reads, as it always does.
        e.script("startup", [.event(.startup(StartupEvent(requestID: "x", snapshot: "fresh", rows: [])))])
        s.screenLeft()
        await s.screenAppeared()
        #expect(e.requests.filter { $0 == .startup }.count == 1 && s.fromOverviewAt == nil)
    }

    @Test func aBusyModuleRefusesAndKeepsWhatItHas() async throws {
        let rec = try ovRecording("with-rows")
        let e = ScriptedEngine()
        let a = try await app(e, rec)
        let m = try #require(a.modules.first { $0.id == "cleanup" })
        e.script("scan", [.hold])
        let t = Task { await m.scan() }
        await waitUntil { if case .scanning = m.state { true } else { false } }
        let r = a.openFromOverview(module: "cleanup")
        guard case .busy(let text) = r else { Issue.record("not busy: \(r)"); return }
        #expect(text == "Junk Files is busy with a scan or a clean of its own. Wait until it is finished.")
        #expect(a.overviewNotice == text && !m.isFromOverview && a.overviewSelected)
        e.onCancel = [scanDone(state: "cancelled")]
        await m.cancel()
        await finish(t)
        // Nothing opens before a finished Overview scan, or for a screen that is not there.
        #expect(a.openFromOverview(module: "nope") == .unavailable)
    }

    @Test func aNewOverviewScanSendsTheModulesBackToStart() async throws {
        let rec = try ovRecording("with-rows")
        let e = ScriptedEngine()
        let a = try await app(e, rec)
        let o = try #require(a.overview)
        #expect(a.openFromOverview(module: "cleanup") == .opened)
        let m = try #require(a.modules.first { $0.id == "cleanup" })
        a.backToOverview()
        e.script("scan", rec.steps("2"))
        await o.scan()
        #expect(m.state == .start && !m.isFromOverview && m.items.isEmpty)
        #expect(o.state == .summary)
    }

    @Test func theOverviewCountsAsBusyAndAsARealRun() async throws {
        let rec = try ovRecording("with-rows")
        let e = ScriptedEngine()
        e.helloResult = .success(try #require(rec.hello))
        let clock = Clock()
        let a = AppModel(client: e, now: { clock.date }, preferences: Preferences(store: MemoryPreferenceStore()))
        await a.start()
        let o = try #require(a.overview)
        #expect(!a.anyBusy && a.quitDecision == .quitNow)
        e.script("scan", [.event(ovStep("cleanup", "running")), .hold])
        let t = Task { await o.scan() }
        await waitUntil { o.state == .scanning }
        #expect(a.anyBusy && a.accessScreen == .none && a.quitDecision == .quitNow)
        e.onCancel = [scanDone(state: "cancelled")]
        await o.cancel()
        await finish(t)
        #expect(!a.anyBusy)
        // A real run asks before the app quits; a dry run does not.
        ovScript(e, rec)
        await o.scan()
        await o.clean()
        clock.advance(1)
        o.refreshArming()
        e.script("execute", [.hold])
        let run = Task { await o.confirmPlan() }
        await waitUntil { if case .running(_, _, _, let dry) = o.state { !dry } else { false } }
        #expect(a.anyBusy && a.quitDecision == .askToStop)
        e.onCancel = []
        e.push(.runDone(RunDoneEvent(requestID: "x", summary: SummaryBody())))
        e.finishHeld()
        await finish(run)
        #expect(!a.anyBusy)
    }
}

// MARK: The Unused filter

@MainActor
@Suite(.timeLimit(.minutes(2))) struct UnusedFilterTests {
    @Test func theRecordedBundleIsMarkedUnusedAndTheFilterListsIt() throws {
        let rec = try ovRecording("with-rows")
        var bundles: [ItemBody] = []
        for ev in rec.events["2"] ?? [] { if case .item(let i) = ev, i.item.part == "bundle" { bundles.append(i.item) } }
        #expect(bundles.count == 1 && bundles[0].unused)
        let entries = AppList.entries(items: bundles, filter: .unused, sort: .name, now: Date(timeIntervalSince1970: 0))
        // The date the model reads is not the clock: the field decides, whatever `now` is.
        #expect(entries.count == 1)
        var plain = bundles
        plain[0].unused = false
        #expect(AppList.entries(items: plain, filter: .unused, sort: .name).isEmpty)
    }
}
