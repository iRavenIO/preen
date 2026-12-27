/// What macOS says a followed program did to a file, for the events that are not one change of one path.
/// A path is nil when macOS cut it short.
public enum FollowedFile: Sendable {
    case cloned(to: String?)
    case hardLinked(to: String?)
    case exchanged(String?, String?)
    case closed(String?, modified: Bool, messageVersion: UInt32, mappedWritable: Bool)
}

/// The changes the helper is told of. A path of nil is counted as lost.
public func followedChanges(_ event: FollowedFile) -> [(op: FollowOp, path: String?)] {
    switch event {
    case .cloned(let path), .hardLinked(let path): [(.create, path)]
    case .exchanged(let one, let two): [(.modify, one), (.modify, two)]
    case .closed(let path, let modified, let version, let mapped):
        closeMayHaveChanged(modified: modified, messageVersion: version, mappedWritable: mapped)
            ? [(.modify, path)] : []
    }
}
