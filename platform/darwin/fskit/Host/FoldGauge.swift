import AppKit
import SwiftUI

enum FoldColor {
    static func dynamic(_ light: UInt32, _ dark: UInt32) -> Color {
        Color(nsColor: NSColor(name: nil) { a in
            let v = a.bestMatch(from: [.aqua, .darkAqua]) == .darkAqua ? dark : light
            return NSColor(srgbRed: CGFloat(v >> 16 & 255) / 255, green: CGFloat(v >> 8 & 255) / 255, blue: CGFloat(v & 255) / 255, alpha: 1)
        })
    }
    static let disk = dynamic(0x2B48DC, 0x4A66F5)
    static let creaseFront = dynamic(0x8FA2F6, 0x3A4DB4)
    static let creaseBack = dynamic(0x5F78EC, 0x2C3B8C)
    static let original = dynamic(0xC9D3FB, 0x2B3566)
}

/// The original size drawn as one strip, to scale. What is still on disk lies flat; what folding
/// saved is pleated. The room it leaves on the right is the space saved.
struct FoldStrip: View, Animatable {
    let logical: Double
    let physical: Double
    var depth: CGFloat = 7
    var corner: CGFloat = 8
    var unfold: Double
    var animatableData: Double { get { unfold } set { unfold = newValue } }

    /// Every pleat holds about the same length of strip, so more pleats means more saved.
    static func pleats(_ saved: CGFloat, open: CGFloat) -> Int { saved <= 0 ? 0 : max(1, Int((saved / open).rounded())) }
    static func foldedWidth(_ logical: Double, _ physical: Double, in width: CGFloat, open: CGFloat = 34) -> CGFloat {
        guard logical > 0 else { return width }
        let saved = width * (logical - physical) / logical
        return width - saved + min(saved, CGFloat(pleats(saved, open: open)) * open / 4)
    }
    var open: CGFloat = 34

    var body: some View {
        Canvas { g, size in
            guard logical > 0 else { return }
            let h = size.height - depth, flat = size.width * physical / logical, saved = size.width - flat
            let count = Self.pleats(saved, open: open)
            if count > 0 {
                // A pleat is a strip of fixed length turned by an angle, so opening it is one rotation.
                let full = saved / CGFloat(count), shut = (Self.foldedWidth(logical, physical, in: size.width, open: open) - flat) / CGFloat(count)
                let angle = acos(min(1, shut / full)) * (1 - unfold), half = full * cos(angle) / 2, lift = depth * sin(angle)
                for i in 0 ..< count * 2 {
                    let x = flat + CGFloat(i) * half, front = i % 2 == 0, y0 = front ? 0 : lift, y1 = front ? lift : 0
                    var p = Path(); p.move(to: CGPoint(x: x, y: y0)); p.addLine(to: CGPoint(x: x + half + 0.4, y: y1)); p.addLine(to: CGPoint(x: x + half + 0.4, y: y1 + h)); p.addLine(to: CGPoint(x: x, y: y0 + h)); p.closeSubpath()
                    g.fill(p, with: .color(front ? FoldColor.creaseBack : FoldColor.creaseFront)); g.fill(p, with: .color(FoldColor.original.opacity(unfold)))
                }
            }
            let end = count > 0 ? 0 : corner
            g.fill(Path(roundedRect: CGRect(x: 0, y: 0, width: max(3, flat), height: h), cornerRadii: RectangleCornerRadii(topLeading: corner, bottomLeading: corner, bottomTrailing: end, topTrailing: end), style: .continuous), with: .color(FoldColor.disk))
        }
    }
}

/// The strip with the outline of the room it used to take. Pointing at it unfolds it.
struct FoldGauge: View {
    let metrics: StorageMetrics
    var height: CGFloat
    var depth: CGFloat = 7
    var corner: CGFloat = 8
    var open: CGFloat = 34
    let unfold: Double

    var body: some View {
        let logical = Double(metrics.logicalBytes), physical = Double(min(metrics.physicalBytes, metrics.logicalBytes))
        GeometryReader { r in
            let end = FoldStrip.foldedWidth(logical, physical, in: r.size.width, open: open)
            ZStack(alignment: .topLeading) {
                RoundedRectangle(cornerRadius: corner, style: .continuous).inset(by: 0.5).stroke(.tertiary, style: StrokeStyle(lineWidth: 1, dash: [3, 3])).frame(height: height)
                    .mask(alignment: .leading) { Rectangle().padding(.leading, min(end, r.size.width)) }.opacity(1 - unfold)
                FoldStrip(logical: logical, physical: physical, depth: depth, corner: corner, unfold: unfold, open: open)
            }
        }.frame(height: height + depth)
    }
}

/// The strip at the top of the main window, with its numbers written on it.
struct FoldHero: View {
    let metrics: StorageMetrics
    @State var unfold: Double
    @Environment(\.accessibilityReduceMotion) private var still
    private let height: CGFloat = 96

    init(metrics: StorageMetrics, unfold: Double = 0) { self.metrics = metrics; _unfold = State(initialValue: unfold) }

    var body: some View {
        let logical = Double(metrics.logicalBytes), physical = Double(min(metrics.physicalBytes, metrics.logicalBytes))
        GeometryReader { r in
            let end = FoldStrip.foldedWidth(logical, physical, in: r.size.width), flat = r.size.width * (logical > 0 ? physical / logical : 0)
            // Written on the strip only where both parts have room for their number.
            let roomy = flat >= 116 && r.size.width - end >= 196
            VStack(alignment: .leading, spacing: roomy ? 11 : 9) {
                if !roomy { amount }
                FoldGauge(metrics: metrics, height: roomy ? height : 30, unfold: unfold)
                    .overlay(alignment: .topLeading) {
                        if roomy {
                            HStack(alignment: .lastTextBaseline, spacing: 0) {
                                VStack(alignment: .leading, spacing: 2) {
                                    Text(L10n.text(.onDiskNow)).font(.system(size: 12)).opacity(0.85)
                                    Text(byteText(metrics.physicalBytes)).font(.system(size: 18, weight: .semibold)).monospacedDigit()
                                }.foregroundStyle(.white).frame(width: end + 2, alignment: .leading)
                                amount
                            }.padding(.leading, 16).frame(height: height)
                        }
                    }
                    .contentShape(Rectangle()).onHover { inside in withAnimation(still ? nil : .spring(duration: 0.55, bounce: 0.12)) { unfold = inside ? 1 : 0 } }
                if roomy { ruler } else { Text(L10n.format(.panelUsage, byteText(metrics.logicalBytes), byteText(metrics.physicalBytes))).foregroundStyle(.secondary).monospacedDigit() }
            }
        }
        .frame(height: 130)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel("\(L10n.text(.spaceSaved)) \(byteText(metrics.savedBytes))")
        .accessibilityValue(L10n.format(.panelUsage, byteText(metrics.logicalBytes), byteText(metrics.physicalBytes)))
    }

    private var amount: some View {
        VStack(alignment: .leading, spacing: 0) {
            Text(L10n.text(.spaceSaved)).font(.system(size: 12)).foregroundStyle(unfold > 0.5 ? .primary : .secondary)
            Text(byteText(metrics.savedBytes)).font(.system(size: 38, weight: .semibold)).monospacedDigit().tracking(-0.8).fixedSize()
        }
    }

    /// Measures the whole strip, like a dimension line on a drawing.
    private var ruler: some View {
        HStack(spacing: 8) {
            tick; Text("\(L10n.text(.originalNow)) \(byteText(metrics.logicalBytes))").font(.system(size: 12)).monospacedDigit().foregroundStyle(unfold > 0.5 ? .primary : .secondary).fixedSize(); tick.scaleEffect(x: -1)
        }.frame(height: 14)
    }
    private var tick: some View { HStack(spacing: 0) { Rectangle().frame(width: 1, height: 8); Rectangle().frame(height: 1) }.foregroundStyle(.tertiary) }
}

func byteText(_ bytes: Int64) -> String {
    let f = ByteCountFormatter(); f.countStyle = .file; f.allowsNonnumericFormatting = false; f.allowedUnits = [.useKB, .useMB, .useGB, .useTB]
    return f.string(fromByteCount: max(0, bytes))
}
