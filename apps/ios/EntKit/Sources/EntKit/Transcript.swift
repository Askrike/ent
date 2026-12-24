import Foundation

public enum ToolStatus: String, Sendable, Hashable {
    case running, done, error, idle
}

public struct ToolCall: Sendable, Hashable, Identifiable {
    public var id: String
    public var toolUseId: String
    public var tool: String
    public var input: String
    public var result: String?
    public var resultTruncated: Bool
    public var status: ToolStatus
    public var images: [SessionImage]
    public var settled: String? = nil

    public var kind: ToolKind { ToolKind(tool: tool) }

    public var declined: Bool {
        result.map(TranscriptLog.declinedByUser) ?? false
    }

    public var persisted: PersistedOutput? {
        status == .error ? nil : result.flatMap(PersistedOutput.init)
    }

    public var phrase: String {
        settled ?? ToolLabel.phrase(tool: tool, input: input, running: status == .running)
    }

    public var detail: String {
        switch kind {
        case .bash: ToolInput.string(input, "command")
        default: ToolInput.summary(input)
        }
    }
}

public struct PersistedOutput: Sendable, Hashable {
    public var size: String
    public var path: String
    public var previewSize: String
    public var preview: String

    nonisolated(unsafe) private static let pattern = /^\s*<persisted-output>\s*Output too large \(([^)]+)\)\. Full output saved to: (\S+)\s+Preview \(first ([^)]+)\):\n([\s\S]*?)\n?<\/persisted-output>\s*$/

    public init?(_ text: String) {
        guard text.contains("<persisted-output>"), let match = try? PersistedOutput.pattern.wholeMatch(in: text) else { return nil }
        size = String(match.output.1)
        path = String(match.output.2)
        previewSize = String(match.output.3)
        var body = String(match.output.4)
        if body.hasSuffix("\n...") { body.removeLast(4) }
        preview = body
    }

    public var note: String {
        "The output was \(size), so Claude Code saved it to \(path) and showed the first \(previewSize)."
    }
}

public struct TranscriptItem: Sendable, Hashable, Identifiable {
    public enum Content: Sendable, Hashable {
        case user(text: String, images: [SessionImage], from: String)
        case assistant(text: String)
        case tools([ToolCall])
        case notice(text: String)
    }

    public var id: String
    public var time: Date
    public var content: Content

    public var tools: [ToolCall] {
        if case .tools(let calls) = content { return calls }
        return []
    }
}

public struct TranscriptLog: Sendable {
    public private(set) var events: [SessionEvent] = []
    public private(set) var results: [String: SessionEvent] = [:]
    public private(set) var queue: [String] = []
    public var earlierAvailable = false
    public private(set) var turnOpen = false
    private var turnOpenedAt = Date.distantPast
    private var turnOpenedByDequeue = false
    private var seen: Set<String> = []
    private var toolUseIds: Set<String> = []

    public static let limit = 3000

    public init(events: [SessionEvent] = []) {
        for event in events { add(event) }
    }

    public var isEmpty: Bool { events.isEmpty }

    public func has(_ id: String) -> Bool { seen.contains(id) }

    @discardableResult
    public mutating func add(_ event: SessionEvent) -> Bool {
        guard !seen.contains(event.id) else { return false }
        seen.insert(event.id)
        switch event.kind {
        case .queued:
            queue.append(event.text)
            return true
        case .dequeued:
            if !queue.isEmpty { queue.removeFirst() }
            openTurn(at: event.time, byDequeue: true)
            return true
        case .unqueued:
            if let index = queue.firstIndex(of: event.text) {
                queue.remove(at: index)
            } else if !queue.isEmpty {
                queue.removeFirst()
            }
            return true
        case .rewound:
            drop(Set(event.removed))
            return true
        case .turnEnd:
            if turnOpenedByDequeue || event.time >= turnOpenedAt { turnOpen = false }
            return false
        case .unknown:
            return false
        default:
            break
        }
        if event.kind == .notice, event.text == "Interrupted" {
            queue.removeAll()
            turnOpen = false
        }
        if event.kind == .assistant || event.kind == .toolUse || event.kind == .toolResult || (event.kind == .user && !event.command) { openTurn(at: event.time) }
        if event.kind == .toolResult, !event.toolUseId.isEmpty { results[event.toolUseId] = event }
        if event.kind == .toolUse, !event.toolUseId.isEmpty { toolUseIds.insert(event.toolUseId) }
        events.append(event)
        if events.count > TranscriptLog.limit { trimOldest() }
        return true
    }

    private mutating func openTurn(at time: Date, byDequeue: Bool = false) {
        if !turnOpen {
            turnOpenedAt = time
            turnOpenedByDequeue = byDequeue
        } else if turnOpenedByDequeue, !byDequeue {
            turnOpenedAt = min(turnOpenedAt, time)
            turnOpenedByDequeue = false
        }
        turnOpen = true
    }

    private mutating func trimOldest() {
        let overflow = events.count - TranscriptLog.limit
        events.removeFirst(overflow)
        earlierAvailable = true
        reindex()
    }

    private mutating func drop(_ lines: Set<String>) {
        guard !lines.isEmpty else { return }
        events.removeAll { lines.contains(TranscriptLog.line(of: $0.id)) }
        reindex()
    }

    private mutating func reindex() {
        results = [:]
        toolUseIds = []
        for event in events {
            if event.kind == .toolResult, !event.toolUseId.isEmpty { results[event.toolUseId] = event }
            if event.kind == .toolUse, !event.toolUseId.isEmpty { toolUseIds.insert(event.toolUseId) }
        }
    }

    static func line(of id: String) -> String {
        id.split(separator: ":", maxSplits: 1).first.map(String.init) ?? id
    }

    public enum Merge: Equatable, Sendable {
        case continued(added: Int)
        case replaced
    }

    @discardableResult
    public mutating func merge(backlog: [SessionEvent], earlier: Bool) -> Merge {
        let anchor = events.last?.id
        if let anchor, let index = backlog.firstIndex(where: { $0.id == anchor }) {
            var added = 0
            for event in backlog[backlog.index(after: index)...] where add(event) { added += 1 }
            return .continued(added: added)
        }
        if events.isEmpty == false, backlog.isEmpty {
            return .continued(added: 0)
        }
        var fresh = TranscriptLog(events: backlog)
        fresh.earlierAvailable = earlier
        self = fresh
        return .replaced
    }

    public var lastActivity: Date? {
        events.last?.time
    }

    public var currentActivity: SessionEvent? {
        for event in events.reversed() {
            if event.kind == .toolUse, !event.toolUseId.isEmpty, results[event.toolUseId] == nil { return event }
            if event.kind == .user || event.kind == .assistant { return nil }
            if event.kind == .notice, event.text == "Interrupted" { return nil }
        }
        return nil
    }

    public static let planTool = "ExitPlanMode"

    static func isPlanFile(_ path: String) -> Bool {
        guard let slash = path.lastIndex(of: "/") else { return false }
        let file = path[path.index(after: slash)...]
        return path[..<slash].hasSuffix("/.claude/plans") && file.count > 3 && file.hasSuffix(".md")
    }

    public func proposedPlan(for tool: SessionEvent) -> String {
        guard tool.tool == Self.planTool else { return "" }
        let given = ToolInput.string(tool.input, "plan").trimmingCharacters(in: .whitespacesAndNewlines)
        if !given.isEmpty { return given }
        var plan: String?
        for event in events where event.kind == .toolUse && (event.tool == "Write" || event.tool == "Edit") {
            guard let fields = ToolInput.object(event.input), let path = fields["file_path"] as? String, Self.isPlanFile(path) else { continue }
            if event.tool == "Write" {
                plan = fields["content"] as? String
                continue
            }
            guard let known = plan, let old = fields["old_string"] as? String, let new = fields["new_string"] as? String, !old.isEmpty else { continue }
            if fields["replace_all"] as? Bool == true {
                plan = known.replacingOccurrences(of: old, with: new)
            } else if let range = known.range(of: old) {
                plan = known.replacingCharacters(in: range, with: new)
            }
        }
        return plan?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
    }

    public func pendingQuestion(working: Bool) -> (event: SessionEvent, questions: [Question])? {
        guard working, let event = currentActivity, ToolKind(tool: event.tool) == .question, let questions = Question.parse(event.input) else { return nil }
        return (event, questions)
    }

    public func pendingLogin(working: Bool) -> SessionEvent? {
        guard working, let event = currentActivity, ToolKind(tool: event.tool) == .login else { return nil }
        return event
    }

    public func pendingSecretTool(working: Bool) -> SessionEvent? {
        guard working, let event = currentActivity, event.tool.hasPrefix("mcp__"), event.tool.hasSuffix("__request_secret") else { return nil }
        return event
    }

    public func pendingAppTool(working: Bool) -> SessionEvent? {
        guard working, let event = currentActivity, event.tool.hasPrefix("mcp__"), event.tool.hasSuffix("__connect_app") else { return nil }
        return event
    }

    public var userPrompts: [String] {
        var prompts: [String] = []
        for event in events where event.kind == .user && !event.text.isEmpty && prompts.last != event.text {
            prompts.append(event.text)
        }
        return prompts
    }

    public var endsUnfinished: Bool {
        guard let last = events.last(where: { $0.kind != .notice }) else { return false }
        return last.kind == .user || last.kind == .toolUse || last.kind == .toolResult
    }

    public func items(working: Bool) -> [TranscriptItem] {
        var items: [TranscriptItem] = []
        items.reserveCapacity(events.count / 2 + 1)
        var group: [ToolCall] = []
        var groupStart: SessionEvent?

        func flush() {
            if let start = groupStart, !group.isEmpty {
                items.append(TranscriptItem(id: start.id, time: start.time, content: .tools(group)))
            }
            group = []
            groupStart = nil
        }

        for event in events {
            switch event.kind {
            case .toolUse:
                let result = event.toolUseId.isEmpty ? nil : results[event.toolUseId]
                let status: ToolStatus
                if let result, TranscriptLog.declinedByUser(result.text) {
                    status = .idle
                } else if let result {
                    status = result.isError || TranscriptLog.reportsFailure(result.text) ? .error : .done
                } else {
                    status = working ? .running : .idle
                }
                if groupStart == nil { groupStart = event }
                group.append(ToolCall(id: event.id, toolUseId: event.toolUseId, tool: event.tool, input: event.input, result: result?.text, resultTruncated: result?.truncated ?? false, status: status, images: result?.images ?? []))
            case .toolResult:
                continue
            case .user:
                flush()
                let text = TranscriptLog.trimmed(event.text)
                guard !text.isEmpty || !event.images.isEmpty else { continue }
                items.append(TranscriptItem(id: event.id, time: event.time, content: .user(text: text, images: event.images, from: TranscriptLog.sender(event.from))))
            case .assistant:
                let text = TranscriptLog.trimmed(event.text)
                guard !text.isEmpty else { continue }
                flush()
                items.append(TranscriptItem(id: event.id, time: event.time, content: .assistant(text: text)))
            case .notice:
                flush()
                let text = TranscriptLog.trimmed(event.text)
                guard !text.isEmpty else { continue }
                items.append(TranscriptItem(id: event.id, time: event.time, content: .notice(text: text)))
            default:
                continue
            }
        }
        flush()
        return items
    }

    static func trimmed(_ text: String) -> String {
        guard let first = text.first, let last = text.last else { return text }
        if first.isWhitespace || last.isWhitespace { return text.trimmingCharacters(in: .whitespacesAndNewlines) }
        return text
    }

    static let declinedToolText = "The user doesn't want to proceed with this tool use."

    static func declinedByUser(_ text: String) -> Bool {
        text.drop(while: { $0.isWhitespace }).hasPrefix(declinedToolText)
    }

    static func reportsFailure(_ text: String) -> Bool {
        let trimmed = text.drop(while: { $0.isWhitespace })
        guard trimmed.hasPrefix("{\"success\":false") else { return false }
        return (ToolInput.object(String(trimmed))?["success"] as? Bool) == false
    }

    public static func sender(_ from: MessageFrom?) -> String {
        guard let from else { return "" }
        switch from.kind {
        case "reminder": return "from reminder"
        case "routine":
            let title = !from.sender.isEmpty && from.sender != from.routine ? from.sender : (from.routine.isEmpty ? "" : humanName(from.routine))
            return title.isEmpty ? "from a routine" : "from routine · \(title)"
        case "slack": return from.sender.isEmpty ? "from Slack" : "from Slack · \(from.sender)"
        case "session": return from.sender.isEmpty ? "Message from another session" : "Message from \(from.sender)"
        default:
            if !from.sender.isEmpty { return "from \(from.sender)" }
            return from.kind == "api" ? "from the API" : ""
        }
    }

    static func humanName(_ name: String) -> String {
        let words = name.split(whereSeparator: { $0 == "-" || $0 == "_" }).joined(separator: " ")
        guard let first = words.first else { return name }
        return first.uppercased() + words.dropFirst()
    }
}
