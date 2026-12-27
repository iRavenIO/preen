import CoreServices
import Foundation

/// The system's report of changed files (FSEvents), as the person's own process: no root, no file is opened.
@MainActor
public final class FolderEvents: FolderWatching {
    private final class Receiver: Sendable {
        let changed: @Sendable ([FolderChange]) -> Void
        init(_ changed: @escaping @Sendable ([FolderChange]) -> Void) { self.changed = changed }
    }

    private let latency: TimeInterval
    private let queue = DispatchQueue(label: "preen.folder-events", qos: .utility)
    private var stream: FSEventStreamRef?

    public init(latency: TimeInterval = 2) { self.latency = latency }

    public func start(_ paths: [String], changed: @escaping @Sendable ([FolderChange]) -> Void) {
        stop()
        stream = Self.open(paths, latency: latency, queue: queue, changed: changed)
    }

    /// Outside the main actor: the system calls these closures on the stream's queue, and one that belonged to the
    /// main actor would stop the app there.
    private nonisolated static func open(_ paths: [String], latency: TimeInterval, queue: DispatchQueue,
                                         changed: @escaping @Sendable ([FolderChange]) -> Void) -> FSEventStreamRef? {
        let receiver = Receiver(changed)
        defer { withExtendedLifetime(receiver) {} }
        // The stream holds the receiver and lets it go when it is released.
        var context = FSEventStreamContext(
            version: 0, info: Unmanaged.passUnretained(receiver).toOpaque(),
            retain: { info in info.map { UnsafeRawPointer(Unmanaged<AnyObject>.fromOpaque($0).retain().toOpaque()) } },
            release: { info in info.map { Unmanaged<AnyObject>.fromOpaque($0).release() } },
            copyDescription: nil)
        let callback: FSEventStreamCallback = { _, info, count, eventPaths, eventFlags, _ in
            guard let info else { return }
            let receiver = Unmanaged<Receiver>.fromOpaque(info).takeUnretainedValue()
            let paths = unsafeBitCast(eventPaths, to: NSArray.self)
            let dropped = kFSEventStreamEventFlagMustScanSubDirs | kFSEventStreamEventFlagUserDropped
                | kFSEventStreamEventFlagKernelDropped
            var out: [FolderChange] = []
            for i in 0..<count {
                guard let path = paths[i] as? String else { continue }
                let flags = Int(eventFlags[i])
                out.append(FolderChange(
                    path,
                    movedFolder: flags & kFSEventStreamEventFlagItemIsDir != 0
                        && flags & kFSEventStreamEventFlagItemRenamed != 0,
                    mustScan: flags & dropped != 0))
            }
            receiver.changed(out)
        }
        let flags = kFSEventStreamCreateFlagFileEvents | kFSEventStreamCreateFlagUseCFTypes
        guard let made = FSEventStreamCreate(nil, callback, &context, paths as CFArray,
                                             FSEventStreamEventId(kFSEventStreamEventIdSinceNow), latency,
                                             FSEventStreamCreateFlags(flags)) else { return nil }
        FSEventStreamSetDispatchQueue(made, queue)
        guard FSEventStreamStart(made) else {
            FSEventStreamInvalidate(made)
            FSEventStreamRelease(made)
            return nil
        }
        return made
    }

    public func stop() {
        guard let stream else { return }
        self.stream = nil
        FSEventStreamStop(stream)
        FSEventStreamInvalidate(stream)
        FSEventStreamRelease(stream)
    }
}
