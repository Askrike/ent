import Foundation
import Observation

public struct ModelChoice: Identifiable, Hashable, Sendable {
    public var value: String
    public var label: String
    public var id: String { value }

    public static let all = [
        ModelChoice(value: "", label: "Default"),
        ModelChoice(value: "opus", label: "Opus"),
        ModelChoice(value: "sonnet", label: "Sonnet"),
        ModelChoice(value: "haiku", label: "Haiku")
    ]

    public static func family(_ model: String) -> String {
        let lower = model.lowercased()
        return all.first { !$0.value.isEmpty && lower.contains($0.value) }?.value ?? ""
    }

    public static func version(_ model: String) -> String {
        let lower = model.lowercased()
        for family in ["opus", "sonnet", "haiku", "fable"] {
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
    public var model = ""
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
                model: model.isEmpty ? nil : model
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
