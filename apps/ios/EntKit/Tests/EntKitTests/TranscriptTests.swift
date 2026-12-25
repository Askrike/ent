import Foundation
import Testing
@testable import EntKit

@Suite struct TranscriptTests {
    @Test func closesATurnOnlyADequeueStampedAfterTheTurnEndOpened() {
        var log = TranscriptLog()
        log.add(event("u:0", .user, text: "go", at: 0))
        log.add(event("a:0", .assistant, text: "finished", at: 2.969))
        log.add(event("e1:0", .turnEnd, at: 2.969))
        log.add(event("d:0", .dequeued, at: 3.040))
        log.add(event("e2:0", .turnEnd, at: 3.026))
        #expect(!log.turnOpen)
        log.add(event("q:0", .user, text: "queued", at: 3.3))
        #expect(log.turnOpen)
    }

    @Test func closesATurnALateStampedDequeueOpenedOnceClaudeAnswersAndFinishes() {
        var log = TranscriptLog()
        log.add(event("u:0", .user, text: "go", at: 0))
        log.add(event("e1:0", .turnEnd, at: 7.693))
        log.add(event("d:0", .dequeued, at: 9.373))
        log.add(event("a:0", .assistant, text: "Both results are in", at: 9.044))
        log.add(event("e2:0", .turnEnd, at: 9.044))
        #expect(!log.turnOpen)
        log.add(event("n:0", .notice, text: "Background task finished", at: 9.437))
        #expect(!log.turnOpen)
        var early = TranscriptLog()
        early.add(event("u:0", .user, text: "go", at: 20))
        early.add(event("a:0", .assistant, text: "ok", at: 19))
        early.add(event("e:0", .turnEnd, at: 19))
        #expect(early.turnOpen)
    }

    @Test func dedupesAndGroupsTools() {
        var log = TranscriptLog()
        log.add(event("u1:0", .user, text: "go"))
        log.add(event("t1:0", .toolUse, tool: "Bash", input: #"{"command":"ls","description":"List files"}"#, toolUseId: "a"))
        log.add(event("t1:0", .toolUse, tool: "Bash", input: "{}", toolUseId: "a"))
        log.add(event("r1:0", .toolResult, text: "x", toolUseId: "a"))
        log.add(event("t2:0", .toolUse, tool: "Edit", input: #"{"file_path":"/home/user/app/main.go"}"#, toolUseId: "b"))
        log.add(event("a1:0", .assistant, text: "done"))
        let items = log.items(working: true)
        #expect(items.map(\.id) == ["u1:0", "t1:0", "a1:0"])
        let tools = items[1].tools
        #expect(tools.count == 2)
        #expect(tools[0].status == .done)
        #expect(tools[0].phrase == "List files")
        #expect(tools[0].detail == "ls")
        #expect(tools[1].status == .running)
        #expect(tools[1].phrase == "Editing main.go")
        #expect(log.items(working: false)[1].tools[1].status == .idle)
    }

    @Test func readsThePlanClaudeWroteAndEditedForTheApprovalCard() {
        var log = TranscriptLog()
        log.add(event("a", .toolUse, tool: "Write", input: #"{"file_path":"/home/user/notes.md","content":"not a plan"}"#, toolUseId: "w0"))
        log.add(event("b", .toolUse, tool: "Write", input: ##"{"file_path":"/home/user/.claude/plans/daily-weather.md","content":"# Plan\n\n1. Fetch\n2. Log\n"}"##, toolUseId: "w1"))
        log.add(event("c", .toolUse, tool: "Edit", input: #"{"file_path":"/home/user/.claude/plans/daily-weather.md","old_string":"2. Log","new_string":"2. Log daily"}"#, toolUseId: "e1"))
        let approve = event("d", .toolUse, tool: "ExitPlanMode", input: "{}", toolUseId: "p")
        log.add(approve)
        #expect(log.proposedPlan(for: approve) == "# Plan\n\n1. Fetch\n2. Log daily")
        #expect(log.currentActivity?.id == "d")
        #expect(log.proposedPlan(for: event("e", .toolUse, tool: "ExitPlanMode", input: #"{"plan":" Given "}"#)) == "Given")
        #expect(ToolLabel.phrase(tool: "ExitPlanMode", input: "{}", running: true) == "Waiting for you to approve the plan")
        log.add(event("f", .notice, text: "Interrupted"))
        #expect(log.currentActivity == nil)
    }

    @Test func readsThePlanTheServerFoundOnThePromptsFooter() throws {
        let prompt = try JSON.decoder().decode(SessionPrompt.self, from: Data(##"{"question":"Would you like to proceed?","options":[{"key":"1","label":"Yes"}],"plan":"# Plan\n1. Fetch"}"##.utf8))
        #expect(prompt.plan == "# Plan\n1. Fetch")
    }

    @Test func marksErrors() {
        var log = TranscriptLog()
        log.add(event("t:0", .toolUse, tool: "Read", toolUseId: "a"))
        log.add(event("r:0", .toolResult, text: "nope", toolUseId: "a", isError: true))
        log.add(event("t2:0", .toolUse, tool: "mcp__ent__exec", toolUseId: "b"))
        log.add(event("r2:0", .toolResult, text: #"{"success":false,"error":"boom"}"#, toolUseId: "b"))
        let tools = log.items(working: false)[0].tools
        #expect(tools.map(\.status) == [.error, .error])
        #expect(tools[1].phrase == "Ran ent exec")
    }

    @Test func showsADeclinedStepAsNotRun() {
        var log = TranscriptLog()
        log.add(event("t:0", .toolUse, tool: "Bash", toolUseId: "a"))
        log.add(event("r:0", .toolResult, text: "The user doesn't want to proceed with this tool use. The tool use was rejected.", toolUseId: "a", isError: true))
        let tool = log.items(working: true)[0].tools[0]
        #expect(tool.status == .idle)
        #expect(tool.declined)
    }

    @Test func readsSavedLargeOutputAsAPreview() {
        let text = "<persisted-output>\nOutput too large (340.7KB). Full output saved to: /home/user/.claude/projects/x/tool-results/b.txt\n\nPreview (first 2KB):\n1\n2\n...\n</persisted-output>"
        let saved = PersistedOutput(text)
        #expect(saved?.size == "340.7KB")
        #expect(saved?.path == "/home/user/.claude/projects/x/tool-results/b.txt")
        #expect(saved?.previewSize == "2KB")
        #expect(saved?.preview == "1\n2")
        #expect(saved?.note == "The output was 340.7KB, so Claude Code saved it to /home/user/.claude/projects/x/tool-results/b.txt and showed the first 2KB.")
        #expect(PersistedOutput("1\n2\n3") == nil)
        var log = TranscriptLog()
        log.add(event("t:0", .toolUse, tool: "Bash", toolUseId: "a"))
        log.add(event("r:0", .toolResult, text: text, toolUseId: "a"))
        #expect(log.items(working: false)[0].tools[0].persisted?.preview == "1\n2")
    }

    @Test func rewindsWholeLines() {
        var log = TranscriptLog()
        log.add(event("l1:0", .user, text: "a"))
        log.add(event("l2:0", .assistant, text: "b"))
        log.add(event("l2:1", .toolUse, tool: "Bash", toolUseId: "x"))
        log.add(event("rw", .rewound, removed: ["l2"]))
        #expect(log.events.map(\.id) == ["l1:0"])
        #expect(log.currentActivity == nil)
    }

    @Test func tracksTheClaudeCodeQueue() {
        var log = TranscriptLog()
        log.add(event("q1", .queued, text: "first"))
        log.add(event("q2", .queued, text: "second"))
        log.add(event("q3", .unqueued, text: "second"))
        #expect(log.queue == ["first"])
        log.add(event("n", .notice, text: "Interrupted"))
        #expect(log.queue.isEmpty)
    }

    @Test func mergesReconnectBacklogs() {
        var log = TranscriptLog(events: [event("1", .user, text: "a"), event("2", .assistant, text: "b")])
        let continued = log.merge(backlog: [event("2", .assistant, text: "b"), event("3", .user, text: "c")], earlier: true)
        #expect(continued == .continued(added: 1))
        #expect(log.events.map(\.id) == ["1", "2", "3"])
        let replaced = log.merge(backlog: [event("9", .user, text: "z")], earlier: true)
        #expect(replaced == .replaced)
        #expect(log.events.map(\.id) == ["9"])
        #expect(log.earlierAvailable)
        var empty = TranscriptLog()
        #expect(empty.merge(backlog: [event("1", .user, text: "a")], earlier: false) == .replaced)
    }

    @Test func reportsPendingQuestionsOnlyWhileWorking() {
        let input = #"{"questions":[{"question":"Which db?","header":"DB","multiSelect":false,"options":[{"label":"SQLite","description":"embedded"},{"label":"Postgres"}]}]}"#
        var log = TranscriptLog(events: [event("1", .user, text: "hi"), event("2", .toolUse, tool: "AskUserQuestion", input: input, toolUseId: "t1")])
        #expect(log.pendingQuestion(working: true)?.questions.first?.options.count == 2)
        #expect(log.pendingQuestion(working: true)?.questions.first?.options[1].description == "")
        #expect(log.pendingQuestion(working: false) == nil)
        log.add(event("3", .toolResult, toolUseId: "t1"))
        #expect(log.pendingQuestion(working: true) == nil)
        #expect(Question.parse(#"{"questions":"#) == nil)
    }

    @Test func findsPendingSignIns() {
        let log = TranscriptLog(events: [event("1", .user, text: "book"), event("2", .toolUse, tool: "mcp__plugin_ent_ent__request_login", input: #"{"site":"example.com"}"#, toolUseId: "t")])
        #expect(log.pendingLogin(working: true)?.toolUseId == "t")
        #expect(ToolLabel.phrase(tool: "mcp__plugin_ent_ent__request_login", input: #"{"site":"example.com"}"#, running: true) == "Waiting for you to sign in to example.com")
        #expect(ToolLabel.phrase(tool: "mcp__plugin_ent_ent__create_login", input: #"{"site":"example.com","username":"me"}"#, running: false) == "Created a login for example.com")
        #expect(ToolLabel.phrase(tool: "mcp__plugin_ent_ent__create_login", input: #"{"site":"example.com"}"#, running: true) == "Creating a login for example.com")
        #expect(ToolLabel.phrase(tool: "mcp__ent__save_login", input: #"{"site":"example.org"}"#, running: false) == "Saved a login for example.org")
        #expect(ToolLabel.phrase(tool: "mcp__plugin_ent_ent__fill_secret", input: "{}", running: false) == "Typed a saved login")
        #expect(ToolLabel.phrase(tool: "mcp__plugin_ent_ent__create_routine", input: "{}", running: true) == "Making a routine")
        #expect(ToolLabel.phrase(tool: "mcp__plugin_ent_ent__schedule", input: "{}", running: false) == "Set a reminder")
        #expect(ToolLabel.phrase(tool: "mcp__ent__create_routine", input: "{}", running: false) == "Made a routine")
    }

    @Test func capsMemory() {
        var log = TranscriptLog()
        for index in 0..<(TranscriptLog.limit + 10) {
            log.add(event("e\(index)", .assistant, text: "x"))
        }
        #expect(log.events.count == TranscriptLog.limit)
        #expect(log.events.first?.id == "e10")
        #expect(log.earlierAvailable)
    }

    @Test func labelsSenders() {
        var withRoutine = event("u", .user, text: "hi")
        withRoutine.from = try? JSON.decoder().decode(MessageFrom.self, from: Data(#"{"kind":"routine","routine":"nightly-check"}"#.utf8))
        let log = TranscriptLog(events: [withRoutine])
        #expect(log.items(working: false).first?.content == .user(text: "hi", images: [], from: "from routine · Nightly check"))
        var titled = event("u", .user, text: "hi")
        titled.from = try? JSON.decoder().decode(MessageFrom.self, from: Data(#"{"kind":"routine","routine":"check-ci","sender":"Nightly CI check"}"#.utf8))
        #expect(TranscriptLog(events: [titled]).items(working: false).first?.content == .user(text: "hi", images: [], from: "from routine · Nightly CI check"))
        var unnamed = event("u", .user, text: "hi")
        unnamed.from = try? JSON.decoder().decode(MessageFrom.self, from: Data(#"{"kind":"routine","routine":"us-routines-manual","sender":"us-routines-manual"}"#.utf8))
        #expect(TranscriptLog(events: [unnamed]).items(working: false).first?.content == .user(text: "hi", images: [], from: "from routine · Us routines manual"))
    }

    @Test func endsUnfinished() {
        #expect(TranscriptLog(events: [event("1", .user, text: "a")]).endsUnfinished)
        #expect(!TranscriptLog(events: [event("1", .user, text: "a"), event("2", .assistant, text: "b")]).endsUnfinished)
    }

    @Test func summarizesToolInput() {
        #expect(ToolInput.summary(#"{"file_path":"/home/user/x/y.go"}"#) == "~/x/y.go")
        #expect(ToolInput.summary("plain text") == "plain text")
        #expect(ToolLabel.name("mcp__browser__browser_click") == "browser click")
        #expect(ToolKind(tool: "mcp__browser__browser_take_screenshot") == .screenshot)
        #expect(ToolInput.messageRecipient(#"{"to":"Beta ready [331964]"}"#) == "Beta ready")
        #expect(ToolInput.messageRecipient(#"{"to":"uds:/run/user/1001/cc-socks/1.sock"}"#) == "another session")
        #expect(ToolInput.messageRecipient(#"{"to":"Build [v2]"}"#) == "Build [v2]")
    }
}

@Suite struct AnswerPlanTests {
    let single = Question(question: "Pet?", options: [QuestionOption(label: "Cat"), QuestionOption(label: "Dog")])
    let multi = Question(question: "Toppings?", multiSelect: true, options: [QuestionOption(label: "Cheese"), QuestionOption(label: "Ham")])

    @Test func answersALoneQuestionWithOneKey() {
        #expect(AnswerPlan.steps([single], [QuestionAnswer(selected: [1])]) == [.keys(["2"])])
    }

    @Test func typesFreeTextThroughOther() {
        #expect(AnswerPlan.steps([single], [QuestionAnswer(other: " hamster ")]) == [.keys(["3"]), .text("hamster")])
    }

    @Test func advancesMultiSelectAndConfirms() {
        #expect(AnswerPlan.steps([single, multi], [QuestionAnswer(selected: [0]), QuestionAnswer(selected: [1, 0])]) == [.keys(["1", "1", "2", "Right", "1"])])
        #expect(AnswerPlan.steps([multi], [QuestionAnswer(selected: [1])]) == [.keys(["2", "Right", "1"])])
    }

    @Test func knowsWhenAnswered() {
        #expect(!QuestionAnswer(other: "  ").isComplete(for: single))
        #expect(QuestionAnswer(other: "x").isComplete(for: single))
        #expect(QuestionAnswer(selected: [0]).isComplete(for: multi))
    }

    @Test func summarizes() {
        let summary = AnswerPlan.summary([single, multi], [QuestionAnswer(selected: [1]), QuestionAnswer(selected: [1, 0])])
        #expect(summary.map(\.answer) == ["Dog", "Cheese, Ham"])
    }
}
