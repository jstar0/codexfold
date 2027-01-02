import SwiftUI

/// The strip a new person meets first: all their sessions, not folded yet, with the numbers printed
/// on it. It is one sheet with creases. Every crease has a depth, and the panels between them follow,
/// so whatever is printed on the sheet folds with it.
struct SetupStrip: View {
    struct Print { var label: String, amount: String, count: String? }

    static let panels = 15
    /// How far each crease lies behind the sheet, measured in panels. All zero is flat.
    typealias Creases = [CGFloat]
    static let flat = Creases(repeating: 0, count: panels + 1)
    /// The product mark: a flat third, then six pleats, each seen at half its width.
    static let mark: Creases = [0, 0, 0] + (0 ... 12).map { [0, 1, 2, 1][$0 % 4] * steep }
    private static let steep: CGFloat = 0.866

    let creases: Creases
    /// Nothing is printed until the sizes have been read.
    let text: Print?
    /// How dark the print is, so that a late number fades in instead of popping up.
    var ink: CGFloat = 1
    /// The room below the sheet for its deepest crease.
    static let drop: CGFloat = 20

    private static func seen(_ from: CGFloat, _ to: CGFloat) -> CGFloat { sqrt(max(0.02, 1 - (to - from) * (to - from))) }

    var body: some View {
        Canvas { g, size in
            let h = size.height - Self.drop, a = size.width / CGFloat(Self.panels), corner: CGFloat = 14
            let label = text.map { g.resolve(Text($0.label).font(.system(size: 13, weight: .medium)).foregroundStyle(.white.opacity(0.86))) }
            let amount = text.map { g.resolve(Text($0.amount).font(.system(size: 64, weight: .semibold)).monospacedDigit().tracking(-1.8).foregroundStyle(.white)) }
            let count = text?.count.map { g.resolve(Text($0).font(.system(size: 13, weight: .medium)).monospacedDigit().foregroundStyle(.white.opacity(0.86))) }
            let widths = (0 ..< Self.panels).map { Self.seen(creases[$0], creases[$0 + 1]) }
            var x = (size.width - widths.reduce(0, +) * a) / 2
            for i in 0 ..< Self.panels {
                let fall = creases[i + 1] - creases[i], y = creases[i] * Self.drop / (2 * Self.steep), last = i == Self.panels - 1
                var p = g
                p.concatenate(CGAffineTransform(a: widths[i], b: fall * Self.drop / (2 * Self.steep) / a, c: 0, d: 1, tx: x, ty: y))
                p.translateBy(x: -CGFloat(i) * a, y: 0)
                let left = i == 0 ? corner : 0, right = last ? corner * max(0, 1 - abs(fall) * 2) : 0
                // A hair wider than the panel, so no light shows between two of them.
                let panel = Path(roundedRect: CGRect(x: CGFloat(i) * a, y: 0, width: a + (last ? 0 : 0.6), height: h), cornerRadii: RectangleCornerRadii(topLeading: left, bottomLeading: left, bottomTrailing: right, topTrailing: right), style: .continuous)
                p.fill(panel, with: .color(FoldColor.disk.mix(with: fall > 0 ? FoldColor.creaseBack : FoldColor.creaseFront, by: min(1, abs(fall) / Self.steep), in: .device)))
                p.clip(to: panel)
                p.opacity = ink
                if let label { p.draw(label, at: CGPoint(x: 22, y: 20), anchor: .topLeading) }
                if let amount { p.draw(amount, at: CGPoint(x: 19, y: h - 13), anchor: .bottomLeading) }
                if let count { p.draw(count, at: CGPoint(x: size.width - 22, y: h - 23), anchor: .bottomTrailing) }
                x += a * widths[i]
            }
        }
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(text?.label ?? "")
        .accessibilityValue([text?.amount, text?.count].compactMap { $0 }.joined(separator: ", "))
    }
}

/// Every crease hangs on its own spring, damped so that the sheet comes to rest without a bounce.
struct StripMotion {
    private(set) var creases: SetupStrip.Creases
    private var speed = SetupStrip.flat
    private var clock: CGFloat = 0
    private(set) var isOpening: Bool
    private var waited = false
    /// The sheet stays folded for as long as there is nothing to print on it.
    var isWaiting = false
    /// Where the pointer is, from 0 at the left edge to 1 at the right.
    var pointer: CGFloat?

    init(opening: Bool) { creases = opening ? SetupStrip.mark : SetupStrip.flat; isOpening = opening }

    var isStill: Bool { isWaiting || !isOpening && pointer == nil && zip(creases, speed).allSatisfy { abs($0) < 0.001 && abs($1) < 0.01 } }

    var ink: CGFloat { isWaiting ? 0 : waited ? min(1, clock / 0.18) : 1 }

    mutating func advance(_ seconds: CGFloat) {
        if isWaiting { waited = true; return }
        var left = min(seconds, 0.1)
        while left > 0 { let dt = min(left, 1 / 240); step(dt); left -= dt }
    }

    private mutating func step(_ dt: CGFloat) {
        clock += dt
        let end = CGFloat(SetupStrip.panels)
        for i in creases.indices {
            let at = CGFloat(i)
            var target: CGFloat = 0
            if isOpening {
                // The mark is held long enough to be recognized, then opens from its loose end.
                target = clock < 0.18 + (end - at) * 0.018 ? SetupStrip.mark[i] : 0
            } else if let pointer, i % 2 == 1, i < SetupStrip.panels {
                target = 0.74 * exp(-pow((at - pointer * end) / 2, 2))
            }
            let stiffness: CGFloat = isOpening ? 62 : 480
            speed[i] += ((target - creases[i]) * stiffness - speed[i] * 2 * stiffness.squareRoot()) * dt
            creases[i] += speed[i] * dt
        }
        // It looks flat before it is quite at rest, and from then on it answers the pointer.
        if isOpening, clock > 0.6, creases.allSatisfy({ abs($0) < 0.05 }) { isOpening = false }
    }
}

/// The strip in motion. It ends flat, because nothing has been folded yet.
struct LiveSetupStrip: View {
    let text: SetupStrip.Print?
    @Environment(\.accessibilityReduceMotion) private var still
    @State private var motion: StripMotion
    @State private var last: Date?
    @State private var awake = true
    @State private var isSlow = false

    init(text: SetupStrip.Print?, opening: Bool) {
        self.text = text
        _motion = State(initialValue: StripMotion(opening: opening))
    }

    /// Counting is usually over before anyone notices. Only a long wait is put into words.
    private var print: SetupStrip.Print? { text ?? (isSlow ? .init(label: L10n.text(.setupCounting), amount: "", count: nil) : nil) }

    var body: some View {
        GeometryReader { r in
            TimelineView(.animation(paused: still || !awake)) { time in
                SetupStrip(creases: still && text != nil ? SetupStrip.flat : motion.creases, text: print, ink: still || text == nil ? 1 : motion.ink)
                    .onChange(of: time.date) { _, now in
                        motion.advance(CGFloat(last.map { now.timeIntervalSince($0) } ?? 0)); last = now
                        if motion.isStill { awake = false; last = nil }
                    }
            }
            .contentShape(Rectangle())
            .onContinuousHover { phase in
                // A pointer that happens to rest here must not spoil the opening. It counts once it moves.
                guard !motion.isOpening else { return }
                if case .active(let p) = phase { motion.pointer = p.x / r.size.width } else { motion.pointer = nil }
                awake = true
            }
        }
        .onAppear { motion.isWaiting = text == nil }
        .task { try? await Task.sleep(for: .seconds(1.5)); isSlow = true }
        .onChange(of: text == nil) { _, waits in motion.isWaiting = waits; last = nil; awake = true }
    }
}
