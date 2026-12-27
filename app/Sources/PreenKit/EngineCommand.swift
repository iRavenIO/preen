import Foundation

/// The Terminal commands the window shows. The package installs the app, not a `preen` command, so every command
/// names the engine by its full path inside the app. One function builds the start of each of them.
public enum EngineCommand {
    /// The engine's full path inside the app, as the window runs it.
    public static var path: String { PreenKit.engineURL().path }

    /// The path as a shell reads it: as it is when it holds only letters, digits and `/ . _ -`, else in single quotes.
    public static func quoted(_ path: String) -> String {
        let safe = !path.isEmpty && path.unicodeScalars.allSatisfy {
            $0.value < 128 && (CharacterSet.alphanumerics.contains($0) || "/._-".unicodeScalars.contains($0))
        }
        return safe ? path : "'" + path.replacingOccurrences(of: "'", with: "'\\''") + "'"
    }

    /// `sudo <engine path> <rest>`. `rest` is the arguments, already quoted where they need it.
    public static func sudo(_ rest: String, enginePath: String? = nil) -> String {
        "sudo \(quoted(enginePath ?? path)) \(rest)"
    }

    /// A command string the engine sent, with its leading `sudo preen ` or `preen ` replaced. Anything else stays.
    public static func fromEngine(_ command: String, enginePath: String? = nil) -> String {
        for lead in ["sudo preen ", "preen "] where command.hasPrefix(lead) {
            return sudo(String(command.dropFirst(lead.count)), enginePath: enginePath)
        }
        return command
    }
}
