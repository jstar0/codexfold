import Foundation
import XCTest

/// What a person hears about a failure: nothing while CodexFold repairs it, one notice
/// when the sessions are mounted without the extension, and one when nothing helps.
@MainActor
final class SpareTests: XCTestCase {
    private var root: URL!
    private var now = Date(timeIntervalSince1970: 9_000)
    private var sequence: UInt64 = 0
    private let notifications = RecordingIncidentNotifications()
    private var opened = 0
    private var store: StatusStore!
    private var presenter: IncidentWindowPresenter!

    override func setUp() async throws {
        root = FileManager.default.temporaryDirectory.appendingPathComponent("codexfold-spare-\(UUID().uuidString)")
        try FileManager.default.createDirectory(at: root.appendingPathComponent("status"), withIntermediateDirectories: true)
        start()
    }

    override func tearDown() async throws { try FileManager.default.removeItem(at: root) }

    /// As when the App is started.
    private func start() {
        store = StatusStore(appGroupURL: root, monitorDaemonStatus: true, now: { [unowned self] in now })
        presenter = IncidentWindowPresenter(
            appGroupURL: root, diagnosticPayload: { _ in nil }, presentWindow: { _ in }, notifications: notifications, openDashboard: { [unowned self] in opened += 1 }
        )
        store.onIncident = { [unowned self] in presenter.handle($0) }
        store.onSpare = { [unowned self] in presenter.handle($0) }
    }

    private func report(_ component: String, _ state: String, _ more: [String: Any] = [:]) throws {
        let formatter = ISO8601DateFormatter()
        formatter.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
        let status: [String: Any] = [
            "schemaVersion": 2, "component": component, "state": state, "updatedAt": formatter.string(from: now),
            "observationSequence": NSNumber(value: sequence), "publisherInstanceID": component + "-1", "backendID": component,
            "mountPoint": "/sessions", "resourcePath": "/resource",
        ].merging(more) { $1 }
        try JSONSerialization.data(withJSONObject: status).write(to: root.appendingPathComponent("status/\(component).json"), options: .atomic)
    }

    /// Lets time pass, with a report every two seconds as the services write them.
    private func pass(_ seconds: Int, supervisor: String, _ more: [String: Any] = [:], frontend: String? = nil, daemon: String? = "healthy") throws {
        for _ in 0 ..< seconds / 2 {
            now += 2
            sequence += 1
            if let frontend { try report("frontend", frontend) }
            if let daemon { try report("daemon", daemon) }
            try report("managed", "healthy")
            try report("supervisor", supervisor, more)
            store.refresh()
        }
    }

    private let spare: [String: Any] = ["spareSince": "2027-01-02T03:04:05Z", "spareReason": "mount: exit status 69: Module is not available"]
    private let off: [String: Any] = ["spareSince": "2027-01-02T03:04:05Z", "spareReason": "mount: exit status 69: FSKit module is disabled by macOS: Module vip.jstar is disabled"]

    func testARepairIsNotAFailure() throws {
        try pass(10, supervisor: "healthy", frontend: "healthy")
        try pass(280, supervisor: "recovering", frontend: "unavailable", daemon: "recovering")
        XCTAssertEqual(store.overallHealth, .recovering)
        // The others need a moment longer than the supervisor.
        try pass(4, supervisor: "healthy", frontend: "unavailable", daemon: "recovering")
        try pass(20, supervisor: "healthy", frontend: "healthy")
        XCTAssertEqual(store.overallHealth, .healthy)
        XCTAssertTrue(notifications.posted.isEmpty)
    }

    func testWhatIsStillBrokenAfterTheRepairIsAFailure() throws {
        try pass(10, supervisor: "healthy", frontend: "healthy")
        try pass(60, supervisor: "recovering", frontend: "unavailable")
        try pass(20, supervisor: "healthy", frontend: "unavailable")
        XCTAssertEqual(store.overallHealth, .failed)
        XCTAssertFalse(store.isBlocked)
        XCTAssertEqual(notifications.posted.count, 1)
    }

    func testASupervisorThatStoppedDoesNotHideAFailure() throws {
        try pass(10, supervisor: "healthy", frontend: "healthy")
        try pass(20, supervisor: "recovering", frontend: "unavailable", daemon: "recovering")
        now += 140
        store.refresh()
        now += 2
        store.refresh()
        XCTAssertEqual(store.overallHealth, .failed)
        XCTAssertEqual(notifications.posted.count, 1)
    }

    func testTheSpareWayIsToldOnceAndShownWhileItLasts() throws {
        try pass(10, supervisor: "healthy", frontend: "healthy")
        try pass(70, supervisor: "recovering", frontend: "unavailable")
        // The extension's last report stays as it was.
        try pass(600, supervisor: "healthy", spare)
        XCTAssertEqual(store.overallHealth, .healthy)
        XCTAssertEqual(store.menuBarHealth, .recovering)
        XCTAssertEqual(store.summary, L10n.text(.spareTitle))
        XCTAssertFalse(store.extensionIsOff)
        XCTAssertFalse(store.components.contains { $0.id == "frontend" })
        XCTAssertEqual(notifications.posted.map(\.reason), [L10n.text(.spareNotification)])
        XCTAssertEqual(notifications.posted.map(\.impact), [L10n.text(.spareBody)])

        // A reason that changes while it lasts is no news, and neither is a new start of the App.
        try pass(10, supervisor: "healthy", off)
        XCTAssertTrue(store.extensionIsOff)
        start()
        try pass(10, supervisor: "healthy", spare)
        XCTAssertEqual(notifications.posted.count, 1)
        notifications.onOpen?(notifications.posted[0].id)
        XCTAssertEqual(opened, 1)

        try pass(20, supervisor: "healthy", frontend: "healthy")
        XCTAssertNil(store.spare)
        XCTAssertEqual(store.menuBarHealth, .healthy)
        XCTAssertEqual(notifications.removed.last, notifications.posted[0].id)
        XCTAssertEqual(notifications.posted.count, 1)

        // The next time is news again.
        try pass(10, supervisor: "healthy", ["spareSince": "2027-02-02T03:04:05Z"])
        XCTAssertEqual(notifications.posted.count, 2)
    }

    /// The App may not have been running when CodexFold went back.
    func testAnOldNoticeIsTakenBackByTheNextStart() throws {
        try pass(10, supervisor: "healthy", spare)
        start()
        try pass(10, supervisor: "healthy", frontend: "healthy")
        XCTAssertEqual(notifications.removed.last, notifications.posted[0].id)
    }

    func testAnExtensionThatWasTurnedOffIsNamed() throws {
        try pass(10, supervisor: "healthy", off)
        XCTAssertTrue(store.extensionIsOff)
        XCTAssertEqual(notifications.posted.map(\.impact), [L10n.text(.spareExtensionOff)])
    }

    func testWhenNothingHelpsItIsToldOnce() throws {
        try pass(10, supervisor: "healthy", frontend: "healthy")
        try pass(900, supervisor: "recovering", ["detail": "mount: exit status 69"], frontend: "unavailable", daemon: "recovering")
        XCTAssertEqual(store.overallHealth, .failed)
        XCTAssertTrue(store.isBlocked)
        XCTAssertEqual(store.summary, L10n.text(.blockedTitle))
        XCTAssertEqual(notifications.posted.map(\.reason), [L10n.text(.blockedTitle)])
        XCTAssertEqual(notifications.posted.map(\.impact), [L10n.text(.blockedBody)])
        try pass(20, supervisor: "healthy", frontend: "healthy")
        XCTAssertEqual(store.overallHealth, .healthy)
        XCTAssertEqual(notifications.removed.count, 1)
        XCTAssertEqual(notifications.posted.count, 1)
    }
}
