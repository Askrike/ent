import Foundation
import Testing
@testable import EntKit
#if canImport(FoundationNetworking)
import FoundationNetworking
#endif

enum Live {
    static let environment = ProcessInfo.processInfo.environment
    static let url = environment["ENT_LIVE_URL"].flatMap(ServerURL.normalize)
    static let token = environment["ENT_LIVE_TOKEN"]
    static let enabled = url != nil && token != nil
    static let endToEnd = enabled && environment["ENT_LIVE_E2E"] == "1"
    static let transport = URLSessionTransport()

    static func client() -> APIClient {
        APIClient(baseURL: url!, token: token, transport: transport)
    }

    static func credentials() -> Credentials {
        Credentials(server: url!, token: token!, login: "")
    }
}

@MainActor
func waitFor(_ what: String, timeout: Duration, every interval: Duration = .milliseconds(250), _ condition: @MainActor () async -> Bool) async throws {
    let clock = ContinuousClock()
    let deadline = clock.now + timeout
    while clock.now < deadline {
        if await condition() { return }
        try await Task.sleep(for: interval)
    }
    throw APIError(status: 0, message: "timed out waiting for \(what)")
}

@Suite(.enabled(if: Live.enabled), .serialized) struct LiveReadTests {
    @Test func readsStatusAndProfile() async throws {
        let client = Live.client()
        let status = try await client.status()
        #expect(!status.setupRequired)
        #expect(ServerURL.normalize(status.baseUrl) != nil)
        let me = try await client.me()
        #expect(!me.login.isEmpty)
    }

    @Test func decodesEveryRealSandboxAndSession() async throws {
        let client = Live.client()
        let sandboxes = try await client.sandboxes()
        #expect(!sandboxes.isEmpty)
        #expect(sandboxes.allSatisfy { $0.state != .unknown })
        #expect(sandboxes.filter { !$0.isShared }.allSatisfy { !$0.autoStopFrom.isEmpty && !AutoStop.choices(for: $0).isEmpty })
        #expect(try await client.integrations().autoStop != nil)
        let sessions = try await client.allSessions()
        #expect(sessions.allSatisfy { !$0.sandboxId.isEmpty && $0.startedAt != nil })
        let sections = Inbox.sections(sessions)
        #expect(sections.flatMap(\.sessions).count <= sessions.count)
        if let running = sandboxes.first(where: { $0.state == .running }) {
            _ = try await client.sessions(sandboxId: running.id)
            let folders = try await client.folders(sandboxId: running.id)
            #expect(folders.home.hasPrefix("/"))
            _ = try await client.listeningPorts(running.id)
            _ = try await client.loginRequests(sandboxId: running.id)
        }
        _ = try await client.savedLogins()
    }

    @Test func streamsARealTranscriptBacklog() async throws {
        let client = Live.client()
        let sessions = try await client.allSessions()
        let candidate = sessions.filter { !$0.archived }.max { $0.sortDate < $1.sortDate }
        guard let session = candidate else { return }
        var backlog: [SessionEvent]?
        let clock = ContinuousClock()
        let started = clock.now
        for await event in SessionFeed.events(client: client, key: session.key, tail: { 40 }) {
            if case .backlog(let events, _) = event {
                backlog = events
                break
            }
            if case .failed(let failure, _) = event {
                Issue.record("stream failed: \(failure)")
                break
            }
        }
        let elapsed = clock.now - started
        #expect(backlog != nil)
        #expect(elapsed < .seconds(15))
        let log = TranscriptLog(events: backlog ?? [])
        _ = log.items(working: session.working)
        _ = try await client.messages(session.key)
        _ = try await client.prompt(session.key)
    }

    @Test func receivesTheServerFeedHello() async throws {
        var connected = false
        for await event in ServerFeed.events(client: Live.client()) {
            if case .connected = event {
                connected = true
                break
            }
            if case .failed(let failure, _) = event {
                Issue.record("feed failed: \(failure)")
                break
            }
        }
        #expect(connected)
    }

    @Test func decodesRoutinesTemplatesAndPersonalSettings() async throws {
        let client = Live.client()
        let routines = try await client.routines()
        #expect(routines.allSatisfy { $0.status != .unknown })
        if let routine = routines.first {
            let runs = try await client.runs(routineId: routine.id, limit: 5)
            #expect(runs.allSatisfy { $0.routineId == routine.id && $0.status != .unknown })
            #expect(try await client.routine(routine.id).id == routine.id)
        }
        let templates = try await client.templates()
        #expect(templates.allSatisfy { $0.state != .unknown })
        let sizes = try await client.sizes()
        #expect(!sizes.isEmpty)
        let accounts = try await client.claudeAccounts()
        #expect(accounts.filter(\.active).count <= 1)
        _ = try await client.environment()
        let integrations = try await client.integrations()
        #expect(integrations.github != nil)
        if let running = try await client.sandboxes().first(where: { $0.state == .running }) {
            let stats = try await client.stats(running.id)
            #expect(stats.memTotalMB > 0)
            #expect((0...1).contains(stats.memoryFraction))
        }
    }

    @Test func decodesAppRequestsAndSavedLogins() async throws {
        let client = Live.client()
        let requests = try await client.appRequests()
        #expect(requests.allSatisfy { $0.state != .unknown && !$0.id.isEmpty })
        _ = try await client.savedLogins()
        let apps = try await client.appToolNames()
        #expect(apps.allSatisfy { !$0.id.isEmpty && !$0.name.isEmpty })
        let catalog = try await client.appCatalog()
        #expect(catalog.map(\.id) == apps.map(\.id))
        #expect(catalog.flatMap(\.connections).allSatisfy { !$0.status.isEmpty })
        _ = try await client.secretRequests()
    }

    @Test func startsADeviceSignInWithoutApprovingIt() async throws {
        let client = APIClient(baseURL: Live.url!, token: nil, transport: Live.transport)
        let code = try await client.startDeviceSignIn(name: "ent for iOS tests")
        #expect(code.userCode.count == 14)
        #expect(code.userCode.split(separator: "-").count == 3)
        #expect(code.verifyURL.hasSuffix("/device"))
        #expect(!code.verifyURL.contains(code.userCode))
        let poll = try await client.pollDeviceSignIn(code: code.code)
        #expect(poll.status == "pending")
        #expect(poll.token.isEmpty)
    }

    @Test func rejectsABadToken() async throws {
        let client = APIClient(baseURL: Live.url!, token: "ent_not_a_real_token", transport: Live.transport)
        await #expect(throws: APIError.self) { try await client.me() }
        do {
            _ = try await client.me()
        } catch let error as APIError {
            #expect(error.isUnauthorized)
        }
    }

    @MainActor @Test func coldStartsAnAccountQuickly() async throws {
        let account = Account(credentials: Live.credentials(), transport: Live.transport, cache: temporaryCache())
        let clock = ContinuousClock()
        let started = clock.now
        await account.reload()
        let elapsed = clock.now - started
        #expect(account.loadState == .loaded)
        #expect(elapsed < .seconds(10))
        account.cache.clear()
    }
}

@Suite(.enabled(if: Live.endToEnd), .serialized, .timeLimit(.minutes(15))) struct LiveEndToEndTests {
    struct NewSandbox: Encodable {
        var name: String
        var size: String?
        var cpus: Int?
        var memoryMB: Int?
        var diskGB: Int?

        static func named(_ name: String) -> NewSandbox {
            guard let memory = Live.environment["ENT_LIVE_MEMORY_MB"].flatMap(Int.init) else { return NewSandbox(name: name, size: "small") }
            return NewSandbox(name: name, cpus: 2, memoryMB: memory, diskGB: 30)
        }
    }

    @MainActor @Test func followsAndSteersARealSession() async throws {
        let client = Live.client()
        let name = "\(Live.environment["ENT_LIVE_PREFIX"] ?? "ios-e2e")-\(Int(Date().timeIntervalSince1970) % 100000)"
        let created: Sandbox = try await client.send("POST", "/api/v1/sandboxes", body: NewSandbox.named(name))
        var started: SessionKey?
        do {
            try await steer(client: client, sandboxId: created.id) { started = $0 }
        } catch {
            await cleanUp(client: client, sandboxId: created.id, session: started)
            throw error
        }
        await cleanUp(client: client, sandboxId: created.id, session: started)
        let remaining = try await client.sandboxes()
        #expect(!remaining.contains { $0.id == created.id && $0.state != .deleting })
    }

    func cleanUp(client: APIClient, sandboxId: String, session: SessionKey?) async {
        if let session {
            try? await client.archive(session)
            try? await client.deleteSession(session)
        }
        _ = try? await client.call("DELETE", "/api/v1/sandboxes/\(APIClient.segment(sandboxId))")
    }

    @MainActor func steer(client: APIClient, sandboxId: String, started: (SessionKey) -> Void) async throws {
        let account = Account(credentials: Live.credentials(), transport: Live.transport, cache: temporaryCache())
        defer { account.cache.clear() }
        await account.reload()
        try await waitFor("the sandbox to run", timeout: .seconds(240), every: .seconds(3)) {
            if let fresh = try? await client.sandbox(sandboxId) { account.upsert(fresh) }
            return account.sandbox(sandboxId)?.state == .running
        }

        let newSession = NewSessionModel(account: account, sandboxId: sandboxId)
        newSession.prompt = "Reply with only the word pong."
        newSession.model = "haiku"
        guard let session = await newSession.start() else {
            throw APIError(status: 0, message: newSession.error ?? "could not start a session")
        }
        started(session.key)
        #expect(account.session(session.key) != nil)

        let model = SessionModel(key: session.key, account: account)
        model.isVisible = true
        model.start()
        defer { model.stop() }
        try await waitFor("pong", timeout: .seconds(180), every: .seconds(1)) {
            model.items.contains { item in
                if case .assistant(let text) = item.content { return text.lowercased().contains("pong") }
                return false
            }
        }
        try await waitFor("the turn to finish", timeout: .seconds(60), every: .seconds(2)) {
            await account.reloadSessions(sandboxId: sandboxId)
            return model.session.map { !$0.working } ?? false
        }

        model.send("Now reply with only the word ping.")
        try await waitFor("ping", timeout: .seconds(180), every: .seconds(1)) {
            model.items.contains { item in
                if case .assistant(let text) = item.content { return text.lowercased().contains("ping") }
                return false
            }
        }
        let users = model.items.compactMap { item -> String? in
            if case .user(let text, _, _) = item.content { return text }
            return nil
        }
        #expect(users.contains("Now reply with only the word ping."))
        try await waitFor("the outgoing message to settle", timeout: .seconds(10)) { model.outgoing.isEmpty }

        let renamed = "\(account.sandbox(sandboxId)!.name)-r"
        try await account.rename(account.sandbox(sandboxId)!, to: renamed)
        #expect(account.sandbox(sandboxId)?.name == renamed)
        let stats = try await client.stats(sandboxId)
        #expect(stats.memTotalMB > 0)

        var draft = RoutineDraft()
        draft.prompt = "Reply with only the word routine."
        draft.sandboxId = sandboxId
        draft.model = "haiku"
        draft.active = false
        let routine = try await account.create(draft)
        #expect(routine.isPaused)
        #expect(routine.displayName == "Reply with only the word routine")
        do {
            try await account.runNow(routine)
            try await waitFor("the routine run to finish", timeout: .seconds(180), every: .seconds(2)) {
                let runs = (try? await client.runs(routineId: routine.id, limit: 5)) ?? []
                return runs.contains { !$0.status.active && $0.status != .unknown }
            }
            let runs = try await client.runs(routineId: routine.id, limit: 5)
            #expect(runs.first?.manual == true)
            #expect(runs.first?.status == .succeeded)
            if let key = runs.first?.session?.key {
                try? await client.archive(key)
                try? await client.deleteSession(key)
            }
        } catch {
            try? await account.delete(routine)
            throw error
        }
        try await account.delete(routine)
        await account.reloadRoutines()
        #expect(account.routine(routine.id) == nil)
    }
}

@Suite(.enabled(if: Live.endToEnd), .serialized) struct LiveWriteTests {
    @Test func explainsARefusedSandboxWithoutCreatingOne() async throws {
        let client = Live.client()
        await #expect(throws: APIError.self) {
            _ = try await client.createSandbox(name: "us-ios-app-refused", size: "no-such-size", template: nil)
        }
        do {
            _ = try await client.createSandbox(name: "us-ios-app-refused", size: "no-such-size", template: nil)
        } catch let error as APIError {
            #expect((400...499).contains(error.status) || error.status == 503)
            #expect(!error.message.isEmpty)
            #expect(!error.message.hasPrefix("The server answered with status"))
        }
        let after = try await client.sandboxes()
        #expect(!after.contains { $0.name == "us-ios-app-refused" })
    }

    @MainActor @Test func addsAndRemovesAnEnvironmentVariable() async throws {
        let client = Live.client()
        let key = "US_IOS_APP_LIVE_\(Int(Date().timeIntervalSince1970) % 100000)"
        try await client.setEnvironment([key: "1"])
        do {
            #expect(try await client.environment().contains { $0.key == key })
        } catch {
            try? await client.deleteEnvironment(key)
            throw error
        }
        try await client.deleteEnvironment(key)
        #expect(try await !client.environment().contains { $0.key == key })
    }
}

@Suite(.enabled(if: ProcessInfo.processInfo.environment["ENT_LIVE_ANON_URL"] != nil)) struct LiveAnonymousTests {
    @MainActor @Test func resolvesAServerFromWhatPeopleType() async throws {
        let raw = ProcessInfo.processInfo.environment["ENT_LIVE_ANON_URL"]!
        let expected = try #require(ServerURL.normalize(raw))
        for typed in [raw, "  \(expected.host ?? raw)/sandboxes  ", expected.absoluteString + "/"] {
            let model = SignInModel(server: typed, transport: Live.transport, deviceName: "ent for iOS tests")
            let resolved = try await model.resolveServer()
            let host = try #require(resolved.host)
            #expect(host == expected.host || host.hasSuffix("." + (expected.host ?? "")))
            #expect(resolved.scheme == "https")
        }
    }
}

enum LiveBilling {
    static let environment = ProcessInfo.processInfo.environment
    static let url = environment["ENT_BILLING_URL"].flatMap(ServerURL.normalize)
    static let enabled = url != nil && environment["ENT_BILLING_MEMBER_TOKEN"] != nil
    static let transport = URLSessionTransport()

    static func client(_ name: String) -> APIClient? {
        guard let url, let token = environment[name], !token.isEmpty else { return nil }
        return APIClient(baseURL: url, token: token, transport: transport)
    }
}

@Suite(.enabled(if: LiveBilling.enabled), .serialized) struct LiveBillingTests {
    @MainActor @Test func showsPricesAndTheBillingPage() async throws {
        let client = try #require(LiveBilling.client("ENT_BILLING_MEMBER_TOKEN"))
        let sizes = try await client.sizes()
        #expect(sizes.allSatisfy { $0.price.hasPrefix("$") && $0.price.hasSuffix("/h") })
        #expect(SandboxSize.preferred(in: sizes) == "small")
        let account = Account(credentials: Credentials(server: client.baseURL, token: client.token!, login: ""), transport: LiveBilling.transport, cache: temporaryCache())
        defer { account.cache.clear() }
        let settings = SettingsModel(account: account)
        await settings.load()
        let billing = try #require(settings.pages.first { $0.extensionName == "billing" })
        let model = PageModel(account: account, ref: billing)
        await model.load()
        let page = try #require(model.page)
        #expect(model.title == "Billing")
        #expect(page.sections.contains { $0.stats.contains { $0.label == "Balance" && $0.value.hasPrefix("$") } })
        let plans = try #require(page.sections.firstIndex { !$0.choices.isEmpty })
        #expect(page.sections[plans].choices.count >= 2)
        #expect(page.sections[plans].footnote.contains("$"))
        let emailSection = try #require(page.sections.firstIndex { $0.fields.contains { $0.kind == .email } })
        let save = try #require(page.sections[emailSection].actions.first)
        model.setValue("not an email", section: emailSection, field: "email")
        #expect(await model.run(save, section: emailSection) == nil)
        #expect(model.notice?.tone == .error)
        model.setValue("us-ios-member@example.com", section: emailSection, field: "email")
        #expect(await model.run(save, section: emailSection) == nil)
        #expect(model.failure == nil)
        let refreshed = try #require(model.page)
        let plan = try #require(refreshed.sections.first { !$0.choices.isEmpty }?.choices.first?.action)
        #expect(!plan.disabled)
        let checkout = await model.run(plan, section: refreshed.sections.firstIndex { !$0.choices.isEmpty }!)
        #expect(checkout?.scheme?.hasPrefix("http") == true)
        #expect(model.waitingForReturn)
        await model.returned()
        #expect(!model.waitingForReturn)
        #expect(model.page != nil)
    }

    @MainActor @Test func explainsAStartRefusedForUsedUpCreditWithItsBillingLink() async throws {
        let client = try #require(LiveBilling.client("ENT_BILLING_BROKE_TOKEN"))
        let account = Account(credentials: Credentials(server: client.baseURL, token: client.token!, login: ""), transport: LiveBilling.transport, cache: temporaryCache())
        defer { account.cache.clear() }
        await account.reload()
        do {
            _ = try await account.createSandbox(name: "us-ios-refused", size: "small", template: nil)
            Issue.record("the server let a customer with no credit create a sandbox")
        } catch {
            let shown = ShownError(error)
            #expect(shown.message.contains("credit"))
            let link = try #require(shown.link)
            #expect(link.title == "Open billing")
            let url = try #require(link.url)
            #expect(PageRef.link(url, on: client.baseURL)?.page == "billing")
        }
        #expect(!account.sandboxes.contains { $0.name == "us-ios-refused" })
        do {
            _ = try await client.createSandbox(name: "us-ios-refused", size: "large", template: nil)
            Issue.record("the server let a customer with no plan create a large sandbox")
        } catch let error as APIError {
            #expect(error.status == 403)
            #expect(error.link != nil)
        }
    }

    @MainActor @Test func refusesASuspendedAccountsToken() async throws {
        let suspended = try #require(LiveBilling.client("ENT_BILLING_SUSPENDED_TOKEN"))
        do {
            _ = try await suspended.me()
            Issue.record("a suspended account's token still works")
        } catch let error as APIError {
            #expect(error.isUnauthorized)
        }
    }
}

@Suite(.enabled(if: Live.endToEnd), .serialized) struct LiveSignInTests {
    @MainActor @Test func signsInWithADeviceCodeAndSignsOutAgain() async throws {
        let approver = Live.client()
        let store = MemoryCredentialStore()
        let app = AppModel(store: store, transport: Live.transport, deviceName: "ent for iOS tests") { _ in temporaryCache() }
        let signIn = try #require(app.signIn)
        signIn.serverText = Live.url!.host ?? ""
        let page = await signIn.begin()
        #expect(page?.path == "/device")
        let code = try #require(signIn.userCode)
        struct Approve: Encodable { var userCode: String }
        _ = try await approver.call("POST", "/api/v1/auth/device/approve", body: Approve(userCode: code))
        try await waitFor("the app to sign in", timeout: .seconds(20)) { app.account != nil }
        let account = try #require(app.account)
        let token = account.credentials.token
        #expect(store.load()?.token == token)
        #expect(try await account.client.me().login == (try await approver.me().login))
        await app.signOut()
        #expect(app.account == nil)
        #expect(app.signIn != nil)
        #expect(store.load() == nil)
        do {
            _ = try await APIClient(baseURL: Live.url!, token: token, transport: Live.transport).me()
            Issue.record("the token still works after signing out")
        } catch let error as APIError {
            #expect(error.isUnauthorized)
        }
    }
}
