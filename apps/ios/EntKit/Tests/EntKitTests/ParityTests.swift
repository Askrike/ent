import Foundation
import Testing
@testable import EntKit
#if canImport(FoundationNetworking)
import FoundationNetworking
#endif

@MainActor
@Suite struct RunStartTests {
    @Test func saysARunThatFailsWhileStartingCouldNotRun() async throws {
        let account = Account(credentials: DemoTransport.credentials, transport: DemoTransport(), cache: temporaryCache())
        await account.reload()
        account.startingRuns["run-1"] = StartingRun(routine: "Nightly", at: Date())
        account.apply(RoutineRun(id: "run-1", routineId: "rt-deps", status: .starting))
        #expect(account.runStartFailure == nil)
        var failed = RoutineRun(id: "run-1", routineId: "rt-deps", status: .failed)
        failed.reason = "not enough room for the fork"
        account.apply(failed)
        #expect(account.runStartFailure?.message == "Couldn’t run Nightly. Not enough room for the fork")
        #expect(account.startingRuns.isEmpty)
    }

    @Test func staysQuietForARetryOrAnOldRun() async throws {
        let account = Account(credentials: DemoTransport.credentials, transport: DemoTransport(), cache: temporaryCache())
        await account.reload()
        account.startingRuns["run-1"] = StartingRun(routine: "Nightly", at: Date())
        var retrying = RoutineRun(id: "run-1", routineId: "rt-deps", status: .failed)
        retrying.retryAt = Date().addingTimeInterval(60)
        account.apply(retrying)
        account.startingRuns["run-2"] = StartingRun(routine: "Nightly", at: Date().addingTimeInterval(-31))
        account.apply(RoutineRun(id: "run-2", routineId: "rt-deps", status: .failed))
        #expect(account.runStartFailure == nil)
        #expect(account.startingRuns.isEmpty)
    }
}

@Suite struct RoutineModelTests {
    @Test func saysARunCouldNotStartWithItsReason() {
        #expect(RunNotStarted(routine: "Nightly", reason: "sandbox web is stopped").localizedDescription == "Couldn’t run Nightly. Sandbox web is stopped")
        #expect(RunNotStarted(routine: "Nightly", reason: "").localizedDescription == "Couldn’t run Nightly.")
    }

    @Test func decodesRoutines() throws {
        let routines = try Fixture.decode([Routine].self, "routines.json")
        #expect(routines.count == 2)
        #expect(routines[0].displayName == "Nightly check")
        #expect(routines[0].whereText == "In alpha")
        #expect(routines[0].lastRun?.verdict == "Passed")
        #expect(routines[0].lastRun?.session?.key == SessionKey(sandboxId: "sb1", sessionId: "s1"))
        #expect(routines[0].triggers.first?.describe == "Every day at 02:00")
        #expect(routines[1].displayName == "Ping me")
        #expect(routines[1].isPaused)
        #expect(routines[1].whereText == "Messages a session in alpha")
    }

    @Test func foldsABurstOfSkippedRunsIntoOneRow() {
        func skipped(_ id: String, _ reason: String = "a run is still going") -> RoutineRun {
            var run = RoutineRun(id: id, routineId: "r", status: .skipped)
            run.reason = reason
            return run
        }
        let runs = [skipped("1"), skipped("2"), skipped("3"), RoutineRun(id: "4", routineId: "r", status: .succeeded), skipped("5"), skipped("6", "paused")]
        let entries = RoutineRun.foldSkipped(runs)
        #expect(entries.map(\.id) == ["1", "4", "5", "6"])
        #expect(entries.map(\.alsoSkipped) == [2, 0, 0, 0])
    }

    @Test func labelsUntitledRemindersByTheirText() {
        var reminder = Routine(id: "r", name: "merge-412-at-1600", prompt: "Merge PR #412 if its checks are green, otherwise tell me which failed.")
        reminder.reminder = true
        #expect(reminder.displayName == "Reminder: Merge PR #412 if its checks are green, otherwise…")
        reminder.prompt = "Reminder: standup in ten minutes"
        #expect(reminder.displayName == "Reminder: standup in ten minutes")
        reminder.prompt = "Reminders are due"
        #expect(reminder.displayName == "Reminder: Reminders are due")
        reminder.title = "Standup"
        #expect(reminder.displayName == "Standup")
        #expect(Routine(id: "r", name: "djulkalendern-daily").displayName == "Djulkalendern daily")
    }

    @Test func startsARunsReasonWithACapital() throws {
        let failed = try JSON.decoder().decode(RoutineRun.self, from: Data(#"{"id":"r1","routineId":"rt1","status":"failed","reason":"sandbox alpha is gone"}"#.utf8))
        #expect(failed.note == "Sandbox alpha is gone")
        let summarized = try JSON.decoder().decode(RoutineRun.self, from: Data(#"{"id":"r2","routineId":"rt1","status":"succeeded","summary":"all green","reason":"x"}"#.utf8))
        #expect(summarized.note == "all green")
        let running = try JSON.decoder().decode(RoutineRun.self, from: Data(#"{"id":"r3","routineId":"rt1","status":"running","stateDetail":"starting alpha"}"#.utf8))
        #expect(running.note == "Starting alpha")
    }

    @Test func buildsSchedules() {
        var draft = RoutineDraft()
        draft.hour = 7
        draft.minute = 30
        #expect(draft.cron == "30 7 * * *")
        draft.repeatRule = .weekdays
        #expect(draft.cron == "30 7 * * 1-5")
        draft.repeatRule = .weekly
        draft.weekday = 1
        #expect(draft.cron == "30 7 * * 0")
        draft.weekday = 7
        #expect(draft.cron == "30 7 * * 6")
        draft.repeatRule = .interval
        #expect(draft.cron == nil)
        #expect(draft.trigger == RoutineDraft.TriggerInput(kind: "interval", every: "4h"))
    }

    @Test func validatesDrafts() {
        var draft = RoutineDraft()
        #expect(draft.problem == "Write what Claude should do.")
        draft.prompt = "Check the build"
        #expect(draft.problem == "Pick a sandbox.")
        draft.sandboxId = "sb1"
        #expect(draft.problem == nil)
        draft.target = .template
        #expect(draft.problem == "Pick a template.")
        draft.target = .session
        #expect(draft.problem == "Pick the session to message.")
        draft.session = SessionRef(sandboxId: "sb1", sandboxName: "alpha", claudeId: "s1")
        #expect(draft.problem == nil)
        draft.repeatRule = .once
        draft.onceAt = Date().addingTimeInterval(-60)
        #expect(draft.problem == "That time has already passed. Pick a time in the future.")
    }

    @Test func encodesTheCreateBody() throws {
        var draft = RoutineDraft()
        draft.prompt = "  Check the nightly build. Then report.  "
        draft.sandboxId = "sb1"
        draft.model = "haiku"
        draft.active = false
        let body = try JSONSerialization.jsonObject(with: JSON.encoder().encode(draft.input(timezone: "Europe/Stockholm"))) as? [String: Any]
        #expect(body?["title"] as? String == "Check the nightly build")
        #expect(body?["prompt"] as? String == "Check the nightly build. Then report.")
        #expect(body?["action"] as? String == "start")
        #expect(body?["status"] as? String == "paused")
        #expect((body?["place"] as? [String: Any])?["sandbox"] as? String == "sb1")
        #expect((body?["sessionOpts"] as? [String: Any])?["model"] as? String == "haiku")
        #expect((body?["sessionOpts"] as? [String: Any])?["subagentModel"] == nil)
        #expect((body?["triggers"] as? [[String: Any]])?.first?["cron"] as? String == "0 9 * * *")
        draft.target = .session
        draft.session = SessionRef(sandboxId: "sb1", sandboxName: "alpha", claudeId: "s1")
        let message = try JSONSerialization.jsonObject(with: JSON.encoder().encode(draft.input(timezone: "UTC"))) as? [String: Any]
        #expect(message?["action"] as? String == "message")
        #expect(message?["place"] == nil)
        #expect((message?["session"] as? [String: Any])?["claudeId"] as? String == "s1")
    }

    @Test func titlesFromPrompts() {
        #expect(RoutineDraft.titleFromPrompt("summarize yesterday's failed runs and post them") == "Summarize yesterday's failed runs and")
        #expect(RoutineDraft.titleFromPrompt("Fix it. Then deploy.") == "Fix it")
    }

    @Test func readsStatsAndUsageAsPercentages() throws {
        let stats = try JSON.decoder().decode(SandboxStats.self, from: Data(#"{"memTotalMB":4000,"memUsedMB":1000,"diskTotalGB":30,"diskUsedGB":15,"cpu":0.9}"#.utf8))
        #expect(stats.memoryFraction == 0.25)
        #expect(stats.diskFraction == 0.5)
        #expect(abs((stats.cpuFraction ?? 0) - 0.009) < 0.0001)
        let usage = try JSON.decoder().decode(ClaudeUsage.self, from: Data(#"{"status":"allowed","windows":[{"name":"five_hour","label":"5-hour limit","utilization":42},{"name":"seven_day","label":"Weekly","utilization":-1}]}"#.utf8))
        #expect(usage.windows[0].fraction == 0.42)
        #expect(!usage.windows[1].known)
    }
}

@MainActor
@Suite struct ParityStoreTests {
    let server = URL(string: "https://ent.example.com")!

    func account(_ transport: MockTransport) -> Account {
        Account(credentials: Credentials(server: server, token: "ent_test", login: "octo"), transport: transport, cache: temporaryCache())
    }

    @Test func listsOwnAndSharedSandboxesOnly() async throws {
        let transport = MockTransport()
        transport.on("GET", "/api/v1/me", json: #"{"id":"u1","login":"octo","admin":true}"#)
        transport.on("GET", "/api/v1/sandboxes?scope=mine", json: #"[{"id":"sb1","name":"alpha","state":"running","userId":"u1"}]"#)
        transport.on("GET", "/api/v1/sandboxes?scope=shared", json: #"[{"id":"sb2","name":"beta","state":"running","userId":"u2","owner":"ada","access":"view"}]"#)
        transport.on("GET", "/api/v1/sessions?scope=mine", json: #"[{"id":"s1","sandboxId":"sb1","sandboxName":"alpha"}]"#)
        transport.on("GET", "/api/v1/sandboxes/sb2/sessions", json: #"[{"id":"s2","sandboxId":"sb2","sandboxName":"beta","waiting":true}]"#)
        let account = account(transport)
        await account.reload()
        #expect(account.sandboxes.map(\.id) == ["sb1", "sb2"])
        let shared = try #require(account.sandbox("sb2"))
        #expect(shared.isShared && !shared.canUse)
        #expect(shared.sharedBadge == "ada · can view")
        #expect(shared.sharedTitle == "Shared with you by ada · you can watch it.")
        #expect(account.sandbox("sb1")?.sharedBadge == nil)
        await account.reloadSessions(sandboxId: "sb2")
        #expect(account.sessions.count == 2)
        #expect(account.inboxSessions.map(\.id) == ["s1"])
        await account.reload()
        #expect(account.sessions.contains { $0.id == "s2" })
        account.handle(try JSON.decoder().decode(ServerEvent.self, from: Data(#"{"type":"sandbox","sandbox":{"id":"sb2","name":"beta","state":"stopped","userId":"u2"}}"#.utf8)))
        #expect(account.sandbox("sb2")?.access == "view")
        account.handle(try JSON.decoder().decode(ServerEvent.self, from: Data(#"{"type":"sandbox","sandbox":{"id":"sb9","name":"theirs","state":"running","userId":"u3"}}"#.utf8)))
        #expect(account.sandbox("sb9") == nil)
        account.handle(try JSON.decoder().decode(ServerEvent.self, from: Data(#"{"type":"sandbox.revoked","deleted":"sb2"}"#.utf8)))
        #expect(account.sandbox("sb2") == nil)
        #expect(!account.sessions.contains { $0.sandboxId == "sb2" })
    }

    @Test func leavesASharedSandbox() async throws {
        let transport = MockTransport()
        transport.on("GET", "/api/v1/sandboxes?scope=mine", json: "[]")
        transport.on("GET", "/api/v1/sandboxes?scope=shared", json: #"[{"id":"sb2","name":"beta","state":"running","owner":"ada","access":"use"}]"#)
        transport.on("GET", "/api/v1/sessions", json: "[]")
        transport.on("DELETE", "/api/v1/sandboxes/sb2/membership", status: 204, json: "")
        let account = account(transport)
        await account.reload()
        let shared = try #require(account.sandbox("sb2"))
        #expect(shared.canUse)
        #expect(shared.leaveNote == "You lose access to this sandbox until ada shares it with you again. Nothing in it changes.")
        try await account.leave(shared)
        #expect(account.sandboxes.isEmpty)
        #expect(transport.requests("DELETE", "/api/v1/sandboxes/sb2/membership").count == 1)
    }

    @Test func aBatchLeavesUpNextTogetherWhenItsJoinedBubbleLands() throws {
        let account = account(MockTransport())
        func message(_ json: String) throws -> Message {
            try JSON.decoder().decode(Message.self, from: Data(json.utf8))
        }
        let first = try message(#"{"id":"d3","sandboxId":"sb1","claudeId":"s1","seq":3,"kind":"person","text":"D3","status":"pending","createdAt":"2027-01-15T07:59:50Z"}"#)
        let second = try message(#"{"id":"d4","sandboxId":"sb1","claudeId":"s1","seq":4,"kind":"person","text":"D4","status":"pending","createdAt":"2027-01-15T07:59:51Z"}"#)
        let later = try message(#"{"id":"d5","sandboxId":"sb1","claudeId":"s1","seq":5,"kind":"person","text":"D4","status":"pending","createdAt":"2027-01-15T08:00:30Z"}"#)
        for item in [first, second, later] { account.record(item) }
        let model = SessionModel(key: SessionKey(sandboxId: "sb1", sessionId: "s1"), account: account)
        model.messagesDidChange()
        #expect(model.upNext.count == 3)
        model.handle(.live([event("u", .user, text: "D3\n\nD4", at: 0)]))
        #expect(model.upNext.map(\.id) == ["remote:d5"])
        var delivered = first
        delivered.status = .delivered
        account.record(delivered)
        model.messagesDidChange()
        #expect(model.upNext.map(\.id) == ["remote:d5"])
    }

    @Test func listsUpNextInDeliveryOrderWithTagsAndProblems() throws {
        let account = account(MockTransport())
        func message(_ json: String) throws -> Message {
            try JSON.decoder().decode(Message.self, from: Data(json.utf8))
        }
        let routine = try message(#"{"id":"r","sandboxId":"sb1","claudeId":"s1","seq":1,"kind":"routine","text":"routine","status":"pending"}"#)
        let cli = try message(#"{"id":"a","sandboxId":"sb1","claudeId":"s1","seq":3,"kind":"person","source":"cli","text":"one","status":"pending"}"#)
        let mine = try message(#"{"id":"c","sandboxId":"sb1","claudeId":"s1","seq":5,"kind":"person","text":"two","status":"pending"}"#)
        let urgent = try message(#"{"id":"u","sandboxId":"sb1","claudeId":"s1","seq":9,"kind":"routine","reminder":true,"priority":1,"text":"urgent","status":"pending","stateDetail":"could not start web: Your plan has ended. Open billing: https://ent.example.com/settings/billing"}"#)
        for item in [routine, cli, mine, urgent] { account.record(item) }
        let model = SessionModel(key: SessionKey(sandboxId: "sb1", sessionId: "s1"), account: account)
        model.messagesDidChange()
        let texts = model.upNext.map { item -> String in
            if case .remote(let message) = item { return message.text }
            return ""
        }
        #expect(texts == ["urgent", "one", "two", "routine"])
        #expect(cli.tag == "CLI")
        #expect(mine.tag == nil)
        #expect(routine.tag == "routine")
        #expect(urgent.tag == "reminder")
        let problem = try #require(urgent.deliveryProblem)
        #expect(problem.text == "Could not start web: Your plan has ended.")
        #expect(problem.linkLabel == "Open billing")
        #expect(problem.url?.absoluteString == "https://ent.example.com/settings/billing")
        let room = try message(#"{"id":"x","seq":1,"status":"pending","stateDetail":"There's no room to start web right now. Stop a sandbox you aren't using, or try again in a few minutes."}"#)
        #expect(room.deliveryProblem?.text == "There's no room to start web right now. Stop a sandbox you aren't using, or try again in a few minutes.")
        #expect(room.deliveryProblem?.url == nil)
        let offline = try message(#"{"id":"x","seq":1,"status":"pending","stateDetail":"web can't start right now because the machine it runs on is offline. Try again in a few minutes."}"#)
        #expect(offline.deliveryProblem?.text == "Web can't start right now because the machine it runs on is offline. Try again in a few minutes.")
        #expect(try message(#"{"id":"x","seq":1,"status":"pending","stateDetail":"starting web"}"#).deliveryProblem == nil)
        #expect(try message(#"{"id":"x","seq":1,"status":"delivering","stateDetail":"could not start web: x"}"#).deliveryProblem == nil)
    }

    @Test func tellsApartChoicesThatShareAnActionId() {
        let twenty = PageModel.runningKey(PageAction(id: "plan", label: "Choose", values: ["plan": "20"]), section: 1)
        let hundred = PageModel.runningKey(PageAction(id: "plan", label: "Choose", values: ["plan": "100"]), section: 1)
        #expect(twenty != hundred)
        #expect(twenty == PageModel.runningKey(PageAction(id: "plan", label: "Choose", values: ["plan": "20"]), section: 1))
        #expect(PageModel.runningKey(PageAction(id: "save", label: "Save"), section: 0) != PageModel.runningKey(PageAction(id: "save", label: "Save"), section: 1))
    }

    @Test func loadsRoutinesTemplatesAndSizesWithTheLists() async throws {
        let transport = MockTransport()
        transport.on("GET", "/api/v1/sandboxes", json: "[]")
        transport.on("GET", "/api/v1/sessions", json: "[]")
        transport.on("GET", "/api/v1/routines", json: String(decoding: try Fixture.data("routines.json"), as: UTF8.self))
        transport.on("GET", "/api/v1/templates", json: #"[{"id":"tp1","name":"web-stack","version":2,"state":"ready","size":"small"}]"#)
        transport.on("GET", "/api/v1/sizes", json: #"[{"name":"tiny","cpus":1,"memoryMB":2048,"diskGB":10}]"#)
        let account = account(transport)
        await account.reload()
        #expect(account.routinesLoaded)
        #expect(account.sortedRoutines.map(\.id) == ["rt1", "rt2"])
        #expect(account.templates.map(\.name) == ["web-stack"])
        #expect(account.sizes.map(\.name) == ["tiny"])
    }

    @Test func startsASessionWithTheChosenModels() async throws {
        let transport = MockTransport()
        transport.on("GET", "/api/v1/sandboxes", json: #"[{"id":"sb1","name":"alpha","state":"running"}]"#)
        transport.on("GET", "/api/v1/sessions", json: "[]")
        transport.on("GET", "/api/v1/integrations", json: #"{"sessionModel":{"model":"sonnet","subagentModel":"claude-haiku-5-5"}}"#)
        transport.on("POST", "/api/v1/sandboxes/sb1/sessions", json: #"{"id":"s9","sandboxId":"sb1","sandboxName":"alpha","running":true}"#)
        transport.on("GET", "/api/v1/sandboxes/sb1/sessions", json: "[]")
        let account = account(transport)
        await account.reload()
        let model = NewSessionModel(account: account)
        #expect(model.model == "")
        await model.loadDefaults()
        #expect(model.model == "claude-sonnet-5-5")
        #expect(model.modelChoices.first { $0.value == "claude-sonnet-5-5" }?.label == "Sonnet 5.5 (default)")
        #expect(!model.claudeMissing)
        model.model = "claude-fable-5-2"
        model.prompt = "Plan it"
        #expect(await model.start() != nil)
        #expect(model.prompt == "Plan it")
        #expect(model.starting)
        #expect(!model.canStart)
        let body = try JSONSerialization.jsonObject(with: transport.requests("POST", "/api/v1/sandboxes/sb1/sessions").first?.httpBody ?? Data()) as? [String: Any]
        #expect(body?["model"] as? String == "claude-fable-5-2")
        #expect(body?["subagentModel"] == nil)
    }

    @Test func keepsAModelPickedBeforeTheDefaultsArrive() async throws {
        let transport = MockTransport()
        transport.on("GET", "/api/v1/sandboxes", json: #"[{"id":"sb1","name":"alpha","state":"running"}]"#)
        transport.on("GET", "/api/v1/sessions", json: "[]")
        transport.on("GET", "/api/v1/integrations", json: #"{"sessionModel":{"model":"claude-opus-5-5"}}"#)
        let account = account(transport)
        await account.reload()
        let model = NewSessionModel(account: account)
        model.model = "claude-haiku-5-5"
        await model.loadDefaults()
        #expect(model.model == "claude-haiku-5-5")
        #expect(model.defaultModel == "claude-opus-5-5")
    }

    @Test func opensDashboardPagesSignedIn() async throws {
        let transport = MockTransport()
        transport.on("POST", "/api/v1/auth/login-link", status: 201, json: #"{"url":"https://ent.example.com/auth/link?code=abc","next":"/sandboxes/my%20box?tab=terminal","expiresAt":"2099-01-01T00:00:00Z"}"#)
        let account = account(transport)
        let terminal = account.terminalURL(sandboxName: "my box")
        #expect(await account.signedInURL(terminal).absoluteString == "https://ent.example.com/auth/link?code=abc")
        let body = try JSONSerialization.jsonObject(with: transport.requests("POST", "/api/v1/auth/login-link").first?.httpBody ?? Data()) as? [String: String]
        #expect(body?["next"] == "/sandboxes/my%20box?tab=terminal")
        let elsewhere = URL(string: "https://billing.ent.example.com/portal")!
        #expect(await account.signedInURL(elsewhere) == elsewhere)
        #expect(transport.requests("POST", "/api/v1/auth/login-link").count == 1)
    }

    @Test func opensConnectCardsAndOtherServerLinksSignedIn() async throws {
        let transport = MockTransport()
        transport.on("POST", "/api/v1/auth/login-link", status: 201, json: #"{"url":"https://ent.example.com/auth/link?code=c","next":"/api/v1/apps/linear/authorize?request=r1","expiresAt":"2099-01-01T00:00:00Z"}"#)
        let account = account(transport)
        let connect = try #require(URL(string: "https://ent.example.com/api/v1/apps/linear/authorize?request=r1"))
        #expect(account.isDashboardURL(connect))
        #expect(await account.signedInURL(connect).absoluteString == "https://ent.example.com/auth/link?code=c")
        for other in ["https://box-8080.ent.example.com/", "https://ent.example.com:8443/x", "mailto:team@ent.example.com", "https://linear.app/oauth"] {
            #expect(!account.isDashboardURL(URL(string: other)!), "\(other)")
        }
    }

    @Test func warnsWhenClaudeIsNotSignedInAndLinksItsSettings() async throws {
        let transport = MockTransport()
        transport.on("GET", "/api/v1/sandboxes", json: "[]")
        transport.on("GET", "/api/v1/sessions", json: "[]")
        transport.on("GET", "/api/v1/integrations", json: #"{"claude":{"configured":false},"sessionModel":{"model":"claude-opus-5-5"}}"#)
        transport.on("POST", "/api/v1/auth/login-link", status: 201, json: #"{"url":"https://ent.example.com/auth/link?code=c","next":"/settings#claude"}"#)
        let account = account(transport)
        await account.reload()
        let model = NewSessionModel(account: account)
        await model.loadDefaults()
        #expect(model.claudeMissing)
        #expect(account.claudeSettingsURL.absoluteString == "https://ent.example.com/settings#claude")
        #expect(await account.signedInURL(account.claudeSettingsURL).absoluteString == "https://ent.example.com/auth/link?code=c")
    }

    @Test func fallsBackToThePlainPageOnOlderServers() async throws {
        let older = MockTransport()
        older.on("POST", "/api/v1/auth/login-link", status: 201, json: #"{"url":"https://ent.example.com/auth/link?code=abc","expiresAt":"2099-01-01T00:00:00Z"}"#)
        let settings = account(older).client.dashboardURL("/settings")
        #expect(await account(older).signedInURL(settings) == settings)
        let refusing = MockTransport()
        refusing.on("POST", "/api/v1/auth/login-link", status: 403, json: #"{"error":"only an admin sandbox can sign in to the dashboard"}"#)
        #expect(await account(refusing).signedInURL(settings) == settings)
    }

    @Test func makesASmallSandboxForSomeoneWithNone() async throws {
        let transport = MockTransport()
        transport.on("GET", "/api/v1/sandboxes", json: "[]")
        transport.on("GET", "/api/v1/sessions", json: "[]")
        transport.on("GET", "/api/v1/sizes", json: #"[{"name":"small","cpus":2,"memoryMB":4096,"diskGB":30,"price":"$0.018/h","default":true}]"#)
        transport.on("POST", "/api/v1/sandboxes", status: 201, json: #"{"id":"sb9","name":"brave-otter","state":"creating"}"#)
        transport.on("GET", "/api/v1/sandboxes/sb9", json: #"{"id":"sb9","name":"brave-otter","state":"starting"}"#)
        transport.on("GET", "/api/v1/sandboxes/sb9", json: #"{"id":"sb9","name":"brave-otter","state":"running"}"#)
        transport.on("POST", "/api/v1/sandboxes/sb9/sessions", status: 503, json: #"{"error":"the sandbox agent is not ready"}"#)
        transport.on("POST", "/api/v1/sandboxes/sb9/sessions", json: #"{"id":"s1","sandboxId":"sb9","sandboxName":"brave-otter","running":true}"#)
        transport.on("GET", "/api/v1/sandboxes/sb9/sessions", json: "[]")
        let account = account(transport)
        await account.reload()
        let model = NewSessionModel(account: account)
        model.firstSandboxPollInterval = .milliseconds(5)
        model.agentRetry = .milliseconds(5)
        #expect(model.createsFirstSandbox)
        #expect(model.firstSandboxLabel == "New small sandbox · $0.018/h")
        #expect(!model.canStart)
        model.prompt = "Say hi"
        #expect(model.canStart)
        let session = await model.start()
        #expect(session?.sandboxName == "brave-otter")
        #expect(model.failure == nil)
        #expect(model.progress == nil)
        #expect(model.sandboxId == "sb9")
        let body = try JSONSerialization.jsonObject(with: transport.requests("POST", "/api/v1/sandboxes").first?.httpBody ?? Data()) as? [String: Any]
        #expect(body?["size"] as? String == "small")
        #expect(transport.requests("POST", "/api/v1/sandboxes/sb9/sessions").count == 2)
        #expect(transport.requests("POST", "/api/v1/sandboxes").count == 1)
    }

    @Test func startsAStoppedSandboxBeforeTheSession() async throws {
        let transport = MockTransport()
        transport.on("GET", "/api/v1/sandboxes", json: #"[{"id":"sb1","name":"alpha","state":"stopped"}]"#)
        transport.on("GET", "/api/v1/sessions", json: "[]")
        transport.on("POST", "/api/v1/sandboxes/sb1/start", json: #"{"id":"sb1","name":"alpha","state":"starting"}"#)
        transport.on("GET", "/api/v1/sandboxes/sb1", json: #"{"id":"sb1","name":"alpha","state":"running"}"#)
        transport.on("POST", "/api/v1/sandboxes/sb1/sessions", json: #"{"id":"s1","sandboxId":"sb1","sandboxName":"alpha","running":true}"#)
        transport.on("GET", "/api/v1/sandboxes/sb1/sessions", json: "[]")
        let account = account(transport)
        await account.reload()
        let model = NewSessionModel(account: account)
        model.firstSandboxPollInterval = .milliseconds(5)
        #expect(!model.createsFirstSandbox)
        model.prompt = "Say hi"
        #expect(model.canStart)
        #expect(await model.start() != nil)
        #expect(transport.requests("POST", "/api/v1/sandboxes/sb1/start").count == 1)
        #expect(transport.requests("POST", "/api/v1/sandboxes").isEmpty)
    }

    @Test func keepsTheMessageWhenTheFirstSandboxIsRefused() async throws {
        let transport = MockTransport()
        transport.on("GET", "/api/v1/sandboxes", json: "[]")
        transport.on("GET", "/api/v1/sessions", json: "[]")
        transport.on("POST", "/api/v1/sandboxes", status: 403, json: #"{"error":"Your free credit is used up. Choose a plan to keep going.","code":"start_refused","link":{"label":"Open billing","href":"https://ent.example.com/settings/x/billing/billing"}}"#)
        let account = account(transport)
        await account.reload()
        let model = NewSessionModel(account: account)
        model.prompt = "Say hi"
        #expect(await model.start() == nil)
        #expect(model.prompt == "Say hi")
        #expect(model.failure?.message == "Your free credit is used up. Choose a plan to keep going.")
        #expect(model.failure?.link?.url.flatMap { PageRef.link($0, on: server) }?.page == "billing")
        #expect(model.progress == nil)
        #expect(!model.starting)
    }

    @Test func keepsListsWhenOptionalEndpointsFail() async throws {
        let transport = MockTransport()
        transport.on("GET", "/api/v1/sandboxes", json: "[]")
        transport.on("GET", "/api/v1/sessions", json: "[]")
        let account = account(transport)
        await account.reload()
        #expect(account.loadState == .loaded)
        #expect(!account.routinesLoaded)
        #expect(account.sizes == SandboxSize.defaults)
    }

    @Test func appliesRoutineRunAndTemplateEvents() throws {
        let account = account(MockTransport())
        let decoder = JSON.decoder()
        account.handle(try decoder.decode(ServerEvent.self, from: Data(#"{"type":"routine","routine":{"id":"rt1","name":"a","status":"active"}}"#.utf8)))
        account.handle(try decoder.decode(ServerEvent.self, from: Data(#"{"type":"run","run":{"id":"r1","routineId":"rt1","status":"running","createdAt":"2026-12-14T01:00:00Z"}}"#.utf8)))
        #expect(account.routine("rt1")?.lastRun?.status == .running)
        account.handle(try decoder.decode(ServerEvent.self, from: Data(#"{"type":"run","run":{"id":"r0","routineId":"rt1","status":"failed","createdAt":"2026-12-13T01:00:00Z"}}"#.utf8)))
        #expect(account.routine("rt1")?.lastRun?.id == "r1")
        account.handle(try decoder.decode(ServerEvent.self, from: Data(#"{"type":"routine.deleted","deleted":"rt1"}"#.utf8)))
        #expect(account.routines.isEmpty)
        account.handle(try decoder.decode(ServerEvent.self, from: Data(#"{"type":"template","template":{"id":"tp1","name":"web","state":"saving"}}"#.utf8)))
        #expect(account.templates.first?.state == .saving)
        account.handle(try decoder.decode(ServerEvent.self, from: Data(#"{"type":"template.deleted","deleted":"tp1"}"#.utf8)))
        #expect(account.templates.isEmpty)
    }

    @Test func runsPausesAndDeletesRoutines() async throws {
        let transport = MockTransport()
        transport.on("GET", "/api/v1/sandboxes", json: "[]")
        transport.on("GET", "/api/v1/sessions", json: "[]")
        transport.on("GET", "/api/v1/routines", json: String(decoding: try Fixture.data("routines.json"), as: UTF8.self))
        transport.on("POST", "/api/v1/routines/rt1/run", status: 201, json: #"{"id":"run9","routineId":"rt1","status":"queued","manual":true,"createdAt":"2026-12-14T09:00:00Z"}"#)
        transport.on("PATCH", "/api/v1/routines/rt1", json: #"{"id":"rt1","name":"nightly-check","status":"paused"}"#)
        transport.on("DELETE", "/api/v1/routines/rt2", status: 500, json: #"{"error":"database is locked"}"#)
        let account = account(transport)
        await account.reload()
        try await account.runNow(account.routine("rt1")!)
        #expect(account.routine("rt1")?.lastRun?.id == "run9")
        account.handle(try JSON.decoder().decode(ServerEvent.self, from: Data(#"{"type":"run","run":{"id":"run9","routineId":"rt1","status":"running","manual":true,"createdAt":"2026-12-14T09:00:00Z"}}"#.utf8)))
        try await account.runNow(account.routine("rt1")!)
        #expect(account.routine("rt1")?.lastRun?.status == .running)
        try await account.setPaused(account.routine("rt1")!, true)
        #expect(account.routine("rt1")?.isPaused == true)
        let body = transport.requests("PATCH", "/api/v1/routines/rt1").first?.httpBody.map { String(decoding: $0, as: UTF8.self) }
        #expect(body == #"{"status":"paused"}"#)
        await #expect(throws: APIError(status: 500, message: "database is locked")) {
            try await account.delete(account.routine("rt2")!)
        }
        #expect(account.routine("rt2") != nil)
    }

    @Test func setsASandboxsAutoStopAndDescribesItAsTheDashboardDoes() async throws {
        let transport = MockTransport()
        transport.on("GET", "/api/v1/sandboxes", json: #"[{"id":"sb1","name":"alpha","state":"running","autoStopSeconds":7200,"autoStopFrom":"user","idleSince":"2026-12-24T01:00:00Z"}]"#)
        transport.on("GET", "/api/v1/sessions", json: "[]")
        transport.on("PATCH", "/api/v1/sandboxes/sb1", json: #"{"id":"sb1","name":"alpha","state":"running","autoStop":"never","autoStopSeconds":0,"autoStopFrom":"sandbox","autoStopDefaultSeconds":7200}"#)
        let account = account(transport)
        await account.reload()
        let inherited = try #require(account.sandbox("sb1"))
        #expect(AutoStop.summary(inherited) == "Stops after 2 h idle (your default)")
        #expect(AutoStop.selection(of: inherited) == "default")
        #expect(AutoStop.choices(for: inherited).map(\.label).prefix(3) == ["Default (after 2 h idle)", "Never", "After 30 min idle"])
        #expect(AutoStop.idleNote(inherited, now: ISO8601DateFormatter().date(from: "2026-12-24T02:30:00Z")!) == "Idle for 1 h 30 min")
        #expect(AutoStop.idleNote(inherited, now: ISO8601DateFormatter().date(from: "2026-12-24T01:00:30Z")!) == nil)
        #expect(AutoStop.footer(inherited, now: ISO8601DateFormatter().date(from: "2026-12-24T01:20:00Z")!).hasPrefix("Stops after 2 h idle (your default) · Idle for 20 min. Stops this sandbox cleanly"))
        try await account.setAutoStop(inherited, to: "never")
        let body = transport.requests("PATCH", "/api/v1/sandboxes/sb1").first?.httpBody.flatMap { try? JSONSerialization.jsonObject(with: $0) as? [String: String] }
        #expect(body == ["autoStop": "never"])
        let own = try #require(account.sandbox("sb1"))
        #expect(AutoStop.summary(own) == "Never stops by itself")
        #expect(AutoStop.selection(of: own) == "never")
        #expect(AutoStop.defaultLabel(own) == "Default (after 2 h idle)")
        #expect(AutoStop.idleNote(own) == nil)
        var odd = own
        odd.autoStop = "90m"
        #expect(AutoStop.choices(for: odd).map(\.value) == ["default", "never", "30m", "1h", "90m", "2h", "4h", "8h", "1d", "3d", "7d", "30d"])
        #expect(AutoStop.label("1d") == "After 1 day idle")
        #expect(AutoStop.human(3 * 86400 + 3600) == "3 days 1 h")
        #expect(AutoStop.explanation.contains("no typing in a terminal or input on the desktop"))
    }

    @Test func managesSandboxes() async throws {
        let transport = MockTransport()
        transport.on("GET", "/api/v1/sandboxes", json: #"[{"id":"sb1","name":"alpha","state":"running"}]"#)
        transport.on("GET", "/api/v1/sessions", json: #"[{"id":"s1","sandboxId":"sb1","sandboxName":"alpha","running":true}]"#)
        transport.on("PATCH", "/api/v1/sandboxes/sb1", json: #"{"id":"sb1","name":"beta","state":"running"}"#)
        transport.on("POST", "/api/v1/sandboxes/sb1/restart", status: 202, json: #"{"id":"sb1","name":"beta","state":"starting"}"#)
        transport.on("POST", "/api/v1/sandboxes/sb1/fork", status: 201, json: #"{"id":"sb2","name":"beta-copy","state":"creating"}"#)
        transport.on("POST", "/api/v1/sandboxes", status: 201, json: #"{"id":"sb3","name":"fresh","state":"creating"}"#)
        transport.on("POST", "/api/v1/templates", status: 201, json: #"{"id":"tp1","name":"base","state":"saving"}"#)
        transport.on("DELETE", "/api/v1/sandboxes/sb2", status: 204, json: "")
        let account = account(transport)
        await account.reload()
        try await account.rename(account.sandbox("sb1")!, to: " beta ")
        #expect(account.sandbox("sb1")?.name == "beta")
        #expect(account.sessions.first?.sandboxName == "beta")
        try await account.restart(account.sandbox("sb1")!)
        #expect(account.sandbox("sb1")?.state == .starting)
        let fork = try await account.fork(account.sandbox("sb1")!, name: "")
        #expect(fork.id == "sb2")
        let forkBody = transport.requests("POST", "/api/v1/sandboxes/sb1/fork").first?.httpBody.map { String(decoding: $0, as: UTF8.self) }
        #expect(forkBody == "{}")
        _ = try await account.createSandbox(name: "fresh", size: "small", template: "web-stack")
        let createBody = transport.requests("POST", "/api/v1/sandboxes").first?.httpBody.flatMap { try? JSONSerialization.jsonObject(with: $0) as? [String: String] }
        #expect(createBody == ["name": "fresh", "from": "web-stack"])
        _ = try await account.createSandbox(name: "agent", size: "small", template: nil, clean: true)
        let cleanBody = transport.requests("POST", "/api/v1/sandboxes").last?.httpBody.flatMap { try? JSONSerialization.jsonObject(with: $0) as? [String: Any] }
        #expect(cleanBody?["clean"] as? Bool == true)
        #expect(cleanBody?["size"] as? String == "small")
        _ = try await account.saveTemplate(from: account.sandbox("sb1")!, name: "base")
        #expect(account.templates.first?.state == .saving)
        try await account.delete(account.sandbox("sb2")!)
        #expect(account.sandbox("sb2") == nil)
    }

    @Test func tellsAQuestionFromAPermissionPrompt() throws {
        let ask = try JSON.decoder().decode(SessionPrompt.self, from: Data(#"{"title":"Ask · Which one?","question":"Which one?","options":[{"key":"1","label":"A"}]}"#.utf8))
        #expect(ask.asksQuestion)
        let bash = try JSON.decoder().decode(SessionPrompt.self, from: Data(#"{"title":"Bash command","question":"Do you want to proceed?","options":[{"key":"1","label":"Yes"}]}"#.utf8))
        #expect(!bash.asksQuestion)
    }

    @Test func editsPersonalSettings() async throws {
        let transport = MockTransport()
        transport.on("GET", "/api/v1/integrations/claude/accounts", json: #"[{"id":"a1","label":"Work","kind":"oauth","active":true,"usage":{"status":"allowed","windows":[{"name":"five_hour","label":"5-hour limit","utilization":30}]}},{"id":"a2","account":"me@example.com","kind":"oauth","active":false}]"#)
        transport.on("GET", "/api/v1/env", json: #"[{"key":"ZED","secret":true},{"key":"API_KEY","secret":true},{"key":"PORT","value":"8080","secret":false}]"#)
        transport.on("GET", "/api/v1/integrations", json: #"{"github":{"configured":true,"installed":true,"account":"octo","accounts":["octo"]},"sessionModel":{"model":"opus"},"git":{"name":"Octo","email":"octo@example.com"}}"#)
        transport.on("POST", "/api/v1/integrations/claude/accounts/a2/activate", status: 204, json: "")
        transport.on("PUT", "/api/v1/integrations/session-model", json: #"{"model":"sonnet"}"#)
        transport.on("PUT", "/api/v1/env", status: 204, json: "")
        transport.on("DELETE", "/api/v1/env/ZED", status: 204, json: "")
        transport.on("PUT", "/api/v1/integrations/git", json: "{}")
        let model = SettingsModel(account: account(transport))
        await model.load()
        #expect(model.claudeAccounts.map(\.displayName) == ["Work", "me@example.com"])
        #expect(model.environment.map(\.key) == ["API_KEY", "PORT", "ZED"])
        #expect(model.defaultModel == "claude-opus-5-5")
        #expect(model.gitName == "Octo")
        await model.activate(model.claudeAccounts[1])
        #expect(model.claudeAccounts.map(\.active) == [false, true])
        await model.saveDefaultModel("claude-sonnet-5-5")
        #expect(model.defaultModel == "claude-sonnet-5-5")
        let saved = try JSONSerialization.jsonObject(with: transport.requests("PUT", "/api/v1/integrations/session-model").last?.httpBody ?? Data()) as? [String: Any]
        #expect(saved?["model"] as? String == "claude-sonnet-5-5")
        #expect(saved?["subagentModel"] as? String == "")
        #expect(await model.setVariable(key: "1BAD", value: "x") != nil)
        #expect(await model.setVariable(key: "NEW_ONE", value: "secret") == nil)
        let added = try JSONSerialization.jsonObject(with: transport.requests("PUT", "/api/v1/env").last?.httpBody ?? Data()) as? [String: Any]
        #expect(added?["secret"] as? Bool == true)
        #expect(await model.setVariable(key: "PORT", value: "9090") == nil)
        let replaced = try JSONSerialization.jsonObject(with: transport.requests("PUT", "/api/v1/env").last?.httpBody ?? Data()) as? [String: Any]
        #expect(replaced?["secret"] as? Bool == false)
        #expect((replaced?["vars"] as? [String: String]) == ["PORT": "9090"])
        let before = model.account.settingsChanges
        model.account.handle(try JSON.decoder().decode(ServerEvent.self, from: Data(#"{"type":"settings"}"#.utf8)))
        #expect(model.account.settingsChanges == before + 1)
        await model.deleteVariable(model.environment.first { $0.key == "ZED" }!)
        #expect(!model.environment.contains { $0.key == "ZED" })
        model.gitEmail = "new@example.com"
        #expect(model.gitChanged)
        await model.saveGit()
        #expect(!model.gitChanged)
        #expect(model.error == nil)
    }

    @Test func warnsBeforeTheServerDeletesAStoppedSandbox() throws {
        let sandboxes = try JSON.decoder().decode([Sandbox].self, from: Data(#"[{"id":"a","name":"a","state":"stopped","deleteAt":"2026-12-27T23:30:00Z","deleteWarning":true},{"id":"b","name":"b","state":"stopped","deleteAt":"2027-01-20T00:00:00Z"},{"id":"c","name":"c","state":"running","deleteAt":"2026-12-27T00:00:00Z","deleteWarning":true}]"#.utf8))
        #expect(sandboxes[0].deletionNotice(in: TimeZone(identifier: "UTC")!) == "Deleted on 27 Dec unless started")
        #expect(sandboxes[0].deletionNotice(in: TimeZone(identifier: "Europe/Stockholm")!) == "Deleted on 28 Dec unless started")
        #expect(sandboxes[1].deletionNotice() == nil)
        #expect(sandboxes[2].deletionNotice() == nil)
    }

    @Test func turnsASandboxsToolsOnAndOff() async throws {
        let transport = MockTransport()
        transport.on("GET", "/api/v1/sandboxes", json: #"[{"id":"sb1","name":"alpha","state":"running","tools":{"android":false}}]"#)
        transport.on("GET", "/api/v1/sessions", json: "[]")
        transport.on("PATCH", "/api/v1/sandboxes/sb1", json: #"{"id":"sb1","name":"alpha","state":"running","tools":{"android":false,"browser":false}}"#)
        let account = account(transport)
        await account.reload()
        let sandbox = try #require(account.sandbox("sb1"))
        #expect(SandboxTool.all.map(\.name) == ["Browser", "Chrome DevTools", "Android", "Desktop"])
        #expect(SandboxTool.all.map { $0.isOn(in: sandbox) } == [true, true, false, true])
        try await account.setTool(SandboxTool.all[0], on: false, in: sandbox)
        let body = transport.requests("PATCH", "/api/v1/sandboxes/sb1").first?.httpBody.flatMap { try? JSONSerialization.jsonObject(with: $0) as? [String: [String: Bool]] }
        #expect(body == ["tools": ["browser": false]])
        #expect(SandboxTool.all.map { $0.isOn(in: account.sandbox("sb1")!) } == [false, true, false, true])
    }

    @Test func listsAndDeletesSavedLogins() async throws {
        let transport = MockTransport()
        transport.on("GET", "/api/v1/sandboxes", json: #"[{"id":"sb1","name":"alpha","state":"running"}]"#)
        transport.on("GET", "/api/v1/sessions", json: "[]")
        transport.on("GET", "/api/v1/logins", json: #"[{"id":"l2","site":"https://www.github.com/login","username":"ana","hasTotp":true,"sandboxes":["sb1","sb9"]},{"id":"l1","site":"airtable.com","username":"ana@example.com","via":"google.com","sandboxes":[]},{"id":"l3","site":"bank.example","fields":[{"name":"customer","label":"Customer number","kind":"text"},{"name":"pin","label":"PIN","kind":"secret"}],"filled":["customer","pin"]}]"#)
        transport.on("DELETE", "/api/v1/logins/l2", status: 204, json: "")
        let account = account(transport)
        await account.reload()
        let model = LoginsModel(account: account)
        await model.load()
        #expect(model.logins.map(\.siteName) == ["airtable.com", "bank.example", "github.com"])
        #expect(model.logins.map(\.detail) == ["ana@example.com · via Google", "Customer number · PIN", "ana · 2FA"])
        #expect(model.logins.map(model.usedBy) == ["No sandbox", "No sandbox", "Used by alpha, sb9"])
        let github = model.logins[2]
        #expect(github.deleteQuestion == "Delete the github.com login?")
        #expect(github.deleteNote == "ent forgets the username or email, password and 2fa secret of this login. Sandboxes that are signed in stay signed in until the site signs them out.")
        #expect(model.logins[0].forgetsText == "ent forgets that this site signs in with Google.")
        #expect(model.logins[1].forgetsText == "ent forgets the customer number and pin of this login.")
        await model.delete(github)
        #expect(model.logins.map(\.id) == ["l1", "l3"])
        #expect(model.error == nil)
        #expect(model.dashboardURL.path == "/settings/logins")
    }

    @Test func listsAndDisconnectsConnectedApps() async throws {
        let transport = MockTransport()
        transport.on("GET", "/api/v1/apps", json: #"{"admin":false,"apps":[{"id":"notion","name":"Notion","auth":{"kind":"oauth"},"enabled":true,"ready":true},{"id":"linear","name":"Linear","auth":{"kind":"oauth"},"enabled":true,"ready":true,"connection":{"identity":"ana@example.com","status":"connected","tools":12}},{"id":"gmail","name":"Gmail","auth":{"kind":"oauth"},"enabled":true,"ready":true,"connections":[{"account":"work","status":"needs_reauth","tools":0},{"account":"home","status":"connected","tools":1}]},{"id":"docs","name":"Docs","auth":{"kind":"none"},"enabled":true,"ready":true,"connection":{"status":"connected","tools":3}},{"id":"old","name":"Old","auth":{"kind":"oauth"},"enabled":false,"connection":{"status":"connected"}}]}"#)
        transport.on("DELETE", "/api/v1/apps/gmail/connection", status: 204, json: "")
        let model = AppsModel(account: account(transport))
        await model.load()
        #expect(model.connected.map(\.title) == ["Docs", "Gmail (home)", "Gmail (work)", "Linear"])
        #expect(model.connected.map(\.status) == ["Connected · 3 tools", "Connected · 1 tool", "Needs sign-in again", "Connected · 12 tools · ana@example.com"])
        #expect(model.connected.map(\.canDisconnect) == [false, true, true, true])
        #expect(model.connected.map(\.signsInAgainHere) == [false, false, true, false])
        let work = try #require(model.connected.first { $0.title == "Gmail (work)" })
        let again = model.signInAgainURL(work)
        #expect(again.path == "/api/v1/apps/gmail/authorize")
        let items = URLComponents(url: again, resolvingAgainstBaseURL: false)?.queryItems ?? []
        #expect(items.first { $0.name == "account" }?.value == "work")
        #expect(items.first { $0.name == "return" }?.value == "/settings/apps?connect=gmail")
        #expect(AppsModel.disconnectQuestion(work) == "Disconnect Gmail (work)?")
        await model.disconnect(work)
        #expect(transport.requests("DELETE", "/api/v1/apps/gmail/connection").first?.url?.query == "account=work")
        #expect(model.connected.map(\.title) == ["Docs", "Gmail (home)", "Linear"])
        #expect(model.error == nil)
        #expect(model.moreURL.path == "/settings/apps")
    }

    @Test func setsTheDefaultAutoStopForEverySandbox() async throws {
        let transport = MockTransport()
        transport.on("GET", "/api/v1/integrations", json: #"{"autoStop":{"serverDefault":"4h","stoppedRetention":"30d"}}"#)
        transport.on("PUT", "/api/v1/integrations/auto-stop", json: #"{"autoStop":"never","serverDefault":"4h","stoppedRetention":"30d"}"#)
        transport.on("GET", "/api/v1/sandboxes", json: #"[{"id":"sb1","name":"alpha","state":"running","autoStopSeconds":0,"autoStopFrom":"user"}]"#)
        transport.on("GET", "/api/v1/sessions", json: "[]")
        let model = SettingsModel(account: account(transport))
        await model.load()
        #expect(model.autoStop.selection == "default")
        #expect(model.autoStop.choices.first?.label == "Server default (after 4 h idle)")
        #expect(model.autoStop.footer.contains("This server deletes sandboxes that stay stopped for 30 days"))
        #expect(!model.autoStop.footer.contains("With Never"))
        await model.setDefaultAutoStop("never")
        let body = transport.requests("PUT", "/api/v1/integrations/auto-stop").first?.httpBody.flatMap { try? JSONSerialization.jsonObject(with: $0) as? [String: String] }
        #expect(body == ["autoStop": "never"])
        #expect(model.autoStop.selection == "never")
        #expect(model.autoStop.footer.hasSuffix("With Never, your sandboxes run until you stop them, even when nothing uses them."))
        #expect(model.account.sandbox("sb1").map(AutoStop.summary) == "Never stops by itself (your default)")
        #expect(model.error == nil)
        #expect(SettingsSearch.matches("idle")?.map(\.id) == ["auto-stop"])
    }

    @Test func switchesClaudeAccountsAutomaticallyInListOrder() async throws {
        let transport = MockTransport()
        transport.on("GET", "/api/v1/integrations/claude/accounts", json: #"[{"id":"a1","label":"Work","active":true},{"id":"a2","label":"Home"},{"id":"a3","label":"Spare"}]"#)
        transport.on("GET", "/api/v1/integrations", json: #"{"claudeAutoSwitch":{"enabled":false,"lastSwitch":{"from":"a1","to":"a2","at":"2026-12-17T10:00:00Z","reason":"Work reached 90% of its weekly limit"}}}"#)
        transport.on("PUT", "/api/v1/integrations/claude/auto-switch", json: #"{"enabled":true}"#)
        transport.on("PATCH", "/api/v1/integrations/claude/accounts/a3", json: #"[{"id":"a3","label":"Spare"},{"id":"a1","label":"Work","active":true},{"id":"a2","label":"Home"}]"#)
        let model = SettingsModel(account: account(transport))
        await model.load()
        #expect(!model.autoSwitch.enabled)
        #expect(model.autoSwitchHint == "At 90% of a limit, sandboxes move to the next account in the list. Drag to reorder.")
        #expect(model.lastSwitchText(now: try #require(JSON.parseDate("2026-12-17T10:05:00Z"))) == "Switched from Work to Home 5m ago, because Work reached 90% of its weekly limit.")
        await model.setAutoSwitch(true)
        #expect(model.autoSwitch.enabled)
        let switched = try JSONSerialization.jsonObject(with: transport.requests("PUT", "/api/v1/integrations/claude/auto-switch").first?.httpBody ?? Data()) as? [String: Any]
        #expect(switched?["enabled"] as? Bool == true)
        await model.moveClaudeAccounts(from: IndexSet(integer: 2), to: 0)
        #expect(model.claudeAccounts.map(\.id) == ["a3", "a1", "a2"])
        let moved = try JSONSerialization.jsonObject(with: transport.requests("PATCH", "/api/v1/integrations/claude/accounts/a3").first?.httpBody ?? Data()) as? [String: Any]
        #expect(moved?["position"] as? Int == 1)
    }

    @Test func pollsStatsOnlyWhileRunning() async throws {
        let transport = MockTransport()
        transport.on("GET", "/api/v1/sandboxes/sb1/stats", json: #"{"memTotalMB":4000,"memUsedMB":2000,"diskTotalGB":30,"diskUsedGB":3,"cpu":25}"#)
        let account = account(transport)
        account.upsert(Sandbox(id: "sb1", name: "alpha", state: .running))
        let stats = SandboxStatsModel(account: account, sandboxId: "sb1")
        await stats.poll()
        #expect(stats.stats?.memoryFraction == 0.5)
        #expect(stats.usage.isEmpty)
        account.upsert(Sandbox(id: "sb1", name: "alpha", state: .stopped))
        await stats.poll()
        #expect(stats.stats == nil)
    }
    @Test func reloadsEnvironmentVariablesWhenAskedAgain() async throws {
        let transport = MockTransport()
        transport.on("GET", "/api/v1/env", json: #"[{"key":"B","value":"","secret":true}]"#)
        transport.on("GET", "/api/v1/env", json: #"[{"key":"B","value":"","secret":true},{"key":"A","value":"","secret":true}]"#)
        let settings = SettingsModel(account: account(transport))
        await settings.reloadEnvironment()
        #expect(settings.environment.map(\.key) == ["B"])
        await settings.reloadEnvironment()
        #expect(settings.environment.map(\.key) == ["A", "B"])
    }

    @Test func saysEnvironmentVariablesFailedToLoadUntilTheyDo() async throws {
        let transport = MockTransport()
        transport.on("GET", "/api/v1/env", status: 500, json: #"{"error":"database is locked"}"#)
        transport.on("GET", "/api/v1/env", json: #"[{"key":"A","value":"","secret":true}]"#)
        let settings = SettingsModel(account: account(transport))
        await settings.load()
        #expect(settings.environmentFailed)
        #expect(settings.environment.isEmpty)
        await settings.reloadEnvironment()
        #expect(!settings.environmentFailed)
        #expect(settings.environment.map(\.key) == ["A"])
    }

    @Test func reloadsEnvironmentOnceMoreWhenAChangeArrivesMidReload() async throws {
        let transport = MockTransport()
        transport.on("GET", "/api/v1/env", json: #"[{"key":"B","value":"","secret":true}]"#)
        transport.on("GET", "/api/v1/env", json: #"[{"key":"B","value":"","secret":true},{"key":"A","value":"","secret":true}]"#)
        let settings = SettingsModel(account: account(transport))
        async let first: Void = settings.reloadEnvironment()
        async let second: Void = settings.reloadEnvironment()
        _ = await (first, second)
        #expect(settings.environment.map(\.key) == ["A", "B"])
    }

    @Test func startsARefusedSandboxActionsReasonWithACapital() {
        #expect(Account.asSentence("no worker has room for 4 GB") == "No worker has room for 4 GB")
        #expect(Account.asSentence("sandbox is busy") == "sandbox is busy")
        #expect(Account.asSentence("Already running") == "Already running")
        #expect(Account.asSentence("no") == "no")
    }

    @Test func searchesSettingsByLabelKeywordsAndExtensionPages() throws {
        #expect(SettingsSearch.matches("   ") == nil)
        #expect(SettingsSearch.matches("git")?.map(\.id) == ["git", "github"])
        #expect(SettingsSearch.matches("Sign  OUT")?.map(\.id) == ["account"])
        #expect(SettingsSearch.matches("dark")?.map(\.id) == ["appearance"])
        #expect(SettingsSearch.matches("passwords")?.map(\.id) == ["logins"])
        #expect(SettingsSearch.matches("linear")?.map(\.id) == ["apps"])
        #expect(SettingsSearch.matches("opus")?.map(\.id) == ["session-model"])
        #expect(SettingsSearch.matches("webhook")?.first?.id == "github")
        #expect(SettingsSearch.matches("zzz")?.isEmpty == true)
        #expect(SettingsSearch.matches("Settings")?.count == SettingsSearch.entries(pages: []).count)
        #expect(SettingsSearch.matches("sett")?.first?.id == SettingsSearch.entries(pages: []).first?.id)
        #expect((SettingsSearch.matches("se")?.count ?? 0) < SettingsSearch.entries(pages: []).count)
        let page = try JSON.decoder().decode(PageRef.self, from: Data(#"{"extension":"plans","id":"billing","title":"Billing","place":"settings","keywords":["invoices","credit"]}"#.utf8))
        #expect(page.keywords == ["invoices", "credit"])
        #expect(SettingsSearch.matches("invoice", pages: [page])?.map(\.id) == ["plans/billing"])
        #expect(SettingsSearch.matches("bill", pages: [page])?.map(\.id) == ["plans/billing"])
        #expect(SettingsSearch.noMatch(" zzz ") == "No settings match \u{201C}zzz\u{201D}")
    }

    @Test func saysWhatFailedAboveATerseServerError() {
        #expect(Account.failure("Could not start the session", APIError(status: 500, message: "internal error")) == "Could not start the session: internal error")
        #expect(Account.failure("Could not start the session", APIError(status: 409, message: "The sandbox is stopped.")) == "The sandbox is stopped.")
        #expect(Account.failure("Could not start the session", APIError(status: 500, message: "  ")) == "Could not start the session.")
        #expect(Account.failure("Could not start the session", APIError(status: 0, message: "could not reach the server")) == "could not reach the server")
        #expect(Account.failure("Upload failed", URLError(.timedOut)) == "The server took too long to answer.")
        #expect(ShownError("Could not fork the sandbox", APIError(status: 500, message: "disk full")).message == "Could not fork the sandbox: disk full")
    }

    @Test func aStartupQuestionCannotBeInterruptedAndAStoppedSandboxSettlesTheSession() async throws {
        let transport = MockTransport()
        transport.on("GET", "/api/v1/sandboxes", json: #"[{"id":"sb1","name":"alpha","state":"running"},{"id":"sb2","name":"beta","state":"stopped"}]"#)
        transport.on("GET", "/api/v1/sessions", json: #"[{"id":"s1","sandboxId":"sb1","running":true,"starting":true,"waiting":true},{"id":"s2","sandboxId":"sb2","running":true,"working":true}]"#)
        let account = account(transport)
        await account.reload()
        let asking = SessionModel(key: SessionKey(sandboxId: "sb1", sessionId: "s1"), account: account)
        #expect(asking.waiting)
        #expect(asking.askingBeforeStart)
        let stopped = SessionModel(key: SessionKey(sandboxId: "sb2", sessionId: "s2"), account: account)
        #expect(stopped.session != nil)
        #expect(!stopped.working)
        #expect(!stopped.waiting)
        #expect(!stopped.askingBeforeStart)
    }
}

@MainActor
@Suite struct PageModelTests {
    let server = URL(string: "https://ent.example.com")!
    let ref = PageRef(extensionName: "plans", page: "billing", title: "Billing")

    func account(_ transport: MockTransport) -> Account {
        Account(credentials: Credentials(server: server, token: "ent_test", login: "octo"), transport: transport, cache: temporaryCache())
    }

    static let page = #"{"extension":"plans","id":"billing","title":"Billing","sections":[{"choices":[{"title":"Pro","action":{"id":"upgrade","label":"Upgrade","values":{"plan":"pro"}}}]},{"fields":[{"name":"email","label":"Email","kind":"email","value":"old@example.com","required":true},{"name":"company","label":"Company"}],"actions":[{"id":"save","label":"Save","values":{"source":"ios"}},{"id":"off","label":"Off","disabled":true}]}]}"#

    func body(_ request: URLRequest?) -> [String: String] {
        guard let data = request?.httpBody, let object = try? JSONSerialization.jsonObject(with: data) as? [String: Any] else { return [:] }
        return object["values"] as? [String: String] ?? [:]
    }

    @Test func listsSettingsPagesInSettings() async throws {
        let transport = MockTransport()
        transport.on("GET", "/api/v1/status", json: #"{"version":"1","pages":[{"extension":"plans","id":"billing","title":"Billing","place":"settings"},{"extension":"plans","id":"all","title":"All customers","place":"admin"}]}"#)
        let settings = SettingsModel(account: account(transport))
        await settings.load()
        #expect(settings.pages.map(\.title) == ["Billing"])
    }

    @Test func loadsSendsFieldValuesAndReloads() async throws {
        let transport = MockTransport()
        transport.on("GET", "/api/v1/pages/plans/billing", json: Self.page)
        transport.on("POST", "/api/v1/pages/plans/billing/actions/save", json: #"{"message":"Saved.","tone":"success"}"#)
        let model = PageModel(account: account(transport), ref: ref)
        await model.load()
        #expect(model.title == "Billing")
        #expect(model.value(section: 1, field: "email") == "old@example.com")
        model.setValue(" new@example.com ", section: 1, field: "email")
        await model.load()
        #expect(model.value(section: 1, field: "email") == " new@example.com ")
        let save = model.page!.sections[1].actions[0]
        let opened = await model.run(save, section: 1)
        #expect(opened == nil)
        #expect(model.notice == PageNotice(message: "Saved.", tone: .success))
        #expect(body(transport.requests("POST", "/api/v1/pages/plans/billing/actions/save").first) == ["email": "new@example.com", "company": "", "source": "ios"])
        #expect(transport.requests("GET", "/api/v1/pages/plans/billing").count == 3)
        #expect(model.value(section: 1, field: "email") == "old@example.com")
        #expect(model.failure == nil)
    }

    @Test func stopsAtEmptyRequiredFieldsAndDisabledButtons() async throws {
        let transport = MockTransport()
        transport.on("GET", "/api/v1/pages/plans/billing", json: Self.page)
        let model = PageModel(account: account(transport), ref: ref)
        await model.load()
        model.setValue("  ", section: 1, field: "email")
        await model.run(model.page!.sections[1].actions[0], section: 1)
        #expect(model.notice == PageNotice(message: "Email is required.", tone: .error))
        model.setValue("not-an-address", section: 1, field: "email")
        await model.run(model.page!.sections[1].actions[0], section: 1)
        #expect(model.notice == PageNotice(message: "Email needs an email address.", tone: .error))
        await model.run(model.page!.sections[1].actions[1], section: 1)
        #expect(transport.requests("POST", "/api/v1/pages/plans/billing/actions/save").isEmpty)
        #expect(transport.requests("POST", "/api/v1/pages/plans/billing/actions/off").isEmpty)
    }

    @Test func opensLinksAndReloadsOnReturn() async throws {
        let transport = MockTransport()
        transport.on("GET", "/api/v1/pages/plans/billing", json: Self.page)
        transport.on("POST", "/api/v1/pages/plans/billing/actions/upgrade", json: #"{"open":"https://pay.example.com/checkout"}"#)
        let model = PageModel(account: account(transport), ref: ref)
        await model.load()
        let upgrade = model.page!.sections[0].choices[0].action!
        let opened = await model.run(upgrade, section: 0)
        #expect(opened?.absoluteString == "https://pay.example.com/checkout")
        #expect(model.waitingForReturn)
        #expect(body(transport.requests("POST", "/api/v1/pages/plans/billing/actions/upgrade").first) == ["plan": "pro"])
        #expect(transport.requests("GET", "/api/v1/pages/plans/billing").count == 1)
        await model.returned()
        #expect(!model.waitingForReturn)
        #expect(transport.requests("GET", "/api/v1/pages/plans/billing").count == 2)
        await model.returned()
        #expect(transport.requests("GET", "/api/v1/pages/plans/billing").count == 2)
    }

    @Test func showsRefusalsWithTheirLink() async throws {
        let transport = MockTransport()
        transport.on("GET", "/api/v1/pages/plans/billing", json: Self.page)
        transport.on("POST", "/api/v1/pages/plans/billing/actions/save", status: 422, json: #"{"error":"Card declined.","link":{"label":"Update Card","href":"https://ent.example.com/portal"}}"#)
        let model = PageModel(account: account(transport), ref: ref)
        await model.load()
        await model.run(model.page!.sections[1].actions[0], section: 1)
        #expect(model.failure?.message == "Card declined.")
        #expect(model.failure?.link?.title == "Update Card")
        #expect(model.running == nil)
        #expect(model.value(section: 1, field: "email") == "old@example.com")
    }

    @Test func explainsAPageThatFailsToLoad() async throws {
        let transport = MockTransport()
        transport.on("GET", "/api/v1/pages/plans/billing", status: 502, json: #"{"error":"Billing is unavailable right now. Try again in a minute."}"#)
        let model = PageModel(account: account(transport), ref: ref)
        await model.load()
        #expect(model.page == nil)
        #expect(model.loadError?.message == "Billing is unavailable right now. Try again in a minute.")
    }
}

@Suite struct TCPAddressTests {
    @Test func decodesAPortsPublicTCPAddressAndTheServersTCPHost() throws {
        let port = try JSON.decoder().decode(Port.self, from: Data(#"{"port":25565,"public":false,"url":"https://x/","tcpPort":25565,"tcpAddress":"play.example.com:25565"}"#.utf8))
        #expect(port.tcpPort == 25565)
        #expect(port.tcpAddress == "play.example.com:25565")
        let plain = try JSON.decoder().decode(Port.self, from: Data(#"{"port":3000,"public":true,"url":"https://x/"}"#.utf8))
        #expect(plain.tcpAddress.isEmpty)
        let status = try JSON.decoder().decode(ServerStatus.self, from: Data(#"{"version":"1","tcpHost":"play.example.com"}"#.utf8))
        #expect(status.tcpHost == "play.example.com")
    }
}
