import Foundation

public struct SandboxTool: Sendable, Hashable, Identifiable {
    public var key: String
    public var name: String
    public var symbol: String
    public var description: String
    public var id: String { key }

    public static let all = [
        SandboxTool(key: "browser", name: "Browser", symbol: "globe", description: "Playwright drives the Chrome window on the desktop. agent-browser and playwright-cli add WebKit and Firefox, for Safari and Firefox bugs."),
        SandboxTool(key: "devtools", name: "Chrome DevTools", symbol: "wrench.and.screwdriver", description: "Console with stack traces, network requests, performance traces, Lighthouse audits and device emulation on the same Chrome."),
        SandboxTool(key: "android", name: "Android", symbol: "iphone", description: "An Android 14 phone inside the sandbox, started on demand and mirrored on the desktop. Claude drives it with agent-device."),
        SandboxTool(key: "desktop", name: "Desktop", symbol: "display", description: "Sees the whole screen and uses the mouse and keyboard, so Claude can operate any app, not only the browser."),
    ]

    public func isOn(in sandbox: Sandbox) -> Bool {
        sandbox.tools[key] ?? true
    }

    public static let footer = "What Claude Code gets in this sandbox. New Claude Code sessions in it pick up a change."
}
