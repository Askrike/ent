import Foundation
import Testing
@testable import EntKit

@Suite struct InboxTests {
    @Test func tellsRunSessionsOfOneRoutineApartByWhenTheyStarted() {
        let utc = TimeZone(identifier: "UTC")!
        let now = ISO8601DateFormatter().date(from: "2026-12-24T03:00:00Z")!
        func at(_ text: String) -> Date { ISO8601DateFormatter().date(from: text)! }
        let sessions = [
            ClaudeSession(id: "aaaaaaaa1", sandboxId: "sb", sandboxName: "web", title: "Nightly", startedAt: at("2026-12-24T02:10:00Z")),
            ClaudeSession(id: "bbbbbbbb2", sandboxId: "sb", sandboxName: "web", title: "Nightly", startedAt: at("2026-12-23T22:05:00Z")),
            ClaudeSession(id: "cccccccc3", sandboxId: "sb", sandboxName: "web", title: "Fix the build", startedAt: at("2026-12-24T01:00:00Z")),
            ClaudeSession(id: "dddddddd4", sandboxId: "sb", sandboxName: "web", title: "Twin", startedAt: at("2026-12-24T02:10:05Z")),
            ClaudeSession(id: "eeeeeeee5", sandboxId: "sb", sandboxName: "web", title: "Twin", startedAt: at("2026-12-24T02:10:40Z")),
        ]
        let labels = ClaudeSession.choiceLabels(sessions, timeZone: utc, now: now)
        #expect(labels["sb/aaaaaaaa1"] == "Nightly · web · today 02:10")
        #expect(labels["sb/bbbbbbbb2"] == "Nightly · web · yesterday 22:05")
        #expect(labels["sb/cccccccc3"] == "Fix the build · web")
        #expect(labels["sb/dddddddd4"] == "Twin · web · today 02:10 · dddddddd")
        #expect(labels["sb/eeeeeeee5"] == "Twin · web · today 02:10 · eeeeeeee")
    }

    @Test func aSessionThatStartsWithClearIsNotTitledClear() {
        var session = ClaudeSession(id: "abcdef123456", sandboxId: "sb1", sandboxName: "alpha")
        #expect(session.displayTitle == "Session abcdef12")
        session.firstPrompt = "/clear"
        session.lastPrompt = "Add a login page"
        #expect(session.displayTitle == "Add a login page")
        session.lastPrompt = "/clear"
        #expect(session.displayTitle == "Session abcdef12")
    }

    @Test func sortsSessionsIntoSections() throws {
        let sessions = try Fixture.decode([ClaudeSession].self, "sessions.json")
        let sections = Inbox.sections(sessions)
        #expect(sections.map(\.kind) == [.needsYou, .working, .recent])
        #expect(sections[0].sessions.map(\.id) == ["s-waiting", "s-signin"])
        #expect(sections[1].sessions.map(\.id) == ["s-working"])
        #expect(sections[2].sessions.map(\.id) == ["s-idle"])
        #expect(Inbox.children(of: sessions[0], in: sessions).map(\.id) == ["s-child"])
        #expect(Inbox.badgeCount(sessions) == 2)
    }

    @Test func searchesAcrossChildrenAndFields() throws {
        let sessions = try Fixture.decode([ClaudeSession].self, "sessions.json")
        #expect(Inbox.sections(sessions, query: "child").flatMap(\.sessions).map(\.id) == ["s-child"])
        #expect(Inbox.sections(sessions, query: "AUTH.GO").flatMap(\.sessions).map(\.id) == ["s-working"])
        #expect(Inbox.sections(sessions, includeArchived: true).last?.kind == .archived)
    }

    @Test func describesSessions() throws {
        let sessions = try Fixture.decode([ClaudeSession].self, "sessions.json")
        #expect(sessions[2].displayTitle == "Write a README with sections")
        #expect(sessions[1].preview == "Allow Bash: rm -rf build?")
        #expect(sessions[5].preview == "Sign in to example.com")
        #expect(sessions[0].preview == "Looking at auth.go now")
        #expect(sessions[0].folderName == "~/web")
        #expect(sessions[1].activity.label == "Needs you")
    }

    @Test func ordersWorkingSessionsByStart() {
        let older = ClaudeSession(id: "a", sandboxId: "s", sandboxName: "s", running: true, working: true, updatedAt: Date(timeIntervalSince1970: 500), startedAt: Date(timeIntervalSince1970: 100))
        let newer = ClaudeSession(id: "b", sandboxId: "s", sandboxName: "s", running: true, working: true, updatedAt: Date(timeIntervalSince1970: 200), startedAt: Date(timeIntervalSince1970: 150))
        #expect(Inbox.sections([older, newer]).first?.sessions.map(\.id) == ["b", "a"])
    }

    @Test func listsAQuestionClaudeAsksBeforeItStartsUnderNeedsYou() {
        var asking = ClaudeSession(id: "q", sandboxId: "s", sandboxName: "s", running: true, waiting: true)
        asking.starting = true
        asking.waitingFor = "Detected a custom API key"
        var launching = ClaudeSession(id: "l", sandboxId: "s", sandboxName: "s", running: true, working: true)
        launching.starting = true
        #expect(asking.activity == .needsYou)
        #expect(asking.preview == "Detected a custom API key")
        #expect(launching.activity == .starting)
        #expect(Inbox.sections([asking, launching]).map(\.kind) == [.needsYou, .working])
        #expect(Inbox.badgeCount([asking, launching]) == 1)
    }

    @Test func raisesAlertsOnTransitions() throws {
        let sessions = try Fixture.decode([ClaudeSession].self, "sessions.json")
        var before = SessionWatch(sessions)
        before.activities["sb1/s-waiting"] = SessionActivity.working.rawValue
        before.activities["sb1/s-idle"] = SessionActivity.working.rawValue
        let alerts = before.alerts(for: sessions)
        #expect(alerts.map(\.reason) == [.needsYou, .finished])
        #expect(alerts[0].body == "Claude needs you · alpha\nAllow Bash: rm -rf build?")
        #expect(SessionWatch(sessions).alerts(for: sessions).isEmpty)
    }

    @Test func formatsModels() {
        #expect(ModelChoice.version("claude-opus-5-5") == "Opus 5.5")
        #expect(ModelChoice.version("claude-sonnet-4-20250514") == "Sonnet 4")
        #expect(ModelChoice.version("gpt") == "gpt")
        #expect(ModelChoice.version("claude-fable-5-2") == "Fable 5.2")
    }

    @Test func mapsSavedModelsOntoTheChoices() {
        #expect(ModelChoice.models.map(\.label) == ["Fable 5.2", "Opus 5.5", "Sonnet 5.5", "Haiku 5.5"])
        #expect(ModelChoice.choice("opus") == "claude-opus-5-5")
        #expect(ModelChoice.choice("claude-sonnet-4-20250514") == "claude-sonnet-5-5")
        #expect(ModelChoice.choice("fable") == "claude-fable-5-2")
        #expect(ModelChoice.choice("") == "")
        #expect(ModelChoice.choice("gpt-5") == "gpt-5")
        #expect(ModelChoice.choice("opusx") == "opusx")
        #expect(ModelChoice.label("claude-opus-5-5") == "Opus 5.5")
        #expect(ModelChoice.label("opus") == "Opus 5.5")
        #expect(ModelChoice.label("") == "Claude’s default")
        #expect(ModelChoice.subagentLabel("claude-haiku-5-5") == "Haiku 5.5 subagents")
    }

    @Test func marksTheDefaultModelInEveryPicker() {
        let unloaded = ModelChoice.sessionChoices(defaultModel: nil)
        #expect(unloaded.contains { $0.value == "" })
        let opus = ModelChoice.sessionChoices(defaultModel: "claude-opus-5-5")
        #expect(opus.map(\.label) == ["Fable 5.2", "Opus 5.5 (default)", "Sonnet 5.5", "Haiku 5.5"])
        let alias = ModelChoice.sessionChoices(defaultModel: "sonnet")
        #expect(alias.first { $0.value == "claude-sonnet-5-5" }?.label == "Sonnet 5.5 (default)")
        let blank = ModelChoice.sessionChoices(defaultModel: "")
        #expect(blank.last == ModelChoice.accountDefault)
        let custom = ModelChoice.sessionChoices(defaultModel: "my-model")
        #expect(custom.last == ModelChoice(value: "", label: "my-model (default)"))
        #expect(ModelChoice.settingsChoices(current: "claude-opus-5-5").count == 5)
        #expect(ModelChoice.settingsChoices(current: "my-model").last?.value == "my-model")
        #expect(!ModelChoice.switchChoices(current: "claude-opus-5-5").contains { $0.value.isEmpty })
        #expect(ModelChoice.switchChoices(current: "").count == 4)
        #expect(ModelChoice.switchChoices(current: "my-model").last?.value == "my-model")
    }
}

@Suite struct RelativeTimeTests {
    let now = Date(timeIntervalSince1970: 1_800_000_000)
    var calendar: Calendar {
        var calendar = Calendar(identifier: .gregorian)
        calendar.timeZone = TimeZone(identifier: "UTC")!
        return calendar
    }

    @Test func formatsLikeMail() {
        let locale = Locale(identifier: "en_US")
        #expect(RelativeTime.short(now.addingTimeInterval(-20), now: now, calendar: calendar, locale: locale) == "now")
        #expect(RelativeTime.short(now.addingTimeInterval(-300), now: now, calendar: calendar, locale: locale) == "5m")
        #expect(RelativeTime.short(now.addingTimeInterval(-3 * 3600), now: now, calendar: calendar, locale: locale) == "3h")
        #expect(RelativeTime.short(now.addingTimeInterval(-86400), now: now, calendar: calendar, locale: locale) == "Yesterday")
        #expect(RelativeTime.short(now.addingTimeInterval(-3 * 86400), now: now, calendar: calendar, locale: locale).count == 3)
        #expect(RelativeTime.short(nil, now: now) == "")
    }

    @Test func formatsElapsedTime() {
        #expect(RelativeTime.elapsed(since: now.addingTimeInterval(-42), now: now) == "42s")
        #expect(RelativeTime.elapsed(since: now.addingTimeInterval(-125), now: now) == "2m 05s")
        #expect(RelativeTime.elapsed(since: now.addingTimeInterval(-3725), now: now) == "1h 02m")
    }
}
