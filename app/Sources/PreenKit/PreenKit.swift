import Foundation

public enum PreenKit {
    public static let version = "0.1.0"

    /// Where the engine lives inside the app bundle: Contents/Helpers/preen.
    public static func engineURL(in bundle: Bundle = .main) -> URL {
        bundle.bundleURL
            .appendingPathComponent("Contents/Helpers/preen")
    }

    /// The engine's operations log: the path it reported, or, when it sent
    /// none (an older engine), its default records folder.
    public static func operationsLogURL(reported: String? = nil,
                                        home: URL = FileManager.default.homeDirectoryForCurrentUser) -> URL {
        if let reported, !reported.isEmpty { return URL(fileURLWithPath: reported) }
        return home.appendingPathComponent("Library/Application Support/preen/operations.jsonl")
    }
}
