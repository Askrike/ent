import Foundation
import Testing
@testable import EntKit

@Suite struct RoutineModelTests {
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
        #expect(draft.problem == "Pick a time in the future.")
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
        Account(credentials: Credentials(server: server, token: "bat_test", login: "octo"), transport: transport, cache: temporaryCache())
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
        try await account.setPaused(account.routine("rt1")!, true)
        #expect(account.routine("rt1")?.isPaused == true)
        let body = transport.requests("PATCH", "/api/v1/routines/rt1").first?.httpBody.map { String(decoding: $0, as: UTF8.self) }
        #expect(body == #"{"status":"paused"}"#)
        await #expect(throws: APIError(status: 500, message: "database is locked")) {
            try await account.delete(account.routine("rt2")!)
        }
        #expect(account.routine("rt2") != nil)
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
        _ = try await account.saveTemplate(from: account.sandbox("sb1")!, name: "base")
        #expect(account.templates.first?.state == .saving)
        try await account.delete(account.sandbox("sb2")!)
        #expect(account.sandbox("sb2") == nil)
    }

    @Test func editsPersonalSettings() async throws {
        let transport = MockTransport()
        transport.on("GET", "/api/v1/integrations/claude/accounts", json: #"[{"id":"a1","label":"Work","kind":"oauth","active":true,"usage":{"status":"allowed","windows":[{"name":"five_hour","label":"5-hour limit","utilization":30}]}},{"id":"a2","account":"me@example.com","kind":"oauth","active":false}]"#)
        transport.on("GET", "/api/v1/env", json: #"[{"key":"ZED","secret":true},{"key":"API_KEY","secret":true}]"#)
        transport.on("GET", "/api/v1/integrations", json: #"{"github":{"configured":true,"installed":true,"account":"octo","accounts":["octo"]},"sessionModel":{"model":"opus"},"git":{"name":"Octo","email":"octo@example.com"}}"#)
        transport.on("POST", "/api/v1/integrations/claude/accounts/a2/activate", status: 204, json: "")
        transport.on("PUT", "/api/v1/integrations/session-model", json: #"{"model":"sonnet"}"#)
        transport.on("PUT", "/api/v1/env", status: 204, json: "")
        transport.on("DELETE", "/api/v1/env/ZED", status: 204, json: "")
        transport.on("PUT", "/api/v1/integrations/git", json: "{}")
        let model = SettingsModel(account: account(transport))
        await model.load()
        #expect(model.claudeAccounts.map(\.displayName) == ["Work", "me@example.com"])
        #expect(model.environment.map(\.key) == ["API_KEY", "ZED"])
        #expect(model.defaultModel == "opus")
        #expect(model.gitName == "Octo")
        await model.activate(model.claudeAccounts[1])
        #expect(model.claudeAccounts.map(\.active) == [false, true])
        await model.saveDefaultModel("sonnet")
        #expect(model.defaultModel == "sonnet")
        #expect(await model.setVariable(key: "1BAD", value: "x") == false)
        #expect(model.error != nil)
        model.clearError()
        #expect(await model.setVariable(key: "NEW_ONE", value: "secret"))
        await model.deleteVariable(model.environment.first { $0.key == "ZED" }!)
        #expect(!model.environment.contains { $0.key == "ZED" })
        model.gitEmail = "new@example.com"
        #expect(model.gitChanged)
        await model.saveGit()
        #expect(!model.gitChanged)
        #expect(model.error == nil)
    }

    @Test func pollsStatsOnlyWhileRunning() async throws {
        let transport = MockTransport()
        transport.on("GET", "/api/v1/sandboxes/sb1/stats", json: #"{"memTotalMB":4000,"memUsedMB":2000,"diskTotalGB":30,"diskUsedGB":3,"cpu":25}"#)
        let account = account(transport)
        account.upsert(Sandbox(id: "sb1", name: "alpha", state: .running))
        let stats = SandboxStatsModel(account: account, sandboxId: "sb1")
        await stats.poll()
        #expect(stats.stats?.memoryFraction == 0.5)
        #expect(stats.cpuHistory == [0.25])
        account.upsert(Sandbox(id: "sb1", name: "alpha", state: .stopped))
        await stats.poll()
        #expect(stats.stats == nil)
    }
}
