// Presses a button in the window of a running App, like a person who cannot use
// a mouse. Says "pressed", "disabled", or what there is instead.
//
//   press-button <process id> [name of the button]
import ApplicationServices

func value(_ element: AXUIElement, _ name: String) -> CFTypeRef? {
    var found: CFTypeRef?
    return AXUIElementCopyAttributeValue(element, name as CFString, &found) == .success ? found : nil
}

func everything(in element: AXUIElement, depth: Int = 0) -> [AXUIElement] {
    guard depth < 40 else { return [] }
    return [element] + (value(element, kAXChildrenAttribute) as? [AXUIElement] ?? []).flatMap { everything(in: $0, depth: depth + 1) }
}

guard AXIsProcessTrusted() else { print("not allowed"); exit(1) }
guard CommandLine.arguments.count > 1, let process = pid_t(CommandLine.arguments[1]) else { print("which process?"); exit(2) }
let app = AXUIElementCreateApplication(process)
var seen = [String]()
for window in value(app, kAXWindowsAttribute) as? [AXUIElement] ?? [] {
    for part in everything(in: window) {
        let role = value(part, kAXRoleAttribute) as? String ?? "?"
        let names = [kAXTitleAttribute, kAXDescriptionAttribute, kAXValueAttribute, kAXHelpAttribute].compactMap { value(part, $0) as? String }.filter { !$0.isEmpty }
        if CommandLine.arguments.count > 2, role == kAXButtonRole, names.contains(CommandLine.arguments[2]) {
            guard value(part, kAXEnabledAttribute) as? Bool == true else { print("disabled"); exit(0) }
            let result = AXUIElementPerformAction(part, kAXPressAction as CFString)
            print(result == .success ? "pressed" : "could not press: \(result.rawValue)")
            exit(0)
        }
        seen.append("\(role) \(names.joined(separator: " / "))")
    }
}
print("missing: \(seen.joined(separator: ", "))")
