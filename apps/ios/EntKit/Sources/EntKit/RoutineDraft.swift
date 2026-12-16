import Foundation

public struct RoutineDraft: Sendable, Equatable {
    public enum Repeat: String, CaseIterable, Identifiable, Sendable {
        case once, daily, weekdays, weekly, interval
        public var id: String { rawValue }

        public var label: String {
            switch self {
            case .once: "Once"
            case .daily: "Every day"
            case .weekdays: "Weekdays"
            case .weekly: "Every week"
            case .interval: "Every few hours"
            }
        }
    }

    public enum Target: String, CaseIterable, Identifiable, Sendable {
        case sandbox, fork, template, session
        public var id: String { rawValue }

        public var label: String {
            switch self {
            case .sandbox: "In a sandbox"
            case .fork: "In a fresh copy of a sandbox"
            case .template: "In a new sandbox from a template"
            case .session: "Message an existing session"
            }
        }
    }

    public var title = ""
    public var prompt = ""
    public var repeatRule: Repeat = .daily
    public var hour = 9
    public var minute = 0
    public var weekday = 2
    public var onceAt = Date().addingTimeInterval(3600)
    public var everyHours = 4
    public var target: Target = .sandbox
    public var sandboxId = ""
    public var templateName = ""
    public var session: SessionRef?
    public var model = ""
    public var subagentModel = ""
    public var active = true

    public init() {}

    public var problem: String? {
        if prompt.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty { return "Write what Claude should do." }
        if repeatRule == .once, onceAt < Date() { return "Pick a time in the future." }
        if repeatRule == .interval, !(1...168).contains(everyHours) { return "Pick between 1 and 168 hours." }
        switch target {
        case .sandbox, .fork: return sandboxId.isEmpty ? "Pick a sandbox." : nil
        case .template: return templateName.isEmpty ? "Pick a template." : nil
        case .session: return session == nil ? "Pick the session to message." : nil
        }
    }

    public var cron: String? {
        switch repeatRule {
        case .daily: "\(minute) \(hour) * * *"
        case .weekdays: "\(minute) \(hour) * * 1-5"
        case .weekly: "\(minute) \(hour) * * \((weekday + 6) % 7)"
        default: nil
        }
    }

    public var shownTitle: String {
        let trimmed = title.trimmingCharacters(in: .whitespacesAndNewlines)
        return trimmed.isEmpty ? RoutineDraft.titleFromPrompt(prompt) : trimmed
    }

    public static func titleFromPrompt(_ prompt: String) -> String {
        let firstLine = prompt.trimmingCharacters(in: .whitespacesAndNewlines).split(whereSeparator: \.isNewline).first.map(String.init) ?? ""
        var sentence = firstLine
        if let end = firstLine.firstIndex(where: { ".!?".contains($0) }) { sentence = String(firstLine[..<end]) }
        let words = sentence.split(separator: " ")
        var clipped = ""
        for word in words {
            if clipped.count + word.count + 1 > 40 { break }
            clipped += clipped.isEmpty ? String(word) : " " + word
        }
        if clipped.isEmpty { clipped = String(sentence.prefix(40)) }
        guard let first = clipped.first else { return "" }
        return first.uppercased() + clipped.dropFirst()
    }

    struct TriggerInput: Encodable, Equatable {
        var kind: String
        var at: String?
        var cron: String?
        var every: String?
    }

    struct PlaceInput: Encodable, Equatable {
        var kind: String
        var sandbox: String?
        var template: String?
    }

    struct SessionInput: Encodable, Equatable {
        var sandboxId: String
        var sandboxName: String
        var claudeId: String
    }

    struct OptionsInput: Encodable, Equatable {
        var model: String?
        var subagentModel: String?
    }

    struct Input: Encodable, Equatable {
        var title: String
        var prompt: String
        var action: String
        var triggers: [TriggerInput]
        var timezone: String
        var place: PlaceInput?
        var session: SessionInput?
        var sessionOpts: OptionsInput?
        var status: String?
    }

    var trigger: TriggerInput {
        switch repeatRule {
        case .once: TriggerInput(kind: "once", at: JSON.formatDate(onceAt))
        case .interval: TriggerInput(kind: "interval", every: "\(everyHours)h")
        default: TriggerInput(kind: "cron", cron: cron)
        }
    }

    var options: OptionsInput {
        OptionsInput(model: model.isEmpty ? nil : model, subagentModel: subagentModel.isEmpty ? nil : subagentModel)
    }

    func input(timezone: String) -> Input {
        var input = Input(title: shownTitle, prompt: prompt.trimmingCharacters(in: .whitespacesAndNewlines), action: target == .session ? "message" : "start", triggers: [trigger], timezone: timezone, status: active ? nil : "paused")
        switch target {
        case .session:
            if let session { input.session = SessionInput(sandboxId: session.sandboxId, sandboxName: session.sandboxName, claudeId: session.claudeId) }
        case .template:
            input.place = PlaceInput(kind: "template", template: templateName)
            input.sessionOpts = options
        case .sandbox, .fork:
            input.place = PlaceInput(kind: target.rawValue, sandbox: sandboxId)
            input.sessionOpts = options
        }
        return input
    }
}
