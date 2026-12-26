import SwiftUI

/// Codex's own compression of old sessions, which works against folding. Codex keeps the setting,
/// so what the switch shows is read again whenever the window comes to the front.
@MainActor
final class CodexCompressionModel: ObservableObject {
    /// Nil hides the switch: the setting cannot be read, or nobody may change it.
    @Published private(set) var isOff: Bool?
    @Published private(set) var note: String?

    private let run: ([String]) async -> Data?
    private var isChanging = false

    init(run: @escaping ([String]) async -> Data? = HelperCommand.run) { self.run = run }

    private struct Answer: Decodable { var state: String, changed, writable: Bool }

    private func ask(_ what: String) async -> Answer? {
        await run(["codex-compression", what, "--json"]).flatMap { try? JSONDecoder().decode(Answer.self, from: $0) }
    }

    func look() async {
        guard !isChanging else { return }
        let answer = await ask("status")
        guard !isChanging else { return }
        isOff = answer.flatMap { $0.writable ? $0.state == "off" : nil }
    }

    func turn(off: Bool) async {
        guard !isChanging, isOff != nil else { return }
        isChanging = true
        isOff = off
        let answer = await ask(off ? "off" : "on")
        isChanging = false
        note = answer.map { $0.changed ? L10n.text(.codexCompressionRestart) : nil } ?? L10n.text(.panelSaveFailed)
        await look()
    }
}
