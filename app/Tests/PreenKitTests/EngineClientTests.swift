import Foundation
import Testing
@testable import PreenKit

@Suite(.timeLimit(.minutes(2))) struct EngineClientTests {
    @Test func testTheNamesSearchLeavesOffsetOutWhenItIsZero() throws {
        let wire = try EngineRequest.fwListSearch(id: "malware", query: "a").encoded(id: "1")
        #expect(String(decoding: wire, as: UTF8.self)
            == #"{"id":"malware","query":"a","request_id":"1","type":"fw_list_search"}"#)
    }

    @Test func testTheNamesSearchSendsAnOffsetAboveZero() throws {
        let wire = try EngineRequest.fwListSearch(id: "malware", query: "a", offset: 200).encoded(id: "1")
        #expect(String(decoding: wire, as: UTF8.self)
            == #"{"id":"malware","offset":200,"query":"a","request_id":"1","type":"fw_list_search"}"#)
    }

    @Test func helloSucceedsAndStopClosesStdin() async throws {
        let fake = try FakeEngine(arms: FakeEngine.helloOK)
        defer { fake.cleanup() }
        let client = fake.client()
        let h = try await hello(client)
        #expect(h.version == "fake" && h.protocolVersion == 1 && h.modules == nil)
        try await stop(client)
        let exit = await client.exitStatus
        #expect(exit == EngineExit(status: 0, bySignal: false, requested: true))
        let seen = try await exits(of: client)
        #expect(seen.count == 1)
    }

    @Test func protocolMismatchThrowsAndStopsEngine() async throws {
        let fake = try FakeEngine(arms: #"hello) printf '{"type":"hello","request_id":"%s","protocol":2,"version":"fake"}\n' "$id";;"#)
        defer { fake.cleanup() }
        let client = fake.client()
        await #expect(throws: EngineError.protocolMismatch(app: 1, engine: 2)) { try await hello(client) }
        #expect(await client.exitStatus != nil)
        await #expect(throws: EngineError.self) { try await client.scan(modules: ["cleanup"]) }
    }

    @Test func mismatchErrorEventAlsoThrows() async throws {
        let fake = try FakeEngine(arms: #"hello) printf '{"type":"error","request_id":"%s","code":"protocol-mismatch","message":"m"}\n' "$id";;"#)
        defer { fake.cleanup() }
        let client = fake.client()
        await #expect(throws: EngineError.protocolMismatch(app: 1, engine: nil)) { try await hello(client) }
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

    /// The requests of the quit to uninstall and of the permissions go out only
    /// when the hello listed their capability; without it nothing is written.
    @Test func theQuitAndPermissionsRequestsGoOutOnlyWithTheirCapability() async throws {
        let cases: [(caps: String, quit: Bool, perms: Bool)] = [
            ("[]", false, false), (#"["quit-to-uninstall"]"#, true, false),
            (#"["permissions"]"#, false, true), (#"["quit-to-uninstall","permissions"]"#, true, true),
        ]
        for c in cases {
            let log = #"printf '%s\n' "$line" >> "$0.log""#
            let arms = """
            hello) printf '{"type":"hello","request_id":"%s","protocol":1,"version":"fake","capabilities":\(c.caps)}\n' "$id"; \(log);;
            plan) \(log);;
            execute) \(log);;
            quit_decision) \(log);;
            permissions) \(log);;
            permissions_reset) \(log);;
            """
            let fake = try FakeEngine(arms: arms)
            defer { fake.cleanup() }
            let client = fake.client()
            try await hello(client)
            func unsupported(_ op: () async throws -> EngineCall) async -> Bool {
                do { _ = try await op(); return false } catch EngineError.engine(let code, _) { return code == "unsupported" } catch { return false }
            }
            let q1 = await unsupported { try await client.planApps(session: "s", items: ["a"], confirmed: [:], removal: .trash, quitApps: ["k"], settingsApps: []) }
            let q2 = await unsupported { try await client.executeApps(plan: "p", dryRun: true, removal: .trash, confirmedPermanent: nil, quitApps: ["k"], settingsApps: []) }
            let q3 = await unsupported { try await client.quitDecision(plan: "p", appKey: "k", pending: 1, decision: .skip) }
            let p1 = await unsupported { try await client.permissions() }
            let p2 = await unsupported { try await client.permissionsReset(snapshot: "s", app: "a1", services: ["kTCCServiceCamera"], dryRun: true) }
            #expect([q1, q2, q3].allSatisfy { $0 == !c.quit }, "quit requests with \(c.caps)")
            #expect([p1, p2].allSatisfy { $0 == !c.perms }, "permissions requests with \(c.caps)")
            try await stop(client)
            let written = try String(contentsOf: fake.script.appendingPathExtension("log"), encoding: .utf8)
                .split(separator: "\n").map(String.init)
            let types = written.compactMap { l -> String? in
                guard let r = l.range(of: #""type":""#) else { return nil }
                return String(l[r.upperBound...].prefix { $0 != "\"" })
            }
            let want = ["hello"] + (c.quit ? ["plan", "execute", "quit_decision"] : []) + (c.perms ? ["permissions", "permissions_reset"] : [])
            #expect(types == want, "what reached the engine with \(c.caps): \(types)")
        }
    }

    @Test func netSnapshotLineCarriesNamesOnlyWhenOn() throws {
        let on = try #require(try JSONSerialization.jsonObject(with: EngineClient.netSnapshotLine(id: "7", names: true)) as? [String: Any])
        #expect(on.count == 3 && on["type"] as? String == "net_snapshot" && on["request_id"] as? String == "7")
        #expect(on["names"] as? Bool == true)
        let line = String(decoding: try EngineClient.netSnapshotLine(id: "7", names: true), as: UTF8.self)
        #expect(line == #"{"names":true,"request_id":"7","type":"net_snapshot"}"#)
        let off = try #require(try JSONSerialization.jsonObject(with: EngineClient.netSnapshotLine(id: "8", names: false)) as? [String: Any])
        #expect(off.count == 2 && off["names"] == nil && off["request_id"] as? String == "8")
    }

    @Test func launchFailureIsTyped() async {
        let client = EngineClient(executable: URL(fileURLWithPath: "/nonexistent/preen"))
        do { try await hello(client); Issue.record("should throw") } catch EngineError.launchFailed {} catch {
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
        try await hello(client)
        let call = try await client.scan(modules: ["cleanup"])
        let events = try await collect(call)
        #expect(events.count == 3)
        guard case .item(let i) = events[0], case .progress(let p) = events[1], case .scanDone(let d) = events[2] else {
            Issue.record("wrong order \(events)"); return
        }
        #expect(i.requestID == call.id && i.item.sizeOnDisk == 4096 && i.item.lastUsed == nil)
        #expect(p.items == 1)
        #expect(d.groups.first?.title == "Logs" && d.free.withPurgeable == 2000)
        try await stop(client)
    }

    @Test func twoRequestsDoNotMix() async throws {
        let arms = FakeEngine.helloOK + "\n" + """
        scan) printf '\(FakeEngine.scanDone)\\n' "$id";;
        status) printf '{"type":"status","request_id":"%s","version":"fake","full_disk_access":"granted","locations":[]}\\n' "$id";;
        """
        let fake = try FakeEngine(arms: arms)
        defer { fake.cleanup() }
        let client = fake.client()
        try await hello(client)
        let a = try await client.scan(modules: ["cleanup"])
        let b = try await client.status()
        #expect(a.id != b.id)
        let (ea, eb) = try await (collect(a), collect(b))
        #expect(ea.count == 1 && eb.count == 1)
        guard case .status(let s) = eb[0] else { Issue.record("no status"); return }
        #expect(s.fullDiskAccess == "granted")
        try await stop(client)
    }

    @Test func errorEventEndsStream() async throws {
        let arms = FakeEngine.helloOK + "\n" + #"""
        plan) printf '{"type":"error","request_id":"%s","code":"unknown-session","message":"plan: unknown scan session"}\n' "$id";;
        """#
        let fake = try FakeEngine(arms: arms)
        defer { fake.cleanup() }
        let client = fake.client()
        try await hello(client)
        let events = try await collect(try await client.plan(session: "x", items: ["a"]))
        #expect(events == [.error(ErrorEvent(requestID: events[0].requestID, code: "unknown-session", message: "plan: unknown scan session"))])
        try await stop(client)
    }

    @Test func engineExitingMidScanFinishesStreamWithError() async throws {
        let arms = FakeEngine.helloOK + "\n" + """
        scan) printf '\(FakeEngine.item)\\n' "$id"; exit 3;;
        """
        let fake = try FakeEngine(arms: arms)
        defer { fake.cleanup() }
        let client = fake.client()
        try await hello(client)
        let call = try await client.scan(modules: ["cleanup"])
        let (got, err) = try await within { () async -> (Int, Error?) in
            var n = 0
            do { for try await _ in call.events { n += 1 } } catch { return (n, error) }
            return (n, nil)
        }
        if case EngineError.engineExited(let e)? = err {
            #expect(e.status == 3 && !e.requested && !e.bySignal)
        } else {
            Issue.record("stream should end with engineExited, got \(String(describing: err))")
        }
        #expect(got == 1)
        #expect(try await exits(of: client) == [EngineExit(status: 3)])
        await #expect(throws: EngineError.engineExited(EngineExit(status: 3))) { try await client.status() }
    }

    @Test func aRestartedClientStartsANewEngineAndSaysHelloAgain() async throws {
        // The first process ends at the first scan; the next one is a new process that answers.
        let arms = FakeEngine.helloOK + "\n" + """
        scan) printf '\(FakeEngine.item)\\n' "$id"; if [ ! -f "$0.ran" ]; then : > "$0.ran"; exit 3; fi; printf '\(FakeEngine.scanDone)\\n' "$id";;
        """
        let fake = try FakeEngine(arms: arms)
        defer { fake.cleanup() }
        let client = fake.client()
        try await hello(client)
        let first = try await client.scan(modules: ["cleanup"])
        _ = try? await collect(first)
        #expect(try await exits(of: client) == [EngineExit(status: 3)])
        await #expect(throws: EngineError.engineExited(EngineExit(status: 3))) { try await client.status() }
        // Restart: a fresh process, a fresh hello, and the scan works.
        await client.restart()
        let info = try await hello(client)
        #expect(info.version == "fake")
        let events = try await collect(try await client.scan(modules: ["cleanup"]))
        #expect(events.contains { if case .scanDone = $0 { true } else { false } })
        // A second exit is reported on the new stream, and the client can be restarted again.
        try await stop(client)
        #expect(try await exits(of: client).count == 1)
        await client.restart()
        try await hello(client)
        try await stop(client)
    }

    @Test func aRestartNeverReusesTheRequestIdOfAnEarlierCall() async throws {
        // A late forget(id) or cancel(oldRunID) of the old process must not hit a new request that has the same id.
        let arms = FakeEngine.helloOK + "\n" + """
        scan) printf '\(FakeEngine.scanDone)\\n' "$id";;
        """
        let fake = try FakeEngine(arms: arms)
        defer { fake.cleanup() }
        let client = fake.client()
        try await hello(client)
        let first = try await client.scan(modules: ["cleanup"])
        _ = try await collect(first)
        try await stop(client)
        await client.restart()
        try await hello(client)
        let second = try await client.scan(modules: ["cleanup"])
        _ = try await collect(second)
        #expect(first.id != second.id, "the second call got the id \(second.id) again")
        try await stop(client)
    }

    @Test func slowAndSplitOutputIsAssembledByLine() async throws {
        let arms = FakeEngine.helloOK + "\n" + """
        scan) printf '\(FakeEngine.item)\\n' "$id"; sleep 0.3; printf '{"type":"scan_done",'; sleep 0.3; printf '"request_id":"%s","session":"s","state":"finished"}\\n' "$id";;
        """
        let fake = try FakeEngine(arms: arms)
        defer { fake.cleanup() }
        let client = fake.client()
        try await hello(client)
        let call = try await client.scan(modules: ["cleanup"])
        let start = ContinuousClock.now
        let timed = try await within { () async throws -> [(Duration, EngineEvent)] in
            var out: [(Duration, EngineEvent)] = []
            for try await e in call.events { out.append((ContinuousClock.now - start, e)) }
            return out
        }
        let events = timed.map(\.1)
        let firstAt = timed.first?.0
        let lastAt = timed.last?.0
        #expect(events.count == 2)
        // The item must arrive before the slow tail, not with it. The engine
        // sleeps 0.3 s between the pieces, so the gap holds under any load;
        // an absolute deadline would not.
        #expect((lastAt ?? .zero) - (firstAt ?? .zero) >= .milliseconds(250))
        guard case .scanDone(let d) = events[1] else { Issue.record("no scan_done"); return }
        #expect(d.session == "s")
        try await stop(client)
    }

    @Test func stderrIsCapturedLineByLine() async throws {
        let fake = try FakeEngine(prelude: "echo 'one' >&2; echo 'two' >&2", arms: FakeEngine.helloOK)
        defer { fake.cleanup() }
        let client = fake.client()
        try await hello(client)
        try await stop(client)
        #expect(await client.recentLog() == ["one", "two"])
    }

    @Test func environmentHasOnlyAllowedKeys() async throws {
        let fake = try FakeEngine(prelude: #"printf '%s\n' "$@" > "$0.args"; exec /usr/bin/env > "$0.env""#, arms: FakeEngine.helloOK)
        defer { fake.cleanup() }
        let client = fake.client()
        await #expect(throws: EngineError.self) { try await hello(client) }
        let env = try String(contentsOf: URL(fileURLWithPath: fake.script.path + ".env"), encoding: .utf8)
        let keys = Set(env.split(separator: "\n").compactMap { $0.split(separator: "=", maxSplits: 1).first.map(String.init) })
        // sh itself adds PWD and SHLVL (and _ / OLDPWD) before exec.
        let shellAdded: Set<String> = ["PWD", "SHLVL", "_", "OLDPWD"]
        #expect(keys.subtracting(shellAdded).isSubset(of: ["HOME", "USER", "LOGNAME", "TMPDIR", "PATH", "LANG"]), "\(keys)")
        #expect(env.contains("PATH=/usr/bin:/bin\n") && env.contains("LANG=C\n"))
        let poisoned = EngineClient.minimalEnvironment(from: ["HOME": "/Users/t", "PREEN_TEST_POISON": "1"])
        #expect(poisoned == ["HOME": "/Users/t", "PATH": "/usr/bin:/bin", "LANG": "C"])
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
        try await hello(client)
        let call = try await client.scan(modules: ["cleanup"])
        try await client.cancel(call.id)
        let events = try await collect(call)
        guard case .scanDone(let d)? = events.last else { Issue.record("no scan_done"); return }
        #expect(d.state == "cancelled")
        try await stop(client)
    }

    @Test func stopTerminatesAnEngineThatIgnoresClosedStdin() async throws {
        let fake = try FakeEngine(prelude: "exec sleep 30", arms: FakeEngine.helloOK)
        defer { fake.cleanup() }
        let client = fake.client(grace: .milliseconds(300))
        try await client.start()
        try await stop(client)
        let e = await client.exitStatus
        #expect(e?.requested == true)
    }

    /// Ignores SIGTERM and does not end by itself.
    private static let deaf = "\(FakeEngine.ignoreTERM); while :; do sleep 0.2; done"

    @Test func anEngineThatIgnoresSIGTERMIsKilled() async throws {
        let fake = try FakeEngine(prelude: Self.deaf, arms: FakeEngine.helloOK)
        defer { fake.cleanup() }
        let client = fake.client(grace: .milliseconds(300))
        try await client.start()
        try await fake.untilDeaf()
        let began = ContinuousClock.now
        try await stop(client)
        #expect(ContinuousClock.now - began >= .seconds(3))
        let e = await client.exitStatus
        #expect(e?.bySignal == true && e?.status == SIGKILL)
    }

    @Test(arguments: [true, false]) func anEngineIsKilledOnlyWhenItChangesNothing(_ dryRun: Bool) async throws {
        // It ends by itself after the time a removal would take.
        let arms = FakeEngine.helloOK + "\nexecute) \(FakeEngine.ignoreTERM); n=0; while [ $n -lt 25 ]; do sleep 0.2; n=$((n+1)); done; exit 0;;"
        let fake = try FakeEngine(arms: arms)
        defer { fake.cleanup() }
        let client = fake.client(grace: .milliseconds(300))
        try await hello(client)
        let call = try await client.execute(plan: "p", dryRun: dryRun)
        try await fake.untilDeaf()
        try await stop(client)
        let e = await client.exitStatus
        #expect(e?.bySignal == dryRun && e?.status == (dryRun ? SIGKILL : 0))
        _ = call
    }

    enum RealRun: CaseIterable { case module, uninstall, overview }

    /// The calls the window makes: each names the apps to quit, also when there is none. The engine stays while
    /// the run is open and is killed after the run's end.
    @Test(arguments: RealRun.allCases) func aRealRunOfTheWindowKeepsTheEngineUntilItEnds(_ run: RealRun) async throws {
        let arms = #"""
        hello) printf '{"type":"hello","request_id":"%s","protocol":1,"version":"fake","capabilities":["overview","quit-to-uninstall"]}\n' "$id";;
        execute) \#(FakeEngine.ignoreTERM); n=0; while [ $n -lt 25 ]; do sleep 0.2; n=$((n+1)); done
          : > "$0.ended"
          printf '{"type":"run_done","request_id":"%s","summary":{"deleted":0,"trashed":0,"skipped":0,"failed":0,"freed_bytes":0,"trashed_bytes":0,"dry_run":false}}\n' "$id"
          while :; do sleep 0.2; done;;
        """#
        let fake = try FakeEngine(arms: arms)
        defer { fake.cleanup() }
        let client = fake.client(grace: .milliseconds(300))
        try await hello(client)
        let call = switch run {
        case .module:
            try await client.execute(plan: "p", dryRun: false, removal: .trash, confirmedPermanent: nil, quitOwners: [])
        case .uninstall:
            try await client.executeApps(plan: "p", dryRun: false, removal: .trash, confirmedPermanent: nil,
                                         quitApps: [], settingsApps: [], quitOwners: [])
        case .overview:
            try await client.executeOverview(plan: "p", dryRun: false, quitOwners: [])
        }
        try await fake.untilDeaf()
        try await stop(client)
        #expect(FileManager.default.fileExists(atPath: fake.script.path + ".ended"), "killed during the run")
        let e = await client.exitStatus
        #expect(e?.bySignal == true && e?.status == SIGKILL)
        _ = call
    }

    @Test func aPipeThatAChildKeepsOpenDoesNotHoldTheStop() async throws {
        let fake = try FakeEngine(prelude: "sleep 90 &", arms: FakeEngine.helloOK)
        defer { fake.cleanup() }
        let client = fake.client()
        try await hello(client)
        let began = ContinuousClock.now
        try await stop(client)
        #expect(ContinuousClock.now - began < .seconds(60))
        #expect(await client.exitStatus?.requested == true)
    }

    @Test func exitEndsEveryOpenStream() async throws {
        let arms = FakeEngine.helloOK + "\n" + """
        scan) ;;
        status) exit 4;;
        """
        let fake = try FakeEngine(arms: arms)
        defer { fake.cleanup() }
        let client = fake.client()
        try await hello(client)
        let a = try await client.scan(modules: ["cleanup"])
        let b = try await client.status()
        for call in [a, b] {
            await #expect(throws: EngineError.engineExited(EngineExit(status: 4))) { try await collect(call) }
        }
    }

    @Test func errorWithoutRequestIDEndsEveryOpenRequest() async throws {
        let arms = FakeEngine.helloOK + "\n" + #"""
        scan) ;;
        status) printf '{"type":"error","request_id":"","code":"bad-request","message":"cannot read the request"}\n';;
        ignore) printf '{"type":"ignore","request_id":"%s","module":"cleanup","paths":[]}\n' "$id";;
        """#
        let fake = try FakeEngine(arms: arms)
        defer { fake.cleanup() }
        let client = fake.client()
        try await hello(client)
        let a = try await client.scan(modules: ["cleanup"])
        let b = try await client.status()
        for call in [a, b] {
            await #expect(throws: EngineError.badEvent("engine error without a request: bad-request: cannot read the request")) {
                try await collect(call)
            }
        }
        #expect(await client.recentLog().contains { $0.contains("engine error without a request: bad-request") })
        // The engine is still there and later requests work.
        let ig = try await collect(try await client.ignore(.list, module: "cleanup"))
        guard case .ignore? = ig.first else { Issue.record("no ignore answer: \(ig)"); return }
        try await stop(client)
    }

    @Test func overLongLineEndsItsRequestAndReadingGoesOn() async throws {
        let arms = FakeEngine.helloOK + "\n" + #"""
        scan) printf '{"type":"item","request_id":"%s","item":{"path":"' "$id"; head -c 5000 /dev/zero | tr '\0' a; printf '"}}\n'; printf '{"type":"scan_done","request_id":"%s","session":"s","state":"finished"}\n' "$id";;
        status) printf '{"type":"status","request_id":"%s","version":"fake","full_disk_access":"granted","locations":[]}\n' "$id";;
        """#
        let fake = try FakeEngine(arms: arms)
        defer { fake.cleanup() }
        let client = fake.client(lineLimit: 1024)
        try await hello(client)
        let scan = try await client.scan(modules: ["cleanup"])
        // Its answer was in the dropped line, so the request ends with an error, not a hang.
        await #expect(throws: EngineError.self) { try await collect(scan) }
        let st = try await collect(try await client.status())
        guard case .status(let s)? = st.first else { Issue.record("no status: \(st)"); return }
        #expect(s.fullDiskAccess == "granted")
        let log = await client.recentLog()
        #expect(log.contains { $0.contains("dropped") && $0.contains("over the 1024 byte limit") }, "\(log)")
        try await stop(client)
    }

    @Test func defaultLimitDropsALineOverEightMiB() async throws {
        let arms = FakeEngine.helloOK + "\n" + #"""
        status) head -c 9437184 /dev/zero | tr '\0' a; printf '\n'; printf '{"type":"status","request_id":"%s","version":"fake","full_disk_access":"denied","locations":[]}\n' "$id";;
        """#
        let fake = try FakeEngine(arms: arms)
        defer { fake.cleanup() }
        let client = fake.client()
        try await hello(client)
        let st = try await collect(try await client.status())
        guard case .status(let s)? = st.first else { Issue.record("no status: \(st)"); return }
        #expect(s.fullDiskAccess == "denied")
        #expect(await client.recentLog().contains { $0.contains("9437184 bytes dropped") })
        try await stop(client)
    }
}

@Suite struct LineSplitterTests {
    @Test func linesAcrossChunksAndCRLF() {
        let s = LineSplitter(limit: 100)
        #expect(s.feed(Data("on".utf8)) == [])
        #expect(s.feed(Data("e\r\ntwo\nthr".utf8)) == [.line("one"), .line("two")])
        #expect(s.feed(Data("ee\n".utf8)) == [.line("three")])
        #expect(s.finish() == nil)
        #expect(s.feed(Data("tail".utf8)) == [])
        #expect(s.finish() == .line("tail"))
    }

    @Test func atTheLimitIsKeptOverItIsDropped() {
        let s = LineSplitter(limit: 10)
        #expect(s.feed(Data("0123456789\n0123456789A\nok\r\n".utf8)) ==
                [.line("0123456789"), .dropped(size: 11, head: "0123456789A"), .line("ok")])
        #expect(s.feed(Data("0123456789\r\n".utf8)) == [.line("0123456789")])
    }

    @Test func finishAppliesTheLimitAndStripsCR() {
        let s = LineSplitter(limit: 10)
        // limit + 1 bytes stay buffered (room for a CR), so finish must check.
        #expect(s.feed(Data("0123456789A".utf8)) == [])
        #expect(s.finish() == .dropped(size: 11, head: "0123456789A"))
        #expect(s.feed(Data("0123456789\r".utf8)) == [])
        #expect(s.finish() == .line("0123456789"))
        #expect(s.feed(Data("\r".utf8)) == [])
        #expect(s.finish() == nil)
        #expect(s.feed(Data((String(repeating: "y", count: 30) + "\r").utf8)) == [])
        #expect(s.finish() == .dropped(size: 30, head: String(repeating: "y", count: 30)))
    }

    @Test func skippedLineSizeIgnoresItsCR() {
        let s = LineSplitter(limit: 10)
        #expect(s.feed(Data(String(repeating: "z", count: 20).utf8)) == [])
        #expect(s.feed(Data("\r".utf8)) == [])
        #expect(s.feed(Data("\nok\n".utf8)) == [.dropped(size: 20, head: String(repeating: "z", count: 20)), .line("ok")])
    }

    @Test func overLongLineAcrossChunksIsSkippedToItsNewline() {
        let s = LineSplitter(limit: 10)
        #expect(s.feed(Data("abc".utf8)) == [])
        #expect(s.feed(Data("defghijkl".utf8)) == [])
        #expect(s.feed(Data("mnop\nnext\n".utf8)) == [.dropped(size: 16, head: "abcdefghijklmnop"), .line("next")])
        #expect(s.finish() == nil)
        #expect(s.feed(Data(String(repeating: "x", count: 20).utf8)) == [])
        #expect(s.finish() == .dropped(size: 20, head: String(repeating: "x", count: 20)))
    }

    @Test func headIsCappedAndChunkingDoesNotMatter() {
        var text = ""
        for i in 0..<40 {
            // Long lines above and below the head size, some ending in CRLF.
            let long = i % 2 == 0 ? 300 + i : 70 + i
            text += i % 7 == 3 || i % 5 == 1 ? String(repeating: "L", count: long) : "line \(i)"
            text += i % 3 == 0 ? "\r\n" : "\n"
        }
        text += String(repeating: "T", count: 65) + "\r"
        let data = Data(text.utf8)
        let whole = LineSplitter(limit: 64)
        let expected = whole.feed(data)
        #expect(expected.count == 40)
        #expect(expected.contains(.line("line 0")) && !expected.contains { if case .line(let l) = $0 { l.hasSuffix("\r") } else { false } })
        for case .dropped(let size, let head) in expected {
            #expect(head.utf8.count == min(size, LineSplitter.headBytes) && !head.hasSuffix("\r"))
        }
        let expectedTail = whole.finish()
        #expect(expectedTail == .dropped(size: 65, head: String(repeating: "T", count: 65)))
        for size in [1, 2, 3, 64, 65, 66, 1000] {
            let s = LineSplitter(limit: 64)
            var got: [LinePiece] = []
            var i = 0
            while i < data.count {
                got += s.feed(data[i..<min(data.count, i + size)])
                i += size
            }
            #expect(got == expected, "chunk size \(size)")
            #expect(s.finish() == expectedTail, "chunk size \(size)")
        }
    }
}
