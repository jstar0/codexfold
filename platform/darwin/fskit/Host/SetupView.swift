import SwiftUI

/// What has to be known before CodexFold can take over the session folders.
struct SetupState {
    enum Phase: Equatable { case ready, working, done, failed(Failure) }
    /// What the command said went wrong.
    struct Failure: Equatable {
        var problem: String, detail: String

        var text: String {
            switch problem {
            case "codex_open": L10n.text(.setupFailedCodexOpen)
            case "extension": L10n.text(.setupFailedExtension)
            case "service": L10n.text(.setupFailedService)
            case "folders": L10n.text(.setupFailedFolders)
            default: L10n.text(.setupFailedUnfinished)
            }
        }

        func isSettled(by state: SetupState) -> Bool {
            problem == "codex_open" && state.quitCodex == .done || problem == "extension" && state.allowExtension == .done
        }
    }
    /// A step only a person can do. It keeps its row once it is done, so nothing jumps around.
    /// Untold means that the system does not answer. That keeps nobody from going on.
    enum Step { case notNeeded, checking, untold, missing, done }

    var sessionBytes: Int64?
    var fileCount: Int?
    var countFailed = false
    var allowExtension: Step = .checking
    var quitCodex: Step = .checking
    /// The programs Codex still runs in, by the names a person knows.
    var codexIn: [String] = []
    var foldsAutomatically = true
    var turnsCodexCompressionOff = true
    /// False when it is off already or Codex's settings cannot be changed.
    var offersCodexCompression = true
    var compressionFailed = false
    var phase: Phase = .ready

    /// With auto fold off nothing would take over from Codex's compression, so it is left alone.
    var asksAboutCodexCompression: Bool { offersCodexCompression && foldsAutomatically }

    var changesCodexCompression: Bool { asksAboutCodexCompression && turnsCodexCompressionOff }

    /// The window grows shorter once nothing is left to set, so the last page has no empty room.
    static func height(_ phase: Phase) -> CGFloat { phase == .done ? 306 : 572 }

    var canStart: Bool {
        guard phase != .working, phase != .done else { return false }
        return [allowExtension, quitCodex].allSatisfy { [.notNeeded, .untold, .done].contains($0) }
    }
}

/// The first window a new person sees: their own sessions on the strip, what is still missing, two
/// choices, one button. It ends in the same place, with the news that they can go back to work.
struct SetupView<Strip: View>: View {
    @Binding var state: SetupState
    @ViewBuilder let strip: (SetupStrip.Print?) -> Strip
    let openSettings: () -> Void
    let start: () -> Void
    let close: () -> Void
    @State private var overflows = false

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            strip(print).frame(height: 156 + SetupStrip.drop).padding(.horizontal, 20).padding(.top, 8)
            if state.phase == .done { finished } else { beginning; footer }
        }.frame(width: 540).frame(maxHeight: .infinity, alignment: .top)
    }

    private var print: SetupStrip.Print? {
        guard let bytes = state.sessionBytes else { return state.countFailed ? .init(label: L10n.text(.setupCountFailed), amount: "", count: nil) : nil }
        guard bytes > 0 else { return .init(label: L10n.text(.setupSessions), amount: L10n.text(.setupNoSessions), count: nil) }
        return .init(label: L10n.text(.setupSessions), amount: byteText(bytes), count: state.fileCount.map { L10n.format(.setupFiles, $0.formatted()) })
    }

    private var beginning: some View {
        VStack(alignment: .leading, spacing: 0) {
            words(.setupTitle, .setupDetail, size: 22).padding(.horizontal, 30).padding(.top, 4)
            Form {
                if state.allowExtension != .notNeeded || state.quitCodex != .notNeeded {
                    Section {
                        if state.allowExtension != .notNeeded { extensionRow }
                        if state.quitCodex != .notNeeded { codexRow }
                    }
                }
                Section {
                    Toggle(isOn: $state.foldsAutomatically) { label(.autoFold, .setupAutoFoldDetail) }.toggleStyle(.switch).controlSize(.small)
                    if state.asksAboutCodexCompression {
                        Toggle(isOn: $state.turnsCodexCompressionOff) { label(.codexCompressionOff, .codexCompressionOffDetail) }.toggleStyle(.checkbox)
                    }
                }.disabled(state.phase == .working)
            }.formStyle(.grouped)
                // Everything fits at the usual text size. Only when it does not is there anything to scroll.
                .scrollDisabled(!overflows).scrollIndicators(overflows ? .automatic : .never)
                .onScrollGeometryChange(for: CGFloat.self) { $0.contentSize.height + $0.contentInsets.top + $0.contentInsets.bottom - $0.containerSize.height } action: { _, over in
                    overflows = over > 1
                }
        }
    }

    private var finished: some View {
        HStack(spacing: 16) {
            VStack(alignment: .leading, spacing: 6) {
                Text(L10n.text(.setupDoneTitle)).font(.system(size: 26, weight: .semibold))
                menuBarHint(state.compressionFailed ? .setupDoneDetailCompression : state.foldsAutomatically ? .setupDoneDetail : .setupDoneDetailOff)
            }.fixedSize(horizontal: false, vertical: true).accessibilityElement(children: .combine)
            Spacer(minLength: 0)
            Button(L10n.text(.setupClose), action: close).keyboardShortcut(.defaultAction).controlSize(.large)
        }.padding(.leading, 30).padding(.trailing, 20).padding(.top, 8)
    }

    /// Shows the menu bar item itself, because that is what the person has to look for.
    private func menuBarHint(_ key: L10nKey) -> some View {
        let parts = L10n.text(key).components(separatedBy: "%@")
        let mark = Text(Image(nsImage: FoldMark.statusImage(for: .healthy))).accessibilityLabel(L10n.text(.productName))
        return Text("\(parts[0])\(mark)\(parts.count > 1 ? parts[1] : "")").foregroundStyle(.secondary)
    }

    private var extensionRow: some View {
        LabeledContent {
            Group { if [.missing, .untold].contains(state.allowExtension) { Button(L10n.text(.setupOpenSettings), action: openSettings) } else { status(state.allowExtension, .setupExtensionDone, "") } }.frame(minHeight: 26)
        } label: { Text(L10n.text(.setupExtension)) }.help(L10n.text(.setupExtensionHelp))
    }

    private var codexRow: some View {
        LabeledContent { status(state.quitCodex, .setupCodexClosed, codexIsOpen) } label: { Text(L10n.text(.setupQuitCodex)) }
    }

    /// Whoever has quit the App may still have Codex in a terminal, so say where to look.
    private var codexIsOpen: String {
        state.codexIn.isEmpty ? L10n.text(.setupCodexIsOpen) : L10n.format(.setupCodexIsOpenIn, ListFormatter.localizedString(byJoining: state.codexIn))
    }

    @ViewBuilder private func status(_ step: SetupState.Step, _ done: L10nKey, _ missing: String) -> some View {
        switch step {
        case .done: Label(L10n.text(done), systemImage: "checkmark").labelStyle(.titleAndIcon).foregroundStyle(.secondary)
        case .missing: Text(missing).foregroundStyle(.secondary)
        case .checking: ProgressView().controlSize(.small)
        case .notNeeded, .untold: EmptyView()
        }
    }

    private var footer: some View {
        HStack(spacing: 12) {
            if case .failed(let failure) = state.phase {
                Label { Text(failure.text).fixedSize(horizontal: false, vertical: true) } icon: { Image(systemName: "exclamationmark.triangle.fill").foregroundStyle(.red) }.help(failure.detail)
            } else { Text(L10n.text(.setupBackup)).foregroundStyle(.secondary) }
            Spacer(minLength: 12)
            if state.phase == .working { ProgressView().controlSize(.small) }
            Button(L10n.text(state.phase == .working ? .setupWorking : .setupStart), action: start).keyboardShortcut(.defaultAction).disabled(!state.canStart)
        }.controlSize(.large).padding(.horizontal, 20).padding(.vertical, 18)
    }

    private func words(_ title: L10nKey, _ detail: L10nKey, size: CGFloat) -> some View {
        VStack(alignment: .leading, spacing: 5) {
            Text(L10n.text(title)).font(.system(size: size, weight: .semibold))
            Text(L10n.text(detail)).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
        }.accessibilityElement(children: .combine)
    }

    private func label(_ title: L10nKey, _ detail: L10nKey) -> some View {
        VStack(alignment: .leading, spacing: 2) {
            Text(L10n.text(title))
            Text(L10n.text(detail)).font(.callout).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
        }
    }
}

/// The page with everything it needs to be more than a picture.
struct SetupPage: View {
    @ObservedObject var model: SetupModel
    let resize: (CGFloat) -> Void
    let close: () -> Void

    var body: some View {
        SetupView(
            state: $model.state, strip: { LiveSetupStrip(text: $0, opening: !model.hasOpened) },
            openSettings: FileSystemExtension.openSettings, start: { Task { await model.start() } }, close: close
        ).onChange(of: model.state.phase) { before, phase in
            if SetupState.height(before) != SetupState.height(phase) { resize(SetupState.height(phase)) }
        }
    }
}
