import AppKit
import SwiftUI
import Testing
@testable import PreenKit
@testable import PreenUI

// Pictures of the Settings window with the administrator helper section, one for
// each state. The registration and the connection are fakes: nothing here
// registers a helper or connects to one.

private final class ScreenHelperService: HelperService, @unchecked Sendable {
    let status: HelperServiceStatus
    init(_ status: HelperServiceStatus) { self.status = status }
    func register() throws {}
    func unregister() async throws {}
}

private struct ScreenHelperClient: HelperClient {
    var team: String? = "AAAAAAAAAA"
    var reply: Result<HelperReply, HelperFailure> = .failure(.timedOut)
    func ownTeam() -> String? { team }
    func send(_ request: HelperRequest, timeout: Duration,
              onEvent: (@Sendable (Data) -> Void)?) async -> Result<HelperReply, HelperFailure> { reply }
}

private let screenHello = Result<HelperReply, HelperFailure>.success(HelperReply(events: [], reply: Data(
    #"{"id":"app-1","type":"hello","protocol":1,"build":"00000042","bundle":"/Applications/Preen.app","floor":"00000000","status":"ok","person":{"uid":501,"admin":true},"access":{"trash":"yes","tcc":"no"}}"#.utf8)))

@MainActor
private func helperScene(_ status: HelperServiceStatus, reply: Result<HelperReply, HelperFailure> = .failure(.timedOut),
                         path: String = "/Applications/Preen.app") async -> HelperModel {
    let model = HelperModel(service: ScreenHelperService(status), client: ScreenHelperClient(reply: reply),
                            appBuild: "00000042", bundlePath: path, helloTimeout: .seconds(1))
    await model.refresh()
    return model
}

@MainActor
private func helperDraw(_ view: some View) throws -> Data {
    let framed = view.frame(width: 420).fixedSize(horizontal: false, vertical: true).preferredColorScheme(.light)
    let r = ImageRenderer(content: framed)
    r.scale = 2
    let cg = try #require(r.cgImage, "no image")
    return try #require(NSBitmapImageRep(cgImage: cg).representation(using: .png, properties: [:]))
}

@MainActor
private func helperSnapshot(_ name: String, _ model: HelperModel) async throws {
    // The Settings window follows the system's look; it is drawn in the light one here.
    let view = SettingsView(preferences: Preferences(store: MemoryPreferenceStore()), helper: model)
        .background(Color(white: 0.93))
    var last = try helperDraw(view)
    var run = 1
    for _ in 0..<30 {
        try await Task.sleep(for: .milliseconds(20))
        let next = try helperDraw(view)
        run = next == last ? run + 1 : 1
        last = next
        if run >= 3 { break }
    }
    #expect(last.count > 5_000, "\(name) looks empty (\(last.count) bytes)")
    if let dir = ProcessInfo.processInfo.environment["PREEN_SCREENS_DIR"], !dir.isEmpty {
        try FileManager.default.createDirectory(atPath: dir, withIntermediateDirectories: true)
        try last.write(to: URL(fileURLWithPath: dir).appendingPathComponent("\(name).png"))
    }
}

@Suite(.serialized) @MainActor
struct HelperScreenTests {
    @Test func notInstalled() async throws {
        let m = await helperScene(.notRegistered)
        #expect(m.state == .notInstalled)
        try await helperSnapshot("helper-01-not-installed", m)
    }

    @Test func needsApproval() async throws {
        let m = await helperScene(.requiresApproval)
        #expect(m.state == .needsApproval)
        try await helperSnapshot("helper-02-needs-approval", m)
    }

    @Test func ready() async throws {
        let m = await helperScene(.enabled, reply: screenHello)
        #expect(m.state == .ready)
        try await helperSnapshot("helper-03-ready", m)
    }

    @Test func wrongPlace() async throws {
        let m = await helperScene(.notRegistered, path: "/Users/kousha/Downloads/Preen.app")
        #expect(m.state == .wrongPlace)
        try await helperSnapshot("helper-04-wrong-place", m)
    }

    @Test func noAnswer() async throws {
        let m = await helperScene(.enabled)
        #expect(m.state == .noAnswer)
        #expect(m.row.text == HelperText.noAnswer && m.row.actions == [.reinstall, .remove])
        try await helperSnapshot("helper-05-no-answer", m)
    }

    @Test func settingsAtTheSmallestHeight() async throws {
        let m = await helperScene(.enabled)
        let view = SettingsView(preferences: Preferences(store: MemoryPreferenceStore()), helper: m)
            .background(Color(white: 0.93))
            .frame(width: 420, height: 560)
        let r = ImageRenderer(content: view.preferredColorScheme(.light))
        r.scale = 2
        let cg = try #require(r.cgImage, "no image")
        let png = try #require(NSBitmapImageRep(cgImage: cg).representation(using: .png, properties: [:]))
        #expect(png.count > 5_000)
        if let dir = ProcessInfo.processInfo.environment["PREEN_SCREENS_DIR"], !dir.isEmpty {
            try FileManager.default.createDirectory(atPath: dir, withIntermediateDirectories: true)
            try png.write(to: URL(fileURLWithPath: dir).appendingPathComponent("part8-49-settings-at-min-size.png"))
        }
    }
}
