import Darwin
import Dispatch
import ExtensionFoundation
import Foundation
import FSKit
import CryptoKit
import OSLog

@main
struct CodexFoldFSKitModule: UnaryFileSystemExtension {
    init() {
        CodexFoldDescriptorLimit.raise()
        CodexFoldEnd.atOnce()
    }

    var fileSystem: FSUnaryFileSystem & FSUnaryFileSystemOperations {
        CodexFoldFileSystem()
    }
}

/// macOS asks the extension to end whenever the App is updated or registered
/// again. From then on it passes no more requests on, but macOS 27 waits five
/// seconds before it ends the process, and every session hangs meanwhile. The
/// service mounts again as soon as the process is gone. Nothing is lost, because
/// every write waits for the service.
enum CodexFoldEnd {
    private static let asked = DispatchSource.makeSignalSource(
        signal: SIGTERM, queue: DispatchQueue(label: "vip.jstar.codexfold.end", qos: .userInteractive)
    )

    static func atOnce() {
        asked.setEventHandler { _exit(0) }
        asked.resume()
    }
}

/// The extension starts with launchd's 256-descriptor soft limit. An open
/// file can hold a daemon socket, a native descriptor and up to nine
/// prefetch channels with their own sockets, so a burst of
/// concurrent readers exhausted the limit and every mount read failed with
/// EMFILE. Raise the soft limit within the hard limit once at start.
enum CodexFoldDescriptorLimit {
    static let target: rlim_t = 16384

    static func raise() {
        var limit = rlimit()
        guard getrlimit(RLIMIT_NOFILE, &limit) == 0 else { return }
        for wanted in [min(limit.rlim_max, target), min(limit.rlim_max, rlim_t(OPEN_MAX))] where limit.rlim_cur < wanted {
            var raised = limit
            raised.rlim_cur = wanted
            if setrlimit(RLIMIT_NOFILE, &raised) == 0 {
                return
            }
        }
    }
}

/// Bounds prefetch channels across every open file, so descriptor use stays
/// fixed however many files are read at once. A file that cannot get a
/// channel is still read through its own handle, only without prefetch.
enum CodexFoldPrefetchBudget {
    static let limit = 48
    private static let lock = NSLock()
    private static var used = 0

    static func reserve() -> Bool {
        lock.lock()
        defer { lock.unlock() }
        guard used < limit else { return false }
        used += 1
        return true
    }

    static func release() {
        lock.lock()
        used = max(0, used - 1)
        lock.unlock()
    }
}

final class CodexFoldFileSystem: FSUnaryFileSystem, FSUnaryFileSystemOperations {
    private let logger = Logger(
        subsystem: "vip.jstar.codexfold.fskitprofileprobe.module",
        category: "resource"
    )
    private let lock = NSLock()
    private var activeResourceURL: URL?
    private weak var activeVolume: CodexFoldVolume?

    func probeResource(
        resource: FSResource,
        replyHandler: @escaping (FSProbeResult?, (any Error)?) -> Void
    ) {
        guard let pathResource = resource as? FSPathURLResource else {
            replyHandler(nil, POSIXError(.EINVAL))
            return
        }
        let containerID = FSContainerIdentifier(uuid: volumeIdentifier(for: pathResource.url).uuid)
        replyHandler(.usable(name: "CodexFold", containerID: containerID), nil)
    }

    func loadResource(
        resource: FSResource,
        options: FSTaskOptions,
        replyHandler: @escaping (FSVolume?, (any Error)?) -> Void
    ) {
        guard let pathResource = resource as? FSPathURLResource else {
            replyHandler(nil, POSIXError(.EINVAL))
            return
        }
        let url = pathResource.url
        let volumeID = volumeIdentifier(for: url)
        let scoped = url.startAccessingSecurityScopedResource()
        logger.notice("loadResource started scoped=\(scoped, privacy: .public)")
        do {
            var isDirectory = ObjCBool(false)
            guard FileManager.default.fileExists(atPath: url.path, isDirectory: &isDirectory) else {
                logger.error("resource path is missing")
                throw POSIXError(.ENOENT)
            }
            logger.notice("resource inspected directory=\(isDirectory.boolValue, privacy: .public)")
            let descriptorURL = isDirectory.boolValue
                ? url.appendingPathComponent("descriptor.bin", isDirectory: false)
                : url
            let descriptorData = try Data(contentsOf: descriptorURL)
            logger.notice("descriptor read bytes=\(descriptorData.count, privacy: .public)")
            let descriptor = try WireDescriptor(data: descriptorData)
            logger.notice("descriptor decoded generation=\(descriptor.generation, privacy: .public)")
            logger.notice("connecting to daemon socket")
            let client = try DaemonClient(
                descriptor: descriptor,
                resourceURL: url,
                mountID: volumeID.uuid.uuidString.lowercased(),
                statusWriter: FrontendStatusWriter(
                    containerURL: isDirectory.boolValue ? url : url.deletingLastPathComponent()
                )
            )
            logger.notice("daemon socket connected; sending ping")
            try client.ping()
            logger.notice("daemon ping succeeded")
            let volume = try CodexFoldVolume.make(volumeID: volumeID, client: client)
            lock.lock()
            activeResourceURL = scoped ? url : nil
            activeVolume = volume
            lock.unlock()
            containerStatus = .ready
            replyHandler(volume, nil)
        } catch {
            logger.error("loadResource failed: \(String(describing: error), privacy: .public)")
            if scoped {
                url.stopAccessingSecurityScopedResource()
            }
            replyHandler(nil, error)
        }
    }

    // FSKit can host production and isolated resources at the same time. A
    // shared hard-coded volume UUID makes the second final mount look like a
    // duplicate volume to macOS. Derive a stable UUID from the resource path
    // so reconnects retain identity while distinct resources stay separate.
    private func volumeIdentifier(for url: URL) -> FSVolume.Identifier {
        let digest = SHA256.hash(data: Data(url.standardizedFileURL.path.utf8))
        var bytes = Array(digest.prefix(16))
        bytes[6] = (bytes[6] & 0x0f) | 0x50
        bytes[8] = (bytes[8] & 0x3f) | 0x80
        let uuid = UUID(uuid: (
            bytes[0], bytes[1], bytes[2], bytes[3],
            bytes[4], bytes[5], bytes[6], bytes[7],
            bytes[8], bytes[9], bytes[10], bytes[11],
            bytes[12], bytes[13], bytes[14], bytes[15]
        ))
        return FSVolume.Identifier(uuid: uuid)
    }

    func unloadResource(resource: FSResource, options: FSTaskOptions) async throws {
		let (volume, url) = lock.withLock { () -> (CodexFoldVolume?, URL?) in
			let volume = activeVolume
			let url = activeResourceURL
			activeVolume = nil
			activeResourceURL = nil
			return (volume, url)
		}
        try volume?.synchronizeNow()
        url?.stopAccessingSecurityScopedResource()
        containerStatus = .notReady(status: POSIXError(.EAGAIN))
    }
}

final class CodexFoldPrefetchChannel {
    let connection: WireConnection
    let handle: UInt64
    let generation: UInt64
    let clientEpoch: UInt64
    private(set) var nativeReadFD: Int32?
    private var closed = false

    init(binding: DaemonOpenBinding, generation: UInt64) {
        self.connection = binding.connection
        self.handle = binding.opened.handle
        self.generation = generation
        self.clientEpoch = binding.clientEpoch
        self.nativeReadFD = binding.opened.nativeReadFD
    }

    func close(client: DaemonClient) {
        guard !closed else { return }
        closed = true
        if let nativeReadFD {
            Darwin.close(nativeReadFD)
            self.nativeReadFD = nil
        }
        try? client.handleOperation(.release, handle: handle, connection: connection)
        connection.close()
        CodexFoldPrefetchBudget.release()
    }

    deinit {
        if let nativeReadFD {
            Darwin.close(nativeReadFD)
        }
        connection.close()
        if !closed {
            CodexFoldPrefetchBudget.release()
        }
    }
}

final class CodexFoldIO {
    // Keep the cache bounded while amortizing the FSKit-to-daemon round trip.
    // A 12 MiB block aligns with the mounted reader's 4 MiB requests and lets
    // eight workers maintain a 96 MiB horizon when the kernel cache is off.

    let client: DaemonClient
    let connection: WireConnection
    let handle: UInt64
    let path: String
    let writable: Bool
    let clientEpoch: UInt64
    private let foregroundFetchLock = NSLock()
    private let cacheLock = NSLock()
    private let nativeFDLock = NSLock()
    private let prefetchPoolLock = NSLock()
    private let prefetchQueue: OperationQueue
    private var cachedBlocks: [Int64: CodexFoldCachedReadBlock] = [:]
    private var prefetchingBlocks: Set<Int64> = []
    private var prefetchGroups: [Int64: DispatchGroup] = [:]
    private var prefetchFrontier: Int64 = 0
    private var sequentialHintBlockOffset: Int64?
    private var scan = CodexFoldScanDetector()
    private var cachePruneOffset: Int64 = 0
    private var cacheGeneration: UInt64 = 1
    private var fileSize: Int64
    private var closed = false
    private var nativeReadFD: Int32?
    private var idlePrefetchChannels: [CodexFoldPrefetchChannel] = []
    private var prefetchChannelCount = 0
    private var prefetchPoolGeneration: UInt64 = 1
    private var prefetchPoolClosed = false
    private let readAheadBytes: Int
    private let concurrentPrefetchCount: Int
    private let scheduledPrefetchCount: Int
    private let maxCachedBlocks: Int

    init(
        client: DaemonClient,
        connection: WireConnection,
        handle: UInt64,
        path: String,
        writable: Bool,
        clientEpoch: UInt64,
        size: UInt64,
        nativeReadFD: Int32? = nil
    ) {
        self.client = client
        self.connection = connection
        self.handle = handle
        self.path = path
        self.writable = writable
        self.clientEpoch = clientEpoch
        self.fileSize = Self.normalizedFileSize(size)
        let readAheadPolicy = CodexFoldReadAheadPolicy(
            negotiatedReadBytes: connection.maximumReadBytes
        )
        self.readAheadBytes = readAheadPolicy.readAheadBytes
        self.concurrentPrefetchCount = readAheadPolicy.concurrentPrefetchCount
        self.scheduledPrefetchCount = readAheadPolicy.scheduledPrefetchCount
        self.maxCachedBlocks = readAheadPolicy.maxCachedBlocks
        let prefetchQueue = OperationQueue()
        prefetchQueue.name = "vip.jstar.codexfold.fskit.readahead.\(handle)"
        prefetchQueue.qualityOfService = .userInitiated
        prefetchQueue.maxConcurrentOperationCount = concurrentPrefetchCount
        self.prefetchQueue = prefetchQueue
        if writable {
            if let nativeReadFD {
                Darwin.close(nativeReadFD)
            }
            self.nativeReadFD = nil
        } else {
            self.nativeReadFD = nativeReadFD
        }
    }

    func read(
        client: DaemonClient,
        offset: Int64,
        length: Int,
        into buffer: FSMutableFileDataBuffer
    ) throws -> Int {
        guard offset >= 0, length >= 0, buffer.length >= length else {
            throw POSIXError(.EINVAL)
        }
        guard length > 0 else { return 0 }
        if !writable {
            nativeFDLock.lock()
            if let nativeReadFD {
                defer { nativeFDLock.unlock() }
                return try Self.readNativeDescriptor(
                    nativeReadFD,
                    offset: offset,
                    length: length,
                    into: buffer
                )
            }
            nativeFDLock.unlock()
        }
        if !writable, length < readAheadBytes {
            let blockSize = Int64(readAheadBytes)
            let fetchOffset = offset / blockSize * blockSize
            if let copied = copyCachedRange(offset: offset, length: length, into: buffer) {
                schedulePrefetch(after: fetchOffset, generation: currentCacheGeneration())
                return copied
            }

            foregroundFetchLock.lock()
            defer { foregroundFetchLock.unlock() }
            if let copied = copyCachedRange(offset: offset, length: length, into: buffer) {
                schedulePrefetch(after: fetchOffset, generation: currentCacheGeneration())
                return copied
            }
            waitForPrefetch(offset: fetchOffset)
            if let copied = copyCachedRange(offset: offset, length: length, into: buffer) {
                schedulePrefetch(after: fetchOffset, generation: currentCacheGeneration())
                return copied
            }
            guard !isClosed() else { throw POSIXError(.EBADF) }

            if readsContinueScan(offset: offset, length: length), readAheadLength(offset: fetchOffset) > 0 {
                let generation = currentCacheGeneration()
                schedulePrefetchBlock(offset: fetchOffset, generation: generation)
                waitForPrefetch(offset: fetchOffset)
                if let copied = copyCachedRange(offset: offset, length: length, into: buffer) {
                    schedulePrefetch(after: fetchOffset, generation: generation)
                    return copied
                }
            }
        }
        let data = try client.read(
            handle: handle,
            offset: offset,
            length: length,
            connection: connection
        )
        return buffer.withUnsafeMutableBytes { destination in
            _ = data.copyBytes(to: destination.bindMemory(to: UInt8.self))
            return data.count
        }
    }

    /// A block is 12 MiB, so a reader that wants one page must not wait for it.
    private func readsContinueScan(offset: Int64, length: Int) -> Bool {
        cacheLock.lock()
        defer { cacheLock.unlock() }
        return scan.continues(offset: offset, length: length)
    }

    func invalidateReadCache() {
        cacheLock.lock()
        resetReadCacheLocked()
        cacheLock.unlock()
        invalidatePrefetchChannels()
    }

    var usesNativeReadFD: Bool {
        nativeFDLock.lock()
        defer { nativeFDLock.unlock() }
        return nativeReadFD != nil
    }

    func updateFileSize(_ size: UInt64) {
        let updated = Self.normalizedFileSize(size)
        var changed = false
        cacheLock.lock()
        if updated != fileSize {
            fileSize = updated
            resetReadCacheLocked()
            changed = true
        }
        cacheLock.unlock()
        if changed {
            invalidatePrefetchChannels()
        }
    }

    func shutdown() {
        cacheLock.lock()
        closed = true
        resetReadCacheLocked()
        cacheLock.unlock()
        prefetchQueue.cancelAllOperations()
        prefetchQueue.waitUntilAllOperationsAreFinished()

        nativeFDLock.lock()
        if let nativeReadFD {
            Darwin.close(nativeReadFD)
            self.nativeReadFD = nil
        }
        nativeFDLock.unlock()

        closePrefetchPool()
    }

    private func readNativeDescriptorIfAvailable(offset: Int64, length: Int) throws -> Data? {
        nativeFDLock.lock()
        defer { nativeFDLock.unlock() }
        guard let nativeReadFD else { return nil }
        return try Self.readNativeDescriptor(nativeReadFD, offset: offset, length: length)
    }

    private static func normalizedFileSize(_ size: UInt64) -> Int64 {
        size > UInt64(Int64.max) ? Int64.max : Int64(size)
    }

    private func resetReadCacheLocked() {
        cacheGeneration &+= 1
        cachedBlocks.removeAll(keepingCapacity: false)
        prefetchingBlocks.removeAll(keepingCapacity: false)
        prefetchGroups.removeAll(keepingCapacity: false)
        prefetchFrontier = 0
        sequentialHintBlockOffset = nil
        scan = CodexFoldScanDetector()
        cachePruneOffset = 0
    }

    private func checkoutPrefetchChannel() throws -> CodexFoldPrefetchChannel? {
        prefetchPoolLock.lock()
        if prefetchPoolClosed {
            prefetchPoolLock.unlock()
            return nil
        }
        if let channel = idlePrefetchChannels.popLast() {
            if channel.clientEpoch != client.currentEpoch {
                prefetchChannelCount -= 1
                prefetchPoolLock.unlock()
                channel.close(client: client)
                return try checkoutPrefetchChannel()
            }
            prefetchPoolLock.unlock()
            return channel
        }
        guard prefetchChannelCount < maxCachedBlocks, CodexFoldPrefetchBudget.reserve() else {
            prefetchPoolLock.unlock()
            return nil
        }
        let generation = prefetchPoolGeneration
        prefetchChannelCount += 1
        prefetchPoolLock.unlock()

        let binding: DaemonOpenBinding
        do {
            binding = try client.openBinding(path, flags: O_RDONLY)
        } catch {
            CodexFoldPrefetchBudget.release()
            releasePrefetchChannelReservation()
            throw error
        }
        let channel = CodexFoldPrefetchChannel(binding: binding, generation: generation)

        prefetchPoolLock.lock()
        let accepted = !prefetchPoolClosed &&
            generation == prefetchPoolGeneration &&
            channel.clientEpoch == client.currentEpoch
        if !accepted {
            prefetchChannelCount -= 1
        }
        prefetchPoolLock.unlock()
        if !accepted {
            channel.close(client: client)
            return nil
        }
        return channel
    }

    private func returnPrefetchChannel(_ channel: CodexFoldPrefetchChannel, healthy: Bool) {
        prefetchPoolLock.lock()
        let retain = healthy &&
            !prefetchPoolClosed &&
            channel.generation == prefetchPoolGeneration &&
            channel.clientEpoch == client.currentEpoch
        if retain {
            idlePrefetchChannels.append(channel)
        } else {
            prefetchChannelCount -= 1
        }
        prefetchPoolLock.unlock()
        if !retain {
            channel.close(client: client)
        }
    }

    private func releasePrefetchChannelReservation() {
        prefetchPoolLock.lock()
        prefetchChannelCount -= 1
        prefetchPoolLock.unlock()
    }

    private func invalidatePrefetchChannels() {
        prefetchPoolLock.lock()
        prefetchPoolGeneration &+= 1
        let channels = idlePrefetchChannels
        idlePrefetchChannels.removeAll(keepingCapacity: false)
        prefetchChannelCount -= channels.count
        prefetchPoolLock.unlock()
        for channel in channels {
            channel.close(client: client)
        }
    }

    private func closePrefetchPool() {
        prefetchPoolLock.lock()
        prefetchPoolClosed = true
        prefetchPoolGeneration &+= 1
        let channels = idlePrefetchChannels
        idlePrefetchChannels.removeAll(keepingCapacity: false)
        prefetchChannelCount -= channels.count
        prefetchPoolLock.unlock()
        for channel in channels {
            channel.close(client: client)
        }
    }

    private func readAheadLength(offset: Int64) -> Int {
        cacheLock.lock()
        defer { cacheLock.unlock() }
        return readAheadLengthLocked(offset: offset)
    }

    private func readAheadLengthLocked(offset: Int64) -> Int {
        guard offset >= 0, offset < fileSize else { return 0 }
        return Int(min(Int64(readAheadBytes), fileSize - offset))
    }

    private static func readNativeDescriptor(_ descriptor: Int32, offset: Int64, length: Int) throws -> Data {
        guard descriptor >= 0, offset >= 0, length >= 0 else {
            throw POSIXError(.EINVAL)
        }
        var result = Data(count: length)
        var completed = 0
        while completed < length {
            let amount = result.withUnsafeMutableBytes { bytes in
                Darwin.pread(
                    descriptor,
                    bytes.baseAddress!.advanced(by: completed),
                    length - completed,
                    off_t(offset + Int64(completed))
                )
            }
            if amount == 0 {
                break
            }
            if amount < 0 {
                if errno == EINTR { continue }
                throw POSIXError(POSIXErrorCode(rawValue: errno) ?? .EIO)
            }
            completed += amount
        }
        if completed < result.count {
            result.removeSubrange(completed..<result.count)
        }
        return result
    }

    private static func readNativeDescriptor(
        _ descriptor: Int32,
        offset: Int64,
        length: Int,
        into buffer: FSMutableFileDataBuffer
    ) throws -> Int {
        guard descriptor >= 0, offset >= 0, length >= 0, buffer.length >= length else {
            throw POSIXError(.EINVAL)
        }
        return try buffer.withUnsafeMutableBytes { destination in
            var completed = 0
            while completed < length {
                let amount = Darwin.pread(
                    descriptor,
                    destination.baseAddress!.advanced(by: completed),
                    length - completed,
                    off_t(offset + Int64(completed))
                )
                if amount == 0 {
                    break
                }
                if amount < 0 {
                    if errno == EINTR { continue }
                    throw POSIXError(POSIXErrorCode(rawValue: errno) ?? .EIO)
                }
                completed += amount
            }
            return completed
        }
    }

    private func copyCachedRange(
        offset: Int64,
        length: Int,
        into buffer: FSMutableFileDataBuffer
    ) -> Int? {
        cacheLock.lock()
        guard !closed, offset >= 0, length >= 0, offset < fileSize else {
            cacheLock.unlock()
            return nil
        }
        let requestedEnd = Int64(length) > Int64.max - offset ? Int64.max : offset + Int64(length)
        let end = min(fileSize, requestedEnd)
        guard end >= offset, end - offset <= Int64(buffer.length) else {
            cacheLock.unlock()
            return nil
        }
        let blockSize = Int64(readAheadBytes)
        let firstBlockOffset = offset / blockSize * blockSize
        if let cached = cachedBlocks[firstBlockOffset] {
            let lower = offset - firstBlockOffset
            let available = Int64(cached.count) - lower
            if lower >= 0, available >= end - offset {
                pruneCacheLocked(before: firstBlockOffset)
                cacheLock.unlock()
                return copyCachedSpan(
                    cached,
                    sourceOffset: Int(lower),
                    length: Int(end - offset),
                    into: buffer
                )
            }
        }

        var spans: [(block: CodexFoldCachedReadBlock, offset: Int, length: Int)] = []
        var current = offset
        while current < end {
            let blockOffset = current / blockSize * blockSize
            guard let cached = cachedBlocks[blockOffset] else {
                cacheLock.unlock()
                return nil
            }
            let lower = current - blockOffset
            guard lower >= 0, lower < Int64(cached.count) else {
                cacheLock.unlock()
                return nil
            }
            let available = min(Int64(cached.count) - lower, end - current)
            guard available > 0 else {
                cacheLock.unlock()
                return nil
            }
            spans.append((cached, Int(lower), Int(available)))
            current += available
        }
        pruneCacheLocked(before: firstBlockOffset)
        cacheLock.unlock()

        let written = buffer.withUnsafeMutableBytes { destination in
            var written = 0
            for span in spans {
                guard span.block.copyBytes(
                    from: span.offset,
                    count: span.length,
                    to: destination.baseAddress!.advanced(by: written)
                ) else {
                    return -1
                }
                written += span.length
            }
            return written
        }
        return written >= 0 ? written : nil
    }

    private func copyCachedSpan(
        _ block: CodexFoldCachedReadBlock,
        sourceOffset: Int,
        length: Int,
        into buffer: FSMutableFileDataBuffer
    ) -> Int? {
        let copied = buffer.withUnsafeMutableBytes { destination in
            block.copyBytes(
                from: sourceOffset,
                count: length,
                to: destination.baseAddress!
            )
        }
        return copied ? length : nil
    }

    private func pruneCacheLocked(before offset: Int64) {
        guard offset > cachePruneOffset else { return }
        let staleOffsets = cachedBlocks.keys.filter { $0 < offset }
        for staleOffset in staleOffsets {
            cachedBlocks.removeValue(forKey: staleOffset)
        }
        cachePruneOffset = offset
    }

    private func currentCacheGeneration() -> UInt64 {
        cacheLock.lock()
        defer { cacheLock.unlock() }
        return cacheGeneration
    }

    private func isClosed() -> Bool {
        cacheLock.lock()
        defer { cacheLock.unlock() }
        return closed
    }

    private func waitForPrefetch(offset: Int64) {
        cacheLock.lock()
        let group = prefetchGroups[offset]
        cacheLock.unlock()
        guard let group else { return }
        // Failed and cancelled prefetches also leave the group, allowing the
        // foreground request to retry through the ordinary path.
        _ = group.wait(timeout: .now() + .seconds(5))
    }

    private func trimCacheLocked() {
        while cachedBlocks.count > maxCachedBlocks {
            guard let oldest = cachedBlocks.keys.min() else { return }
            cachedBlocks.removeValue(forKey: oldest)
        }
    }

    private func schedulePrefetchBlock(offset: Int64, generation: UInt64) {
        var request: (offset: Int64, group: DispatchGroup)?
        cacheLock.lock()
        if !closed,
           generation == cacheGeneration,
           readAheadLengthLocked(offset: offset) > 0,
           cachedBlocks[offset] == nil,
           !prefetchingBlocks.contains(offset),
           prefetchingBlocks.count < scheduledPrefetchCount {
            let group = DispatchGroup()
            group.enter()
            prefetchingBlocks.insert(offset)
            prefetchGroups[offset] = group
            request = (offset, group)
        }
        cacheLock.unlock()
        guard let request else { return }
        prefetchQueue.addOperation { [weak self] in
            guard let self else {
                request.group.leave()
                return
            }
            self.prefetch(offset: request.offset, generation: generation, completion: request.group)
        }
    }

    private func schedulePrefetch(after blockOffset: Int64, generation: UInt64) {
        guard !writable else { return }
        let blockSize = Int64(readAheadBytes)
        var requests: [(offset: Int64, group: DispatchGroup)] = []
        cacheLock.lock()
        guard !closed, generation == cacheGeneration else {
            cacheLock.unlock()
            return
        }
        guard fileSize > 0 else {
            cacheLock.unlock()
            return
        }
        let lastBlockOffset = (fileSize - 1) / blockSize * blockSize
        if blockOffset >= lastBlockOffset {
            cacheLock.unlock()
            return
        }
        if let previous = sequentialHintBlockOffset, blockOffset < previous {
            // A backwards seek starts a new read-ahead horizon without invalidating
            // already fetched blocks that may still satisfy another open reader.
            prefetchFrontier = blockOffset + blockSize
        }
        let previousHintBlockOffset = sequentialHintBlockOffset
        sequentialHintBlockOffset = blockOffset
        guard CodexFoldReadAheadDecision.extendsHorizon(
            previousBlockOffset: previousHintBlockOffset,
            blockOffset: blockOffset,
            blockSize: blockSize
        ) else {
            // Not a scan yet. Serve what was asked for and wait for the reader to
            // prove it is going somewhere before fetching ahead of it.
            cacheLock.unlock()
            return
        }
        let span = Int64(scheduledPrefetchCount) * blockSize
        let requestedHorizon = blockOffset > Int64.max - span ? Int64.max : blockOffset + span
        let horizon = min(lastBlockOffset, requestedHorizon)
        if prefetchFrontier <= blockOffset {
            prefetchFrontier = blockOffset + blockSize
        }
        while prefetchingBlocks.count < scheduledPrefetchCount && prefetchFrontier <= horizon && prefetchFrontier < fileSize {
            let offset = prefetchFrontier
            prefetchFrontier = offset >= lastBlockOffset ? fileSize : offset + blockSize
            if cachedBlocks[offset] != nil || prefetchingBlocks.contains(offset) {
                continue
            }
            let group = DispatchGroup()
            group.enter()
            prefetchingBlocks.insert(offset)
            prefetchGroups[offset] = group
            requests.append((offset, group))
        }
        cacheLock.unlock()

        for request in requests {
            prefetchQueue.addOperation { [weak self] in
                guard let self else {
                    request.group.leave()
                    return
                }
                self.prefetch(offset: request.offset, generation: generation, completion: request.group)
            }
        }
    }

    private func prefetch(offset: Int64, generation: UInt64, completion: DispatchGroup) {
        var nextHint: Int64?
        defer {
            cacheLock.lock()
            if prefetchGroups[offset] === completion {
                prefetchingBlocks.remove(offset)
                prefetchGroups.removeValue(forKey: offset)
            }
            if !closed && generation == cacheGeneration {
                nextHint = sequentialHintBlockOffset
            }
            cacheLock.unlock()
            completion.leave()
            if let nextHint {
                schedulePrefetch(after: nextHint, generation: generation)
            }
        }
        cacheLock.lock()
        let allowed = !closed && generation == cacheGeneration
        let fetchLength = allowed ? readAheadLengthLocked(offset: offset) : 0
        cacheLock.unlock()
        guard allowed, fetchLength > 0 else { return }

        do {
            if let data = try readNativeDescriptorIfAvailable(offset: offset, length: fetchLength) {
                cacheLock.lock()
                if !closed && generation == cacheGeneration {
                    cachedBlocks[offset] = CodexFoldCachedReadBlock(data: data)
                    trimCacheLocked()
                }
                cacheLock.unlock()
                return
            }
        } catch {
            // The ordinary daemon path below remains the compatibility fallback.
        }

        var channel: CodexFoldPrefetchChannel?
        var healthy = false
        defer {
            if let channel {
                returnPrefetchChannel(channel, healthy: healthy)
            }
        }
        do {
            guard let checkedOut = try checkoutPrefetchChannel() else { return }
            channel = checkedOut
            let block: CodexFoldCachedReadBlock
            if let nativeReadFD = checkedOut.nativeReadFD {
                block = CodexFoldCachedReadBlock(
                    data: try Self.readNativeDescriptor(nativeReadFD, offset: offset, length: fetchLength)
                )
            } else {
                block = CodexFoldCachedReadBlock(
                    data: try client.read(
                        handle: checkedOut.handle,
                        offset: offset,
                        length: fetchLength,
                        connection: checkedOut.connection
                    )
                )
            }
            healthy = true
            cacheLock.lock()
            if !closed && generation == cacheGeneration {
                cachedBlocks[offset] = block
                trimCacheLocked()
            }
            cacheLock.unlock()
        } catch {
            return
        }
    }
}

final class CodexFoldItem: FSItem {
    private let lock = NSLock()
    private var storedEntry: WireEntry
    private var storedIO: CodexFoldIO?
    private(set) var deleted = false
    private(set) var isOpen = false
    private var isHeld = false

    init(entry: WireEntry) {
        storedEntry = entry
        super.init()
    }

    var entry: WireEntry {
        lock.lock()
        defer { lock.unlock() }
        return storedEntry
    }

    func update(_ entry: WireEntry) {
        lock.lock()
        storedEntry = entry
        let currentIO = storedIO
        lock.unlock()
        currentIO?.updateFileSize(entry.size)
    }

    func markDeleted() {
        lock.lock()
        deleted = true
        lock.unlock()
    }

    func move(to path: String) {
        lock.lock()
        storedEntry.path = path
        storedEntry.name = String(path.split(separator: "/").last ?? "/")
        lock.unlock()
    }

    func io() -> CodexFoldIO? {
        lock.lock()
        defer { lock.unlock() }
        return storedIO
    }

    func replaceIO(_ io: CodexFoldIO?) -> CodexFoldIO? {
        lock.lock()
        let previous = storedIO
        storedIO = io
        lock.unlock()
        return previous
    }

    /// Notes who needs the handle: programs that have the file open, and `held`.
    /// Returns it once nobody does.
    func needIO(open: Bool? = nil, held: Bool? = nil) -> CodexFoldIO? {
        lock.lock()
        defer { lock.unlock() }
        isOpen = open ?? isOpen
        isHeld = held ?? isHeld
        guard !isOpen, !isHeld else { return nil }
        defer { storedIO = nil }
        return storedIO
    }

    func removeIO(ifSame expected: CodexFoldIO) -> CodexFoldIO? {
        lock.lock()
        guard storedIO === expected else {
            lock.unlock()
            return nil
        }
        storedIO = nil
        lock.unlock()
        return expected
    }

    func installIO(
        _ candidate: CodexFoldIO,
        requiresWritable: Bool
    ) -> (selected: CodexFoldIO, discarded: CodexFoldIO?) {
        lock.lock()
        if let existing = storedIO,
           existing.clientEpoch == candidate.clientEpoch,
           !requiresWritable || existing.writable {
            lock.unlock()
            return (existing, candidate)
        }
        let previous = storedIO
        storedIO = candidate
        lock.unlock()
        return (candidate, previous)
    }

    func invalidateReadCache() {
        lock.lock()
        let current = storedIO
        lock.unlock()
        current?.invalidateReadCache()
    }
}

/// Everything the volume does, independent of the macOS version. macOS 27 and
/// macOS 26 ask for the same work through different interfaces: the subclasses
/// in VolumeHandlers.swift and VolumeOperations.swift only pass requests on.
/// What both versions ask for in the same way is marked `@objc` here.
class CodexFoldVolume: FSVolume, FSVolume.PathConfOperations {
    let logger = Logger(
        subsystem: "vip.jstar.codexfold.fskitprofileprobe.module",
        category: "coherency"
    )
    private let client: DaemonClient
    private let itemLock = NSLock()
    private let listings = DirectoryListings<WireEntry>()
    private var items: [UInt64: CodexFoldItem] = [:]
    private let known = KnownFiles<CodexFoldItem>()
    private var rootItem: CodexFoldItem
    private var namespaceVersion: UInt64
    private var namespaceTimer: DispatchSourceTimer?

    init(volumeID: FSVolume.Identifier, client: DaemonClient) throws {
        self.client = client
        let rootEntry = try client.getattr("/")
        rootItem = CodexFoldItem(entry: rootEntry)
        namespaceVersion = rootEntry.namespaceID
        items[rootEntry.nodeID] = rootItem
        super.init(volumeID: volumeID, volumeName: FSFileName(string: "CodexFold"))
    }

    static func make(volumeID: FSVolume.Identifier, client: DaemonClient) throws -> CodexFoldVolume {
        #if compiler(>=6.4)
        if #available(macOS 27.0, *) {
            return try CodexFoldHandlerVolume(volumeID: volumeID, client: client)
        }
        #endif
        return try CodexFoldOperationsVolume(volumeID: volumeID, client: client)
    }

    /// Asks the kernel to forget what it keeps of an item. Only macOS 27 can be
    /// asked.
    func dropKernelCache(of item: CodexFoldItem, revoke: Bool, reason: String) {}

    @objc var supportedVolumeCapabilities: FSVolume.SupportedCapabilities {
        let capabilities = FSVolume.SupportedCapabilities()
        capabilities.supportsPersistentObjectIDs = false
        capabilities.supportsSymbolicLinks = false
        capabilities.supportsHardLinks = false
        capabilities.supportsJournal = false
        capabilities.supportsActiveJournal = false
        capabilities.supportsSparseFiles = false
        // A statfs round trip crosses the extension/daemon boundary, so let
        // FSKit cache it instead of treating it as a local constant-time call.
        capabilities.supportsFastStatFS = false
        capabilities.supports2TBFiles = true
        capabilities.supports64BitObjectIDs = true
        capabilities.supportsHiddenFiles = true
        capabilities.caseFormat = .sensitive
        return capabilities
    }

    @objc var volumeStatistics: FSStatFSResult {
        let result = FSStatFSResult(fileSystemTypeName: "codexfold")
        do {
            let stat = try client.statfs()
            result.blockSize = Int(stat.blockSize)
            result.ioSize = Int(stat.ioSize)
            result.totalBytes = stat.totalBytes
            result.availableBytes = stat.availableBytes
            result.freeBytes = stat.freeBytes
            result.usedBytes = stat.usedBytes
            result.totalFiles = stat.totalFiles
            result.freeFiles = stat.freeFiles
        } catch {
            result.blockSize = 4096
            result.ioSize = 4 * 1024 * 1024
            result.totalBytes = 1 << 40
            result.availableBytes = 1 << 39
            result.freeBytes = 1 << 39
            result.usedBytes = 1 << 39
            result.totalFiles = 1 << 32
            result.freeFiles = 1 << 31
        }
        return result
    }

    var maximumLinkCount: Int { 1 }
    var maximumNameLength: Int { 255 }
    var maximumFileSize: UInt64 { UInt64.max >> 1 }
    var maximumXattrSize: Int { 16 * 1024 * 1024 - 8192 }
    var restrictsOwnershipChanges: Bool { false }
    var truncatesLongNames: Bool { false }
    @objc var enableOpenUnlinkEmulation: Bool { true }

    func activate() throws -> CodexFoldItem {
        let entry = try getattr("/")
        rootItem.update(entry)
        itemLock.lock()
        items = [entry.nodeID: rootItem]
        known.add(rootItem, at: "/")
        namespaceVersion = entry.namespaceID
        itemLock.unlock()
        startNamespaceMonitor()
        return rootItem
    }

    func deactivate() {
        stopNamespaceMonitor()
        closeAllItems()
    }

    @objc func mount(options: FSTaskOptions, replyHandler: @escaping ((any Error)?) -> Void) {
        do {
            try client.ping()
            replyHandler(nil)
        } catch {
            replyHandler(error)
        }
    }

    @objc func unmount(replyHandler: @escaping () -> Void) {
        stopNamespaceMonitor()
        try? synchronizeNow()
        closeAllItems()
        replyHandler()
    }

    @objc func synchronize(flags: FSSyncFlags, replyHandler: @escaping ((any Error)?) -> Void) {
        do {
            try synchronizeNow()
            replyHandler(nil)
        } catch {
            replyHandler(error)
        }
    }

    func synchronizeNow() throws {
        try client.sync()
    }

    func lookup(_ name: FSFileName, in directory: FSItem) throws -> (item: CodexFoldItem, entry: WireEntry) {
        let path = try path(of: name, in: directory)
        do {
            let entry = try getattr(path)
            return (item(for: entry), entry)
        } catch {
            // Diagnostic: record every lookup failure so the restart window
            // shows exactly which errno reaches the kernel.
            logger.notice("lookup failed path=\(path, privacy: .public) error=\(String(describing: error), privacy: .public)")
            guard isWireTransportError(error) else { throw error }
            // The service is away, which says nothing about the name. After any
            // error here macOS drops the file: it tells a program that deletes
            // it that this worked and never asks for the deletion, and answers
            // "not found" to one that replaces it. So a file that was there is
            // still there. What happens to it next asks the service again, and
            // that answer is passed on as it is.
            if let item = known[path], !item.deleted { return (item, item.entry) }
            throw POSIXError(.EAGAIN)
        }
    }

    private func getattr(_ path: String) throws -> WireEntry {
        withKnownNumbers(try client.getattr(path))
    }

    /// What a change has made of a file. The change is made, so this waits for
    /// the service for as long as the change does.
    private func getattr(afterChangeOf path: String) throws -> WireEntry {
        withKnownNumbers(try client.getattr(path, waiting: changeTimeout))
    }

    private func readDir(_ path: String) throws -> [WireEntry] {
        try client.readDir(path).map(withKnownNumbers)
    }

    /// A file keeps its number for as long as the kernel knows it. The service
    /// gives it another one when it is folded; the kernel would then find the
    /// same file twice, and refuse to replace it or not delete it.
    private func withKnownNumbers(_ entry: WireEntry) -> WireEntry {
        var entry = entry
        if let item = known[entry.path], item.entry.type == entry.type {
            entry.nodeID = item.entry.nodeID
        }
        let parent = entry.path.lastIndex(of: "/").map { String(entry.path[..<$0]) } ?? ""
        entry.parentID = known[parent.isEmpty ? "/" : parent]?.entry.nodeID ?? entry.parentID
        return entry
    }

    private func path(of name: FSFileName, in directory: FSItem) throws -> String {
        guard let directory = directory as? CodexFoldItem, directory.entry.type == .directory else {
            throw POSIXError(.ENOTDIR)
        }
        guard let name = name.string else { throw POSIXError(.EINVAL) }
        return join(directory.entry.path, name)
    }

    @objc func reclaimItem(_ item: FSItem, replyHandler: @escaping ((any Error)?) -> Void) {
        guard let item = item as? CodexFoldItem else {
            replyHandler(POSIXError(.EINVAL))
            return
        }
        itemLock.lock()
        defer { itemLock.unlock() }
        let reclaim = { [self] in
            closeIO(item.replaceIO(nil))
            if items[item.entry.nodeID] === item && item !== rootItem {
                items.removeValue(forKey: item.entry.nodeID)
            }
        }
        // macOS 26 cannot say whether a lookup is just returning the item. There
        // it stays known until FSKit lets go of it as well.
        #if compiler(>=6.4)
        if #available(macOS 27.0, *) {
            _ = item.tryReclaim {
                reclaim()
                self.known.forget(item, at: item.entry.path)
            }
        } else {
            reclaim()
        }
        #else
        reclaim()
        #endif
        replyHandler(nil)
    }

    func create(
        _ name: FSFileName,
        type: FSItem.ItemType,
        in directory: FSItem,
        attributes newAttributes: FSItem.SetAttributesRequest
    ) throws -> (item: CodexFoldItem, entry: WireEntry, directory: WireEntry) {
        let itemPath = try path(of: name, in: directory)
        var createdType: FSItem.ItemType?
        do {
            switch type {
            case .file:
                try client.create(itemPath)
                createdType = .file
            case .directory:
                try client.mkdir(itemPath, mode: newAttributes.isValid(.mode) ? newAttributes.mode : 0o700)
                createdType = .directory
            default:
                throw POSIXError(.ENOTSUP)
            }
            try applyAttributes(newAttributes, path: itemPath, type: type)
            let entry = try getattr(afterChangeOf: itemPath)
            let item = item(for: entry)
            return (item, entry, try refresh(directory))
        } catch {
            // FSKit can retry createItem after a post-create metadata failure. Do
            // not leave a half-created native entry that turns that retry into
            // EEXIST and prevents the caller from persisting its session.
            if let createdType {
                try? client.remove(itemPath, directory: createdType == .directory)
            }
            throw error
        }
    }

    private func refresh(_ directory: FSItem) throws -> WireEntry {
        guard let directory = directory as? CodexFoldItem else { throw POSIXError(.EINVAL) }
        // What was changed in the folder is done, whether or not this answers.
        guard let entry = try? getattr(directory.entry.path) else { return directory.entry }
        directory.update(entry)
        return entry
    }

    func rename(
        _ item: FSItem,
        named sourceName: FSFileName,
        in sourceDirectory: FSItem,
        to destinationName: FSFileName,
        in destinationDirectory: FSItem,
        over overItem: FSItem?
    ) throws -> (item: WireEntry, source: WireEntry, destination: WireEntry) {
        guard let item = item as? CodexFoldItem,
              let sourceDirectory = sourceDirectory as? CodexFoldItem,
              let destinationDirectory = destinationDirectory as? CodexFoldItem,
              let sourceNameString = sourceName.string,
              let destinationNameString = destinationName.string else {
            throw POSIXError(.EINVAL)
        }
        let sourcePath = join(sourceDirectory.entry.path, sourceNameString)
        let destinationPath = join(destinationDirectory.entry.path, destinationNameString)
        let replaced = overItem as? CodexFoldItem
        if let replaced { hold(replaced) }
        defer { if let replaced { letGo(replaced) } }
        try client.rename(sourcePath, destinationPath, nodeID: item.entry.nodeID)
        for (moved, path) in known.move(from: sourcePath, to: destinationPath) { moved.move(to: path) }
        item.move(to: destinationPath)
        known.add(item, at: destinationPath)
        let renamedEntry = (try? getattr(afterChangeOf: destinationPath)) ?? item.entry
        item.update(renamedEntry)
        let sourceEntry = try refresh(sourceDirectory)
        let destinationEntry = sourceDirectory === destinationDirectory ? sourceEntry : try refresh(destinationDirectory)
        if let replaced {
            replaced.markDeleted()
            removeCached(replaced)
        }
        return (renamedEntry, sourceEntry, destinationEntry)
    }

    func remove(
        _ item: FSItem,
        named name: FSFileName,
        from directory: FSItem
    ) throws -> (item: WireEntry, directory: WireEntry) {
        guard let item = item as? CodexFoldItem, let directory = directory as? CodexFoldItem,
              let nameString = name.string else {
            throw POSIXError(.EINVAL)
        }
        let removedEntry = item.entry
        try client.remove(join(directory.entry.path, nameString), directory: removedEntry.type == .directory)
        // A program may have opened the file just before. It keeps what it opened
        // until it closes the file, as on any disk.
        item.markDeleted()
        removeCached(item)
        return (removedEntry, try refresh(directory))
    }

    /// Opens a file that is about to be replaced. A program may have found it
    /// just before and opens it next. The name is there all the time, so that
    /// program must get a file.
    private func hold(_ item: CodexFoldItem) {
        guard item.entry.type == .file else { return }
        _ = item.needIO(held: true)
        _ = try? ensureIO(item, writable: false)
    }

    /// FSKit does not say when nobody can open a replaced file any more, and may
    /// keep it for hours. Finding and opening a file is one step for a program.
    private func letGo(_ item: CodexFoldItem) {
        DispatchQueue.global().asyncAfter(deadline: .now() + 1) { [weak self] in
            self?.closeIO(item.needIO(held: false))
        }
    }

    /// The name to ask the service about. A deleted file has none, and the next
    /// file of that name is another one.
    private func name(of item: CodexFoldItem) throws -> String {
        guard !item.deleted else { throw POSIXError(.ENOENT) }
        return item.entry.path
    }

    func entry(of item: FSItem) throws -> WireEntry {
        guard let item = item as? CodexFoldItem else { throw POSIXError(.EINVAL) }
        guard !item.deleted else { return item.entry }
        do {
            let entry = try getattr(item.entry.path)
            item.update(entry)
            return entry
        } catch {
            guard isWireTransportError(error) else { throw error }
            logger.notice("getAttributes during backend recovery path=\(item.entry.path, privacy: .public) error=\(String(describing: error), privacy: .public)")
            // macOS 26 asks for this right after the lookup, and drops the file
            // after an error here too.
            return item.entry
        }
    }

    func change(_ newAttributes: FSItem.SetAttributesRequest, on item: FSItem) throws -> WireEntry {
        guard let item = item as? CodexFoldItem else { throw POSIXError(.EINVAL) }
        item.invalidateReadCache()
        let path = try name(of: item)
        try applyAttributes(newAttributes, path: path, type: itemType(item.entry.type))
        let entry = try getattr(afterChangeOf: path)
        item.update(entry)
        return entry
    }

    func enumerate(
        _ directory: FSItem,
        startingAt cookie: FSDirectoryCookie,
        verifier: FSDirectoryVerifier,
        attributes desiredAttributes: FSItem.GetAttributesRequest?,
        packer: FSDirectoryEntryPacker
    ) throws -> FSDirectoryVerifier {
        guard let directory = directory as? CodexFoldItem, directory.entry.type == .directory else {
            throw POSIXError(.ENOTDIR)
        }
        // A program gets the rest of the list it began with, also when files
        // come and go in the folder meanwhile, as in an ordinary folder.
        let id: UInt64
        let entries: [WireEntry]
        if cookie == .initial {
            entries = try readDir(directory.entry.path)
            id = listings.add(entries)
        } else if let begun = listings[verifier.rawValue] {
            (id, entries) = (verifier.rawValue, begun)
        } else {
            throw POSIXError(.ESTALE)
        }
        guard cookie.rawValue <= UInt64(entries.count) else { throw POSIXError(.EINVAL) }
        for index in Int(cookie.rawValue)..<entries.count {
            let entry = entries[index]
            let packed = packer.packEntry(
                name: FSFileName(string: entry.name),
                itemType: itemType(entry.type),
                itemID: FSItem.Identifier(rawValue: entry.nodeID)!,
                nextCookie: FSDirectoryCookie(rawValue: UInt64(index + 1)),
                attributes: desiredAttributes == nil ? nil : attributes(for: entry)
            )
            if !packed { break }
        }
        return FSDirectoryVerifier(rawValue: id)
    }

    func xattr(_ name: FSFileName, of item: FSItem) throws -> Data {
        guard let item = item as? CodexFoldItem, let nameString = name.string else { throw POSIXError(.EINVAL) }
        return try client.getXattr(self.name(of: item), name: nameString)
    }

    func change(_ name: FSFileName, to value: Data?, of item: FSItem, policy: FSVolume.SetXattrPolicy) throws {
        guard let item = item as? CodexFoldItem, let nameString = name.string else { throw POSIXError(.EINVAL) }
        let path = try self.name(of: item)
        try client.setXattr(path, name: nameString, value: value ?? Data(), policy: UInt32(policy.rawValue))
        if let entry = try? getattr(path) {
            item.update(entry)
        }
    }

    func xattrNames(of item: FSItem) throws -> [FSFileName] {
        guard let item = item as? CodexFoldItem else { throw POSIXError(.EINVAL) }
        return try client.listXattrs(name(of: item)).map { FSFileName(string: $0) }
    }

    func readFile(
        _ item: FSItem,
        at offset: off_t,
        length: Int,
        into buffer: FSMutableFileDataBuffer
    ) throws -> (count: Int, entry: WireEntry) {
        guard let item = item as? CodexFoldItem, item.entry.type == .file, offset >= 0 else {
            throw POSIXError(.EINVAL)
        }
        let count = try readWithRecovery(item, offset: Int64(offset), length: length, into: buffer)
        return (count, item.entry)
    }

    /// `cacheIsStale` says that the file is not what the kernel expects after
    /// this write.
    func writeFile(
        _ item: FSItem,
        contents: Data,
        at offset: off_t
    ) throws -> (count: Int, item: CodexFoldItem, entry: WireEntry, cacheIsStale: Bool) {
        guard let item = item as? CodexFoldItem, item.entry.type == .file, offset >= 0 else {
            throw POSIXError(.EINVAL)
        }
        let previousSize = item.entry.size
        let count = try writeWithRecovery(contents, to: item, offset: Int64(offset))
        var entry = item.entry
        if item.deleted {
            entry.size = max(entry.size, UInt64(offset) + UInt64(count))
        } else {
            entry = try getattr(afterChangeOf: entry.path)
        }
        let cacheIsStale = writeRequiresKernelCacheInvalidation(
            previousSize: previousSize,
            offset: Int64(offset),
            writtenBytes: count,
            visibleSize: entry.size
        )
        item.update(entry)
        return (count, item, entry, cacheIsStale)
    }

    /// Returns whether the kernel may keep what it reads through this opening.
    func openFile(_ item: FSItem, writable: Bool) throws -> Bool {
        guard let item = item as? CodexFoldItem else { throw POSIXError(.EINVAL) }
        guard item.entry.type == .file else { return !writable }
        let wasOpen = item.isOpen
        _ = item.needIO(open: true)
        do {
            let nativePassthrough = try ensureIO(item, writable: writable).usesNativeReadFD
            // The health file is another one after every start of the service. The
            // system keeps what it may cache for as long as a program reads it again
            // and again, and that program would wait for the new one in vain.
            return !writable && !nativePassthrough && item.entry.path != "/.codexfold-health"
        } catch {
            // Nobody closes what could not be opened.
            if !wasOpen { closeIO(item.needIO(open: false)) }
            throw error
        }
    }

    /// `last` means that no program has the file open any more. Before that, a
    /// file without a name stays open: nothing could open it again.
    func closeFile(_ item: FSItem, last: Bool = true) {
        guard let item = item as? CodexFoldItem, last || !item.deleted else { return }
        let closed = last ? item.needIO(open: false) : item.replaceIO(nil)
        closeIO(closed)
        if closed?.writable == true, let entry = try? getattr(item.entry.path) {
            item.update(entry)
        }
    }

    private func item(for entry: WireEntry) -> CodexFoldItem {
        itemLock.lock()
        defer { itemLock.unlock() }
        if let existing = known[entry.path], !existing.deleted, existing.entry.type == entry.type {
            existing.update(entry)
            items[entry.nodeID] = existing
            return existing
        }
        if let existing = items[entry.nodeID], !existing.deleted {
            known.forget(existing, at: existing.entry.path)
            known.add(existing, at: entry.path)
            existing.update(entry)
            return existing
        }
        let item = CodexFoldItem(entry: entry)
        items[entry.nodeID] = item
        known.add(item, at: entry.path)
        return item
    }

    private func removeCached(_ item: CodexFoldItem) {
        itemLock.lock()
        if items[item.entry.nodeID] === item {
            items.removeValue(forKey: item.entry.nodeID)
        }
        known.forget(item, at: item.entry.path)
        itemLock.unlock()
    }

    private func ensureIO(
        _ item: CodexFoldItem,
        writable: Bool,
        noLaterThan deadline: AwakeDeadline? = nil
    ) throws -> CodexFoldIO {
        let existing = item.io()
        if let existing, existing.clientEpoch == client.currentEpoch, !writable || existing.writable {
            return existing
        }
        let path = try name(of: item)
        if let existing { closeIO(item.removeIO(ifSame: existing)) }
        // The kernel gives every write its offset, appends included, so no
        // file needs an append mode here.
        let flags: Int32 = writable ? O_RDWR : O_RDONLY
        let binding = try client.openBinding(
            path,
            flags: flags,
            noLaterThan: deadline
        )
        if writable { try binding.connection.setIdleTimeout(changeTimeout) }
        let io = CodexFoldIO(
            client: client,
            connection: binding.connection,
            handle: binding.opened.handle,
            path: path,
            writable: writable,
            clientEpoch: binding.clientEpoch,
            size: item.entry.size,
            nativeReadFD: binding.opened.nativeReadFD
        )
        if item.deleted {
            // Deleted meanwhile. This may be the next file of that name.
            closeIO(io)
            throw POSIXError(.ENOENT)
        }
        let installed = item.installIO(io, requiresWritable: writable)
        closeIO(installed.discarded)
        return installed.selected
    }

    private func readWithRecovery(
        _ item: CodexFoldItem,
        offset: Int64,
        length: Int,
        into buffer: FSMutableFileDataBuffer
    ) throws -> Int {
        var recoveryDeadline: AwakeDeadline?
        var attempts = 0
        while attempts < 8 {
            let io = try ensureIO(
                item,
                writable: false,
                noLaterThan: recoveryDeadline
            )
            do {
                return try io.read(
                    client: client,
                    offset: offset,
                    length: length,
                    into: buffer
                )
            } catch {
                guard isRecoverableBindingError(error) else { throw error }
                let deadline = recoveryDeadline ?? client.patience(frontendRecoveryTimeout)
                recoveryDeadline = deadline
                try client.recover(
                    after: error,
                    observedEpoch: io.clientEpoch,
                    noLaterThan: deadline
                )
                closeIO(item.removeIO(ifSame: io))
                guard !deadline.hasPassed else { throw POSIXError(.ETIMEDOUT) }
                attempts += 1
            }
        }
        throw POSIXError(.ETIMEDOUT)
    }

    /// Writes, and writes again at the same place when the service goes away
    /// before it answers.
    private func writeWithRecovery(
        _ contents: Data,
        to item: CodexFoldItem,
        offset: Int64
    ) throws -> Int {
        guard !contents.isEmpty else { return 0 }
        let deadline = client.patience(changeTimeout)
        var requests = 0
        while requests < 8, !deadline.hasPassed {
            let io: CodexFoldIO
            do {
                io = try ensureIO(item, writable: true, noLaterThan: deadline)
            } catch {
                guard isWireTransportError(error) else { throw error }
                continue
            }
            io.invalidateReadCache()
            requests += 1

            do {
                let count = try client.write(
                    handle: io.handle,
                    offset: offset,
                    data: contents,
                    connection: io.connection
                )
                guard count == contents.count else {
                    throw POSIXError(.EPROTO)
                }
                return count
            } catch {
                guard isRecoverableBindingError(error) else { throw error }
                closeIO(item.removeIO(ifSame: io))
                // After a timeout the service is still at it, see `withChangeConnection`.
                if (error as? POSIXError)?.code == .ETIMEDOUT { break }
                try? client.recover(after: error, observedEpoch: io.clientEpoch, noLaterThan: deadline)
            }
        }
        throw POSIXError(.EIO)
    }

    private func isRecoverableBindingError(_ error: any Error) -> Bool {
        isWireTransportError(error) || (error as? POSIXError)?.code == .EBADF
    }

    private func applyAttributes(
        _ request: FSItem.SetAttributesRequest,
        path: String,
        type: FSItem.ItemType
    ) throws {
        if type == .file, request.isValid(.size) {
            try client.truncate(path, size: request.size)
            request.consumedAttributes.insert(.size)
        }

        let hasMode = request.isValid(.mode)
        let hasUID = request.isValid(.uid)
        let hasGID = request.isValid(.gid)
        let hasAccessTime = request.isValid(.accessTime)
        let hasModifyTime = request.isValid(.modifyTime)
        var valid: UInt32 = 0
        if hasMode { valid |= 1 << 0 }
        if hasUID { valid |= 1 << 1 }
        if hasGID { valid |= 1 << 2 }
        if hasAccessTime { valid |= 1 << 3 }
        if hasModifyTime { valid |= 1 << 4 }
        guard valid != 0 else { return }

        try client.setAttributes(
            path,
            valid: valid,
            mode: hasMode ? request.mode : 0,
            uid: hasUID ? request.uid : 0,
            gid: hasGID ? request.gid : 0,
            accessTime: hasAccessTime ? request.accessTime : timespec(),
            modifyTime: hasModifyTime ? request.modifyTime : timespec()
        )
        if hasMode { request.consumedAttributes.insert(.mode) }
        if hasUID { request.consumedAttributes.insert(.uid) }
        if hasGID { request.consumedAttributes.insert(.gid) }
        if hasAccessTime { request.consumedAttributes.insert(.accessTime) }
        if hasModifyTime { request.consumedAttributes.insert(.modifyTime) }
    }

    private func closeIO(_ io: CodexFoldIO?) {
        guard let io else { return }
        io.shutdown()
        if io.writable {
            try? client.handleOperation(.fsync, handle: io.handle, connection: io.connection)
        }
        try? client.handleOperation(.release, handle: io.handle, connection: io.connection)
        io.connection.close()
    }

    private func closeAllItems() {
        itemLock.lock()
        let snapshot = Array(items.values)
        itemLock.unlock()
        for item in snapshot {
            closeIO(item.replaceIO(nil))
        }
    }

    private func startNamespaceMonitor() {
        stopNamespaceMonitor()
        let timer = DispatchSource.makeTimerSource(queue: DispatchQueue(label: "vip.jstar.codexfold.fskit.namespace"))
        timer.schedule(deadline: .now() + .milliseconds(250), repeating: .milliseconds(500), leeway: .milliseconds(100))
        timer.setEventHandler { [weak self] in self?.refreshNamespace() }
        namespaceTimer = timer
        timer.resume()
    }

    private func stopNamespaceMonitor() {
        namespaceTimer?.cancel()
        namespaceTimer = nil
    }

    private func refreshNamespace() {
        guard let current = try? client.namespaceVersion() else { return }
        itemLock.lock()
        let previousVersion = namespaceVersion
        if current == namespaceVersion {
            itemLock.unlock()
            return
        }
        namespaceVersion = current
        let candidates = items.compactMap { nodeID, item -> (nodeID: UInt64, item: CodexFoldItem)? in
            item === rootItem ? nil : (nodeID, item)
        }
        itemLock.unlock()
        let candidatePaths = candidates.map { $0.item.entry.path }.sorted().joined(separator: ",")
        logger.info(
            "namespace refresh previous=\(previousVersion) current=\(current) candidates=\(candidates.count) paths=\(candidatePaths, privacy: .public)"
        )
        if let rootEntry = try? getattr("/") {
            rootItem.update(rootEntry)
        }

        var changedItems: [CodexFoldItem] = []
        var changedDirectories: [CodexFoldItem] = []
        var staleItems: [(nodeID: UInt64, item: CodexFoldItem)] = []
        for candidate in candidates {
            let item = candidate.item
            let previous = item.entry
            // A transient getattr failure (backend restarting, EAGAIN, a closed
            // socket) must not mark the item stale: revocation makes the kernel
            // cache a negative entry and every later stat reports ENOENT for a
            // file that still exists. Only a definite ENOENT from the backend -
            // or an identity mismatch on a successful refresh - retires the item.
            let refreshed: WireEntry
            do {
                refreshed = try getattr(previous.path)
            } catch {
                if (error as? POSIXError)?.code == .ENOENT {
                    staleItems.append((candidate.nodeID, item))
                } else {
                    logger.notice("namespace refresh skipped path=\(previous.path, privacy: .public) reason=\(String(describing: error), privacy: .public)")
                }
                continue
            }
            guard previous.hasSameObjectIdentity(as: refreshed) else {
                staleItems.append((candidate.nodeID, item))
                continue
            }
            if previous.type == .directory &&
                !previous.hasSameCachedDirectoryContents(as: refreshed) {
                item.update(refreshed)
                changedDirectories.append(item)
                continue
            }
            if previous.type == .file && !previous.hasSameCachedFileData(as: refreshed) {
                changedItems.append(item)
            }
            item.update(refreshed)
        }
        let changedDirectoryPaths = changedDirectories.map { $0.entry.path }.sorted().joined(separator: ",")
        logger.info(
            "namespace delta directories=\(changedDirectories.count) directory_paths=\(changedDirectoryPaths, privacy: .public) files=\(changedItems.count) stale=\(staleItems.count)"
        )

        var removedItems: [CodexFoldItem] = []
        itemLock.lock()
        for stale in staleItems where items[stale.nodeID] === stale.item {
            items.removeValue(forKey: stale.nodeID)
            removedItems.append(stale.item)
        }
        itemLock.unlock()
        for item in changedDirectories {
            // The directory still exists. Revoke is reserved for an item
            // that disappeared; invalidate asks the kernel to discard its
            // cached directory state without invalidating the live vnode.
            dropKernelCache(of: item, revoke: false, reason: "directory contents")
        }
        for item in changedItems {
            item.invalidateReadCache()
            // A plain data-cache invalidation does not evict stale vnode
            // attributes after an external file-size change.
            dropKernelCache(of: item, revoke: true, reason: "external change")
        }
        for item in removedItems {
            item.invalidateReadCache()
            dropKernelCache(of: item, revoke: true, reason: "external removal")
        }
    }

    func attributes(for entry: WireEntry) -> FSItem.Attributes {
        let result = FSItem.Attributes()
        result.uid = entry.uid
        result.gid = entry.gid
        result.linkCount = 1
        result.fileID = FSItem.Identifier(rawValue: entry.nodeID)!
        result.parentID = FSItem.Identifier(rawValue: entry.parentID)!
        result.mode = entry.mode
        result.type = itemType(entry.type)
        result.size = entry.type == .directory ? 0 : entry.size
        result.allocSize = entry.type == .directory ? 0 : entry.allocSize
        result.modifyTime = entry.modifyTime
        result.changeTime = entry.changeTime
        result.accessTime = entry.accessTime
        // The Finder shows no disk on the desktop whose root is hidden. Mounting with
        // nobrowse does the same, but macOS 26 ignores that.
        if entry.nodeID == rootItem.entry.nodeID { result.flags = UInt32(UF_HIDDEN) }
        return result
    }

    func availableBytes() -> UInt64? {
        (try? client.statfs())?.availableBytes
    }

    private func itemType(_ type: WireEntryType) -> FSItem.ItemType {
        switch type {
        case .file: return .file
        case .directory: return .directory
        case .symlink: return .symlink
        case .unknown: return .unknown
        }
    }

    private func join(_ directory: String, _ name: String) -> String {
        if directory == "/" { return "/" + name }
        return directory + "/" + name
    }
}
