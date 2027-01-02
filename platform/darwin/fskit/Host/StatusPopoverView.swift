import SwiftUI

/// The menu bar popover.
/// - Every state is one line. The full explanation is the tooltip here and plain text in the main window.
/// - A state the user can act on has its button on the same line; one they cannot act on is not shown.
/// - Colour appears only when something needs attention.
struct StatusPopoverView: View {
    @ObservedObject var store: StatusStore
    let openDashboard: () -> Void
    let openLoginItems: () -> Void
    let exportDiagnostics: () -> Void
    let copyDiagnostics: () -> Void
    let revealStatusFiles: () -> Void
    let quit: () -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            if store.isRuntimeUnconnected {
                Text(L10n.text(.unconnectedTitle)).font(.system(size: 13, weight: .medium)).padding(16).help(L10n.text(.unconnectedDetail))
            } else {
                if let m = store.storageMetrics { if m.logicalBytes > 0 { storage(m) } else { nothing } } else { quiet(L10n.text(.noComponents)).padding(16) }
                Divider().padding(.horizontal, 16).padding(.bottom, 5)
                if store.overallHealth == .recovering || store.overallHealth == .failed { trouble } else if store.spare != nil { spare }
                if store.overallHealth == .unknown, store.storageMetrics != nil { row(L10n.text(.components)) { quiet(L10n.text(.statusUnknown)) }.help(store.summary) }
                autoFold
                if let approval = store.pendingApproval { row(L10n.text(approval)) { action(.panelAllow, openLoginItems) }.help(store.hostNotice ?? "") }
            }
            footer
        }
        .lineLimit(1)
        .frame(width: 280)
        .background(Color(nsColor: .windowBackgroundColor).ignoresSafeArea())
    }

    private func quiet(_ s: String) -> some View { Text(s).font(.system(size: 12)).foregroundStyle(.secondary).monospacedDigit() }

    private func row(_ label: String, @ViewBuilder trailing: () -> some View) -> some View {
        HStack(spacing: 8) { Text(label).font(.system(size: 13)); Spacer(minLength: 8); trailing() }.padding(.horizontal, 16).frame(height: 30)
    }

    private func action(_ key: L10nKey, _ run: @escaping () -> Void) -> some View { Button(L10n.text(key), action: run).controlSize(.small) }

    private func storage(_ m: StorageMetrics) -> some View {
        VStack(alignment: .leading, spacing: 0) {
            Text(L10n.text(.spaceSaved)).font(.system(size: 12)).foregroundStyle(.secondary)
            Text(byteText(m.savedBytes)).font(.system(size: 28, weight: .semibold)).monospacedDigit().tracking(-0.4).padding(.top, 1)
            FoldGauge(metrics: m, height: 12, depth: 3, corner: 3.5, open: 18, unfold: 0).padding(.top, 10).accessibilityHidden(true)
            quiet(L10n.format(.panelUsage, byteText(m.logicalBytes), byteText(m.physicalBytes))).padding(.top, 6)
        }.padding(.horizontal, 16).padding(.top, 14).padding(.bottom, 13).accessibilityElement(children: .combine)
    }

    /// Zero of zero says nothing. When it will be more does.
    private var nothing: some View {
        VStack(alignment: .leading, spacing: 4) {
            Text(L10n.text(.nothingFolded)).font(.system(size: 13, weight: .medium))
            if let when = store.whenFoldingBegins { quiet(when).lineLimit(3).fixedSize(horizontal: false, vertical: true) }
        }.padding(16).accessibilityElement(children: .combine)
    }

    private var trouble: some View {
        let failed = store.overallHealth == .failed
        return state(failed ? .failed : .recovering, failed ? store.isBlocked ? .blockedTitle : .statusAttention : .statusRecovering, review: failed).help(store.summary)
    }

    /// It works, and it is still said for as long as it lasts: the extension is how it should be.
    private var spare: some View { state(.spare, .spareTitle, review: true).help(L10n.text(store.extensionIsOff ? .spareExtensionOff : .spareBody)) }

    private func state(_ mark: StateMark, _ text: L10nKey, review: Bool) -> some View {
        HStack(spacing: 7) {
            Image(systemName: mark.symbol).font(.system(size: 12, weight: .semibold)).foregroundStyle(mark.color).accessibilityHidden(true)
            Text(L10n.text(text)).font(.system(size: 13, weight: .medium))
            Spacer(minLength: 8)
            if review { action(.panelReview, openDashboard) }
        }.padding(.horizontal, 16).frame(height: 30)
    }

    private var autoFold: some View {
        row(L10n.text(.autoFold)) {
            if store.foldNeedsReview { action(.panelReview, openDashboard) } else if let foldState = store.foldState { quiet(foldState) }
            Toggle("", isOn: Binding(get: { store.enrollmentSettings.enabled }, set: { store.setEnrollmentEnabled($0) })).labelsHidden().toggleStyle(.switch).controlSize(.mini).accessibilityLabel(L10n.text(.autoFold))
        }.help(store.enrollmentProgress.caption(now: Date()))
    }

    private var footer: some View {
        HStack(spacing: 0) {
            Button(L10n.text(.openDashboard), action: openDashboard).buttonStyle(QuietButton())
            Spacer()
            Menu {
                Button(L10n.text(.checkStatus), action: store.refresh)
                Divider()
                Button(L10n.text(.exportDiagnostics), action: exportDiagnostics)
                Button(L10n.text(.copyDiagnostics), action: copyDiagnostics)
                Button(L10n.text(.revealStatusFiles), action: revealStatusFiles)
                Divider()
                Button(L10n.text(.quit), action: quit)
            } label: { Image(systemName: "ellipsis").foregroundStyle(.secondary) }.menuStyle(.borderlessButton).menuIndicator(.hidden).fixedSize().padding(.trailing, 8).accessibilityLabel(L10n.text(.technicalDetails))
        }.padding(.horizontal, 8).frame(height: 30).padding(.bottom, 8)
    }
}

/// The sign and color in front of a state that is not as it should be.
enum StateMark {
    case recovering, spare, failed
    var symbol: String { self == .recovering ? "arrow.triangle.2.circlepath" : "exclamationmark.triangle.fill" }
    var color: Color { self == .failed ? .red : .orange }
}

extension StatusStore {
    /// What the menu bar shows. The spare way is not how it should be, so it has a mark as well.
    var menuBarHealth: ComponentHealth { spare != nil && overallHealth == .healthy ? .recovering : overallHealth }

    /// Nothing when it does not begin by itself, or only for sessions a person archives.
    var whenFoldingBegins: String? {
        guard enrollmentSettings.enabled, !enrollmentSettings.archivedOnly else { return nil }
        return L10n.format(.nothingFoldedDetail, enrollmentSettings.idleFor.title)
    }

    /// The one host notice the user can settle, with one click in System Settings.
    var pendingApproval: L10nKey? {
        switch hostNotice {
        case L10n.text(.loginItemRequiresApproval)?: return .panelLoginItem
        case L10n.text(.incidentMonitorRequiresApproval)?: return .panelAlerts
        default: return nil
        }
    }

    /// Folding has stopped for something that will not clear by itself.
    var foldNeedsReview: Bool {
        let p = enrollmentProgress
        return p.errorKind == "configuration" || (!p.lastError.isEmpty && p.errorKind == "storage")
    }

    /// Nothing to say while off or idle; the switch already shows that.
    var foldState: String? {
        if hostNotice == L10n.text(.autoFoldSaveFailed) { return L10n.text(.panelSaveFailed) }
        let p = enrollmentProgress
        if !p.lastError.isEmpty { return L10n.text(p.errorKind == "budget" ? .panelWaitingSpace : .panelRetryLater) }
        guard p.isWorking else { return nil }
        return p.waitingKnown && p.waitingCount > 0 ? L10n.format(.panelFoldingLeft, p.waitingCount) : L10n.text(.autoFoldFolding)
    }
}

private struct QuietButton: ButtonStyle {
    @State private var hover = false
    func makeBody(configuration: Configuration) -> some View {
        configuration.label.font(.system(size: 13)).padding(.horizontal, 8).padding(.vertical, 5)
            .background(RoundedRectangle(cornerRadius: 6, style: .continuous).fill(Color.primary.opacity(configuration.isPressed ? 0.12 : hover ? 0.07 : 0)))
            .contentShape(Rectangle()).onHover { hover = $0 }
    }
}
