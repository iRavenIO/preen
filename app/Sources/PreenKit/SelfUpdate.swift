import Foundation
import Observation

// A newer version of Preen itself. The engine asks the source, downloads the package and checks it; the helper checks it
// again and installs it. Without the helper the person opens the package, and macOS asks for their password.

/// The answer of `self_check`. Another state than these is an error of the engine.
public struct SelfUpdateEvent: Decodable, Sendable, Equatable {
    public enum State: String, Decodable, Sendable { case newer, current, unversioned }
    public var requestID: String
    public var state: State
    public var version: String
    public var newVersion: String?
    public var size: Int64?
    enum CodingKeys: String, CodingKey { case requestID = "request_id", state, version, newVersion = "new_version", size }
}

public struct SelfProgressEvent: Decodable, Sendable, Equatable {
    public var requestID: String
    public var done: Int64
    public var total: Int64
    enum CodingKeys: String, CodingKey { case requestID = "request_id", done, total }
}

/// The end of `self_fetch`.
public struct SelfReadyEvent: Decodable, Sendable, Equatable {
    public enum State: String, Decodable, Sendable { case ready, refused }
    public var requestID: String
    public var state: State
    public var reason: String?
    public var newVersion: String
    public var path: String?
    enum CodingKeys: String, CodingKey { case requestID = "request_id", state, reason, newVersion = "new_version", path }
}

/// Hands the package to the helper of this Mac.
public protocol PreenInstalling: Sendable {
    /// Whether the helper runs and can update Preen.
    func ready() async -> Bool
    /// Sends the package. It returns once the helper has checked it and is about to install it.
    func install(_ file: URL) async throws
}

/// What is kept over a start of Preen.
struct SelfUpdateMemory: Codable, Equatable {
    /// The version that was being installed when Preen ended, and the one before it.
    var tried: String?
    var from: String?
    /// A version that did not start. It is not installed by itself again.
    var failed: String?
    /// The version the person got a message about.
    var told: String?
}

@Observable @MainActor
public final class SelfUpdate {
    public enum Phase: Equatable { case idle, checking, downloading(Int64, Int64), installing }

    public private(set) var phase: Phase = .idle
    /// The newer version, and its checked package once it is downloaded.
    public private(set) var offered: String?
    public private(set) var package: URL?
    /// What the last step came to, in words.
    public private(set) var note: String?
    /// The menu bar names the version until the person says Later.
    public private(set) var later = false

    /// The version that runs.
    @ObservationIgnored public let current: String
    @ObservationIgnored private let client: any EngineService
    @ObservationIgnored private let installer: any PreenInstalling
    @ObservationIgnored private let store: any PreferenceStore
    /// False while Preen changes something, holds an agent or already quits.
    @ObservationIgnored public var canQuit: @MainActor () -> Bool = { false }
    /// Whether the person has the window open.
    @ObservationIgnored public var isInUse: @MainActor () -> Bool = { true }
    @ObservationIgnored public var quit: @MainActor () -> Void = {}
    /// Shows the package in the Finder.
    @ObservationIgnored public var reveal: @MainActor (String) -> Void = { _ in }
    @ObservationIgnored public var post: (@MainActor (PostedAlert) async -> Void)?

    static let memoryKey = "updates.self"
    private var memory: SelfUpdateMemory {
        didSet {
            guard memory != oldValue, let d = try? JSONEncoder().encode(memory) else { return }
            store.set(String(decoding: d, as: UTF8.self), forKey: Self.memoryKey)
        }
    }

    public init(client: any EngineService, installer: any PreenInstalling, current: String, store: any PreferenceStore) {
        self.client = client; self.installer = installer; self.current = current; self.store = store
        memory = store.string(forKey: Self.memoryKey).flatMap {
            try? JSONDecoder().decode(SelfUpdateMemory.self, from: Data($0.utf8))
        } ?? SelfUpdateMemory()
        guard let tried = memory.tried else { return }
        if memory.from == current {
            note = SelfUpdateText.wentBack(tried, current)
            memory.failed = tried
        } else {
            note = SelfUpdateText.done(current)
            memory.failed = nil
        }
        memory.tried = nil
        memory.from = nil
    }

    public var isBusy: Bool { phase != .idle }

    /// The button: asks for a newer version and downloads it. Nothing is installed.
    public func check() async {
        guard !isBusy else { return }
        note = nil
        defer { phase = .idle }
        await fetch()
    }

    /// A part of the daily run. A new version goes in at once when the person has no window of Preen open and Preen
    /// does nothing that a quit would break. Else one message says that it is there.
    public func runDaily() async {
        await check()
        guard let v = offered, package != nil, v != memory.failed else { return }
        if await installQuietly() { return }
        guard memory.told != v else { return }
        memory.told = v
        await post?(PostedAlert(kind: .appUpdates, title: SelfUpdateText.readyTitle(v), body: SelfUpdateText.readyBody,
                                target: .updates))
    }

    /// At the start of Preen, when the daily run is on: what was ready before a restart of the Mac.
    public func atStart() async {
        guard let told = memory.told, told != memory.failed, told != current, !isInUse() else { return }
        await check()
        guard offered != memory.failed else { return }
        _ = await installQuietly()
    }

    private func installQuietly() async -> Bool {
        guard package != nil, !isInUse(), canQuit(), await installer.ready() else { return false }
        // The person may have opened the window while the helper was asked.
        guard !isInUse(), canQuit() else { return false }
        await install()
        return phase == .installing
    }

    /// The button: installs, and Preen quits and opens again. Without the helper the package is shown in the Finder.
    public func install() async {
        guard !isBusy, let package, let v = offered else { return }
        guard canQuit() else { note = SelfUpdateText.busy; return }
        phase = .installing
        guard await installer.ready() else {
            phase = .idle
            note = SelfUpdateText.byHand
            reveal(package.path)
            return
        }
        // Written first: the helper may end Preen at any moment after its answer.
        memory.tried = v
        memory.from = current
        do {
            try await installer.install(package)
            quit()
        } catch {
            memory.tried = nil
            memory.from = nil
            phase = .idle
            note = SelfUpdateText.refused(Self.reason(error))
        }
    }

    private static func reason(_ error: any Error) -> String {
        switch error as? HelperDataProblem {
        case .busy: "busy"
        case .refused(let code): code
        default: ""
        }
    }

    public func putOff() { later = true }

    /// Whether the menu bar names it.
    public var isOfferedInMenu: Bool { package != nil && !later && phase != .installing }

    private func fetch() async {
        do {
            phase = .checking
            var found: String?
            for try await event in try await client.selfCheck().events {
                switch event {
                case .selfUpdate(let e):
                    guard e.state == .newer, let v = e.newVersion else {
                        offered = nil; package = nil
                        note = e.state == .current ? SelfUpdateText.current : SelfUpdateText.unversioned
                        return
                    }
                    found = v
                case .error(let e): throw EngineError.engine(code: e.code, message: e.message)
                default: break
                }
            }
            guard let found else { note = SelfUpdateText.failed; return }
            if found != offered { later = false; package = nil }
            offered = found
            phase = .downloading(0, 0)
            for try await event in try await client.selfFetch(newVersion: found).events {
                switch event {
                case .selfProgress(let p): phase = .downloading(p.done, p.total)
                case .selfReady(let r):
                    if r.state == .ready, r.newVersion == found, let path = r.path { package = URL(fileURLWithPath: path); return }
                    package = nil
                    note = SelfUpdateText.refused(r.reason ?? "")
                    return
                case .error(let e): throw EngineError.engine(code: e.code, message: e.message)
                default: break
                }
            }
            package = nil
            note = SelfUpdateText.failed
        } catch {
            package = nil
            if case .engine(let code, _)? = error as? EngineError, code == "updates-proxy" {
                note = UpdatesText.proxy
            } else {
                note = SelfUpdateText.failed
            }
        }
    }
}

/// The words about Preen's own update.
public enum SelfUpdateText {
    public static let title = "Preen"
    public static let check = "Check for Preen"
    public static let install = "Quit and Install"
    public static let checking = "Looking for a newer version"
    public static let installing = "Installing. Preen closes and opens again."
    public static let current = "This is the newest version."
    public static let unversioned = "This build has no version, so it is not updated."
    public static let failed = "Preen could not get its newest version. Try again later."
    public static let busy = "Preen is still working on something. Try again when it has ended."
    public static let byHand = "The new version is downloaded and checked. Open the package in the Finder; macOS asks for your password."
    public static let readyBody = "Open Updates in Preen and choose Quit and Install. Preen closes, installs it and opens again."

    public static func version(_ v: String) -> String { "Version \(DisplayText.safe(v))" }
    public static func readyTitle(_ v: String) -> String { "Preen \(DisplayText.safe(v)) is ready" }
    public static func ready(_ v: String) -> String { "Version \(DisplayText.safe(v)) is downloaded and checked." }
    public static func done(_ v: String) -> String { "Preen was updated to \(DisplayText.safe(v))." }
    public static func wentBack(_ tried: String, _ now: String) -> String {
        "Version \(DisplayText.safe(tried)) could not be installed or did not start. Version \(DisplayText.safe(now)) is in use."
    }

    /// Why a package was not installed, by the word of the engine or the helper. The version in use stays.
    public static func refused(_ reason: String) -> String {
        switch reason {
        case "signature": "The download is not signed by Preen's developer, so it was not installed."
        case "notary": "Apple has not checked the download, so it was not installed."
        case "content": "The download is damaged or is not Preen, so it was not installed."
        case "version": "The download is not newer than this version, so it was not installed."
        case "place": "Preen updates itself only when it is in the Applications folder."
        case "keep": "Preen could not keep a copy of this version, so nothing was installed."
        case "busy": busy
        default: "The new version was not installed. This version stays in use."
        }
    }
}
