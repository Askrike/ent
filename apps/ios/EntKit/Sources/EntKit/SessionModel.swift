import Foundation
import Observation

public enum FeedState: Equatable, Sendable {
    case connecting
    case live
    case retrying(String)
    case unavailable(String)
}

public enum QueueItem: Identifiable, Equatable, Sendable {
    case remote(Message)
    case own(OutgoingMessage)

    public var id: String {
        switch self {
        case .remote(let message): "remote:" + message.id
        case .own(let message): "own:" + message.id
        }
    }
}

public struct RecalledText: Equatable, Sendable {
    public var text: String
    public var serial: Int

    public func appended(to draft: String) -> String {
        guard !draft.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else { return text }
        var kept = draft
        while let last = kept.last, last.isWhitespace { kept.removeLast() }
        return kept + "\n\n" + text
    }
}

public struct OutgoingMessage: Identifiable, Equatable, Sendable {
    public enum State: Equatable, Sendable {
        case sending
        case queued
        case failed(String)
    }

    public var id: String
    public var text: String
    public var mode: MessageMode
    public var state: State
    public var messageId: String?
    public var idempotencyKey: String

    public var failed: Bool {
        if case .failed = state { return true }
        return false
    }
}

@MainActor
@Observable
public final class SessionModel {
    public let key: SessionKey
    public let account: Account
    public private(set) var log = TranscriptLog()
    private var builtItems: [TranscriptItem] = []

    public var items: [TranscriptItem] {
        AppRequest.settle(builtItems, with: account.appRequests.values.filter { $0.sandboxId == key.sandboxId })
    }
    public private(set) var feed: FeedState = .connecting
    public private(set) var backlogLoaded = false
    public private(set) var loadingEarlier = false
    public private(set) var prompt: SessionPrompt?
    public private(set) var answering = false
    public private(set) var outgoing: [OutgoingMessage] = [] {
        didSet {
            let unsent = outgoing.filter(\.failed)
            account.unsent[key] = unsent.isEmpty ? nil : unsent
        }
    }
    public private(set) var serverQueue: [Message] = []
    public private(set) var recalled: RecalledText?
    private var inTranscript: Set<String> = []
    public private(set) var savedLogins: [SavedLogin] = []
    public private(set) var lastFailure: ShownError?
    @ObservationIgnored public private(set) lazy var attachments = AttachmentTray(client: account.client, sandboxId: key.sandboxId)
    public var lastError: String? { lastFailure?.message }
    public private(set) var newEventsWhileAway = 0
    public var isVisible = false {
        didSet {
            guard isVisible != oldValue else { return }
            if isVisible {
                newEventsWhileAway = 0
                markSeen()
                watchPrompt()
            }
        }
    }

    @ObservationIgnored private var feedTask: Task<Void, Never>?
    @ObservationIgnored private var promptTask: Task<Void, Never>?
    @ObservationIgnored private var readTask: Task<Void, Never>?
    @ObservationIgnored private var refreshTask: Task<Void, Never>?
    @ObservationIgnored private var requestedTail: Int?
    @ObservationIgnored private var answeredSignature: String?
    @ObservationIgnored private var removedWhileSaving: Set<String> = []
    @ObservationIgnored private var rebuildGeneration = 0
    @ObservationIgnored private var confirmTask: Task<Void, Never>?

    public init(key: SessionKey, account: Account) {
        self.key = key
        self.account = account
        self.outgoing = account.unsent[key] ?? []
    }

    public var session: ClaudeSession? { account.session(key) }

    public var sandbox: Sandbox? { account.sandbox(key.sandboxId) }

    public var working: Bool {
        guard let session, !sandboxStopped else { return false }
        return session.activity == .working || session.activity == .starting
    }

    public var turnShown: Bool {
        guard session != nil, !sandboxStopped, !askingBeforeStart else { return false }
        let handingOver = outgoing.contains { if case .failed = $0.state { return false } else { return true } }
            || serverQueue.contains { $0.mode == .interrupt }
        guard working || handingOver else { return false }
        return session?.activity == .starting || !backlogLoaded || log.turnOpen || handingOver
    }

    public var waiting: Bool {
        !sandboxStopped && session?.activity == .needsYou
    }

    public var askingBeforeStart: Bool {
        session?.starting == true && waiting
    }

    var sandboxStopped: Bool {
        guard let sandbox else { return false }
        return sandbox.state != .running && sandbox.state != .unknown
    }

    public var pendingQuestion: (event: SessionEvent, questions: [Question])? {
        log.pendingQuestion(working: working || waiting)
    }

    public var pendingLoginEvent: SessionEvent? {
        log.pendingLogin(working: working || waiting)
    }

    public var loginRequest: SiteLoginRequest? {
        let candidates = account.loginRequests.values.filter { $0.sandboxId == key.sandboxId && !$0.state.settled }
        if let event = pendingLoginEvent {
            if let match = account.loginRequests.values.first(where: { $0.sandboxId == key.sandboxId && $0.toolUseId == event.toolUseId }) {
                return match.state.settled ? nil : match
            }
            return candidates.filter { $0.claudeId.isEmpty || $0.claudeId == key.sessionId }.max { ($0.createdAt ?? .distantPast) < ($1.createdAt ?? .distantPast) }
        }
        return candidates.first { $0.claudeId == key.sessionId }
    }

    public var pendingSecretEvent: SessionEvent? {
        log.pendingSecretTool(working: working || waiting)
    }

    public var secretRequest: SecretRequest? {
        let asking = account.secretRequests.values.filter { $0.isAsking && $0.belongs(to: key) }
        if let event = pendingSecretEvent, !event.toolUseId.isEmpty, let match = asking.first(where: { $0.toolUseId == event.toolUseId }) {
            return match
        }
        return asking.max { ($0.updatedAt ?? .distantPast) < ($1.updatedAt ?? .distantPast) }
    }

    public func loadSecretRequests() async {
        guard let requests = try? await account.client.secretRequests() else { return }
        for request in requests { account.record(request) }
    }

    public func saveSecret(_ request: SecretRequest, name: String, value: String) async -> String? {
        if let problem = SecretRequest.nameProblem(name) { return problem }
        if value.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty { return "Paste a value first." }
        guard !answering else { return nil }
        answering = true
        defer { answering = false }
        do {
            account.record(try await account.client.answerSecret(request.id, name: name.trimmingCharacters(in: .whitespaces), value: value))
            return nil
        } catch {
            return Account.describe(error)
        }
    }

    @discardableResult
    public func declineSecret(_ request: SecretRequest) async -> String? {
        guard !answering else { return nil }
        answering = true
        defer { answering = false }
        do {
            account.record(try await account.client.declineSecret(request.id))
            return nil
        } catch {
            return Account.describe(error)
        }
    }

    public var pendingAppEvent: SessionEvent? {
        log.pendingAppTool(working: working || waiting)
    }

    public var appRequest: AppRequest? {
        account.appRequests.values
            .filter { $0.isAsking && $0.belongs(to: key) }
            .max { ($0.updatedAt ?? .distantPast) < ($1.updatedAt ?? .distantPast) }
    }

    public func loadAppRequests() async {
        guard let requests = try? await account.client.appRequests() else { return }
        for request in requests { account.record(request) }
    }

    @discardableResult
    public func decline(_ request: AppRequest) async -> String? {
        guard !answering else { return nil }
        answering = true
        defer { answering = false }
        do {
            account.record(try await account.client.declineAppRequest(request.id))
            return nil
        } catch {
            return Account.describe(error)
        }
    }

    public func markPaid(_ request: AppRequest) async {
        await settle(request) { try await $0.markAppRequestPaid(request.id) }
    }

    private func settle(_ request: AppRequest, _ call: (APIClient) async throws -> AppRequest) async {
        guard !answering else { return }
        answering = true
        defer { answering = false }
        do {
            account.record(try await call(account.client))
        } catch {
            lastFailure = ShownError(error)
        }
    }

    public var planToApprove: String? {
        let fromScreen = prompt?.plan.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        guard let event = log.currentActivity, event.tool == TranscriptLog.planTool else { return fromScreen.isEmpty ? nil : fromScreen }
        let written = log.proposedPlan(for: event)
        return written.isEmpty ? fromScreen : written
    }

    public var shownPrompt: SessionPrompt? {
        guard waiting, pendingQuestion == nil, let prompt, !prompt.isEmpty else { return nil }
        if let answeredSignature, answeredSignature == prompt.signature { return nil }
        return prompt
    }

    public var currentActivity: ToolCall? {
        guard working, let event = log.currentActivity else { return nil }
        return ToolCall(id: event.id, toolUseId: event.toolUseId, tool: event.tool, input: event.input, result: nil, resultTruncated: false, status: .running, images: [])
    }

    public var workingSince: Date? {
        guard working else { return nil }
        return SessionModel.resumedAt(log.events)
    }

    static let toolsThatWaitForYou: Set<String> = ["AskUserQuestion", "ExitPlanMode"]

    static func resumedAt(_ events: [SessionEvent]) -> Date? {
        var answers: [String: Date] = [:]
        for event in events.reversed() {
            if event.kind == .user { return event.time }
            if event.kind == .toolResult, !event.toolUseId.isEmpty, answers[event.toolUseId] == nil { answers[event.toolUseId] = event.time }
            if event.kind == .toolUse, toolsThatWaitForYou.contains(event.tool), let answered = answers[event.toolUseId] { return answered }
        }
        return nil
    }

    public var upNext: [QueueItem] {
        let waiting = outgoing.filter { if case .failed = $0.state { return false } else { return true } }
        let remote = serverQueue.filter { message in !outgoing.contains { $0.messageId == message.id } }
        let items = remote.map(QueueItem.remote) + waiting.map(QueueItem.own)
        let messages = Dictionary(serverQueue.map { ($0.id, $0) }, uniquingKeysWith: { first, _ in first })
        func message(_ item: QueueItem) -> Message? {
            switch item {
            case .remote(let message): message
            case .own(let own): own.messageId.flatMap { messages[$0] ?? account.messages[$0] }
            }
        }
        return items.enumerated().sorted { lhs, rhs in
            let (left, right) = (message(lhs.element), message(rhs.element))
            if Message.deliveredBefore(left, right) { return true }
            if Message.deliveredBefore(right, left) { return false }
            return lhs.offset < rhs.offset
        }.map(\.element)
    }

    public var queuedTexts: [String] {
        let local = outgoing.map(\.text)
        let remote = serverQueue.filter { message in !outgoing.contains { $0.messageId == message.id } }.map(\.text)
        return remote + local
    }

    public var showsUnfinishedNotice: Bool {
        guard let session, backlogLoaded, !session.running, outgoing.isEmpty, sandbox?.state == .running else { return false }
        return log.endsUnfinished
    }

    public func start() {
        guard feedTask == nil else { return }
        if log.isEmpty, let cached = account.cache.loadTranscript(key), !cached.isEmpty {
            log = TranscriptLog(events: cached)
            rebuild()
        }
        connect()
        loadQueue()
    }

    public func stop() {
        feedTask?.cancel()
        feedTask = nil
        promptTask?.cancel()
        promptTask = nil
        persist()
    }

    public func reconnect() {
        feedTask?.cancel()
        feedTask = nil
        connect()
        loadQueue()
    }

    public func networkReturned() {
        guard feedTask != nil, case .retrying = feed else { return }
        reconnect()
    }

    public func loadEarlier() {
        guard log.earlierAvailable, !loadingEarlier else { return }
        loadingEarlier = true
        requestedTail = min(2000, log.events.count + 400)
        reconnect()
    }

    private func connect() {
        feed = .connecting
        let initialTail = log.isEmpty ? 300 : 120
        let stream = SessionFeed.events(client: account.client, key: key) { [weak self] in
            await self?.takeTail() ?? initialTail
        }
        feedTask = Task { [weak self] in
            for await event in stream {
                guard let self else { return }
                self.handle(event)
            }
        }
    }

    private func takeTail() -> Int {
        if let requestedTail { return requestedTail }
        return log.isEmpty ? 300 : 120
    }

    func handle(_ event: SessionFeedEvent) {
        switch event {
        case .connecting:
            if feed != .live { feed = .connecting }
        case .backlog(let events, let earlier):
            if let requested = requestedTail {
                var fresh = TranscriptLog(events: events)
                fresh.earlierAvailable = earlier && requested < 2000
                log = fresh
                requestedTail = nil
                loadingEarlier = false
            } else {
                log.merge(backlog: events, earlier: earlier)
            }
            backlogLoaded = true
            feed = .live
            followModelSwitches(in: events)
            loadAppToolNames(for: events)
            rebuild()
            refreshSession(after: .milliseconds(100))
            markSeen()
            watchPrompt()
        case .live(let events):
            var changed = false
            var shouldRefresh = false
            for event in events where log.add(event) {
                changed = true
                switch event.kind {
                case .assistant, .notice, .user, .toolResult: shouldRefresh = true
                default: break
                }
                if event.kind == .user { settleOutgoing(matching: event.text, at: event.time) }
            }
            guard changed else { return }
            followModelSwitches(in: events)
            loadAppToolNames(for: events)
            if !isVisible { newEventsWhileAway += events.count }
            rebuild()
            if shouldRefresh { refreshSession(after: .milliseconds(700)) }
            markSeen()
            watchPrompt()
        case .failed(.unauthorized, _):
            account.onUnauthorized?()
        case .failed(.gone(let reason), _):
            feed = .unavailable(reason)
            loadingEarlier = false
        case .failed(.offline(let reason), _):
            feed = .retrying(reason)
        }
    }

    private func rebuild() {
        rebuildGeneration += 1
        let generation = rebuildGeneration
        let snapshot = log
        let working = working
        guard snapshot.events.count > SessionModel.inlineRebuildLimit else {
            builtItems = snapshot.items(working: working)
            return
        }
        Task.detached(priority: .userInitiated) { [weak self] in
            let built = snapshot.items(working: working)
            await self?.finishRebuild(built, generation: generation)
        }
    }

    static let inlineRebuildLimit = 300

    private func finishRebuild(_ built: [TranscriptItem], generation: Int) {
        guard generation == rebuildGeneration else { return }
        builtItems = built
    }

    private func loadAppToolNames(for events: [SessionEvent]) {
        guard events.contains(where: { $0.kind == .toolUse && AppToolNames.isAppTool($0.tool) }) else { return }
        let seen = account.appToolNamesVersion
        Task { [weak self] in
            guard let self else { return }
            await self.account.loadAppToolNames()
            if self.account.appToolNamesVersion != seen { self.rebuild() }
        }
    }

    public func sessionDidChange() {
        if let confirmingModel, let current = session?.model, ModelChoice.choice(current) == ModelChoice.choice(confirmingModel) {
            self.confirmingModel = nil
        }
        rebuild()
        watchPrompt()
    }

    private func refreshSession(after delay: Duration) {
        refreshTask?.cancel()
        refreshTask = Task { [weak self] in
            try? await Task.sleep(for: delay)
            guard let self, !Task.isCancelled else { return }
            await self.account.reloadSessions(sandboxId: self.key.sandboxId)
            self.sessionDidChange()
        }
    }

    private func markSeen() {
        guard isVisible, session?.unread == true || backlogLoaded else { return }
        readTask?.cancel()
        readTask = Task { [weak self] in
            try? await Task.sleep(for: .milliseconds(800))
            guard let self, !Task.isCancelled, self.isVisible else { return }
            let newest = [self.log.lastActivity, self.session?.lastReplyAt].compactMap { $0 }.max()
            self.account.markRead(self.key, through: newest)
        }
    }

    private func watchPrompt() {
        guard isVisible, waiting, pendingQuestion == nil else {
            if !waiting { prompt = nil }
            return
        }
        guard promptTask == nil else { return }
        promptTask = Task { [weak self] in
            var emptyReads = 0
            while let self, !Task.isCancelled, self.isVisible, self.waiting, self.pendingQuestion == nil {
                await self.loadPrompt()
                let rereadSoon = self.prompt?.isEmpty ?? true
                emptyReads = rereadSoon ? emptyReads + 1 : 0
                try? await Task.sleep(for: SessionModel.promptPollDelay(emptyReads: emptyReads))
            }
            self?.promptTask = nil
        }
    }

    static func promptPollDelay(emptyReads: Int) -> Duration {
        emptyReads > 0 && emptyReads <= 4 ? .milliseconds(400) : .milliseconds(1500)
    }

    public func loadPrompt() async {
        do {
            let next = try await account.client.prompt(key)
            if next.signature != prompt?.signature {
                if next.isEmpty { answeredSignature = nil }
                prompt = next
            }
        } catch {}
    }

    private func loadQueue() {
        Task { [weak self] in
            guard let self else { return }
            if let queue = try? await self.account.client.messages(self.key) {
                self.serverQueue = queue.filter { !$0.status.settled && $0.status != .delivered }
                for message in queue { self.account.record(message) }
            }
        }
    }

    public func messagesDidChange() {
        let mine = account.messages.values.filter { $0.claudeId == key.sessionId && $0.sandboxId == key.sandboxId }
        serverQueue = mine.filter { ($0.status == .pending || $0.status == .delivering) && !inTranscript.contains($0.id) }.sorted { $0.seq < $1.seq }
        for message in mine where message.status != .pending {
            outgoing.removeAll { $0.messageId == message.id && message.status != .failed }
        }
    }

    static func bubbleParts(_ text: String) -> [String] {
        let whole = text.trimmingCharacters(in: .whitespacesAndNewlines)
        let parts = text.components(separatedBy: "\n\n").map { $0.trimmingCharacters(in: .whitespacesAndNewlines) }.filter { !$0.isEmpty }
        return parts.count > 1 ? [whole] + parts : [whole]
    }

    private func settleOutgoing(matching text: String, at time: Date) {
        for part in Self.bubbleParts(text) {
            if let index = outgoing.firstIndex(where: { $0.text.trimmingCharacters(in: .whitespacesAndNewlines) == part }) {
                let sent = outgoing.remove(at: index)
                if let id = sent.messageId { inTranscript.insert(id) }
                serverQueue.removeAll { $0.id == sent.messageId }
            } else if let message = serverQueue.first(where: { $0.text.trimmingCharacters(in: .whitespacesAndNewlines) == part && ($0.createdAt ?? .distantFuture) <= time.addingTimeInterval(1) }) {
                inTranscript.insert(message.id)
                serverQueue.removeAll { $0.id == message.id }
            }
        }
    }

    public func send(_ text: String, mode: MessageMode = .queue) {
        let trimmed = text.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return }
        let message = OutgoingMessage(id: UUID().uuidString, text: trimmed, mode: mode, state: .sending, messageId: nil, idempotencyKey: UUID().uuidString)
        outgoing.append(message)
        deliver(message)
    }

    public func retry(_ id: String) {
        guard let index = outgoing.firstIndex(where: { $0.id == id }) else { return }
        outgoing[index].state = .sending
        deliver(outgoing[index])
    }

    public func discard(_ id: String) {
        guard let message = outgoing.first(where: { $0.id == id }) else { return }
        outgoing.removeAll { $0.id == id }
        if message.messageId == nil, message.state == .sending { removedWhileSaving.insert(id) }
        if let messageId = message.messageId {
            let client = account.client
            let key = key
            Task { try? await client.cancelMessage(key, messageId: messageId) }
        }
    }

    public func edit(_ id: String) {
        guard let message = outgoing.first(where: { $0.id == id }) else { return }
        discard(id)
        recalled = RecalledText(text: message.text, serial: (recalled?.serial ?? 0) + 1)
    }

    public func sendOutgoingNow(_ id: String) async {
        guard let messageId = outgoing.first(where: { $0.id == id })?.messageId else { return }
        do {
            try await account.client.sendMessageNow(key, messageId: messageId)
            if let index = outgoing.firstIndex(where: { $0.id == id }) { outgoing[index].mode = .interrupt }
        } catch {
            lastFailure = ShownError(error)
        }
    }

    public func sendNow(_ message: Message) async {
        do {
            try await account.client.sendMessageNow(key, messageId: message.id)
            loadQueue()
        } catch {
            lastFailure = ShownError(error)
        }
    }

    public func cancelQueued(_ message: Message) async {
        do {
            try await account.client.cancelMessage(key, messageId: message.id)
            serverQueue.removeAll { $0.id == message.id }
        } catch let error as APIError where error.status == 410 {
            serverQueue.removeAll { $0.id == message.id }
        } catch {
            lastFailure = ShownError(error)
        }
    }

    private func deliver(_ message: OutgoingMessage) {
        let client = account.client
        let key = key
        Task { [weak self] in
            do {
                let sent = try await client.sendMessage(key, text: message.text, mode: message.mode, idempotencyKey: message.idempotencyKey)
                guard let self else { return }
                if self.removedWhileSaving.remove(message.id) != nil {
                    if let sent {
                        try? await client.cancelMessage(key, messageId: sent.id)
                        self.serverQueue.removeAll { $0.id == sent.id }
                    }
                    return
                }
                if let index = self.outgoing.firstIndex(where: { $0.id == message.id }) {
                    self.outgoing[index].messageId = sent?.id
                    self.outgoing[index].state = .queued
                }
                if let sent {
                    if self.account.messages[sent.id] == nil {
                        self.account.record(sent)
                    } else {
                        self.messagesDidChange()
                    }
                }
                self.account.update(key) { $0.pending += 1 }
                self.refreshSession(after: .milliseconds(600))
            } catch {
                guard let self else { return }
                self.removedWhileSaving.remove(message.id)
                if let index = self.outgoing.firstIndex(where: { $0.id == message.id }) {
                    self.outgoing[index].state = .failed(Account.describe(error))
                }
            }
        }
    }

    public func interrupt() async {
        do {
            try await account.client.interrupt(key)
            refreshSession(after: .milliseconds(500))
        } catch {
            lastFailure = ShownError(error)
        }
    }

    public func choose(_ option: SessionPromptOption) async -> Bool {
        guard let prompt, !answering else { return false }
        answering = true
        defer { answering = false }
        do {
            let keys = option.keys.isEmpty ? [option.key].filter { !$0.isEmpty } : option.keys
            try await account.client.sendKeys(key, keys: keys, expect: prompt.onScreen)
            answeredSignature = prompt.signature
            refreshSession(after: .milliseconds(300))
            return true
        } catch {
            lastFailure = ShownError(error)
            await loadPrompt()
            return false
        }
    }

    public func reply(toPrompt text: String) async -> Bool {
        let trimmed = text.trimmingCharacters(in: .whitespacesAndNewlines)
        guard let prompt, !trimmed.isEmpty, !answering else { return false }
        answering = true
        defer { answering = false }
        do {
            if let typed = prompt.typedOption {
                try await account.client.sendKeys(key, keys: typed.keysToPress, expect: prompt.onScreen)
                try await account.client.sendText(key, text: trimmed)
            } else {
                try await account.client.sendText(key, text: trimmed, expect: prompt.onScreen)
            }
            answeredSignature = prompt.signature
            refreshSession(after: .milliseconds(300))
            return true
        } catch {
            lastFailure = ShownError(error)
            return false
        }
    }

    public func answer(_ questions: [Question], with answers: [QuestionAnswer]) async -> Bool {
        guard !answering else { return false }
        answering = true
        defer { answering = false }
        do {
            try await account.client.run(AnswerPlan.steps(questions, answers), in: key)
            refreshSession(after: .milliseconds(600))
            return true
        } catch {
            lastFailure = ShownError(error)
            return false
        }
    }

    public func loadLoginRequests() async {
        if let requests = try? await account.client.loginRequests(sandboxId: key.sandboxId) {
            for request in requests { account.record(request) }
        }
        if let logins = try? await account.client.savedLogins() {
            savedLogins = logins
        }
    }

    public func savedLogins(for request: SiteLoginRequest) -> [SavedLogin] {
        savedLogins.filter { $0.serves(request) }
    }

    public func otherSavedLogins(for request: SiteLoginRequest) -> [SavedLogin] {
        savedLogins.filter { !$0.serves(request) }
    }

    public func answer(_ request: SiteLoginRequest, _ answer: SiteLoginAnswer) async -> Bool {
        guard !answering else { return false }
        answering = true
        defer { answering = false }
        do {
            let updated = try await account.client.answerLogin(request, answer)
            account.record(updated)
            return true
        } catch {
            lastFailure = ShownError(error)
            return false
        }
    }

    public private(set) var confirmingModel: String?
    private var switchedModel: String?
    private var switchedFrom = ""

    public var shownModel: String {
        let current = session?.model ?? ""
        if let switchedModel, switchedFrom == current { return switchedModel }
        return ModelChoice.choice(current)
    }

    private func followModelSwitches(in events: [SessionEvent]) {
        let current = session?.model ?? ""
        for event in events where event.kind == .notice {
            guard let next = ModelChoice.switchedTo(event.text) else { continue }
            switchedModel = next == ModelChoice.choice(current) ? nil : next
            switchedFrom = current
        }
    }

    public var confirmingModelNote: String? {
        guard let confirmingModel else { return nil }
        return "Claude asks you to confirm the switch to \(ModelChoice.label(confirmingModel)): the next reply re-reads the whole conversation, so it is slower and uses more tokens."
    }

    public func setModel(_ model: String) async {
        do {
            let change = try await account.client.setSessionModel(key, model: model)
            if change.confirm {
                confirmingModel = model
                confirmTask?.cancel()
                confirmTask = Task { [weak self] in
                    try? await Task.sleep(for: .seconds(60))
                    guard let self, !Task.isCancelled else { return }
                    self.confirmingModel = nil
                }
                await account.reloadSessions(sandboxId: key.sandboxId)
                sessionDidChange()
                await loadPrompt()
                refreshSession(after: .milliseconds(2500))
            } else {
                confirmingModel = nil
                refreshSession(after: .milliseconds(800))
            }
        } catch {
            lastFailure = ShownError(error)
        }
    }

    public func shareURL(publicLink: Bool) async -> URL? {
        do {
            let share = try await account.client.createShare(key, publicLink: publicLink)
            return URL(string: share.url)
        } catch {
            lastFailure = ShownError(error)
            return nil
        }
    }

    public func stopSharing() async {
        do {
            try await account.client.deleteShare(key)
        } catch {
            lastFailure = ShownError(error)
        }
    }

    public func clearError() {
        lastFailure = nil
    }

    private func persist() {
        let events = log.events
        let cache = account.cache
        let key = key
        guard !events.isEmpty else { return }
        Task.detached(priority: .background) {
            cache.saveTranscript(key, events: events)
        }
    }
}
