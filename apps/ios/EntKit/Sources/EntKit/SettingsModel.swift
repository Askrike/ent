import Foundation
import Observation

@MainActor
@Observable
public final class SettingsModel {
    public let account: Account
    public private(set) var claudeAccounts: [ClaudeAccount] = []
    public private(set) var savingAutoSwitch = false
    public private(set) var savingAutoStop = false
    public private(set) var environment: [EnvVar] = []
    public private(set) var environmentFailed = false
    public private(set) var integrations: Integrations?
    public private(set) var links: [ServerLink] = []
    public private(set) var pages: [PageRef] = []
    public private(set) var loading = false
    public private(set) var refreshingUsage = false
    public private(set) var error: String?
    public var defaultModel = ""
    public var gitName = ""
    public var gitEmail = ""
    private var environmentChanges = 0
    private var reloadingEnvironment = false
    private var environmentChangedMeanwhile = false

    public var claudeSignedOut: Bool {
        !claudeAccounts.isEmpty && claudeAccounts.allSatisfy(\.signedOut)
    }

    public init(account: Account) {
        self.account = account
    }

    public func load() async {
        loading = true
        defer { loading = false }
        async let accounts = account.client.claudeAccounts()
        async let vars = account.client.environment()
        async let fetched = account.client.integrations()
        async let status = account.client.status()
        if let accounts = try? await accounts { claudeAccounts = accounts }
        if let status = try? await status {
            links = status.settingsLinks.filter { $0.url != nil }
            pages = status.pages.filter(\.isSettings)
        }
        do {
            environment = try await vars.sorted { $0.key < $1.key }
            environmentFailed = false
        } catch {
            environmentFailed = true
        }
        do {
            let value = try await fetched
            integrations = value
            defaultModel = ModelChoice.choice(value.sessionModel?.model ?? "")
            gitName = value.git.name
            gitEmail = value.git.email
        } catch {
            self.error = Account.describe(error)
        }
    }

    public func refreshUsage() async {
        refreshingUsage = true
        defer { refreshingUsage = false }
        do {
            claudeAccounts = try await account.client.claudeAccounts(refresh: true)
        } catch {
            self.error = Account.describe(error)
        }
    }

    public var autoSwitch: ClaudeAutoSwitch {
        integrations?.claudeAutoSwitch ?? ClaudeAutoSwitch(enabled: false)
    }

    public var autoSwitchHint: String {
        claudeAccounts.count < 2 ? "Needs a second account." : "At 90% of a limit, sandboxes move to the next account in the list. Drag to reorder."
    }

    public func lastSwitchText(now: Date = Date()) -> String? {
        guard let last = autoSwitch.lastSwitch else { return nil }
        func name(_ id: String) -> String {
            claudeAccounts.first { $0.id == id }?.displayName ?? "another account"
        }
        let when = last.at.map { " " + RelativeTime.ago($0, now: now) } ?? ""
        return "Switched from \(name(last.from)) to \(name(last.to))\(when), because \(last.reason)."
    }

    public func setAutoSwitch(_ enabled: Bool) async {
        let previous = autoSwitch
        integrations?.claudeAutoSwitch = ClaudeAutoSwitch(enabled: enabled)
        savingAutoSwitch = true
        defer { savingAutoSwitch = false }
        do {
            integrations?.claudeAutoSwitch = try await account.client.setClaudeAutoSwitch(enabled)
        } catch {
            integrations?.claudeAutoSwitch = previous
            self.error = Account.failure("Could not save the setting", error)
        }
    }

    public var autoStop: AutoStopSettings {
        integrations?.autoStop ?? AutoStopSettings()
    }

    public func setDefaultAutoStop(_ value: String) async {
        guard value != autoStop.selection, integrations != nil else { return }
        let previous = integrations?.autoStop
        integrations?.autoStop?.autoStop = value == AutoStop.defaultValue ? "" : value
        savingAutoStop = true
        defer { savingAutoStop = false }
        do {
            integrations?.autoStop = try await account.client.setDefaultAutoStop(value)
            await account.reload()
        } catch {
            integrations?.autoStop = previous
            self.error = Account.failure("Could not save auto-stop", error)
        }
    }

    public func moveClaudeAccounts(from source: IndexSet, to destination: Int) async {
        let previous = claudeAccounts
        let moving = source.map { previous[$0] }
        var next = previous.enumerated().filter { !source.contains($0.offset) }.map(\.element)
        let insertAt = destination - source.filter { $0 < destination }.count
        next.insert(contentsOf: moving, at: min(max(insertAt, 0), next.count))
        guard next != previous, let moved = source.first.map({ previous[$0] }), let position = next.firstIndex(where: { $0.id == moved.id }) else { return }
        claudeAccounts = next
        do {
            let fresh = try await account.client.moveClaudeAccount(moved.id, toPosition: position + 1)
            if !fresh.isEmpty { claudeAccounts = fresh }
        } catch {
            claudeAccounts = previous
            self.error = Account.failure("Could not change the Claude account", error)
        }
    }

    public func activate(_ claude: ClaudeAccount) async {
        let previous = claudeAccounts
        claudeAccounts = claudeAccounts.map { item in
            var copy = item
            copy.active = item.id == claude.id
            return copy
        }
        do {
            try await account.client.activateClaudeAccount(claude.id)
        } catch {
            claudeAccounts = previous
            self.error = Account.failure("Could not change the Claude account", error)
        }
    }

    public func saveDefaultModel(_ model: String) async {
        let previous = defaultModel
        defaultModel = model
        do {
            try await account.client.setDefaultModel(model)
        } catch {
            defaultModel = previous
            self.error = Account.failure("Could not save the setting", error)
        }
    }

    public var gitChanged: Bool {
        gitName != (integrations?.git.name ?? "") || gitEmail != (integrations?.git.email ?? "")
    }

    public func revertGit() {
        gitName = integrations?.git.name ?? ""
        gitEmail = integrations?.git.email ?? ""
    }

    public func saveGit() async {
        let identity = GitIdentity(name: gitName.trimmingCharacters(in: .whitespaces), email: gitEmail.trimmingCharacters(in: .whitespaces))
        do {
            try await account.client.setGitIdentity(identity)
            integrations?.git = identity
        } catch {
            self.error = Account.failure("Could not save the setting", error)
        }
    }

    nonisolated public static func validKey(_ key: String) -> Bool {
        guard let first = key.first, first.isLetter || first == "_" else { return false }
        return key.allSatisfy { ($0.isASCII && ($0.isLetter || $0.isNumber)) || $0 == "_" }
    }

    /// Reloads once more when a change arrives while a reload is still in flight, so a variable set or deleted
    /// right after another one doesn't stay wrong until the next change, as the dashboard does.
    public func reloadEnvironment() async {
        guard environmentChanges == 0 else { return }
        if reloadingEnvironment {
            environmentChangedMeanwhile = true
            return
        }
        reloadingEnvironment = true
        defer { reloadingEnvironment = false }
        repeat {
            environmentChangedMeanwhile = false
            guard let fresh = try? await account.client.environment(), environmentChanges == 0 else { return }
            environment = fresh.sorted { $0.key < $1.key }
            environmentFailed = false
        } while environmentChangedMeanwhile
    }

    public func setVariable(key: String, value: String) async -> String? {
        let name = key.trimmingCharacters(in: .whitespaces)
        guard SettingsModel.validKey(name) else {
            return "Names use letters, digits and underscores, and don’t start with a digit."
        }
        let secret = environment.first { $0.key == name }?.secret ?? true
        environmentChanges += 1
        defer { environmentChanges -= 1 }
        do {
            try await account.client.setEnvironment([name: value], secret: secret)
            environment.removeAll { $0.key == name }
            environment.append(EnvVar(key: name, value: secret ? "" : value, secret: secret))
            environment.sort { $0.key < $1.key }
            if let fresh = try? await account.client.environment() { environment = fresh.sorted { $0.key < $1.key } }
            return nil
        } catch {
            return Account.failure("Could not save the variable", error)
        }
    }

    public func deleteVariable(_ variable: EnvVar) async {
        environmentChanges += 1
        defer { environmentChanges -= 1 }
        let previous = environment
        environment.removeAll { $0.key == variable.key }
        do {
            try await account.client.deleteEnvironment(variable.key)
        } catch {
            environment = previous
            self.error = Account.failure("Could not delete \(variable.key)", error)
        }
    }

    public func clearError() {
        error = nil
    }
}

@MainActor
@Observable
public final class SandboxStatsModel {
    public let account: Account
    public let sandboxId: String
    public private(set) var stats: SandboxStats?
    public private(set) var usage: [UsageSample] = []
    @ObservationIgnored private var task: Task<Void, Never>?

    public init(account: Account, sandboxId: String) {
        self.account = account
        self.sandboxId = sandboxId
    }

    public func start(every interval: Duration = .seconds(3)) {
        guard task == nil else { return }
        task = Task { [weak self] in
            while !Task.isCancelled {
                guard let self else { return }
                await self.poll()
                try? await Task.sleep(for: interval)
            }
        }
    }

    public func stop() {
        task?.cancel()
        task = nil
    }

    public func poll(now: Date = Date()) async {
        guard account.sandbox(sandboxId)?.state == .running else {
            stats = nil
            usage = []
            return
        }
        guard let fresh = try? await account.client.stats(sandboxId, usageFrom: Usage.from(usage, now: now)) else { return }
        guard account.sandbox(sandboxId)?.state == .running else { return }
        stats = fresh
        usage = Usage.merge(usage, fresh.usage, now: now)
    }
}

@MainActor
@Observable
public final class FleetStatsModel {
    public struct Live: Equatable, Sendable {
        public var latest: SandboxStats
        public var usage: [UsageSample]
        public var startedAt: Date?
    }

    public let account: Account
    public private(set) var live: [String: Live] = [:]
    @ObservationIgnored private var task: Task<Void, Never>?

    public init(account: Account) {
        self.account = account
    }

    public func start(every interval: Duration = .seconds(10)) {
        guard task == nil else { return }
        task = Task { [weak self] in
            while !Task.isCancelled {
                guard let self else { return }
                await self.poll()
                try? await Task.sleep(for: interval)
            }
        }
    }

    public func stop() {
        task?.cancel()
        task = nil
    }

    public func live(for sandbox: Sandbox) -> Live? {
        guard let entry = live[sandbox.id], sandbox.state == .running, entry.startedAt == sandbox.startedAt else { return nil }
        return entry
    }

    public func poll(now: Date = Date()) async {
        let running = account.sandboxes.filter { $0.state == .running }
        let boots = Dictionary(running.map { ($0.id, $0.startedAt) }, uniquingKeysWith: { first, _ in first })
        live = live.filter { boots[$0.key] == $0.value.startedAt }
        let client = account.client
        let requests = running.map { ($0.id, Usage.from(live[$0.id]?.usage ?? [], now: now)) }
        await withTaskGroup(of: (String, SandboxStats?).self) { group in
            for (id, from) in requests {
                group.addTask { (id, try? await client.stats(id, usageFrom: from)) }
            }
            for await (id, fresh) in group {
                guard let fresh, let current = account.sandbox(id), current.state == .running, current.startedAt == boots[id] else { continue }
                let previous = live[id]?.startedAt == current.startedAt ? live[id]?.usage ?? [] : []
                live[id] = Live(latest: fresh, usage: Usage.merge(previous, fresh.usage, now: now), startedAt: current.startedAt)
            }
        }
    }
}
