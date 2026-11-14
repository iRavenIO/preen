import Foundation

public enum PreenKit {
    public static let version = "0.1.0"

    /// Where the engine lives inside the app bundle: Contents/Helpers/preen.
    public static func engineURL(in bundle: Bundle = .main) -> URL {
        bundle.bundleURL
            .appendingPathComponent("Contents/Helpers/preen")
    }

    /// Where the engine keeps its operations log. The engine does not report
    /// the path, so this mirrors its default records folder.
    public static func operationsLogURL(home: URL = FileManager.default.homeDirectoryForCurrentUser) -> URL {
        home.appendingPathComponent("Library/Application Support/preen/operations.jsonl")
    }
}
