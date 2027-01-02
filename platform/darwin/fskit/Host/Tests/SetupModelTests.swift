import XCTest

@MainActor
final class SetupModelTests: XCTestCase {
    /// Stands in for the command and for macOS.
    private final class Computer: @unchecked Sendable {
        var status = #"{"active":false,"supported":true,"codex":"open","codex_in":["ChatGPT","Ghostty"],"codex_compression":"unset","auto_fold":true}"#
        var count: String? = #"{"bytes":41200000000,"files":2846}"#
        var result: String? = #"{"active":true}"#
        var allowed: Bool? = false
        var asked: [[String]] = []
        var said: [String] = []

        func run(_ arguments: [String]) -> Data? {
            asked.append(arguments)
            switch arguments[1] {
            case "status": return Data(status.utf8)
            case "count": return count.map { Data($0.utf8) }
            default: return result.map { Data($0.utf8) }
            }
        }

        func close() { status = status.replacingOccurrences(of: #""open""#, with: #""closed""#) }
    }

    private func model(_ computer: Computer) -> SetupModel {
        SetupModel(run: { computer.run($0) }, extensionIsAllowed: { computer.allowed }, announce: { computer.said.append($0) })
    }

    func testStartsOnlyWhenBothStepsAreDone() async {
        let computer = Computer(), model = model(computer)
        XCTAssertFalse(model.state.canStart, "nothing is known yet")
        await model.look()
        XCTAssertEqual(model.state.allowExtension, .missing)
        XCTAssertEqual(model.state.quitCodex, .missing)
        XCTAssertEqual(model.state.codexIn, ["ChatGPT", "Ghostty"])
        XCTAssertTrue(computer.said.isEmpty, "the first look is no news")
        computer.allowed = true
        await model.look()
        XCTAssertFalse(model.state.canStart)
        computer.close()
        await model.look()
        XCTAssertTrue(model.state.canStart)
        XCTAssertEqual(computer.said.count, 2)
        // Whoever opens Codex again has to close it again.
        computer.status = computer.status.replacingOccurrences(of: #""closed""#, with: #""open""#)
        await model.look()
        XCTAssertFalse(model.state.canStart)
    }

    func testNotKnowingIsNotReady() async {
        let computer = Computer(), model = model(computer)
        computer.allowed = nil
        computer.status = computer.status.replacingOccurrences(of: #""open""#, with: #""unknown""#)
        await model.look()
        XCTAssertEqual(model.state.allowExtension, .checking)
        XCTAssertEqual(model.state.quitCodex, .checking)
        computer.allowed = true
        computer.status = "nonsense"
        await model.look()
        XCTAssertEqual(model.state.quitCodex, .checking)
        XCTAssertFalse(model.state.canStart)
    }

    /// Otherwise the window would wait for an answer that never comes.
    func testASystemThatDoesNotAnswerKeepsNobodyFromGoingOn() async {
        let computer = Computer()
        let model = SetupModel(run: { computer.run($0) }, extensionIsAllowed: { computer.allowed }, announce: { _ in }, patience: .milliseconds(50))
        computer.allowed = nil
        computer.close()
        await model.look()
        XCTAssertFalse(model.state.canStart)
        try? await Task.sleep(for: .milliseconds(60))
        await model.look()
        XCTAssertEqual(model.state.allowExtension, .untold)
        XCTAssertTrue(model.state.canStart)
        computer.allowed = false
        await model.look()
        XCTAssertEqual(model.state.allowExtension, .missing)
        XCTAssertFalse(model.state.canStart)
    }

    func testAFailedCountIsNotAnEmptyFolder() async {
        let computer = Computer(), model = model(computer)
        computer.count = nil
        await model.count()
        XCTAssertNil(model.state.sessionBytes)
        XCTAssertTrue(model.state.countFailed)
        computer.count = #"{"bytes":0,"files":0}"#
        await model.count()
        XCTAssertEqual(model.state.sessionBytes, 0)
        XCTAssertFalse(model.state.countFailed)
    }

    func testStartPassesOnWhatWasChosen() async {
        for (folds, off, said) in [(true, true, true), (true, false, false), (false, true, false)] {
            let computer = Computer(), model = model(computer)
            computer.allowed = true
            computer.close()
            await model.look()
            model.state.foldsAutomatically = folds
            model.state.turnsCodexCompressionOff = off
            await model.start()
            XCTAssertEqual(model.state.phase, .done)
            let start = computer.asked.last ?? []
            XCTAssertEqual(Array(start.prefix(3)), ["setup", "start", "--apply"])
            XCTAssertTrue(start.contains("--auto-fold=\(folds)"))
            XCTAssertEqual(start.contains("--codex-compression-off"), said)
        }
    }

    /// The choices belong to the person from the first look on.
    func testLaterLooksKeepTheChoices() async {
        let computer = Computer(), model = model(computer)
        computer.status = computer.status.replacingOccurrences(of: #""auto_fold":true"#, with: #""auto_fold":false"#).replacingOccurrences(of: "unset", with: "off")
        await model.look()
        XCTAssertFalse(model.state.foldsAutomatically)
        XCTAssertFalse(model.state.offersCodexCompression, "it is off already")
        model.state.foldsAutomatically = true
        await model.look()
        XCTAssertTrue(model.state.foldsAutomatically)
    }

    func testFailuresSayWhatIsTrue() async {
        for (answer, text, allowed, quit) in [
            (#"{"active":false,"problem":"codex_open","detail":"x"}"#, L10nKey.setupFailedCodexOpen, SetupState.Step.done, SetupState.Step.missing),
            (#"{"active":false,"problem":"extension","detail":"x"}"#, .setupFailedExtension, .missing, .done),
            (#"{"active":false,"problem":"service","detail":"x"}"#, .setupFailedService, .done, .done),
            (#"{"active":false,"problem":"folders","detail":"x"}"#, .setupFailedFolders, .done, .done),
            (#"{"active":false,"problem":"unfinished","detail":"x"}"#, .setupFailedUnfinished, .done, .done),
            (nil, .setupFailedUnfinished, .done, .done),
        ] as [(String?, L10nKey, SetupState.Step, SetupState.Step)] {
            let computer = Computer(), model = model(computer)
            computer.allowed = true
            computer.close()
            computer.result = answer
            await model.look()
            await model.start()
            guard case .failed(let failure) = model.state.phase else { return XCTFail("\(answer ?? "no answer") did not fail") }
            XCTAssertEqual(failure.text, L10n.text(text))
            XCTAssertEqual(computer.said, [failure.text])
            XCTAssertEqual(model.state.allowExtension, allowed)
            XCTAssertEqual(model.state.quitCodex, quit)
            // What the person has settled since then is not held against them, and it can be tried again.
            await model.look()
            XCTAssertTrue(model.state.canStart)
            XCTAssertEqual(model.state.phase == .ready, [.setupFailedCodexOpen, .setupFailedExtension].contains(text))
        }
    }

    func testCompressionThatStaysOnIsNoFailure() async {
        let computer = Computer(), model = model(computer)
        computer.allowed = true
        computer.close()
        computer.result = #"{"active":true,"compression_failed":true,"detail":"x"}"#
        await model.look()
        await model.start()
        XCTAssertEqual(model.state.phase, .done)
        XCTAssertTrue(model.state.compressionFailed)
    }

    func testIsNeededOnlyWhereItHelps() async {
        let computer = Computer(), model = model(computer)
        var needed = await model.isNeeded()
        XCTAssertTrue(needed)
        for other in [computer.status.replacingOccurrences(of: #""active":false"#, with: #""active":true"#), computer.status.replacingOccurrences(of: #""supported":true"#, with: #""supported":false"#), "nonsense"] {
            computer.status = other
            needed = await model.isNeeded()
            XCTAssertFalse(needed, other)
        }
    }

    /// The strip opens from the mark, ends flat and then costs nothing.
    func testStripComesToRest() {
        var motion = StripMotion(opening: true)
        XCTAssertEqual(motion.creases, SetupStrip.mark)
        motion.isWaiting = true
        motion.advance(1)
        XCTAssertEqual(motion.creases, SetupStrip.mark, "it stays folded while there is nothing to show")
        XCTAssertTrue(motion.isStill)
        motion.isWaiting = false
        XCTAssertEqual(motion.ink, 0)
        for _ in 0 ..< 240 { motion.advance(1 / 60) }
        XCTAssertTrue(motion.isStill)
        XCTAssertEqual(motion.ink, 1)
        XCTAssertTrue(motion.creases.allSatisfy { abs($0) < 0.001 })
        motion.pointer = 0.5
        for _ in 0 ..< 60 { motion.advance(1 / 60) }
        XCTAssertGreaterThan(motion.creases.max() ?? 0, 0.5)
        XCTAssertTrue(StripMotion(opening: false).isStill)
    }
}

@MainActor
final class CodexCompressionModelTests: XCTestCase {
    func testSwitchShowsWhatTheFileSays() async {
        var state = "unset", writable = true, breaks = false
        let model = CodexCompressionModel { arguments in
            if breaks { return arguments[1] == "status" ? Data(#"{"state":"\#(state)","changed":false,"writable":true}"#.utf8) : nil }
            let changed = arguments[1] != "status"
            if changed { state = arguments[1] }
            return Data(#"{"state":"\#(state)","changed":\#(changed),"writable":\#(writable)}"#.utf8)
        }
        XCTAssertNil(model.isOff, "no switch before the setting is known")
        await model.look()
        XCTAssertEqual(model.isOff, false)
        await model.turn(off: true)
        XCTAssertEqual(state, "off")
        XCTAssertEqual(model.isOff, true)
        XCTAssertEqual(model.note, L10n.text(.codexCompressionRestart))
        // Someone else changed the file, and then a change does not work: the switch goes back.
        state = "on"
        breaks = true
        await model.turn(off: true)
        XCTAssertEqual(model.isOff, false)
        XCTAssertEqual(model.note, L10n.text(.panelSaveFailed))
        breaks = false
        writable = false
        await model.look()
        XCTAssertNil(model.isOff)
    }
}
