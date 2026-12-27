import SwiftUI
import PreenKit

/// The colours of the lanes and of the parts of the tokens. Both are charts, so they take the colours of data. `data3` is
/// too soft for a mark a few points wide, so no lane has it. Lanes share a colour: the sign and the name before each lane
/// say which it is. `bad` and `warn` keep their meaning: failed or high, and marked.
enum AgentColour {
    struct Pair: Equatable {
        var light, dark: UInt32
        var color: Color { Palette.dynamic(light, dark) }
        init(_ value: (light: UInt32, dark: UInt32)) { (light, dark) = (value.light, value.dark) }
    }

    static let requests = Pair(Palette.data4Hex)
    static let model = Pair(Palette.data1Hex)
    static let commands = Pair(Palette.data2Hex)
    static let files = Pair(Palette.data4Hex)
    static let web = Pair(Palette.data2Hex)
    static let servers = Pair(Palette.data4Hex)
    static let helpers = Pair(Palette.data1Hex)
    static let marked = Pair(Palette.warnHex)
    static let failed = Pair(Palette.badHex)

    /// The grounds the pairs are read on: a card on the window, light and dark.
    static let ground = Palette.tileHex

    static func lane(_ kind: LaneKind) -> Pair {
        switch kind {
        case .requests: requests
        case .model: model
        case .commands: commands
        case .files: files
        case .web: web
        case .servers: servers
        case .helpers: helpers
        case .look: marked
        }
    }

    static func mark(lane kind: LaneKind, failed isFailed: Bool, high: Bool) -> Pair {
        isFailed || high ? failed : lane(kind)
    }

    /// The parts of the bar of tokens, in the order of data.
    static func token(_ kind: AgentTokenPart.Kind) -> Pair {
        switch kind {
        case .input: Pair(Palette.data1Hex)
        case .cacheRead: Pair(Palette.data2Hex)
        case .cacheWrite: Pair(Palette.data3Hex)
        case .output: Pair(Palette.data4Hex)
        }
    }

    /// The sign of a lane, the same as the one of its steps.
    static func symbol(_ kind: LaneKind) -> String {
        switch kind {
        case .requests: symbol(step: "request")
        case .model: symbol(step: "model")
        case .commands: symbol(step: "command")
        case .files: symbol(step: "file_read")
        case .web: symbol(step: "web")
        case .servers: symbol(step: "tool_server")
        case .helpers: symbol(step: "helper")
        case .look: AgentRisk.look.symbol
        }
    }

    /// The sign of the kind of a step.
    static func symbol(step rawKind: String) -> String {
        switch rawKind {
        case "request": "person"
        case "answer": "text.bubble"
        case "thought": "ellipsis.bubble"
        case "model": "cpu"
        case "helper": AgentLogText.kind("helper_agent").symbol
        default: AgentLogText.kind(rawKind).symbol
        }
    }
}
