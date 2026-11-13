import Foundation
import Testing
@testable import PreenKit

@Suite struct EngineClientTests {
    @Test func helloSucceedsAndStopClosesStdin() async throws {
        let fake = try FakeEngine(arms: FakeEngine.helloOK)
        defer { fake.cleanup() }
        let client = fake.client()
        let h = try await client.hello()
        #expect(h.version == "fake" && h.protocolVersion == 1 && h.modules == nil)
        await client.stop()
        let exit = await client.exitStatus
        #expect(exit == EngineExit(status: 0, bySignal: false, requested: true))
        var seen: [EngineExit] = []
        for await e in client.exits { seen.append(e) }
        #expect(seen.count == 1)
    }

    @Test func protocolMismatchThrowsAndStopsEngine() async throws {
        let fake = try FakeEngine(arms: #"hello) printf '{"type":"hello","request_id":"%s","protocol":2,"version":"fake"}\n' "$id";;"#)
        defer { fake.cleanup() }
        let client = fake.client()
        await #expect(throws: EngineError.protocolMismatch(app: 1, engine: 2)) { try await client.hello() }
        #expect(await client.exitStatus != nil)
        await #expect(throws: EngineError.self) { try await client.scan(modules: ["cleanup"]) }
    }

    @Test func mismatchErrorEventAlsoThrows() async throws {
        let fake = try FakeEngine(arms: #"hello) printf '{"type":"error","request_id":"%s","code":"protocol-mismatch","message":"m"}\n' "$id";;"#)
        defer { fake.cleanup() }
        let client = fake.client()
        await #expect(throws: EngineError.protocolMismatch(app: 1, engine: nil)) { try await client.hello() }
        #expect(await client.exitStatus != nil)
    }

    @Test func requestBeforeHelloIsRefused() async throws {
        let fake = try FakeEngine(arms: FakeEngine.helloOK)
        defer { fake.cleanup() }
        let client = fake.client()
        await #expect(throws: EngineError.helloRequired) { try await client.scan(modules: ["cleanup"]) }
        await #expect(throws: EngineError.helloRequired) { try await client.status() }
        await #expect(throws: EngineError.helloRequired) { try await client.cancel("1") }
        #expect(await client.exitStatus == nil)
    }

    @Test func launchFailureIsTyped() async {
        let client = EngineClient(executable: URL(fileURLWithPath: "/nonexistent/preen"))
        do { _ = try await client.hello(); Issue.record("should throw") } catch EngineError.launchFailed {} catch {
            Issue.record("wrong error \(error)")
        }
    }

    @Test func scanStreamsItemsToScanDone() async throws {
        let arms = FakeEngine.helloOK + "\n" + """
        scan) printf '\(FakeEngine.item)\\n' "$id"; printf '{"type":"progress","request_id":"%s","items":1,"bytes":4096}\\n' "$id"; printf '\(FakeEngine.scanDone)\\n' "$id";;
        """
        let fake = try FakeEngine(arms: arms)
        defer { fake.cleanup() }
        let client = fake.client()
        _ = try await client.hello()
        let call = try await client.scan(modules: ["cleanup"])
        let events = try await collect(call)
        #expect(events.count == 3)
        guard case .item(let i) = events[0], case .progress(let p) = events[1], case .scanDone(let d) = events[2] else {
            Issue.record("wrong order \(events)"); return
        }
        #expect(i.requestID == call.id && i.item.sizeOnDisk == 4096 && i.item.lastUsed == nil)
        #expect(p.items == 1)
        #expect(d.groups.first?.title == "Logs" && d.free.withPurgeable == 2000)
        await client.stop()
    }

    @Test func twoRequestsDoNotMix() async throws {
        let arms = FakeEngine.helloOK + "\n" + """
        scan) printf '\(FakeEngine.scanDone)\\n' "$id";;
        status) printf '{"type":"status","request_id":"%s","version":"fake","full_disk_access":"granted","locations":[]}\\n' "$id";;
        """
        let fake = try FakeEngine(arms: arms)
        defer { fake.cleanup() }
        let client = fake.client()
        _ = try await client.hello()
        let a = try await client.scan(modules: ["cleanup"])
        let b = try await client.status()
        #expect(a.id != b.id)
        let (ea, eb) = try await (collect(a), collect(b))
        #expect(ea.count == 1 && eb.count == 1)
        guard case .status(let s) = eb[0] else { Issue.record("no status"); return }
        #expect(s.fullDiskAccess == "granted")
        await client.stop()
    }

    @Test func errorEventEndsStream() async throws {
        let arms = FakeEngine.helloOK + "\n" + #"""
        plan) printf '{"type":"error","request_id":"%s","code":"unknown-session","message":"plan: unknown scan session"}\n' "$id";;
        """#
        let fake = try FakeEngine(arms: arms)
        defer { fake.cleanup() }
        let client = fake.client()
        _ = try await client.hello()
        let events = try await collect(try await client.plan(session: "x", items: ["a"]))
        #expect(events == [.error(ErrorEvent(requestID: events[0].requestID, code: "unknown-session", message: "plan: unknown scan session"))])
        await client.stop()
    }

    @Test func engineExitingMidScanFinishesStreamWithError() async throws {
        let arms = FakeEngine.helloOK + "\n" + """
        scan) printf '\(FakeEngine.item)\\n' "$id"; exit 3;;
        """
        let fake = try FakeEngine(arms: arms)
        defer { fake.cleanup() }
        let client = fake.client()
        _ = try await client.hello()
        let call = try await client.scan(modules: ["cleanup"])
        var got = 0
        do {
            for try await _ in call.events { got += 1 }
            Issue.record("stream should end with an error")
        } catch let EngineError.engineExited(e) {
            #expect(e.status == 3 && !e.requested && !e.bySignal)
        }
        #expect(got == 1)
        var exits: [EngineExit] = []
        for await e in client.exits { exits.append(e) }
        #expect(exits == [EngineExit(status: 3)])
        await #expect(throws: EngineError.engineExited(EngineExit(status: 3))) { try await client.status() }
    }

    @Test func slowAndSplitOutputIsAssembledByLine() async throws {
        let arms = FakeEngine.helloOK + "\n" + """
        scan) printf '\(FakeEngine.item)\\n' "$id"; sleep 0.3; printf '{"type":"scan_done",'; sleep 0.3; printf '"request_id":"%s","session":"s","state":"finished"}\\n' "$id";;
        """
        let fake = try FakeEngine(arms: arms)
        defer { fake.cleanup() }
        let client = fake.client()
        _ = try await client.hello()
        let call = try await client.scan(modules: ["cleanup"])
        let start = ContinuousClock.now
        var firstAt: Duration?
        var events: [EngineEvent] = []
        for try await e in call.events {
            if firstAt == nil { firstAt = ContinuousClock.now - start }
            events.append(e)
        }
        #expect(events.count == 2)
        // The item must arrive before the slow tail, not with it.
        #expect((firstAt ?? .seconds(9)) < .milliseconds(450))
        guard case .scanDone(let d) = events[1] else { Issue.record("no scan_done"); return }
        #expect(d.session == "s")
        await client.stop()
    }

    @Test func stderrIsCapturedLineByLine() async throws {
        let fake = try FakeEngine(prelude: "echo 'one' >&2; echo 'two' >&2", arms: FakeEngine.helloOK)
        defer { fake.cleanup() }
        let client = fake.client()
        _ = try await client.hello()
        await client.stop()
        #expect(await client.recentLog() == ["one", "two"])
    }

    @Test func environmentHasOnlyAllowedKeys() async throws {
        setenv("PREEN_TEST_POISON", "1", 1)
        defer { unsetenv("PREEN_TEST_POISON") }
        let fake = try FakeEngine(prelude: #"printf '%s\n' "$@" > "$0.args"; exec /usr/bin/env > "$0.env""#, arms: FakeEngine.helloOK)
        defer { fake.cleanup() }
        let client = fake.client()
        await #expect(throws: EngineError.self) { try await client.hello() }
        let env = try String(contentsOf: URL(fileURLWithPath: fake.script.path + ".env"), encoding: .utf8)
        let keys = Set(env.split(separator: "\n").compactMap { $0.split(separator: "=", maxSplits: 1).first.map(String.init) })
        // sh itself adds PWD and SHLVL (and _ / OLDPWD) before exec.
        let shellAdded: Set<String> = ["PWD", "SHLVL", "_", "OLDPWD"]
        #expect(keys.subtracting(shellAdded).isSubset(of: ["HOME", "USER", "LOGNAME", "TMPDIR", "PATH", "LANG"]), "\(keys)")
        #expect(env.contains("PATH=/usr/bin:/bin\n") && env.contains("LANG=C\n"))
        #expect(!keys.contains("PREEN_TEST_POISON"))
        let args = try String(contentsOf: URL(fileURLWithPath: fake.script.path + ".args"), encoding: .utf8)
        #expect(args == "serve\n")
    }

    @Test func minimalEnvironmentDropsEverythingElse() {
        let out = EngineClient.minimalEnvironment(from: ["HOME": "/h", "SECRET_TOKEN": "x", "PATH": "/evil", "USER": "u"])
        #expect(out == ["HOME": "/h", "USER": "u", "PATH": "/usr/bin:/bin", "LANG": "C"])
    }

    @Test func cancelSendsCancelAndTargetStreamEndsNormally() async throws {
        let arms = FakeEngine.helloOK + "\n" + #"""
        scan) scanid="$id";;
        cancel) printf '{"type":"scan_done","request_id":"%s","session":"s","state":"cancelled"}\n' "$scanid";;
        """#
        let fake = try FakeEngine(arms: arms)
        defer { fake.cleanup() }
        let client = fake.client()
        _ = try await client.hello()
        let call = try await client.scan(modules: ["cleanup"])
        try await client.cancel(call.id)
        let events = try await collect(call)
        guard case .scanDone(let d)? = events.last else { Issue.record("no scan_done"); return }
        #expect(d.state == "cancelled")
        await client.stop()
    }

    @Test func stopTerminatesAnEngineThatIgnoresClosedStdin() async throws {
        let fake = try FakeEngine(prelude: "exec sleep 30", arms: FakeEngine.helloOK)
        defer { fake.cleanup() }
        let client = fake.client(grace: .milliseconds(300))
        try await client.start()
        await client.stop()
        let e = await client.exitStatus
        #expect(e?.requested == true)
    }
}
