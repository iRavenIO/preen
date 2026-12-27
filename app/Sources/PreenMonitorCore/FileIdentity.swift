/// One version of one file on disk.
public struct FileIdentity: Hashable, Sendable {
    public var device: Int64
    public var inode: UInt64
    public var size: Int64
    /// Inode change time.
    public var changeSeconds: Int64
    public var changeNanoseconds: Int64

    public init(device: Int64, inode: UInt64, size: Int64, changeSeconds: Int64, changeNanoseconds: Int64) {
        self.device = device
        self.inode = inode
        self.size = size
        self.changeSeconds = changeSeconds
        self.changeNanoseconds = changeNanoseconds
    }
}
