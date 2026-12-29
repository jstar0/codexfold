import Darwin
import Foundation

struct CodexFoldReadAheadPolicy {
    private static let preferredReadAheadBytes = 12 * 1024 * 1024
    private static let fallbackReadAheadBytes = 11 * 1024 * 1024
    private static let maximumPrefetchBytes = 96 * 1024 * 1024
    private static let maximumConcurrentPrefetchCount = 8
    private static let maximumScheduledPrefetchCount = 8

    let readAheadBytes: Int
    let concurrentPrefetchCount: Int
    let scheduledPrefetchCount: Int
    let maxCachedBlocks: Int

    init(negotiatedReadBytes: Int) {
        if negotiatedReadBytes >= Self.preferredReadAheadBytes {
            readAheadBytes = Self.preferredReadAheadBytes
        } else {
            readAheadBytes = min(Self.fallbackReadAheadBytes, negotiatedReadBytes)
        }
        scheduledPrefetchCount = max(
            1,
            min(
                Self.maximumScheduledPrefetchCount,
                Self.maximumPrefetchBytes / max(1, readAheadBytes)
            )
        )
        concurrentPrefetchCount = min(
            Self.maximumConcurrentPrefetchCount,
            scheduledPrefetchCount
        )
        maxCachedBlocks = scheduledPrefetchCount + 1
    }
}

extension WireEntry {
    func hasSameObjectIdentity(as other: WireEntry) -> Bool {
        type == other.type &&
            path == other.path &&
            nodeID == other.nodeID
    }

    func hasSameCachedFileData(as other: WireEntry) -> Bool {
        type == .file &&
            other.type == .file &&
            hasSameObjectIdentity(as: other) &&
            size == other.size &&
            allocSize == other.allocSize &&
            modifyTime.tv_sec == other.modifyTime.tv_sec &&
            modifyTime.tv_nsec == other.modifyTime.tv_nsec &&
            changeTime.tv_sec == other.changeTime.tv_sec &&
            changeTime.tv_nsec == other.changeTime.tv_nsec
    }

    func hasSameCachedDirectoryContents(as other: WireEntry) -> Bool {
        type == .directory &&
            other.type == .directory &&
            hasSameObjectIdentity(as: other) &&
            contentGeneration == other.contentGeneration &&
            modifyTime.tv_sec == other.modifyTime.tv_sec &&
            modifyTime.tv_nsec == other.modifyTime.tv_nsec &&
            changeTime.tv_sec == other.changeTime.tv_sec &&
            changeTime.tv_nsec == other.changeTime.tv_nsec
    }
}

/// Listings of folders that somebody is still reading in parts, each under its
/// own number. The oldest go first when there are too many entries in all.
final class DirectoryListings<Element> {
    private let limit: Int
    private let lock = NSLock()
    private var listings: [(id: UInt64, entries: [Element])] = []
    private var lastID: UInt64 = 0

    init(limit: Int = 32_768) {
        self.limit = limit
    }

    func add(_ entries: [Element]) -> UInt64 {
        lock.lock()
        defer { lock.unlock() }
        lastID += 1
        listings.append((lastID, entries))
        var total = listings.reduce(0) { $0 + $1.entries.count }
        while listings.count > 1, total > limit || listings.count > 256 {
            total -= listings.removeFirst().entries.count
        }
        return lastID
    }

    subscript(id: UInt64) -> [Element]? {
        lock.lock()
        defer { lock.unlock() }
        return listings.first { $0.id == id }?.entries
    }
}

/// The files the kernel knows, by their path, for as long as it knows them.
final class KnownFiles<Item: AnyObject> {
    private struct Known {
        weak var item: Item?
    }

    private let lock = NSLock()
    private var files: [String: Known] = [:]
    private var tidyAt = 4096

    subscript(path: String) -> Item? {
        lock.lock()
        defer { lock.unlock() }
        return files[path]?.item
    }

    func add(_ item: Item, at path: String) {
        lock.lock()
        defer { lock.unlock() }
        files[path] = Known(item: item)
        if files.count > tidyAt {
            files = files.filter { $0.value.item != nil }
            tidyAt = max(4096, files.count * 2)
        }
    }

    func forget(_ item: Item, at path: String) {
        lock.lock()
        defer { lock.unlock() }
        if files[path]?.item === item { files.removeValue(forKey: path) }
    }

    /// Moves a file, or a folder with what is inside, and returns what moved
    /// with its new paths.
    func move(from source: String, to destination: String) -> [(item: Item, path: String)] {
        lock.lock()
        defer { lock.unlock() }
        files.removeValue(forKey: destination)
        var moved: [(item: Item, path: String)] = []
        for (path, known) in files where path == source || path.hasPrefix(source + "/") {
            files.removeValue(forKey: path)
            guard let item = known.item else { continue }
            moved.append((item, destination + path.dropFirst(source.count)))
        }
        for (item, path) in moved { files[path] = Known(item: item) }
        return moved
    }
}

func writeRequiresKernelCacheInvalidation(
    previousSize: UInt64,
    offset: Int64,
    writtenBytes: Int,
    visibleSize: UInt64
) -> Bool {
    guard offset >= 0, writtenBytes >= 0 else { return true }
    let (literalEnd, overflow) = UInt64(offset).addingReportingOverflow(UInt64(writtenBytes))
    guard !overflow else { return true }
    return visibleSize != max(previousSize, literalEnd)
}

final class CodexFoldCachedReadBlock {
    let count: Int
    private let data: Data

    init(data: Data) {
        self.count = data.count
        self.data = data
    }

    func copyBytes(
        from sourceOffset: Int,
        count requestedCount: Int,
        to destination: UnsafeMutableRawPointer
    ) -> Bool {
        guard sourceOffset >= 0,
              requestedCount >= 0,
              sourceOffset <= count,
              requestedCount <= count - sourceOffset else {
            return false
        }
        guard requestedCount > 0 else { return true }

        data.withUnsafeBytes { source in
            _ = Darwin.memcpy(
                destination,
                source.baseAddress!.advanced(by: sourceOffset),
                requestedCount
            )
        }
        return true
    }
}
