import Darwin
import Foundation

private let wireMagic = Data([0x43, 0x46, 0x53, 0x50])
private let descriptorMagic = Data([0x43, 0x46, 0x53, 0x52])
private let wireVersion: UInt16 = 2
private let wireHeaderSize = 40
private let defaultMaxPayload = 32 * 1024 * 1024
private let capabilityNativeReadFD: UInt32 = 1 << 0
private let capabilitySharedReadFD: UInt32 = 1 << 1
private let capabilityContentGeneration: UInt32 = 1 << 4
private let flagNativeReadFD: UInt32 = 1 << 0
private let flagSharedReadFD: UInt32 = 1 << 1
private let nativeReadFDMarker: UInt8 = 0x46
private let sharedReadFDMarker: UInt8 = 0x53
private let socketBufferBytes: Int32 = 4 * 1024 * 1024
private let socketIdleTimeout: TimeInterval = 2
private let frontendAppGroupIdentifier = "group.vip.jstar.codexfold"
private let frontendRuntimeScopeEnvironmentKey = "CODEXFOLD_RUNTIME_SCOPE"
let frontendRecoveryTimeout: TimeInterval = 10
/// A change that is made but not answered leaves the kernel with the old length
/// or the old file under a name, and it would read wrong content. So changes and
/// writes wait much longer for the service than a question does.
let changeTimeout: TimeInterval = 60
/// `XattrDelete` of the service and `delete` of FSKit.
private let xattrDelete: UInt32 = 3
/// How long a request tries once others have waited for the service in vain.
private let absentServiceTimeout: TimeInterval = 0.5

enum FrontendRuntimeLocation {
    static func containerURL(
        appGroupURL: URL?,
        environment: [String: String] = ProcessInfo.processInfo.environment
    ) -> URL? {
        guard let appGroupURL else { return nil }
        guard let scope = environment[frontendRuntimeScopeEnvironmentKey] else {
            return appGroupURL
        }
        guard !scope.isEmpty,
              scope.count <= 64,
              scope != ".",
              scope != "..",
              scope.range(of: "^[A-Za-z0-9][A-Za-z0-9._-]*$", options: .regularExpression) != nil else {
            return nil
        }
        return appGroupURL.appendingPathComponent(scope, isDirectory: true)
    }
}

func isWireTransportError(_ error: any Error) -> Bool {
    let code: POSIXErrorCode?
    if let posix = error as? POSIXError {
        code = posix.code
    } else {
        let cocoa = error as NSError
        code = cocoa.domain == NSPOSIXErrorDomain
            ? POSIXErrorCode(rawValue: Int32(cocoa.code))
            : nil
    }
    guard let code else { return false }
    switch code {
    case .EPIPE,
         .ECONNABORTED,
         .ECONNREFUSED,
         .ECONNRESET,
         .ENETDOWN,
         .ENETRESET,
         .ENETUNREACH,
         .ENOTCONN,
         .EHOSTDOWN,
         .EHOSTUNREACH,
         .ESTALE,
         .ETIMEDOUT:
        return true
    default:
        return false
    }
}

// wireConnectError classifies a failure of connect(2) on the backend socket. A
// socket path that does not exist yet means the backend has not bound its
// listener, and the backend unlinks its socket while restarting. ENOENT here is
// therefore a transport condition, never a statement about a session file:
// reporting it verbatim would show Codex file-not-found during an ordinary
// restart, which the product contract forbids. ECONNREFUSED carries the same
// meaning and is already classified as recoverable, so the caller waits for the
// backend instead of failing the operation. Every other code is preserved, and
// a response status of ENOENT keeps its exact meaning because it never reaches
// this function.
func wireConnectError(_ code: Int32) -> POSIXError {
    if code == ENOENT {
        return POSIXError(.ECONNREFUSED)
    }
    return POSIXError(POSIXErrorCode(rawValue: code) ?? .EIO)
}

private func transportErrorSummary(_ error: any Error) -> String {
    if let posix = error as? POSIXError {
        return "POSIX \(posix.code.rawValue): \(posix.localizedDescription)"
    }
    let cocoa = error as NSError
    if cocoa.domain == NSPOSIXErrorDomain {
        return "POSIX \(cocoa.code): \(cocoa.localizedDescription)"
    }
    return String(describing: error)
}

struct FrontendRecoveryStatus {
    enum State: String {
        case healthy
        case recovering
        case unavailable
    }

    let state: State
    let updatedAt: Date
    let summary: String
    let detail: String
    let mountID: String
    let generation: UInt64
    let recoveryStartedAt: Date?
    let recoveryDeadlineAt: Date?
    let elapsedMilliseconds: Int
    let lastTransportError: String?
    let incidentID: String?
}

final class FrontendStatusWriter {
    private let queue = DispatchQueue(
        label: "vip.jstar.codexfold.fskit.frontend-status",
        qos: .utility
    )
    private let statusDirectory: URL?
    private let onError: ((any Error) -> Void)?

    init(
        containerURL: URL? = FrontendRuntimeLocation.containerURL(
            appGroupURL: FileManager.default.containerURL(
                forSecurityApplicationGroupIdentifier: frontendAppGroupIdentifier
            )
        ),
        onError: ((any Error) -> Void)? = nil
    ) {
        statusDirectory = containerURL?.appendingPathComponent("status", isDirectory: true)
        self.onError = onError
    }

    func publish(_ status: FrontendRecoveryStatus) {
        guard let statusDirectory else { return }
        queue.async { [onError] in
            do {
                try Self.write(status, to: statusDirectory)
            } catch {
                onError?(error)
            }
        }
    }

#if CODEXFOLD_RECOVERY_TESTS
    func waitForPendingWrites() {
        queue.sync {}
    }
#endif

    private static func write(_ status: FrontendRecoveryStatus, to directory: URL) throws {
        try FileManager.default.createDirectory(
            at: directory,
            withIntermediateDirectories: true
        )
        let formatter = ISO8601DateFormatter()
        formatter.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
        var payload: [String: Any] = [
            "schemaVersion": 1,
            "component": "frontend",
            "state": status.state.rawValue,
            "updatedAt": formatter.string(from: status.updatedAt),
            "summary": status.summary,
            "detail": status.detail,
            "mountID": status.mountID,
            "generation": NSNumber(value: status.generation),
            "elapsedMilliseconds": status.elapsedMilliseconds,
            "recoveryStartedAt": status.recoveryStartedAt.map { formatter.string(from: $0) } ?? NSNull(),
            "recoveryDeadlineAt": status.recoveryDeadlineAt.map { formatter.string(from: $0) } ?? NSNull(),
            "lastTransportError": status.lastTransportError ?? NSNull(),
            "incidentID": status.incidentID ?? NSNull(),
        ]
        if let incidentID = status.incidentID, let startedAt = status.recoveryStartedAt {
            payload["incident"] = [
                "id": incidentID,
                "since": formatter.string(from: startedAt),
                "reason": status.lastTransportError ?? status.summary,
                "impact": "File operations are waiting for the CodexFold backend.",
                "recommendations": [
                    "Open CodexFold to inspect service status.",
                    "Keep Codex running while CodexFold attempts recovery.",
                ],
            ]
        }
        let data = try JSONSerialization.data(
            withJSONObject: payload,
            options: [.prettyPrinted, .sortedKeys]
        )
        try DurableAppGroupFile.write(
            data,
            to: directory.appendingPathComponent("frontend.json", isDirectory: false)
        )
    }
}

final class BackendRecoveryCoordinator {
    typealias Reconnect = (_ deadline: AwakeDeadline) throws -> UInt64

    private let condition = NSCondition()
    private let mountID: String
    private let timeout: TimeInterval
    private let retryDelay: TimeInterval
    private let statusWriter: FrontendStatusWriter?
    private var nextRunID: UInt64 = 1
    private var activeRunID: UInt64?
    private var completed: [UInt64: Result<UInt64, any Error>] = [:]
    private var generation: UInt64
    private var lastStatus: FrontendRecoveryStatus?

    init(
        mountID: String,
        generation: UInt64,
        timeout: TimeInterval = frontendRecoveryTimeout,
        retryDelay: TimeInterval = 0.1,
        statusWriter: FrontendStatusWriter? = FrontendStatusWriter()
    ) {
        self.mountID = mountID
        self.generation = generation
        self.timeout = max(0, timeout)
        self.retryDelay = max(0.001, retryDelay)
        self.statusWriter = statusWriter
    }

    func markHealthy() {
        condition.lock()
        defer { condition.unlock() }
        guard activeRunID == nil, lastStatus?.state != .healthy else { return }
        let previous = lastStatus
        let now = Date()
        let recovered = previous?.incidentID != nil
        let status = FrontendRecoveryStatus(
            state: .healthy,
            updatedAt: now,
            summary: recovered ? "CodexFold file service recovered" : "CodexFold file service is available",
            detail: recovered
                ? "A successful backend request confirmed that file operations can continue."
                : "The FSKit frontend is connected to the backend.",
            mountID: mountID,
            generation: generation,
            recoveryStartedAt: previous?.recoveryStartedAt,
            recoveryDeadlineAt: previous?.recoveryDeadlineAt,
            elapsedMilliseconds: previous?.recoveryStartedAt.map { Self.elapsedMilliseconds(from: $0, to: now) } ?? 0,
            lastTransportError: previous?.lastTransportError,
            incidentID: previous?.incidentID
        )
        lastStatus = status
        statusWriter?.publish(status)
    }

    @discardableResult
    func recover(
        noLaterThan callerDeadline: AwakeDeadline,
        after transportError: any Error,
        reconnect: Reconnect
    ) throws -> UInt64 {
        let runID: UInt64
        let startedAt: Date
        let deadline: AwakeDeadline
        let incidentID: String
        var leader = false

        condition.lock()
        if let activeRunID {
            runID = activeRunID
            startedAt = Date()
            deadline = callerDeadline
            incidentID = ""
        } else {
            runID = nextRunID
            nextRunID &+= 1
            activeRunID = runID
            let attemptStartedAt = Date()
            if let unresolved = lastStatus,
               unresolved.state == .unavailable,
               let unresolvedID = unresolved.incidentID,
               let unresolvedSince = unresolved.recoveryStartedAt {
                startedAt = unresolvedSince
                incidentID = unresolvedID
            } else {
                startedAt = attemptStartedAt
                incidentID = UUID().uuidString.lowercased()
            }
            deadline = min(callerDeadline, .after(timeout))
            leader = true
        }
        condition.unlock()

        if !leader {
            // Followers share the leader's bounded attempt. A caller whose
            // own deadline is far away must not stay parked in an FSKit reply
            // after that attempt has already failed or been forgotten.
            return try waitForCompletion(of: runID, noLaterThan: min(callerDeadline, .after(timeout)))
        }

        let initialError = transportErrorSummary(transportError)
        let recoveryDeadlineAt = Date().addingTimeInterval(deadline.remaining)
        publishStatus(FrontendRecoveryStatus(
            state: .recovering,
            updatedAt: startedAt,
            summary: "CodexFold file service is recovering",
            detail: "The frontend is keeping the mount present while it reconnects.",
            mountID: mountID,
            generation: currentGeneration(),
            recoveryStartedAt: startedAt,
            recoveryDeadlineAt: recoveryDeadlineAt,
            elapsedMilliseconds: 0,
            lastTransportError: initialError,
            incidentID: incidentID
        ))

        var lastError: any Error = transportError
        while !deadline.hasPassed {
            do {
                let recoveredGeneration = try reconnect(deadline)
                let finishedAt = Date()
                publishStatus(FrontendRecoveryStatus(
                    state: .healthy,
                    updatedAt: finishedAt,
                    summary: "CodexFold file service recovered",
                    detail: "Waiting file operations can continue on the recovered backend.",
                    mountID: mountID,
                    generation: recoveredGeneration,
                    recoveryStartedAt: startedAt,
                    recoveryDeadlineAt: recoveryDeadlineAt,
                    elapsedMilliseconds: Self.elapsedMilliseconds(from: startedAt, to: finishedAt),
                    lastTransportError: initialError,
                    incidentID: incidentID
                ))
                finish(runID: runID, result: .success(recoveredGeneration))
                return recoveredGeneration
            } catch {
                lastError = error
            }

            let remaining = deadline.remaining
            guard remaining > 0 else { break }
            Thread.sleep(forTimeInterval: min(retryDelay, remaining))
        }

        let failedAt = Date()
        publishStatus(FrontendRecoveryStatus(
            state: .unavailable,
            updatedAt: failedAt,
            summary: "CodexFold file service needs attention",
            detail: "The frontend could not reconnect within ten seconds; the mount remains present.",
            mountID: mountID,
            generation: currentGeneration(),
            recoveryStartedAt: startedAt,
            recoveryDeadlineAt: recoveryDeadlineAt,
            elapsedMilliseconds: Self.elapsedMilliseconds(from: startedAt, to: failedAt),
            lastTransportError: transportErrorSummary(lastError),
            incidentID: incidentID
        ))
        finish(runID: runID, result: .failure(lastError))
        throw lastError
    }

    private func publishStatus(_ status: FrontendRecoveryStatus) {
        condition.lock()
        lastStatus = status
        statusWriter?.publish(status)
        condition.unlock()
    }

    private func waitForCompletion(of runID: UInt64, noLaterThan deadline: AwakeDeadline) throws -> UInt64 {
        condition.lock()
        defer { condition.unlock() }
        while completed[runID] == nil {
            guard !deadline.hasPassed else {
                throw POSIXError(.ETIMEDOUT)
            }
            _ = condition.wait(until: Date().addingTimeInterval(deadline.remaining))
        }
        return try completed[runID]!.get()
    }

    private func finish(runID: UInt64, result: Result<UInt64, any Error>) {
        condition.lock()
        if case .success(let recoveredGeneration) = result {
            generation = recoveredGeneration
        }
        completed[runID] = result
        if completed.count > 32, let oldest = completed.keys.min() {
            completed.removeValue(forKey: oldest)
        }
        if activeRunID == runID {
            activeRunID = nil
        }
        condition.broadcast()
        condition.unlock()
    }

    private func currentGeneration() -> UInt64 {
        condition.withLock { generation }
    }

    private static func elapsedMilliseconds(from start: Date, to end: Date) -> Int {
        max(0, Int(end.timeIntervalSince(start) * 1_000))
    }
}

enum WireOperation: UInt8 {
    case hello = 1
    case ping
    case getattr
    case readDir
    case open
    case create
    case read
    case write
    case fsync
    case flush
    case release
    case truncate
    case mkdir
    case rename
    case unlink
    case rmdir
    case statfs
    case sync
    case namespaceVersion
    case setattr
    case getXattr
    case setXattr
    case listXattrs
}

enum WireEntryType: UInt8 {
    case unknown = 0
    case file
    case directory
    case symlink
}

struct WireDescriptor {
    let generation: UInt64
    let socketPath: String
    let token: Data

    init(resourceURL: URL) throws {
        var isDirectory = ObjCBool(false)
        guard FileManager.default.fileExists(atPath: resourceURL.path, isDirectory: &isDirectory) else {
            throw POSIXError(.ENOENT)
        }
        let descriptorURL = isDirectory.boolValue
            ? resourceURL.appendingPathComponent("descriptor.bin", isDirectory: false)
            : resourceURL
        try self.init(data: Data(contentsOf: descriptorURL))
    }

    init(data: Data) throws {
        var reader = WireReader(data)
        guard try reader.raw(count: 4) == descriptorMagic else {
            throw POSIXError(.EPROTO)
        }
        guard try reader.uint16() == wireVersion else {
            throw POSIXError(.EPROTONOSUPPORT)
        }
        _ = try reader.uint16()
        generation = try reader.uint64()
        socketPath = try reader.string(limit: 4096)
        token = try reader.bytes(limit: 256)
        try reader.finish()
        guard generation != 0, !socketPath.isEmpty, token.count >= 16 else {
            throw POSIXError(.EINVAL)
        }
    }
}

struct WireEntry {
    var path: String
    var name: String
    var nodeID: UInt64
    var parentID: UInt64
    let type: WireEntryType
    let mode: UInt32
    let uid: UInt32
    let gid: UInt32
    var size: UInt64
    let allocSize: UInt64
    let modifyTime: timespec
    let changeTime: timespec
    let accessTime: timespec
    let namespaceID: UInt64
    let contentGeneration: UInt64

    init(reader: inout WireReader, includesContentGeneration: Bool = false) throws {
        path = try reader.string(limit: 1 << 20)
        name = try reader.string(limit: 4096)
        nodeID = try reader.uint64()
        parentID = try reader.uint64()
        guard let type = WireEntryType(rawValue: try reader.uint8()) else {
            throw POSIXError(.EPROTO)
        }
        self.type = type
        mode = try reader.uint32()
        uid = try reader.uint32()
        gid = try reader.uint32()
        size = try reader.uint64()
        allocSize = try reader.uint64()
        modifyTime = try reader.time()
        changeTime = try reader.time()
        accessTime = try reader.time()
        namespaceID = try reader.uint64()
        contentGeneration = includesContentGeneration ? try reader.uint64() : 0
    }
}

struct WireStatFS {
    let blockSize: UInt32
    let ioSize: UInt32
    let totalBytes: UInt64
    let availableBytes: UInt64
    let freeBytes: UInt64
    let usedBytes: UInt64
    let totalFiles: UInt64
    let freeFiles: UInt64

    init(reader: inout WireReader) throws {
        blockSize = try reader.uint32()
        ioSize = try reader.uint32()
        totalBytes = try reader.uint64()
        availableBytes = try reader.uint64()
        freeBytes = try reader.uint64()
        usedBytes = try reader.uint64()
        totalFiles = try reader.uint64()
        freeFiles = try reader.uint64()
    }
}

struct WireWriter {
    private(set) var data = Data()

    mutating func raw(_ value: Data) {
        data.append(value)
    }

    mutating func uint8(_ value: UInt8) {
        data.append(value)
    }

    mutating func uint16(_ value: UInt16) {
        appendFixed(value)
    }

    mutating func uint32(_ value: UInt32) {
        appendFixed(value)
    }

    mutating func uint64(_ value: UInt64) {
        appendFixed(value)
    }

    mutating func int64(_ value: Int64) {
        appendFixed(UInt64(bitPattern: value))
    }

    mutating func bytes(_ value: Data) {
        uint32(UInt32(value.count))
        raw(value)
    }

    mutating func string(_ value: String) {
        bytes(Data(value.utf8))
    }

    mutating func time(_ value: timespec) {
        int64(Int64(value.tv_sec))
        uint32(UInt32(value.tv_nsec))
    }

    private mutating func appendFixed<T: FixedWidthInteger>(_ value: T) {
        var littleEndian = value.littleEndian
        withUnsafeBytes(of: &littleEndian) { data.append(contentsOf: $0) }
    }
}

struct WireReader {
    private let data: Data
    private var offset = 0

    init(_ data: Data) {
        self.data = data
    }

    var remaining: Int {
        data.count - offset
    }

    mutating func raw(count: Int) throws -> Data {
        guard count >= 0, offset <= data.count, data.count - offset >= count else {
            throw POSIXError(.EPROTO)
        }
        let result = data[offset..<(offset + count)]
        offset += count
        return result
    }

    mutating func uint8() throws -> UInt8 {
        let value = try raw(count: 1)
        return value[value.startIndex]
    }

    mutating func uint16() throws -> UInt16 {
        try readFixed(UInt16.self)
    }

    mutating func uint32() throws -> UInt32 {
        try readFixed(UInt32.self)
    }

    mutating func uint64() throws -> UInt64 {
        try readFixed(UInt64.self)
    }

    mutating func int64() throws -> Int64 {
        Int64(bitPattern: try uint64())
    }

    mutating func bytes(limit: Int) throws -> Data {
        let count = Int(try uint32())
        guard count <= limit else {
            throw POSIXError(.E2BIG)
        }
        return try raw(count: count)
    }

    mutating func string(limit: Int) throws -> String {
        guard let value = String(data: try bytes(limit: limit), encoding: .utf8) else {
            throw POSIXError(.EILSEQ)
        }
        return value
    }

    mutating func time() throws -> timespec {
        let seconds = try int64()
        let nanoseconds = try uint32()
        guard nanoseconds < 1_000_000_000 else {
            throw POSIXError(.EPROTO)
        }
        return timespec(tv_sec: Int(seconds), tv_nsec: Int(nanoseconds))
    }

    mutating func finish() throws {
        guard offset == data.count else {
            throw POSIXError(.EPROTO)
        }
    }

    private mutating func readFixed<T: FixedWidthInteger>(_ type: T.Type) throws -> T {
        let value = try raw(count: MemoryLayout<T>.size)
        return value.withUnsafeBytes { bytes in
            T(littleEndian: bytes.loadUnaligned(as: T.self))
        }
    }
}

struct WireResponse {
    let operation: WireOperation
    let flags: UInt32
    let requestID: UInt64
    let generation: UInt64
    let status: Int32
    let payload: Data
    let nativeReadFD: Int32?
    let sharedReadFD: Int32?
}

struct WireOpenResult {
    let handle: UInt64
    let nativeReadFD: Int32?
}

struct DaemonOpenBinding {
    let connection: WireConnection
    let opened: WireOpenResult
    let clientEpoch: UInt64
}

final class WireConnection {
    private let lock = NSLock()
    private var descriptor: WireDescriptor
    private var socket: Int32 = -1
    private var requestID: UInt64 = 1
    private var maxPayload = defaultMaxPayload
    private(set) var supportsContentGeneration = false

    var maximumPayload: Int {
        maxPayload
    }

    var maximumReadBytes: Int {
        max(0, maxPayload - MemoryLayout<UInt32>.size)
    }

    init(
        descriptor: WireDescriptor,
        idleTimeout: TimeInterval = socketIdleTimeout
    ) throws {
        self.descriptor = descriptor
        try connect(idleTimeout: idleTimeout)
        var hello = WireWriter()
        hello.bytes(descriptor.token)
        hello.uint32(
            capabilityNativeReadFD |
            capabilitySharedReadFD |
            capabilityContentGeneration
        )
        let response: WireResponse
        do {
            response = try requestLocked(operation: .hello, generation: 0, payload: hello.data)
        } catch let error as POSIXError where error.code == .EACCES {
            // The service has started again and does not know this token any
            // more. That says nothing about the file somebody wants to use.
            throw POSIXError(.ESTALE)
        }
        if response.flags != 0 ||
            response.nativeReadFD != nil ||
            response.sharedReadFD != nil {
            Self.closeDescriptors(response)
            throw POSIXError(.EPROTO)
        }
        var reader = WireReader(response.payload)
        maxPayload = Int(try reader.uint32())
        _ = try reader.uint64()
        let acceptedCapabilities = reader.remaining == 0 ? 0 : try reader.uint32()
        try reader.finish()
        supportsContentGeneration = acceptedCapabilities & capabilityContentGeneration != 0
        guard maxPayload >= 4096 else {
            throw POSIXError(.EPROTO)
        }
    }

    deinit {
        closeSocket()
    }

    func request(_ operation: WireOperation, payload: Data = Data()) throws -> Data {
        lock.lock()
        defer { lock.unlock() }
        let response = try requestLocked(operation: operation, generation: descriptor.generation, payload: payload)
        guard response.flags == 0,
              response.nativeReadFD == nil,
              response.sharedReadFD == nil else {
            Self.closeDescriptors(response)
            throw POSIXError(.EPROTO)
        }
        return response.payload
    }

    func requestWithReadFD(_ operation: WireOperation, payload: Data = Data()) throws -> WireResponse {
        lock.lock()
        defer { lock.unlock() }
        return try requestLocked(operation: operation, generation: descriptor.generation, payload: payload)
    }

    func requestRead(payload: Data, requestedLength: Int) throws -> Data {
        guard requestedLength >= 0 else { throw POSIXError(.EINVAL) }
        lock.lock()
        defer { lock.unlock() }
        let response = try requestLocked(
            operation: .read,
            generation: descriptor.generation,
            payload: payload
        )
        let nativeReadFD = response.nativeReadFD
        var sharedReadFD = response.sharedReadFD
        do {
            guard nativeReadFD == nil else {
                throw POSIXError(.EPROTO)
            }
            if let descriptor = sharedReadFD {
                guard response.flags == flagSharedReadFD else {
                    throw POSIXError(.EPROTO)
                }
                sharedReadFD = nil
                defer { Darwin.close(descriptor) }
                var reader = WireReader(response.payload)
                let count = Int(try reader.uint32())
                try reader.finish()
                guard count > 0, count <= requestedLength else {
                    throw POSIXError(.EPROTO)
                }
                return try Self.mapSharedReadFD(
                    descriptor,
                    count: count,
                    maximumCount: requestedLength
                )
            }
            guard response.flags == 0 else {
                throw POSIXError(.EPROTO)
            }
            var reader = WireReader(response.payload)
            let data = try reader.bytes(limit: maxPayload)
            try reader.finish()
            guard data.count <= requestedLength else {
                throw POSIXError(.EPROTO)
            }
            return data
        } catch {
            if let nativeReadFD {
                Darwin.close(nativeReadFD)
            }
            if let sharedReadFD {
                Darwin.close(sharedReadFD)
            }
            throw error
        }
    }

    func close() {
        lock.lock()
        closeSocket()
        lock.unlock()
    }

    /// How long the service may take to answer. When it is gone, the socket
    /// closes and nobody waits.
    func setIdleTimeout(_ timeout: TimeInterval) throws {
        lock.lock()
        defer { lock.unlock() }
        try Self.setIdleTimeout(timeout, of: socket)
    }

    private static func setIdleTimeout(_ requested: TimeInterval, of descriptor: Int32) throws {
        let bounded = max(0.001, requested)
        let seconds = floor(bounded)
        var timeout = timeval(tv_sec: Int(seconds), tv_usec: Int32((bounded - seconds) * 1_000_000))
        for option in [SO_RCVTIMEO, SO_SNDTIMEO] {
            guard setsockopt(
                descriptor, SOL_SOCKET, option, &timeout, socklen_t(MemoryLayout<timeval>.size)
            ) == 0 else {
                throw POSIXError(POSIXErrorCode(rawValue: errno) ?? .EIO)
            }
        }
    }

    private func connect(idleTimeout requestedIdleTimeout: TimeInterval) throws {
        let descriptor = Darwin.socket(AF_UNIX, SOCK_STREAM, 0)
        guard descriptor >= 0 else {
            throw POSIXError(POSIXErrorCode(rawValue: errno) ?? .EIO)
        }
        var noSigPipe: Int32 = 1
        _ = setsockopt(descriptor, SOL_SOCKET, SO_NOSIGPIPE, &noSigPipe, socklen_t(MemoryLayout<Int32>.size))
        var socketBuffer = socketBufferBytes
        _ = setsockopt(descriptor, SOL_SOCKET, SO_RCVBUF, &socketBuffer, socklen_t(MemoryLayout<Int32>.size))
        _ = setsockopt(descriptor, SOL_SOCKET, SO_SNDBUF, &socketBuffer, socklen_t(MemoryLayout<Int32>.size))
        do {
            try Self.setIdleTimeout(requestedIdleTimeout, of: descriptor)
        } catch {
            Darwin.close(descriptor)
            throw error
        }
        var address = sockaddr_un()
        address.sun_family = sa_family_t(AF_UNIX)
        let pathBytes = Array(self.descriptor.socketPath.utf8CString)
        guard pathBytes.count <= MemoryLayout.size(ofValue: address.sun_path) else {
            Darwin.close(descriptor)
            throw POSIXError(.ENAMETOOLONG)
        }
        withUnsafeMutableBytes(of: &address.sun_path) { destination in
            destination.initializeMemory(as: UInt8.self, repeating: 0)
            for (index, value) in pathBytes.enumerated() {
                destination[index] = UInt8(bitPattern: value)
            }
        }
        let result = withUnsafePointer(to: &address) { pointer in
            pointer.withMemoryRebound(to: sockaddr.self, capacity: 1) { socketAddress in
                Darwin.connect(descriptor, socketAddress, socklen_t(MemoryLayout<sockaddr_un>.size))
            }
        }
        guard result == 0 else {
            let code = errno
            Darwin.close(descriptor)
            throw wireConnectError(code)
        }
        socket = descriptor
    }

    private func requestLocked(operation: WireOperation, generation: UInt64, payload: Data) throws -> WireResponse {
        guard socket >= 0 else {
            throw POSIXError(.ENOTCONN)
        }
        guard payload.count <= maxPayload else {
            throw POSIXError(.E2BIG)
        }
        let response: WireResponse
        do {
            response = try exchangeLocked(operation: operation, generation: generation, payload: payload)
        } catch {
            // Once a request is on the wire, a failure before its whole reply
            // is consumed leaves the stream at an unknown position. A reply
            // that arrives after a timeout would be read as the answer to the
            // next request, whose ID check then fails, and so on for every
            // request after it: the mount answered EPROTO to everything until
            // the daemon restarted. Close the socket so later requests fail as
            // transport errors and recover on a fresh connection, and report a
            // reply that does not belong to this request the same way.
            closeSocket()
            if (error as? POSIXError)?.code == .EPROTO {
                throw POSIXError(.ECONNRESET)
            }
            throw error
        }
        if response.status != 0 {
            Self.closeDescriptors(response)
            throw POSIXError(POSIXErrorCode(rawValue: response.status) ?? .EIO)
        }
        return response
    }

    private func exchangeLocked(operation: WireOperation, generation: UInt64, payload: Data) throws -> WireResponse {
        let currentID = requestID
        requestID &+= 1
        var header = WireWriter()
        header.raw(wireMagic)
        header.uint16(wireVersion)
        header.uint8(1)
        header.uint8(operation.rawValue)
        header.uint32(0)
        header.uint64(currentID)
        header.uint64(generation)
        header.uint32(0)
        header.uint32(UInt32(payload.count))
        header.uint32(0)
        try writeAll(header.data)
        try writeAll(payload)

        var responseReader = WireReader(try readExact(count: wireHeaderSize))
        guard try responseReader.raw(count: 4) == wireMagic,
              try responseReader.uint16() == wireVersion,
              try responseReader.uint8() == 2,
              try responseReader.uint8() == operation.rawValue else {
            throw POSIXError(.EPROTO)
        }
        let flags = try responseReader.uint32()
        guard try responseReader.uint64() == currentID,
              try responseReader.uint64() == descriptor.generation else {
            throw POSIXError(.EPROTO)
        }
        let status = Int32(bitPattern: try responseReader.uint32())
        let payloadLength = Int(try responseReader.uint32())
        _ = try responseReader.uint32()
        try responseReader.finish()
        guard payloadLength <= maxPayload else {
            throw POSIXError(.E2BIG)
        }
        let responsePayload = try readExact(count: payloadLength)
        var nativeReadFD: Int32?
        var sharedReadFD: Int32?
        do {
            let knownFlags = flagNativeReadFD | flagSharedReadFD
            let transferFlags = flags & knownFlags
            guard flags & ~knownFlags == 0,
                  transferFlags.nonzeroBitCount <= 1 else {
                throw POSIXError(.EPROTO)
            }
            if flags & flagNativeReadFD != 0 {
                guard operation == .open, status == 0 else {
                    throw POSIXError(.EPROTO)
                }
                nativeReadFD = try readReadFD(expectedMarker: nativeReadFDMarker)
            }
            if flags & flagSharedReadFD != 0 {
                guard operation == .read, status == 0 else {
                    throw POSIXError(.EPROTO)
                }
                sharedReadFD = try readReadFD(expectedMarker: sharedReadFDMarker)
            }
        } catch {
            if let nativeReadFD { Darwin.close(nativeReadFD) }
            if let sharedReadFD { Darwin.close(sharedReadFD) }
            throw error
        }
        return WireResponse(
            operation: operation,
            flags: flags,
            requestID: currentID,
            generation: descriptor.generation,
            status: status,
            payload: responsePayload,
            nativeReadFD: nativeReadFD,
            sharedReadFD: sharedReadFD
        )
    }

    private static func closeDescriptors(_ response: WireResponse) {
        if let nativeReadFD = response.nativeReadFD {
            Darwin.close(nativeReadFD)
        }
        if let sharedReadFD = response.sharedReadFD {
            Darwin.close(sharedReadFD)
        }
    }

    private static func mapSharedReadFD(_ descriptor: Int32, count: Int, maximumCount: Int) throws -> Data {
        guard descriptor >= 0, count > 0, maximumCount >= count else {
            throw POSIXError(.EINVAL)
        }
        var metadata = stat()
        guard Darwin.fstat(descriptor, &metadata) == 0 else {
            throw POSIXError(POSIXErrorCode(rawValue: errno) ?? .EIO)
        }
        let pageSize = Int64(Darwin.getpagesize())
        let mappedBytes = Int64(count)
        let mappingBytes = ((mappedBytes + pageSize - 1) / pageSize) * pageSize
        let maximumFileBytes = ((Int64(maximumCount) + pageSize - 1) / pageSize) * pageSize
        guard Int64(metadata.st_size) >= mappedBytes,
              Int64(metadata.st_size) <= maximumFileBytes else {
            throw POSIXError(.EPROTO)
        }
        let mappingLength = Int(mappingBytes)
        let mapping = Darwin.mmap(nil, mappingLength, PROT_READ, MAP_SHARED, descriptor, 0)
        let mapError = errno
        guard mapping != MAP_FAILED, let mapping else {
            throw POSIXError(POSIXErrorCode(rawValue: mapError) ?? .EIO)
        }
        return Data(bytesNoCopy: mapping, count: count, deallocator: .custom { pointer, _ in
            _ = Darwin.munmap(pointer, mappingLength)
        })
    }

    private func readExact(count: Int) throws -> Data {
        var result = Data(count: count)
        var completed = 0
        while completed < count {
            let amount = result.withUnsafeMutableBytes { bytes in
                Darwin.read(socket, bytes.baseAddress!.advanced(by: completed), count - completed)
            }
            if amount == 0 {
                throw POSIXError(.ECONNRESET)
            }
            if amount < 0 {
                if errno == EINTR { continue }
                if errno == EAGAIN || errno == EWOULDBLOCK {
                    throw POSIXError(.ETIMEDOUT)
                }
                throw POSIXError(POSIXErrorCode(rawValue: errno) ?? .EIO)
            }
            completed += amount
        }
        return result
    }

    private func readReadFD(expectedMarker: UInt8) throws -> Int32 {
        var marker: UInt8 = 0
        let headerSize = MemoryLayout<cmsghdr>.size
        let alignment = MemoryLayout<cmsghdr>.alignment
        let align: (Int) -> Int = { value in
            (value + alignment - 1) & ~(alignment - 1)
        }
        let dataOffset = align(headerSize)
        let controlSize = dataOffset + align(MemoryLayout<Int32>.size)
        var control = [UInt8](repeating: 0, count: controlSize)
        var received = -1
        var receiveError: Int32 = 0
        var receivedFlags: Int32 = 0
        var controlLength = 0

        while true {
            control = [UInt8](repeating: 0, count: controlSize)
            received = -1
            receiveError = 0
            controlLength = 0
            withUnsafeMutablePointer(to: &marker) { markerPointer in
                var vector = iovec(
                    iov_base: UnsafeMutableRawPointer(markerPointer),
                    iov_len: 1
                )
                withUnsafeMutablePointer(to: &vector) { vectorPointer in
                    control.withUnsafeMutableBytes { controlBytes in
                        var message = msghdr()
                        message.msg_iov = vectorPointer
                        message.msg_iovlen = 1
                        message.msg_control = controlBytes.baseAddress
                        message.msg_controllen = socklen_t(controlBytes.count)
                        let result = Darwin.recvmsg(socket, &message, 0)
                        received = result
                        if result < 0 {
                            receiveError = errno
                        }
                        receivedFlags = message.msg_flags
                        controlLength = Int(message.msg_controllen)
                    }
                }
            }
            if received >= 0 || receiveError != EINTR {
                break
            }
        }

        if received < 0 {
            if receiveError == EAGAIN || receiveError == EWOULDBLOCK {
                throw POSIXError(.ETIMEDOUT)
            }
            throw POSIXError(POSIXErrorCode(rawValue: receiveError) ?? .EIO)
        }
        let usedControl = min(controlLength, control.count)
        var descriptors: [Int32] = []
        var parseError = false
        control.withUnsafeBytes { controlBytes in
            guard let baseAddress = controlBytes.baseAddress else {
                parseError = true
                return
            }
            var offset = 0
            while offset + headerSize <= usedControl {
                let header = baseAddress
                    .advanced(by: offset)
                    .assumingMemoryBound(to: cmsghdr.self)
                    .pointee
                let messageLength = Int(header.cmsg_len)
                guard messageLength >= dataOffset,
                      messageLength <= usedControl - offset else {
                    parseError = true
                    return
                }
                if header.cmsg_level == SOL_SOCKET && header.cmsg_type == SCM_RIGHTS {
                    let byteCount = messageLength - dataOffset
                    guard byteCount >= MemoryLayout<Int32>.size,
                          byteCount % MemoryLayout<Int32>.size == 0 else {
                        parseError = true
                        return
                    }
                    let dataAddress = baseAddress.advanced(by: offset + dataOffset)
                    for index in 0..<(byteCount / MemoryLayout<Int32>.size) {
                        let descriptor = dataAddress
                            .advanced(by: index * MemoryLayout<Int32>.size)
                            .loadUnaligned(as: Int32.self)
                        descriptors.append(descriptor)
                    }
                }
                let nextOffset = offset + align(messageLength)
                guard nextOffset > offset else {
                    parseError = true
                    return
                }
                if nextOffset >= usedControl {
                    offset = usedControl
                    break
                }
                offset = nextOffset
            }
            if usedControl - offset >= headerSize {
                parseError = true
            }
        }
        guard received == 1,
              marker == expectedMarker,
              receivedFlags & (MSG_CTRUNC | MSG_TRUNC) == 0,
              !parseError,
              descriptors.count == 1,
              descriptors[0] >= 0 else {
            for descriptor in descriptors where descriptor >= 0 {
                Darwin.close(descriptor)
            }
            throw POSIXError(.EPROTO)
        }
        let descriptor = descriptors[0]
        if Darwin.fcntl(descriptor, F_SETFD, FD_CLOEXEC) < 0 {
            Darwin.close(descriptor)
            throw POSIXError(POSIXErrorCode(rawValue: errno) ?? .EIO)
        }
        return descriptor
    }

    private func writeAll(_ data: Data) throws {
        var completed = 0
        while completed < data.count {
            let amount = data.withUnsafeBytes { bytes in
                Darwin.write(socket, bytes.baseAddress!.advanced(by: completed), data.count - completed)
            }
            if amount < 0 {
                if errno == EINTR { continue }
                if errno == EAGAIN || errno == EWOULDBLOCK {
                    throw POSIXError(.ETIMEDOUT)
                }
                throw POSIXError(POSIXErrorCode(rawValue: errno) ?? .EIO)
            }
            guard amount > 0 else {
                throw POSIXError(.EIO)
            }
            completed += amount
        }
    }

    private func closeSocket() {
        if socket >= 0 {
            Darwin.close(socket)
            socket = -1
        }
    }
}

final class DaemonClient {
    private struct Snapshot {
        let descriptor: WireDescriptor
        let control: WireConnection
        let epoch: UInt64
    }

    private let stateLock = NSLock()
    private let retiredConnectionQueue = DispatchQueue(
        label: "vip.jstar.codexfold.fskit.retired-connections",
        qos: .utility
    )
    private let resourceURL: URL?
    private let recovery: BackendRecoveryCoordinator
    private var storedDescriptor: WireDescriptor
    private var control: WireConnection
    private var epoch: UInt64 = 1
    /// Set while the service is away.
    private var awaySince: AwakeDeadline?

    init(
        descriptor: WireDescriptor,
        resourceURL: URL? = nil,
        mountID: String = "unknown",
        statusWriter: FrontendStatusWriter? = FrontendStatusWriter()
    ) throws {
        self.resourceURL = resourceURL
        storedDescriptor = descriptor
        control = try WireConnection(descriptor: descriptor)
        recovery = BackendRecoveryCoordinator(
            mountID: mountID,
            generation: descriptor.generation,
            statusWriter: statusWriter
        )
    }

    deinit {
        stateLock.withLock { control }.close()
    }

    var currentEpoch: UInt64 {
        stateLock.withLock { epoch }
    }

    /// How long a request may wait for the service. The system hands over one
    /// request at a time, so the time counts from when the service went away:
    /// nobody waits again for as long as others have waited already.
    func patience(_ timeout: TimeInterval) -> AwakeDeadline {
        guard let awaySince = stateLock.withLock({ awaySince }) else { return .after(timeout) }
        return max(awaySince.later(by: timeout), .after(min(timeout, absentServiceTimeout)))
    }

    func openBinding(_ path: String, flags: Int32, noLaterThan deadline: AwakeDeadline? = nil) throws -> DaemonOpenBinding {
        guard flags & (O_CREAT | O_EXCL | O_TRUNC) == 0 else {
            throw POSIXError(.EINVAL)
        }
        let operationDeadline = deadline ?? patience(frontendRecoveryTimeout)
        var attempts = 0
        while attempts < 8 {
            let connectionSnapshot = try makeConnection(noLaterThan: operationDeadline)
            do {
                let opened = try open(path, flags: flags, connection: connectionSnapshot.connection)
                guard currentEpoch == connectionSnapshot.epoch else {
                    if let nativeReadFD = opened.nativeReadFD {
                        Darwin.close(nativeReadFD)
                    }
                    try? handleOperation(
                        .release,
                        handle: opened.handle,
                        connection: connectionSnapshot.connection
                    )
                    connectionSnapshot.connection.close()
                    attempts += 1
                    continue
                }
                return DaemonOpenBinding(
                    connection: connectionSnapshot.connection,
                    opened: opened,
                    clientEpoch: connectionSnapshot.epoch
                )
            } catch {
                connectionSnapshot.connection.close()
                guard isWireTransportError(error) else { throw error }
                try? recover(
                    after: error,
                    observedEpoch: connectionSnapshot.epoch,
                    noLaterThan: operationDeadline
                )
                attempts += 1
            }
        }
        throw POSIXError(.ETIMEDOUT)
    }

    func recover(
        after error: any Error,
        observedEpoch: UInt64,
        noLaterThan deadline: AwakeDeadline
    ) throws {
        guard isWireTransportError(error) || (error as? POSIXError)?.code == .EBADF else {
            throw error
        }
        let away = stateLock.withLock {
            guard epoch == observedEpoch else { return false }
            awaySince = awaySince ?? .after(0)
            return true
        }
        guard away else { return }
        do {
            _ = try recovery.recover(noLaterThan: deadline, after: error) { [weak self] deadline in
                guard let self else { throw POSIXError(.ECANCELED) }
                return try self.reconnect(noLaterThan: deadline)
            }
        } catch {
            // Whatever keeps the service away, for example a descriptor that is
            // not there, it says nothing about the file somebody wants to use.
            throw isWireTransportError(error) ? error : POSIXError(.ECONNREFUSED)
        }
    }

    func ping() throws {
        _ = try readOnlyControlRequest(.ping)
        recovery.markHealthy()
    }

    func getattr(_ path: String, waiting timeout: TimeInterval = frontendRecoveryTimeout) throws -> WireEntry {
        var writer = WireWriter()
        writer.string(path)
        return try withReadOnlyControl(waiting: timeout) { control in
            var reader = WireReader(try control.request(.getattr, payload: writer.data))
            let entry = try WireEntry(
                reader: &reader,
                includesContentGeneration: control.supportsContentGeneration
            )
            try reader.finish()
            return entry
        }
    }

    func readDir(_ path: String) throws -> [WireEntry] {
        var writer = WireWriter()
        writer.string(path)
        return try withReadOnlyControl { control in
            var reader = WireReader(try control.request(.readDir, payload: writer.data))
            let count = Int(try reader.uint32())
            var entries: [WireEntry] = []
            entries.reserveCapacity(count)
            for _ in 0..<count {
                entries.append(try WireEntry(
                    reader: &reader,
                    includesContentGeneration: control.supportsContentGeneration
                ))
            }
            try reader.finish()
            return entries
        }
    }

    func open(_ path: String, flags: Int32, connection: WireConnection) throws -> WireOpenResult {
        var writer = WireWriter()
        writer.string(path)
        writer.uint32(UInt32(bitPattern: flags))
        let response = try connection.requestWithReadFD(.open, payload: writer.data)
        var nativeReadFD = response.nativeReadFD
        let sharedReadFD = response.sharedReadFD
        do {
            var reader = WireReader(response.payload)
            let handle = try reader.uint64()
            switch response.flags {
            case 0:
                guard nativeReadFD == nil, sharedReadFD == nil else {
                    throw POSIXError(.EPROTO)
                }
            case flagNativeReadFD:
                guard nativeReadFD != nil, sharedReadFD == nil else {
                    throw POSIXError(.EPROTO)
                }
            default:
                throw POSIXError(.EPROTO)
            }
            try reader.finish()
            let result = WireOpenResult(handle: handle, nativeReadFD: nativeReadFD)
            nativeReadFD = nil
            return result
        } catch {
            if let nativeReadFD {
                Darwin.close(nativeReadFD)
            }
            if let sharedReadFD {
                Darwin.close(sharedReadFD)
            }
            throw error
        }
    }

    func create(_ path: String) throws {
        var writer = WireWriter()
        writer.string(path)
        writer.uint32(UInt32(bitPattern: O_RDWR))
        try withChangeConnection { connection in
            var reader = WireReader(try connection.request(.create, payload: writer.data))
            let handle = try reader.uint64()
            // The file is made, whatever becomes of its handle.
            try? self.handleOperation(.release, handle: handle, connection: connection)
        }
    }

    func read(
        handle: UInt64,
        offset: Int64,
        length: Int,
        connection: WireConnection
    ) throws -> Data {
        guard offset >= 0, length >= 0 else { throw POSIXError(.EINVAL) }
        guard length > 0 else { return Data() }
        let maximumReadBytes = connection.maximumReadBytes
        guard maximumReadBytes > 0 else { throw POSIXError(.EPROTO) }
        if length <= maximumReadBytes {
            return try readChunk(
                handle: handle,
                offset: offset,
                length: length,
                connection: connection
            )
        }
        var result = Data(capacity: length)
        var completed = 0
        while completed < length {
            let chunkLength = min(maximumReadBytes, length - completed)
            let chunk = try readChunk(
                handle: handle,
                offset: offset + Int64(completed),
                length: chunkLength,
                connection: connection
            )
            result.append(chunk)
            completed += chunk.count
            if chunk.count < chunkLength {
                break
            }
        }
        return result
    }

    private func readChunk(
        handle: UInt64,
        offset: Int64,
        length: Int,
        connection: WireConnection
    ) throws -> Data {
        var writer = WireWriter()
        writer.uint64(handle)
        writer.int64(offset)
        writer.uint32(UInt32(length))
        return try connection.requestRead(payload: writer.data, requestedLength: length)
    }

    func write(handle: UInt64, offset: Int64, data: Data, connection: WireConnection) throws -> Int {
        var writer = WireWriter()
        writer.uint64(handle)
        writer.int64(offset)
        writer.bytes(data)
        var reader = WireReader(try connection.request(.write, payload: writer.data))
        let count = Int(try reader.uint32())
        try reader.finish()
        return count
    }

    func handleOperation(_ operation: WireOperation, handle: UInt64, connection: WireConnection) throws {
        var writer = WireWriter()
        writer.uint64(handle)
        _ = try connection.request(operation, payload: writer.data)
    }

    func truncate(_ path: String, size: UInt64) throws {
        guard size <= UInt64(Int64.max) else { throw POSIXError(.EFBIG) }
        var writer = WireWriter()
        writer.string(path)
        writer.int64(Int64(size))
        try withChangeConnection { connection in
            _ = try connection.request(.truncate, payload: writer.data)
        }
    }

    func mkdir(_ path: String, mode: UInt32) throws {
        var writer = WireWriter()
        writer.string(path)
        writer.uint32(mode)
        try withChangeConnection { connection in
            _ = try connection.request(.mkdir, payload: writer.data)
        }
    }

    func rename(_ oldPath: String, _ newPath: String, nodeID: UInt64) throws {
        var writer = WireWriter()
        writer.string(oldPath)
        writer.string(newPath)
        try withChangeConnection(isDone: { $0 == .ENOENT && (try? self.getattr(newPath))?.nodeID == nodeID }) { connection in
            _ = try connection.request(.rename, payload: writer.data)
        }
    }

    func remove(_ path: String, directory: Bool) throws {
        var writer = WireWriter()
        writer.string(path)
        try withChangeConnection(isDone: { $0 == .ENOENT }) { connection in
            _ = try connection.request(directory ? .rmdir : .unlink, payload: writer.data)
        }
    }

    func statfs() throws -> WireStatFS {
        return try withReadOnlyControl { control in
            var reader = WireReader(try control.request(.statfs))
            let result = try WireStatFS(reader: &reader)
            try reader.finish()
            return result
        }
    }

    func sync() throws {
        _ = try readOnlyControlRequest(.sync)
    }

    func namespaceVersion() throws -> UInt64 {
        let version = try withReadOnlyControl { control in
            var reader = WireReader(try control.request(.namespaceVersion))
            let version = try reader.uint64()
            try reader.finish()
            return version
        }
        // The background namespace probe continues even when Codex is idle.
        // After a recovery attempt times out, its next successful backend
        // request must close the same incident rather than leave the frontend
        // permanently "unavailable" until remount or explicit ping.
        recovery.markHealthy()
        return version
    }

    func setAttributes(
        _ path: String,
        valid: UInt32,
        mode: UInt32,
        uid: UInt32,
        gid: UInt32,
        accessTime: timespec,
        modifyTime: timespec
    ) throws {
        var writer = WireWriter()
        writer.string(path)
        writer.uint32(valid)
        writer.uint32(mode)
        writer.uint32(uid)
        writer.uint32(gid)
        writer.time(accessTime)
        writer.time(modifyTime)
        try withChangeConnection { control in
            _ = try control.request(.setattr, payload: writer.data)
        }
    }

    func getXattr(_ path: String, name: String) throws -> Data {
        var writer = WireWriter()
        writer.string(path)
        writer.string(name)
        return try withReadOnlyControl { control in
            var reader = WireReader(try control.request(.getXattr, payload: writer.data))
            let value = try reader.bytes(limit: defaultMaxPayload)
            try reader.finish()
            return value
        }
    }

    func setXattr(_ path: String, name: String, value: Data, policy: UInt32) throws {
        var writer = WireWriter()
        writer.string(path)
        writer.string(name)
        writer.uint32(policy)
        writer.bytes(value)
        try withChangeConnection(isDone: { policy == xattrDelete && $0 == .ENOATTR }) { connection in
            _ = try connection.request(.setXattr, payload: writer.data)
        }
    }

    func listXattrs(_ path: String) throws -> [String] {
        var writer = WireWriter()
        writer.string(path)
        return try withReadOnlyControl { control in
            var reader = WireReader(try control.request(.listXattrs, payload: writer.data))
            let count = Int(try reader.uint32())
            guard count <= defaultMaxPayload / 4 else {
                throw POSIXError(.E2BIG)
            }
            var attributes: [String] = []
            attributes.reserveCapacity(count)
            for _ in 0..<count {
                attributes.append(try reader.string(limit: 4096))
            }
            try reader.finish()
            return attributes
        }
    }

    private func readOnlyControlRequest(
        _ operation: WireOperation,
        payload: Data = Data()
    ) throws -> Data {
        try withReadOnlyControl { control in
            try control.request(operation, payload: payload)
        }
    }

    private func withReadOnlyControl<T>(
        waiting timeout: TimeInterval = frontendRecoveryTimeout,
        _ operation: (WireConnection) throws -> T
    ) throws -> T {
        let deadline = patience(timeout)
        var attempts = 0
        var lastTransportError: (any Error)?
        while attempts < 8, !deadline.hasPassed {
            let current = snapshot()
            do {
                let result = try operation(current.control)
                guard currentEpoch == current.epoch else {
                    attempts += 1
                    continue
                }
                return result
            } catch {
                guard isWireTransportError(error) else { throw error }
                lastTransportError = error
                do {
                    try recover(after: error, observedEpoch: current.epoch, noLaterThan: deadline)
                } catch {
                    if deadline.hasPassed { throw error }
                }
                attempts += 1
            }
        }
        throw lastTransportError ?? POSIXError(.ETIMEDOUT)
    }

    /// Makes a change, and asks for it again when the service goes away before it
    /// answers. The answer to the second request can be an error because the
    /// first one was carried out. `isDone` tells when that is certain, or the
    /// result is what was asked for anyway: a file that is gone is deleted. A
    /// file that exists by then may be somebody else's, so that stays an error,
    /// and the kernel opens the file if the program does not mind. A change to a
    /// size or a time comes to the same when it is made twice.
    ///
    /// A change can take a while, for example when a whole session is written
    /// out. It has a connection of its own, so that nothing else waits for it.
    private func withChangeConnection(
        isDone: (POSIXErrorCode) -> Bool = { _ in false },
        _ operation: (WireConnection) throws -> Void
    ) throws {
        let deadline = patience(changeTimeout)
        var requests = 0
        while requests < 8, !deadline.hasPassed {
            let current: (connection: WireConnection, epoch: UInt64)
            do {
                current = try makeConnection(noLaterThan: deadline)
            } catch {
                guard isWireTransportError(error) else { throw error }
                continue
            }
            defer { current.connection.close() }
            requests += 1
            do {
                try current.connection.setIdleTimeout(changeTimeout)
                return try operation(current.connection)
            } catch let error as POSIXError {
                if requests > 1 && isDone(error.code) { return }
                guard isWireTransportError(error) else { throw error }
                // The service is there and still at it. A second request could
                // be made after a later change, and undo that one.
                if error.code == .ETIMEDOUT { break }
                try? recover(after: error, observedEpoch: current.epoch, noLaterThan: deadline)
            }
        }
        // Nobody knows whether the change was made.
        throw POSIXError(.EIO)
    }

    private func makeConnection(noLaterThan deadline: AwakeDeadline) throws -> (connection: WireConnection, epoch: UInt64) {
        var attempts = 0
        var lastTransportError: (any Error)?
        while attempts < 8, !deadline.hasPassed {
            let current = snapshot()
            do {
                let connection = try WireConnection(descriptor: current.descriptor)
                stateLock.withLock { awaySince = nil }
                guard currentEpoch == current.epoch else {
                    connection.close()
                    attempts += 1
                    continue
                }
                return (connection, current.epoch)
            } catch {
                guard isWireTransportError(error) else { throw error }
                lastTransportError = error
                // Somebody with less patience may have ended this attempt.
                if (try? recover(after: error, observedEpoch: current.epoch, noLaterThan: deadline)) != nil {
                    attempts += 1
                }
            }
        }
        throw lastTransportError ?? POSIXError(.ETIMEDOUT)
    }

    private func snapshot() -> Snapshot {
        stateLock.withLock {
            Snapshot(descriptor: storedDescriptor, control: control, epoch: epoch)
        }
    }

    private func reconnect(noLaterThan deadline: AwakeDeadline) throws -> UInt64 {
        guard let resourceURL else { throw POSIXError(.ENOTRECOVERABLE) }
        let remaining = deadline.remaining
        guard remaining > 0 else { throw POSIXError(.ETIMEDOUT) }
        let refreshedDescriptor = try WireDescriptor(resourceURL: resourceURL)
        let refreshedControl = try WireConnection(
            descriptor: refreshedDescriptor,
            idleTimeout: min(socketIdleTimeout, remaining)
        )
        do {
            _ = try refreshedControl.request(.ping)
        } catch {
            refreshedControl.close()
            throw error
        }
        let previous = stateLock.withLock { () -> WireConnection in
            let previous = control
            storedDescriptor = refreshedDescriptor
            control = refreshedControl
            epoch &+= 1
            awaySince = nil
            return previous
        }
        retiredConnectionQueue.async {
            previous.close()
        }
        return refreshedDescriptor.generation
    }
}
