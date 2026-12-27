import Foundation

/// What is known of running code, from its audit token.
public struct CodeFacts: Hashable, Sendable {
    /// The identifier of the signature. Empty when unsigned.
    public var identifier: String
    public var team: String?
    public var valid: Bool
    /// Signed by Apple. It counts only with a valid signature.
    public var apple: Bool
    /// The bundle identifier and the name of the outermost app.
    public var bundleID: String?
    public var name: String
    /// The code hash, or the path: it tells apart programs whose identifier cannot be trusted.
    public var codeID: String

    public init(
        identifier: String, team: String? = nil, valid: Bool, apple: Bool = false, bundleID: String? = nil,
        name: String = "", codeID: String
    ) {
        self.identifier = identifier
        self.team = team
        self.valid = valid
        self.apple = apple
        self.bundleID = bundleID
        self.name = name
        self.codeID = codeID
    }

    var validTeam: String? { valid && team?.isEmpty == false ? team : nil }
    var validApple: Bool { valid && apple }
}

public enum FlowProto: String, Sendable {
    case tcp, udp, other
}

public enum FlowWay: String, Sendable {
    case inbound = "in"
    case out
}

/// The outermost app a program lies in, from a complete path. Nil when the path is not complete or
/// holds no app.
public func outermostApp(ofProgram path: String) -> String? {
    let parts = path.split(separator: "/", omittingEmptySubsequences: false).map(String.init)
    guard parts.count > 2, parts[0].isEmpty,
        !parts.dropFirst().contains(where: { $0.isEmpty || $0 == "." || $0 == ".." })
    else { return nil }
    // The last part is the program itself, not a folder it lies in.
    for i in 1..<(parts.count - 1) where parts[i].utf8.count > 4 && asciiLower(parts[i]).hasSuffix(".app") {
        return parts[0...i].joined(separator: "/")
    }
    return nil
}

/// Only ASCII letters change: the full rules of Unicode would make a Kelvin sign fit a "k".
func asciiLower(_ text: String) -> String {
    String(decoding: text.utf8.map { (65...90).contains($0) ? $0 | 32 : $0 }, as: UTF8.self)
}

public struct FlowFacts: Equatable, Sendable {
    public var app: CodeFacts?
    public var program: CodeFacts?
    /// The far end: 4 or 16 bytes. An IPv4 address inside IPv6 is kept as the IPv4 address.
    public let address: [UInt8]
    public var host: String?
    /// The port the connection goes to: of the far end for one that goes out, of this Mac for one that
    /// comes in. The rules mean the same.
    public var port: UInt16
    public var proto: FlowProto
    public var way: FlowWay
    /// The processes behind the flow: the app's and the one that opened it, when they differ. A cut of
    /// either counts.
    public var processes: [CutProc] = []

    public init(
        app: CodeFacts?, program: CodeFacts?, address: [UInt8], host: String? = nil, port: UInt16,
        proto: FlowProto = .tcp, way: FlowWay = .out
    ) {
        self.app = app
        self.program = program
        self.address = unmapped(address)
        self.host = host
        self.port = port
        self.proto = proto
        self.way = way
    }

    /// Whom the flow belongs to: the app, else the program.
    public var subject: CodeFacts? { app ?? program }

    public var isLoopback: Bool {
        if address.count == 4 { return address[0] == 127 }
        return address.count == 16 && address.dropLast().allSatisfy { $0 == 0 } && address[15] == 1
    }

    /// Loopback, the local network, multicast and broadcast.
    public var isLocal: Bool {
        if isLoopback { return true }
        let a = address
        if a.count == 4 {
            return a[0] == 10 || (a[0] == 172 && a[1] & 0xF0 == 16) || (a[0] == 192 && a[1] == 168)
                || (a[0] == 169 && a[1] == 254) || a[0] & 0xF0 == 224 || a == [255, 255, 255, 255]
        }
        guard a.count == 16 else { return false }
        return (a[0] == 0xFE && a[1] & 0xC0 == 0x80) || a[0] & 0xFE == 0xFC || a[0] == 0xFF
    }
}
