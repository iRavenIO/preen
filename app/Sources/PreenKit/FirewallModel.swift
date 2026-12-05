import Foundation
import Observation

/// The Firewall screen: the rules, the lists and the state the helper holds. Reading is not a scan and never
/// blocks the sidebar. Each change asks the owner check first, goes to the helper through the engine, and its
/// answer is the state shown. One change at a time.
@MainActor @Observable
public final class FirewallModel {
    public enum State: Equatable, Sendable {
        case loading
        case ready(FwState)
        case noHelper
        case failed(String)
    }

    /// What one change ended with.
    public enum ChangeOutcome: Equatable, Sendable {
        /// The helper took it; the reply is the state shown.
        case done
        /// Another change was still running: nothing was sent.
        case busy
        /// The owner check did not approve: nothing was sent. The words are the owner check's line.
        case notApproved(String)
        /// The engine or the helper refused the rule; the words say why.
        case badRequest(String)
        /// Any other failure, in words.
        case failed(String)
    }

    public private(set) var state: State = .loading
    /// True while one change runs: the controls are off.
    public private(set) var busy = false
    /// The last quiet line: a change that was not approved or did not work.
    public private(set) var line: String?

    @ObservationIgnored private let client: any EngineService
    @ObservationIgnored private let ownerCheck: any OwnerCheck
    @ObservationIgnored private var reading = false

    public init(client: any EngineService, ownerCheck: any OwnerCheck = LocalOwnerCheck()) {
        self.client = client; self.ownerCheck = ownerCheck
    }

    /// The state shown, when there is one.
    public var current: FwState? {
        if case .ready(let s) = state { return s }
        return nil
    }

    /// True when the firewall is on, as last read.
    public var isOn: Bool { current?.enabled ?? false }

    /// The screen appeared: read the state.
    public func screenAppeared() async { await load() }

    /// Reads the state. A first read that fails shows the failure; a later one keeps the state and says so.
    public func load() async {
        guard !reading else { return }
        reading = true
        defer { reading = false }
        if current == nil { state = .loading }
        do {
            take(try await client.firewallState())
        } catch {
            switch Self.split(error) {
            case (FirewallModel.noHelperCode, _):
                state = .noHelper
            case (_, let words):
                if current != nil { line = words } else { state = .failed(words) }
            }
        }
    }

    /// Turns the firewall on or off.
    @discardableResult
    public func setOn(_ on: Bool) async -> ChangeOutcome {
        await change(reason: on ? OwnerText.firewallOn : OwnerText.firewallOff) { c in try await c.firewallEnable(on) }
    }

    /// Adds one rule.
    @discardableResult
    public func add(_ rule: FwNewRule) async -> ChangeOutcome {
        await change(reason: OwnerText.firewallAdd) { c in try await c.firewallAdd(rule) }
    }

    /// Removes one rule by its id.
    @discardableResult
    public func remove(id: String) async -> ChangeOutcome {
        await change(reason: OwnerText.firewallRemove) { c in try await c.firewallRemove(id: id) }
    }

    /// Turns one built-in list on or off.
    @discardableResult
    public func setList(_ list: String, on: Bool) async -> ChangeOutcome {
        await change(reason: OwnerText.firewallList) { c in try await c.firewallList(list, on: on) }
    }

    static let noHelperCode = "fw-no-helper"

    private func change(reason: String, _ send: @Sendable (any EngineService) async throws -> FwState) async -> ChangeOutcome {
        guard !busy else { return .busy }
        busy = true
        defer { busy = false }
        let check = await ownerCheck.confirm(reason: reason)
        if let refused = check.line {
            line = refused
            return .notApproved(refused)
        }
        line = nil
        do {
            take(try await send(client))
            return .done
        } catch {
            let (code, words) = Self.split(error)
            switch code {
            case Self.noHelperCode:
                // The page says it in its own line, with the way to Settings.
                state = .noHelper
                return .failed(words)
            case "bad-request":
                line = words
                return .badRequest(words)
            default:
                line = words
                return .failed(words)
            }
        }
    }

    private func take(_ s: FwState) {
        state = .ready(s)
    }

    /// The engine's code and sentence of an error; for any other error, no code and the window's own words.
    static func split(_ error: Error) -> (String, String) {
        if case EngineError.engine(let code, let message) = error {
            let words = DisplayText.safe(message).trimmingCharacters(in: .whitespaces)
            return (code, words.isEmpty ? FirewallText.noAnswer : words)
        }
        return ("", FirewallText.noAnswer)
    }
}
