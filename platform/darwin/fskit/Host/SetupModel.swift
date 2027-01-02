import AppKit
import FSKit
import ServiceManagement
import SwiftUI

/// The `codexfold` command inside the App. It knows and does everything; the App only shows it.
enum HelperCommand {
    static var url: URL? {
        let bundled = Bundle.main.bundleURL.appendingPathComponent("Contents/Helpers/codexfold")
        let installed = FileManager.default.homeDirectoryForCurrentUser.appendingPathComponent("Library/Application Support/CodexFold/codexfold")
        return [bundled, installed].first { FileManager.default.isExecutableFile(atPath: $0.path) }
    }

    /// What the command printed, or nil when it could not run. A failure is in what it printed.
    static func run(_ arguments: [String]) async -> Data? {
        guard let url else { return nil }
        return await withCheckedContinuation { answer in
            DispatchQueue.global(qos: .userInitiated).async {
                let process = Process(), output = Pipe()
                process.executableURL = url
                process.arguments = arguments
                process.standardInput = FileHandle.nullDevice
                process.standardOutput = output
                process.standardError = FileHandle.nullDevice
                do { try process.run() } catch { return answer.resume(returning: nil) }
                let data = output.fileHandleForReading.readDataToEndOfFile()
                process.waitUntilExit()
                answer.resume(returning: data)
            }
        }
    }
}

/// The file system extension inside this App, as macOS sees it.
enum FileSystemExtension {
    /// Nil when macOS does not say, for example because it has not noticed the App yet.
    static func isAllowed() async -> Bool? {
        guard let own = Bundle.main.bundleIdentifier.map({ $0 + ".module" }), let all = try? await FSClient.shared.installedExtensions else { return nil }
        return all.first { $0.bundleIdentifier == own }?.isEnabled
    }

    static func openSettings() {
        #if compiler(>=6.4)
        if #available(macOS 27.0, *), FSClient.shared.openFileSystemExtensionsSettings() { return }
        #endif
        SMAppService.openSystemSettingsLoginItems()
    }

    /// macOS loads the extension from where the App is, so the App has to be in a place where it stays.
    static var canStay: Bool {
        let folder = Bundle.main.bundleURL.deletingLastPathComponent().resolvingSymlinksInPath().path
        return ["/Applications", NSHomeDirectory() + "/Applications"].contains { folder == $0 || folder.hasPrefix($0 + "/") }
    }
}

/// Fills the first window with what is true and does what its button says.
@MainActor
final class SetupModel: ObservableObject {
    @Published var state = SetupState()
    /// The strip opens once. Whoever comes back to the window has seen it.
    private(set) var hasOpened = false

    private let run: ([String]) async -> Data?
    private let extensionIsAllowed: () async -> Bool?
    private let announce: (String) -> Void
    /// How long macOS may take to notice the App, and since when it has not answered.
    private let patience: Duration
    private var silentSince: ContinuousClock.Instant?
    private var watch: Task<Void, Never>?
    private var hasSettings = false

    init(
        run: @escaping ([String]) async -> Data? = HelperCommand.run,
        extensionIsAllowed: @escaping () async -> Bool? = FileSystemExtension.isAllowed,
        announce: @escaping (String) -> Void = { AccessibilityNotification.Announcement($0).post() },
        patience: Duration = .seconds(10)
    ) {
        self.patience = patience
        self.run = run
        self.extensionIsAllowed = extensionIsAllowed
        self.announce = announce
    }

    private struct Status: Decodable { var active, supported, auto_fold: Bool, codex, codex_compression: String, codex_in: [String]? }
    private struct Count: Decodable { var bytes: Int64, files: Int }
    private struct Result: Decodable { var active: Bool, problem, detail: String?, compression_failed: Bool? }

    private func ask<Answer: Decodable>(_ arguments: String...) async -> Answer? {
        await run(["setup"] + arguments + ["--json"]).flatMap { try? JSONDecoder().decode(Answer.self, from: $0) }
    }

    /// False as well when nobody can tell: then the window could not set anything up either.
    func isNeeded() async -> Bool {
        let status: Status? = await ask("status")
        return status.map { $0.supported && !$0.active } ?? false
    }

    /// Counts once, then keeps looking whether the person did their part, until the window is closed.
    func begin() {
        guard watch == nil else { return }
        if state.sessionBytes == nil { Task { await count() } }
        watch = Task { [weak self] in
            while !Task.isCancelled {
                await self?.look()
                try? await Task.sleep(for: .seconds(1.5))
            }
        }
    }

    func end() {
        watch?.cancel()
        watch = nil
        hasOpened = true
        // The next time is a new start, with the numbers and choices of this one.
        if case .failed = state.phase { state.phase = .ready }
    }

    func count() async {
        let count: Count? = await ask("count")
        state.countFailed = count == nil
        state.fileCount = count?.files
        state.sessionBytes = count?.bytes
    }

    func look() async {
        guard state.phase != .working, state.phase != .done else { return }
        async let allowed = extensionIsAllowed()
        let status: Status? = await ask("status")
        let isAllowed = await allowed
        // Setting up may have begun in the meantime.
        guard state.phase != .working, state.phase != .done else { return }
        if isAllowed != nil { silentSince = nil } else if silentSince == nil { silentSince = .now }
        let untold = silentSince.map { .now - $0 >= patience } ?? false
        move(\.allowExtension, to: isAllowed.map { $0 ? .done : .missing } ?? (untold ? .untold : .checking), .setupExtension, .setupExtensionDone)
        guard let status else { state.quitCodex = .checking; return }
        state.codexIn = status.codex_in ?? []
        move(\.quitCodex, to: ["open": .missing, "closed": .done][status.codex] ?? .checking, .setupQuitCodex, .setupCodexClosed)
        if !hasSettings {
            hasSettings = true
            state.foldsAutomatically = status.auto_fold
            state.offersCodexCompression = ["on", "unset"].contains(status.codex_compression)
        }
        // It is of no use any more once what it asked for is done.
        if case .failed(let failure) = state.phase, failure.isSettled(by: state) { state.phase = .ready }
    }

    /// Says aloud what the person just got done in another window, and only that.
    private func move(_ step: WritableKeyPath<SetupState, SetupState.Step>, to next: SetupState.Step, _ name: L10nKey, _ done: L10nKey) {
        guard state[keyPath: step] != next else { return }
        if state[keyPath: step] == .missing, next == .done { announce("\(L10n.text(name)), \(L10n.text(done))") }
        state[keyPath: step] = next
    }

    func start() async {
        await look()
        guard state.canStart else { return }
        state.phase = .working
        var arguments = ["setup", "start", "--apply", "--json", "--fskit-app", Bundle.main.bundlePath, "--auto-fold=\(state.foldsAutomatically)"]
        if state.changesCodexCompression { arguments.append("--codex-compression-off") }
        let result = await run(arguments).flatMap { try? JSONDecoder().decode(Result.self, from: $0) }
        if let result, result.active {
            state.compressionFailed = result.compression_failed ?? false
            state.phase = .done
            announce(L10n.text(.setupDoneTitle))
            return
        }
        // Without an answer nobody knows how far it came, so say the careful thing.
        let failure = SetupState.Failure(problem: result?.problem ?? "unfinished", detail: result?.detail ?? "")
        switch failure.problem {
        case "codex_open": state.quitCodex = .missing
        case "extension": state.allowExtension = .missing
        default: break
        }
        state.phase = .failed(failure)
        announce(failure.text)
    }
}
