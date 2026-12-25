import Foundation

public struct SettingsSearchEntry: Sendable, Equatable, Identifiable {
    public var id: String
    public var label: String
    public var keywords: [String]

    public init(id: String, label: String, keywords: [String]) {
        self.id = id
        self.label = label
        self.keywords = keywords
    }
}

public enum SettingsSearch {
    public static let account = "account"
    public static let claude = "claude"
    public static let sessionModel = "session-model"
    public static let environment = "env"
    public static let git = "git"
    public static let github = "github"
    public static let notifications = "notifications"
    public static let appearance = "appearance"
    public static let apps = "apps"
    public static let logins = "logins"
    public static let autoStop = "auto-stop"

    public static let sections: [SettingsSearchEntry] = [
        SettingsSearchEntry(id: account, label: "Account", keywords: ["profile", "sign out", "log out", "username"]),
        SettingsSearchEntry(id: github, label: "GitHub", keywords: ["repositories", "repos", "clone", "organization", "github app", "pull requests", "webhook"]),
        SettingsSearchEntry(id: claude, label: "Claude Code", keywords: ["claude accounts", "subscription", "usage limits", "switch accounts", "anthropic", "login"]),
        SettingsSearchEntry(id: notifications, label: "Notifications", keywords: ["push", "alerts", "turn off", "mute"]),
        SettingsSearchEntry(id: sessionModel, label: "Session model", keywords: ["default model", "opus", "sonnet", "haiku", "model"]),
        SettingsSearchEntry(id: git, label: "Git identity", keywords: ["commit author", "name", "email", "git config"]),
        SettingsSearchEntry(id: autoStop, label: "Auto-stop", keywords: ["idle", "sleep", "shut down", "cost", "stop sandboxes"]),
        SettingsSearchEntry(id: environment, label: "Environment", keywords: ["env", "environment variables", "variables", "secrets", "keys"]),
        SettingsSearchEntry(id: appearance, label: "Appearance", keywords: ["theme", "dark mode", "light mode"]),
        SettingsSearchEntry(id: apps, label: "Apps", keywords: ["connected apps", "connect", "integrations", "mcp", "slack", "linear", "notion"]),
        SettingsSearchEntry(id: logins, label: "Password manager", keywords: ["passwords", "saved logins", "credentials", "sign in to websites"]),
    ]

    public static func entries(pages: [PageRef]) -> [SettingsSearchEntry] {
        sections + pages.map { SettingsSearchEntry(id: $0.id, label: $0.displayTitle, keywords: $0.keywords) }
    }

    public static func normalize(_ query: String) -> String {
        query.trimmingCharacters(in: .whitespacesAndNewlines).lowercased().split(whereSeparator: \.isWhitespace).joined(separator: " ")
    }

    public static func matches(_ query: String, pages: [PageRef] = []) -> [SettingsSearchEntry]? {
        let wanted = normalize(query)
        guard !wanted.isEmpty else { return nil }
        let all = entries(pages: pages)
        let found = all
            .enumerated()
            .compactMap { order, entry in rank(entry, wanted).map { (entry, order, $0) } }
            .sorted { $0.2 != $1.2 ? $0.2 < $1.2 : $0.1 < $1.1 }
            .map(\.0)
        guard wanted.count >= 3, "settings".hasPrefix(wanted) else { return found }
        let foundIds = Set(found.map(\.id))
        return found + all.filter { !foundIds.contains($0.id) }
    }

    public static func noMatch(_ query: String) -> String {
        "No settings match \u{201C}\(query.trimmingCharacters(in: .whitespacesAndNewlines))\u{201D}"
    }

    static func rank(_ entry: SettingsSearchEntry, _ query: String) -> Int? {
        let label = entry.label.lowercased()
        let words = label.split(whereSeparator: { $0 == " " || $0 == "-" }).map(String.init)
        if words.contains(query) || label == query { return 0 }
        if startsAWord(entry.label, query) { return 1 }
        if entry.keywords.contains(where: { startsAWord($0, query) }) { return 2 }
        return nil
    }

    static func startsAWord(_ text: String, _ query: String) -> Bool {
        let haystack = text.lowercased()
        return haystack.hasPrefix(query) || haystack.contains(" " + query) || haystack.contains("-" + query)
    }
}
