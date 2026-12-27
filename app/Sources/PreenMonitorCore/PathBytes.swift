/// Paths as macOS hands them over: bytes that need not be text.

/// Nil unless the bytes name one file exactly: whole, absolute, valid UTF-8 and
/// without a zero byte. A name that really holds U+FFFD is valid.
public func usablePath(_ bytes: some Collection<UInt8>, truncated: Bool) -> String? {
    guard !truncated, bytes.first == UInt8(ascii: "/"), !bytes.contains(0) else { return nil }
    return exactText(bytes)
}

/// The path of a file named in a directory. `directory` is nil when it was not usable.
public func joinedPath(directory: String?, name: some Collection<UInt8>) -> String? {
    guard let directory, !name.isEmpty, !name.contains(0), !name.contains(UInt8(ascii: "/")),
        let name = exactText(name)
    else { return nil }
    // The root ends with a slash already.
    return directory.utf8.last == UInt8(ascii: "/") ? directory + name : directory + "/" + name
}

// Decoding replaces broken bytes, so only a text that gives the same bytes back is taken.
private func exactText(_ bytes: some Collection<UInt8>) -> String? {
    let text = String(decoding: bytes, as: UTF8.self)
    return text.utf8.elementsEqual(bytes) ? text : nil
}

/// Whether a close may have left new content. `mappedWritable` is read only for
/// a message version that has the field.
public func closeMayHaveChanged(
    modified: Bool, messageVersion: UInt32, mappedWritable: @autoclosure () -> Bool
) -> Bool {
    modified || (messageVersion >= 6 && mappedWritable())
}
