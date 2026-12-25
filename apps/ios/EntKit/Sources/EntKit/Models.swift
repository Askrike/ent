import Foundation

public struct ServerStatus: Codable, Sendable, Equatable {
    public var version: String
    public var setupRequired: Bool
    public var passwordLogin: Bool
    public var authenticated: Bool
    public var baseUrl: String
    public var previewDomain: String
    public var settingsLinks: [ServerLink]
    public var pages: [PageRef]
    public var tcpHost: String

    enum CodingKeys: String, CodingKey {
        case version, setupRequired, passwordLogin, authenticated, baseUrl, previewDomain, settingsLinks, pages, tcpHost
    }

    public init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        version = c.value(.version, or: "")
        setupRequired = c.value(.setupRequired, or: false)
        passwordLogin = c.value(.passwordLogin, or: false)
        authenticated = c.value(.authenticated, or: false)
        baseUrl = c.value(.baseUrl, or: "")
        previewDomain = c.value(.previewDomain, or: "")
        settingsLinks = c.value(.settingsLinks, or: [])
        pages = c.value(.pages, or: [])
        tcpHost = c.value(.tcpHost, or: "")
    }
}

public struct User: Codable, Sendable, Equatable {
    public var id: String
    public var login: String
    public var name: String
    public var avatarUrl: String
    public var admin: Bool
    public var timezone: String

    enum CodingKeys: String, CodingKey {
        case id, login, name, avatarUrl, admin, timezone
    }

    public init(id: String, login: String, name: String = "", avatarUrl: String = "", admin: Bool = false, timezone: String = "") {
        self.id = id
        self.login = login
        self.name = name
        self.avatarUrl = avatarUrl
        self.admin = admin
        self.timezone = timezone
    }

    public init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        login = c.value(.login, or: "")
        name = c.value(.name, or: "")
        avatarUrl = c.value(.avatarUrl, or: "")
        admin = c.value(.admin, or: false)
        timezone = c.value(.timezone, or: "")
    }

    public var displayName: String {
        name.isEmpty ? login : name
    }
}

public enum SandboxState: String, Codable, Sendable, CaseIterable {
    case pending, creating, starting, running, stopping, moving, stopped, deleting, error, unknown

    public init(from decoder: any Decoder) throws {
        let raw = try decoder.singleValueContainer().decode(String.self)
        self = SandboxState(rawValue: raw) ?? .unknown
    }

    public var isTransitioning: Bool {
        switch self {
        case .pending, .creating, .starting, .stopping, .moving, .deleting: true
        default: false
        }
    }

    public var label: String {
        switch self {
        case .pending: "Pending"
        case .creating: "Creating"
        case .starting: "Starting"
        case .running: "Running"
        case .stopping: "Stopping"
        case .moving: "Moving"
        case .stopped: "Stopped"
        case .deleting: "Deleting"
        case .error: "Error"
        case .unknown: "Unknown"
        }
    }
}

public struct Port: Codable, Sendable, Equatable, Hashable {
    public var port: Int
    public var isPublic: Bool
    public var url: String
    public var tcpPort: Int
    public var tcpAddress: String

    enum CodingKeys: String, CodingKey {
        case port
        case isPublic = "public"
        case url, tcpPort, tcpAddress
    }

    public init(port: Int, isPublic: Bool = false, url: String = "", tcpPort: Int = 0, tcpAddress: String = "") {
        self.port = port
        self.isPublic = isPublic
        self.url = url
        self.tcpPort = tcpPort
        self.tcpAddress = tcpAddress
    }

    public init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        port = try c.decode(Int.self, forKey: .port)
        isPublic = c.value(.isPublic, or: false)
        url = c.value(.url, or: "")
        tcpPort = c.value(.tcpPort, or: 0)
        tcpAddress = c.value(.tcpAddress, or: "")
    }
}

public struct ListeningPort: Codable, Sendable, Equatable, Hashable {
    public var port: Int
    public var address: String
    public var process: String

    enum CodingKeys: String, CodingKey {
        case port, address, process
    }

    public init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        port = try c.decode(Int.self, forKey: .port)
        address = c.value(.address, or: "")
        process = c.value(.process, or: "")
    }
}

public struct Sandbox: Codable, Sendable, Equatable, Identifiable {
    public var id: String
    public var name: String
    public var state: SandboxState
    public var size: String
    public var cpus: Int
    public var memoryMB: Int
    public var diskGB: Int
    public var repos: [String]
    public var ports: [Port]
    public var error: String
    public var createdAt: Date?
    public var updatedAt: Date?
    public var startedAt: Date?
    public var admin: Bool
    public var owner: String
    public var userId: String
    public var access: String
    public var clean: Bool
    public var workerOffline: Bool
    public var template: String
    public var stopReason: String
    public var autoStop: String
    public var autoStopSeconds: Int
    public var autoStopFrom: String
    public var autoStopDefaultSeconds: Int?
    public var idleSince: Date?
    public var tools: [String: Bool]
    public var deleteAt: Date?
    public var deleteWarning: Bool

    enum CodingKeys: String, CodingKey {
        case id, name, state, size, cpus, memoryMB, diskGB, repos, ports, error, createdAt, updatedAt, startedAt, admin, owner, userId, access, clean, workerOffline, template, stopReason
        case autoStop, autoStopSeconds, autoStopFrom, autoStopDefaultSeconds, idleSince, tools, deleteAt, deleteWarning
    }

    public init(id: String, name: String, state: SandboxState, size: String = "medium", ports: [Port] = []) {
        self.id = id
        self.name = name
        self.state = state
        self.size = size
        cpus = 0
        memoryMB = 0
        diskGB = 0
        repos = []
        self.ports = ports
        error = ""
        admin = false
        owner = ""
        userId = ""
        access = ""
        clean = false
        workerOffline = false
        template = ""
        stopReason = ""
        autoStop = ""
        autoStopSeconds = 0
        autoStopFrom = ""
        tools = [:]
        deleteWarning = false
    }

    public init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        name = c.value(.name, or: id)
        state = c.value(.state, or: .unknown)
        size = c.value(.size, or: "")
        cpus = c.value(.cpus, or: 0)
        memoryMB = c.value(.memoryMB, or: 0)
        diskGB = c.value(.diskGB, or: 0)
        repos = c.value(.repos, or: [])
        ports = c.value(.ports, or: [])
        error = c.value(.error, or: "")
        createdAt = c.date(.createdAt)
        updatedAt = c.date(.updatedAt)
        startedAt = c.date(.startedAt)
        admin = c.value(.admin, or: false)
        owner = c.value(.owner, or: "")
        userId = c.value(.userId, or: "")
        access = c.value(.access, or: "")
        clean = c.value(.clean, or: false)
        workerOffline = c.value(.workerOffline, or: false)
        template = c.value(.template, or: "")
        stopReason = c.value(.stopReason, or: "")
        autoStop = c.value(.autoStop, or: "")
        autoStopSeconds = c.value(.autoStopSeconds, or: 0)
        autoStopFrom = c.value(.autoStopFrom, or: "")
        autoStopDefaultSeconds = c.optional(.autoStopDefaultSeconds)
        idleSince = c.date(.idleSince)
        tools = c.value(.tools, or: [:])
        deleteAt = c.date(.deleteAt)
        deleteWarning = c.value(.deleteWarning, or: false)
    }
}

public struct SessionOrigin: Codable, Sendable, Equatable {
    public var kind: String
    public var id: String
    public var name: String

    enum CodingKeys: String, CodingKey {
        case kind, id, name
    }

    public init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        kind = c.value(.kind, or: "")
        id = c.value(.id, or: "")
        name = c.value(.name, or: "")
    }
}

public struct ClaudeSession: Codable, Sendable, Equatable, Identifiable {
    public var id: String
    public var sandboxId: String
    public var sandboxName: String
    public var title: String
    public var parentId: String
    public var parentSandboxId: String
    public var cwd: String
    public var firstPrompt: String
    public var lastPrompt: String
    public var lastMessage: String
    public var model: String
    public var subagentModel: String
    public var startedAt: Date?
    public var updatedAt: Date?
    public var running: Bool
    public var working: Bool
    public var waiting: Bool
    public var waitingFor: String
    public var signIn: String
    public var secret: String
    public var starting: Bool
    public var archived: Bool
    public var attached: Bool
    public var lastReplyAt: Date?
    public var unread: Bool
    public var openedAt: Date?
    public var origin: SessionOrigin?
    public var pending: Int

    enum CodingKeys: String, CodingKey {
        case id, sandboxId, sandboxName, title, parentId, parentSandboxId, cwd, firstPrompt, lastPrompt, lastMessage, model, subagentModel, startedAt, updatedAt, running, working, waiting, waitingFor, signIn, secret, starting, archived, attached, lastReplyAt, unread, openedAt, origin, pending
    }

    public init(id: String, sandboxId: String, sandboxName: String, title: String = "", running: Bool = false, working: Bool = false, waiting: Bool = false, updatedAt: Date? = nil, startedAt: Date? = nil) {
        self.id = id
        self.sandboxId = sandboxId
        self.sandboxName = sandboxName
        self.title = title
        parentId = ""
        parentSandboxId = ""
        cwd = ""
        firstPrompt = ""
        lastPrompt = ""
        lastMessage = ""
        model = ""
        subagentModel = ""
        self.startedAt = startedAt
        self.updatedAt = updatedAt
        self.running = running
        self.working = working
        self.waiting = waiting
        waitingFor = ""
        signIn = ""
        secret = ""
        starting = false
        archived = false
        attached = false
        unread = false
        pending = 0
    }

    public init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        sandboxId = c.value(.sandboxId, or: "")
        sandboxName = c.value(.sandboxName, or: "")
        title = c.value(.title, or: "")
        parentId = c.value(.parentId, or: "")
        parentSandboxId = c.value(.parentSandboxId, or: "")
        cwd = c.value(.cwd, or: "")
        firstPrompt = c.value(.firstPrompt, or: "")
        lastPrompt = c.value(.lastPrompt, or: "")
        lastMessage = c.value(.lastMessage, or: "")
        model = c.value(.model, or: "")
        subagentModel = c.value(.subagentModel, or: "")
        startedAt = c.date(.startedAt)
        updatedAt = c.date(.updatedAt)
        running = c.value(.running, or: false)
        working = c.value(.working, or: false)
        waiting = c.value(.waiting, or: false)
        waitingFor = c.value(.waitingFor, or: "")
        signIn = c.value(.signIn, or: "")
        secret = c.value(.secret, or: "")
        starting = c.value(.starting, or: false)
        archived = c.value(.archived, or: false)
        attached = c.value(.attached, or: false)
        lastReplyAt = c.date(.lastReplyAt)
        unread = c.value(.unread, or: false)
        openedAt = c.date(.openedAt)
        origin = c.optional(.origin)
        pending = c.value(.pending, or: 0)
    }

    public var key: SessionKey {
        SessionKey(sandboxId: sandboxId, sessionId: id)
    }
}

public struct SessionKey: Hashable, Sendable, Codable {
    public var sandboxId: String
    public var sessionId: String

    public init(sandboxId: String, sessionId: String) {
        self.sandboxId = sandboxId
        self.sessionId = sessionId
    }
}

public enum SessionEventKind: String, Codable, Sendable {
    case user, assistant
    case toolUse = "tool_use"
    case toolResult = "tool_result"
    case turnEnd = "turn_end"
    case notice, queued, dequeued, unqueued, rewound, unknown

    public init(from decoder: any Decoder) throws {
        let raw = try decoder.singleValueContainer().decode(String.self)
        self = SessionEventKind(rawValue: raw) ?? .unknown
    }
}

public struct SessionImage: Codable, Sendable, Equatable, Hashable {
    public var mediaType: String
    public var ref: String
    public var size: Int

    enum CodingKeys: String, CodingKey {
        case mediaType, ref, size
    }

    public init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        mediaType = c.value(.mediaType, or: "image/png")
        ref = c.value(.ref, or: "")
        size = c.value(.size, or: 0)
    }
}

public struct MessageFrom: Codable, Sendable, Equatable, Hashable {
    public var kind: String
    public var sender: String
    public var routine: String

    enum CodingKeys: String, CodingKey {
        case kind, sender, routine
    }

    public init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        kind = c.value(.kind, or: "")
        sender = c.value(.sender, or: "")
        routine = c.value(.routine, or: "")
    }
}

public struct SessionEvent: Codable, Sendable, Equatable, Identifiable {
    public var id: String
    public var time: Date
    public var kind: SessionEventKind
    public var text: String
    public var tool: String
    public var input: String
    public var toolUseId: String
    public var isError: Bool
    public var truncated: Bool
    public var images: [SessionImage]
    public var removed: [String]
    public var from: MessageFrom?
    public var command: Bool

    enum CodingKeys: String, CodingKey {
        case id, time, kind, text, tool, input, toolUseId, isError, truncated, images, removed, from, command
    }

    public init(id: String, time: Date = Date(timeIntervalSince1970: 0), kind: SessionEventKind, text: String = "", tool: String = "", input: String = "", toolUseId: String = "", isError: Bool = false, removed: [String] = [], command: Bool = false) {
        self.id = id
        self.command = command
        self.time = time
        self.kind = kind
        self.text = text
        self.tool = tool
        self.input = input
        self.toolUseId = toolUseId
        self.isError = isError
        truncated = false
        images = []
        self.removed = removed
    }

    public init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        time = c.date(.time) ?? Date(timeIntervalSince1970: 0)
        kind = c.value(.kind, or: .unknown)
        text = c.value(.text, or: "")
        tool = c.value(.tool, or: "")
        input = c.value(.input, or: "")
        toolUseId = c.value(.toolUseId, or: "")
        isError = c.value(.isError, or: false)
        truncated = c.value(.truncated, or: false)
        images = c.value(.images, or: [])
        removed = c.value(.removed, or: [])
        from = c.optional(.from)
        command = c.value(.command, or: false)
    }
}

public struct SessionPromptOption: Codable, Sendable, Equatable, Hashable {
    public var key: String
    public var label: String
    public var keys: [String]
    public var selected: Bool
    public var detail: String

    enum CodingKeys: String, CodingKey {
        case key, label, keys, selected, detail
    }

    public init(key: String = "", label: String, keys: [String] = [], selected: Bool = false, detail: String = "") {
        self.key = key
        self.label = label
        self.keys = keys
        self.selected = selected
        self.detail = detail
    }

    public init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        key = c.value(.key, or: "")
        label = c.value(.label, or: "")
        keys = c.value(.keys, or: [])
        selected = c.value(.selected, or: false)
        detail = c.value(.detail, or: "")
    }

    public var isTyped: Bool {
        let lower = label.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        return lower.hasPrefix("type something") || lower.hasPrefix("tell claude what to change")
    }

    public var keysToPress: [String] {
        keys.isEmpty ? [key].filter { $0.count == 1 } : keys
    }
}

public struct SessionPrompt: Codable, Sendable, Equatable {
    public var title: String
    public var body: [String]
    public var question: String
    public var closesIn: Int
    public var options: [SessionPromptOption]
    public var input: Bool
    public var links: [String]
    public var screen: [String]
    public var draft: String
    public var problem: String
    public var plan: String

    enum CodingKeys: String, CodingKey {
        case title, body, question, closesIn, options, input, links, screen, draft, problem, plan
    }

    public var asksQuestion: Bool {
        !options.isEmpty && title.hasPrefix("Ask · ") && !question.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
    }

    public init(title: String = "", body: [String] = [], question: String = "", options: [SessionPromptOption] = [], input: Bool = false, links: [String] = [], screen: [String] = []) {
        self.title = title
        self.body = body
        self.question = question
        closesIn = 0
        self.options = options
        self.input = input
        self.links = links
        self.screen = screen
        draft = ""
        problem = ""
        plan = ""
    }

    public init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        title = c.value(.title, or: "")
        body = c.value(.body, or: [])
        question = c.value(.question, or: "")
        closesIn = c.value(.closesIn, or: 0)
        options = c.value(.options, or: [])
        input = c.value(.input, or: false)
        links = c.value(.links, or: [])
        screen = c.value(.screen, or: [])
        draft = c.value(.draft, or: "")
        problem = c.value(.problem, or: "")
        plan = c.value(.plan, or: "")
    }

    public var signature: String {
        if !options.isEmpty { return ([title, question] + options.map(\.label)).joined(separator: "\n") }
        if input { return ["input", title, question, problem].joined(separator: "\n") }
        if !screen.isEmpty { return (["screen"] + screen).joined(separator: "\n") }
        return ""
    }

    public var isEmpty: Bool { signature.isEmpty }

    public var typedOption: SessionPromptOption? {
        options.first { $0.isTyped && !$0.keysToPress.isEmpty }
    }

    public var showsAsQuestionCard: Bool {
        asksQuestion && !options.contains { $0.label.range(of: #"^\[.?\]"#, options: .regularExpression) != nil }
    }

    public var questionHeader: String {
        title.hasPrefix("Ask · ") ? String(title.dropFirst("Ask · ".count)) : ""
    }

    public var questionChoices: [SessionPromptOption] {
        options.filter { !$0.isTyped && !$0.keysToPress.contains("Escape") }
    }

    public var onScreen: PromptOnScreen? {
        options.isEmpty ? nil : PromptOnScreen(title: title, question: question, options: options.map(\.label))
    }

    public var signInLink: String? {
        links.first { link in
            let lower = link.lowercased()
            return lower.contains("redirect_uri=http%3a%2f%2flocalhost") || lower.contains("redirect_uri=http%3a%2f%2f127.0.0.1") || lower.contains("redirect_uri=https%3a%2f%2flocalhost")
        }
    }
}

public struct PromptOnScreen: Codable, Sendable, Equatable {
    public var title: String
    public var question: String
    public var options: [String]

    public init(title: String, question: String, options: [String]) {
        self.title = title
        self.question = question
        self.options = options
    }
}

public enum MessageStatus: String, Codable, Sendable {
    case pending, delivering, delivered, answered, cancelled, expired, failed, unknown

    public init(from decoder: any Decoder) throws {
        let raw = try decoder.singleValueContainer().decode(String.self)
        self = MessageStatus(rawValue: raw) ?? .unknown
    }

    public var settled: Bool {
        switch self {
        case .answered, .cancelled, .expired, .failed: true
        default: false
        }
    }
}

public enum MessageMode: String, Codable, Sendable {
    case queue, interrupt
}

public struct Message: Codable, Sendable, Equatable, Identifiable {
    public var id: String
    public var sandboxId: String
    public var claudeId: String
    public var seq: Int
    public var kind: String
    public var author: String
    public var text: String
    public var mode: MessageMode
    public var status: MessageStatus
    public var error: String
    public var source: String
    public var reminder: Bool
    public var stateDetail: String
    public var priority: Int
    public var createdAt: Date?
    public var deliveredAt: Date?

    enum CodingKeys: String, CodingKey {
        case id, sandboxId, claudeId, seq, kind, author, text, mode, status, error, source, reminder, stateDetail, priority, createdAt, deliveredAt
    }

    public init(id: String, sandboxId: String, claudeId: String, text: String, status: MessageStatus, mode: MessageMode = .queue, createdAt: Date? = nil) {
        self.id = id
        self.sandboxId = sandboxId
        self.claudeId = claudeId
        seq = 0
        kind = "person"
        author = ""
        self.text = text
        self.mode = mode
        self.status = status
        error = ""
        source = ""
        reminder = false
        stateDetail = ""
        priority = 0
        self.createdAt = createdAt
    }

    public init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        sandboxId = c.value(.sandboxId, or: "")
        claudeId = c.value(.claudeId, or: "")
        seq = c.value(.seq, or: 0)
        kind = c.value(.kind, or: "")
        author = c.value(.author, or: "")
        text = c.value(.text, or: "")
        mode = c.value(.mode, or: .queue)
        status = c.value(.status, or: .unknown)
        error = c.value(.error, or: "")
        source = c.value(.source, or: "")
        reminder = c.value(.reminder, or: false)
        stateDetail = c.value(.stateDetail, or: "")
        priority = c.value(.priority, or: 0)
        createdAt = c.date(.createdAt)
        deliveredAt = c.date(.deliveredAt)
    }

    public var tag: String? {
        switch kind {
        case "routine": return reminder ? "reminder" : "routine"
        case "slack": return "Slack"
        case "api": return "API"
        default:
            switch source {
            case "api": return "API"
            case "cli": return "CLI"
            default: return nil
            }
        }
    }

    public var deliveryProblem: DeliveryProblem? {
        let detail = stateDetail.trimmingCharacters(in: .whitespacesAndNewlines)
        guard status == .pending, !detail.isEmpty else { return nil }
        let lower = detail.lowercased()
        let cantStart = lower.range(of: " can't start ").map { !lower[..<$0.lowerBound].contains(":") } ?? false
        guard lower.hasPrefix("could not ") || lower.hasPrefix("there's no room") || cantStart else { return nil }
        return DeliveryProblem(detail.prefix(1).uppercased() + detail.dropFirst())
    }

    static func deliveryRank(_ message: Message?) -> (Int, Int, Int) {
        guard let message else { return (0, 0, Int.max) }
        return (-message.priority, message.kind != "person" ? 1 : 0, message.seq)
    }

    public static func deliveredBefore(_ lhs: Message?, _ rhs: Message?) -> Bool {
        deliveryRank(lhs) < deliveryRank(rhs)
    }
}

public struct DeliveryProblem: Sendable, Equatable {
    public var text: String
    public var linkLabel: String?
    public var url: URL?

    public init(_ detail: String) {
        text = detail
        guard let range = detail.range(of: #"([A-Z][A-Za-z ]*): (https?://\S+)\s*$"#, options: .regularExpression) else { return }
        let tail = detail[range]
        guard let separator = tail.range(of: ": ") else { return }
        let address = tail[separator.upperBound...].trimmingCharacters(in: .whitespaces)
        guard let parsed = URL(string: address) else { return }
        linkLabel = String(tail[..<separator.lowerBound])
        url = parsed
        text = detail[..<range.lowerBound].trimmingCharacters(in: .whitespaces)
    }
}

public struct SendResult: Decodable, Sendable {
    public var message: Message?
}

public struct DeviceCode: Decodable, Sendable, Equatable {
    public var code: String
    public var userCode: String
    public var verifyURL: String
    public var expiresAt: Date?
    public var intervalMS: Int

    enum CodingKeys: String, CodingKey {
        case code, userCode
        case verifyURL = "verifyUrl"
        case expiresAt
        case intervalMS = "intervalMs"
    }

    public init(code: String, userCode: String, verifyURL: String, expiresAt: Date? = nil, intervalMS: Int = 1500) {
        self.code = code
        self.userCode = userCode
        self.verifyURL = verifyURL
        self.expiresAt = expiresAt
        self.intervalMS = intervalMS
    }

    public init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        code = try c.decode(String.self, forKey: .code)
        userCode = c.value(.userCode, or: "")
        verifyURL = c.value(.verifyURL, or: "")
        expiresAt = c.date(.expiresAt)
        intervalMS = c.value(.intervalMS, or: 1500)
    }
}

public struct DevicePoll: Decodable, Sendable {
    public var status: String
    public var token: String

    enum CodingKeys: String, CodingKey {
        case status, token
    }

    public init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        status = c.value(.status, or: "")
        token = c.value(.token, or: "")
    }
}

public struct APIToken: Decodable, Sendable, Identifiable {
    public var id: String
    public var name: String
    public var prefix: String
}

public struct AccessURL: Decodable, Sendable {
    public var url: String
    public var expiresAt: Date?
}

public struct SessionFolders: Decodable, Sendable, Equatable {
    public var home: String
    public var folders: [String]

    enum CodingKeys: String, CodingKey {
        case home, folders
    }

    public init(home: String, folders: [String]) {
        self.home = home
        self.folders = folders
    }

    public init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        home = c.value(.home, or: "/home/user")
        folders = c.value(.folders, or: [])
    }
}

public enum LoginState: String, Codable, Sendable {
    case asking
    case signingIn = "signing_in"
    case importing, verifying, credentials
    case signedIn = "signed_in"
    case declined, failed, unknown

    public init(from decoder: any Decoder) throws {
        let raw = try decoder.singleValueContainer().decode(String.self)
        self = LoginState(rawValue: raw) ?? .unknown
    }

    public var settled: Bool {
        switch self {
        case .signedIn, .declined, .failed, .credentials: true
        default: false
        }
    }
}

public struct SiteLoginRequest: Codable, Sendable, Equatable, Identifiable {
    public var id: String
    public var sandboxId: String
    public var sandboxName: String
    public var toolUseId: String
    public var claudeId: String
    public var site: String
    public var reason: String
    public var url: String
    public var state: LoginState
    public var method: String
    public var detail: String
    public var failure: String
    public var fields: [LoginField]
    public var domains: [String]
    public var createdAt: Date?

    enum CodingKeys: String, CodingKey {
        case id, sandboxId, sandboxName, toolUseId, claudeId, site, reason, url, state, method, detail, failure, fields, domains, createdAt
    }

    public init(id: String, sandboxId: String, site: String, state: LoginState, toolUseId: String = "", claudeId: String = "") {
        self.id = id
        self.sandboxId = sandboxId
        sandboxName = ""
        self.toolUseId = toolUseId
        self.claudeId = claudeId
        self.site = site
        reason = ""
        url = ""
        self.state = state
        method = ""
        detail = ""
        failure = ""
        fields = []
        domains = []
    }

    public init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        sandboxId = c.value(.sandboxId, or: "")
        sandboxName = c.value(.sandboxName, or: "")
        toolUseId = c.value(.toolUseId, or: "")
        claudeId = c.value(.claudeId, or: "")
        site = c.value(.site, or: "")
        reason = c.value(.reason, or: "")
        url = c.value(.url, or: "")
        state = c.value(.state, or: .unknown)
        method = c.value(.method, or: "")
        detail = c.value(.detail, or: "")
        failure = c.value(.failure, or: "")
        fields = c.value(.fields, or: [])
        domains = c.value(.domains, or: [])
        createdAt = c.date(.createdAt)
    }

    public var siteName: String {
        LoginSite.name(site)
    }

    public var formFields: [LoginField] {
        fields.isEmpty ? LoginField.defaults : fields
    }

    public var formTitle: String {
        LoginField.title(formFields)
    }
}

public struct LoginField: Codable, Sendable, Equatable, Identifiable {
    public var name: String
    public var label: String
    public var kind: String
    public var optional: Bool
    public var hint: String

    public var id: String { name }
    public var isHidden: Bool { kind == "secret" }
    public var isTOTP: Bool { kind == "totp" }
    public var startsCollapsed: Bool { optional && isTOTP }

    public var helpText: String {
        if !hint.isEmpty { return hint }
        return isTOTP ? "The setup key behind the QR code. ent makes the six-digit codes, so Claude can sign in again later." : ""
    }

    enum CodingKeys: String, CodingKey {
        case name, label, kind, optional, hint
    }

    public init(name: String, label: String, kind: String, optional: Bool = false, hint: String = "") {
        self.name = name
        self.label = label
        self.kind = kind
        self.optional = optional
        self.hint = hint
    }

    public init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        name = try c.decode(String.self, forKey: .name)
        label = c.value(.label, or: name)
        kind = c.value(.kind, or: "text")
        optional = c.value(.optional, or: false)
        hint = c.value(.hint, or: "")
    }

    public static let defaults = [
        LoginField(name: "username", label: "Username or email", kind: "text"),
        LoginField(name: "password", label: "Password", kind: "secret"),
        LoginField(name: "totp", label: "2FA secret", kind: "totp", optional: true),
    ]

    public static func title(_ fields: [LoginField]) -> String {
        let shown = fields.filter { !$0.startsCollapsed }
        if shown.map(\.name) == ["username", "password"] { return "Username and Password" }
        if shown.isEmpty || shown.count > 3 { return "Login Details" }
        let labels = shown.map(\.label)
        if labels.count == 1 { return labels[0] }
        return labels.dropLast().joined(separator: ", ") + " and " + labels[labels.count - 1]
    }

    public static func cleaned(_ fields: [LoginField], _ entered: [String: String]) -> [String: String] {
        var values: [String: String] = [:]
        for field in fields {
            let raw = entered[field.name] ?? ""
            let value = field.isHidden ? raw : raw.trimmingCharacters(in: .whitespacesAndNewlines)
            if !value.isEmpty { values[field.name] = value }
        }
        return values
    }

    public static func missing(_ fields: [LoginField], _ entered: [String: String]) -> LoginField? {
        let values = cleaned(fields, entered)
        return fields.first { !$0.optional && values[$0.name] == nil }
    }
}

public enum LoginSite {
    public static func name(_ site: String) -> String {
        var value = site.trimmingCharacters(in: .whitespaces)
        for prefix in ["https://", "http://"] where value.lowercased().hasPrefix(prefix) {
            value = String(value.dropFirst(prefix.count))
        }
        if value.lowercased().hasPrefix("www.") { value = String(value.dropFirst(4)) }
        let host = value.split(separator: "/", maxSplits: 1).first.map(String.init) ?? value
        return host.isEmpty ? site : host
    }

    public static func host(_ site: String) -> String {
        name(site).lowercased().split(separator: ":").first.map(String.init) ?? ""
    }

    public static func host(_ host: String, isUnder domains: [String]) -> Bool {
        domains.contains { host == $0 || host.hasSuffix("." + $0) }
    }
}

public struct SavedLogin: Decodable, Sendable, Equatable, Identifiable {
    public var id: String
    public var site: String
    public var username: String
    public var hasTotp: Bool
    public var fields: [LoginField]
    public var filled: [String]?
    public var otherSites: [String]
    public var domains: [String]
    public var sandboxes: [String] = []
    public var label: String = ""
    public var via: String = ""

    enum CodingKeys: String, CodingKey {
        case id, site, username, hasTotp, fields, filled, otherSites, domains, sandboxes, label, via
    }

    public init(id: String, site: String, username: String, hasTotp: Bool = false, fields: [LoginField] = [], filled: [String]? = nil, otherSites: [String] = [], domains: [String] = []) {
        self.id = id
        self.site = site
        self.username = username
        self.hasTotp = hasTotp
        self.fields = fields
        self.filled = filled
        self.otherSites = otherSites
        self.domains = domains
    }

    public func serves(_ request: SiteLoginRequest) -> Bool {
        let host = LoginSite.host(request.site)
        let sites = ([site] + otherSites).map(LoginSite.host)
        if LoginSite.host(host, isUnder: domains.isEmpty ? sites : domains) { return true }
        let asked = request.domains.isEmpty ? [host] : request.domains
        return sites.contains { LoginSite.host($0, isUnder: asked) }
    }

    public var account: String {
        if !username.isEmpty { return username }
        let names = filled ?? []
        let labels = (fields.isEmpty ? LoginField.defaults : fields).filter { names.contains($0.name) && !$0.isTOTP }.map(\.label)
        return labels.isEmpty ? "saved login" : labels.joined(separator: " · ")
    }

    public init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        site = c.value(.site, or: "")
        username = c.value(.username, or: "")
        hasTotp = c.value(.hasTotp, or: false)
        fields = c.value(.fields, or: [])
        filled = c.optional(.filled)
        otherSites = c.value(.otherSites, or: [])
        domains = c.value(.domains, or: [])
        sandboxes = c.value(.sandboxes, or: [])
        label = c.value(.label, or: "")
        via = c.value(.via, or: "")
    }
}

public struct SiteLoginAnswer: Encodable, Sendable, Equatable {
    public var action: String
    public var values: [String: String]?
    public var username: String?
    public var password: String?
    public var totp: String?
    public var save: Bool?
    public var loginId: String?

    public static let decline = SiteLoginAnswer(action: "decline")
    public static let done = SiteLoginAnswer(action: "done")
    public static let here = SiteLoginAnswer(action: "here")
    public static let retry = SiteLoginAnswer(action: "retry")

    public static func saved(_ loginId: String) -> SiteLoginAnswer {
        SiteLoginAnswer(action: "password", loginId: loginId)
    }

    public static func fields(_ values: [String: String], save: Bool) -> SiteLoginAnswer {
        SiteLoginAnswer(action: "password", values: values, save: save)
    }

    init(action: String, values: [String: String]? = nil, username: String? = nil, password: String? = nil, totp: String? = nil, save: Bool? = nil, loginId: String? = nil) {
        self.action = action
        self.values = values
        self.username = username
        self.password = password
        self.totp = totp
        self.save = save
        self.loginId = loginId
    }
}

public struct ServerEvent: Decodable, Sendable {
    public var type: String
    public var sandbox: Sandbox?
    public var message: Message?
    public var loginRequest: SiteLoginRequest?
    public var appRequest: AppRequest?
    public var secretRequest: SecretRequest?
    public var routine: Routine?
    public var run: RoutineRun?
    public var template: SandboxTemplate?
    public var deleted: String
    public var sandboxId: String

    enum CodingKeys: String, CodingKey {
        case type, sandbox, message, loginRequest, appRequest, secretRequest, routine, run, template, deleted, sandboxId
    }

    public init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        type = c.value(.type, or: "")
        sandbox = c.optional(.sandbox)
        message = c.optional(.message)
        loginRequest = c.optional(.loginRequest)
        appRequest = c.optional(.appRequest)
        secretRequest = c.optional(.secretRequest)
        routine = c.optional(.routine)
        run = c.optional(.run)
        template = c.optional(.template)
        deleted = c.value(.deleted, or: "")
        sandboxId = c.value(.sandboxId, or: "")
    }
}

public struct LoginLink: Decodable, Sendable, Equatable {
    public var url: String
    public var next: String

    enum CodingKeys: String, CodingKey {
        case url, next
    }

    public init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        url = c.value(.url, or: "")
        next = c.value(.next, or: "")
    }
}
