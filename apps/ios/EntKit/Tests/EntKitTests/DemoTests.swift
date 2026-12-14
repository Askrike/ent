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
