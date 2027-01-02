import AppKit
import ServiceManagement
import SwiftUI

@MainActor
final class CodexFoldAppDelegate: NSObject, NSApplicationDelegate, NSWindowDelegate {
    private var statusItem: NSStatusItem?
    private var popover: NSPopover?
    private var dashboardController: NSWindowController?
    private var statusStore: StatusStore?
    private var incidentCoordinator: IncidentPresentationCoordinator?

    func applicationDidFinishLaunching(_ notification: Notification) {
        let appGroupURL = FileManager.default.containerURL(
            forSecurityApplicationGroupIdentifier: "group.vip.jstar.codexfold"
        )
        let runtimeRootURL = CodexFoldRuntimeLocation.rootURL(appGroupURL: appGroupURL)
        let residency = ResidencyConfigurator.live().inspect()
        let store = StatusStore(
            appGroupURL: runtimeRootURL,
            monitorDaemonStatus: true,
            alertsBeforeRuntimeObserved: residency.incidentMonitor.isEnabled
                || residency.launchAtLogin.isEnabled
        )
        statusStore = store
        store.onChange = { [weak self] in self?.updateStatusItem() }
        if let runtimeRootURL {
            let coordinator = IncidentPresentationCoordinator(appGroupURL: runtimeRootURL, statusStore: store, openDashboard: { [weak self] in self?.openDashboard() })
            incidentCoordinator = coordinator
            coordinator.start()
        }

        let statusItem = NSStatusBar.system.statusItem(withLength: NSStatusItem.variableLength)
        self.statusItem = statusItem
        if let button = statusItem.button {
            button.image = FoldMark.statusImage(for: .unknown)
            button.imagePosition = .imageOnly
            button.font = .monospacedDigitSystemFont(ofSize: 12, weight: .semibold)
            button.toolTip = L10n.text(.productName)
            button.target = self
            button.action = #selector(togglePopover(_:))
            button.sendAction(on: [.leftMouseUp, .rightMouseUp])
        }

        let popover = NSPopover()
        popover.behavior = .transient
        popover.animates = true
        popover.hasFullSizeContent = true
        let panel = NSHostingController(
            rootView: StatusPopoverView(
                store: store,
                openDashboard: { [weak self] in self?.openDashboard() },
                openLoginItems: { [weak self] in self?.openLoginItems() },
                exportDiagnostics: { [weak self] in self?.exportDiagnostics() },
                copyDiagnostics: { [weak self] in self?.copyDiagnostics() },
                revealStatusFiles: { [weak self] in self?.revealStatusFiles() },
                quit: { NSApplication.shared.terminate(nil) }
            )
        )
        // The panel is as tall as the rows it has to show.
        panel.sizingOptions = .preferredContentSize
        popover.contentViewController = panel
        self.popover = popover
        store.start()
        store.reportHostNotice(residency.userNotice)

#if DEBUG
        if ProcessInfo.processInfo.environment["CODEXFOLD_UI_SHOW_POPOVER_ON_LAUNCH"] == "1" {
            DispatchQueue.main.asyncAfter(deadline: .now() + 0.6) { [weak self] in
                guard let self, let button = self.statusItem?.button else { return }
                self.statusStore?.refresh()
                self.updateStatusItem()
                self.popover?.show(relativeTo: button.bounds, of: button, preferredEdge: .minY)
                NSApp.activate(ignoringOtherApps: true)
            }
        }
#endif
    }

    /// Opening the App again is the way in when macOS has no room for the menu bar item.
    func applicationShouldHandleReopen(_ sender: NSApplication, hasVisibleWindows: Bool) -> Bool {
        openDashboard()
        return false
    }

    func applicationWillTerminate(_ notification: Notification) {
        incidentCoordinator?.stop()
        statusStore?.stop()
    }

    func windowWillClose(_ notification: Notification) {
        if notification.object as AnyObject? === dashboardController?.window {
            dashboardController = nil
        }
    }

    func windowDidBecomeKey(_ notification: Notification) {
        refreshResidencyNotice()
    }

    /// The user may have allowed the login item in System Settings since the last look.
    private func refreshResidencyNotice() {
        guard let store = statusStore, store.hostNotice != L10n.text(.autoFoldSaveFailed) else { return }
        let notice = ResidencyConfigurator.live().inspect().userNotice
        if notice != store.hostNotice { store.reportHostNotice(notice) }
    }

    private func openLoginItems() {
        popover?.performClose(nil)
        SMAppService.openSystemSettingsLoginItems()
    }

    @objc private func togglePopover(_ sender: NSStatusBarButton) {
        guard let event = NSApp.currentEvent else { return }
        if event.type == .rightMouseUp {
            showContextMenu(from: sender)
            return
        }
        guard let popover else { return }
        if popover.isShown {
            popover.performClose(sender)
        } else {
            statusStore?.refresh()
            refreshResidencyNotice()
            popover.show(relativeTo: sender.bounds, of: sender, preferredEdge: .minY)
        }
    }

    @objc private func openDashboardAction() { openDashboard() }
    @objc private func checkStatusAction() { statusStore?.refresh() }
    @objc private func exportDiagnosticsAction() { exportDiagnostics() }
    @objc private func copyDiagnosticsAction() { copyDiagnostics() }
    @objc private func revealStatusFilesAction() { revealStatusFiles() }
    @objc private func quitAction() { NSApplication.shared.terminate(nil) }

    private func showContextMenu(from button: NSStatusBarButton) {
        let menu = NSMenu()
        menu.addItem(withTitle: L10n.text(.openDashboard), action: #selector(openDashboardAction), keyEquivalent: "")
        menu.addItem(.separator())
        menu.addItem(withTitle: L10n.text(.checkStatus), action: #selector(checkStatusAction), keyEquivalent: "")
        menu.addItem(withTitle: L10n.text(.exportDiagnostics), action: #selector(exportDiagnosticsAction), keyEquivalent: "")
        menu.addItem(withTitle: L10n.text(.copyDiagnostics), action: #selector(copyDiagnosticsAction), keyEquivalent: "")
        menu.addItem(withTitle: L10n.text(.revealStatusFiles), action: #selector(revealStatusFilesAction), keyEquivalent: "")
        menu.addItem(.separator())
        menu.addItem(withTitle: L10n.text(.quit), action: #selector(quitAction), keyEquivalent: "q")
        menu.items.forEach { $0.target = self }
        statusItem?.menu = menu
        button.performClick(nil)
        statusItem?.menu = nil
    }

    private func updateStatusItem() {
        guard let store = statusStore, let button = statusItem?.button else { return }
        button.image = FoldMark.statusImage(for: store.menuBarHealth)
        button.title = store.menuBarTitle
        button.imagePosition = button.title.isEmpty ? .imageOnly : .imageLeading
        button.toolTip = store.storageMetrics.map {
            "\(store.summary) · \(L10n.text(.spaceSaved)) \(ByteCountFormatter.string(fromByteCount: $0.savedBytes, countStyle: .file))"
        } ?? store.summary
        button.setAccessibilityLabel(L10n.text(.productName))
        button.setAccessibilityValue(button.toolTip ?? store.summary)
    }

    private func openDashboard() {
        popover?.performClose(nil)
        if let dashboardController {
            dashboardController.showWindow(nil)
            dashboardController.window?.makeKeyAndOrderFront(nil)
            NSApp.activate(ignoringOtherApps: true)
            return
        }
        guard let store = statusStore else { return }
        let window = NSWindow(
            contentRect: NSRect(x: 0, y: 0, width: 540, height: 584),
            styleMask: [.titled, .closable, .miniaturizable, .resizable, .fullSizeContentView],
            backing: .buffered,
            defer: false
        )
        window.title = L10n.text(.productName)
        window.titleVisibility = .hidden
        window.toolbarStyle = .unified
        window.isReleasedWhenClosed = false
        window.delegate = self
        let content = NSHostingController(
            rootView: DashboardView(
                store: store,
                openLoginItems: { [weak self] in self?.openLoginItems() },
                exportDiagnostics: { [weak self] in self?.exportDiagnostics() },
                copyDiagnostics: { [weak self] in self?.copyDiagnostics() },
                revealStatusFiles: { [weak self] in self?.revealStatusFiles() }
            )
        )
        content.sizingOptions = []
        content.sceneBridgingOptions = [.toolbars]
        window.contentViewController = content
        window.setContentSize(NSSize(width: 540, height: 584))
        window.contentMinSize = NSSize(width: 480, height: 420)
        window.center()
        let controller = NSWindowController(window: window)
        dashboardController = controller
        controller.showWindow(nil)
        NSApp.activate(ignoringOtherApps: true)
    }

    private func exportDiagnostics(incident: FrontendIncident? = nil) {
        guard let data = statusStore?.diagnosticPayload(incident: incident) else { return }
        let panel = NSSavePanel()
        panel.nameFieldStringValue = "codexfold-diagnostics-\(Self.filenameTimestamp.string(from: Date())).json"
        panel.allowedContentTypes = [.json]
        panel.canCreateDirectories = true
        panel.begin { response in
            guard response == .OK, let url = panel.url else { return }
            do {
                try data.write(to: url, options: [.atomic])
            } catch {
                let alert = NSAlert(error: error)
                alert.messageText = L10n.text(.diagnosticsSaveFailed)
                alert.runModal()
            }
        }
    }

    private func copyDiagnostics(incident: FrontendIncident? = nil) {
        guard let data = statusStore?.diagnosticPayload(incident: incident),
              let value = String(data: data, encoding: .utf8) else { return }
        let pasteboard = NSPasteboard.general
        pasteboard.clearContents()
        pasteboard.setString(value, forType: .string)
    }

    private func revealStatusFiles() {
        guard let directory = statusStore?.statusDirectoryURL else { return }
        NSWorkspace.shared.activateFileViewerSelecting([directory])
    }

    private static let filenameTimestamp: DateFormatter = {
        let formatter = DateFormatter()
        formatter.locale = Locale(identifier: "en_US_POSIX")
        formatter.dateFormat = "yyyyMMdd-HHmmss"
        return formatter
    }()
}
