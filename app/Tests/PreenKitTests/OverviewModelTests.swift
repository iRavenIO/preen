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
func ovModel(_ e: ScriptedEngine, rec: OvRecording? = nil, clock: Clock = Clock(), dev: Bool = false,
             prefs: Preferences? = nil) -> OverviewModel {
    let m = OverviewModel(client: e, modules: rec?.hello?.modules ?? [HelloModule(id: "cleanup", title: "Cleanup"), HelloModule(id: "developer", title: "Developer")],
                          now: { clock.date },
                          preferences: prefs ?? (dev ? kitDevPrefs() : Preferences(store: MemoryPreferenceStore())))
    m.ownerCheck = FakeOwnerCheck(.approved)
    return m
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
        #expect(names.count == 9)
        var checked = 0
        for n in names {
            let text = try String(contentsOf: dir.appendingPathComponent(n), encoding: .utf8)
            for line in text.split(separator: "\n") where !line.isEmpty && !line.hasPrefix("#") {
                let o = try #require(try JSONSerialization.jsonObject(with: Data(ovFill(String(line)).utf8)) as? [String: Any])
                let id = o["request_id"] as? String ?? ""
                let req: EngineRequest?
                switch o["type"] as? String {
                case "scan" where o["overview"] as? Bool == true && o["modules"] == nil && o["only"] != nil:
                    req = .overviewScanPart(only: o["only"] as? [String] ?? [], base: o["base"] as? String ?? "")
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
            try await stop(client)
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
        // Choosing the Overview asks nothing of the engine by itself; the agent log reads its state with the app.
        #expect(with.requests.allSatisfy { $0 == .status || $0 == .agentlogState || $0 == .agentlogHeld })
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
        #expect(cards[0].headline == "4 items are safe to clean" && cards[0].detail == nil)
        #expect(cards[0].lines.map(\.text) == ["Junk Files: \(k) (3 items)", "Code and Builds: \(k) (1 item)"])
        #expect(cards[1].headline == "\(k) to look at")
        #expect(cards[1].lines.map(\.text) == ["Hugging Face: \(k), asks first, goes to the Trash"])
        #expect(cards[2].headline == "No app unused for six months")
        #expect(cards[3].headline == "No leftovers of removed apps")
        #expect(cards[4].headline == "No app you could quit holds much memory")
        #expect(cards[5].headline == "5 broken startup items" && cards[5].detail == "4 can be removed here; 1 can only be listed")
        // No engine code, job argument or environment is on any card.
        for c in cards { for t in [c.headline, c.detail ?? "", c.note ?? ""] + c.lines.map(\.text) { #expect(!t.contains("never-auto") && !t.contains("step-failed")) } }
        #expect(m.mainButtonLabel == "Clean \(SizeText.format(4 * 4096)) and 4 More Items")
        #expect(m.selectionLine == "4 items and 4 startup items selected")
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
        #expect(message.hasPrefix("Preen's helper did not accept the request."))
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

    @Test func anOldLibraryAddsNothingToTheRisingFigures() async throws {
        let e = ScriptedEngine()
        e.script("scan", [.event(ovStep("cleanup", "running")), .hold])
        let m = ovModel(e)
        let t = Task { await m.scan() }
        await waitUntil { m.steps.first?.state == .running }
        e.push(.item(ItemEvent(requestID: "x", item: item("o", size: 300_000, pre: false, blocked: ItemBody.oldLibrary))))
        e.push(.item(ItemEvent(requestID: "x", item: item("a", size: 7))))
        await waitUntil { m.steps.first?.items == 2 }
        #expect(m.line(for: m.steps[0]) == "Found 2 items, 7 bytes" && m.scanBytes == 7)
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
        #expect(message == "Preen's helper ended the scan without an answer.")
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
        #expect(message == "Preen's helper stopped unexpectedly. Restart it to go on.")
        m.startOver()
        #expect(m.state == .start)
    }
}

// MARK: The main button, the plan and the one confirmation

@MainActor
@Suite(.timeLimit(.minutes(2))) struct OverviewCleanTests {
    @Test func aRealCleanTellsTheWindowWhenItIsDone() async throws {
        let (m, _, clock, _) = try await ovScanned("with-rows")
        var told = 0
        m.onCleanDone = { told += 1 }
        for n in [2, 3, 4] { m.toggle(ovItemBody(m, n)) }
        m.toggleStartupRow("r7")
        await m.clean()
        #expect(told == 0)
        clock.advance(1)
        m.refreshArming()
        await m.confirmPlan()
        guard case .done(let r) = m.state else { Issue.record("not done: \(m.state)"); return }
        #expect(!r.dryRun && told == 1)
    }

    @Test func aFullRunFromStartToDoneOnTheRecordedStream() async throws {
        let (m, e, clock, rec) = try await ovScanned("with-rows")
        #expect(!m.dryRun && !m.showsDryRunSwitch)
        // Take the selection to exactly what the recorded request names: one item and three rows.
        for n in [2, 3, 4] { m.toggle(ovItemBody(m, n)) }
        m.toggleStartupRow("r7")
        #expect(m.selection.selected == [ovItem(1)] && m.tickedRows.map(\.id) == ["r4", "r5", "r6"])
        #expect(m.mainButtonLabel == "Clean \(SizeText.format(4096)) and 3 More Items")

        await m.clean()
        guard case .confirm(let c) = m.state else { Issue.record("not confirm: \(m.state)"); return }
        // The one confirmation is made from the plan: storage facts and each row by name and program.
        #expect(c.title == "Clean \(SizeText.format(4096)) and remove 3 startup items?")
        #expect(c.buttonLabel == "Clean \(SizeText.format(4096)) and 3 More Items")
        #expect(c.storage?.count == 1 && c.storage?.deleted.count == 1)
        #expect(c.startup.map(\.row) == ["r4", "r5", "r6"])
        let lines = c.lines
        #expect(lines.contains("1 item (\(SizeText.format(4096))) is deleted"))
        #expect(lines.contains("It does not go to the Trash and cannot be put back."))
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
        #expect(m.cards[0].headline == "3 items are safe to clean")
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
        #expect(m.mainButtonLabel.hasPrefix("Dry Run "))
        await m.clean()
        // A dry run asks no confirmation: it plans and runs.
        guard case .done(let r) = m.state else { Issue.record("not done: \(m.state)"); return }
        #expect(e.requests.map(\.type) == ["scan", "plan", "execute"])
        #expect(e.requests[2] == .overviewExecute(plan: ovPlanID, dryRun: true, startupCount: nil))
        #expect(r.dryRun && r.startup.map(\.state) == ["would", "would"])
        #expect(r.startupTotals == StartupTotals(wouldRemove: 2) && r.startupTotals?.removed == 0)
        for o in r.startup { #expect(o.text.hasSuffix("would be moved to your Trash and stopped.") && o.dryRun) }
        let text = OverviewText.doneLines(r).joined(separator: "\n") + r.startup.map(\.text).joined(separator: "\n")
        #expect(text.contains("Dry run: nothing was removed."))
        #expect(!text.replacingOccurrences(of: "nothing was removed", with: "").contains("removed"), Comment(rawValue: text))
        // Two items and four startup rows the plan refused are problems the title counts.
        #expect(r.problemCount == 6 && OverviewText.doneTitle(r) == "Dry run finished. \(r.leftAloneCount) items would be left alone.")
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
        #expect(lines.contains { $0.hasSuffix("It belongs to a part that this clean does not cover, so it was left alone. Clean it on its own screen.") })
        #expect(lines.contains { $0.hasSuffix("It needs a yes of its own, and none was given, so it was left alone.") })
        #expect(lines.contains { $0.hasSuffix("It is not broken, so it was left alone.") })
        #expect(lines.contains { $0.hasSuffix("It is no longer in the list, so it was left alone.") })
        for l in lines { #expect(!l.contains("not-in-scope") && !l.contains("not-removable") && !l.contains("unknown-row")) }
        m.backFromConfirm()
        #expect(m.state == .summary)
    }

    @Test func aRowThatChangedIsReportedAndTheNextRowStillRuns() async throws {
        let (m, e, clock, rec) = try await ovScanned("changed", plan: "3", execute: "5")
        m.toggleReady()
        m.toggleStartupRow("r6"); m.toggleStartupRow("r7")
        #expect(m.selection.selected.isEmpty && m.mainButtonLabel == "Remove 2 Startup Items")
        await ovCleanReal(m, clock)
        guard case .done(let r) = m.state else { Issue.record("not done: \(m.state)"); return }
        #expect(ovSame(ovEncoded(e.requests[1], id: "3"), rec.requests["3"]))
        #expect(ovSame(ovEncoded(e.requests[2], id: "5"), rec.requests["5"]))
        #expect(r.startup.map(\.state) == ["refused", "done"] && r.startupTotals == StartupTotals(removed: 1, refused: 1))
        #expect(r.startup[0].text == "com.example.gone1 was not changed. It changed after the scan.")
        #expect(r.startup[1].text == "com.example.gone2 was moved to your Trash.")
        let lines = OverviewText.doneLines(r)
        #expect(lines.contains("1 startup item was moved to your Trash."))
        #expect(lines.contains("1 item left alone. See below why."), "the refused row is the one left alone, counted once")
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
        #expect(OverviewText.newScanText(.scanTooOld) == EngineText.scanTooOld)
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
        #expect(OverviewText.newScanText(.planExpired) == EngineText.planTooOldNewScan)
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
        #expect(lines.contains("1 item left alone. See below why."), "the row that was not reached is counted once")
        #expect(r.startup[2].text.hasPrefix("com.example.zsecret was not reached.") && r.startup[2].text.contains("Preen's log"))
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
        #expect(r.interrupted?.hasPrefix("Preen's helper stopped unexpectedly. Restart it to go on.") == true)
        #expect(r.interrupted?.contains("is not resumed") == true)
    }

    @Test func aReportOfTheWrongKindOfRunIsNeverShownAsDone() async throws {
        // A dry run was asked for, and a row comes back as done: it is not a removed row.
        let (m, e, _, _) = try await ovScanned("refused", dev: true)
        e.script("execute", [.event(.startupResult(StartupResultEvent(requestID: "x", snapshot: ovSnapshot, row: "r4",
                                                                      label: "com.example.gone1", state: "done", dryRun: false)))])
        await m.clean()
        guard case .done(let r) = m.state else { Issue.record("not done: \(m.state)"); return }
        #expect(r.interrupted?.hasPrefix("A dry run was asked for, but Preen's helper reported a real run.") == true)
        #expect(r.startup.isEmpty)
    }

    @Test func aPlanThatDeletesForGoodOrAddsSomethingIsNeverShown() async throws {
        let (m, e, _, _) = try await ovScanned("with-rows")
        e.script("plan", [.event(.planReady(PlanReadyEvent(requestID: "x", plan: "p", accepted: [AcceptedBody(item: ovItem(1), action: "delete-permanently")],
                                                           removal: "delete-permanently")))])
        await m.clean()
        guard case .failed(let message, _) = m.state else { Issue.record("not failed: \(m.state)"); return }
        #expect(message.contains("deletes permanently"))
        m.startOver()
        await m.scan()
        e.script("plan", [.event(.planReady(PlanReadyEvent(requestID: "x", plan: "p", accepted: [AcceptedBody(item: "not-asked", action: "delete")])))])
        await m.clean()
        guard case .failed(let other, _) = m.state else { Issue.record("not failed: \(m.state)"); return }
        #expect(other.contains("not asked for"))
        #expect(requestsOf(e, "execute").isEmpty)
    }

    @Test func anItemThatAsksFirstComesBackFromThePlanAndSitsInTheOneConfirmationWithASwitch() async throws {
        let (m, e, _, _) = try await ovScanned("with-rows")
        let ai = ovItemBody(m, 0)
        m.toggle(ai)
        #expect(m.isSelected(ai))
        e.scriptEach("plan", [[ovPlanAsking(accepted: [1, 2, 3, 4], asking: [0], rows: m.tickedRows.map { ovPlanRow($0.id) })]])
        await m.clean()
        // The plan is asked for with nothing confirmed, and there is no question before it.
        guard case .overviewPlan(_, let ids, let confirmed, let startup) = requestsOf(e, "plan").last ?? .free else {
            Issue.record("no plan request"); return
        }
        #expect(ids.contains(ai.id) && confirmed.isEmpty && startup?.rows.count == 4)
        guard case .confirm(let c) = m.state else { Issue.record("not confirm: \(m.state)"); return }
        #expect(c.asks.map(\.itemID) == [ai.id] && c.on.isEmpty && m.currentConfirmation?.itemID == ai.id)
        #expect(c.storage?.count == 4 && c.rejectedStorage.isEmpty, "the item that asks first is a switch, not a refusal")
        #expect(requestsOf(e, "plan").count == 1 && ovExecutes(e).isEmpty && m.isBusy)
    }

    @Test func aSwitchLeftOffTakesTheItemOutOfTheRunAndTheRunUsesTheFirstPlan() async throws {
        let (m, e, clock, _) = try await ovScanned("with-rows")
        let ai = ovItemBody(m, 0)
        m.toggle(ai)
        e.scriptEach("plan", [[ovPlanAsking(accepted: [1, 2, 3, 4], asking: [0])]])
        await m.clean()
        clock.advance(1)
        m.refreshArming()
        await m.confirmPlan()
        #expect(requestsOf(e, "plan").count == 1 && ovExecutes(e).count == 1, "no second plan: the first one is run as it is")
        guard case .done(let r) = m.state else { Issue.record("not done: \(m.state)"); return }
        #expect(r.storage.leftByChoice.map(\.itemID) == [ai.id])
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
        #expect(c.lines.contains("The Trash is emptied: 1 item already in it, \(SizeText.format(4096)). This cannot be undone."))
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
        #expect(s.removableBrokenRows.map(\.id) == ["r4", "r5", "r6", "r7"])
        // The next time the screen appears it keeps the Overview's list; Refresh reads.
        e.script("startup", [.event(.startup(StartupEvent(requestID: "x", snapshot: "fresh", rows: [])))])
        s.screenLeft()
        await s.screenAppeared()
        #expect(!e.requests.contains(.startup) && s.fromOverviewAt != nil)
        await s.load()
        #expect(e.requests.filter { $0 == .startup }.count == 1 && s.fromOverviewAt == nil)
    }

    @Test func testShowInAppsTakesTheOverviewsResult() async throws {
        let rec = try ovRecording("with-rows")
        let e = ScriptedEngine()
        let a = try await app(e, rec)
        let m = try #require(a.modules.first { $0.id == "applications" })
        a.selectedModuleID = "startup"
        let scans = e.requests.filter { $0.type == "scan" }.count
        a.showApplicationsFromStartup()
        #expect(a.selectedModuleID == "applications" && m.isFromOverview)
        #expect(m.items.map(\.id).contains(ovItem(5)))
        #expect(e.requests.filter { $0.type == "scan" }.count == scans, "no new scan")
    }

    @Test func testShowInAppsWithoutAnOverviewResultJustOpensApplications() async throws {
        let rec = try ovRecording("with-rows")
        let e = ScriptedEngine()
        e.helloResult = .success(try #require(rec.hello))
        ovScript(e, rec)
        let a = AppModel(client: e, now: { Date() }, preferences: Preferences(store: MemoryPreferenceStore()))
        await a.start()
        let m = try #require(a.modules.first { $0.id == "applications" })
        a.selectedModuleID = "startup"
        a.showApplicationsFromStartup()
        #expect(a.selectedModuleID == "applications" && !m.isFromOverview && m.state == .start)
    }

    @Test func testShowInAppsIsRefusedWhileASwitchIsBlocked() async throws {
        let rec = try ovRecording("with-rows")
        let e = ScriptedEngine()
        let a = try await app(e, rec)
        let m = try #require(a.modules.first { $0.id == "cleanup" })
        m.state = .running(done: 0, total: 1, current: "", dryRun: true)
        #expect(a.switchBlocked)
        a.selectedModuleID = "startup"
        a.showApplicationsFromStartup()
        #expect(a.selectedModuleID == "startup")
        #expect(!(a.modules.first { $0.id == "applications" }?.isFromOverview ?? true))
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

// MARK: Helpers

/// Gives items of a scanned Overview distinct sizes, by the number of the recorded item.
@MainActor
private func ovSized(_ m: OverviewModel, _ sizes: [Int: Int64]) {
    m.items = m.items.map { it in
        var i = it
        for (n, s) in sizes where i.id == ovItem(n) { i.sizeOnDisk = s; i.nominalSize = s }
        return i
    }
}

/// The apps of the tests below stay alive for the whole run: a model holds its app only weakly.
@MainActor private var ovKeep: [AppModel] = []

/// An app with the Overview built from a recorded stream and its scan finished.
@MainActor
private func ovAppModel(_ e: ScriptedEngine, _ rec: OvRecording, clock: Clock = Clock()) async throws -> AppModel {
    e.helloResult = .success(try #require(rec.hello))
    ovScript(e, rec)
    let a = AppModel(client: e, now: { clock.date }, preferences: Preferences(store: MemoryPreferenceStore()))
    await a.start()
    await a.overview?.scan()
    ovKeep.append(a)
    return a
}

/// A plan answer that accepts the recorded items and the given startup rows.
private func ovPlan(_ items: [Int], action: String = "delete", rows: [PlanStartupRow] = [], removal: String = "") -> Step {
    .event(.planReady(PlanReadyEvent(requestID: "x", plan: ovPlanID,
                                     accepted: items.map { AcceptedBody(item: ovItem($0), action: action) },
                                     removal: removal, startup: PlanStartupBody(accepted: rows), expiresInSeconds: 900)))
}

private func ovPlanRow(_ row: String, snapshot: String = ovSnapshot) -> PlanStartupRow {
    PlanStartupRow(snapshot: snapshot, row: row, label: "l\(row)", name: "n\(row)", program: "/usr/local/bin/\(row)")
}

/// The first plan of a clean with items that ask first: it refuses them as needing a yes of their own.
private func ovPlanAsking(accepted: [Int], asking: [Int], rows: [PlanStartupRow] = [], rejected: [RejectedBody] = []) -> Step {
    .event(.planReady(PlanReadyEvent(requestID: "x", plan: ovPlanID,
                                     accepted: accepted.map { AcceptedBody(item: ovItem($0), action: "delete") },
                                     rejected: asking.map { RejectedBody(item: ovItem($0), reason: "needs-confirmation", detail: "this item needs to be confirmed on its own") } + rejected,
                                     startup: PlanStartupBody(accepted: rows), expiresInSeconds: 900)))
}

private func ovExecutes(_ e: ScriptedEngine) -> [EngineRequest] { e.requests.filter { $0.type == "execute" } }

@MainActor
private func ovWaitRunning(_ m: OverviewModel) async {
    await waitUntil("the Overview runs") { if case .running = m.state { true } else { false } }
}

private func ovLines(_ s: String) -> [String] { s.split(separator: "\n").map(String.init) }

// MARK: The figures, with distinct real sizes

@MainActor
@Suite(.timeLimit(.minutes(2))) struct OverviewFigureTests {
    @Test func theSelectedSizeIsTheSumOfTheTickedStorageItems() async throws {
        let (m, _, _, _) = try await ovScanned("with-rows")
        ovSized(m, [0: 100_000, 1: 1_000, 2: 20_000, 3: 300_000, 4: 4_000_000, 5: 50_000_000])
        #expect(m.selectedCount == 4 && m.selectedSize == 4_321_000)
        m.toggle(ovItemBody(m, 3))
        #expect(m.selectedCount == 3 && m.selectedSize == 4_021_000)
        // An item that asks first counts once it is ticked.
        m.toggle(ovItemBody(m, 0))
        #expect(m.selectedCount == 4 && m.selectedSize == 4_121_000)
        // An app is no storage item: it adds nothing, whatever its size.
        m.toggle(ovItemBody(m, 5))
        #expect(m.selectedCount == 4 && m.selectedSize == 4_121_000)
        #expect(m.selectionLine.hasPrefix("4 items"))
        m.toggleStartup()
        #expect(m.mainButtonLabel == "Clean \(SizeText.format(4_121_000))")
        #expect(!m.mainButtonLabel.contains(SizeText.format(4096 * 4)))
    }

    @Test func theCleanPromptSplitsTheBytesByKind() {
        func make(_ id: String, _ size: Int64, remove: String, group: String = "g1") -> ItemBody {
            var i = item(id, group: group, size: size)
            i.remove = remove
            return i
        }
        let p = CleanPrompt(items: [
            make("a", 1_000, remove: "delete"), make("b", 20_000, remove: "delete"),
            make("c", 300_000, remove: "trash"),
            make("d", 4_000_000, remove: "delete", group: "trash"),
            make("e", 50_000_000, remove: "command"),
            make("f", 600_000_000, remove: "mystery"),
        ])
        #expect(p.deleted.count == 2 && p.deleted.bytes == 21_000)
        #expect(p.trashed.count == 1 && p.trashed.bytes == 300_000)
        #expect(p.emptied.count == 1 && p.emptied.bytes == 4_000_000)
        #expect(p.command.count == 1 && p.command.bytes == 50_000_000)
        #expect(p.refused.count == 1 && p.refused.bytes == 600_000_000)
        // The refused item is not part of what the clean acts on.
        #expect(p.count == 5 && p.bytes == 54_321_000)
        #expect(p.title == "Clean \(SizeText.format(54_321_000))?" && p.buttonLabel == "Clean \(SizeText.format(54_321_000))")
        #expect(p.lines.contains("2 items (\(SizeText.format(21_000))) are deleted. They do not go to the Trash and cannot be put back."))
        #expect(p.lines.contains("The Trash is emptied: 1 item (\(SizeText.format(4_000_000))). This cannot be undone."))
        #expect(p.lines.contains { $0.hasPrefix("1 item (\(SizeText.format(300_000))) goes to the Trash.") })
        #expect(p.lines.contains { $0.hasPrefix("1 item (\(SizeText.format(50_000_000))) is removed by its own tool.") })
    }

    @Test func theConfirmationTitleAndButtonCarryTheSizeOfWhatThePlanAccepted() async throws {
        let (m, e, _, _) = try await ovScanned("with-rows")
        ovSized(m, [1: 1_000, 2: 20_000, 3: 300_000, 4: 4_000_000])
        m.toggleStartup()
        // The plan leaves item 4 out: the size is of the three it accepted.
        e.script("plan", [ovPlan([1, 2, 3])])
        await m.clean()
        guard case .confirm(let c) = m.state else { Issue.record("not confirm: \(m.state)"); return }
        #expect(c.storage?.bytes == 321_000 && c.title == "Clean \(SizeText.format(321_000))?")
        #expect(c.buttonLabel == "Clean \(SizeText.format(321_000))")
        // With startup rows the same size stands in the title and the button.
        m.backFromConfirm()
        e.script("plan", [ovPlan([1, 2, 3, 4], rows: [ovPlanRow("r4")])])
        m.toggleStartup()
        await m.clean()
        guard case .confirm(let d) = m.state else { Issue.record("not confirm: \(m.state)"); return }
        #expect(d.title == "Clean \(SizeText.format(4_321_000)) and remove 1 startup item?")
        #expect(d.buttonLabel == "Clean \(SizeText.format(4_321_000)) and 1 More Item")
    }

    @Test func theFiguresOfASummaryLoseOnlyWhatWasRemovedFromEachPlace() {
        func make(_ id: String, _ size: Int64, module: String = "cleanup", group: String = "g1", pre: Bool = true) -> ItemBody {
            var i = item(id, group: group, size: size, pre: pre)
            i.module = module
            return i
        }
        var s = OverviewSummary()
        s.storage.ready = OverviewReady(items: 3, size: 7_000, modules: [
            OverviewModuleCount(module: "cleanup", items: 2, size: 3_000),
            OverviewModuleCount(module: "developer", items: 1, size: 4_000)])
        s.storage.look = OverviewLook(items: 3, size: 70_000, groups: [
            OverviewLookGroup(group: "hf", module: "ai-models", items: 2, size: 50_000),
            OverviewLookGroup(group: "vm", module: "virtual-machines", items: 1, size: 20_000)])
        // A ready item of Junk Files goes: the totals and its own module lose it, the other module does not.
        var t = OverviewAdjust.apply(s, removed: [make("a", 1_000)], rows: [])
        #expect(t.storage.ready.items == 2 && t.storage.ready.size == 6_000)
        #expect(t.storage.ready.modules.map(\.module) == ["cleanup", "developer"])
        #expect(t.storage.ready.modules.map(\.items) == [1, 1] && t.storage.ready.modules.map(\.size) == [2_000, 4_000])
        #expect(t.storage.look == s.storage.look)
        // The only ready item of a module goes: its row is dropped.
        t = OverviewAdjust.apply(s, removed: [make("b", 4_000, module: "developer")], rows: [])
        #expect(t.storage.ready.items == 2 && t.storage.ready.size == 3_000)
        #expect(t.storage.ready.modules.map(\.module) == ["cleanup"])
        // An item to look at goes: the look totals and its group lose it, never the ready figures.
        t = OverviewAdjust.apply(s, removed: [make("c", 30_000, module: "ai-models", group: "hf", pre: false)], rows: [])
        #expect(t.storage.look.items == 2 && t.storage.look.size == 40_000)
        #expect(t.storage.look.groups.map(\.group) == ["hf", "vm"])
        #expect(t.storage.look.groups.map(\.items) == [1, 1] && t.storage.look.groups.map(\.size) == [20_000, 20_000])
        #expect(t.storage.ready == s.storage.ready)
        // The last item of a group goes: the group is dropped.
        t = OverviewAdjust.apply(s, removed: [make("d", 20_000, module: "virtual-machines", group: "vm", pre: false)], rows: [])
        #expect(t.storage.look.items == 2 && t.storage.look.size == 50_000 && t.storage.look.groups.map(\.group) == ["hf"])
        // Nothing goes below zero.
        t = OverviewAdjust.apply(s, removed: [make("e", 99_000_000)], rows: [])
        #expect(t.storage.ready.size == 0 && t.storage.ready.items == 2)
    }

    @Test func theAppsFiguresLoseTheUnusedAppsOwnSizeAndTheLeftoversTheirs() {
        var s = OverviewSummary()
        s.apps.unused = [OverviewUnusedApp(appKey: "kA", size: 9_000_000), OverviewUnusedApp(appKey: "kB", size: 80_000_000)]
        s.apps.unusedCount = 2
        s.apps.unusedSize = 89_000_000
        s.apps.leftovers = OverviewCount(items: 2, size: 600)
        var bundle = item("bB", size: 70_000_000)
        bundle.module = "applications"; bundle.part = "bundle"; bundle.appKey = "kB"; bundle.group = "installed-apps"
        var leftover = item("lo", group: "leftovers", size: 100)
        leftover.module = "applications"
        let t = OverviewAdjust.apply(s, removed: [bundle, leftover], rows: [])
        // The card says what the app was counted at, not the size of the item that went.
        #expect(t.apps.unusedCount == 1 && t.apps.unusedSize == 9_000_000 && t.apps.unused.map(\.appKey) == ["kA"])
        #expect(t.apps.leftovers.items == 1 && t.apps.leftovers.size == 500)
    }

    @Test func theStartupFiguresLoseEachRowInItsOwnCount() {
        func broken(_ row: String, outcome: String, change: String, whyNot: String = "") -> OverviewBrokenRow {
            OverviewBrokenRow(row: row, change: change, whyNot: whyNot, outcome: outcome)
        }
        let r1 = broken("r1", outcome: "removable", change: "you")
        let r2 = broken("r2", outcome: "needs-admin", change: "administrator")
        let r3 = broken("r3", outcome: "cannot-remove", change: "nobody", whyNot: "apple")
        var s = OverviewSummary()
        s.startup = OverviewStartup(broken: [r1, r2, r3], brokenCount: 3, brokenActionable: 2, removableCount: 1, needsAdminCount: 1, cannotCount: 1)
        var t = OverviewAdjust.apply(s, removed: [], rows: [r1])
        #expect(t.startup.broken.map(\.row) == ["r2", "r3"] && t.startup.brokenCount == 2 && t.startup.brokenActionable == 1)
        #expect(t.startup.removableCount == 0 && t.startup.needsAdminCount == 1 && t.startup.cannotCount == 1)
        t = OverviewAdjust.apply(s, removed: [], rows: [r2, r3, r3])
        #expect(t.startup.broken.map(\.row) == ["r1"] && t.startup.brokenCount == 1 && t.startup.brokenActionable == 1)
        #expect(t.startup.removableCount == 1 && t.startup.needsAdminCount == 0 && t.startup.cannotCount == 0)
        // A row the summary does not hold changes nothing.
        t = OverviewAdjust.apply(s, removed: [], rows: [broken("zz", outcome: "removable", change: "you")])
        #expect(t.startup == s.startup)
    }

    @Test func aRunThatEndsWithoutAnAnswerCountsFreedAndTrashedBytesByState() async throws {
        let (m, e, clock, _) = try await ovScanned("with-rows")
        e.script("execute", [
            result(ovItem(1), "deleted", bytes: 1_000, dry: false),
            result(ovItem(2), "trashed", bytes: 20_000, dry: false),
            result(ovItem(3), "deleted", bytes: 300_000, dry: false),
            result(ovItem(4), "skipped", bytes: 4_000_000, dry: false),
            result(ovItem(0), "failed", bytes: 50_000_000, dry: false),
        ])
        await ovCleanReal(m, clock)
        guard case .done(let r) = m.state else { Issue.record("not done: \(m.state)"); return }
        #expect(r.interrupted != nil && r.isPartial)
        let s = r.storage
        #expect(s.deleted == 2 && s.freedBytes == 301_000)
        #expect(s.trashed == 1 && s.trashedBytes == 20_000)
        #expect(s.skipped == 1 && s.failed == 1 && s.results.count == 5)
    }

    @Test func theStartupTotalsAreCountedFromTheRowsWhenTheEngineSendsNone() {
        func out(_ row: String, _ state: String) -> OverviewStartupOutcome {
            OverviewStartupOutcome(row: row, label: row, name: row, program: "", state: state, reason: "", detail: "",
                                   trashedTo: "", dryRun: false, would: [])
        }
        let storage = DoneReport(deleted: 0, trashed: 0, skipped: 0, failed: 0, freedBytes: 0, trashedBytes: 0, dryRun: false,
                                 results: [], rejections: [], freeBefore: nil, freeAfter: nil)
        var r = OverviewReport(storage: storage)
        #expect(r.startupTotals == nil)
        r.startup = ["done", "done", "done", "would", "refused", "refused", "not-run", "failed", "something-else"].enumerated()
            .map { out("r\($0.offset)", $0.element) }
        #expect(r.startupTotals == StartupTotals(removed: 3, wouldRemove: 1, refused: 2, failed: 2, notRun: 1))
        // The engine's own count wins when it sends one.
        r.engineStartupTotals = StartupTotals(removed: 9, wouldRemove: 8, refused: 7, failed: 6, notRun: 5)
        #expect(r.startupTotals == StartupTotals(removed: 9, wouldRemove: 8, refused: 7, failed: 6, notRun: 5))
    }
}

// MARK: The plan: the setting, a late answer, an engine that goes, a plan that asks too much

@MainActor
@Suite(.timeLimit(.minutes(2))) struct OverviewPlanGuardTests {
    /// Holds the plan, flips developer mode while it is made, then answers it.
    private func flipWhilePlanning(startDeveloper: Bool) async throws {
        let rec = try ovRecording("with-rows")
        let e = ScriptedEngine()
        ovScript(e, rec)
        let prefs = Preferences(store: MemoryPreferenceStore([Preferences.developerModeKey: startDeveloper]))
        let m = ovModel(e, rec: rec, clock: Clock(), prefs: prefs)
        await m.scan()
        #expect(m.dryRun == startDeveloper)
        e.script("plan", [.hold])
        let t = Task { await m.clean() }
        await ovWaitRunning(m)
        prefs.developerMode = !startDeveloper
        #expect(m.dryRun == !startDeveloper)
        for s in rec.steps("3") { if case .event(let ev) = s { e.push(ev) } }
        e.finishHeld()
        await finish(t)
        // The plan was made for the other setting: it is dropped, nothing runs, the person is told.
        #expect(m.state == .summary && m.notice == OverviewText.settingChanged)
        #expect(ovExecutes(e).isEmpty && !m.canConfirmPlan)
    }

    @Test func aRealPlanWhoseSettingChangedWhileItWasMadeIsDroppedAndNeverRunsAsAReal() async throws {
        try await flipWhilePlanning(startDeveloper: false)
    }

    @Test func aDryPlanWhoseSettingChangedWhileItWasMadeIsDropped() async throws {
        try await flipWhilePlanning(startDeveloper: true)
    }

    @Test func twoYesesInARowSendOneExecute() async throws {
        let (m, e, clock, _) = try await ovScanned("with-rows")
        await m.clean()
        clock.advance(1)
        m.refreshArming()
        e.script("execute", [.hold])
        let first = Task { await m.confirmPlan() }
        let second = Task { await m.confirmPlan() }
        await waitUntil("the execute request") { !ovExecutes(e).isEmpty }
        try await Task.sleep(for: .milliseconds(60))
        #expect(ovExecutes(e).count == 1)
        e.push(.runDone(RunDoneEvent(requestID: "x", summary: SummaryBody())))
        e.finishHeld()
        await finish(first)
        await finish(second)
        #expect(ovExecutes(e).count == 1)
        // A yes on the report does nothing either.
        await m.confirmPlan()
        #expect(ovExecutes(e).count == 1)
    }

    @Test func aPlanAnswerThatComesAfterTheScreenWasLeftChangesNothing() async throws {
        let (m, e, clock, rec) = try await ovScanned("with-rows")
        e.script("plan", [.hold])
        let t = Task { await m.clean() }
        await ovWaitRunning(m)
        // The engine is reported gone while the plan is made; the person starts over.
        await m.engineDidExit(EngineExit(status: 3))
        guard case .failed = m.state else { Issue.record("not failed: \(m.state)"); return }
        m.startOver()
        #expect(m.state == .start)
        // The old plan answer arrives late.
        for s in rec.steps("3") { if case .event(let ev) = s { e.push(ev) } }
        e.finishHeld()
        await finish(t)
        #expect(m.state == .start && m.steps.isEmpty && m.items.isEmpty)
        clock.advance(1)
        m.refreshArming()
        await m.confirmPlan()
        #expect(m.state == .start && ovExecutes(e).isEmpty)
    }

    @Test func theEngineExitingInTheConfirmationFailsAndRunsNothing() async throws {
        let (m, e, clock, _) = try await ovScanned("with-rows")
        await m.clean()
        guard case .confirm = m.state else { Issue.record("not confirm: \(m.state)"); return }
        e.exitEngine(EngineExit(status: 2))
        await m.engineDidExit(EngineExit(status: 2))
        guard case .failed(let message, _) = m.state else { Issue.record("not failed: \(m.state)"); return }
        #expect(message == "Preen's helper stopped unexpectedly. Restart it to go on.")
        clock.advance(1)
        m.refreshArming()
        await m.confirmPlan()
        guard case .failed = m.state else { Issue.record("not failed: \(m.state)"); return }
        #expect(ovExecutes(e).isEmpty && !m.isBusy)
    }

    @Test func theEngineExitingWhileThePlanIsMadeFailsAndRunsNothing() async throws {
        let (m, e, _, _) = try await ovScanned("with-rows")
        e.script("plan", [.hold])
        let t = Task { await m.clean() }
        await ovWaitRunning(m)
        e.exitEngine(EngineExit(status: 4))
        await m.engineDidExit(EngineExit(status: 4))
        await finish(t)
        guard case .failed(let message, _) = m.state else { Issue.record("not failed: \(m.state)"); return }
        #expect(message == "Preen's helper stopped unexpectedly. Restart it to go on.")
        #expect(ovExecutes(e).isEmpty)
    }

    @Test func aPlanWithARowThatWasNotAskedForIsRefused() async throws {
        let (m, e, _, _) = try await ovScanned("with-rows")
        e.script("plan", [ovPlan([1], rows: [ovPlanRow("r4"), ovPlanRow("r99")])])
        await m.clean()
        guard case .failed(let message, _) = m.state else { Issue.record("not failed: \(m.state)"); return }
        #expect(message == "Preen's helper made a plan with something that was not asked for. Nothing was changed.")
        #expect(ovExecutes(e).isEmpty)
    }

    @Test func aPlanRowOfAnotherListIsRefused() async throws {
        let (m, e, _, _) = try await ovScanned("with-rows")
        e.script("plan", [ovPlan([1], rows: [ovPlanRow("r4", snapshot: "another-list")])])
        await m.clean()
        guard case .failed(let message, _) = m.state else { Issue.record("not failed: \(m.state)"); return }
        #expect(message.contains("not asked for"))
        #expect(ovExecutes(e).isEmpty)
    }

    @Test func aPlanThatNamesTheSameItemOrRowTwiceIsRefused() async throws {
        let (m, e, _, _) = try await ovScanned("with-rows")
        e.script("plan", [ovPlan([1, 1])])
        await m.clean()
        guard case .failed(let twiceItem, _) = m.state else { Issue.record("not failed: \(m.state)"); return }
        #expect(twiceItem == "Preen's helper made a plan that lists the same item twice. Nothing was changed.")
        m.startOver()
        await m.scan()
        e.script("plan", [ovPlan([1], rows: [ovPlanRow("r4"), ovPlanRow("r4")])])
        await m.clean()
        guard case .failed(let twiceRow, _) = m.state else { Issue.record("not failed: \(m.state)"); return }
        #expect(twiceRow.contains("twice"))
        #expect(ovExecutes(e).isEmpty)
    }

    @Test func aPermanentActionIsRefusedEvenWhenThePlanSaysNothingOfRemoval() async throws {
        let (m, e, _, _) = try await ovScanned("with-rows")
        e.script("plan", [ovPlan([1], action: PlanReadyEvent.permanentAction, removal: "")])
        await m.clean()
        guard case .failed(let message, _) = m.state else { Issue.record("not failed: \(m.state)"); return }
        #expect(message.contains("deletes permanently"))
        #expect(ovExecutes(e).isEmpty)
    }

    @Test func aPlanThatAcceptsNothingIsTitledNothingRan() async throws {
        let (m, e, _, _) = try await ovScanned("with-rows")
        e.script("plan", [.event(.planReady(PlanReadyEvent(requestID: "x", plan: ovPlanID, accepted: [],
                                                           rejected: [RejectedBody(item: ovItem(1), reason: "protected")],
                                                           startup: PlanStartupBody(), expiresInSeconds: 900)))])
        await m.clean()
        guard case .done(let r) = m.state else { Issue.record("not done: \(m.state)"); return }
        #expect(r.nothingAccepted && !r.cancelledBeforeRun && !r.isPartial)
        #expect(OverviewText.doneTitle(r) == "Nothing ran")
        #expect(OverviewText.doneLines(r) == ["Nothing was removed."])
        #expect(ovExecutes(e).isEmpty)
        // A finished clean keeps its own title.
        let storage = DoneReport(deleted: 0, trashed: 1, skipped: 0, failed: 0, freedBytes: 0, trashedBytes: 5, dryRun: false,
                                 results: [], rejections: [], freeBefore: nil, freeAfter: nil)
        #expect(OverviewText.doneTitle(OverviewReport(storage: storage)) == "Clean finished")
    }
}

// MARK: Steps: an unknown state, a skip that did not work

@MainActor
@Suite(.timeLimit(.minutes(2))) struct OverviewStepWordTests {
    @Test func aStateTheAppDoesNotKnowIsNotShownAsAFailure() async throws {
        let e = ScriptedEngine()
        let m = ovModel(e)
        e.script("scan", [.event(ovStep("cleanup", "never-heard-of")), .hold])
        let t = Task { await m.scan() }
        await waitUntil("the step") { m.steps.first { $0.id == "cleanup" }?.state == .unrecognised }
        let row = try #require(m.steps.first { $0.id == "cleanup" })
        let line = m.line(for: row)
        #expect(line == "Preen's helper reported a state this version of Preen does not know. What it found is kept.")
        #expect(!line.contains("Could not finish") && row.state != .failed && !row.canSkip)
        e.onCancel = [scanDone(state: "cancelled")]
        await m.cancel()
        await finish(t)
    }

    @Test func aSkipThatFailedIsWordedForWhatHappened() async throws {
        let e = ScriptedEngine()
        let m = ovModel(e)
        e.script("scan", [.event(ovStep("cleanup", "running")), .hold])
        let t = Task { await m.scan() }
        await waitUntil("the running step") { m.steps.first { $0.id == "cleanup" }?.state == .running }
        // The step ended: the engine says so.
        e.stepCancelError = .engine(code: "unknown-target", message: "")
        await m.skip("cleanup")
        #expect(m.notice == "That step has already ended, so there was nothing to skip.")
        // The engine does not offer the Overview: that is not "already ended".
        e.stepCancelError = .engine(code: "unsupported", message: "no")
        await m.skip("cleanup")
        #expect(m.notice == "This version of Preen does not offer the Overview.")
        // The request never arrived.
        e.stepCancelError = .engineExited(EngineExit(status: 1))
        await m.skip("cleanup")
        #expect(m.notice == "The request to skip Junk Files did not reach Preen's helper.")
        #expect(!(m.notice ?? "").contains("already ended"))
        e.stepCancelError = nil
        e.onCancel = [scanDone(state: "cancelled")]
        await m.cancel()
        await finish(t)
    }
}

// MARK: The real client behind the protocol

@MainActor
@Suite(.timeLimit(.minutes(2))) struct OverviewProtocolTests {
    @Test func theOverviewRequestsReachTheRealClientThroughTheProtocol() async throws {
        for withCapability in [true, false] {
            let dir = FileManager.default.temporaryDirectory.appendingPathComponent("preen-ovp-\(UUID().uuidString)")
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
              plan) printf '{"type":"plan_ready","request_id":"%s","plan":"p"}\\n' "$id";;
              execute) printf '{"type":"run_done","request_id":"%s","summary":{"dry_run":false}}\\n' "$id";;
              esac
            done

            """
            try body.write(to: script, atomically: true, encoding: .utf8)
            try FileManager.default.setAttributes([.posixPermissions: 0o755], ofItemAtPath: script.path)
            let client = EngineClient(executable: script, grace: .seconds(60))
            _ = try await client.hello()
            // Every call goes through the protocol, as the models make it.
            let s: any EngineService = client
            let startup = OverviewStartupRequest(snapshot: "n", rows: ["r1"], count: 1)
            if withCapability {
                let scan = try await s.scanOverview(skip: ["memory"])
                for try await _ in scan.events {}
                try await s.cancel(scan.id, step: "memory")
                let plan = try await s.planOverview(session: "s", items: ["a"], confirmed: ["a": true], startup: startup)
                for try await _ in plan.events {}
                let run = try await s.executeOverview(plan: "p", dryRun: false, startupCount: 1)
                for try await _ in run.events {}
            } else {
                var codes: [String] = []
                func code(_ e: Error) -> String { if case .engine(let c, _)? = e as? EngineError { c } else { "other: \(e)" } }
                do { _ = try await s.scanOverview(skip: ["memory"]) } catch { codes.append(code(error)) }
                do { try await s.cancel("1", step: "memory") } catch { codes.append(code(error)) }
                do { _ = try await s.planOverview(session: "s", items: ["a"], confirmed: [:], startup: startup) } catch { codes.append(code(error)) }
                do { _ = try await s.executeOverview(plan: "p", dryRun: true, startupCount: nil) } catch { codes.append(code(error)) }
                #expect(codes == ["unsupported", "unsupported", "unsupported", "unsupported"], "\(codes)")
            }
            try await stop(client)
            let seen = (try? String(contentsOf: log, encoding: .utf8)) ?? ""
            let sent = ovLines(seen)
            #expect(sent.contains { $0.contains(#""type":"hello""#) })
            #expect(sent.contains { $0.contains(#""overview":true"#) && $0.contains(#""skip":["memory"]"#) } == withCapability)
            #expect(sent.contains { $0.contains(#""type":"cancel""#) && $0.contains(#""step":"memory""#) } == withCapability)
            #expect(sent.contains { $0.contains(#""scope":"overview""#) && $0.contains(#""confirmed":{"a":true}"#)
                && $0.contains(#""startup":{"count":1,"rows":["r1"],"snapshot":"n"}"#) } == withCapability)
            #expect(sent.contains { $0.contains(#""type":"execute""#) && $0.contains(#""startup_count":1"#) && $0.contains(#""dry_run":false"#) } == withCapability)
            if !withCapability { #expect(sent.count == 1) }
        }
    }
}

// MARK: Module screens and the Overview's run

@MainActor
@Suite(.timeLimit(.minutes(2))) struct OverviewModeTests {
    /// The Overview with the Junk Files screen showing its scan.
    private func inMode(clock: Clock = Clock()) async throws -> (AppModel, OverviewModel, ModuleModel, ScriptedEngine, OvRecording) {
        let rec = try ovRecording("with-rows")
        let e = ScriptedEngine()
        let a = try await ovAppModel(e, rec, clock: clock)
        let o = try #require(a.overview)
        #expect(a.openFromOverview(module: "cleanup") == .opened)
        let m = try #require(a.modules.first { $0.id == "cleanup" })
        #expect(m.isFromOverview)
        return (a, o, m, e, rec)
    }

    @Test func aRunOfTheOverviewSendsTheModulesBackToStart() async throws {
        let clock = Clock()
        let (a, o, m, e, _) = try await inMode(clock: clock)
        a.backToOverview()
        await o.clean()
        guard case .confirm = o.state else { Issue.record("not confirm: \(o.state)"); return }
        // The plan is only shown: the screen still shows the scan.
        #expect(m.isFromOverview)
        clock.advance(1)
        o.refreshArming()
        await o.confirmPlan()
        guard case .done = o.state else { Issue.record("not done: \(o.state)"); return }
        #expect(!m.isFromOverview && m.state == .start && m.items.isEmpty)
    }

    @Test func aDryRunOfTheOverviewSendsTheModulesBackToStartToo() async throws {
        let rec = try ovRecording("with-rows")
        let e = ScriptedEngine()
        e.helloResult = .success(try #require(rec.hello))
        ovScript(e, rec)
        let a = AppModel(client: e, now: { Date(timeIntervalSince1970: 1_000_000) }, preferences: kitDevPrefs())
        await a.start()
        let o = try #require(a.overview)
        await o.scan()
        #expect(a.openFromOverview(module: "cleanup") == .opened)
        let m = try #require(a.modules.first { $0.id == "cleanup" })
        e.script("execute", rec.steps("4").map { step in
            // The recorded run is a real one; a dry run answers with dry results.
            if case .event(.runDone(var d)) = step { d.summary.dryRun = true; return .event(.runDone(d)) }
            if case .event(.result(var r)) = step { r.dryRun = true; return .event(.result(r)) }
            if case .event(.startupResult(var r)) = step { r.dryRun = true; r.state = r.state == "done" ? "would" : r.state; return .event(.startupResult(r)) }
            return step
        })
        await o.clean()
        guard case .done = o.state else { Issue.record("not done: \(o.state)"); return }
        #expect(!m.isFromOverview && m.state == .start)
    }

    @Test func startingOverSendsTheModulesBackToStart() async throws {
        let (_, o, m, _, _) = try await inMode()
        #expect(m.isFromOverview)
        o.startOver()
        #expect(o.state == .start && !m.isFromOverview && m.state == .start)
    }

    @Test func aFailureSendsTheModulesBackToStart() async throws {
        let (_, o, m, _, _) = try await inMode()
        await o.engineDidExit(EngineExit(status: 9))
        guard case .failed = o.state else { Issue.record("not failed: \(o.state)"); return }
        #expect(!m.isFromOverview && m.state == .start)
    }

    @Test func aScanThatIsTooOldSendsTheModulesBackToStart() async throws {
        let clock = Clock()
        let (_, o, m, _, _) = try await inMode(clock: clock)
        clock.advance(enginePlanLimit + 1)
        await o.clean()
        #expect(o.state == .needsNewScan(.scanTooOld))
        #expect(!m.isFromOverview && m.state == .start)
    }

    @Test func aPlanThatRanOutSendsTheModulesBackToStart() async throws {
        let clock = Clock()
        let (_, o, m, e, rec) = try await inMode(clock: clock)
        var events = rec.events["3"] ?? []
        for i in events.indices {
            if case .planReady(var p) = events[i] { p.expiresInSeconds = 30; events[i] = .planReady(p) }
        }
        e.script("plan", events.map { Step.event($0) })
        await o.clean()
        clock.advance(31)
        o.refreshArming()
        await o.confirmPlan()
        #expect(o.state == .needsNewScan(.planExpired) && !m.isFromOverview)
    }

    @Test func theRowsAStartupBatchRemovedGoOutOfTheOverviewsFigures() async throws {
        let clock = Clock()
        let rec = try ovRecording("with-rows")
        let e = ScriptedEngine()
        let a = try await ovAppModel(e, rec, clock: clock)
        let o = try #require(a.overview)
        let s = try #require(a.startup)
        #expect(o.startupRows.map(\.id).contains("r5") && o.adjustedSummary?.startup.brokenCount == 5)
        #expect(a.openFromOverview(module: "startup", group: "broken") == .opened)
        func done(_ label: String, _ state: String) -> [Step] {
            [.event(.startupDone(StartupDoneEvent(requestID: "x", action: "remove", state: state, reason: state == "done" ? "" : "changed",
                                                  label: label, kind: "agent", scope: "user",
                                                  trashedTo: state == "done" ? "/Users/test/.Trash/\(label)" : "")))]
        }
        e.scriptEach("startup_change", [done("a", "refused"), done("b", "done"), done("c", "done"), done("d", "done")])
        e.script("startup", [.event(.startup(StartupEvent(requestID: "x", snapshot: "fresh", rows: [])))])
        s.askRemoveBroken()
        #expect(s.batchPending?.rows.count == 4)
        clock.advance(1)
        s.refreshArming()
        await s.confirmRemoveBroken()
        #expect(s.batchOutcomes.map(\.state) == ["refused", "done", "done", "done"])
        // The three that went are out of the Overview; the one that was refused is still there.
        let gone = s.batchOutcomes.filter { $0.state == "done" }.map(\.rowID)
        #expect(gone.count == 3)
        for id in gone { #expect(!o.startupRows.map(\.id).contains(id)) }
        #expect(o.startupRows.map(\.id).contains(s.batchOutcomes[0].rowID))
        #expect(o.afterCleaning && o.adjustedSummary?.startup.brokenCount == 2)
        // A list of another name is not the Overview's: its rows are left alone.
        let before = o.startupRows.map(\.id)
        o.startupRowsRemoved(snapshot: "fresh", rows: Set(before))
        #expect(o.startupRows.map(\.id) == before)
    }

    @Test func aModuleOpenedFromTheOverviewCannotChangeTheTicksWhileTheOverviewAsks() async throws {
        let clock = Clock()
        let (a, o, m, e, _) = try await inMode(clock: clock)
        a.backToOverview()
        let ai = ovItemBody(o, 0)
        o.toggle(ai)
        #expect(o.selection.isOpen)
        e.scriptEach("plan", [[ovPlanAsking(accepted: [1, 2, 3, 4], asking: [0])],
                              [ovPlan([1, 2, 3, 4, 0], action: "trash")]])
        await o.clean()
        // The one confirmation is open, with the switch of the item that asks first: the ticks are shut.
        #expect(o.currentConfirmation?.itemID == ai.id && !o.selection.isOpen)
        let before = o.selection.selected
        let first = try #require(m.items.first { $0.id == ovItem(1) })
        m.toggle(first)
        m.toggleGroup("user-caches")
        #expect(o.selection.selected == before && m.selected == before)
        // And a stray write to the selection cannot change what the second plan asks for.
        o.selection.selected.remove(ovItem(2))
        o.selection.selected.insert(ovItem(5))
        clock.advance(1)
        o.refreshArming()
        o.setAsk(ai.id, on: true)
        await o.confirmPlan()
        guard case .overviewPlan(_, let ids, let confirmed, _) = requestsOf(e, "plan").last ?? .free else {
            Issue.record("no plan request"); return
        }
        #expect(ids == [1, 2, 3, 4, 0].map(ovItem) && confirmed == [ai.id: true])
        #expect(requestsOf(e, "plan").count == 2 && ovExecutes(e).count == 1)
    }

    @Test func aScreenIsNotOpenedFromTheOverviewWhileItAsksTheQuestion() async throws {
        let (a, o, m, e, _) = try await inMode()
        a.backToOverview()
        m.startOver()
        let ai = ovItemBody(o, 0)
        o.toggle(ai)
        e.scriptEach("plan", [[ovPlanAsking(accepted: [1, 2, 3, 4], asking: [0])]])
        await o.clean()
        #expect(o.currentConfirmation != nil && o.state != .summary && o.isBusy)
        let r = a.openFromOverview(module: "cleanup")
        guard case .busy(let text) = r else { Issue.record("not busy: \(r)"); return }
        #expect(text == "Overview is busy with a scan or a clean of its own. Wait until it is finished.")
        #expect(a.overviewNotice == text && !m.isFromOverview && a.overviewSelected)
        #expect(a.openFromOverview(module: "memory") == .busy(text))
        // Once the person has said no, the screens open again.
        o.backFromConfirm()
        #expect(a.openFromOverview(module: "cleanup") == .opened)
    }

    @Test func aRealRunOfApplicationsGivesItsResultsBackToTheOverview() async throws {
        let clock = Clock()
        let rec = try ovRecording("with-rows")
        let e = ScriptedEngine()
        let a = try await ovAppModel(e, rec, clock: clock)
        let o = try #require(a.overview)
        #expect(a.openFromOverview(module: "applications", group: "unused") == .opened)
        let m = try #require(a.modules.first { $0.id == "applications" })
        let app = try #require(m.appRows.first)
        m.toggleUninstall(app)
        #expect(!m.dryRun && m.selected.contains(ovItem(5)))
        e.script("plan", [planReady(accepted: m.selected.sorted())])
        e.script("execute", [
            result(ovItem(5), "trashed", bytes: 7_000, dry: false),
            runDone(SummaryBody(trashed: 1, trashedBytes: 7_000)),
        ])
        await m.clean()
        clock.advance(1)
        await m.confirmPlan()
        guard case .done(let r) = m.state else { Issue.record("not done: \(m.state)"); return }
        #expect(r.trashed == 1 && !r.dryRun)
        // The item that went is out of the Overview.
        #expect(!o.items.contains { $0.id == ovItem(5) } && o.afterCleaning)
    }
}

// MARK: One question for the Overview

/// The items and rows of a clean with one item that asks first: item 0 asks, items 1 to 4 do not.
@MainActor
private func ovAsking(dev: Bool = false, ticked: [Int] = [0], second: [Step]? = nil, firstRows: Bool = true)
    async throws -> (OverviewModel, ScriptedEngine, Clock, [PlanStartupRow]) {
    let (m, e, clock, _) = try await ovScanned("with-rows", dev: dev)
    for n in ticked { m.toggle(ovItemBody(m, n)) }
    let rows = firstRows ? m.tickedRows.map { ovPlanRow($0.id) } : []
    var answers: [[Step]] = [[ovPlanAsking(accepted: [1, 2, 3, 4], asking: ticked.filter { $0 == 0 }, rows: rows)]]
    if let second { answers.append(second) }
    e.scriptEach("plan", answers)
    return (m, e, clock, rows)
}

@MainActor
private func ovYes(_ m: OverviewModel, _ clock: Clock) async {
    clock.advance(1)
    m.refreshArming()
    await m.confirmPlan()
}

@MainActor
@Suite(.timeLimit(.minutes(2))) struct OverviewOneQuestionTests {
    @Test func theFirstPlanNeverCarriesAYesAndNoOtherQuestionComesBefore() async throws {
        let (m, e, _, _) = try await ovAsking()
        await m.clean()
        let plans = requestsOf(e, "plan")
        #expect(plans.count == 1 && ovExecutes(e).isEmpty)
        guard case .overviewPlan(_, _, let confirmed, _) = plans[0] else { Issue.record("no plan"); return }
        #expect(confirmed.isEmpty, "nothing is confirmed in the first plan, whatever was ticked")
        guard case .confirm = m.state else { Issue.record("not confirm: \(m.state)"); return }
    }

    @Test func movingASwitchSendsNothingAndTheCountAndTheButtonFollowIt() async throws {
        let (m, e, _, _) = try await ovAsking()
        ovSized(m, [0: 100_000, 1: 1_000, 2: 20_000, 3: 300_000, 4: 4_000_000])
        await m.clean()
        let before = e.requests.count
        func confirmation() -> OverviewConfirmation? { if case .confirm(let c) = m.state { c } else { nil } }
        #expect(confirmation()?.storage?.count == 4 && confirmation()?.askedOff.count == 1)
        m.setAsk(ovItem(0), on: true)
        #expect(m.askOn == [ovItem(0)] && confirmation()?.storage?.count == 5 && confirmation()?.askedOff.isEmpty == true)
        #expect(confirmation()?.storage?.bytes == 4_421_000 && confirmation()?.buttonLabel.hasPrefix("Clean \(SizeText.format(4_421_000))") == true)
        m.setAsk(ovItem(0), on: false)
        #expect(m.askOn.isEmpty && confirmation()?.storage?.count == 4)
        m.setAsk("not-an-ask", on: true)
        #expect(m.askOn.isEmpty && e.requests.count == before, "a switch sends nothing, and an item that does not ask has none")
    }

    @Test func aSwitchThatIsOnMakesOneSecondPlanWithOnlyThatItemConfirmedAndRunsItWhenItMatches() async throws {
        let (m, e, clock, rows) = try await ovAsking()
        // The second plan must accept the same startup rows as the first.
        e.scriptEach("plan", [[ovPlanAsking(accepted: [1, 2, 3, 4], asking: [0], rows: rows)],
                              [ovPlan([1, 2, 3, 4, 0], action: "trash", rows: rows)]])
        await m.clean()
        m.setAsk(ovItem(0), on: true)
        await ovYes(m, clock)
        let plans = requestsOf(e, "plan")
        #expect(plans.count == 2 && ovExecutes(e).count == 1, "two plan requests and one execute")
        guard case .overviewPlan(_, let ids, let confirmed, let startup) = plans[1] else { Issue.record("no second plan"); return }
        #expect(ids == [1, 2, 3, 4, 0].map(ovItem) && confirmed == [ovItem(0): true])
        #expect(startup?.rows == rows.map(\.row) && startup?.count == rows.count && startup?.snapshot == ovSnapshot)
        guard case .done(let r) = m.state else { Issue.record("not done: \(m.state)"); return }
        #expect(r.storage.leftByChoice.isEmpty)
    }

    @Test func noItemThatAsksFirstIsEverSentAsConfirmedWithItsSwitchOff() async throws {
        // Two items ask. Only the one switched on is confirmed; the other is not even asked for.
        let (m, e, clock, _) = try await ovScanned("with-rows")
        var asker = ovItemBody(m, 3)
        asker.risk = "never-auto"
        m.items = m.items.map { $0.id == asker.id ? asker : $0 }
        m.toggle(ovItemBody(m, 0))
        #expect(m.isSelected(ovItemBody(m, 3)))
        e.scriptEach("plan", [[ovPlanAsking(accepted: [1, 2, 4], asking: [0, 3])],
                              [ovPlan([1, 2, 4, 3], action: "delete")]])
        await m.clean()
        m.setAsk(ovItem(3), on: true)
        m.setAsk(ovItem(0), on: true)
        m.setAsk(ovItem(0), on: false)
        await ovYes(m, clock)
        let plans = requestsOf(e, "plan")
        #expect(plans.count == 2)
        for case .overviewPlan(_, let ids, let confirmed, _) in plans {
            #expect(!confirmed.keys.contains(ovItem(0)), "the item with its switch off is never confirmed")
            #expect(confirmed.isEmpty || (confirmed == [ovItem(3): true] && !ids.contains(ovItem(0))))
        }
        guard case .done(let r) = m.state else { Issue.record("not done: \(m.state)"); return }
        #expect(r.storage.leftByChoice.map(\.itemID) == [ovItem(0)])
    }

    @Test func aSecondPlanThatAcceptsLessReturnsToTheConfirmationAndRunsNothing() async throws {
        // The item that was switched on is refused the second time: an app of it opened meanwhile.
        let refused = Step.event(.planReady(PlanReadyEvent(requestID: "x", plan: ovPlanID,
            accepted: [1, 2, 3, 4].map { AcceptedBody(item: ovItem($0), action: "delete") },
            rejected: [RejectedBody(item: ovItem(0), reason: "owner-running", detail: "Mail is running")], expiresInSeconds: 900)))
        let (m, e, clock, _) = try await ovAsking(second: [refused], firstRows: false)
        await m.clean()
        m.setAsk(ovItem(0), on: true)
        await ovYes(m, clock)
        #expect(requestsOf(e, "plan").count == 2 && ovExecutes(e).isEmpty, "no execute after a plan that is not what was shown")
        guard case .confirm(let c) = m.state else { Issue.record("not confirm: \(m.state)"); return }
        #expect(c.changed && c.on.isEmpty && c.asks.isEmpty && c.storage?.count == 4)
        #expect(c.rejectionLines.contains { $0.contains("Mail is open") })
        #expect(c.lines.contains { $0.hasPrefix("Preen checked again after your yes") })
        // The next yes runs the plan in hand, which holds nothing that asked first: no third request.
        clock.advance(1)
        m.refreshArming()
        await m.confirmPlan()
        #expect(requestsOf(e, "plan").count == 2 && ovExecutes(e).count == 1)
    }

    @Test func aSecondPlanThatAcceptsMoreIsRefusedAsNotAskedFor() async throws {
        let more = ovPlan([1, 2, 3, 4, 0, 5], action: "trash")
        let (m, e, clock, _) = try await ovAsking(second: [more], firstRows: false)
        await m.clean()
        m.setAsk(ovItem(0), on: true)
        await ovYes(m, clock)
        guard case .failed(let message, _) = m.state else { Issue.record("not failed: \(m.state)"); return }
        #expect(message.contains("not asked for") && ovExecutes(e).isEmpty)
    }

    @Test func aSecondPlanWithOtherStartupRowsIsNotRunButShownAgain() async throws {
        let (m, e, clock, rows) = try await ovAsking()
        e.scriptEach("plan", [[ovPlanAsking(accepted: [1, 2, 3, 4], asking: [0], rows: rows)],
                              [ovPlan([1, 2, 3, 4, 0], action: "trash", rows: Array(rows.dropLast()))]])
        await m.clean()
        m.setAsk(ovItem(0), on: true)
        await ovYes(m, clock)
        #expect(requestsOf(e, "plan").count == 2 && ovExecutes(e).isEmpty)
        guard case .confirm(let c) = m.state else { Issue.record("not confirm: \(m.state)"); return }
        #expect(c.changed && c.startup.count == rows.count - 1 && c.on == [ovItem(0)])
        // The same switches and the same plan: the next yes runs it with no new request.
        clock.advance(1)
        m.refreshArming()
        await m.confirmPlan()
        #expect(requestsOf(e, "plan").count == 2 && ovExecutes(e).count == 1)
        if let ex = ovExecutes(e).first, case .overviewExecute(_, _, let n) = ex { #expect(n == rows.count - 1) }
    }

    @Test func aSecondPlanThatAcceptsAnItemWithoutItsYesAfterAMismatchIsNotRunWithTheSwitchOff() async throws {
        // After a mismatch the plan in hand holds the item that was on. If the person now turns it off,
        // that plan must not run: a new plan is asked for without it.
        let (m, e, clock, rows) = try await ovAsking()
        e.scriptEach("plan", [[ovPlanAsking(accepted: [1, 2, 3, 4], asking: [0], rows: rows)],
                              [ovPlan([1, 2, 3, 4, 0], action: "trash", rows: Array(rows.dropLast()))],
                              [ovPlan([1, 2, 3, 4], action: "delete", rows: Array(rows.dropLast()))]])
        await m.clean()
        m.setAsk(ovItem(0), on: true)
        await ovYes(m, clock)
        #expect(ovExecutes(e).isEmpty)
        m.setAsk(ovItem(0), on: false)
        clock.advance(1)
        m.refreshArming()
        await m.confirmPlan()
        let plans = requestsOf(e, "plan")
        #expect(plans.count == 3 && ovExecutes(e).count == 1)
        guard case .overviewPlan(_, let ids, let confirmed, _) = plans[2] else { Issue.record("no third plan"); return }
        #expect(!ids.contains(ovItem(0)) && confirmed.isEmpty)
    }

    @Test func aPlanThatAcceptsAnItemThatAsksFirstWithoutAYesIsRefused() async throws {
        let (m, e, _, _) = try await ovScanned("with-rows")
        m.toggle(ovItemBody(m, 0))
        e.script("plan", [ovPlan([0, 1, 2, 3, 4], action: "trash")])
        await m.clean()
        guard case .failed(let message, _) = m.state else { Issue.record("not failed: \(m.state)"); return }
        #expect(message == "Preen's helper accepted an item that asks first without your yes. Nothing was changed." && ovExecutes(e).isEmpty)
    }

    @Test func cancelSendsNothingAndKeepsTheTicks() async throws {
        let (m, e, _, _) = try await ovAsking()
        await m.clean()
        m.setAsk(ovItem(0), on: true)
        let before = e.requests.count
        m.backFromConfirm()
        #expect(e.requests.count == before && m.state == .summary && m.askOn.isEmpty && m.leftOff.isEmpty)
        #expect(m.isSelected(ovItemBody(m, 0)) && !m.isBusy)
        #expect(ovExecutes(e).isEmpty)
        await m.confirmPlan()
        #expect(e.requests.count == before, "a yes with no confirmation open sends nothing")
    }

    @Test func theYesWaitsForTheArmingTimeAndForSomethingToClean() async throws {
        let (m, e, clock, _) = try await ovScanned("with-rows")
        m.toggle(ovItemBody(m, 0))
        for n in [1, 2, 3, 4] { m.toggle(ovItemBody(m, n)) }
        m.toggleStartup()
        #expect(m.tickedRows.isEmpty && m.selectedCount == 1)
        e.scriptEach("plan", [[ovPlanAsking(accepted: [], asking: [0])], [ovPlan([0], action: "trash")]])
        await m.clean()
        guard case .confirm(let c) = m.state else { Issue.record("not confirm: \(m.state)"); return }
        #expect(c.runCount == 0 && c.buttonLabel == "Nothing Selected" && c.title == "Clean Hugging Face repositories?")
        clock.advance(1)
        m.refreshArming()
        #expect(!m.canConfirmPlan, "nothing is on, so there is nothing to clean")
        await m.confirmPlan()
        #expect(requestsOf(e, "plan").count == 1 && ovExecutes(e).isEmpty)
        m.setAsk(ovItem(0), on: true)
        #expect(m.canConfirmPlan)
    }

    @Test func aDryRunWithAnItemThatAsksFirstAsksOnceToo() async throws {
        let (m, e, clock, _) = try await ovAsking(dev: true, second: [ovPlan([1, 2, 3, 4, 0], action: "trash")], firstRows: false)
        await m.clean()
        guard case .confirm(let c) = m.state else { Issue.record("not confirm: \(m.state)"); return }
        #expect(c.dry && c.title.hasPrefix("Dry run") && c.buttonLabel.hasPrefix("Dry Run "))
        #expect(ovExecutes(e).isEmpty)
        m.setAsk(ovItem(0), on: true)
        await ovYes(m, clock)
        #expect(requestsOf(e, "plan").count == 2 && ovExecutes(e).count == 1)
        if let ex = ovExecutes(e).first, case .overviewExecute(_, let dry, _) = ex { #expect(dry) }
    }

    @Test func aDryRunWithNothingThatAsksFirstStillRunsAtOnce() async throws {
        let (m, e, _, _) = try await ovScanned("with-rows", dev: true)
        e.script("plan", [ovPlan([1, 2, 3, 4], action: "delete")])
        await m.clean()
        #expect(requestsOf(e, "plan").count == 1 && ovExecutes(e).count == 1)
    }
}
