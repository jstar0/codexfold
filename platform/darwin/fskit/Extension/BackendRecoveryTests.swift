#if CODEXFOLD_RECOVERY_TESTS
import Darwin
import Dispatch
import Foundation

@main
private enum BackendRecoveryTests {
    static func main() throws {
        try testTransportClassification()
        try testConnectErrorClassification()
        try testRecoveryRetriesBeforeSuccess()
        try testRecoveryRereadsDescriptor()
        try testConcurrentCallersShareRecovery()
        try testRecoveryDeadlineIsBounded()
        try testFollowerDoesNotInheritDistantCallerDeadline()
        try testCoordinatorPublishesUnavailable()
        try testTimedOutRecoveryClosesOnlyAfterConfirmedBackendSuccess()
        try testFrontendRuntimeScopeIsValidatedAndApplied()
        try testFrontendStatusIsAtomicallyPublished()
        try testFrontendStatusUsesProvidedRuntimeRoot()
        try testFrontendStatusPublicationReportsUnsafeDestination()
        try testChangeIsFinishedWhenTheServiceGoesAway()
        try testSlowChangeIsAskedForOnce()
        try testAbsentServiceSaysNothingAboutAFile()
        try testNobodyWaitsForAsLongAsOthersHaveWaited()
        try testChangeOutlastsShorterAttemptsOfOthers()
        try testOpeningOutlastsShorterAttemptsOfOthers()
        try observeUnansweredRequests()
        try observeWriteBindingDuringAnotherRecovery()
        print("BackendRecoveryTests: PASS")
    }

    // The test service reads, then drops the first request without applying it.
    // The second answer describes a state which existed before either request.
    private static func observeUnansweredRequests() throws {
        func observe(_ name: String, _ answers: [Int32?], _ body: (DaemonClient) throws -> Void) throws {
            let service = try MadeUpService(answers: answers)
            defer { service.stop() }
            let client = try DaemonClient(
                descriptor: WireDescriptor(resourceURL: service.root), resourceURL: service.root, statusWriter: nil)
            var code: POSIXErrorCode?
            do { try body(client) } catch let error as POSIXError { code = error.code }
            try require(service.changes == answers.count, "unexpected request count for \(name)")
            let expected = name.hasPrefix("delete") ? nil : POSIXErrorCode(rawValue: answers.last!!)
            try require(code == expected, "wrong result for \(name): \(String(describing: code))")
            let answer = code.map { String(describing: $0) } ?? "success"
            print("OBSERVED \(name), requests=\(service.changes), result=\(answer)")
        }
        let replace = { (client: DaemonClient) in
            try client.setXattr("/a", name: "com.example.test", value: Data([7]), policy: 2)
        }
        let add = { (client: DaemonClient) in
            try client.setXattr("/a", name: "com.example.test", value: Data([7]), policy: 1)
        }
        let create = { (client: DaemonClient) in try client.create("/a") }
        try observe("replace absent attribute", [ENOATTR], replace)
        try observe("replace absent attribute after disconnect", [nil, ENOATTR], replace)
        try observe("create existing attribute", [EEXIST], add)
        try observe("create existing attribute after disconnect", [nil, EEXIST], add)
        try observe("create existing file", [EEXIST], create)
        try observe("create existing file after disconnect", [nil, EEXIST], create)
        try observe("create existing file after rejected generation", [ESTALE, EEXIST], create)
        try observe("replace absent attribute after rejected generation", [ESTALE, ENOATTR], replace)
        try observe("mkdir rejected generation", [ESTALE, EEXIST]) { try $0.mkdir("/a", mode: 0o700) }
        try observe("mkdir after disconnect", [nil, EEXIST]) { try $0.mkdir("/a", mode: 0o700) }
        try observe("delete absent attribute after disconnect", [nil, ENOATTR]) { client in
            try client.setXattr("/a", name: "com.example.test", value: Data(), policy: 3)
        }
        try observe("replace after disconnect with no room", [nil, ENOSPC], replace)
    }

    // Use the initial openBinding call made by ensureIO for a write without
    // a current handle. A concurrent lookup starts a short recovery first.
    private static func observeWriteBindingDuringAnotherRecovery() throws {
        let service = try MadeUpService(answers: [0, 0])
        defer { service.stop() }
        let client = try DaemonClient(
            descriptor: WireDescriptor(resourceURL: service.root), resourceURL: service.root, statusWriter: nil)
        service.refuseGreetings(.max)
        service.hangUp()
        let start = AwakeTime.uptime
        Thread.detachNewThread { _ = try? client.getattr("/a", waiting: 0.5) }
        Thread.detachNewThread {
            Thread.sleep(forTimeInterval: 1.5)
            service.refuseGreetings(0)
        }
        Thread.sleep(forTimeInterval: 0.1)
        let binding = try client.openBinding("/a", flags: O_RDWR, noLaterThan: client.patience(changeTimeout))
        binding.connection.close()
        print("OBSERVED initial write binding after \(AwakeTime.uptime - start) s, requests=\(service.changes), result=success")
        try require(service.changes == 1, "opening must issue just one request")
        try client.truncate("/a", size: 0)
        try require(service.changes == 2, "the next change should succeed once")
        print("OBSERVED next change after \(AwakeTime.uptime - start) s, requests=\(service.changes), result=success")
    }

    private static func testTransportClassification() throws {
        try require(isWireTransportError(POSIXError(.EPIPE)), "EPIPE must trigger recovery")
        try require(isWireTransportError(POSIXError(.ECONNRESET)), "ECONNRESET must trigger recovery")
        try require(!isWireTransportError(POSIXError(.EINVAL)), "EINVAL must not trigger recovery")
    }

    private static func testConnectErrorClassification() throws {
        // The backend unlinks its socket while restarting, so connect(2) fails
        // with ENOENT. Reporting that verbatim showed Codex file-not-found
        // during an ordinary restart; it must enter the recovery wait instead.
        try require(
            isWireTransportError(wireConnectError(ENOENT)),
            "a missing backend socket must trigger recovery, not file-not-found"
        )
        try require(
            wireConnectError(ENOENT).code != .ENOENT,
            "a missing backend socket must never surface as ENOENT"
        )
        // Unrelated connect failures keep their exact code, and a response
        // status of ENOENT never reaches this classifier, so a genuinely
        // missing file still fails immediately.
        try require(
            wireConnectError(EINVAL).code == .EINVAL,
            "an unrelated connect failure must keep its code"
        )
        try require(
            !isWireTransportError(wireConnectError(EINVAL)),
            "an unrelated connect failure must not trigger recovery"
        )
    }

    private static func testRecoveryRetriesBeforeSuccess() throws {
        let coordinator = BackendRecoveryCoordinator(
            mountID: "test-mount",
            generation: 1,
            timeout: 0.5,
            retryDelay: 0.001,
            statusWriter: nil
        )
        var attempts = 0
        let generation = try coordinator.recover(
            noLaterThan: .after(0.5),
            after: POSIXError(.ECONNRESET)
        ) { _ in
            attempts += 1
            if attempts < 3 {
                throw POSIXError(.ECONNREFUSED)
            }
            return 42
        }
        try require(generation == 42, "recovery must return the installed generation")
        try require(attempts == 3, "recovery must retry descriptor/connect failures")
    }

    private static func testRecoveryRereadsDescriptor() throws {
        let root = FileManager.default.temporaryDirectory.appendingPathComponent(
            "codexfold-descriptor-recovery-\(UUID().uuidString.lowercased())",
            isDirectory: true
        )
        defer { try? FileManager.default.removeItem(at: root) }
        try FileManager.default.createDirectory(at: root, withIntermediateDirectories: true)
        try writeDescriptor(generation: 1, to: root)
        let coordinator = BackendRecoveryCoordinator(
            mountID: "test-mount",
            generation: 1,
            timeout: 0.5,
            retryDelay: 0.001,
            statusWriter: nil
        )
        var observedGenerations: [UInt64] = []
        let generation = try coordinator.recover(
            noLaterThan: .after(0.5),
            after: POSIXError(.ECONNRESET)
        ) { _ in
            let descriptor = try WireDescriptor(resourceURL: root)
            observedGenerations.append(descriptor.generation)
            if descriptor.generation == 1 {
                try writeDescriptor(generation: 2, to: root)
                throw POSIXError(.ECONNREFUSED)
            }
            return descriptor.generation
        }
        try require(generation == 2, "recovery must accept the refreshed descriptor generation")
        try require(observedGenerations == [1, 2], "each recovery attempt must reread descriptor.bin")
    }

    private static func testConcurrentCallersShareRecovery() throws {
        let coordinator = BackendRecoveryCoordinator(
            mountID: "test-mount",
            generation: 1,
            timeout: 1,
            retryDelay: 0.001,
            statusWriter: nil
        )
        let start = DispatchSemaphore(value: 0)
        let group = DispatchGroup()
        let lock = NSLock()
        var reconnects = 0
        var generations: [UInt64] = []
        var failures: [any Error] = []

        for _ in 0..<8 {
            group.enter()
            DispatchQueue.global(qos: .userInitiated).async {
                start.wait()
                do {
                    let generation = try coordinator.recover(
                        noLaterThan: .after(1),
                        after: POSIXError(.EPIPE)
                    ) { _ in
                        lock.withLock { reconnects += 1 }
                        Thread.sleep(forTimeInterval: 0.1)
                        return 77
                    }
                    lock.withLock { generations.append(generation) }
                } catch {
                    lock.withLock { failures.append(error) }
                }
                group.leave()
            }
        }
        for _ in 0..<8 { start.signal() }
        try require(group.wait(timeout: .now() + 2) == .success, "concurrent recovery timed out")
        try require(lock.withLock { failures.isEmpty }, "all recovery waiters must succeed")
        try require(lock.withLock { reconnects == 1 }, "concurrent callers must share one reconnect")
        try require(lock.withLock { generations == Array(repeating: 77, count: 8) }, "waiters must receive one result")
    }

    private static func testChangeIsFinishedWhenTheServiceGoesAway() throws {
        let truncate = { (client: DaemonClient) in try client.truncate("/a", size: 1) }
        let remove = { (client: DaemonClient) in try client.remove("/a", directory: false) }
        let mkdir = { (client: DaemonClient) in try client.mkdir("/a", mode: 0o700) }
        let create = { (client: DaemonClient) in try client.create("/a") }
        let rename = { (client: DaemonClient) in try client.rename("/a", "/b", nodeID: 7) }
        let setXattr = { (policy: UInt32) in
            { (client: DaemonClient) in try client.setXattr("/a", name: "n", value: Data(), policy: policy) }
        }
        // The answers to the first and to the second request; nil hangs up.
        try change(truncate, answers: [0], becomes: nil, "a change that is answered is made once")
        try change(truncate, answers: [nil, 0], becomes: nil, "a change without an answer is asked for again")
        try change(truncate, answers: [nil, ENOSPC], becomes: .ENOSPC, "another error of the second request counts")
        try change(remove, answers: [nil, ENOENT], becomes: nil, "a file that is gone by then was deleted")
        try change(remove, answers: [ENOENT], becomes: .ENOENT, "a file that was never there is an error")
        // A file or folder that is there by then may be somebody else's.
        try change(mkdir, answers: [nil, 0], becomes: nil, "a folder is made by the second request")
        try change(mkdir, answers: [nil, EEXIST], becomes: .EEXIST, "a folder that is there by then may be another one")
        try change(create, answers: [nil, 0, 0], becomes: nil, "a file is made by the second request")
        try change(create, answers: [nil, EEXIST], becomes: .EEXIST, "a file that is there by then may be another one")
        try change(create, answers: [0, nil], becomes: nil, "a file whose handle could not be given back is made")
        // The service describes a file with the number 7 here.
        try change(rename, answers: [nil, ENOENT, 0], becomes: nil, "the file has its new name by then")
        try change(rename, answers: [nil, ENOENT, ENOENT], becomes: .ENOENT, "there is no such file under either name")
        try change({ try $0.rename("/a", "/b", nodeID: 8) }, answers: [nil, ENOENT, 0], becomes: .ENOENT,
                   "another file has the new name")
        try change(setXattr(3), answers: [nil, ENOATTR], becomes: nil, "an attribute that is gone by then was deleted")
        try change(setXattr(2), answers: [nil, ENOATTR], becomes: .ENOATTR, "nothing was there to replace")
        try change(setXattr(1), answers: [nil, EEXIST], becomes: .EEXIST, "the attribute may have another value")
        try change(setXattr(0), answers: [nil, ENOSPC], becomes: .ENOSPC, "an attribute that does not fit is not set")
    }

    private static func change(
        _ change: (DaemonClient) throws -> Void,
        answers: [Int32?],
        after delay: TimeInterval = 0,
        becomes expected: POSIXErrorCode?,
        _ message: String
    ) throws {
        let service = try MadeUpService(answers: answers, after: delay)
        defer { service.stop() }
        let client = try DaemonClient(
            descriptor: WireDescriptor(resourceURL: service.root), resourceURL: service.root, statusWriter: nil)
        var code: POSIXErrorCode?
        do { try change(client) } catch let error as POSIXError { code = error.code }
        try require(code == expected && service.changes == answers.count, message)
    }

    /// A service that starts again listens before its new token is written down.
    private static func testAbsentServiceSaysNothingAboutAFile() throws {
        let service = try MadeUpService(answers: [0])
        defer { service.stop() }
        let client = try DaemonClient(
            descriptor: WireDescriptor(resourceURL: service.root), resourceURL: service.root, statusWriter: nil)
        service.refuseGreetings(3)
        do { try client.remove("/a", directory: false) } catch { throw TestFailure("an old token ends no change: \(error)") }

        try FileManager.default.removeItem(at: service.root.appendingPathComponent("descriptor.bin"))
        service.hangUp()
        do {
            _ = try client.getattr("/a", waiting: 1)
            throw TestFailure("a service that is not there cannot answer")
        } catch let error where !(error is TestFailure) {
            try require(isWireTransportError(error), "a missing descriptor is not a missing file")
        }
    }

    /// The system hands over one request at a time, so all that come after wait too.
    private static func testNobodyWaitsForAsLongAsOthersHaveWaited() throws {
        let service = try MadeUpService(answers: [0])
        defer { service.stop() }
        let client = try DaemonClient(
            descriptor: WireDescriptor(resourceURL: service.root), resourceURL: service.root, statusWriter: nil)
        let descriptor = service.root.appendingPathComponent("descriptor.bin")
        let kept = try Data(contentsOf: descriptor)
        func ask() throws -> TimeInterval {
            let start = AwakeTime.uptime
            do {
                _ = try client.getattr("/a", waiting: 1.5)
                throw TestFailure("a service that is not there cannot answer")
            } catch let error where !(error is TestFailure) {
                return AwakeTime.uptime - start
            }
        }

        try FileManager.default.removeItem(at: descriptor)
        service.hangUp()
        let first = try ask()
        try require(first > 1.4, "the first request gives the service its time")
        for _ in 0..<3 {
            let later = try ask()
            try require(later < 1.2, "a later request does not wait again")
        }

        try kept.write(to: descriptor)
        try client.remove("/a", directory: false)
        try FileManager.default.removeItem(at: descriptor)
        service.hangUp()
        let again = try ask()
        try require(again > 1.4, "a service that came back gets its time again")
    }

    /// All who wait share one attempt to reach the service, and it ends when the
    /// patience of the first one does.
    private static func testChangeOutlastsShorterAttemptsOfOthers() throws {
        let service = try MadeUpService(answers: [0])
        defer { service.stop() }
        let client = try DaemonClient(
            descriptor: WireDescriptor(resourceURL: service.root), resourceURL: service.root, statusWriter: nil)
        service.refuseGreetings(.max)
        service.hangUp()
        let end = AwakeDeadline.after(2)
        Thread.detachNewThread { while !end.hasPassed { _ = try? client.getattr("/a", waiting: 0.1) } }
        Thread.detachNewThread {
            Thread.sleep(forTimeInterval: 2.5)
            service.refuseGreetings(0)
        }
        Thread.sleep(forTimeInterval: 0.05)
        do { try client.remove("/a", directory: false) } catch { throw TestFailure("the change gave up early: \(error)") }
        try require(service.changes == 1, "the change was asked for more than once")
    }

    /// A write opens the file first when it has no handle yet.
    private static func testOpeningOutlastsShorterAttemptsOfOthers() throws {
        let service = try MadeUpService(answers: [0])
        defer { service.stop() }
        let client = try DaemonClient(
            descriptor: WireDescriptor(resourceURL: service.root), resourceURL: service.root, statusWriter: nil)
        service.refuseGreetings(.max)
        service.hangUp()
        Thread.detachNewThread { _ = try? client.getattr("/a", waiting: 0.5) }
        Thread.detachNewThread {
            Thread.sleep(forTimeInterval: 1.5)
            service.refuseGreetings(0)
        }
        Thread.sleep(forTimeInterval: 0.05)
        do {
            let binding = try client.openBinding("/a", flags: O_RDWR, noLaterThan: client.patience(changeTimeout))
            binding.connection.close()
        } catch {
            throw TestFailure("opening gave up early: \(error)")
        }
        try require(service.changes == 1, "the file was opened more than once")
    }

    private static func testSlowChangeIsAskedForOnce() throws {
        try change({ try $0.truncate("/a", size: 1) }, answers: [0], after: 2.5, becomes: nil,
                   "a change that takes a while must not be asked for twice")
    }

    private static func testRecoveryDeadlineIsBounded() throws {
        let coordinator = BackendRecoveryCoordinator(
            mountID: "test-mount",
            generation: 1,
            timeout: 0.05,
            retryDelay: 0.005,
            statusWriter: nil
        )
        let startedAt = Date()
        do {
            _ = try coordinator.recover(
                noLaterThan: .after(0.05),
                after: POSIXError(.ECONNRESET)
            ) { _ in
                throw POSIXError(.ECONNREFUSED)
            }
            throw TestFailure("recovery unexpectedly succeeded")
        } catch is TestFailure {
            throw TestFailure("recovery unexpectedly succeeded")
        } catch {
            let elapsed = Date().timeIntervalSince(startedAt)
            try require(elapsed >= 0.04, "recovery stopped before its retry window")
            try require(elapsed < 0.2, "recovery exceeded its configured deadline")
        }
    }

    private static func testFollowerDoesNotInheritDistantCallerDeadline() throws {
        let coordinator = BackendRecoveryCoordinator(
            mountID: "test-mount",
            generation: 1,
            timeout: 0.05,
            retryDelay: 0.005,
            statusWriter: nil
        )
        let leaderStarted = DispatchSemaphore(value: 0)
        let releaseLeader = DispatchSemaphore(value: 0)
        let group = DispatchGroup()
        let lock = NSLock()
        var reconnects = 0
        var followerError: (any Error)?
        var followerElapsed: TimeInterval = -1

        group.enter()
        DispatchQueue.global(qos: .userInitiated).async {
            defer { group.leave() }
            _ = try? coordinator.recover(
                noLaterThan: .after(30),
                after: POSIXError(.ECONNRESET)
            ) { _ in
                let attempt = lock.withLock { () -> Int in
                    reconnects += 1
                    return reconnects
                }
                if attempt == 1 {
                    leaderStarted.signal()
                    releaseLeader.wait()
                }
                throw POSIXError(.ECONNREFUSED)
            }
        }
        try require(leaderStarted.wait(timeout: .now() + 1) == .success, "leader did not start recovery")

        group.enter()
        DispatchQueue.global(qos: .userInitiated).async {
            defer { group.leave() }
            let startedAt = Date()
            do {
                _ = try coordinator.recover(
                    noLaterThan: .after(30),
                    after: POSIXError(.EPIPE)
                ) { _ in
                    throw POSIXError(.ECONNREFUSED)
                }
            } catch {
                lock.withLock {
                    followerError = error
                    followerElapsed = Date().timeIntervalSince(startedAt)
                }
            }
        }
        Thread.sleep(forTimeInterval: 0.02)
        releaseLeader.signal()
        try require(group.wait(timeout: .now() + 2) == .success, "follower stayed parked after the shared attempt")
        let elapsed = lock.withLock { followerElapsed }
        try require(lock.withLock { followerError != nil }, "follower must observe the failed shared attempt")
        try require(elapsed < 0.5, "follower waited on the caller's distant deadline")
    }

    private static func testFrontendRuntimeScopeIsValidatedAndApplied() throws {
        let root = URL(fileURLWithPath: "/tmp/group.vip.jstar.codexfold", isDirectory: true)
        let scoped = FrontendRuntimeLocation.containerURL(
            appGroupURL: root,
            environment: ["CODEXFOLD_RUNTIME_SCOPE": "acceptance-a193842z"]
        )
        try require(
            scoped == root.appendingPathComponent("acceptance-a193842z", isDirectory: true),
            "frontend runtime scope must stay beneath the app-group root"
        )
        for invalid in ["", ".", "..", "nested/scope", "../outside", " scope"] {
            try require(
                FrontendRuntimeLocation.containerURL(
                    appGroupURL: root,
                    environment: ["CODEXFOLD_RUNTIME_SCOPE": invalid]
                ) == nil,
                "invalid frontend runtime scope must fail closed: \(invalid)"
            )
        }
    }

    private static func testFrontendStatusIsAtomicallyPublished() throws {
        let root = FileManager.default.temporaryDirectory.appendingPathComponent(
            "codexfold-frontend-status-\(UUID().uuidString.lowercased())",
            isDirectory: true
        )
        defer { try? FileManager.default.removeItem(at: root) }
        let writer = FrontendStatusWriter(containerURL: root)
        let startedAt = Date(timeIntervalSince1970: 1_700_000_000)
        let deadline = startedAt.addingTimeInterval(10)
        writer.publish(FrontendRecoveryStatus(
            state: .recovering,
            updatedAt: startedAt,
            summary: "recovering",
            detail: "waiting",
            mountID: "test-mount",
            generation: 9,
            recoveryStartedAt: startedAt,
            recoveryDeadlineAt: deadline,
            elapsedMilliseconds: 125,
            lastTransportError: "POSIX 32",
            incidentID: "incident-test"
        ))
        writer.waitForPendingWrites()

        let statusDirectory = root.appendingPathComponent("status", isDirectory: true)
        let destination = statusDirectory.appendingPathComponent("frontend.json")
        let data = try Data(contentsOf: destination)
        guard let payload = try JSONSerialization.jsonObject(with: data) as? [String: Any] else {
            throw TestFailure("frontend status is not a JSON object")
        }
        let requiredKeys: Set<String> = [
            "schemaVersion", "component", "state", "updatedAt", "summary", "detail",
            "mountID", "generation", "recoveryStartedAt", "recoveryDeadlineAt",
            "elapsedMilliseconds", "lastTransportError", "incidentID",
        ]
        try require(requiredKeys.isSubset(of: Set(payload.keys)), "frontend status is missing required keys")
        try require(payload["component"] as? String == "frontend", "component must be frontend")
        try require(payload["state"] as? String == "recovering", "state must be recovering")
        let leftovers = try FileManager.default.contentsOfDirectory(atPath: statusDirectory.path)
            .filter { $0.hasSuffix(".tmp") }
        try require(leftovers.isEmpty, "atomic status publish left a temporary file")
    }

    private static func testFrontendStatusPublicationReportsUnsafeDestination() throws {
        let root = FileManager.default.temporaryDirectory.appendingPathComponent(
            "codexfold-frontend-status-unsafe-\(UUID().uuidString.lowercased())",
            isDirectory: true
        )
        defer { try? FileManager.default.removeItem(at: root) }
        let statusDirectory = root.appendingPathComponent("status", isDirectory: true)
        try FileManager.default.createDirectory(at: statusDirectory, withIntermediateDirectories: true)
        let external = root.appendingPathComponent("external.json")
        try Data("preserve\n".utf8).write(to: external)
        try FileManager.default.createSymbolicLink(
            at: statusDirectory.appendingPathComponent("frontend.json"),
            withDestinationURL: external
        )
        var publicationError: (any Error)?
        let writer = FrontendStatusWriter(containerURL: root) { publicationError = $0 }
        writer.publish(FrontendRecoveryStatus(
            state: .unavailable,
            updatedAt: Date(),
            summary: "unavailable",
            detail: "test",
            mountID: "test-mount",
            generation: 1,
            recoveryStartedAt: Date(),
            recoveryDeadlineAt: Date().addingTimeInterval(10),
            elapsedMilliseconds: 10_000,
            lastTransportError: "test",
            incidentID: "incident-unsafe-destination"
        ))
        writer.waitForPendingWrites()
        try require(publicationError != nil, "unsafe frontend destination failure was swallowed")
        let externalContents = try Data(contentsOf: external)
        try require(
            externalContents == Data("preserve\n".utf8),
            "unsafe frontend destination modified the symlink target"
        )
    }

    private static func testFrontendStatusUsesProvidedRuntimeRoot() throws {
        let root = FileManager.default.temporaryDirectory.appendingPathComponent(
            "codexfold-frontend-status-scope-\(UUID().uuidString.lowercased())",
            isDirectory: true
        )
        let scoped = root.appendingPathComponent("acceptance-test", isDirectory: true)
        defer { try? FileManager.default.removeItem(at: root) }
        let writer = FrontendStatusWriter(containerURL: scoped)
        writer.publish(FrontendRecoveryStatus(
            state: .healthy,
            updatedAt: Date(),
            summary: "healthy",
            detail: "connected",
            mountID: "test-mount",
            generation: 1,
            recoveryStartedAt: nil,
            recoveryDeadlineAt: nil,
            elapsedMilliseconds: 0,
            lastTransportError: nil,
            incidentID: nil
        ))
        writer.waitForPendingWrites()

        let scopedStatus = scoped
            .appendingPathComponent("status", isDirectory: true)
            .appendingPathComponent("frontend.json", isDirectory: false)
        try require(
            FileManager.default.fileExists(atPath: scopedStatus.path),
            "frontend status was not written beneath the provided runtime root"
        )
        let unscopedStatus = root
            .appendingPathComponent("status", isDirectory: true)
            .appendingPathComponent("frontend.json", isDirectory: false)
        try require(
            !FileManager.default.fileExists(atPath: unscopedStatus.path),
            "frontend status escaped to the app-group root"
        )
    }

    private static func testCoordinatorPublishesUnavailable() throws {
        let root = FileManager.default.temporaryDirectory.appendingPathComponent(
            "codexfold-unavailable-status-\(UUID().uuidString.lowercased())",
            isDirectory: true
        )
        defer { try? FileManager.default.removeItem(at: root) }
        let writer = FrontendStatusWriter(containerURL: root)
        let coordinator = BackendRecoveryCoordinator(
            mountID: "test-mount",
            generation: 3,
            timeout: 0.02,
            retryDelay: 0.002,
            statusWriter: writer
        )
        do {
            _ = try coordinator.recover(
                noLaterThan: .after(0.02),
                after: POSIXError(.ECONNRESET)
            ) { _ in
                throw POSIXError(.ECONNREFUSED)
            }
            throw TestFailure("unavailable recovery unexpectedly succeeded")
        } catch is TestFailure {
            throw TestFailure("unavailable recovery unexpectedly succeeded")
        } catch {
            writer.waitForPendingWrites()
        }
        let destination = root
            .appendingPathComponent("status", isDirectory: true)
            .appendingPathComponent("frontend.json")
        let data = try Data(contentsOf: destination)
        guard let payload = try JSONSerialization.jsonObject(with: data) as? [String: Any] else {
            throw TestFailure("unavailable status is not a JSON object")
        }
        try require(payload["state"] as? String == "unavailable", "deadline expiry must publish unavailable")
        try require(payload["incidentID"] as? String != nil, "unavailable status must retain its incident ID")
        try require(payload["recoveryStartedAt"] as? String != nil, "unavailable status must retain its start time")
    }

    private static func testTimedOutRecoveryClosesOnlyAfterConfirmedBackendSuccess() throws {
        let root = FileManager.default.temporaryDirectory.appendingPathComponent(
            "codexfold-recovery-closure-\(UUID().uuidString.lowercased())",
            isDirectory: true
        )
        defer { try? FileManager.default.removeItem(at: root) }
        let writer = FrontendStatusWriter(containerURL: root)
        let coordinator = BackendRecoveryCoordinator(
            mountID: "test-mount",
            generation: 3,
            timeout: 0.02,
            retryDelay: 0.002,
            statusWriter: writer
        )
        let destination = root.appendingPathComponent("status/frontend.json")
        func payload() throws -> [String: Any] {
            writer.waitForPendingWrites()
            let data = try Data(contentsOf: destination)
            guard let parsed = try JSONSerialization.jsonObject(with: data) as? [String: Any] else {
                throw TestFailure("frontend status is not a JSON object")
            }
            return parsed
        }
        coordinator.markHealthy()
        let initial = try payload()
        try require(initial["state"] as? String == "healthy", "initial ping must publish healthy")
        var firstIncidentID: String?
        var firstStartedAt: String?
        for attempt in 0..<2 {
            do {
                _ = try coordinator.recover(
                    noLaterThan: .after(0.02),
                    after: POSIXError(.ECONNRESET)
                ) { _ in throw POSIXError(.ECONNREFUSED) }
                throw TestFailure("timed-out recovery unexpectedly succeeded")
            } catch is TestFailure {
                throw TestFailure("timed-out recovery unexpectedly succeeded")
            } catch {}
            let failed = try payload()
            try require(failed["state"] as? String == "unavailable", "attempt \(attempt) must stay unavailable")
            let incidentID = failed["incidentID"] as? String
            try require(incidentID != nil, "timed-out recovery must have an occurrence ID")
            if attempt == 0 {
                firstIncidentID = incidentID
                firstStartedAt = failed["recoveryStartedAt"] as? String
            } else {
                try require(incidentID == firstIncidentID, "continuous outage must not create another occurrence")
                try require(failed["recoveryStartedAt"] as? String == firstStartedAt, "continuous outage must retain its start")
            }
        }
        coordinator.markHealthy()
        let recovered = try payload()
        try require(recovered["state"] as? String == "healthy", "successful backend request must close unavailable")
        try require(recovered["incidentID"] as? String == firstIncidentID, "recovery must close the same occurrence")
        try require(recovered["recoveryStartedAt"] as? String == firstStartedAt, "recovery must retain causal start")
        let recoveredBytes = try Data(contentsOf: destination)
        coordinator.markHealthy()
        writer.waitForPendingWrites()
        let unchangedBytes = try Data(contentsOf: destination)
        try require(unchangedBytes == recoveredBytes, "healthy polling must not rewrite status")
    }

    private static func writeDescriptor(generation: UInt64, to directory: URL) throws {
        var writer = WireWriter()
        writer.raw(Data([0x43, 0x46, 0x53, 0x52]))
        writer.uint16(2)
        writer.uint16(0)
        writer.uint64(generation)
        writer.string("/tmp/codexfold-recovery-test.sock")
        writer.bytes(Data(repeating: UInt8(truncatingIfNeeded: generation), count: 16))
        try writer.data.write(
            to: directory.appendingPathComponent("descriptor.bin"),
            options: [.atomic]
        )
    }

    private static func require(_ condition: @autoclosure () -> Bool, _ message: String) throws {
        guard condition() else { throw TestFailure(message) }
    }
}

private struct TestFailure: Error, CustomStringConvertible {
    let description: String

    init(_ description: String) {
        self.description = description
    }
}

private extension WireWriter {
    mutating func entry(nodeID: UInt64) {
        string("/b")
        string("b")
        uint64(nodeID)
        uint64(2)
        uint8(WireEntryType.file.rawValue)
        for _ in 0..<3 { uint32(0) }
        for _ in 0..<2 { uint64(0) }
        for _ in 0..<3 { time(timespec()) }
        uint64(0)
    }
}

/// Answers like the service, and hangs up in the middle of a change if told so.
private final class MadeUpService: @unchecked Sendable {
    let root: URL
    private let lock = NSLock()
    private let listener: Int32
    private let delay: TimeInterval
    private var answers: [Int32?]
    private var asked = 0
    private var refusals = 0
    private var connections: Set<Int32> = []

    var changes: Int { lock.withLock { asked } }

    init(answers: [Int32?], after delay: TimeInterval = 0) throws {
        self.answers = answers
        self.delay = delay
        root = FileManager.default.temporaryDirectory
            .appendingPathComponent("cf-\(UUID().uuidString.prefix(8))", isDirectory: true)
        try FileManager.default.createDirectory(at: root, withIntermediateDirectories: true)
        let path = root.appendingPathComponent("s").path
        var descriptor = WireWriter()
        descriptor.raw(Data([0x43, 0x46, 0x53, 0x52]))
        descriptor.uint16(2)
        descriptor.uint16(0)
        descriptor.uint64(1)
        descriptor.string(path)
        descriptor.bytes(Data(repeating: 1, count: 32))
        try descriptor.data.write(to: root.appendingPathComponent("descriptor.bin"))

        signal(SIGPIPE, SIG_IGN)
        listener = socket(AF_UNIX, SOCK_STREAM, 0)
        var address = sockaddr_un()
        address.sun_family = sa_family_t(AF_UNIX)
        withUnsafeMutableBytes(of: &address.sun_path) { $0.copyBytes(from: path.utf8) }
        let bound = withUnsafePointer(to: &address) {
            $0.withMemoryRebound(to: sockaddr.self, capacity: 1) {
                bind(listener, $0, socklen_t(MemoryLayout<sockaddr_un>.size))
            }
        }
        guard bound == 0, listen(listener, 16) == 0 else { throw POSIXError(.EIO) }
        Thread.detachNewThread { [self] in
            while case let connection = accept(listener, nil, nil), connection >= 0 {
                Thread.detachNewThread { self.serve(connection) }
            }
        }
    }

    func stop() {
        close(listener)
        try? FileManager.default.removeItem(at: root)
    }

    func refuseGreetings(_ count: Int) {
        lock.withLock { refusals = count }
    }

    func hangUp() {
        lock.withLock { connections.forEach { shutdown($0, SHUT_RDWR) } }
    }

    private func serve(_ connection: Int32) {
        lock.withLock { _ = connections.insert(connection) }
        defer {
            lock.withLock { _ = connections.remove(connection) }
            close(connection)
        }
        while let header = read(40, from: connection), let operation = WireOperation(rawValue: header[7]) {
            let length = header[32..<36].enumerated().reduce(0) { $0 | Int($1.element) << (8 * $1.offset) }
            guard read(length, from: connection) != nil else { return }
            var status: Int32 = 0
            var payload = WireWriter()
            switch operation {
            case .hello where lock.withLock({ refusals > 0 }):
                lock.withLock { refusals -= 1 }
                status = EACCES
            case .hello:
                payload.uint32(1 << 20)
                payload.uint64(0)
            case .ping:
                break
            default:
                let answer = lock.withLock { asked += 1; return answers.removeFirst() }
                Thread.sleep(forTimeInterval: delay)
                guard let answer else { return }
                status = answer
                guard answer == 0 else { break }
                switch operation {
                case .open, .create: payload.uint64(1)
                case .getattr: payload.entry(nodeID: 7)
                default: break
                }
            }
            var response = WireWriter()
            response.raw(header[0..<6])
            response.uint8(2)
            response.uint8(header[7])
            response.uint32(0)
            response.raw(header[12..<20])
            response.uint64(1)
            response.uint32(UInt32(bitPattern: status))
            response.uint32(UInt32(payload.data.count))
            response.uint32(0)
            let all = response.data + payload.data
            guard all.withUnsafeBytes({ write(connection, $0.baseAddress, all.count) }) == all.count else { return }
        }
    }

    private func read(_ count: Int, from connection: Int32) -> Data? {
        var data = Data(count: count)
        var done = 0
        while done < count {
            let part = data.withUnsafeMutableBytes { Darwin.read(connection, $0.baseAddress! + done, count - done) }
            guard part > 0 else { return nil }
            done += part
        }
        return data
    }
}
#endif
