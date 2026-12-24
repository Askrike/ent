import Foundation
import Testing
@testable import EntKit

@MainActor
@Suite struct DemoTests {
    @Test func servesAWholeAccount() async throws {
        let transport = DemoTransport()
        let account = Account(credentials: DemoTransport.credentials, transport: transport, cache: temporaryCache())
        await account.reload()
        #expect(account.loadState == .loaded)
        #expect(account.sandboxes.count == 3)
        let sections = Inbox.sections(account.sessions)
        #expect(sections.map(\.kind) == [.needsYou, .working, .recent])
        #expect(sections[0].sessions.first?.id == "demo-approve")
    }

    @Test func servesTranscriptsQuestionsAndPrompts() async throws {
        let transport = DemoTransport()
        let account = Account(credentials: DemoTransport.credentials, transport: transport, cache: temporaryCache())
        await account.reload()
        let question = SessionModel(key: SessionKey(sandboxId: "sb-data", sessionId: "demo-question"), account: account)
        question.start()
        try await waitFor("the transcript", timeout: .seconds(5)) { question.backlogLoaded }
        #expect(question.pendingQuestion?.questions.first?.options.count == 3)
        question.stop()

        let working = SessionModel(key: SessionKey(sandboxId: "sb-web", sessionId: "demo-working"), account: account)
        working.start()
        try await waitFor("the transcript", timeout: .seconds(5)) { working.backlogLoaded }
        #expect(working.items.map(\.id) == ["w1", "w2", "w3", "w7", "w8", "w10", "w11"])
        #expect(working.currentActivity?.phrase == "Run the checkout test 20 times")
        working.send("Thanks")
        try await waitFor("the send", timeout: .seconds(5)) { working.outgoing.first?.state == .queued }
        #expect(transport.sentMessages == ["Thanks"])
        working.stop()

        let approve = SessionModel(key: SessionKey(sandboxId: "sb-web", sessionId: "demo-approve"), account: account)
        await approve.loadPrompt()
        #expect(approve.shownPrompt?.options.count == 3)
        #expect(await approve.choose(approve.shownPrompt!.options[0]))
        await account.reload()
        #expect(account.session(approve.key)?.activity == .working)
    }
}

@Suite struct LongTranscriptTests {
    @Test func decodesAndGroupsQuickly() throws {
        let lines = DemoTransport.longTranscript(start: Date(), turns: 250)
        let decoder = JSON.decoder()
        let clock = ContinuousClock()
        var log = TranscriptLog()
        let elapsed = try clock.measure {
            for line in lines { log.add(try decoder.decode(SessionEvent.self, from: Data(line.utf8))) }
            _ = log.items(working: false)
        }
        #expect(log.events.count == 1750)
        #expect(log.items(working: false).count == 1000)
        #expect(elapsed < .seconds(2))
    }
}

@MainActor
@Suite struct DemoParityTests {
    @Test func servesRoutinesTemplatesStatsAndSettings() async throws {
        let transport = DemoTransport()
        let account = Account(credentials: DemoTransport.credentials, transport: transport, cache: temporaryCache())
        await account.reload()
        #expect(account.routines.count == 4)
        #expect(account.sortedRoutines.first?.id == "rt-digest")
        #expect(account.templates.map(\.name) == ["web-stack"])
        let runs = try await account.client.runs(routineId: "rt-tests")
        #expect(runs.map(\.verdict) == ["Passed", "Failed", "Passed"])
        try await account.setPaused(account.routine("rt-tests")!, true)
        #expect(account.routine("rt-tests")?.isPaused == true)
        try await account.runNow(account.routine("rt-deps")!)
        #expect(account.routine("rt-deps")?.lastRun?.manual == true)
        var draft = RoutineDraft()
        draft.prompt = "Check the logs"
        draft.sandboxId = "sb-web"
        let created = try await account.create(draft)
        #expect(created.displayName == "Check the logs")
        try await account.delete(account.routine("rt-old")!)
        await account.reloadRoutines()
        #expect(account.routine("rt-old") == nil)
        let apps = AppsModel(account: account)
        await apps.load()
        #expect(apps.connected.map(\.status) == ["Connected · 12 tools · demo@example.com", "Needs sign-in again"])
        let defaults = SettingsModel(account: account)
        await defaults.load()
        #expect(defaults.autoStop.selection == "4h")

        let stats = SandboxStatsModel(account: account, sandboxId: "sb-web")
        await stats.poll()
        #expect(stats.stats?.memTotalMB == 8192)

        let settings = SettingsModel(account: account)
        await settings.load()
        #expect(settings.claudeAccounts.count == 2)
        #expect(settings.environment.count == 2)
        #expect(settings.defaultModel == "claude-opus-5-5")
        await settings.activate(settings.claudeAccounts[1])
        await settings.load()
        #expect(settings.claudeAccounts.first { $0.active }?.label == "Personal")
        #expect(settings.error == nil)

        #expect(settings.pages.map(\.title) == ["Billing"])
        let billing = PageModel(account: account, ref: settings.pages[0])
        await billing.load()
        let page = try #require(billing.page)
        #expect(page.sections.map(\.title) == ["Credit", "Plan", "Usage", "Receipts", "Cancel"])
        billing.setValue("new@example.com", section: 3, field: "email")
        await billing.run(page.sections[3].actions[0], section: 3)
        #expect(billing.notice?.tone == .success)
        #expect(billing.value(section: 3, field: "email") == "new@example.com")
        let checkout = await billing.run(page.sections[1].choices[1].action!, section: 1)
        #expect(checkout?.path == "/checkout/pro")
        await billing.run(page.sections[4].actions[0], section: 4)
        #expect(billing.failure?.link?.title == "Open Billing Portal")
    }
}
