import Foundation
import Observation

public enum LoadState: Equatable, Sendable {
    case idle
    case loading
    case loaded
    case failed(String)
}

public enum Connection: Equatable, Sendable {
    case connecting
    case live
    case offline(String)
}

@MainActor
@Observable
public final class Account {
    public let client: APIClient
    public let credentials: Credentials
    public private(set) var user: User?
    public private(set) var sandboxes: [Sandbox] = []
    public private(set) var sessions: [ClaudeSession] = []
    public private(set) var loadState: LoadState = .idle
    public private(set) var connection: Connection = .connecting
    public private(set) var networkReturns = 0
    public private(set) var settingsChanges = 0
    public private(set) var lastRefresh: Date?
    public private(set) var messages: [String: Message] = [:]
    public private(set) var loginRequests: [String: SiteLoginRequest] = [:]
    public private(set) var appRequests: [String: AppRequest] = [:]
    public private(set) var secretRequests: [String: SecretRequest] = [:]
    public private(set) var busySandboxes: Set<String> = []
    public internal(set) var routines: [Routine] = []
    public internal(set) var routinesLoaded = false
    public internal(set) var routinesError: String?
    public internal(set) var templates: [SandboxTemplate] = []
    public private(set) var sizes: [SandboxSize] = SandboxSize.defaults
    public internal(set) var busyRoutines: Set<String> = []
    public var runStartFailure: ShownError?
    public var onUnauthorized: (@MainActor () -> Void)?
    @ObservationIgnored var unsent: [SessionKey: [OutgoingMessage]] = [:]
    @ObservationIgnored var startingRuns: [String: StartingRun] = [:]

    @ObservationIgnored public let cache: DiskCache
    @ObservationIgnored private var feedTask: Task<Void, Never>?
    @ObservationIgnored private var sandboxRefreshes: [String: Task<Void, Never>] = [:]
    @ObservationIgnored private var refreshTask: Task<Void, Never>?
    @ObservationIgnored private var closed = false
    @ObservationIgnored private var settleWatches: [String: Task<Void, Never>] = [:]
    @ObservationIgnored private var saveTask: Task<Void, Never>?

    public init(credentials: Credentials, transport: any HTTPTransport, cache: DiskCache? = nil) {
        self.credentials = credentials
        client = APIClient(baseURL: credentials.server, token: credentials.token, transport: transport)
        self.cache = cache ?? DiskCache.standard(for: credentials.server)
    }

    public func restoreCache() async {
        let cache = cache
        let state = await Task.detached(priority: .userInitiated) { cache.loadState() }.value
        guard let state, sessions.isEmpty, sandboxes.isEmpty else { return }
        sandboxes = state.sandboxes
        sessions = state.sessions
        user = state.user
        lastRefresh = state.savedAt
    }

    public func activate() {
        if feedTask == nil { connect() }
        refresh()
    }

    public func networkReturned() {
        guard !closed else { return }
        networkReturns += 1
        guard feedTask != nil, connection != .live else { return }
        feedTask?.cancel()
        connect()
    }

    public func deactivate() {
        feedTask?.cancel()
        feedTask = nil
        connection = .connecting
        persistSoon(delay: .zero)
    }

    public func close() {
        feedTask?.cancel()
        feedTask = nil
        refreshTask?.cancel()
        refreshTask = nil
        for task in sandboxRefreshes.values { task.cancel() }
        sandboxRefreshes = [:]
        for task in settleWatches.values { task.cancel() }
        settleWatches = [:]
        saveTask?.cancel()
        closed = true
        cache.clear()
    }

    public func refresh() {
        refreshTask?.cancel()
        refreshTask = Task { [weak self] in await self?.reload() }
    }

    public func reload() async {
        if sessions.isEmpty && sandboxes.isEmpty { loadState = .loading }
        do {
            async let fetchedSandboxes = client.sandboxes()
            async let fetchedSessions = client.allSessions()
            async let fetchedUser = client.me()
            async let fetchedRoutines = client.routines()
            async let fetchedTemplates = client.templates()
            async let fetchedSizes = client.sizes()
            let (newSandboxes, newSessions) = try await (fetchedSandboxes, fetchedSessions)
            if let me = try? await fetchedUser { user = me }
            do {
                let fresh = try await fetchedRoutines
                if fresh != routines { routines = fresh }
                routinesLoaded = true
                routinesError = nil
            } catch {
                routinesError = Account.describe(error)
            }
            if let fresh = try? await fetchedTemplates, fresh != templates { templates = fresh }
            if let fresh = try? await fetchedSizes, !fresh.isEmpty, fresh != sizes { sizes = fresh }
            apply(sandboxes: newSandboxes)
            let shared = Set(newSandboxes.filter(\.isShared).map(\.id))
            apply(sessions: newSessions.filter { !shared.contains($0.sandboxId) } + sessions.filter { shared.contains($0.sandboxId) })
            lastRefresh = Date()
            loadState = .loaded
            persistSoon()
        } catch is CancellationError {
            return
        } catch let error as APIError where error.isUnauthorized {
            onUnauthorized?()
        } catch {
            if Task.isCancelled { return }
            loadState = .failed(Account.describe(error))
        }
    }

    private func apply(sandboxes fresh: [Sandbox]) {
        if fresh != sandboxes { sandboxes = fresh }
    }

    private func apply(sessions fresh: [ClaudeSession]) {
        if fresh != sessions { sessions = fresh }
    }

    private func connect() {
        connection = .connecting
        let stream = ServerFeed.events(client: client)
        feedTask = Task { [weak self] in
            for await event in stream {
                guard let self else { return }
                self.handle(event)
            }
        }
    }

    private func handle(_ feed: ServerFeedEvent) {
        switch feed {
        case .connected:
            let wasOffline = connection != .live
            connection = .live
            if wasOffline, lastRefresh.map({ Date().timeIntervalSince($0) > 2 }) ?? true { refresh() }
        case .failed(.unauthorized, _):
            onUnauthorized?()
        case .failed(let failure, _):
            if case .offline(let reason) = failure { connection = .offline(reason) }
        case .event(let event):
            handle(event)
        }
    }

    public func handle(_ event: ServerEvent) {
        switch event.type {
        case "sandbox":
            guard let sandbox = event.sandbox else { return }
            upsert(sandbox)
        case "sandbox.deleted", "sandbox.revoked":
            sandboxes.removeAll { $0.id == event.deleted }
            sessions.removeAll { $0.sandboxId == event.deleted }
        case "sessions":
            if !event.sandboxId.isEmpty { refreshSessions(sandboxId: event.sandboxId) }
        case "session.deleted":
            sessions.removeAll { $0.id == event.deleted && (event.sandboxId.isEmpty || $0.sandboxId == event.sandboxId) }
        case "message":
            guard let message = event.message else { return }
            messages[message.id] = message
        case "login_request":
            guard let request = event.loginRequest else { return }
            loginRequests[request.id] = request
        case "app_request":
            guard let request = event.appRequest else { return }
            appRequests[request.id] = request
            if request.state == .connected { Task { await loadAppToolNames(force: true) } }
        case "secret_request":
            guard let request = event.secretRequest else { return }
            record(request)
        case "routine":
            guard let routine = event.routine else { return }
            upsert(routine)
        case "routine.deleted":
            routines.removeAll { $0.id == event.deleted }
        case "run":
            guard let run = event.run else { return }
            apply(run)
        case "template":
            guard let template = event.template else { return }
            upsert(template)
        case "template.deleted":
            templates.removeAll { $0.id == event.deleted }
        case "settings":
            settingsChanges += 1
        default:
            return
        }
    }

    public func upsert(_ incoming: Sandbox) {
        var sandbox = incoming
        if let index = sandboxes.firstIndex(where: { $0.id == sandbox.id }) {
            if sandbox.access.isEmpty { sandbox.access = sandboxes[index].access }
            let wasRunning = sandboxes[index].state == .running
            if sandboxes[index] != sandbox { sandboxes[index] = sandbox }
            if wasRunning != (sandbox.state == .running) { refreshSessions(sandboxId: sandbox.id) }
        } else {
            guard sandbox.isShared || sandbox.userId.isEmpty || user.map({ sandbox.userId == $0.id }) ?? true else { return }
            sandboxes.append(sandbox)
        }
        persistSoon()
    }

    public func refreshSessions(sandboxId: String, delay: Duration = .milliseconds(250)) {
        sandboxRefreshes[sandboxId]?.cancel()
        sandboxRefreshes[sandboxId] = Task { [weak self] in
            try? await Task.sleep(for: delay)
            guard !Task.isCancelled, let self else { return }
            await self.reloadSessions(sandboxId: sandboxId)
        }
    }

    public func reloadSessions(sandboxId: String) async {
        let running = sandboxes.first { $0.id == sandboxId }?.state == .running
        do {
            let fresh = running ? try await client.sessions(sandboxId: sandboxId) : []
            merge(fresh, for: sandboxId)
            persistSoon()
        } catch let error as APIError where error.isUnauthorized {
            onUnauthorized?()
        } catch {}
    }

    func merge(_ fresh: [ClaudeSession], for sandboxId: String) {
        var next = sessions.filter { $0.sandboxId != sandboxId }
        next.append(contentsOf: fresh)
        apply(sessions: next)
    }

    public func session(_ key: SessionKey) -> ClaudeSession? {
        sessions.first { $0.id == key.sessionId && $0.sandboxId == key.sandboxId }
    }

    public func sandbox(_ id: String) -> Sandbox? {
        sandboxes.first { $0.id == id }
    }

    public func sandbox(named name: String) -> Sandbox? {
        sandboxes.first { $0.name == name }
    }

    public func fullSessionId(_ start: String, inSandbox sandboxId: String) -> String {
        let inSandbox = sessions.filter { $0.sandboxId == sandboxId }
        if start.count < 4 || inSandbox.contains(where: { $0.id == start }) { return start }
        let lengthened = inSandbox.filter { $0.id.hasPrefix(start) }
        return lengthened.count == 1 ? lengthened[0].id : start
    }

    public func update(_ key: SessionKey, _ change: (inout ClaudeSession) -> Void) {
        guard let index = sessions.firstIndex(where: { $0.id == key.sessionId && $0.sandboxId == key.sandboxId }) else { return }
        var session = sessions[index]
        change(&session)
        if session != sessions[index] { sessions[index] = session }
    }

    public func insert(_ session: ClaudeSession) {
        sessions.removeAll { $0.id == session.id && $0.sandboxId == session.sandboxId }
        sessions.append(session)
    }

    public func record(_ message: Message) {
        messages[message.id] = message
    }

    public func record(_ request: SiteLoginRequest) {
        loginRequests[request.id] = request
    }

    public private(set) var appToolNamesVersion = 0
    @ObservationIgnored private var appToolNamesLoaded = false

    public func loadAppToolNames(force: Bool = false) async {
        guard force || !appToolNamesLoaded else { return }
        appToolNamesLoaded = true
        guard let names = try? await client.appToolNames() else {
            appToolNamesLoaded = false
            return
        }
        AppToolNames.shared.remember(names)
        appToolNamesVersion += 1
    }

    public func record(_ request: SecretRequest) {
        if let known = secretRequests[request.id], let knownAt = known.updatedAt, let newAt = request.updatedAt, newAt < knownAt { return }
        secretRequests[request.id] = request
    }

    public func record(_ request: AppRequest) {
        appRequests[request.id] = request
    }

    public var sessionsNeedingYou: Int {
        Inbox.badgeCount(inboxSessions)
    }

    public var inboxSessions: [ClaudeSession] {
        let shared = Set(sandboxes.filter(\.isShared).map(\.id))
        guard !shared.isEmpty else { return sessions }
        return sessions.filter { !shared.contains($0.sandboxId) }
    }

    public func start(_ sandbox: Sandbox) async throws {
        try await transition(sandbox, to: .starting) { try await $0.startSandbox(sandbox.id) }
    }

    public func stop(_ sandbox: Sandbox) async throws {
        try await transition(sandbox, to: .stopping) { try await $0.stopSandbox(sandbox.id) }
    }

    func perform(on sandbox: Sandbox, showing state: SandboxState, _ call: @Sendable (APIClient) async throws -> Sandbox?) async throws {
        busySandboxes.insert(sandbox.id)
        defer { busySandboxes.remove(sandbox.id) }
        let previous = sandbox.state
        setState(sandbox.id, state)
        do {
            if let updated = try await call(client) { upsert(updated) }
            followUntilSettled(sandbox.id)
        } catch {
            setState(sandbox.id, previous)
            throw error
        }
    }

    func renameSessions(in sandboxId: String, to name: String) {
        for index in sessions.indices where sessions[index].sandboxId == sandboxId {
            sessions[index].sandboxName = name
        }
    }

    func removeSandbox(_ id: String) {
        sandboxes.removeAll { $0.id == id }
        sessions.removeAll { $0.sandboxId == id }
        persistSoon()
    }

    func removeSession(_ key: SessionKey) {
        sessions.removeAll { $0.id == key.sessionId && $0.sandboxId == key.sandboxId }
        persistSoon()
    }

    private func transition(_ sandbox: Sandbox, to state: SandboxState, _ call: @Sendable (APIClient) async throws -> Sandbox) async throws {
        busySandboxes.insert(sandbox.id)
        defer { busySandboxes.remove(sandbox.id) }
        let previous = sandbox.state
        setState(sandbox.id, state)
        do {
            let updated = try await call(client)
            upsert(updated)
            followUntilSettled(sandbox.id)
        } catch {
            setState(sandbox.id, previous)
            throw error
        }
    }

    func followUntilSettled(_ id: String) {
        settleWatches[id]?.cancel()
        settleWatches[id] = Task { [weak self] in
            for _ in 0..<60 {
                try? await Task.sleep(for: .seconds(3))
                guard let self, !Task.isCancelled else { return }
                guard let current = self.sandbox(id), current.state.isTransitioning else { break }
                if case .live = self.connection { continue }
                if let fresh = try? await self.client.sandbox(id) { self.upsert(fresh) }
            }
            self?.settleWatches[id] = nil
        }
    }

    private func setState(_ id: String, _ state: SandboxState) {
        guard let index = sandboxes.firstIndex(where: { $0.id == id }) else { return }
        sandboxes[index].state = state
    }

    public func archive(_ session: ClaudeSession) async throws {
        update(session.key) {
            $0.archived = true
            $0.running = false
            $0.working = false
            $0.waiting = false
        }
        do {
            try await client.archive(session.key)
        } catch {
            update(session.key) { $0 = session }
            throw error
        }
        refreshSessions(sandboxId: session.sandboxId, delay: .milliseconds(800))
    }

    public func restore(_ session: ClaudeSession) async throws {
        update(session.key) { $0.archived = false }
        do {
            try await client.restore(session.key)
        } catch {
            update(session.key) { $0 = session }
            throw error
        }
        refreshSessions(sandboxId: session.sandboxId, delay: .milliseconds(800))
    }

    public func markRead(_ key: SessionKey, through: Date?) {
        update(key) { $0.unread = false }
        let client = client
        Task.detached { try? await client.markRead(key, through: through) }
    }

    public func previewURL(sandboxId: String, port: Int) async throws -> URL {
        let access = try await client.previewURL(sandboxId: sandboxId, port: port)
        guard let url = URL(string: access.url) else { throw APIError(status: 0, message: "The server returned an unreadable link.") }
        return url
    }

    public func sessionURL(_ session: ClaudeSession) -> URL {
        client.dashboardURL("/sandboxes/\(APIClient.segment(session.sandboxName))/sessions/\(APIClient.segment(session.id))")
    }

    public func isDashboardURL(_ url: URL) -> Bool {
        (url.scheme == "https" || url.scheme == "http") && url.host?.lowercased() == client.baseURL.host?.lowercased() && url.port == client.baseURL.port
    }

    public func signedInURL(_ url: URL) async -> URL {
        guard isDashboardURL(url) else { return url }
        let components = URLComponents(url: url, resolvingAgainstBaseURL: false)
        var next = components?.percentEncodedPath ?? ""
        if next.isEmpty { next = "/" }
        if let query = components?.percentEncodedQuery, !query.isEmpty { next += "?" + query }
        if let fragment = components?.percentEncodedFragment, !fragment.isEmpty { next += "#" + fragment }
        guard let link = try? await client.loginLink(next: next), link.next == next, let signed = URL(string: link.url) else { return url }
        return signed
    }

    public var claudeSettingsURL: URL {
        var components = URLComponents(url: client.dashboardURL("/settings"), resolvingAgainstBaseURL: false)!
        components.fragment = "claude"
        return components.url!
    }

    public func desktopURL(sandboxName: String) -> URL {
        var components = URLComponents(url: client.dashboardURL("/sandboxes/\(APIClient.segment(sandboxName))"), resolvingAgainstBaseURL: false)!
        components.queryItems = [URLQueryItem(name: "tab", value: "desktop")]
        return components.url!
    }

    func persistSoon(delay: Duration = .seconds(1)) {
        guard !closed else { return }
        saveTask?.cancel()
        let state = CachedState(sandboxes: sandboxes, sessions: sessions, user: user)
        let cache = cache
        saveTask = Task.detached(priority: .background) {
            if delay > .zero { try? await Task.sleep(for: delay) }
            guard !Task.isCancelled else { return }
            cache.saveState(state)
        }
    }

    public nonisolated static func link(for error: any Error) -> ServerLink? {
        (error as? APIError)?.link
    }

    public nonisolated static func describe(_ error: any Error) -> String {
        if let api = error as? APIError { return api.message }
        if let url = error as? URLError {
            switch url.code {
            case .notConnectedToInternet, .networkConnectionLost, .dataNotAllowed: return "You’re offline."
            case .timedOut: return "The server took too long to answer."
            case .cannotFindHost, .dnsLookupFailed: return "Couldn’t find that server."
            case .cannotConnectToHost: return "Couldn’t connect to the server."
            case .secureConnectionFailed, .serverCertificateUntrusted, .serverCertificateHasBadDate: return "The server’s certificate isn’t trusted."
            default: return url.localizedDescription
            }
        }
        return error.localizedDescription
    }

    nonisolated static let sentenceStarters: Set<String> = ["the", "this", "that", "these", "those", "invalid", "no", "not", "could", "unknown", "a", "an", "you", "your", "only", "names", "there", "nobody", "nothing", "it", "its", "too", "pick", "give", "paste", "enter", "choose", "write", "unexpected"]

    public nonisolated static func asSentence(_ message: String) -> String {
        let first = message.prefix { ("a"..."z").contains($0) }
        guard !first.isEmpty, first.count < message.count else { return message }
        let next = message[message.index(message.startIndex, offsetBy: first.count)]
        guard next.isWhitespace || ":,;'".contains(next), sentenceStarters.contains(String(first)) else { return message }
        return message.prefix(1).uppercased() + message.dropFirst()
    }

    public nonisolated static func failure(_ action: String, _ error: any Error) -> String {
        let message = describe(error).trimmingCharacters(in: .whitespacesAndNewlines)
        if error is URLError { return message }
        if let api = error as? APIError, api.status == 0 { return message }
        if message.isEmpty { return action + "." }
        guard let first = message.unicodeScalars.first, ("a"..."z").contains(first) else { return message }
        return action + ": " + message
    }
}

public struct ShownError: Sendable, Equatable {
    public var message: String
    public var link: ServerLink?

    public init(message: String, link: ServerLink? = nil) {
        self.message = message
        self.link = link
    }

    public init(_ error: any Error) {
        self.init(message: Account.describe(error), link: Account.link(for: error))
    }
    public init(_ action: String, _ error: any Error) {
        self.init(message: Account.failure(action, error), link: Account.link(for: error))
    }

    public static func sentence(_ error: any Error) -> ShownError {
        ShownError(message: Account.asSentence(Account.describe(error)), link: Account.link(for: error))
    }
}
