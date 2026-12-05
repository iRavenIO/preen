import Foundation
import Observation

// The Overview's Large Files step (design 2026-12-05, section 3): the window runs the Large Files scan through the
// Large Files screen's own model, after the Overview's scan, as it runs the Malware scan. The result is a card with
// Review. Nothing of it is ticked and nothing of it enters the Overview's plan: these are a person's documents, and
// they are chosen one by one on their own screen.

@MainActor
@Observable
public final class OverviewLargeFiles {
    public enum Phase: Equatable, Sendable {
        /// Not run, or the Large Files screen was busy with its own work.
        case none
        case scanning
        /// The scan ended: how many files it found and their size on disk.
        case found(count: Int, bytes: Int64)
        /// The scan needs a permission: the quiet line says which.
        case needsAccess(String)
        case failed(String)
    }

    public private(set) var phase: Phase = .none
    /// The Large Files screen's model: Review opens it holding this scan.
    @ObservationIgnored public let files: FilesModel

    @ObservationIgnored private var stopRequested = false

    public init(files: FilesModel) { self.files = files }

    /// One Large Files scan of the home folder, or of the folder the person chose on that screen. A screen that is
    /// busy (scanning, asking, cleaning) is left alone.
    func scan() async {
        switch files.state {
        case .scanning, .running, .confirm:
            phase = .none
            return
        case .start:
            break
        default:
            files.startOver()
        }
        if files.folder == nil { files.chooseFolder(files.home) }
        phase = .scanning
        stopRequested = false
        await files.scan()
        if stopRequested {
            stopRequested = false
            phase = .none
            return
        }
        switch files.state {
        case .list:
            phase = .found(count: files.items.count, bytes: files.items.reduce(0) { $0 + $1.sizeOnDisk })
        case .start where files.startNeedsAccess:
            phase = .needsAccess(files.startMessage ?? OverviewText.largeFilesNeedAccess)
        case .failed(let message, _):
            phase = .failed(message)
        case .start:
            if let m = files.startMessage { phase = .failed(m) } else { phase = .none }
        default:
            phase = .none
        }
    }

    func reset() { phase = .none }

    /// Stops the scan that runs, with the Large Files screen's own cancel.
    func stop() async {
        guard phase == .scanning, !stopRequested else { return }
        stopRequested = true
        await files.cancel()
    }

    /// When the Large Files scan last heard from the engine, as text: a change means the scan is moving.
    var progressMark: String {
        files.lastEventAt.map { String($0.timeIntervalSinceReferenceDate) } ?? ""
    }
}
