import Foundation

public enum ToolKind: String, Sendable {
    case bash, screenshot, edit, write, read, search, todo, question, login, report, agent, web, message, other

    public init(tool: String) {
        if tool.range(of: "screenshot", options: .caseInsensitive) != nil {
            self = .screenshot
            return
        }
        if tool.hasSuffix("__request_login") {
            self = .login
            return
        }
        if tool.hasPrefix("mcp__"), tool.hasSuffix("__report_run") {
            self = .report
            return
        }
        switch tool {
        case "Bash", "BashOutput", "KillShell": self = .bash
        case "Edit", "MultiEdit", "NotebookEdit": self = .edit
        case "Write": self = .write
        case "Read": self = .read
        case "Grep", "Glob", "LS", "ToolSearch": self = .search
        case "TodoWrite": self = .todo
        case "AskUserQuestion": self = .question
        case "Task", "Agent": self = .agent
        case "WebFetch", "WebSearch": self = .web
        case "SendMessage": self = .message
        default: self = .other
        }
    }

    public var symbol: String {
        switch self {
        case .bash: "terminal"
        case .screenshot: "camera.viewfinder"
        case .edit: "pencil"
        case .write: "doc.badge.plus"
        case .read: "doc.text"
        case .search: "magnifyingglass"
        case .todo: "checklist"
        case .question: "questionmark.bubble"
        case .login: "person.badge.key"
        case .report: "flag.checkered"
        case .agent: "person.2"
        case .web: "globe"
        case .message: "paperplane"
        case .other: "wrench.and.screwdriver"
        }
    }
}

public enum ToolInput {
    static let summaryKeys = ["command", "file_path", "path", "notebook_path", "pattern", "url", "query", "description", "prompt", "skill", "subject", "content"]

    public static func object(_ input: String) -> [String: Any]? {
        guard let data = input.data(using: .utf8), let value = try? JSONSerialization.jsonObject(with: data) else { return nil }
        return value as? [String: Any]
    }

    public static func string(_ input: String, _ key: String) -> String {
        (object(input)?[key] as? String) ?? ""
    }

    public static func messageRecipient(_ input: String) -> String {
        let to = string(input, "to")
        if to.isEmpty { return "" }
        if to.hasPrefix("uds:") { return "another session" }
        let name = oneLine(to)
        guard let open = name.range(of: " [", options: .backwards), name.hasSuffix("]") else { return name }
        let digits = name[open.upperBound..<name.index(before: name.endIndex)]
        guard !digits.isEmpty, digits.allSatisfy(\.isASCII), digits.allSatisfy(\.isNumber) else { return name }
        return String(name[..<open.lowerBound]).trimmingCharacters(in: .whitespaces)
    }

    public static func shortenPath(_ path: String) -> String {
        guard path.hasPrefix("/home/") else { return path }
        let rest = path.dropFirst("/home/".count)
        guard let slash = rest.firstIndex(of: "/") else { return "~" }
        return "~" + rest[slash...]
    }

    public static func oneLine(_ value: String, max: Int = 160) -> String {
        let line = value.split(whereSeparator: { $0.isWhitespace }).joined(separator: " ")
        return line.count > max ? String(line.prefix(max - 1)) + "…" : line
    }

    public static func summary(_ input: String) -> String {
        guard !input.isEmpty else { return "" }
        guard let record = object(input) else { return oneLine(input) }
        for key in summaryKeys {
            if let value = record[key] as? String, !value.trimmingCharacters(in: .whitespaces).isEmpty {
                return oneLine(key.hasSuffix("path") ? shortenPath(value) : value)
            }
        }
        for key in record.keys.sorted() {
            if let value = record[key] as? String, !value.trimmingCharacters(in: .whitespaces).isEmpty {
                return oneLine(value)
            }
        }
        return ""
    }

    public static func path(_ input: String) -> String {
        guard let record = object(input) else { return "" }
        for key in ["file_path", "path", "notebook_path"] {
            if let value = record[key] as? String { return shortenPath(value) }
        }
        return ""
    }

    public static func pretty(_ input: String) -> String {
        guard let data = input.data(using: .utf8),
              let value = try? JSONSerialization.jsonObject(with: data),
              JSONSerialization.isValidJSONObject(value),
              let pretty = try? JSONSerialization.data(withJSONObject: value, options: [.prettyPrinted, .sortedKeys]) else { return input }
        return String(decoding: pretty, as: UTF8.self).replacingOccurrences(of: "\\/", with: "/")
    }
}

public enum ToolLabel {
    public static func name(_ tool: String) -> String {
        if let app = AppToolNames.shared.label(tool) { return app }
        guard tool.hasPrefix("mcp__") else { return tool.isEmpty ? "Tool" : tool }
        let body = tool.dropFirst("mcp__".count)
        guard let separator = body.range(of: "__") else { return tool }
        var server = String(body[..<separator.lowerBound])
        var name = String(body[separator.upperBound...])
        if ["ent", "plugin_ent_ent"].contains(server) { server = "ent" }
        if name.hasPrefix(server + "_") { name = String(name.dropFirst(server.count + 1)) }
        return "\(server) \(name.replacingOccurrences(of: "_", with: " "))"
    }

    static func routinePhrase(tool: String, running: Bool) -> String? {
        let parts = tool.components(separatedBy: "__")
        guard parts.count == 3, parts[0] == "mcp", ["ent", "plugin_ent_ent"].contains(parts[1]) else { return nil }
        switch parts[2] {
        case "schedule": return running ? "Setting a reminder" : "Set a reminder"
        case "create_routine": return running ? "Making a routine" : "Made a routine"
        default: return nil
        }
    }

    static func ownLoginPhrase(tool: String, input: String, running: Bool) -> String? {
        let parts = tool.components(separatedBy: "__")
        guard parts.count == 3, parts[0] == "mcp", ["ent", "plugin_ent_ent"].contains(parts[1]) else { return nil }
        let site = ToolInput.string(input, "site")
        let forSite = site.isEmpty ? "" : " for \(site)"
        switch parts[2] {
        case "create_login": return "\(running ? "Creating" : "Created") a login\(forSite)"
        case "save_login": return "\(running ? "Saving" : "Saved") a login\(forSite)"
        case "fill_secret": return running ? "Typing a saved login" : "Typed a saved login"
        default: return nil
        }
    }

    public static func phrase(tool: String, input: String, running: Bool) -> String {
        if tool == TranscriptLog.planTool { return running ? "Waiting for you to approve the plan" : "Proposed a plan" }
        if let routine = routinePhrase(tool: tool, running: running) { return routine }
        let path = ToolInput.path(input)
        let file = path.split(separator: "/").last.map(String.init) ?? path
        switch ToolKind(tool: tool) {
        case .screenshot: return running ? "Taking screenshot" : "Took screenshot"
        case .bash:
            let description = ToolInput.string(input, "description")
            return description.isEmpty ? (running ? "Running command" : "Ran command") : description
        case .edit: return "\(running ? "Editing" : "Edited") \(file.isEmpty ? "file" : file)"
        case .write: return "\(running ? "Writing" : "Wrote") \(file.isEmpty ? "file" : file)"
        case .read: return "\(running ? "Reading" : "Read") \(file.isEmpty ? "file" : file)"
        case .search: return "\(running ? "Searching" : "Searched") \(ToolInput.summary(input))".trimmingCharacters(in: .whitespaces)
        case .todo: return running ? "Updating plan" : "Updated plan"
        case .question: return running ? "Waiting for your answer" : "Asked a question"
        case .login:
            let site = ToolInput.string(input, "site")
            return running ? "Waiting for you to sign in to \(site.isEmpty ? "a site" : site)" : "Asked you to sign in to \(site.isEmpty ? "a site" : site)"
        case .report: return running ? "Reporting the run" : "Reported the run"
        case .agent:
            let description = ToolInput.string(input, "description")
            return description.isEmpty ? (running ? "Running subagent" : "Ran subagent") : description
        case .web: return "\(running ? "Fetching" : "Fetched") \(ToolInput.summary(input))".trimmingCharacters(in: .whitespaces)
        case .message:
            let to = ToolInput.messageRecipient(input)
            return to.isEmpty ? (running ? "Sending a message" : "Sent a message") : "\(running ? "Sending" : "Sent") a message to \(to)"
        case .other:
            if tool.hasPrefix("mcp__"), tool.hasSuffix("__request_secret") {
                let name = ToolInput.string(input, "name")
                let shown = name.isEmpty ? "a secret" : name
                return running ? "Waiting for you to paste \(shown)" : "Asked you for \(shown)"
            }
            if tool.hasPrefix("mcp__"), tool.hasSuffix("__connect_app") {
                let app = ToolInput.string(input, "app")
                let shown = app.isEmpty ? "an app" : app
                return running ? "Waiting for you to connect \(shown)" : "Asked you to connect \(shown)"
            }
            if let own = ownLoginPhrase(tool: tool, input: input, running: running) { return own }
            if let app = AppToolNames.shared.label(tool) { return app }
            return "\(running ? "Running" : "Ran") \(name(tool))"
        }
    }
}
