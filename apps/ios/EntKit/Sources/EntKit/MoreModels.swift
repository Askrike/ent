import Foundation

public struct SessionRef: Codable, Sendable, Equatable, Hashable {
    public var sandboxId: String
    public var sandboxName: String
    public var claudeId: String
    public var title: String

    enum CodingKeys: String, CodingKey {
        case sandboxId, sandboxName, claudeId, title
    }

    public init(sandboxId: String = "", sandboxName: String, claudeId: String, title: String = "") {
        self.sandboxId = sandboxId
        self.sandboxName = sandboxName
        self.claudeId = claudeId
        self.title = title
    }

    public init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        sandboxId = c.value(.sandboxId, or: "")
        sandboxName = c.value(.sandboxName, or: "")
        claudeId = c.value(.claudeId, or: "")
        title = c.value(.title, or: "")
    }

    public var key: SessionKey? {
        sandboxId.isEmpty || claudeId.isEmpty ? nil : SessionKey(sandboxId: sandboxId, sessionId: claudeId)
    }
}

public enum RunStatus: String, Codable, Sendable {
    case queued, starting, delivering, running, succeeded, failed, skipped, missed, cancelled, expired, unknown

    public init(from decoder: any Decoder) throws {
        let raw = try decoder.singleValueContainer().decode(String.self)
        self = RunStatus(rawValue: raw) ?? .unknown
    }

    public var active: Bool {
        switch self {
        case .queued, .starting, .delivering, .running: true
        default: false
        }
    }

    public var stillStarting: Bool {
        switch self {
        case .queued, .starting, .delivering: true
        default: false
        }
    }

    public var label: String {
        switch self {
        case .queued: "Queued"
        case .starting: "Starting"
        case .delivering: "Delivering"
        case .running: "Running"
        case .succeeded: "Succeeded"
        case .failed: "Failed"
        case .skipped: "Skipped"
        case .missed: "Missed"
        case .cancelled: "Cancelled"
        case .expired: "Expired"
        case .unknown: "Unknown"
        }
    }
}

public struct RunEntry: Sendable, Equatable, Identifiable {
    public var run: RoutineRun
    public var alsoSkipped = 0

    public init(run: RoutineRun, alsoSkipped: Int = 0) {
        self.run = run
        self.alsoSkipped = alsoSkipped
    }

    public var id: String { run.id }
}

public struct RoutineRun: Codable, Sendable, Equatable, Identifiable {
    public var id: String
    public var routineId: String
    public var routineName: String
    public var manual: Bool
    public var status: RunStatus
    public var reason: String
    public var outcome: String
    public var summary: String
    public var sandboxName: String
    public var session: SessionRef?
    public var stateDetail: String
    public var createdAt: Date?
    public var startedAt: Date?
    public var finishedAt: Date?
    public var retryAt: Date?

    enum CodingKeys: String, CodingKey {
        case id, routineId, routineName, manual, status, reason, outcome, summary, sandboxName, session, stateDetail, createdAt, startedAt, finishedAt, retryAt
    }

    public init(id: String, routineId: String, status: RunStatus, outcome: String = "", summary: String = "", createdAt: Date? = nil) {
        self.id = id
        self.routineId = routineId
        routineName = ""
        manual = false
        self.status = status
        reason = ""
        self.outcome = outcome
        self.summary = summary
        sandboxName = ""
        stateDetail = ""
        self.createdAt = createdAt
    }

    public init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        routineId = c.value(.routineId, or: "")
        routineName = c.value(.routineName, or: "")
        manual = c.value(.manual, or: false)
        status = c.value(.status, or: .unknown)
        reason = c.value(.reason, or: "")
        outcome = c.value(.outcome, or: "")
        summary = c.value(.summary, or: "")
        sandboxName = c.value(.sandboxName, or: "")
        session = c.optional(.session)
        stateDetail = c.value(.stateDetail, or: "")
        createdAt = c.date(.createdAt)
        startedAt = c.date(.startedAt)
        finishedAt = c.date(.finishedAt)
        retryAt = c.date(.retryAt)
    }

    public var failedToStart: Bool {
        status == .failed && retryAt == nil
    }

    public var passed: Bool? {
        if status == .failed || outcome == "fail" { return false }
        if status == .succeeded || outcome == "pass" { return true }
        return nil
    }

    public var note: String {
        if status.active, !stateDetail.isEmpty { return RoutineRun.upperFirst(stateDetail) }
        return summary.isEmpty ? RoutineRun.upperFirst(reason) : summary
    }

    static func upperFirst(_ text: String) -> String {
        text.prefix(1).uppercased() + text.dropFirst()
    }

    public static func foldSkipped(_ runs: [RoutineRun]) -> [RunEntry] {
        var entries: [RunEntry] = []
        for run in runs {
            if let previous = entries.last, run.status == .skipped, previous.run.status == .skipped, run.reason == previous.run.reason {
                entries[entries.count - 1].alsoSkipped += 1
            } else {
                entries.append(RunEntry(run: run))
            }
        }
        return entries
    }

    public var verdict: String {
        if status.active { return status.label }
        switch outcome {
        case "pass": return "Passed"
        case "fail": return "Failed"
        default: return status.label
        }
    }
}

public struct RoutineTrigger: Codable, Sendable, Equatable, Identifiable {
    public var id: String
    public var kind: String
    public var cron: String
    public var every: String
    public var url: String
    public var describe: String
    public var enabled: Bool
    public var at: Date?
    public var nextFireAt: Date?

    enum CodingKeys: String, CodingKey {
        case id, kind, cron, every, url, describe, enabled, at, nextFireAt
    }

    public init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = c.value(.id, or: "")
        kind = c.value(.kind, or: "")
        cron = c.value(.cron, or: "")
        every = c.value(.every, or: "")
        url = c.value(.url, or: "")
        describe = c.value(.describe, or: "")
        enabled = c.value(.enabled, or: true)
        at = c.date(.at)
        nextFireAt = c.date(.nextFireAt)
    }
}

public enum RoutineStatus: String, Codable, Sendable {
    case active, suggested, paused, done, expired, unknown

    public init(from decoder: any Decoder) throws {
        let raw = try decoder.singleValueContainer().decode(String.self)
        self = RoutineStatus(rawValue: raw) ?? .unknown
    }

    public var label: String {
        switch self {
        case .active: "Active"
        case .suggested: "Suggested"
        case .paused: "Paused"
        case .done: "Done"
        case .expired: "Expired"
        case .unknown: "Unknown"
        }
    }
}

public struct Routine: Codable, Sendable, Equatable, Identifiable {
    public var id: String
    public var name: String
    public var title: String
    public var reminder: Bool
    public var prompt: String
    public var status: RoutineStatus
    public var statusReason: String
    public var action: String
    public var session: SessionRef?
    public var placeName: String
    public var describe: String
    public var target: String
    public var timezone: String
    public var triggers: [RoutineTrigger]
    public var nextFireAt: Date?
    public var lastRun: RoutineRun?
    public var runsToday: Int
    public var createdBy: String
    public var updatedAt: Date?

    enum CodingKeys: String, CodingKey {
        case id, name, title, reminder, prompt, status, statusReason, action, session, placeName, describe, target, timezone, triggers, nextFireAt, lastRun, runsToday, createdBy, updatedAt
    }

    public init(id: String, name: String, title: String = "", prompt: String = "", status: RoutineStatus = .active, describe: String = "", nextFireAt: Date? = nil, lastRun: RoutineRun? = nil) {
        self.id = id
        self.name = name
        self.title = title
        reminder = false
        self.prompt = prompt
        self.status = status
        statusReason = ""
        action = "start"
        placeName = ""
        self.describe = describe
        target = ""
        timezone = ""
        triggers = []
        self.nextFireAt = nextFireAt
        self.lastRun = lastRun
        runsToday = 0
        createdBy = "user"
    }

    public init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        name = c.value(.name, or: "")
        title = c.value(.title, or: "")
        reminder = c.value(.reminder, or: false)
        prompt = c.value(.prompt, or: "")
        status = c.value(.status, or: .unknown)
        statusReason = c.value(.statusReason, or: "")
        action = c.value(.action, or: "")
        session = c.optional(.session)
        placeName = c.value(.placeName, or: "")
        describe = c.value(.describe, or: "")
        target = c.value(.target, or: "")
        timezone = c.value(.timezone, or: "")
        triggers = c.value(.triggers, or: [])
        nextFireAt = c.date(.nextFireAt)
        lastRun = c.optional(.lastRun)
        runsToday = c.value(.runsToday, or: 0)
        createdBy = c.value(.createdBy, or: "")
        updatedAt = c.date(.updatedAt)
    }

    public var displayName: String {
        let trimmed = title.trimmingCharacters(in: .whitespaces)
        if !trimmed.isEmpty { return trimmed }
        if reminder {
            let words = Routine.clipWords(prompt, 48)
            return words.lowercased().hasPrefix("reminder") && !(words.dropFirst(8).first?.isLetter ?? false) ? words : "Reminder: \(words)"
        }
        let words = name.split(whereSeparator: { $0 == "-" || $0 == "_" }).joined(separator: " ")
        guard let first = words.first else { return name }
        return first.uppercased() + words.dropFirst()
    }

    static func clipWords(_ text: String, _ limit: Int) -> String {
        let line = text.split(whereSeparator: \.isWhitespace).joined(separator: " ")
        guard line.count > limit else { return line }
        let cut = String(line.prefix(limit + 1))
        let kept: Substring
        if let space = cut.lastIndex(of: " "), cut.distance(from: cut.startIndex, to: space) > Int(Double(limit) * 0.6) {
            kept = cut[..<space]
        } else {
            kept = line.prefix(limit)
        }
        var trimmed = String(kept)
        while let last = trimmed.last, last.isWhitespace || ",.;:".contains(last) { trimmed.removeLast() }
        return trimmed + "…"
    }

    public var whereText: String {
        let arrow = target.trimmingCharacters(in: .whitespaces)
        if !arrow.isEmpty {
            let stripped = arrow.hasPrefix("→") ? String(arrow.dropFirst()).trimmingCharacters(in: .whitespaces) : arrow
            return stripped.prefix(1).uppercased() + stripped.dropFirst()
        }
        if action == "message", let session { return "Messages \(session.title.isEmpty ? "a session" : session.title) in \(session.sandboxName)" }
        return placeName.isEmpty ? "" : "In \(placeName)"
    }

    public var isPaused: Bool { status == .paused || status == .suggested }
}

public enum TemplateState: String, Codable, Sendable {
    case saving, ready, failed, unknown

    public init(from decoder: any Decoder) throws {
        let raw = try decoder.singleValueContainer().decode(String.self)
        self = TemplateState(rawValue: raw) ?? .unknown
    }
}

public struct SandboxTemplate: Codable, Sendable, Equatable, Identifiable {
    public var id: String
    public var name: String
    public var version: Int
    public var state: TemplateState
    public var error: String
    public var sourceName: String
    public var size: String
    public var cpus: Int
    public var memoryMB: Int
    public var diskGB: Int
    public var owner: String
    public var updatedAt: Date?

    enum CodingKeys: String, CodingKey {
        case id, name, version, state, error, sourceName, size, cpus, memoryMB, diskGB, owner, updatedAt
    }

    public init(id: String, name: String, state: TemplateState = .ready, size: String = "small") {
        self.id = id
        self.name = name
        version = 1
        self.state = state
        error = ""
        sourceName = ""
        self.size = size
        cpus = 0
        memoryMB = 0
        diskGB = 0
        owner = ""
    }

    public init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        name = c.value(.name, or: id)
        version = c.value(.version, or: 1)
        state = c.value(.state, or: .unknown)
        error = c.value(.error, or: "")
        sourceName = c.value(.sourceName, or: "")
        size = c.value(.size, or: "")
        cpus = c.value(.cpus, or: 0)
        memoryMB = c.value(.memoryMB, or: 0)
        diskGB = c.value(.diskGB, or: 0)
        owner = c.value(.owner, or: "")
        updatedAt = c.date(.updatedAt)
    }
}

public struct SandboxSize: Codable, Sendable, Equatable, Identifiable, Hashable {
    public var name: String
    public var cpus: Int
    public var memoryMB: Int
    public var diskGB: Int
    public var price: String
    public var isDefault: Bool
    public var id: String { name }

    enum CodingKeys: String, CodingKey {
        case name, cpus, memoryMB, diskGB, price
        case isDefault = "default"
    }

    public init(name: String, cpus: Int, memoryMB: Int, diskGB: Int, price: String = "", isDefault: Bool = false) {
        self.name = name
        self.cpus = cpus
        self.memoryMB = memoryMB
        self.diskGB = diskGB
        self.price = price
        self.isDefault = isDefault
    }

    public init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        name = try c.decode(String.self, forKey: .name)
        cpus = c.value(.cpus, or: 0)
        memoryMB = c.value(.memoryMB, or: 0)
        diskGB = c.value(.diskGB, or: 0)
        price = c.value(.price, or: "")
        isDefault = c.value(.isDefault, or: false)
    }

    public static let defaults = [
        SandboxSize(name: "small", cpus: 2, memoryMB: 4096, diskGB: 30),
        SandboxSize(name: "medium", cpus: 4, memoryMB: 8192, diskGB: 50),
        SandboxSize(name: "large", cpus: 8, memoryMB: 16384, diskGB: 100)
    ]

    public static func preferred(in sizes: [SandboxSize]) -> String {
        sizes.first(where: \.isDefault)?.name ?? sizes.first { $0.name == "medium" }?.name ?? sizes.first?.name ?? "medium"
    }

    public var summary: String {
        "\(cpus) CPU · \(memoryMB / 1024) GB · \(diskGB) GB disk"
    }

    public var blurb: String {
        switch name {
        case "small": "Scripts and quick fixes"
        case "medium": "Most agent sessions"
        case "large": "Big builds and test suites"
        default: ""
        }
    }

    public var hint: String {
        [price, blurb].filter { !$0.isEmpty }.joined(separator: " · ")
    }
}

public struct SandboxStats: Decodable, Sendable, Equatable {
    public var uptime: Double
    public var load1: Double
    public var memTotalMB: Int
    public var memUsedMB: Int
    public var diskTotalGB: Double
    public var diskUsedGB: Double
    public var cpu: Double?
    public var usage: [UsageSample]

    enum CodingKeys: String, CodingKey {
        case uptime, load1, memTotalMB, memUsedMB, diskTotalGB, diskUsedGB, cpu, usage
    }

    public init(uptime: Double = 0, load1: Double = 0, memTotalMB: Int, memUsedMB: Int, diskTotalGB: Double, diskUsedGB: Double, cpu: Double? = nil, usage: [UsageSample] = []) {
        self.uptime = uptime
        self.load1 = load1
        self.memTotalMB = memTotalMB
        self.memUsedMB = memUsedMB
        self.diskTotalGB = diskTotalGB
        self.diskUsedGB = diskUsedGB
        self.cpu = cpu
        self.usage = usage
    }

    public init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        uptime = c.value(.uptime, or: 0)
        load1 = c.value(.load1, or: 0)
        memTotalMB = c.value(.memTotalMB, or: 0)
        memUsedMB = c.value(.memUsedMB, or: 0)
        diskTotalGB = c.value(.diskTotalGB, or: 0)
        diskUsedGB = c.value(.diskUsedGB, or: 0)
        cpu = c.optional(.cpu)
        usage = c.value(.usage, or: [])
    }

    public var memoryFraction: Double { memTotalMB > 0 ? min(1, Double(memUsedMB) / Double(memTotalMB)) : 0 }
    public var diskFraction: Double { diskTotalGB > 0 ? min(1, diskUsedGB / diskTotalGB) : 0 }
    public var cpuFraction: Double? { cpu.map { min(1, max(0, $0 / 100)) } }
}

public struct ClaudeUsageWindow: Codable, Sendable, Equatable, Identifiable {
    public var name: String
    public var label: String
    public var utilization: Double
    public var resetsAt: Date?
    public var id: String { name }

    enum CodingKeys: String, CodingKey {
        case name, label, utilization, resetsAt
    }

    public init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        name = c.value(.name, or: "")
        label = c.value(.label, or: "")
        utilization = c.value(.utilization, or: 0)
        resetsAt = c.date(.resetsAt)
    }

    public var fraction: Double { min(1, max(0, utilization / 100)) }

    public var known: Bool { utilization >= 0 }
}

public struct ClaudeUsage: Codable, Sendable, Equatable {
    public var status: String
    public var windows: [ClaudeUsageWindow]
    public var error: String

    enum CodingKeys: String, CodingKey {
        case status, windows, error
    }

    public init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        status = c.value(.status, or: "")
        windows = c.value(.windows, or: [])
        error = c.value(.error, or: "")
    }
}

public struct ClaudeAccount: Codable, Sendable, Equatable, Identifiable {
    public var id: String
    public var label: String
    public var account: String
    public var hint: String
    public var kind: String
    public var active: Bool
    public var usage: ClaudeUsage?

    enum CodingKeys: String, CodingKey {
        case id, label, account, hint, kind, active, usage
    }

    public init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        label = c.value(.label, or: "")
        account = c.value(.account, or: "")
        hint = c.value(.hint, or: "")
        kind = c.value(.kind, or: "")
        active = c.value(.active, or: false)
        usage = c.optional(.usage)
    }

    public var signedOut: Bool { usage?.status == "unauthorized" }

    public var displayName: String {
        for candidate in [label, account, hint] where !candidate.isEmpty { return candidate }
        return "Claude account"
    }
}

public struct EnvVar: Codable, Sendable, Equatable, Identifiable {
    public var key: String
    public var value: String
    public var secret: Bool
    public var id: String { key }

    enum CodingKeys: String, CodingKey {
        case key, value, secret
    }

    public init(key: String, value: String = "", secret: Bool = false) {
        self.key = key
        self.value = value
        self.secret = secret
    }

    public init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        key = c.value(.key, or: "")
        value = c.value(.value, or: "")
        secret = c.value(.secret, or: false)
    }
}

public struct GitIdentity: Codable, Sendable, Equatable {
    public var name: String
    public var email: String

    public init(name: String = "", email: String = "") {
        self.name = name
        self.email = email
    }

    enum CodingKeys: String, CodingKey {
        case name, email
    }

    public init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        name = c.value(.name, or: "")
        email = c.value(.email, or: "")
    }
}

public struct Integrations: Decodable, Sendable, Equatable {
    public struct GitHub: Decodable, Sendable, Equatable {
        public var configured: Bool
        public var installed: Bool
        public var account: String
        public var accounts: [String]
        public var installURL: String
        public var settingsURL: String

        enum CodingKeys: String, CodingKey {
            case configured, installed, account, accounts
            case installURL = "installUrl"
            case settingsURL = "settingsUrl"
        }

        public init(from decoder: any Decoder) throws {
            let c = try decoder.container(keyedBy: CodingKeys.self)
            configured = c.value(.configured, or: false)
            installed = c.value(.installed, or: false)
            account = c.value(.account, or: "")
            accounts = c.value(.accounts, or: [])
            installURL = c.value(.installURL, or: "")
            settingsURL = c.value(.settingsURL, or: "")
        }
    }

    public struct Model: Decodable, Sendable, Equatable {
        public var model: String
        public var subagentModel: String

        enum CodingKeys: String, CodingKey {
            case model, subagentModel
        }

        public init(from decoder: any Decoder) throws {
            let c = try decoder.container(keyedBy: CodingKeys.self)
            model = c.value(.model, or: "")
            subagentModel = c.value(.subagentModel, or: "")
        }
    }

    public struct Claude: Decodable, Sendable, Equatable {
        public var configured: Bool

        enum CodingKeys: String, CodingKey {
            case configured
        }

        public init(from decoder: any Decoder) throws {
            let c = try decoder.container(keyedBy: CodingKeys.self)
            configured = c.value(.configured, or: false)
        }
    }

    public var github: GitHub?
    public var sessionModel: Model?
    public var claude: Claude?
    public var claudeAutoSwitch: ClaudeAutoSwitch?
    public var git: GitIdentity
    public var autoStop: AutoStopSettings?

    enum CodingKeys: String, CodingKey {
        case github, sessionModel, claude, claudeAutoSwitch, git, autoStop
    }

    public init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        github = c.optional(.github)
        sessionModel = c.optional(.sessionModel)
        claude = c.optional(.claude)
        claudeAutoSwitch = c.optional(.claudeAutoSwitch)
        git = c.value(.git, or: GitIdentity())
        autoStop = c.optional(.autoStop)
    }
}

public struct AutoStopSettings: Decodable, Sendable, Equatable {
    public var autoStop: String
    public var serverDefault: String
    public var stoppedRetention: String

    enum CodingKeys: String, CodingKey {
        case autoStop, serverDefault, stoppedRetention
    }

    public init(autoStop: String = "", serverDefault: String = "", stoppedRetention: String = "") {
        self.autoStop = autoStop
        self.serverDefault = serverDefault
        self.stoppedRetention = stoppedRetention
    }

    public init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        autoStop = c.value(.autoStop, or: "")
        serverDefault = c.value(.serverDefault, or: "")
        stoppedRetention = c.value(.stoppedRetention, or: "")
    }

    public var selection: String { autoStop.isEmpty ? AutoStop.defaultValue : autoStop }

    public var choices: [AutoStop.Option] {
        let server = serverDefault.isEmpty ? "never" : serverDefault
        return [AutoStop.Option(value: AutoStop.defaultValue, label: "Server default (\(AutoStop.label(server).lowercased()))")] + AutoStop.options(current: autoStop)
    }

    public var footer: String {
        var lines = ["Stops your sandboxes cleanly after they sit idle this long: no Claude session working or waiting on a timer, no typing in a terminal or input on the desktop, no API calls, preview traffic or routine runs, and CPU under 10%. Their disks are kept and they start again as usual. A sandbox can override this on its page."]
        if !stoppedRetention.isEmpty {
            lines.append("This server deletes sandboxes that stay stopped for \(AutoStop.human(AutoStop.seconds(stoppedRetention))), with a warning 3 days before. Templates are kept.")
        }
        if autoStop == "never" {
            lines.append("With Never, your sandboxes run until you stop them, even when nothing uses them.")
        }
        return lines.joined(separator: " ")
    }
}

public struct ClaudeAutoSwitch: Decodable, Sendable, Equatable {
    public struct Switch: Decodable, Sendable, Equatable {
        public var from: String
        public var to: String
        public var at: Date?
        public var reason: String

        enum CodingKeys: String, CodingKey {
            case from, to, at, reason
        }

        public init(from decoder: any Decoder) throws {
            let c = try decoder.container(keyedBy: CodingKeys.self)
            from = c.value(.from, or: "")
            to = c.value(.to, or: "")
            at = c.date(.at)
            reason = c.value(.reason, or: "")
        }
    }

    public var enabled: Bool
    public var lastSwitch: Switch?

    enum CodingKeys: String, CodingKey {
        case enabled, lastSwitch
    }

    public init(enabled: Bool) {
        self.enabled = enabled
    }

    public init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        enabled = c.value(.enabled, or: false)
        lastSwitch = c.optional(.lastSwitch)
    }
}

public struct SessionShare: Decodable, Sendable, Equatable {
    public var url: String
    public var access: String

    enum CodingKeys: String, CodingKey {
        case url, access
    }

    public init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        url = c.value(.url, or: "")
        access = c.value(.access, or: "")
    }
}

public struct AppRequest: Codable, Sendable, Equatable, Identifiable {
    public enum State: String, Codable, Sendable {
        case asking, connected, declined, expired, paid, unknown
    }

    public var id: String
    public var kind: String
    public var payReason: String
    public var sandboxId: String
    public var claudeId: String
    public var toolUseId: String
    public var appId: String
    public var appName: String
    public var account: String
    public var appDomain: String
    public var authKind: String
    public var reason: String
    public var state: State
    public var connectUrl: String
    public var error: String
    public var createdAt: Date?
    public var updatedAt: Date?

    enum CodingKeys: String, CodingKey {
        case id, kind, payReason, sandboxId, claudeId, toolUseId, appId, appName, account, appDomain, authKind, reason, state, connectUrl, error, createdAt, updatedAt
    }

    public static let claudeWaitLimit: TimeInterval = 10 * 60

    public init(id: String, sandboxId: String, appName: String, state: State, kind: String = "", claudeId: String = "", toolUseId: String = "", connectUrl: String = "") {
        self.id = id
        self.kind = kind
        payReason = ""
        self.sandboxId = sandboxId
        self.claudeId = claudeId
        self.toolUseId = toolUseId
        appId = ""
        self.appName = appName
        account = ""
        appDomain = ""
        authKind = ""
        reason = ""
        self.state = state
        self.connectUrl = connectUrl
        error = ""
    }

    public init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        kind = c.value(.kind, or: "")
        payReason = c.value(.payReason, or: "")
        sandboxId = c.value(.sandboxId, or: "")
        claudeId = c.value(.claudeId, or: "")
        toolUseId = c.value(.toolUseId, or: "")
        appId = c.value(.appId, or: "")
        appName = c.value(.appName, or: "")
        account = c.value(.account, or: "")
        appDomain = c.value(.appDomain, or: "")
        authKind = c.value(.authKind, or: "")
        reason = c.value(.reason, or: "")
        state = State(rawValue: c.value(.state, or: "")) ?? .unknown
        connectUrl = c.value(.connectUrl, or: "")
        error = c.value(.error, or: "")
        createdAt = c.optional(.createdAt)
        updatedAt = c.optional(.updatedAt)
    }

    public var isPayment: Bool { kind == "pay" }
    public var isAsking: Bool { state == .asking }
    public var url: URL? {
        guard let url = URL(string: connectUrl), url.scheme == "https" || url.scheme == "http" else { return nil }
        return url
    }

    public var appLabel: String {
        account.isEmpty || appName.isEmpty ? appName : "\(appName) (\(account))"
    }

    public var title: String {
        isPayment ? "Pay \(appName.isEmpty ? "to continue" : "on \(appName)")" : "Connect \(appName.isEmpty ? "an app" : appLabel)"
    }

    public var actionTitle: String {
        isPayment ? "Open Payment Page" : "Connect \(appName.isEmpty ? "App" : appLabel)"
    }

    public func claudeStillWaiting(at now: Date) -> Bool {
        guard let createdAt else { return true }
        return now.timeIntervalSince(createdAt) < Self.claudeWaitLimit
    }

    public func hint(at now: Date) -> String {
        if isPayment { return "Pay in your browser, then tap I’ve Paid and Claude runs the step again." }
        return claudeStillWaiting(at: now)
            ? "Opens in your browser. Sign in there and Claude continues on its own."
            : "Opens in your browser. Claude has stopped waiting, so tell it once it’s connected."
    }

    public var settledText: String {
        let name = appName.isEmpty ? "the app" : appLabel
        switch state {
        case .connected: return "Connected \(name)"
        case .paid: return "You paid \(name); Claude runs the step again"
        case .declined: return isPayment ? "You declined to pay \(name)" : "You declined to connect \(name)"
        case .expired: return isPayment ? "The payment for \(name) was not made in time; Claude was told" : "The request to connect \(name) expired"
        case .asking, .unknown: return title
        }
    }

    public func belongs(to key: SessionKey) -> Bool {
        guard sandboxId == key.sandboxId else { return false }
        return claudeId.isEmpty || claudeId == key.sessionId
    }

    public static func settle(_ items: [TranscriptItem], with requests: some Sequence<AppRequest>) -> [TranscriptItem] {
        var connects: [String: String] = [:]
        var payments: [String: [AppRequest]] = [:]
        for request in requests where !request.toolUseId.isEmpty && request.state != .asking && request.state != .unknown {
            if request.isPayment {
                payments[request.toolUseId, default: []].append(request)
            } else {
                connects[request.toolUseId] = request.settledText
            }
        }
        guard !connects.isEmpty || !payments.isEmpty else { return items }
        var settled: [TranscriptItem] = []
        for item in items {
            guard case .tools(let calls) = item.content else {
                settled.append(item)
                continue
            }
            var settledItem = item
            settledItem.content = .tools(calls.map { call in
                guard call.tool.hasSuffix("__connect_app"), let text = connects[call.toolUseId] else { return call }
                var settledCall = call
                settledCall.settled = text
                return settledCall
            })
            settled.append(settledItem)
            let paid = calls.flatMap { payments[$0.toolUseId] ?? [] }.sorted { ($0.updatedAt ?? .distantPast) < ($1.updatedAt ?? .distantPast) }
            for request in paid {
                settled.append(TranscriptItem(id: "pay-\(request.id)", time: request.updatedAt ?? item.time, content: .notice(text: request.settledText)))
            }
        }
        return settled
    }
}

public struct SecretRequest: Codable, Sendable, Equatable, Identifiable {
    public var id: String
    public var sandboxId: String
    public var sandboxName: String
    public var claudeId: String
    public var toolUseId: String
    public var name: String
    public var reason: String
    public var state: String
    public var savedName: String
    public var detail: String
    public var updatedAt: Date?

    enum CodingKeys: String, CodingKey {
        case id, sandboxId, sandboxName, claudeId, toolUseId, name, reason, state, savedName, detail, updatedAt
    }

    public init(id: String, sandboxId: String, name: String, state: String = "asking", claudeId: String = "", toolUseId: String = "") {
        self.id = id
        self.sandboxId = sandboxId
        sandboxName = ""
        self.claudeId = claudeId
        self.toolUseId = toolUseId
        self.name = name
        reason = ""
        self.state = state
        savedName = ""
        detail = ""
    }

    public init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        sandboxId = c.value(.sandboxId, or: "")
        sandboxName = c.value(.sandboxName, or: "")
        claudeId = c.value(.claudeId, or: "")
        toolUseId = c.value(.toolUseId, or: "")
        name = c.value(.name, or: "")
        reason = c.value(.reason, or: "")
        state = c.value(.state, or: "")
        savedName = c.value(.savedName, or: "")
        detail = c.value(.detail, or: "")
        updatedAt = c.date(.updatedAt)
    }

    public var isAsking: Bool { state == "asking" }

    public func belongs(to key: SessionKey) -> Bool {
        sandboxId == key.sandboxId && (claudeId.isEmpty || claudeId == key.sessionId)
    }

    public static func nameProblem(_ name: String) -> String? {
        let trimmed = name.trimmingCharacters(in: .whitespaces)
        if trimmed.isEmpty { return "Give it a name." }
        if !SettingsModel.validKey(trimmed) { return "Use letters, digits and _, not starting with a digit." }
        return nil
    }
}

public struct SessionModelChange: Decodable, Sendable, Equatable {
    public var model: String
    public var confirm: Bool

    enum CodingKeys: String, CodingKey {
        case model, confirm
    }

    public init(model: String, confirm: Bool) {
        self.model = model
        self.confirm = confirm
    }

    public init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        model = c.value(.model, or: "")
        confirm = c.value(.confirm, or: false)
    }
}

public struct AppToolName: Decodable, Sendable, Equatable {
    public var id: String
    public var name: String
    public var accounts: [String]

    struct Connection: Decodable {
        var account: String?
    }

    enum CodingKeys: String, CodingKey {
        case id, name, connection, connections
    }

    public init(id: String, name: String, accounts: [String] = []) {
        self.id = id
        self.name = name
        self.accounts = accounts
    }

    public init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = c.value(.id, or: "")
        name = c.value(.name, or: "")
        let many: [Connection]? = c.optional(.connections)
        let one: Connection? = c.optional(.connection)
        accounts = (many ?? one.map { [$0] } ?? []).compactMap { $0.account }.filter { !$0.isEmpty }
    }

    public var toolPrefix: String { id.replacingOccurrences(of: "-", with: "") }
}

public final class AppToolNames: @unchecked Sendable {
    public static let shared = AppToolNames()
    private let lock = NSLock()
    private var apps: [AppToolName] = []

    public func remember(_ apps: [AppToolName]) {
        lock.lock()
        self.apps = apps
        lock.unlock()
    }

    public var known: [AppToolName] {
        lock.lock()
        defer { lock.unlock() }
        return apps
    }

    public static func isAppTool(_ tool: String) -> Bool {
        tool.hasPrefix("mcp__apps__") && !tool.hasSuffix("__connect_app")
    }

    public func label(_ tool: String) -> String? {
        guard Self.isAppTool(tool) else { return nil }
        let rest = String(tool.dropFirst("mcp__apps__".count))
        guard let separator = rest.firstIndex(of: "_") else { return nil }
        let prefix = String(rest[..<separator])
        let name = String(rest[rest.index(after: separator)...])
        guard !prefix.isEmpty, !name.isEmpty, prefix.allSatisfy({ $0.isLowercase || $0.isNumber }) else { return nil }
        guard let app = known.first(where: { $0.toolPrefix == prefix }) else {
            return "\(prefix.prefix(1).uppercased() + prefix.dropFirst()) · \(name)"
        }
        if let account = app.accounts.first(where: { name.hasPrefix($0 + "_") }) {
            return "\(app.name) (\(account)) · \(name.dropFirst(account.count + 1))"
        }
        return "\(app.name) · \(name)"
    }
}
