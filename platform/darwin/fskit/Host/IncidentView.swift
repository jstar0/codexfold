import SwiftUI

struct IncidentView: View {
    let incident: FrontendIncident
    let exportDiagnostics: () -> Void
    let close: () -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            ScrollView {
                VStack(alignment: .leading, spacing: 16) {
                    HStack(alignment: .center, spacing: 13) {
                        ZStack {
                            Circle()
                                .fill(incidentTint.opacity(0.11))
                                .frame(width: 38, height: 38)
                            Image(systemName: incident.recoveredAt == nil ? "exclamationmark" : "checkmark")
                                .font(.system(size: 16, weight: .bold))
                                .foregroundStyle(incidentTint)
                        }
                        .accessibilityHidden(true)

                        VStack(alignment: .leading, spacing: 3) {
                            Text(incident.recoveredAt == nil ? L10n.text(.incidentTitle) : L10n.text(.incidentRecoveredTitle))
                                .font(.title3.weight(.semibold))
                            Text(incident.recoveredAt == nil
                                 ? incident.since.formatted(date: .abbreviated, time: .shortened)
                                 : L10n.text(.incidentRecoveredBody))
                                .font(.callout)
                                .foregroundStyle(.secondary)
                        }
                    }

                    HStack(alignment: .top, spacing: 10) {
                        Image(systemName: incident.recoveredAt == nil ? "shield.lefthalf.filled" : "checkmark.shield.fill")
                            .foregroundStyle(incidentTint)
                            .padding(.top, 2)
                        Text(incident.impact)
                            .font(.callout.weight(.medium))
                            .fixedSize(horizontal: false, vertical: true)
                            .textSelection(.enabled)
                    }
                    .padding(12)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .codexFoldGlassPanel(cornerRadius: 14, tint: incidentTint)

                    IncidentSection(title: L10n.text(.reason), message: incident.reason)

                    if !incident.recommendations.isEmpty {
                        VStack(alignment: .leading, spacing: 9) {
                            Text(L10n.text(.recommendedActions))
                                .font(.subheadline.weight(.semibold))
                            ForEach(Array(incident.recommendations.enumerated()), id: \.offset) { _, recommendation in
                                HStack(alignment: .top, spacing: 9) {
                                    Image(systemName: "arrow.right")
                                        .font(.caption)
                                        .foregroundStyle(incidentTint)
                                        .padding(.top, 3)
                                        .accessibilityHidden(true)
                                    Text(recommendation)
                                        .font(.callout)
                                        .textSelection(.enabled)
                                        .fixedSize(horizontal: false, vertical: true)
                                }
                            }
                        }
                    }

                    DisclosureGroup(L10n.text(.technicalDetails)) {
                        Text(incident.technicalDetails)
                            .font(.system(.caption, design: .monospaced))
                            .foregroundStyle(.secondary)
                            .textSelection(.enabled)
                            .frame(maxWidth: .infinity, alignment: .leading)
                            .padding(.top, 6)
                    }
                    .font(.callout)
                }
                .padding(18)
            }

            Divider()

            HStack {
                Button(action: exportDiagnostics) {
                    Label(L10n.text(.exportDiagnostics), systemImage: "square.and.arrow.up")
                }
                .buttonStyle(.glass)
                Spacer()
                Button(L10n.text(.close), action: close)
                    .buttonStyle(.glassProminent)
                    .keyboardShortcut(.defaultAction)
            }
            .padding(.horizontal, 16)
            .padding(.vertical, 12)
            .background(.thinMaterial)
        }
        .frame(width: 500, height: 390)
        .codexFoldWindowSurface()
    }

    private var incidentTint: Color {
        incident.recoveredAt == nil ? .orange : .green
    }
}

private struct IncidentSection: View {
    let title: String
    let message: String

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            Text(title).font(.subheadline.weight(.semibold))
            Text(message)
                .font(.callout)
                .foregroundStyle(.secondary)
                .fixedSize(horizontal: false, vertical: true)
                .textSelection(.enabled)
        }
    }
}

private struct CodexFoldGlassPanelModifier: ViewModifier {
    let cornerRadius: CGFloat
    let tint: Color?

    func body(content: Content) -> some View {
        let shape = RoundedRectangle(cornerRadius: cornerRadius, style: .continuous)
        let glass = tint.map { Glass.regular.tint($0.opacity(0.12)) } ?? Glass.regular.tint(Color.primary.opacity(0.045))
        content
            .glassEffect(glass, in: shape)
            .overlay {
                shape.stroke(Color.white.opacity(0.14), lineWidth: 0.5)
            }
    }
}

private struct CodexFoldWindowSurfaceModifier: ViewModifier {
    func body(content: Content) -> some View {
        content
            // Use a readable window surface first; the cards and controls
            // above it provide the Liquid Glass depth.
            .background(Color(nsColor: .windowBackgroundColor))
            .containerBackground(.thickMaterial, for: .window)
    }
}

private extension View {
    func codexFoldGlassPanel(cornerRadius: CGFloat, tint: Color) -> some View {
        modifier(CodexFoldGlassPanelModifier(cornerRadius: cornerRadius, tint: tint))
    }

    func codexFoldWindowSurface() -> some View {
        modifier(CodexFoldWindowSurfaceModifier())
    }
}
