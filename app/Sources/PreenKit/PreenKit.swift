import Foundation

public enum PreenKit {
    public static let version = "0.1.0"

    /// Where the engine lives inside the app bundle: Contents/Helpers/preen.
    public static func engineURL(in bundle: Bundle = .main) -> URL {
        bundle.bundleURL
            .appendingPathComponent("Contents/Helpers/preen")
    }
}
