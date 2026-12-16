import Foundation
import Observation

@MainActor
@Observable
public final class SettingsModel {
    public let account: Account
    public private(set) var claudeAccounts: [ClaudeAccount] = []
    public private(set) var environment: [EnvVar] = []
    public private(set) var integrations: Integrations?
    public private(set) var links: [ServerLink] = []
    public private(set) var pages: [PageRef] = []
    public private(set) var loading = false
    public private(set) var refreshingUsage = false
    public private(set) var error: String?
    public var defaultModel = ""
    public var defaultSubagentModel = ""
    public var gitName = ""
    public var gitEmail = ""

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
        if let vars = try? await vars { environment = vars.sorted { $0.key < $1.key } }
        do {
            let value = try await fetched
            integrations = value
            defaultModel = ModelChoice.choice(value.sessionModel?.model ?? "")
            defaultSubagentModel = ModelChoice.choice(value.sessionModel?.subagentModel ?? "")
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
            self.error = Account.describe(error)
        }
    }

    public func saveDefaultModel(_ model: String) async {
        let previous = defaultModel
        defaultModel = model
        do {
            try await account.client.setDefaultModel(model)
        } catch {
            defaultModel = previous
            self.error = Account.describe(error)
        }
    }

    public func saveDefaultSubagentModel(_ model: String) async {
        let previous = defaultSubagentModel
        defaultSubagentModel = model
        do {
            try await account.client.setDefaultModels(model: defaultModel, subagentModel: model)
        } catch {
            defaultSubagentModel = previous
            self.error = Account.describe(error)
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
            self.error = Account.describe(error)
        }
    }

    nonisolated public static func validKey(_ key: String) -> Bool {
        guard let first = key.first, first.isLetter || first == "_" else { return false }
        return key.allSatisfy { ($0.isASCII && ($0.isLetter || $0.isNumber)) || $0 == "_" }
    }

    public func setVariable(key: String, value: String) async -> String? {
        let name = key.trimmingCharacters(in: .whitespaces)
        guard SettingsModel.validKey(name) else {
            return "Names use letters, digits and underscores, and don't start with a digit."
        }
        do {
            try await account.client.setEnvironment([name: value])
            environment.removeAll { $0.key == name }
            environment.append(EnvVar(key: name, value: "", secret: true))
            environment.sort { $0.key < $1.key }
            if let fresh = try? await account.client.environment() { environment = fresh.sorted { $0.key < $1.key } }
            return nil
        } catch {
            return Account.describe(error)
        }
    }

    public func deleteVariable(_ variable: EnvVar) async {
        let previous = environment
        environment.removeAll { $0.key == variable.key }
        do {
            try await account.client.deleteEnvironment(variable.key)
        } catch {
            environment = previous
            self.error = Account.describe(error)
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

    public func poll(now: Date = Date()) async {
        let running = account.sandboxes.filter { $0.state == .running }
        let ids = Set(running.map(\.id))
        live = live.filter { ids.contains($0.key) }
        let client = account.client
        let requests = running.map { ($0.id, Usage.from(live[$0.id]?.usage ?? [], now: now)) }
        await withTaskGroup(of: (String, SandboxStats?).self) { group in
            for (id, from) in requests {
                group.addTask { (id, try? await client.stats(id, usageFrom: from)) }
            }
            for await (id, fresh) in group {
                guard let fresh, account.sandbox(id)?.state == .running else { continue }
                live[id] = Live(latest: fresh, usage: Usage.merge(live[id]?.usage ?? [], fresh.usage, now: now))
            }
        }
    }
}
