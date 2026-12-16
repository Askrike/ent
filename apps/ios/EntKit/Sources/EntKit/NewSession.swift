import Foundation
import Observation

public struct ModelChoice: Identifiable, Hashable, Sendable {
    public var value: String
    public var label: String
    public var id: String { value }

    public init(value: String, label: String) {
        self.value = value
        self.label = label
    }

    public static let models = [
        ModelChoice(value: "claude-fable-5-2", label: "Fable 5.2"),
        ModelChoice(value: "claude-opus-5-5", label: "Opus 5.5"),
        ModelChoice(value: "claude-sonnet-5-5", label: "Sonnet 5.5"),
        ModelChoice(value: "claude-haiku-5-5", label: "Haiku 5.5")
    ]

    public static let accountDefault = ModelChoice(value: "", label: "Claude's default")

    static let families = ["fable", "opus", "sonnet", "haiku"]

    static func familyName(_ model: String) -> String? {
        let lower = model.lowercased()
        return families.first { family in
            var searchStart = lower.startIndex
            while let range = lower.range(of: family, range: searchStart..<lower.endIndex) {
                let before = range.lowerBound == lower.startIndex ? nil : lower[lower.index(before: range.lowerBound)]
                let after = range.upperBound == lower.endIndex ? nil : lower[range.upperBound]
                if !(before?.isLetter ?? false), !(after?.isLetter ?? false) { return true }
                searchStart = range.upperBound
            }
            return false
        }
    }

    public static func choice(_ model: String) -> String {
        let trimmed = model.trimmingCharacters(in: .whitespaces)
        guard !trimmed.isEmpty else { return "" }
        guard let family = familyName(trimmed) else { return trimmed }
        return models.first { $0.value.contains(family) }?.value ?? trimmed
    }

    public static func label(_ model: String) -> String {
        if model.isEmpty { return accountDefault.label }
        if let known = models.first(where: { $0.value == model }) { return known.label }
        guard let family = familyName(model), let known = models.first(where: { $0.value.contains(family) }) else { return model }
        return model.lowercased() == family ? known.label : "\(known.label) · \(model)"
    }

    public static func subagentLabel(_ model: String) -> String {
        model.isEmpty ? "Subagents as usual" : "\(label(model)) subagents"
    }

    public static func sessionChoices(defaultModel: String?) -> [ModelChoice] {
        let current = defaultModel.map(choice)
        var choices = models.map { option in
            ModelChoice(value: option.value, label: option.value == current ? "\(option.label) (default)" : option.label)
        }
        guard let current else { return choices + [accountDefault] }
        if !models.contains(where: { $0.value == current }) {
            choices.append(current.isEmpty ? accountDefault : ModelChoice(value: "", label: "\(label(current)) (default)"))
        }
        return choices
    }

    public static func subagentChoices(defaultModel: String?) -> [ModelChoice] {
        let current = defaultModel.map(choice)
        return ([""] + models.map(\.value)).map { value in
            ModelChoice(value: value, label: value == current ? "\(subagentLabel(value)) (default)" : subagentLabel(value))
        }
    }

    public static func settingsChoices(current: String) -> [ModelChoice] {
        var choices = models + [accountDefault]
        if !choices.contains(where: { $0.value == current }) { choices.append(ModelChoice(value: current, label: label(current))) }
        return choices
    }

    public static func switchChoices(current: String) -> [ModelChoice] {
        let selected = choice(current)
        var choices = models
        if !selected.isEmpty, !choices.contains(where: { $0.value == selected }) { choices.append(ModelChoice(value: selected, label: label(selected))) }
        return choices
    }

    public static func version(_ model: String) -> String {
        let lower = model.lowercased()
        for family in families {
            guard let range = lower.range(of: family + "-") else { continue }
            let parts = String(lower[range.upperBound...]).components(separatedBy: "-")
            let numbers = parts.prefix(2).prefix { $0.count <= 2 && !$0.isEmpty && $0.allSatisfy(\.isNumber) }
            guard let major = numbers.first else { return family.capitalized }
            let minor = numbers.dropFirst().first.map { ".\($0)" } ?? ""
            return "\(family.capitalized) \(major)\(minor)"
        }
        return model
    }
}

@MainActor
@Observable
public final class NewSessionModel {
    public let account: Account
    public var sandboxId: String?
    public var prompt = ""
    public var folder = ""
    public var model = "" {
        didSet { modelTouched = true }
    }
    public var subagentModel = "" {
        didSet { subagentModelTouched = true }
    }
    public private(set) var defaultModel: String?
    public private(set) var defaultSubagentModel: String?
    @ObservationIgnored private var modelTouched = false
    @ObservationIgnored private var subagentModelTouched = false
    public private(set) var folders: [String] = []
    public private(set) var home = "/home/user"
    public private(set) var loadingFolders = false
    public private(set) var starting = false
    public private(set) var startingSandbox = false
    public private(set) var failure: ShownError?
    public var error: String? { failure?.message }
    @ObservationIgnored private var folderTask: Task<Void, Never>?

    public init(account: Account, sandboxId: String? = nil) {
        self.account = account
        self.sandboxId = sandboxId ?? NewSessionModel.defaultSandbox(in: account)
    }

    public static func defaultSandbox(in account: Account) -> String? {
        let running = account.sandboxes.filter { $0.state == .running }
        let recent = account.sessions.filter { session in running.contains { $0.id == session.sandboxId } }.max { $0.sortDate < $1.sortDate }
        return recent?.sandboxId ?? running.first?.id ?? account.sandboxes.first?.id
    }

    public var modelChoices: [ModelChoice] {
        ModelChoice.sessionChoices(defaultModel: defaultModel)
    }

    public var subagentChoices: [ModelChoice] {
        ModelChoice.subagentChoices(defaultModel: defaultSubagentModel)
    }

    public func loadDefaults() async {
        guard defaultModel == nil, let settings = try? await account.client.integrations().sessionModel else { return }
        defaultModel = settings.model
        defaultSubagentModel = settings.subagentModel
        if !modelTouched {
            model = ModelChoice.choice(settings.model)
            modelTouched = false
        }
        if !subagentModelTouched {
            subagentModel = ModelChoice.choice(settings.subagentModel)
            subagentModelTouched = false
        }
    }

    public var sandbox: Sandbox? {
        sandboxId.flatMap { account.sandbox($0) }
    }

    public var choices: [Sandbox] {
        account.sandboxes.filter { $0.state != .deleting }.sorted { lhs, rhs in
            if (lhs.state == .running) != (rhs.state == .running) { return lhs.state == .running }
            return lhs.name.localizedStandardCompare(rhs.name) == .orderedAscending
        }
    }

    public var canStart: Bool {
        !prompt.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty && sandbox?.state == .running && !starting
    }

    public func selectSandbox(_ id: String) {
        sandboxId = id
        folder = ""
        folders = []
        loadFolders()
    }

    public func loadFolders() {
        folderTask?.cancel()
        guard let sandbox, sandbox.state == .running else { return }
        loadingFolders = true
        folderTask = Task { [weak self] in
            guard let self else { return }
            defer { self.loadingFolders = false }
            if let result = try? await self.account.client.folders(sandboxId: sandbox.id), !Task.isCancelled {
                self.home = result.home
                self.folders = result.folders
            }
        }
    }

    public func startSandbox() async {
        guard let sandbox else { return }
        failure = nil
        startingSandbox = true
        defer { startingSandbox = false }
        do {
            try await account.start(sandbox)
            for _ in 0..<90 {
                if account.sandbox(sandbox.id)?.state == .running { break }
                try await Task.sleep(for: .seconds(2))
                if let fresh = try? await account.client.sandbox(sandbox.id) {
                    account.upsert(fresh)
                }
            }
            loadFolders()
        } catch {
            failure = ShownError(error)
        }
    }

    public func start() async -> ClaudeSession? {
        guard let sandbox, canStart else { return nil }
        starting = true
        failure = nil
        defer { starting = false }
        do {
            let session = try await account.client.startSession(
                sandboxId: sandbox.id,
                prompt: prompt.trimmingCharacters(in: .whitespacesAndNewlines),
                cwd: folder.isEmpty ? nil : folder,
                model: model.isEmpty ? nil : model,
                subagentModel: subagentModel.isEmpty ? nil : subagentModel
            )
            var shown = session
            if shown.sandboxId.isEmpty { shown.sandboxId = sandbox.id }
            if shown.sandboxName.isEmpty { shown.sandboxName = sandbox.name }
            if shown.firstPrompt.isEmpty { shown.firstPrompt = prompt }
            shown.starting = shown.starting || !shown.running
            account.insert(shown)
            account.refreshSessions(sandboxId: sandbox.id, delay: .seconds(2))
            prompt = ""
            return shown
        } catch {
            failure = ShownError(error)
            return nil
        }
    }

    public func folderLabel(_ path: String) -> String {
        if path.isEmpty { return "Home" }
        if path.hasPrefix(home + "/") { return String(path.dropFirst(home.count + 1)) }
        return ToolInput.shortenPath(path)
    }
}
