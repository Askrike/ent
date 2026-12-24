import Foundation

public enum SessionActivity: String, Sendable, Hashable {
    case needsYou, working, starting, idle, stopped, archived

    public init(_ session: ClaudeSession) {
        if session.archived {
            self = .archived
        } else if session.running && (!session.signIn.isEmpty || !session.secret.isEmpty || (session.waiting && !session.working)) {
            self = .needsYou
        } else if session.starting {
            self = .starting
        } else if !session.running {
            self = .stopped
        } else if session.working || (!session.waiting && session.pending > 0) {
            self = .working
        } else {
            self = .idle
        }
    }

    public var label: String {
        switch self {
        case .needsYou: "Needs you"
        case .working: "Working"
        case .starting: "Starting"
        case .idle: "Ready"
        case .stopped: "Ready"
        case .archived: "Archived"
        }
    }
}

public extension ClaudeSession {
    var activity: SessionActivity { SessionActivity(self) }

    var displayTitle: String {
        let named = ToolInput.oneLine(title, max: 120)
        if !named.isEmpty { return named }
        for prompt in [firstPrompt, lastPrompt] {
            let line = ToolInput.oneLine(prompt, max: 120)
            if !line.isEmpty, line != "/clear" { return line }
        }
        return "Session \(id.prefix(8))"
    }

    var preview: String {
        if !signIn.isEmpty { return "Sign in to \(signIn)" }
        if !secret.isEmpty { return "Paste \(secret)" }
        if activity == .needsYou, !waitingFor.trimmingCharacters(in: .whitespaces).isEmpty { return ToolInput.oneLine(waitingFor, max: 200) }
        let message = ToolInput.oneLine(Markdown.plainText(lastMessage), max: 200)
        if !message.isEmpty { return message }
        return ToolInput.oneLine(lastPrompt, max: 200)
    }

    var sortDate: Date {
        lastReplyAt ?? updatedAt ?? startedAt ?? .distantPast
    }

    var folderName: String {
        guard !cwd.isEmpty else { return "" }
        let short = ToolInput.shortenPath(cwd)
        return short == "~" ? "" : short
    }
}

public struct InboxSection: Sendable, Identifiable, Equatable {
    public enum Kind: String, Sendable {
        case needsYou, working, recent, archived
    }

    public var kind: Kind
    public var sessions: [ClaudeSession]
    public var id: String { kind.rawValue }

    public var title: String {
        switch kind {
        case .needsYou: "Needs you"
        case .working: "Working"
        case .recent: "Recent"
        case .archived: "Archived"
        }
    }
}

public enum Inbox {
    public static func sections(_ sessions: [ClaudeSession], query: String = "", sandboxId: String? = nil, includeArchived: Bool = false) -> [InboxSection] {
        let needle = query.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        let visible = sessions.filter { session in
            if let sandboxId, session.sandboxId != sandboxId { return false }
            if !includeArchived, session.archived { return false }
            guard !needle.isEmpty else { return true }
            return [session.displayTitle, session.sandboxName, session.lastMessage, session.firstPrompt, session.cwd].contains { $0.lowercased().contains(needle) }
        }
        let known = Set(visible.map(\.id))
        let roots = needle.isEmpty ? visible.filter { $0.parentId.isEmpty || !known.contains($0.parentId) } : visible
        var needsYou: [ClaudeSession] = []
        var working: [ClaudeSession] = []
        var recent: [ClaudeSession] = []
        var archived: [ClaudeSession] = []
        for session in roots {
            switch session.activity {
            case .needsYou: needsYou.append(session)
            case .working, .starting: working.append(session)
            case .archived: archived.append(session)
            default: recent.append(session)
            }
        }
        needsYou.sort { $0.sortDate > $1.sortDate }
        working.sort { ($0.startedAt ?? .distantPast, $0.id) > ($1.startedAt ?? .distantPast, $1.id) }
        recent.sort { $0.sortDate > $1.sortDate }
        archived.sort { $0.sortDate > $1.sortDate }
        return [
            InboxSection(kind: .needsYou, sessions: needsYou),
            InboxSection(kind: .working, sessions: working),
            InboxSection(kind: .recent, sessions: recent),
            InboxSection(kind: .archived, sessions: archived)
        ].filter { !$0.sessions.isEmpty }
    }

    public static func children(of session: ClaudeSession, in sessions: [ClaudeSession]) -> [ClaudeSession] {
        sessions.filter { $0.parentId == session.id && !$0.archived }.sorted { $0.sortDate > $1.sortDate }
    }

    public static func badgeCount(_ sessions: [ClaudeSession]) -> Int {
        sessions.filter { $0.activity == .needsYou }.count
    }
}

public extension Markdown {
    static func plainText(_ source: String) -> String {
        var text = source
        for token in ["**", "__", "`", "~~"] {
            text = text.replacingOccurrences(of: token, with: "")
        }
        var output = ""
        output.reserveCapacity(text.count)
        var index = text.startIndex
        while index < text.endIndex {
            let character = text[index]
            if character == "[", let close = text[index...].firstIndex(of: "]"), text.index(after: close) < text.endIndex, text[text.index(after: close)] == "(", let end = text[close...].firstIndex(of: ")") {
                output += text[text.index(after: index)..<close]
                index = text.index(after: end)
                continue
            }
            if character == "#", output.isEmpty || output.last == "\n" {
                index = text[index...].firstIndex(where: { $0 != "#" && $0 != " " }) ?? text.endIndex
                continue
            }
            output.append(character)
            index = text.index(after: index)
        }
        return output
    }
}

public extension ClaudeSession {
    /// Labels for a session picker, as the dashboard's routine dialog does: a title listed more than once gets when its session started,
    /// such as today 02:10, so run sessions of one routine can be told apart, and the session id when two started in the same minute.
    static func choiceLabels(_ sessions: [ClaudeSession], timeZone: TimeZone = .current, now: Date = Date()) -> [String: String] {
        let titles = sessions.map { "\($0.displayTitle) · \($0.sandboxName)" }
        var counts: [String: Int] = [:]
        for title in titles { counts[title, default: 0] += 1 }
        let labels = zip(sessions, titles).map { session, title in
            guard counts[title, default: 0] > 1, let started = session.startedAt else { return title }
            return "\(title) · \(whenLabel(started, timeZone: timeZone, now: now))"
        }
        var seen: [String: Int] = [:]
        for label in labels { seen[label, default: 0] += 1 }
        var result: [String: String] = [:]
        for (session, label) in zip(sessions, labels) {
            result[session.sandboxId + "/" + session.id] = seen[label, default: 0] > 1 ? "\(label) · \(session.id.prefix(8))" : label
        }
        return result
    }

    /// today 02:10, yesterday 22:05, Mon 09:00, Dec 3, 09:00: the dashboard's wording for a moment near now.
    static func whenLabel(_ date: Date, timeZone: TimeZone, now: Date) -> String {
        var calendar = Calendar(identifier: .gregorian)
        calendar.timeZone = timeZone
        let parts = calendar.dateComponents([.year, .hour, .minute], from: date)
        let time = String(format: "%02d:%02d", parts.hour ?? 0, parts.minute ?? 0)
        let offset = calendar.dateComponents([.day], from: calendar.startOfDay(for: now), to: calendar.startOfDay(for: date)).day ?? 0
        switch offset {
        case 0: return "today \(time)"
        case 1: return "tomorrow \(time)"
        case -1: return "yesterday \(time)"
        default: break
        }
        let formatter = DateFormatter()
        formatter.locale = Locale(identifier: "en_US_POSIX")
        formatter.timeZone = timeZone
        if offset > 1 && offset < 7 {
            formatter.dateFormat = "EEE"
            return "\(formatter.string(from: date)) \(time)"
        }
        formatter.dateFormat = parts.year == calendar.component(.year, from: now) ? "MMM d" : "MMM d, yyyy"
        return "\(formatter.string(from: date)), \(time)"
    }
}
