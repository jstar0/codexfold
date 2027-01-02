import Charts
import SwiftUI

/// The main window. "Overview" is what a person changes or checks; "History" is what they look up.
struct DashboardView: View {
    enum Page: Hashable { case overview, records }

    @ObservedObject var store: StatusStore
    let openLoginItems: () -> Void
    let exportDiagnostics: () -> Void
    let copyDiagnostics: () -> Void
    let revealStatusFiles: () -> Void
    @State var page: Page = .overview
    @State var range: HistoryRange = .day
    @State var hovered: Date?
    @State var showsParts = false
    @StateObject var compression = CodexCompressionModel()

    var body: some View {
        VStack(spacing: 0) {
            if page == .overview, let m = store.storageMetrics, !m.nothingFolded { FoldHero(metrics: m).padding(.horizontal, 20).padding(.top, 20).padding(.bottom, 2) }
            // One range for the whole page, so it sits above everything it changes.
            if page == .records {
                Picker("", selection: $range) { ForEach(HistoryRange.allCases) { Text($0.title).tag($0) } }
                    .pickerStyle(.segmented).labelsHidden().padding(.horizontal, 20).padding(.top, 16)
            }
            Form { if page == .overview { overview } else { records } }.formStyle(.grouped)
        }
            .task { await compression.look() }
            .onReceive(NotificationCenter.default.publisher(for: NSWindow.didBecomeKeyNotification)) { _ in Task { await compression.look() } }
            .toolbar {
                ToolbarItem(placement: .principal) {
                    Picker("", selection: $page) {
                        Text(L10n.text(.pageOverview)).tag(Page.overview)
                        Text(L10n.text(.pageRecords)).tag(Page.records)
                    }.pickerStyle(.segmented).labelsHidden().fixedSize()
                }
                ToolbarItem(placement: .primaryAction) {
                    Menu {
                        Button(L10n.text(.checkStatus), action: store.refresh)
                        Divider()
                        Button(L10n.text(.exportDiagnostics), action: exportDiagnostics)
                        Button(L10n.text(.copyDiagnostics), action: copyDiagnostics)
                        Button(L10n.text(.revealStatusFiles), action: revealStatusFiles)
                    } label: { Image(systemName: "ellipsis") }.menuIndicator(.hidden).accessibilityLabel(L10n.text(.technicalDetails))
                }
            }
    }

    // MARK: Overview

    @ViewBuilder private var overview: some View {
        if store.overallHealth == .recovering || store.overallHealth == .failed { Section { trouble } } else if store.spare != nil { Section { spare } }
        if store.storageMetrics?.nothingFolded == true {
            Section {
                VStack(alignment: .leading, spacing: 4) {
                    Text(L10n.text(.nothingFolded)).fontWeight(.medium)
                    if let when = store.whenFoldingBegins { detail(when) }
                }.padding(.vertical, 4)
            }
        } else if store.storageMetrics == nil {
            Section {
                VStack(alignment: .leading, spacing: 4) {
                    Text(L10n.text(.unconnectedTitle)).fontWeight(.medium)
                    detail(L10n.text(.unconnectedDetail))
                }.padding(.vertical, 4)
            }
        }
        Section {
            LabeledContent(L10n.text(.autoFold)) {
                HStack(spacing: 8) {
                    if let state = store.foldState, !store.foldNeedsReview { Text(state).foregroundStyle(.secondary) }
                    Toggle("", isOn: bind(\.enabled, store.setEnrollmentEnabled)).labelsHidden().toggleStyle(.switch).controlSize(.small).accessibilityLabel(L10n.text(.autoFold))
                }
            }.help(L10n.text(.autoFoldDetail))
            if let folded { LabeledContent(L10n.text(.foldedSessions), value: folded) }
            choice(.autoFoldScope, bind(\.archivedOnly, store.setEnrollmentArchivedOnly)) {
                Text(L10n.text(.autoFoldScopeArchived)).tag(true)
                Text(L10n.text(.autoFoldScopeArchivedAndIdle)).tag(false)
            }
            choice(.autoFoldIdleFor, bind(\.idleFor, store.setEnrollmentIdleFor)) { ForEach(EnrollmentIdleDuration.allCases) { Text($0.title).tag($0) } }
            choice(.autoFoldCheckInterval, bind(\.interval, store.setEnrollmentInterval)) { ForEach(EnrollmentCheckInterval.allCases) { Text($0.title).tag($0) } }
            choice(.autoFoldBatch, bind(\.batchSize, store.setEnrollmentBatchSize)) { ForEach(EnrollmentBatchSize.allCases) { Text($0.title).tag($0) } }
            if let isOff = compression.isOff {
                Toggle(isOn: Binding(get: { isOff }, set: { off in Task { await compression.turn(off: off) } })) {
                    Text(L10n.text(.codexCompressionOff))
                    if let note = compression.note { Text(note) }
                }.toggleStyle(.switch).controlSize(.small).help(L10n.text(.codexCompressionOffDetail))
            }
        } footer: {
            if let foldProblem { detail(foldProblem) }
        }
        if !parts.isEmpty, !store.isRuntimeUnconnected {
            Section {
                let open = showsParts || store.overallHealth != .healthy
                Button { showsParts.toggle() } label: {
                    LabeledContent(L10n.text(.components)) {
                        HStack(spacing: 6) {
                            Text(status)
                            if store.overallHealth == .healthy { Image(systemName: "chevron.right").font(.system(size: 10, weight: .semibold)).rotationEffect(.degrees(open ? 90 : 0)).accessibilityHidden(true) }
                        }.foregroundStyle(.secondary)
                    }.contentShape(Rectangle())
                }.buttonStyle(.plain).accessibilityValue(status)
                if open {
                    ForEach(parts) { part in
                        LabeledContent(componentDisplayName(part.id)) { Text(status(of: part)).foregroundStyle(part.health == .healthy ? Color.secondary : .primary) }.padding(.leading, 12).help(componentTechnicalStatus(part))
                    }
                }
            }
        }
        if let notice = store.hostNotice, notice != L10n.text(.autoFoldSaveFailed) {
            Section {
                if let approval = store.pendingApproval {
                    LabeledContent(L10n.text(approval)) { Button(L10n.text(.panelAllow), action: openLoginItems) }
                } else { detail(notice) }
            } footer: {
                if store.pendingApproval != nil { detail(notice) }
            }
        }
    }

    private func detail(_ s: String) -> some View {
        Text(s).font(.callout).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true).frame(maxWidth: .infinity, alignment: .leading)
    }

    private func title(_ mark: StateMark, _ text: String) -> some View {
        HStack(spacing: 8) {
            Image(systemName: mark.symbol).foregroundStyle(mark.color).accessibilityHidden(true)
            Text(text).fontWeight(.medium)
        }
    }

    /// A state with the one thing to do about it: turn the extension on, or send the reason.
    private func state(_ mark: StateMark, _ text: L10nKey, _ lines: [L10nKey]) -> some View {
        VStack(alignment: .leading, spacing: 6) {
            HStack {
                title(mark, L10n.text(text))
                Spacer()
                if store.extensionIsOff { Button(L10n.text(.openSettings), action: openLoginItems) } else { Button(L10n.text(.exportDiagnostics), action: exportDiagnostics) }
            }
            ForEach(lines, id: \.self) { detail(L10n.text($0)) }
        }.padding(.vertical, 4)
    }

    private var status: String {
        if store.isBlocked { return L10n.text(.blockedTitle) }
        return store.overallHealth == .healthy && store.spare != nil ? L10n.text(.spareTitle) : healthText(store.overallHealth)
    }

    /// Nothing that is being repaired needs attention, and nobody can do anything about one part.
    private func status(of part: ComponentStatus) -> String {
        guard part.health == .failed else { return healthText(part.health) }
        return store.isBlocked ? L10n.text(.blockedPart) : healthText(store.overallHealth == .failed ? .failed : .recovering)
    }

    private var spare: some View { state(.spare, .spareTitle, store.extensionIsOff ? [.spareExtensionOff] : [.spareBody, .spareDetail]) }
    private var blocked: some View { state(.failed, .blockedTitle, store.extensionIsOff ? [.blockedExtensionOff] : [.blockedBody, .blockedDetail]) }

    @ViewBuilder private var trouble: some View { if store.isBlocked { blocked } else { failure } }

    private var failure: some View {
        let failed = store.overallHealth == .failed
        let part = parts.filter { $0.health == store.overallHealth }.first
        let incident = store.currentIncident
        let advice = incident?.recommendations.first ?? part?.recommendations.first
        let why = [incident?.reason ?? part?.reason, incident?.impact ?? part?.impact].compactMap { $0 }.joined(separator: "\n\n")
        return VStack(alignment: .leading, spacing: 6) {
            title(failed ? .failed : .recovering, store.summary)
            if let advice { detail(advice) }
            if !why.isEmpty { DisclosureGroup(L10n.text(.technicalDetails)) { detail(why).textSelection(.enabled).padding(.top, 4) }.font(.callout).foregroundStyle(.secondary) }
        }.padding(.vertical, 4)
    }

    private var parts: [ComponentStatus] { store.components.filter { !["activity", "storage", "store"].contains($0.id.lowercased()) } }

    private var folded: String? {
        let p = store.enrollmentProgress
        let count = p.managedCount > 0 ? p.managedCount : store.storageMetrics?.managedSessions ?? 0
        guard count > 0 else { return nil }
        return count.formatted()
    }

    /// The full explanation the menu bar panel leaves out. Empty while folding is fine.
    private var foldProblem: String? {
        if store.hostNotice == L10n.text(.autoFoldSaveFailed) { return L10n.text(.autoFoldSaveFailed) }
        let p = store.enrollmentProgress
        if p.errorKind == "configuration" { return L10n.text(.autoFoldConfigurationError) }
        guard !p.lastError.isEmpty else { return nil }
        return L10n.text(p.errorKind == "budget" ? .autoFoldWaitingSpace : p.errorKind == "storage" ? .autoFoldStorageNeedsReview : .autoFoldRetry)
    }

    private func bind<V>(_ path: KeyPath<EnrollmentSettings, V>, _ set: @escaping (V) -> Void) -> Binding<V> { Binding(get: { store.enrollmentSettings[keyPath: path] }, set: set) }

    private func choice<V: Hashable>(_ title: L10nKey, _ value: Binding<V>, @ViewBuilder options: () -> some View) -> some View {
        Picker(L10n.text(title), selection: value, content: options).pickerStyle(.menu)
    }

    // MARK: History

    @ViewBuilder private var records: some View {
        let samples = thinned(filteredStorageSamples(store.storageHistory, range: range, now: Date()))
        let shown = hovered.flatMap { t in samples.min { abs($0.capturedAt.timeIntervalSince(t)) < abs($1.capturedAt.timeIntervalSince(t)) } }
        let rates = samples.filter { $0.readBytesPerSecond != nil || $0.writtenBytesPerSecond != nil }
        Section(L10n.text(.storageHistory)) {
            if let last = shown ?? samples.last {
                VStack(alignment: .leading, spacing: 12) {
                    HStack(spacing: 18) {
                        key(FoldColor.original, .originalNow, byteText(last.logicalBytes))
                        key(FoldColor.disk, .onDiskNow, byteText(last.physicalBytes))
                        Spacer(); time(shown)
                    }
                    Chart(samples) { s in
                        AreaMark(x: .value("Time", s.capturedAt), y: .value("Size", Double(s.logicalBytes)), series: .value("Series", "original"), stacking: .unstacked).foregroundStyle(FoldColor.original)
                        AreaMark(x: .value("Time", s.capturedAt), y: .value("Size", Double(s.physicalBytes)), series: .value("Series", "disk"), stacking: .unstacked).foregroundStyle(FoldColor.disk)
                        if let shown, shown.id == s.id { RuleMark(x: .value("Time", s.capturedAt)).foregroundStyle(Color.primary.opacity(0.5)).lineStyle(StrokeStyle(lineWidth: 1)) }
                    }
                    .chartYScale(domain: 0...max(1, Double(samples.map(\.logicalBytes).max() ?? 1) * 1.1))
                    .modifier(QuietAxes(label: { byteText(Int64($0)) }, hovered: $hovered)).frame(height: 112)
                }.padding(.vertical, 4)
            } else { detail(L10n.text(.noStorageHistory)) }
        }
        Section(L10n.text(.ioActivity)) {
            if let last = shown ?? rates.last {
                VStack(alignment: .leading, spacing: 12) {
                    HStack(spacing: 18) {
                        key(readColor, .readRate, rateText(shown == nil ? store.currentActivity?.readBytesPerSecond ?? last.readBytesPerSecond : last.readBytesPerSecond))
                        key(writeColor, .writeRate, rateText(shown == nil ? store.currentActivity?.writtenBytesPerSecond ?? last.writtenBytesPerSecond : last.writtenBytesPerSecond))
                        Spacer(); time(shown)
                    }
                    Chart(rates) { s in
                        if let v = s.readBytesPerSecond { LineMark(x: .value("Time", s.capturedAt), y: .value("Rate", v), series: .value("Series", "read")).foregroundStyle(readColor) }
                        if let v = s.writtenBytesPerSecond { LineMark(x: .value("Time", s.capturedAt), y: .value("Rate", v), series: .value("Series", "write")).foregroundStyle(writeColor) }
                        if let shown, shown.id == s.id { RuleMark(x: .value("Time", s.capturedAt)).foregroundStyle(Color.primary.opacity(0.5)).lineStyle(StrokeStyle(lineWidth: 1)) }
                    }
                    .chartYScale(domain: 0...max(1024, (rates.flatMap { [$0.readBytesPerSecond ?? 0, $0.writtenBytesPerSecond ?? 0] }.max() ?? 0) * 1.15))
                    .modifier(QuietAxes(label: { rateText($0) }, hovered: $hovered)).frame(height: 84)
                }.padding(.vertical, 4)
            } else { detail(L10n.text(.noActivityHistory)) }
        }
        Section {
            let cutoff = Date().addingTimeInterval(-range.interval)
            let list = store.incidentHistory.filter { ($0.recoveredAt ?? Date()) >= cutoff }.prefix(8)
            if list.isEmpty { LabeledContent(L10n.text(.recentIncidents), value: L10n.text(.none)) } else {
                Text(L10n.text(.recentIncidents))
                ForEach(Array(list)) { i in
                    LabeledContent(i.since.formatted(date: .abbreviated, time: .shortened)) {
                        if i.recoveredAt == nil { Label(L10n.text(.incidentOngoing), systemImage: "exclamationmark.triangle.fill").foregroundStyle(.red) } else { Text(formattedDuration(i.duration(relativeTo: Date()))) }
                    }
                }
            }
        }
    }

    private func key(_ color: Color, _ title: L10nKey, _ value: String) -> some View {
        HStack(spacing: 6) {
            RoundedRectangle(cornerRadius: 2).fill(color).frame(width: 9, height: 9).accessibilityHidden(true)
            Text(L10n.text(title)).foregroundStyle(.secondary); Text(value).monospacedDigit()
        }.accessibilityElement(children: .combine)
    }

    @ViewBuilder private func time(_ s: StorageHistorySample?) -> some View {
        if let s { Text(historyTime(s.capturedAt, range: range)).foregroundStyle(.secondary).monospacedDigit().lineLimit(1).fixedSize() }
    }
}

private struct QuietAxes: ViewModifier {
    let label: (Double) -> String
    @Binding var hovered: Date?
    func body(content: Content) -> some View {
        content
            .chartYAxis { AxisMarks(position: .trailing, values: .automatic(desiredCount: 3)) { v in AxisGridLine().foregroundStyle(Color.primary.opacity(0.08)); AxisValueLabel { if let n = v.as(Double.self), n > 0 { Text(label(n)).monospacedDigit() } } } }
            .chartXAxis { AxisMarks(values: .automatic(desiredCount: 4)) { _ in AxisValueLabel() } }
            .chartLegend(.hidden)
            .chartOverlay { proxy in
                GeometryReader { g in
                    Rectangle().fill(.clear).contentShape(Rectangle()).onContinuousHover { phase in
                        guard case .active(let p) = phase, let frame = proxy.plotFrame else { hovered = nil; return }
                        hovered = proxy.value(atX: p.x - g[frame].minX, as: Date.self)
                    }
                }
            }
    }
}

/// The moment under the pointer. The history covers 30 days, so the year says nothing, and leaving it
/// out keeps the time on one line: a second line pushes the chart down while the pointer moves over it.
func historyTime(_ date: Date, range: HistoryRange, locale: Locale = .current) -> String {
    let time = Date.FormatStyle(locale: locale).hour().minute()
    return date.formatted(range == .hour || range == .day ? time : time.month(.abbreviated).day())
}

/// Not the strip's blue: that colour already means "on disk" in this window.
private let readColor = FoldColor.dynamic(0x00918A, 0x12A594)
private let writeColor = FoldColor.dynamic(0xE07A1F, 0xD98200)

private func rateText(_ v: Double?) -> String { "\(byteText(Int64(max(0, v ?? 0))))/s" }

enum HistoryRange: String, CaseIterable, Identifiable {
    case hour
    case day
    case week
    case month

    var id: String { rawValue }

    var interval: TimeInterval {
        switch self {
        case .hour: return 60 * 60
        case .day: return 24 * 60 * 60
        case .week: return 7 * 24 * 60 * 60
        case .month: return 30 * 24 * 60 * 60
        }
    }

    var title: String {
        switch self {
        case .hour: return L10n.text(.rangeOneHour)
        case .day: return L10n.text(.rangeOneDay)
        case .week: return L10n.text(.rangeSevenDays)
        case .month: return L10n.text(.rangeThirtyDays)
        }
    }
}

func filteredStorageSamples(
    _ samples: [StorageHistorySample],
    range: HistoryRange,
    now: Date
) -> [StorageHistorySample] {
    let cutoff = now.addingTimeInterval(-range.interval)
    let ordered = samples.sorted { $0.capturedAt < $1.capturedAt }
    return ordered.filter { $0.capturedAt >= cutoff && $0.capturedAt <= now.addingTimeInterval(60) }
}

/// A month is over 40,000 samples and the window is about 500 points wide, so draw at most `limit`.
/// Sizes keep the last value of each group; speeds are averaged over it.
func thinned(_ samples: [StorageHistorySample], to limit: Int = 240) -> [StorageHistorySample] {
    guard samples.count > limit, limit > 0 else { return samples }
    func mean(_ values: [Double]) -> Double? { values.isEmpty ? nil : values.reduce(0, +) / Double(values.count) }
    return (0 ..< limit).map { i in
        let group = samples[samples.count * i / limit ..< samples.count * (i + 1) / limit], last = group.last!
        return StorageHistorySample(
            capturedAt: last.capturedAt, health: last.health, managedSessions: last.managedSessions,
            logicalBytes: last.logicalBytes, physicalBytes: last.physicalBytes,
            readBytesPerSecond: mean(group.compactMap(\.readBytesPerSecond)), writtenBytesPerSecond: mean(group.compactMap(\.writtenBytesPerSecond))
        )
    }
}

private func formattedDuration(_ duration: TimeInterval) -> String {
    let formatter = DateComponentsFormatter()
    formatter.allowedUnits = duration >= 60 * 60 ? [.hour, .minute] : [.minute, .second]
    formatter.unitsStyle = .abbreviated
    formatter.maximumUnitCount = 2
    return formatter.string(from: max(0, duration)) ?? "0s"
}

private func healthText(_ health: ComponentHealth) -> String {
    switch health {
    case .healthy: return L10n.text(.statusHealthy)
    case .recovering: return L10n.text(.statusRecovering)
    case .failed: return L10n.text(.statusAttention)
    case .unknown: return L10n.text(.statusUnknown)
    }
}

private func componentDisplayName(_ identifier: String) -> String {
    switch identifier.lowercased() {
    case "frontend", "native-fskit", "fskit-frontend": return L10n.text(.frontend)
    case "managed": return L10n.text(.managed)
    case "supervisor", "supervisor-status-channel": return L10n.text(.supervisor)
    case "daemon", "service", "backend": return L10n.text(.daemon)
    case "storage", "store": return L10n.text(.storage)
    default: return identifier
    }
}

private func componentTechnicalStatus(_ component: ComponentStatus) -> String {
    var lines: [String] = []
    if !component.summary.isEmpty,
       component.summary != componentDisplayName(component.id) {
        lines.append(component.summary)
    }
    if !component.detail.isEmpty,
       component.detail != component.summary {
        lines.append(component.detail)
    }
    return lines.joined(separator: "\n")
}
