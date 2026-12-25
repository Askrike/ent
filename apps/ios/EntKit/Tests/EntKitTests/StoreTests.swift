import Foundation
import Testing
@testable import EntKit

@MainActor
@Suite struct StoreTests {
    let server = URL(string: "https://ent.example.com")!

    func account(_ transport: MockTransport) -> Account {
        Account(credentials: Credentials(server: server, token: "ent_test", login: "octo"), transport: transport, cache: temporaryCache())
    }

    func until(_ condition: @MainActor () -> Bool, timeout: Duration = .seconds(5)) async {
        let clock = ContinuousClock()
        let deadline = clock.now + timeout
        while !condition(), clock.now < deadline {
            try? await Task.sleep(for: .milliseconds(10))
        }
    }

    @Test func signsInWithTheDeviceFlow() async throws {
        let transport = MockTransport()
        transport.on("GET", "/api/v1/status", json: #"{"version":"1","setupRequired":false,"baseUrl":"https://ent.example.com"}"#)
        transport.on("POST", "/api/v1/auth/device", json: #"{"code":"c0de","userCode":"BCDF-GHJK-LMNP","verifyUrl":"https://ent.example.com/device","expiresAt":"2099-01-01T00:00:00Z","intervalMs":10}"#)
        transport.on("POST", "/api/v1/auth/device/poll", json: #"{"status":"pending"}"#)
        transport.on("POST", "/api/v1/auth/device/poll", json: #"{"status":"approved","token":"ent_new"}"#)
        transport.on("GET", "/api/v1/me", json: #"{"id":"u1","login":"octo","admin":false}"#)
        let model = SignInModel(server: "ent.example.com/", transport: transport, deviceName: "ent for iPhone")
        var signedIn: Credentials?
        model.onSignedIn = { credentials, _ in signedIn = credentials }
        let verify = await model.begin()
        #expect(verify?.absoluteString == "https://ent.example.com/device")
        #expect(model.userCode == "BCDF-GHJK-LMNP")
        await until { signedIn != nil }
        #expect(signedIn == Credentials(server: server, token: "ent_new", login: "octo"))
        let body = transport.requests("POST", "/api/v1/auth/device").first?.httpBody.map { String(decoding: $0, as: UTF8.self) }
        #expect(body == #"{"name":"ent for iPhone"}"#)
        #expect(transport.requests("GET", "/api/v1/me").first?.value(forHTTPHeaderField: "Authorization") == "Bearer ent_new")
    }

    @Test func startsSignInOnTheHostedServer() async throws {
        let transport = MockTransport()
        transport.on("GET", "/api/v1/status", json: #"{"version":"1","setupRequired":false,"baseUrl":"https://ent.garden"}"#)
        transport.on("POST", "/api/v1/auth/device", json: #"{"code":"c0de","userCode":"BCDF-GHJK-LMNP","verifyUrl":"https://ent.garden/device","expiresAt":"2099-01-01T00:00:00Z","intervalMs":10000}"#)
        let model = SignInModel(server: "ent.example.com", transport: transport, deviceName: "ent for iPhone")
        let verify = await model.beginHosted()
        #expect(verify?.absoluteString == "https://ent.garden/device")
        #expect(model.serverText == "ent.garden")
        #expect(transport.requests("POST", "/api/v1/auth/device").first?.url?.host == "ent.garden")
        model.cancel()
    }

    @Test func hostedSignInFailsLikeAnyOtherServer() async {
        let transport = MockTransport()
        transport.on("GET", "/api/v1/status", status: 404, json: #"{"error":"not found"}"#)
        let model = SignInModel(transport: transport, deviceName: "x")
        #expect(await model.beginHosted() == nil)
        guard case .failed = model.phase else {
            Issue.record("expected failure, got \(model.phase)")
            return
        }
        #expect(!model.isBusy)
    }

    @Test func opensTheOwnServerFormOnlyForAnotherServer() {
        #expect(SignInModel.hostedServer == "ent.garden")
        for hosted in ["", "  ", "ent.garden", "https://ent.garden/", "ENT.GARDEN", "app.ent.garden", "https://app.ent.garden/sandboxes"] {
            #expect(!SignInModel.prefersOwnServer(hosted), "\(hosted)")
        }
        for own in ["ent.example.com", "https://ent.example.com/x", "localhost:8080", "notent.garden", "ent.garden.example.com"] {
            #expect(SignInModel.prefersOwnServer(own), "\(own)")
        }
    }

    @Test func signsInToEntGardenOnItsDashboardHostSoItsLinksOpenInTheApp() async throws {
        let transport = MockTransport()
        transport.on("GET", "/api/v1/status", json: #"{"version":"60667971","setupRequired":false,"passwordLogin":false,"authenticated":false,"baseUrl":"https://app.ent.garden","previewDomain":"ent.garden","publicPages":[{"extension":"billing","id":"help","title":"Help","place":"public","path":"/pages/help"}],"signup":"open","fixedSizes":true,"signInNote":"New here? Sign in with GitHub to get started."}"#)
        transport.on("POST", "/api/v1/auth/device", json: #"{"code":"c0de","userCode":"BCDF-GHJK-LMNP","verifyUrl":"https://app.ent.garden/device","expiresAt":"2099-01-01T00:00:00Z","intervalMs":10}"#)
        transport.on("POST", "/api/v1/auth/device/poll", json: #"{"status":"pending"}"#)
        transport.on("POST", "/api/v1/auth/device/poll", json: #"{"status":"approved","token":"ent_new"}"#)
        transport.on("GET", "/api/v1/me", json: #"{"id":"u1","login":"octo","admin":false}"#)
        let model = SignInModel(transport: transport, deviceName: "ent for iPhone")
        var signedIn: Credentials?
        model.onSignedIn = { credentials, _ in signedIn = credentials }
        #expect(model.signInPageHost == nil)
        let verify = await model.beginHosted()
        #expect(verify?.absoluteString == "https://app.ent.garden/device")
        #expect(model.signInPageHost == "app.ent.garden")
        await until { signedIn != nil }
        let server = try #require(signedIn?.server)
        #expect(server.absoluteString == "https://app.ent.garden")
        #expect(signedIn?.token == "ent_new")
        #expect(transport.requests("GET", "/api/v1/me").first?.url?.host == "app.ent.garden")
        let billing = try #require(URL(string: "https://app.ent.garden/settings/x/billing/billing"))
        #expect(PageRef.link(billing, on: server)?.page == "billing")
        #expect(PageRef.link(URL(string: "https://my-app.ent.garden/settings/x/billing/billing")!, on: server) == nil)
    }

    @Test func staysOnTheTypedServerWhenItNamesAnUnrelatedOrDowngradedAddress() async throws {
        for (typed, base, expected) in [
            ("ent.example.com", "https://elsewhere.example.net", "https://ent.example.com"),
            ("ent.example.com", "http://app.ent.example.com", "https://ent.example.com"),
            ("ent.example.com", "https://notent.example.com", "https://ent.example.com"),
            ("ent.example.com", "https://ENT.example.com", "https://ent.example.com"),
            ("ent.example.com", "https://app.ent.example.com", "https://app.ent.example.com"),
        ] {
            let transport = MockTransport()
            transport.on("GET", "/api/v1/status", json: #"{"version":"1","setupRequired":false,"baseUrl":"\#(base)"}"#)
            let model = SignInModel(server: typed, transport: transport, deviceName: "x")
            let resolved = try await model.resolveServer()
            #expect(resolved.absoluteString.lowercased() == expected, "\(base)")
        }
    }

    @Test func switchingBetweenTheHostedAndYourOwnServerClearsTheLastError() async {
        let transport = MockTransport()
        transport.on("GET", "/api/v1/status", status: 404, json: #"{"error":"not found"}"#)
        let model = SignInModel(server: "example.com", transport: transport, deviceName: "x")
        #expect(await model.begin() == nil)
        guard case .failed = model.phase else {
            Issue.record("expected failure, got \(model.phase)")
            return
        }
        model.dismissFailure()
        #expect(model.phase == .enterServer)
        #expect(model.serverText == "example.com")
    }

    @Test func dismissingAFailureLeavesASignInInProgressAlone() async {
        let transport = MockTransport()
        transport.on("GET", "/api/v1/status", json: #"{"version":"1","setupRequired":false,"baseUrl":"https://ent.example.com"}"#)
        transport.on("POST", "/api/v1/auth/device", json: #"{"code":"c0de","userCode":"BCDF-GHJK-LMNP","verifyUrl":"https://ent.example.com/device","expiresAt":"2099-01-01T00:00:00Z","intervalMs":10000}"#)
        let model = SignInModel(server: "ent.example.com", transport: transport, deviceName: "x")
        _ = await model.begin()
        model.dismissFailure()
        #expect(model.userCode == "BCDF-GHJK-LMNP")
        #expect(model.signInPageHost == "ent.example.com")
        model.reset()
        #expect(model.signInPageHost == nil)
    }

    @Test func stopsWaitingWhenTheApprovedAccountIsSuspended() async throws {
        let transport = MockTransport()
        transport.on("GET", "/api/v1/status", json: #"{"version":"1","setupRequired":false,"baseUrl":"https://ent.example.com"}"#)
        transport.on("POST", "/api/v1/auth/device", json: #"{"code":"c0de","userCode":"BCDF-GHJK-LMNP","verifyUrl":"https://ent.example.com/device","expiresAt":"2099-01-01T00:00:00Z","intervalMs":10}"#)
        transport.on("POST", "/api/v1/auth/device/poll", status: 503, json: #"{"error":"busy"}"#)
        transport.on("POST", "/api/v1/auth/device/poll", status: 403, json: #"{"error":"This ent account is suspended. Reason: spam Contact the admin of this server."}"#)
        let model = SignInModel(server: "ent.example.com", transport: transport, deviceName: "ent for iPhone")
        _ = await model.begin()
        await until { if case .failed = model.phase { return true } else { return false } }
        #expect(model.phase == .failed("This ent account is suspended. Reason: spam Contact the admin of this server."))
    }

    @Test func rejectsServersThatNeedSetup() async {
        let transport = MockTransport()
        transport.on("GET", "/api/v1/status", json: #"{"setupRequired":true}"#)
        let model = SignInModel(server: "ent.example.com", transport: transport, deviceName: "x")
        _ = await model.begin()
        guard case .failed(let message) = model.phase else {
            Issue.record("expected failure, got \(model.phase)")
            return
        }
        #expect(message.contains("isn’t set up"))
    }

    @Test func signsInWithAToken() async {
        let transport = MockTransport()
        transport.on("GET", "/api/v1/status", json: #"{"baseUrl":"https://ent.example.com"}"#)
        transport.on("GET", "/api/v1/me", status: 401, json: #"{"error":"unauthorized"}"#)
        let model = SignInModel(server: "ent.example.com", transport: transport, deviceName: "x")
        await model.signIn(withToken: "nope")
        #expect(model.phase == .failed("API tokens start with ent_. Create one in the dashboard under Settings → API tokens."))
        await model.signIn(withToken: "ent_bad")
        #expect(model.phase == .failed("That token isn’t valid on this server."))
    }

    @Test func loadsAndAppliesServerEvents() async throws {
        let transport = MockTransport()
        transport.on("GET", "/api/v1/sandboxes", json: String(decoding: try Fixture.data("sandboxes.json"), as: UTF8.self))
        transport.on("GET", "/api/v1/sessions", json: String(decoding: try Fixture.data("sessions.json"), as: UTF8.self))
        transport.on("GET", "/api/v1/me", json: #"{"id":"u1","login":"octo"}"#)
        transport.on("GET", "/api/v1/sandboxes/sb1/sessions", json: #"[{"id":"fresh","sandboxId":"sb1","sandboxName":"alpha","running":true,"working":true}]"#)
        let account = account(transport)
        await account.reload()
        #expect(account.loadState == .loaded)
        #expect(account.sessions.count == 6)
        #expect(account.user?.login == "octo")

        let stopped = try JSON.decoder().decode(ServerEvent.self, from: Data(#"{"type":"sandbox","sandbox":{"id":"sb2","name":"beta","state":"starting"}}"#.utf8))
        account.handle(stopped)
        #expect(account.sandbox("sb2")?.state == .starting)

        account.handle(try JSON.decoder().decode(ServerEvent.self, from: Data(#"{"type":"sessions","sandboxId":"sb1"}"#.utf8)))
        await until { account.sessions.contains { $0.id == "fresh" } }
        #expect(account.sessions.filter { $0.sandboxId == "sb1" }.map(\.id) == ["fresh"])

        account.handle(try JSON.decoder().decode(ServerEvent.self, from: Data(#"{"type":"sandbox.deleted","deleted":"sb1"}"#.utf8)))
        #expect(account.sandbox("sb1") == nil)
        #expect(account.sessions.isEmpty)
    }

    @Test func reportsExpiredTokens() async {
        let transport = MockTransport()
        transport.on("GET", "/api/v1/sandboxes", status: 401, json: #"{"error":"unauthorized"}"#)
        transport.on("GET", "/api/v1/sessions", status: 401, json: #"{"error":"unauthorized"}"#)
        let account = account(transport)
        var expired = false
        account.onUnauthorized = { expired = true }
        await account.reload()
        #expect(expired)
    }

    @Test func restoresItsCache() async throws {
        let transport = MockTransport()
        let cache = temporaryCache()
        let sessions = try Fixture.decode([ClaudeSession].self, "sessions.json")
        cache.saveState(CachedState(sandboxes: [], sessions: sessions, user: nil))
        let account = Account(credentials: Credentials(server: server, token: "ent_x", login: ""), transport: transport, cache: cache)
        await account.restoreCache()
        #expect(account.sessions == sessions)
        cache.clear()
    }

    @Test func startsAndStopsSandboxesOptimistically() async throws {
        let transport = MockTransport()
        transport.on("GET", "/api/v1/sandboxes", json: #"[{"id":"sb2","name":"beta","state":"stopped"}]"#)
        transport.on("GET", "/api/v1/sessions", json: "[]")
        transport.on("POST", "/api/v1/sandboxes/sb2/start", status: 409, json: #"{"error":"not enough capacity"}"#)
        let account = account(transport)
        await account.reload()
        await #expect(throws: APIError(status: 409, message: "not enough capacity")) {
            try await account.start(account.sandbox("sb2")!)
        }
        #expect(account.sandbox("sb2")?.state == .stopped)
    }

    @Test func followsASessionLiveAndMergesReconnects() async throws {
        let transport = MockTransport()
        let key = SessionKey(sandboxId: "sb1", sessionId: "s1")
        let path = "/api/v1/sandboxes/sb1/sessions/s1/events"
        transport.onStream(path, chunks: [String(decoding: try Fixture.data("session-events.txt"), as: UTF8.self)])
        transport.onStream(path, chunks: [
            "data: {\"id\":\"u2:0\",\"time\":\"2026-12-14T05:01:00Z\",\"kind\":\"user\",\"text\":\"Thanks\"}\n\n",
            "event: ready\ndata: {}\n\ndata: {\"id\":\"a3:0\",\"time\":\"2026-12-14T05:01:05Z\",\"kind\":\"assistant\",\"text\":\"Welcome\"}\n\n"
        ])
        transport.on("GET", "/api/v1/sandboxes/sb1/sessions/s1/messages", json: "[]")
        transport.on("GET", "/api/v1/sandboxes/sb1/sessions", json: #"[{"id":"s1","sandboxId":"sb1","sandboxName":"alpha","running":true}]"#)
        let account = account(transport)
        account.upsert(Sandbox(id: "sb1", name: "alpha", state: .running))
        let model = SessionModel(key: key, account: account)
        model.start()
        await until { model.items.count == 5 }
        #expect(model.items.map(\.id) == ["u1:0", "a1:0", "t1:0", "a2:0", "u2:0"])
        #expect(model.items[2].tools.map(\.status) == [.done, .error])
        #expect(model.log.earlierAvailable)
        await until { model.items.last?.id == "a3:0" }
        #expect(model.items.map(\.id) == ["u1:0", "a1:0", "t1:0", "a2:0", "u2:0", "a3:0"])
        let tails = transport.requests.compactMap { $0.url?.query }.filter { $0.hasPrefix("tail=") }
        #expect(tails.first == "tail=300")
        #expect(tails.dropFirst().first == "tail=120")
        model.stop()
    }

    @Test func sendsMessagesWithIdempotencyAndRetries() async throws {
        let transport = MockTransport()
        let key = SessionKey(sandboxId: "sb1", sessionId: "s1")
        transport.on("POST", "/api/v1/sandboxes/sb1/sessions/s1/messages", status: 502, json: #"{"error":"sandbox unreachable"}"#)
        transport.on("POST", "/api/v1/sandboxes/sb1/sessions/s1/messages", status: 201, json: #"{"message":{"id":"m1","claudeId":"s1","sandboxId":"sb1","text":"hello","status":"pending","mode":"queue","seq":1}}"#)
        transport.on("GET", "/api/v1/sandboxes/sb1/sessions", json: "[]")
        let account = account(transport)
        let model = SessionModel(key: key, account: account)
        model.send("  hello  ")
        await until { model.outgoing.first?.state != .sending }
        #expect(model.outgoing.first?.state == .failed("sandbox unreachable"))
        model.retry(model.outgoing[0].id)
        await until { model.outgoing.first?.state == .queued }
        #expect(model.outgoing.first?.messageId == "m1")
        let bodies = transport.requests("POST", "/api/v1/sandboxes/sb1/sessions/s1/messages").compactMap(\.httpBody).compactMap { try? JSONSerialization.jsonObject(with: $0) as? [String: Any] }
        #expect(bodies.count == 2)
        #expect(bodies[0]["idempotencyKey"] as? String == bodies[1]["idempotencyKey"] as? String)
        #expect(bodies[0]["text"] as? String == "hello")
        transport.on("POST", "/api/v1/sandboxes/sb1/sessions/s1/messages/m1/now", json: #"{"message":{"id":"m1","status":"delivering","mode":"interrupt"}}"#)
        await model.sendOutgoingNow(model.outgoing[0].id)
        #expect(transport.requests("POST", "/api/v1/sandboxes/sb1/sessions/s1/messages/m1/now").count == 1)
        #expect(model.outgoing.first?.mode == .interrupt)
        model.handle(.live([event("u9:0", .user, text: "hello")]))
        #expect(model.outgoing.isEmpty)
    }

    @Test func keepsTheNewerCopyTheLiveStreamBroughtBeforeTheSendReplied() async throws {
        let transport = MockTransport()
        let key = SessionKey(sandboxId: "sb1", sessionId: "s1")
        transport.on("POST", "/api/v1/sandboxes/sb1/sessions/s1/messages", status: 201, json: #"{"message":{"id":"m1","claudeId":"s1","sandboxId":"sb1","text":"hello","status":"pending","mode":"queue","seq":1}}"#)
        transport.on("GET", "/api/v1/sandboxes/sb1/sessions", json: "[]")
        let account = account(transport)
        account.record(Message(id: "m1", sandboxId: "sb1", claudeId: "s1", text: "hello", status: .delivered))
        let model = SessionModel(key: key, account: account)
        model.send("hello")
        await until { model.outgoing.isEmpty }
        #expect(account.messages["m1"]?.status == .delivered)
        #expect(model.upNext.isEmpty)
    }

    @Test func removesAMessageRemovedWhileItWasStillBeingSavedOnceTheSaveLands() async throws {
        let transport = MockTransport()
        let key = SessionKey(sandboxId: "sb1", sessionId: "s1")
        transport.on("POST", "/api/v1/sandboxes/sb1/sessions/s1/messages", status: 201, json: #"{"message":{"id":"m1","claudeId":"s1","sandboxId":"sb1","text":"oops","status":"pending","mode":"queue","seq":1}}"#)
        transport.on("DELETE", "/api/v1/sandboxes/sb1/sessions/s1/messages/m1", json: "{}")
        transport.on("GET", "/api/v1/sandboxes/sb1/sessions", json: "[]")
        let model = SessionModel(key: key, account: account(transport))
        model.send("oops")
        model.edit(model.outgoing[0].id)
        #expect(model.outgoing.isEmpty)
        #expect(model.recalled?.text == "oops")
        await until { !transport.requests("DELETE", "/api/v1/sandboxes/sb1/sessions/s1/messages/m1").isEmpty }
        #expect(transport.requests("DELETE", "/api/v1/sandboxes/sb1/sessions/s1/messages/m1").count == 1)
        #expect(model.outgoing.isEmpty)
        #expect(model.upNext.isEmpty)
    }

    @Test func keepsANotSentMessageAfterTheSessionScreenIsOpenedAgain() async throws {
        let transport = MockTransport()
        let key = SessionKey(sandboxId: "sb1", sessionId: "s1")
        transport.on("POST", "/api/v1/sandboxes/sb1/sessions/s1/messages", status: 502, json: #"{"error":"sandbox unreachable"}"#)
        transport.on("GET", "/api/v1/sandboxes/sb1/sessions", json: "[]")
        let account = account(transport)
        let first = SessionModel(key: key, account: account)
        first.send("keep me")
        await until { first.outgoing.first?.state != .sending }
        let reopened = SessionModel(key: key, account: account)
        #expect(reopened.outgoing.map(\.text) == ["keep me"])
        #expect(reopened.outgoing.first?.state == .failed("sandbox unreachable"))
        #expect(SessionModel(key: SessionKey(sandboxId: "sb1", sessionId: "s2"), account: account).outgoing.isEmpty)
        reopened.discard(reopened.outgoing[0].id)
        #expect(SessionModel(key: key, account: account).outgoing.isEmpty)
    }

    @Test func putsANotSentMessageBackInTheBoxWithEdit() async throws {
        let transport = MockTransport()
        let key = SessionKey(sandboxId: "sb1", sessionId: "s1")
        transport.on("POST", "/api/v1/sandboxes/sb1/sessions/s1/messages", status: 502, json: #"{"error":"sandbox unreachable"}"#)
        transport.on("GET", "/api/v1/sandboxes/sb1/sessions", json: "[]")
        let model = SessionModel(key: key, account: account(transport))
        model.send("fix the typo")
        await until { model.outgoing.first?.state != .sending }
        model.edit(model.outgoing[0].id)
        #expect(model.outgoing.isEmpty)
        #expect(model.recalled == RecalledText(text: "fix the typo", serial: 1))
    }

    @Test func readsAnEmptyDialogAgainSoonUpToFourTimes() {
        #expect(SessionModel.promptPollDelay(emptyReads: 0) == .milliseconds(1500))
        #expect(SessionModel.promptPollDelay(emptyReads: 1) == .milliseconds(400))
        #expect(SessionModel.promptPollDelay(emptyReads: 4) == .milliseconds(400))
        #expect(SessionModel.promptPollDelay(emptyReads: 5) == .milliseconds(1500))
    }

    @Test func putsAnEditedMessageAfterWhatIsAlreadyTyped() {
        let recalled = RecalledText(text: "fix the typo", serial: 1)
        #expect(recalled.appended(to: "") == "fix the typo")
        #expect(recalled.appended(to: " \n") == "fix the typo")
        #expect(recalled.appended(to: "also this\n") == "also this\n\nfix the typo")
    }

    @Test func retriesAClosedStreamAtLeastEveryFiveSeconds() {
        var backoff = Backoff()
        let delays = (0..<12).map { _ in backoff.next() }
        #expect(delays.allSatisfy { $0 <= .milliseconds(5750) })
        #expect(delays.last! >= .milliseconds(4250))
    }

    @Test func lengthensTheStartOfASessionIdWhenOnlyOneSessionFits() {
        let account = account(MockTransport())
        account.insert(ClaudeSession(id: "1a2b3c4d-aaaa", sandboxId: "sb1", sandboxName: "alpha"))
        account.insert(ClaudeSession(id: "1a2b9999-bbbb", sandboxId: "sb1", sandboxName: "alpha"))
        account.insert(ClaudeSession(id: "77ff0000-cccc", sandboxId: "sb2", sandboxName: "beta"))
        #expect(account.fullSessionId("1a2b3c", inSandbox: "sb1") == "1a2b3c4d-aaaa")
        #expect(account.fullSessionId("1a2b", inSandbox: "sb1") == "1a2b")
        #expect(account.fullSessionId("1a2", inSandbox: "sb1") == "1a2")
        #expect(account.fullSessionId("77ff", inSandbox: "sb1") == "77ff")
        #expect(account.fullSessionId("1a2b9999-bbbb", inSandbox: "sb1") == "1a2b9999-bbbb")
    }

    @Test func answersPromptsWithTheExpectedScreen() async throws {
        let transport = MockTransport()
        let key = SessionKey(sandboxId: "sb1", sessionId: "s1")
        transport.on("GET", "/api/v1/sandboxes/sb1/sessions/s1/prompt", json: #"{"title":"Bash command","question":"Do you want to proceed?","options":[{"label":"Yes","keys":["1"]},{"label":"No","keys":["Escape"]}]}"#)
        transport.on("POST", "/api/v1/sandboxes/sb1/sessions/s1/keys", status: 204, json: "")
        transport.on("GET", "/api/v1/sandboxes/sb1/sessions", json: "[]")
        let account = account(transport)
        account.insert(ClaudeSession(id: "s1", sandboxId: "sb1", sandboxName: "alpha", running: true, waiting: true))
        let model = SessionModel(key: key, account: account)
        await model.loadPrompt()
        #expect(model.shownPrompt?.options.count == 2)
        let ok = await model.choose(model.shownPrompt!.options[0])
        #expect(ok)
        #expect(model.shownPrompt == nil)
        let body = transport.requests("POST", "/api/v1/sandboxes/sb1/sessions/s1/keys").first?.httpBody
        let json = body.flatMap { try? JSONSerialization.jsonObject(with: $0) as? [String: Any] }
        #expect(json?["keys"] as? [String] == ["1"])
        #expect((json?["expect"] as? [String: Any])?["question"] as? String == "Do you want to proceed?")
    }

    @Test func planFeedbackPicksTellClaudeWhatToChangeBeforeTyping() async throws {
        let transport = MockTransport()
        let key = SessionKey(sandboxId: "sb1", sessionId: "s1")
        transport.on("GET", "/api/v1/sandboxes/sb1/sessions/s1/prompt", json: #"{"title":"Ready to code?","question":"Would you like to proceed?","options":[{"key":"1","label":"Yes, and auto-accept edits"},{"key":"2","label":"Yes, and manually approve edits"},{"key":"3","label":"Tell Claude what to change"}]}"#)
        transport.on("POST", "/api/v1/sandboxes/sb1/sessions/s1/keys", status: 204, json: "")
        transport.on("POST", "/api/v1/sandboxes/sb1/sessions/s1/input", status: 204, json: "")
        transport.on("GET", "/api/v1/sandboxes/sb1/sessions", json: "[]")
        let account = account(transport)
        account.insert(ClaudeSession(id: "s1", sandboxId: "sb1", sandboxName: "alpha", running: true, waiting: true))
        let model = SessionModel(key: key, account: account)
        await model.loadPrompt()
        #expect(model.shownPrompt?.typedOption?.label == "Tell Claude what to change")
        #expect(await model.reply(toPrompt: " Name it biggest.py. "))
        let keys = transport.requests("POST", "/api/v1/sandboxes/sb1/sessions/s1/keys").first?.httpBody.flatMap { try? JSONSerialization.jsonObject(with: $0) as? [String: Any] }
        #expect(keys?["keys"] as? [String] == ["3"])
        #expect((keys?["expect"] as? [String: Any])?["title"] as? String == "Ready to code?")
        let input = transport.requests("POST", "/api/v1/sandboxes/sb1/sessions/s1/input").first?.httpBody.flatMap { try? JSONSerialization.jsonObject(with: $0) as? [String: Any] }
        #expect(input?["text"] as? String == "Name it biggest.py.")
        #expect(input?["expect"] == nil)
    }

    @Test func promptReplyWithoutATypedOptionGoesStraightIn() async throws {
        let transport = MockTransport()
        let key = SessionKey(sandboxId: "sb1", sessionId: "s1")
        transport.on("GET", "/api/v1/sandboxes/sb1/sessions/s1/prompt", json: #"{"title":"Sign in","question":"Paste code here","input":true}"#)
        transport.on("POST", "/api/v1/sandboxes/sb1/sessions/s1/input", status: 204, json: "")
        transport.on("GET", "/api/v1/sandboxes/sb1/sessions", json: "[]")
        let account = account(transport)
        account.insert(ClaudeSession(id: "s1", sandboxId: "sb1", sandboxName: "alpha", running: true, waiting: true))
        let model = SessionModel(key: key, account: account)
        await model.loadPrompt()
        #expect(await model.reply(toPrompt: "abc"))
        #expect(transport.requests("POST", "/api/v1/sandboxes/sb1/sessions/s1/keys").isEmpty)
        #expect(transport.requests("POST", "/api/v1/sandboxes/sb1/sessions/s1/input").count == 1)
    }

    @Test func theModelPickerFollowsTheLatestConfirmedSwitch() async throws {
        let transport = MockTransport()
        let key = SessionKey(sandboxId: "sb1", sessionId: "s1")
        transport.on("GET", "/api/v1/sandboxes/sb1/sessions", json: #"[{"id":"s1","sandboxId":"sb1","sandboxName":"alpha","model":"claude-haiku-5-5","running":true}]"#)
        let account = account(transport)
        var session = ClaudeSession(id: "s1", sandboxId: "sb1", sandboxName: "alpha", running: true)
        session.model = "claude-haiku-5-5"
        account.insert(session)
        let model = SessionModel(key: key, account: account)
        #expect(model.shownModel == "claude-haiku-5-5")
        model.handle(.live([event("n1", .notice, text: "Set model to Sonnet 5.5 and saved as your default for new sessions")]))
        #expect(model.shownModel == "claude-sonnet-5-5")
        model.handle(.live([event("n2", .notice, text: "Kept model as Sonnet 5.5"), event("n3", .notice, text: "Set model to Haiku 5.5")]))
        #expect(model.shownModel == "claude-haiku-5-5")
        model.handle(.live([event("n4", .notice, text: "Set model to Opus 5.5")]))
        #expect(model.shownModel == "claude-opus-5-5")
        session.model = "claude-fable-5-2"
        account.insert(session)
        #expect(model.shownModel == "claude-fable-5-2")
    }

    @Test func keepsTheModelUntilClaudesConfirmationIsAnswered() async throws {
        let transport = MockTransport()
        let key = SessionKey(sandboxId: "sb1", sessionId: "s1")
        transport.on("POST", "/api/v1/sandboxes/sb1/sessions/s1/model", json: #"{"model":"claude-fable-5-2","confirm":true}"#)
        transport.on("POST", "/api/v1/sandboxes/sb1/sessions/s1/model", status: 204, json: "")
        transport.on("GET", "/api/v1/sandboxes/sb1/sessions", json: #"[{"id":"s1","sandboxId":"sb1","sandboxName":"alpha","model":"claude-opus-5-5","running":true,"waiting":true}]"#)
        transport.on("GET", "/api/v1/sandboxes/sb1/sessions", json: #"[{"id":"s1","sandboxId":"sb1","sandboxName":"alpha","model":"claude-fable-5-2","running":true}]"#)
        transport.on("GET", "/api/v1/sandboxes/sb1/sessions/s1/prompt", json: #"{"title":"Switch model?","question":"Switch to Fable?","options":[{"label":"Yes","keys":["1"]},{"label":"No","keys":["Escape"]}]}"#)
        let account = account(transport)
        account.upsert(Sandbox(id: "sb1", name: "alpha", state: .running))
        account.insert(ClaudeSession(id: "s1", sandboxId: "sb1", sandboxName: "alpha", running: true))
        let model = SessionModel(key: key, account: account)
        await model.setModel("claude-fable-5-2")
        #expect(model.confirmingModel == "claude-fable-5-2")
        #expect(model.confirmingModelNote?.hasPrefix("Claude asks you to confirm the switch to Fable 5.2") == true)
        #expect(model.session?.model == "claude-opus-5-5")
        #expect(model.shownPrompt?.title == "Switch model?")
        await account.reloadSessions(sandboxId: "sb1")
        model.sessionDidChange()
        #expect(model.confirmingModel == nil)
        await model.setModel("claude-opus-5-5")
        #expect(model.confirmingModel == nil)
        #expect(model.lastFailure == nil)
    }

    @Test func namesAppToolsByTheirAppAndAccount() async throws {
        let transport = MockTransport()
        transport.on("GET", "/api/v1/apps", json: #"{"apps":[{"id":"us-apps-tracker","name":"us-apps-tracker","connections":[{"account":"work","status":"connected"},{"account":"personal"}]},{"id":"linear","name":"Linear","connection":{"status":"connected"}}]}"#)
        let account = account(transport)
        let key = SessionKey(sandboxId: "sb1", sessionId: "s1")
        account.insert(ClaudeSession(id: "s1", sandboxId: "sb1", sandboxName: "alpha", running: true))
        let model = SessionModel(key: key, account: account)
        model.handle(.backlog([event("1", .toolUse, tool: "mcp__apps__usappstracker_work_whoami", input: "{}", toolUseId: "t")], earlier: false))
        for _ in 0..<50 where account.appToolNamesVersion == 0 { try await Task.sleep(for: .milliseconds(20)) }
        #expect(ToolLabel.phrase(tool: "mcp__apps__usappstracker_work_whoami", input: "{}", running: false) == "us-apps-tracker (work) · whoami")
        #expect(ToolLabel.name("mcp__apps__usappstracker_list_tickets") == "us-apps-tracker · list_tickets")
        #expect(ToolLabel.name("mcp__apps__linear_create_issue") == "Linear · create_issue")
        #expect(ToolLabel.name("mcp__apps__sentry_list_issues") == "Sentry · list_issues")
        #expect(ToolLabel.phrase(tool: "mcp__apps__connect_app", input: #"{"app":"linear"}"#, running: true) == "Waiting for you to connect linear")
        #expect(transport.requests("GET", "/api/v1/apps").count == 1)
    }

    @Test func matchesSignInRequestsToTheToolCall() async throws {
        let transport = MockTransport()
        let key = SessionKey(sandboxId: "sb1", sessionId: "s1")
        transport.on("POST", "/api/v1/sandboxes/sb1/login-requests/lr1/answer", json: #"{"id":"lr1","sandboxId":"sb1","site":"example.com","state":"declined","toolUseId":"t"}"#)
        let account = account(transport)
        account.insert(ClaudeSession(id: "s1", sandboxId: "sb1", sandboxName: "alpha", running: true, working: true))
        account.record(SiteLoginRequest(id: "lr0", sandboxId: "sb1", site: "other.com", state: .asking, toolUseId: "old"))
        account.record(SiteLoginRequest(id: "lr1", sandboxId: "sb1", site: "https://www.example.com/login", state: .asking, toolUseId: "t"))
        let model = SessionModel(key: key, account: account)
        model.handle(.backlog([event("1", .user, text: "book"), event("2", .toolUse, tool: "mcp__ent__request_login", input: #"{"site":"example.com"}"#, toolUseId: "t")], earlier: false))
        #expect(model.loginRequest?.id == "lr1")
        #expect(model.loginRequest?.siteName == "example.com")
        let ok = await model.answer(model.loginRequest!, .decline)
        #expect(ok)
        #expect(model.loginRequest == nil)
    }

    @Test func deletingASessionThatIsAlreadyGoneIsDone() async throws {
        let transport = MockTransport()
        transport.on("DELETE", "/api/v1/sandboxes/sb1/sessions/s1", status: 404, json: #"{"error":"session not found"}"#)
        transport.on("DELETE", "/api/v1/sandboxes/sb1/sessions/s2", status: 403, json: #"{"error":"no"}"#)
        let account = account(transport)
        account.insert(ClaudeSession(id: "s1", sandboxId: "sb1", sandboxName: "alpha"))
        try await account.delete(account.session(SessionKey(sandboxId: "sb1", sessionId: "s1"))!)
        #expect(account.session(SessionKey(sandboxId: "sb1", sessionId: "s1")) == nil)
        await #expect(throws: APIError.self) { try await account.client.deleteSession(SessionKey(sandboxId: "sb1", sessionId: "s2")) }
    }

    @Test func dropsClaudeIsWorkingOnceTheTranscriptSaysTheTurnEnded() async throws {
        let transport = MockTransport()
        let account = account(transport)
        account.insert(ClaudeSession(id: "s1", sandboxId: "sb1", sandboxName: "alpha", running: true, working: true))
        let model = SessionModel(key: SessionKey(sandboxId: "sb1", sessionId: "s1"), account: account)
        #expect(model.turnShown)
        model.handle(.backlog([event("1", .user, text: "hi", at: 10), event("2", .assistant, text: "Done.", at: 12)], earlier: false))
        #expect(model.turnShown)
        model.handle(.live([event("3", .turnEnd, at: 13)]))
        #expect(model.working)
        #expect(!model.turnShown)
        #expect(model.items.map(\.id) == ["1", "2"])
        var command = event("4", .user, text: "/model", at: 14)
        command.command = true
        model.handle(.live([command]))
        #expect(!model.turnShown)
        model.handle(.live([event("5", .turnEnd, at: 11)]))
        model.handle(.live([event("6", .user, text: "again", at: 15)]))
        model.handle(.live([event("7", .turnEnd, at: 14.5)]))
        #expect(model.turnShown)
    }

    @Test func notesWhenTheNetworkComesBack() {
        var edge = NetworkEdge()
        let returns = [true, false, false, true, true].map { edge.update(online: $0) }
        #expect(returns == [false, false, false, true, false])
    }

    @Test func reconnectsTheLiveFeedAtOnceWhenTheNetworkComesBack() async throws {
        let transport = MockTransport()
        let account = account(transport)
        let feeds = { transport.requests("GET", "/api/v1/events").count }
        account.activate()
        await until { feeds() >= 3 }
        #expect(account.connection != .live)
        let before = feeds()
        account.networkReturned()
        #expect(account.networkReturns == 1)
        await until({ feeds() > before }, timeout: .milliseconds(1200))
        #expect(feeds() == before + 1)
        account.close()
    }

    @Test func reconnectsARetryingSessionAtOnceWhenTheNetworkComesBack() async throws {
        let transport = MockTransport()
        let path = "/api/v1/sandboxes/sb1/sessions/s1/events"
        for _ in 0..<3 { transport.onStream(path, chunks: ["event: error\ndata: {\"error\":\"sandbox unreachable\"}\n\n"]) }
        transport.onStream(path, chunks: ["event: ready\ndata: {}\n\n"])
        transport.on("GET", "/api/v1/sandboxes/sb1/sessions/s1/messages", json: "[]")
        let account = account(transport)
        account.upsert(Sandbox(id: "sb1", name: "alpha", state: .running))
        account.insert(ClaudeSession(id: "s1", sandboxId: "sb1", sandboxName: "alpha", running: true))
        let model = SessionModel(key: SessionKey(sandboxId: "sb1", sessionId: "s1"), account: account)
        let feeds = { transport.requests("GET", path).count }
        model.start()
        await until { feeds() == 3 && model.feed == .retrying("sandbox unreachable") }
        #expect(model.feed == .retrying("sandbox unreachable"))
        #expect(!model.backlogLoaded)
        model.networkReturned()
        await until({ model.backlogLoaded }, timeout: .milliseconds(1200))
        #expect(model.backlogLoaded)
        #expect(feeds() == 4)
        model.stop()
    }

    @Test func keepsInterruptWhileASentMessageIsHandedOver() async throws {
        let transport = MockTransport()
        transport.on("POST", "/api/v1/sandboxes/sb1/sessions/s1/messages", status: 201, json: #"{"message":{"id":"m1","claudeId":"s1","sandboxId":"sb1","text":"next","status":"pending","mode":"interrupt","seq":1}}"#)
        let account = account(transport)
        account.insert(ClaudeSession(id: "s1", sandboxId: "sb1", sandboxName: "alpha", running: true, working: false))
        let model = SessionModel(key: SessionKey(sandboxId: "sb1", sessionId: "s1"), account: account)
        model.handle(.backlog([event("1", .user, text: "hi", at: 10), event("2", .turnEnd, at: 11)], earlier: false))
        #expect(!model.turnShown)
        model.send("next", mode: .interrupt)
        #expect(model.turnShown)
        await until { model.outgoing.first?.state != .sending }
        #expect(model.turnShown)
        model.handle(.live([event("3", .user, text: "next", at: 12)]))
        #expect(model.outgoing.isEmpty)
        #expect(model.turnShown)
        model.handle(.live([event("4", .turnEnd, at: 13)]))
        #expect(!model.turnShown)
    }

    @Test func showsAndDeclinesAppConnectRequests() async throws {
        let transport = MockTransport()
        let key = SessionKey(sandboxId: "sb1", sessionId: "s1")
        transport.on("GET", "/api/v1/apps/requests", json: #"[{"id":"ar1","sandboxId":"sb1","claudeId":"s1","toolUseId":"t","appId":"linear","appName":"Linear","authKind":"oauth","reason":"File the bug","state":"asking","connectUrl":"https://ent.example.com/api/v1/apps/linear/authorize?request=ar1"},{"id":"ar2","sandboxId":"sb1","claudeId":"s9","appName":"Notion","state":"asking","connectUrl":"https://x"},{"id":"ar3","kind":"pay","sandboxId":"sb2","appName":"Shop","state":"asking","connectUrl":"https://shop"}]"#)
        transport.on("POST", "/api/v1/apps/requests/ar1/decline", json: #"{"id":"ar1","sandboxId":"sb1","claudeId":"s1","toolUseId":"t","appName":"Linear","state":"declined","connectUrl":""}"#)
        let account = account(transport)
        account.insert(ClaudeSession(id: "s1", sandboxId: "sb1", sandboxName: "alpha", running: true, working: true))
        let model = SessionModel(key: key, account: account)
        model.handle(.backlog([event("1", .user, text: "file it"), event("2", .toolUse, tool: "mcp__apps__connect_app", input: #"{"app":"linear"}"#, toolUseId: "t")], earlier: false))
        #expect(model.pendingAppEvent?.toolUseId == "t")
        #expect(ToolLabel.phrase(tool: "mcp__apps__connect_app", input: #"{"app":"linear"}"#, running: true) == "Waiting for you to connect linear")
        #expect(model.appRequest == nil)
        await model.loadAppRequests()
        #expect(model.appRequest?.id == "ar1")
        #expect(model.items.flatMap(\.tools).first { $0.toolUseId == "t" }?.phrase == "Waiting for you to connect linear")
        #expect(model.appRequest?.actionTitle == "Connect Linear")
        #expect(model.appRequest?.url?.host == "ent.example.com")
        #expect(await model.decline(model.appRequest!) == nil)
        #expect(model.appRequest == nil)
        #expect(account.appRequests["ar1"]?.settledText == "You declined to connect Linear")
        #expect(model.items.flatMap(\.tools).first { $0.toolUseId == "t" }?.phrase == "You declined to connect Linear")
        #expect(account.appRequests["ar3"]?.isPayment == true)
        let pushed = try JSON.decoder().decode(ServerEvent.self, from: Data(#"{"type":"app_request","appRequest":{"id":"ar4","sandboxId":"sb1","claudeId":"s1","appName":"GitHub","state":"asking","connectUrl":"https://g"}}"#.utf8))
        account.handle(pushed)
        #expect(model.appRequest?.id == "ar4")
    }

    @Test func notesASettledPaymentUnderTheStepThatAskedForIt() async throws {
        let transport = MockTransport()
        let key = SessionKey(sandboxId: "sb1", sessionId: "s1")
        transport.on("GET", "/api/v1/apps/requests", json: #"[{"id":"ar9","kind":"pay","sandboxId":"sb1","claudeId":"s1","toolUseId":"buy","appName":"Reports","state":"paid","connectUrl":"https://pay","updatedAt":"2026-12-24T03:00:00Z"}]"#)
        let account = account(transport)
        account.insert(ClaudeSession(id: "s1", sandboxId: "sb1", sandboxName: "alpha", running: true, working: false))
        let model = SessionModel(key: key, account: account)
        model.handle(.backlog([event("1", .user, text: "buy it"), event("2", .toolUse, tool: "mcp__apps__reports_buy", input: "{}", toolUseId: "buy"), event("3", .assistant, text: "done")], earlier: false))
        #expect(!model.items.contains { $0.id == "pay-ar9" })
        await model.loadAppRequests()
        let ids = model.items.map(\.id)
        let notice = try #require(model.items.first { $0.id == "pay-ar9" })
        #expect(notice.content == .notice(text: "You paid Reports; Claude runs the step again"))
        #expect(ids.firstIndex(of: "pay-ar9") == ids.firstIndex(of: "3").map { $0 - 1 })
    }

    @Test func showsASubagentsConnectRequestWithNoToolCallInTheTranscript() async throws {
        let transport = MockTransport()
        let key = SessionKey(sandboxId: "sb1", sessionId: "s1")
        transport.on("GET", "/api/v1/apps/requests", json: #"[{"id":"ar7","sandboxId":"sb1","claudeId":"s1","toolUseId":"sub-tool","appName":"Linear","authKind":"oauth","state":"asking","connectUrl":"https://ent.example.com/c","createdAt":"2026-12-18T03:00:00Z"}]"#)
        let account = account(transport)
        account.insert(ClaudeSession(id: "s1", sandboxId: "sb1", sandboxName: "alpha", running: true, working: true))
        let model = SessionModel(key: key, account: account)
        model.handle(.backlog([event("1", .user, text: "file it"), event("2", .toolUse, tool: "Agent", input: #"{"prompt":"file the bug"}"#, toolUseId: "agent")], earlier: false))
        #expect(model.pendingAppEvent == nil)
        await model.loadAppRequests()
        #expect(model.appRequest?.id == "ar7")
        let created = try #require(model.appRequest?.createdAt)
        #expect(model.appRequest?.hint(at: created.addingTimeInterval(60)).contains("continues on its own") == true)
        #expect(model.appRequest?.hint(at: created.addingTimeInterval(11 * 60)).contains("stopped waiting") == true)
    }

    @Test func showsSavesAndDeclinesSecretRequests() async throws {
        let transport = MockTransport()
        let key = SessionKey(sandboxId: "sb1", sessionId: "s1")
        transport.on("GET", "/api/v1/secret-requests", json: #"[{"id":"sr1","sandboxId":"sb1","claudeId":"s1","toolUseId":"t","name":"OPENAI_API_KEY","reason":"To call the API","state":"asking","updatedAt":"2026-12-16T01:00:00Z"},{"id":"sr2","sandboxId":"sb1","claudeId":"s9","name":"OTHER","state":"asking"}]"#)
        transport.on("POST", "/api/v1/secret-requests/sr1", json: #"{"id":"sr1","sandboxId":"sb1","claudeId":"s1","toolUseId":"t","name":"OPENAI_API_KEY","savedName":"OPENAI_KEY","state":"saved","updatedAt":"2026-12-16T01:01:00Z"}"#)
        transport.on("POST", "/api/v1/secret-requests/sr3/decline", status: 502, json: #"{"error":"sandbox unreachable"}"#)
        transport.on("POST", "/api/v1/secret-requests/sr3/decline", json: #"{"id":"sr3","sandboxId":"sb1","claudeId":"s1","name":"STRIPE_KEY","state":"declined","updatedAt":"2026-12-16T01:03:00Z"}"#)
        let account = account(transport)
        var waiting = ClaudeSession(id: "s1", sandboxId: "sb1", sandboxName: "alpha", running: true, working: true)
        waiting.secret = "OPENAI_API_KEY"
        account.insert(waiting)
        #expect(account.session(key)?.activity == .needsYou)
        #expect(account.session(key)?.preview == "Paste OPENAI_API_KEY")
        let model = SessionModel(key: key, account: account)
        model.handle(.backlog([event("1", .user, text: "use openai"), event("2", .toolUse, tool: "mcp__ent__request_secret", input: #"{"name":"OPENAI_API_KEY","reason":"To call the API"}"#, toolUseId: "t")], earlier: false))
        #expect(model.pendingSecretEvent?.toolUseId == "t")
        #expect(ToolLabel.phrase(tool: "mcp__ent__request_secret", input: #"{"name":"OPENAI_API_KEY"}"#, running: true) == "Waiting for you to paste OPENAI_API_KEY")
        #expect(model.secretRequest == nil)
        await model.loadSecretRequests()
        let request = try #require(model.secretRequest)
        #expect(request.id == "sr1")
        #expect(await model.saveSecret(request, name: "1BAD", value: "x") == "Use letters, digits and _, not starting with a digit.")
        #expect(await model.saveSecret(request, name: "OPENAI_KEY", value: "  ") == "Paste a value first.")
        #expect(transport.requests("POST", "/api/v1/secret-requests/sr1").isEmpty)
        #expect(await model.saveSecret(request, name: " OPENAI_KEY ", value: "sk-test") == nil)
        let body = try JSONSerialization.jsonObject(with: transport.requests("POST", "/api/v1/secret-requests/sr1").first?.httpBody ?? Data()) as? [String: String]
        #expect(body == ["name": "OPENAI_KEY", "value": "sk-test"])
        #expect(model.secretRequest == nil)
        #expect(account.secretRequests["sr1"]?.savedName == "OPENAI_KEY")
        let stale = try JSON.decoder().decode(ServerEvent.self, from: Data(#"{"type":"secret_request","secretRequest":{"id":"sr1","sandboxId":"sb1","claudeId":"s1","name":"OPENAI_API_KEY","state":"asking","updatedAt":"2026-12-16T01:00:30Z"}}"#.utf8))
        account.handle(stale)
        #expect(model.secretRequest == nil)
        let pushed = try JSON.decoder().decode(ServerEvent.self, from: Data(#"{"type":"secret_request","secretRequest":{"id":"sr3","sandboxId":"sb1","claudeId":"s1","name":"STRIPE_KEY","state":"asking","updatedAt":"2026-12-16T01:02:00Z"}}"#.utf8))
        account.handle(pushed)
        #expect(model.secretRequest?.id == "sr3")
        #expect(await model.declineSecret(model.secretRequest!) == "sandbox unreachable")
        #expect(model.secretRequest?.id == "sr3")
        #expect(await model.declineSecret(model.secretRequest!) == nil)
        #expect(model.secretRequest == nil)
        #expect(model.lastFailure == nil)
    }

    @Test func uploadsPhotosAndAddsTheirPathsToTheMessage() async throws {
        let transport = MockTransport()
        transport.on("POST", "/api/v1/sandboxes/sb1/uploads", json: #"{"path":"/home/user/uploads/20261215-020000-abc/photo.jpg"}"#)
        transport.on("POST", "/api/v1/sandboxes/sb1/uploads", status: 413, json: #"{"error":"files can be at most 25 MB"}"#)
        transport.on("POST", "/api/v1/sandboxes/sb1/uploads", json: #"{"path":"/home/user/uploads/20261215-020001-def/big.jpg"}"#)
        let tray = AttachmentTray(client: account(transport).client, sandboxId: "sb1")
        await tray.add(name: "photo.jpg", data: Data([1, 2, 3]), contentType: "image/jpeg")
        await tray.add(name: "big.jpg", data: Data([4]), contentType: "image/jpeg")
        #expect(tray.paths == ["/home/user/uploads/20261215-020000-abc/photo.jpg"])
        #expect(tray.items.last?.state == .failed("Upload failed: files can be at most 25 MB"))
        await tray.retry(tray.items.last!.id)
        #expect(tray.paths.count == 2)
        #expect(tray.message(" Look at these ") == "Look at these\n\n/home/user/uploads/20261215-020000-abc/photo.jpg\n/home/user/uploads/20261215-020001-def/big.jpg")
        let sent = transport.requests("POST", "/api/v1/sandboxes/sb1/uploads").first
        #expect(sent?.url?.query == "name=photo.jpg")
        #expect(sent?.value(forHTTPHeaderField: "Content-Type") == "image/jpeg")
        #expect(sent?.httpBody == Data([1, 2, 3]))
        tray.remove(tray.items.first!.id)
        #expect(tray.paths == ["/home/user/uploads/20261215-020001-def/big.jpg"])
        #expect(AttachmentTray.message("", paths: ["/a"]) == "/a")
        #expect(AttachmentTray.photoName(index: 1, now: Date(timeIntervalSince1970: 0)) == "photo-19700101-000000-2.jpg")
    }

    @Test func followsAStartingSandboxWhileTheLiveFeedIsDown() async throws {
        let transport = MockTransport()
        transport.on("POST", "/api/v1/sandboxes/sb1/start", json: #"{"id":"sb1","name":"alpha","state":"starting"}"#)
        transport.on("GET", "/api/v1/sandboxes/sb1", json: #"{"id":"sb1","name":"alpha","state":"running"}"#)
        let account = account(transport)
        account.upsert(Sandbox(id: "sb1", name: "alpha", state: .stopped))
        try await account.start(account.sandbox("sb1")!)
        #expect(account.sandbox("sb1")?.state == .starting)
        await until({ account.sandbox("sb1")?.state == .running }, timeout: .seconds(10))
        #expect(account.sandbox("sb1")?.state == .running)
    }

    @Test func signsOutAndRevokesTheToken() async throws {
        let transport = MockTransport()
        transport.on("GET", "/api/v1/tokens", json: #"[{"id":"tk1","name":"ent for iPhone","prefix":"ent_123456"},{"id":"tk2","name":"cli","prefix":"ent_999999"}]"#)
        transport.on("DELETE", "/api/v1/tokens/tk1", status: 204, json: "")
        let store = MemoryCredentialStore(Credentials(server: server, token: "ent_1234567890", login: "octo"))
        let app = AppModel(store: store, transport: transport, deviceName: "x") { _ in temporaryCache() }
        #expect(app.account != nil)
        await app.signOut()
        #expect(app.account == nil)
        #expect(app.signIn?.serverText == "https://ent.example.com")
        #expect(store.load() == nil)
        #expect(transport.requests("DELETE", "/api/v1/tokens/tk1").count == 1)
        #expect(transport.requests("DELETE", "/api/v1/tokens/tk2").isEmpty)
    }
}
