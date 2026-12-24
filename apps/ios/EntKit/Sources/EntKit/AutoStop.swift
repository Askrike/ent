import Foundation

public enum AutoStop {
    public static let defaultValue = "default"
    public static let presets = ["never", "30m", "1h", "2h", "4h", "8h", "1d", "3d", "7d", "30d"]

    public struct Option: Hashable, Sendable, Identifiable {
        public var value: String
        public var label: String
        public var id: String { value }
    }

    public static func seconds(_ value: String) -> Int {
        guard !value.isEmpty, value != "never" else { return 0 }
        var total = 0
        var number = ""
        for character in value {
            if character.isASCII, character.isNumber {
                number.append(character)
                continue
            }
            let unit = ["d": 86400, "h": 3600, "m": 60, "s": 1][String(character)] ?? 0
            total += (Int(number) ?? 0) * unit
            number = ""
        }
        return total
    }

    public static func human(_ seconds: Int) -> String {
        guard seconds > 0 else { return "never" }
        let minutes = Int((Double(seconds) / 60).rounded())
        let days = minutes / 1440
        let hours = (minutes % 1440) / 60
        let rest = minutes % 60
        var parts: [String] = []
        if days > 0 { parts.append(days == 1 ? "1 day" : "\(days) days") }
        if hours > 0 { parts.append("\(hours) h") }
        if rest > 0, days == 0 { parts.append("\(rest) min") }
        return parts.isEmpty ? "less than a minute" : parts.joined(separator: " ")
    }

    public static func label(_ value: String) -> String {
        value == "never" ? "Never" : "After \(human(seconds(value))) idle"
    }

    public static func options(current: String) -> [Option] {
        var values = presets
        if !current.isEmpty, !values.contains(current) {
            values.append(current)
            values.sort { lhs, rhs in
                if lhs == "never" { return rhs != "never" }
                if rhs == "never" { return false }
                return seconds(lhs) < seconds(rhs)
            }
        }
        return values.map { Option(value: $0, label: label($0)) }
    }

    public static func choices(for sandbox: Sandbox) -> [Option] {
        [Option(value: defaultValue, label: defaultLabel(sandbox))] + options(current: sandbox.autoStop)
    }

    public static func selection(of sandbox: Sandbox) -> String {
        sandbox.autoStop.isEmpty ? defaultValue : sandbox.autoStop
    }

    public static func summary(_ sandbox: Sandbox) -> String {
        let base = sandbox.autoStopSeconds > 0 ? "Stops after \(human(sandbox.autoStopSeconds)) idle" : "Never stops by itself"
        switch sandbox.autoStopFrom {
        case "user": return "\(base) (your default)"
        case "server": return "\(base) (server default)"
        default: return base
        }
    }

    public static func defaultLabel(_ sandbox: Sandbox) -> String {
        let seconds: Int
        if sandbox.autoStopFrom == "sandbox" {
            guard let fallback = sandbox.autoStopDefaultSeconds else { return "Default" }
            seconds = fallback
        } else {
            seconds = sandbox.autoStopSeconds
        }
        return "Default (\(seconds > 0 ? "after \(human(seconds)) idle" : "never"))"
    }

    public static func idleNote(_ sandbox: Sandbox, now: Date = Date()) -> String? {
        guard sandbox.state == .running, sandbox.autoStopSeconds > 0, let since = sandbox.idleSince else { return nil }
        let idle = max(0, Int(now.timeIntervalSince(since)))
        return idle >= 60 ? "Idle for \(human(idle))" : nil
    }

    public static func footer(_ sandbox: Sandbox, now: Date = Date()) -> String {
        let status = [summary(sandbox), idleNote(sandbox, now: now)].compactMap { $0 }.joined(separator: " · ")
        return "\(status). \(explanation)"
    }

    public static let explanation = "Stops this sandbox cleanly once nothing has used it for this long: no Claude session working or waiting on a timer, no typing in a terminal or input on the desktop, no API calls, preview traffic or routine runs, and CPU under 10%. Its disk is kept."
}
