import Foundation

public struct SessionAlert: Sendable, Equatable {
    public enum Reason: String, Sendable {
        case needsYou = "needs you"
        case finished
    }

    public var key: SessionKey
    public var reason: Reason
    public var title: String
    public var body: String
    public var sandboxName: String

    public var threadIdentifier: String { key.sandboxId + "/" + key.sessionId }
}

public struct SessionWatch: Codable, Sendable, Equatable {
    public var activities: [String: String]

    public init(activities: [String: String] = [:]) {
        self.activities = activities
    }

    public init(_ sessions: [ClaudeSession]) {
        var activities: [String: String] = [:]
        for session in sessions { activities[SessionWatch.id(session)] = session.activity.rawValue }
        self.activities = activities
    }

    static func id(_ session: ClaudeSession) -> String {
        session.sandboxId + "/" + session.id
    }

    public func alerts(for sessions: [ClaudeSession]) -> [SessionAlert] {
        sessions.compactMap { session in
            guard let before = activities[SessionWatch.id(session)], before == SessionActivity.working.rawValue, !session.attached else { return nil }
            let reason: SessionAlert.Reason
            switch session.activity {
            case .needsYou: reason = .needsYou
            case .idle, .stopped: reason = .finished
            default: return nil
            }
            let detail: String
            switch reason {
            case .needsYou: detail = session.preview
            case .finished: detail = ToolInput.oneLine(Markdown.plainText(session.lastMessage), max: 180)
            }
            let lead = "Claude \(reason.rawValue) · \(session.sandboxName)"
            return SessionAlert(key: session.key, reason: reason, title: session.displayTitle, body: detail.isEmpty ? lead : lead + "\n" + detail, sandboxName: session.sandboxName)
        }
    }
}

public enum SessionLink {
    public static func parse(_ url: URL) -> (sandboxName: String, sessionId: String)? {
        var parts = url.pathComponents.filter { $0 != "/" }
        if url.scheme == "ent", let host = url.host { parts.insert(host, at: 0) }
        guard let index = parts.firstIndex(of: "sandboxes"), parts.count > index + 3, parts[index + 2] == "sessions" else { return nil }
        return (parts[index + 1], parts[index + 3])
    }
}
