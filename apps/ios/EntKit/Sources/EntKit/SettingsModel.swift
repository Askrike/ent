import Foundation
import Observation

@MainActor
@Observable
public final class SettingsModel {
    public let account: Account
    public private(set) var claudeAccounts: [ClaudeAccount] = []
    public private(set) var environment: [EnvVar] = []
    public private(set) var integrations: Integrations?
    public private(set) var loading = false
    public private(set) var refreshingUsage = false
    public private(set) var error: String?
    public var defaultModel = ""
    public var gitName = ""
    public var gitEmail = ""

    public init(account: Account) {
        self.account = account
    }

    public func load() async {
        loading = true
        defer { loading = false }
        async let accounts = account.client.claudeAccounts()
        async let vars = account.client.environment()
        async let fetched = account.client.integrations()
        if let accounts = try? await accounts { claudeAccounts = accounts }
        if let vars = try? await vars { environment = vars.sorted { $0.key < $1.key } }
        do {
            let value = try await fetched
            integrations = value
            defaultModel = value.sessionModel?.model ?? ""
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

    public var gitChanged: Bool {
        gitName != (integrations?.git.name ?? "") || gitEmail != (integrations?.git.email ?? "")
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

    public static func validKey(_ key: String) -> Bool {
        guard let first = key.first, first.isLetter || first == "_" else { return false }
        return key.allSatisfy { ($0.isASCII && ($0.isLetter || $0.isNumber)) || $0 == "_" }
    }

    public func setVariable(key: String, value: String) async -> Bool {
        let name = key.trimmingCharacters(in: .whitespaces)
        guard SettingsModel.validKey(name) else {
            error = "Names use letters, digits and underscores, and don't start with a digit."
            return false
        }
        do {
            try await account.client.setEnvironment([name: value])
            environment.removeAll { $0.key == name }
            environment.append(EnvVar(key: name, value: "", secret: true))
            environment.sort { $0.key < $1.key }
            if let fresh = try? await account.client.environment() { environment = fresh.sorted { $0.key < $1.key } }
            return true
        } catch {
            self.error = Account.describe(error)
            return false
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
    public private(set) var cpuHistory: [Double] = []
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

    public func poll() async {
        guard account.sandbox(sandboxId)?.state == .running else {
            stats = nil
            cpuHistory = []
            return
        }
        guard let fresh = try? await account.client.stats(sandboxId) else { return }
        stats = fresh
        if let cpu = fresh.cpuFraction {
            cpuHistory.append(cpu)
            if cpuHistory.count > 40 { cpuHistory.removeFirst(cpuHistory.count - 40) }
        }
    }
}
