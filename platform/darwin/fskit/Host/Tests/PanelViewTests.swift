import SwiftUI
import XCTest

@MainActor
final class PanelViewTests: XCTestCase {
    func testStripIsDrawnToScale() {
        // Nothing saved: the strip is flat and fills the whole width.
        XCTAssertEqual(FoldStrip.foldedWidth(100, 100, in: 500), 500)
        XCTAssertEqual(FoldStrip.pleats(0, open: 34), 0)
        // The flat part is what is on disk; the pleats take a quarter of what they hold.
        XCTAssertEqual(FoldStrip.foldedWidth(100, 32, in: 500), 160 + 10 * 34 / 4, accuracy: 0.001)
        // More saved means more pleats, and even a sliver gets one that fits its room.
        XCTAssertLessThan(FoldStrip.pleats(100, open: 34), FoldStrip.pleats(400, open: 34))
        XCTAssertEqual(FoldStrip.pleats(1, open: 34), 1)
        XCTAssertLessThanOrEqual(FoldStrip.foldedWidth(1000, 999, in: 500), 500)
        XCTAssertEqual(FoldStrip.foldedWidth(0, 0, in: 500), 500)
    }

    /// The menu bar colors the plain mark itself; every other state has its own badge and tint.
    func testEachStateHasItsOwnMenuBarImage() {
        let states: [ComponentHealth] = [.healthy, .unknown, .recovering, .failed]
        let images = states.map(FoldMark.statusImage(for:))
        XCTAssertEqual(images.map(\.isTemplate), [true, false, false, false])
        XCTAssertEqual(images[0].size, FoldMark.size)
        XCTAssertEqual(Set(images.compactMap(\.tiffRepresentation)).count, states.count)
    }

    func testMonthOfHistoryIsThinnedWithoutLosingItsEnds() {
        let start = Date(timeIntervalSince1970: 1_800_000_000)
        let samples = (0 ..< 43_200).map { i in
            StorageHistorySample(
                capturedAt: start.addingTimeInterval(Double(i) * 60), health: .healthy, managedSessions: nil,
                logicalBytes: Int64(i), physicalBytes: Int64(i / 2),
                readBytesPerSecond: i.isMultiple(of: 2) ? 100 : 300, writtenBytesPerSecond: nil
            )
        }
        let drawn = thinned(samples)
        XCTAssertEqual(drawn.count, 240)
        XCTAssertEqual(drawn.last?.capturedAt, samples.last?.capturedAt)
        XCTAssertEqual(drawn.last?.logicalBytes, 43_199)
        XCTAssertEqual(drawn, drawn.sorted { $0.capturedAt < $1.capturedAt })
        XCTAssertTrue(drawn.allSatisfy { $0.readBytesPerSecond == 200 && $0.writtenBytesPerSecond == nil })
        XCTAssertEqual(thinned(Array(samples.prefix(60))).count, 60)
        XCTAssertTrue(thinned([]).isEmpty)
    }

    /// A longer text wraps beside the two sizes and pushes the chart down.
    func testTimeUnderThePointerIsShort() {
        let date = Date(timeIntervalSince1970: 1_797_741_840), us = Locale(identifier: "en_US")
        XCTAssertFalse(historyTime(date, range: .month, locale: us).contains("2026"))
        XCTAssertTrue(historyTime(date, range: .week, locale: us).hasPrefix("Dec"))
        XCTAssertFalse(historyTime(date, range: .day, locale: us).contains("Dec"))
    }

    func testOnlyAnApprovalTheUserCanGiveBecomesARow() {
        let store = StatusStore(appGroupURL: nil, recordsHistory: false)
        XCTAssertNil(store.pendingApproval)
        store.reportHostNotice(L10n.text(.loginItemRequiresApproval))
        XCTAssertEqual(store.pendingApproval, .panelLoginItem)
        store.reportHostNotice(L10n.text(.incidentMonitorRequiresApproval))
        XCTAssertEqual(store.pendingApproval, .panelAlerts)
        store.reportHostNotice(L10n.text(.incidentMonitorUnavailable))
        XCTAssertNil(store.pendingApproval)
    }

    func testSizesReadAsNumbers() {
        XCTAssertFalse(byteText(0).contains("Zero"))
        XCTAssertTrue(byteText(0).contains("0"))
        XCTAssertEqual(byteText(-5), byteText(0))
    }
}
