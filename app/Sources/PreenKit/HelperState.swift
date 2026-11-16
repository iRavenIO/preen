import Foundation

/// The states of the root helper that the app shows (design section 7.1), and
/// `notAdmin`: the helper answered, and the person is not an administrator.
public enum HelperState: Equatable, Sendable {
    /// The app's own signature has no team (an ad hoc build).
    case unsigned
    /// The app does not run from /Applications/Preen.app, or runs translocated.
    case wrongPlace
    case notInstalled
    case needsApproval
    /// Registered and enabled, no answer yet.
    case starting
    case ready
    /// The helper answered with another build or bundle path: it is registered again.
    case updating
    case olderThanBefore
    /// Enabled, but silent twice, or still different after an update.
    case noAnswer
    case notAdmin
}

/// What service management says about the helper's registration.
public enum HelperServiceStatus: Equatable, Sendable {
    case notRegistered
    case enabled
    case requiresApproval
    case notFound
}

/// What the helper did when the app last said `hello`.
public enum HelloProbe: Equatable, Sendable {
    case notAsked
    case answered(HelperHello)
    /// An error reply, with its code.
    case refused(code: String)
    /// No answer: a timeout or a broken connection. `times` counts them in a row.
    case silent(times: Int)
}

/// Everything the state is made from. All plain values.
public struct HelperFacts: Equatable, Sendable {
    /// Whether the app's signature has a team.
    public var hasTeam: Bool
    /// Whether the app runs from /Applications/Preen.app and not translocated.
    public var inPlace: Bool
    public var status: HelperServiceStatus
    public var hello: HelloProbe
    /// The app's own build number (`CFBundleVersion`).
    public var appBuild: String
    /// The app's own bundle path, which the helper must report back.
    public var appBundlePath: String
    /// How many times the app re-registered the helper because of a different build.
    public var updateTries: Int

    public init(hasTeam: Bool, inPlace: Bool, status: HelperServiceStatus, hello: HelloProbe = .notAsked,
                appBuild: String, appBundlePath: String = HelperPlace.applicationsPath, updateTries: Int = 0) {
        self.hasTeam = hasTeam; self.inPlace = inPlace; self.status = status; self.hello = hello
        self.appBuild = appBuild; self.appBundlePath = appBundlePath; self.updateTries = updateTries
    }
}

public enum HelperRules {
    /// Silent twice in a row is `noAnswer` (design 7.1).
    public static let silentLimit = 2
    /// One update that still leaves the helper different is `noAnswer` (design 7.3).
    public static let updateLimit = 1

    /// The one place the state is derived. Order: signature, place, registration,
    /// then what `hello` said.
    public static func state(_ f: HelperFacts) -> HelperState {
        if !f.hasTeam { return .unsigned }
        if !f.inPlace { return .wrongPlace }
        switch f.status {
        case .notRegistered, .notFound: return .notInstalled
        case .requiresApproval: return .needsApproval
        case .enabled: break
        }
        switch f.hello {
        case .notAsked:
            return .starting
        case .silent(let times):
            return times >= silentLimit ? .noAnswer : .starting
        case .refused(let code):
            switch code {
            case "older-than-before": return .olderThanBefore
            case "not-admin": return .notAdmin
            default: return .noAnswer
            }
        case .answered(let hello):
            if hello.status == "older-than-before" { return .olderThanBefore }
            if !hello.person.admin { return .notAdmin }
            if matches(hello, appBuild: f.appBuild, appBundlePath: f.appBundlePath) { return .ready }
            return f.updateTries >= updateLimit ? .noAnswer : .updating
        }
    }

    /// Same protocol, same build, same bundle path.
    public static func matches(_ hello: HelperHello, appBuild: String, appBundlePath: String) -> Bool {
        hello.protocolVersion == HelperWire.protocolVersion
            && sameBuild(hello.build, appBuild)
            && HelperPlace.same(hello.bundle, appBundlePath)
    }

    /// Build numbers are padded numbers: "00000012" and "12" are the same build.
    static func sameBuild(_ a: String, _ b: String) -> Bool {
        let x = a.trimmingCharacters(in: .whitespaces), y = b.trimmingCharacters(in: .whitespaces)
        if x.isEmpty || y.isEmpty { return false }
        if let m = UInt64(x), let n = UInt64(y) { return m == n }
        return x == y
    }
}

/// Where the app must run for macOS to start the helper.
public enum HelperPlace {
    public static let applicationsPath = "/Applications/Preen.app"

    /// True only for /Applications/Preen.app itself. A translocated copy runs from
    /// a random folder, so it is never equal.
    public static func isApplications(_ bundlePath: String) -> Bool {
        same(bundlePath, applicationsPath) && !bundlePath.contains("/AppTranslocation/")
    }

    /// Two bundle paths name the same place, ignoring a trailing slash and dot parts.
    public static func same(_ a: String, _ b: String) -> Bool {
        norm(a) == norm(b) && !norm(a).isEmpty
    }

    private static func norm(_ p: String) -> String {
        guard !p.isEmpty else { return "" }
        return URL(fileURLWithPath: p).standardizedFileURL.path
    }
}
