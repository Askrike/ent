import Foundation

public struct UsageSample: Codable, Sendable, Equatable {
    public var t: Double
    public var cpu: Double
    public var memUsedMB: Double

    public init(t: Double, cpu: Double, memUsedMB: Double) {
        self.t = t
        self.cpu = cpu
        self.memUsedMB = memUsedMB
    }
}

public enum Usage {
    public static let window: TimeInterval = 3600

    public static func from(_ usage: [UsageSample], now: Date) -> Date {
        usage.last.map { Date(timeIntervalSince1970: $0.t) } ?? now.addingTimeInterval(-window)
    }

    public static func merge(_ existing: [UsageSample], _ incoming: [UsageSample], now: Date, window: TimeInterval = Usage.window) -> [UsageSample] {
        let last = existing.last?.t ?? -.infinity
        let cutoff = now.timeIntervalSince1970 - window
        return (existing + incoming.filter { $0.t > last }).filter { $0.t >= cutoff }
    }

    public static func planned(_ planned: Int, or measured: Int) -> Int {
        planned > 0 ? planned : measured
    }

    public static func disk(gigabytes: Double) -> String {
        guard gigabytes >= 1000 else { return "\(Int(gigabytes.rounded())) GB" }
        let terabytes = gigabytes / 1000
        return gigabytes.truncatingRemainder(dividingBy: 1000) == 0 ? "\(Int(terabytes)) TB" : String(format: "%.1f TB", terabytes)
    }

    public static func memory(megabytes: Int) -> String {
        guard megabytes == 0 || megabytes >= 1024 else { return "\(megabytes) MB" }
        let gigabytes = Double(megabytes) / 1024
        return gigabytes.rounded() == gigabytes ? "\(Int(gigabytes)) GB" : String(format: "%.1f GB", gigabytes)
    }

    public static func uptime(since start: Date, now: Date = Date()) -> String {
        if now.timeIntervalSince(start) < 60 { return "<1m" }
        let minutes = max(0, Int(now.timeIntervalSince(start) / 60))
        if minutes < 60 { return "\(minutes)m" }
        let hours = minutes / 60
        if hours < 24 { return "\(hours)h \(minutes % 60)m" }
        return "\(hours / 24)d \(hours % 24)h"
    }

    public static func summary(of sandboxes: [Sandbox]) -> String? {
        guard !sandboxes.isEmpty else { return nil }
        let running = sandboxes.filter { $0.state == .running && !$0.workerOffline }
        let counts = "\(running.count) of \(sandboxes.count) running"
        guard !running.isEmpty else { return counts }
        let cpus = running.reduce(0) { $0 + $1.cpus }
        let memory = running.reduce(0) { $0 + $1.memoryMB }
        return "\(counts) · \(cpus) vCPU and \(Usage.memory(megabytes: memory)) memory in use"
    }
}

extension Sandbox {
    public var isShared: Bool { !access.isEmpty }

    public var canUse: Bool { access != "view" }

    public var ownerName: String { owner.isEmpty ? "its owner" : owner }

    public var sharedBadge: String? {
        guard isShared else { return nil }
        return "\(owner.isEmpty ? "shared" : owner) · \(access == "use" ? "can use" : "can view")"
    }

    public var sharedTitle: String? {
        guard isShared else { return nil }
        return "Shared with you by \(ownerName) · \(access == "use" ? "you can use it" : "you can watch it")."
    }

    public var sharedNote: String? {
        guard isShared else { return nil }
        if access == "use" {
            return "You can use its terminal and desktop, run commands, open ports, start and stop it, and work with Claude sessions, which run on \(ownerName)’s Claude subscription. Deleting, renaming, forking and sharing stay with the owner."
        }
        return "You can watch its desktop and Claude sessions, but not type, click, open the terminal or run anything."
    }

    public var leaveQuestion: String { "Leave \(name)?" }

    public var leaveNote: String {
        "You lose access to this sandbox until \(ownerName) shares it with you again. Nothing in it changes."
    }

    /// The state as the dashboard and the desktop app label it: Worker offline when the sandbox's machine is away.
    public var statusLabel: String {
        workerOffline && state != .error ? "Worker offline" : state.label
    }

    public var offlineNote: String? {
        guard workerOffline else { return nil }
        if state == .stopped || state == .error {
            return "The machine this sandbox runs on is offline and holds this sandbox’s disk, so it cannot start, move or be copied until it reconnects."
        }
        return "The machine this sandbox runs on is offline, so this sandbox cannot be reached. It comes back when the machine reconnects."
    }

    public func deletionNotice(in zone: TimeZone = .current) -> String? {
        guard state == .stopped, deleteWarning, let deleteAt else { return nil }
        let formatter = DateFormatter()
        formatter.locale = Locale(identifier: "en_GB")
        formatter.timeZone = zone
        formatter.dateFormat = "d MMM"
        return "Deleted on \(formatter.string(from: deleteAt)) unless started"
    }

    public static let deletionExplanation = "This server deletes sandboxes that stay stopped too long. Starting it resets the clock."

    public var stopNote: String? {
        let reason = stopReason.trimmingCharacters(in: .whitespacesAndNewlines)
        guard state == .stopped, !reason.isEmpty, error.isEmpty else { return nil }
        let sentence = reason.prefix(1).uppercased() + reason.dropFirst()
        return (sentence.hasSuffix(".") ? sentence : sentence + ".") + " Start it to pick up where it left off."
    }

    public var sizeLabel: String {
        size.isEmpty ? "Custom" : size.capitalized
    }

    public var specs: String {
        var parts: [String] = []
        if cpus > 0 { parts.append("\(cpus) vCPU") }
        if memoryMB > 0 { parts.append(Usage.memory(megabytes: memoryMB)) }
        if diskGB > 0 { parts.append("\(diskGB) GB") }
        return parts.joined(separator: " · ")
    }
}

extension SandboxTemplate {
    public var summary: String {
        var parts = ["v\(version)", size.isEmpty ? "Custom" : size.capitalized]
        if cpus > 0 { parts.append("\(cpus) vCPU") }
        if memoryMB > 0 { parts.append(Usage.memory(megabytes: memoryMB)) }
        if diskGB > 0 { parts.append("\(diskGB) GB") }
        if !sourceName.isEmpty { parts.append("from \(sourceName)") }
        return parts.joined(separator: " · ")
    }
}

public enum SandboxName {
    public static let maxLength = 40

    public static func typed(_ value: String) -> String {
        value.lowercased().replacingOccurrences(of: #"[\s_]"#, with: "-", options: .regularExpression)
    }

    public static func fork(of source: String) -> String {
        var stem = String(source.prefix(maxLength - "-fork".count))
        while stem.hasSuffix("-") { stem.removeLast() }
        return stem + "-fork"
    }
}
