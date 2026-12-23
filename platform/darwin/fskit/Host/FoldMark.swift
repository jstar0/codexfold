import AppKit

/// The product mark: the panel's strip, flat on the left and pleated on the right.
/// The same 18 x 11 outline is in AppIcon.icon and in cmd/codexfold-tray/assets/generate.go.
enum FoldMark {
    static let size = NSSize(width: 18, height: 11)

    static func draw() {
        NSColor.black.setFill()
        let flat = NSBezierPath()
        flat.move(to: NSPoint(x: 6, y: 0))
        flat.appendArc(from: NSPoint(x: 0, y: 0), to: NSPoint(x: 0, y: 9), radius: 1.6)
        flat.appendArc(from: NSPoint(x: 0, y: 9), to: NSPoint(x: 6, y: 9), radius: 1.6)
        flat.line(to: NSPoint(x: 6, y: 9))
        flat.close()
        flat.fill()
        for i in 0 ..< 6 {
            let x = CGFloat(6 + i * 2), falling = i % 2 == 0, left: CGFloat = falling ? 0 : 2, right = 2 - left
            let panel = NSBezierPath()
            panel.move(to: NSPoint(x: x, y: left))
            panel.line(to: NSPoint(x: x + 2, y: right))
            panel.line(to: NSPoint(x: x + 2, y: right + 9))
            panel.line(to: NSPoint(x: x, y: left + 9))
            panel.close()
            NSColor.black.withAlphaComponent(falling ? 0.5 : 1).setFill()
            panel.fill()
        }
    }

    /// Plain when all is well, so the menu bar colors it like every other icon.
    /// Any other state is tinted and carries a badge, because color alone is not enough.
    static func statusImage(for health: ComponentHealth) -> NSImage {
        let badge: (symbol: String, color: NSColor)? = switch health {
        case .healthy: nil
        case .recovering: ("exclamationmark.circle.fill", .systemOrange)
        case .failed: ("xmark.circle.fill", .systemRed)
        case .unknown: ("questionmark.circle.fill", .secondaryLabelColor)
        }
        guard let badge else {
            let image = NSImage(size: size, flipped: true) { _ in draw(); return true }
            image.isTemplate = true
            return image
        }
        let disc = NSRect(x: 11, y: 6, width: 10, height: 10)
        let image = NSImage(size: NSSize(width: 21, height: 16), flipped: true) { bounds in
            draw()
            guard let context = NSGraphicsContext.current else { return false }
            context.compositingOperation = .clear
            NSBezierPath(ovalIn: disc.insetBy(dx: -1, dy: -1)).fill()
            context.compositingOperation = .sourceOver
            let symbol = NSImage(systemSymbolName: badge.symbol, accessibilityDescription: nil)?
                .withSymbolConfiguration(.init(pointSize: 10, weight: .bold))
            symbol?.draw(in: disc, from: .zero, operation: .sourceOver, fraction: 1, respectFlipped: true, hints: nil)
            badge.color.set()
            bounds.fill(using: .sourceIn)
            return true
        }
        image.isTemplate = false
        return image
    }
}
