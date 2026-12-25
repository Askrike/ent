import Foundation
import Testing
@testable import EntKit

@Suite struct SSEParserTests {
    @Test func opensBillingLinksOnTheSameServerInTheApp() throws {
        let server = URL(string: "https://ent.garden")!
        let ref = try #require(PageRef.link(URL(string: "https://ent.garden/settings/x/billing/billing")!, on: server))
        #expect(ref.extensionName == "billing")
        #expect(ref.page == "billing")
        #expect(ref.displayTitle == "Billing")
        #expect(ref.isSettings)
        #expect(PageRef.link(URL(string: "https://billing.ent.garden/settings/x/billing/billing")!, on: server) == nil)
        #expect(PageRef.link(URL(string: "https://ent.garden/settings/apps")!, on: server) == nil)
        #expect(PageRef.link(URL(string: "https://ent.garden:8443/settings/x/billing/billing")!, on: server) == nil)
        #expect(PageRef.link(URL(string: "http://usios.localhost:48300/settings/x/billing/billing")!, on: URL(string: "http://usios.localhost:48300")!) != nil)
    }

    @Test func decodesSizePricesAndTheServerDefault() throws {
        let json = #"[{"name":"small","cpus":2,"memoryMB":4096,"diskGB":30,"price":"$0.018/h","default":true},{"name":"medium","cpus":4,"memoryMB":8192,"diskGB":50,"price":"$0.036/h"}]"#
        let sizes = try JSON.decoder().decode([SandboxSize].self, from: Data(json.utf8))
        #expect(sizes.map(\.price) == ["$0.018/h", "$0.036/h"])
        #expect(SandboxSize.preferred(in: sizes) == "small")
        #expect(sizes[0].hint == "$0.018/h · Scripts and quick fixes")
        let plain = try JSON.decoder().decode([SandboxSize].self, from: Data(#"[{"name":"small","cpus":2,"memoryMB":4096,"diskGB":30},{"name":"medium","cpus":4,"memoryMB":8192,"diskGB":50}]"#.utf8))
        #expect(SandboxSize.preferred(in: plain) == "medium")
        #expect(plain[1].hint == "Most agent sessions")
        #expect(SandboxSize.preferred(in: []) == "medium")
        let cached = try JSON.decoder().decode([SandboxSize].self, from: JSON.encoder().encode(sizes))
        #expect(cached == sizes)
    }

    @Test func parsesEventsSplitAcrossChunks() {
        var parser = SSEParser()
        let text = ": connected\n\nevent: hello\ndata: {\"a\":1}\n\ndata: line one\ndata: line two\n\n"
        var messages: [SSEMessage] = []
        for byte in Data(text.utf8) {
            messages += parser.feed(Data([byte]))
        }
        #expect(messages == [
            SSEMessage(event: "hello", data: "{\"a\":1}"),
            SSEMessage(event: "message", data: "line one\nline two")
        ])
    }

    @Test func handlesCarriageReturnsAndIds() {
        var parser = SSEParser()
        let messages = parser.feed(Data("id: 7\r\nevent: ping\r\ndata: {}\r\n\r\ndata:no-space\n\n".utf8))
        #expect(messages == [SSEMessage(event: "ping", data: "{}", id: "7"), SSEMessage(event: "message", data: "no-space", id: "7")])
    }

    @Test func ignoresBlocksWithoutData() {
        var parser = SSEParser()
        #expect(parser.feed(Data("event: earlier\n\n: comment\n\n".utf8)).isEmpty)
    }

    @Test func keepsMultibyteCharactersSplitAcrossChunks() {
        var parser = SSEParser()
        let bytes = Array("data: héllo ✓\n\n".utf8)
        var messages: [SSEMessage] = []
        for index in bytes.indices {
            messages += parser.feed(Data([bytes[index]]))
        }
        #expect(messages.first?.data == "héllo ✓")
    }
}

@Suite struct DecodingTests {
    @Test func decodesSandboxesLeniently() throws {
        let sandboxes = try Fixture.decode([Sandbox].self, "sandboxes.json")
        #expect(sandboxes.count == 3)
        #expect(sandboxes[0].state == .running)
        #expect(sandboxes[0].ports == [Port(port: 3000, isPublic: false, url: "https://sb1-3000.example.com")])
        #expect(sandboxes[0].updatedAt != nil)
        #expect(sandboxes[1].repos.isEmpty)
        #expect(sandboxes[2].state == .unknown)
        #expect(sandboxes[2].updatedAt == nil)
    }

    @Test func decodesSessions() throws {
        let sessions = try Fixture.decode([ClaudeSession].self, "sessions.json")
        #expect(sessions.count == 6)
        let first = sessions[0]
        #expect(first.working && first.running)
        #expect(first.model == "claude-opus-5-5")
        #expect(first.startedAt.map { Int($0.timeIntervalSince1970) } == 1_797_224_404)
        #expect(sessions[2].origin?.name == "nightly")
    }

    @Test func parsesGoNanosecondTimestamps() {
        let date = JSON.parseDate("2026-12-14T04:12:55.123456789Z")
        #expect(date != nil)
        #expect(JSON.parseDate("2026-12-14T04:12:55+01:00") != nil)
        #expect(JSON.parseDate("yesterday") == nil)
    }

    @Test func roundTripsThroughTheCacheEncoding() throws {
        let sessions = try Fixture.decode([ClaudeSession].self, "sessions.json")
        let data = try JSON.encoder().encode(sessions)
        let again = try JSON.decoder().decode([ClaudeSession].self, from: data)
        #expect(again == sessions)
    }

    @Test func decodesPromptsAndUnknownKinds() throws {
        let prompt = try JSON.decoder().decode(SessionPrompt.self, from: Data(#"{"title":"Bash command","question":"Do you want to proceed?","options":[{"label":"Yes","keys":["1"],"selected":true},{"label":"No","keys":["Escape"]}],"links":["https://claude.ai/oauth?redirect_uri=http%3A%2F%2Flocalhost%3A54545%2Fcallback"]}"#.utf8))
        #expect(prompt.options.map(\.label) == ["Yes", "No"])
        #expect(prompt.onScreen == PromptOnScreen(title: "Bash command", question: "Do you want to proceed?", options: ["Yes", "No"]))
        #expect(prompt.signInLink != nil)
        let event = try JSON.decoder().decode(SessionEvent.self, from: Data(#"{"id":"x","time":"2026-12-14T05:00:04Z","kind":"thinking"}"#.utf8))
        #expect(event.kind == .unknown)
    }

    @Test func readsServerErrors() {
        let error = APIClient.error(status: 409, data: Data(#"{"error":"sandbox is not running"}"#.utf8))
        #expect(error.message == "sandbox is not running")
        #expect(APIClient.error(status: 502, data: Data("<html>".utf8)).message == "The server is unreachable right now.")
        #expect(APIClient.error(status: 500, data: Data("<!DOCTYPE html><html><body>Internal Server Error</body></html>".utf8)).message == "The ent server had a problem (500). Try again in a moment.")
        #expect(APIClient.error(status: 500, data: Data(String(repeating: "x", count: 301).utf8)).message == "The ent server had a problem (500). Try again in a moment.")
        #expect(APIClient.error(status: 400, data: Data("name is required\n".utf8)).message == "name is required")
    }
}

@Suite struct ServerURLTests {
    @Test func normalizesWhatPeopleType() {
        #expect(ServerURL.normalize("ent.example.com")?.absoluteString == "https://ent.example.com")
        #expect(ServerURL.normalize(" https://ent.example.com/ ")?.absoluteString == "https://ent.example.com")
        #expect(ServerURL.normalize("localhost:8080")?.absoluteString == "http://localhost:8080")
        #expect(ServerURL.normalize("https://ent.example.com/sessions?x=1")?.absoluteString == "https://ent.example.com/sessions")
        #expect(ServerURL.normalize("") == nil)
        #expect(ServerURL.normalize("ftp://x.y") == nil)
        #expect(ServerURL.origin(URL(string: "https://ent.example.com/sessions")!).absoluteString == "https://ent.example.com")
    }

    @Test func parsesSessionLinks() {
        let link = SessionLink.parse(URL(string: "https://ent.example.com/sandboxes/alpha/sessions/abc-123")!)
        #expect(link?.sandboxName == "alpha")
        #expect(link?.sessionId == "abc-123")
        #expect(SessionLink.parse(URL(string: "https://ent.example.com/sandboxes/alpha")!) == nil)
    }

    @Test func buildsEscapedPaths() {
        let client = APIClient(baseURL: URL(string: "https://ent.example.com")!, token: "ent_x", transport: MockTransport())
        let request = try? client.sessionEventsRequest(SessionKey(sandboxId: "sb 1", sessionId: "a/b"), tail: 120)
        #expect(request?.url?.absoluteString == "https://ent.example.com/api/v1/sandboxes/sb%201/sessions/a%2Fb/events?tail=120")
        #expect(request?.value(forHTTPHeaderField: "Authorization") == "Bearer ent_x")
    }
}

@Suite struct MarkdownTests {
    @Test func splitsBlocks() {
        let source = """
        # Title
        Some **bold** text
        continues here.

        - one
        - [x] done
          more of done
        1. first

        ```swift
        let x = 1

        print(x)
        ```
        > quoted
        ---
        | a | b |
        |---|---|
        | 1 | 2 |
        """
        #expect(Markdown.blocks(source) == [
            .heading(level: 1, text: "Title"),
            .paragraph("Some **bold** text\ncontinues here."),
            .bullet(depth: 0, marker: "•", text: "one"),
            .bullet(depth: 0, marker: "☑", text: "done\nmore of done"),
            .bullet(depth: 0, marker: "1.", text: "first"),
            .code(language: "swift", text: "let x = 1\n\nprint(x)"),
            .quote("quoted"),
            .rule,
            .table(rows: [["a", "b"], ["1", "2"]])
        ])
    }

    @Test func closesUnterminatedFences() {
        #expect(Markdown.blocks("```\nopen") == [.code(language: "", text: "open")])
    }

    @Test func makesPlainPreviews() {
        #expect(Markdown.plainText("## Done\nSee [the docs](https://x.y) and `code` **now**") == "Done\nSee the docs and code now")
    }
}

@Suite struct APIErrorTests {
    @Test func keepsTheBillingLinkOfAStartRefusal() {
        let body = #"{"error":"Your credit is used up.","code":"start_refused","link":{"label":"Add credit","href":"https://billing.example.com/credit"}}"#
        let error = APIClient.error(status: 403, data: Data(body.utf8))
        #expect(error.message == "Your credit is used up.")
        #expect(error.code == "start_refused")
        #expect(error.link?.url?.absoluteString == "https://billing.example.com/credit")
        let shown = ShownError(error)
        #expect(shown.link?.title == "Add credit")
    }

    @Test func explainsAFullServerWithoutNamingMachines() {
        let body = #"{"error":"no worker can take this sandbox: gcp-n2 has 0 MB memory free; ent-worker-2 has 51 GB disk free"}"#
        let error = APIClient.error(status: 503, data: Data(body.utf8))
        #expect(error.message.hasPrefix("There’s no room for a sandbox this size right now."))
        #expect(!error.message.contains("gcp-n2"))
    }

    @Test func readsTheServersSettingsLinks() throws {
        let body = #"{"version":"1","setupRequired":false,"authenticated":true,"baseUrl":"https://ent.example.com","settingsLinks":[{"label":"Billing","href":"https://ent.example.com/x/billing/portal","description":"Plan, credit and invoices"}]}"#
        let status = try JSON.decoder().decode(ServerStatus.self, from: Data(body.utf8))
        #expect(status.settingsLinks.first?.title == "Billing")
        #expect(status.settingsLinks.first?.detail == "Plan, credit and invoices")
        let plain = try JSON.decoder().decode(ServerStatus.self, from: Data(#"{"version":"1"}"#.utf8))
        #expect(plain.settingsLinks.isEmpty)
    }

    @Test func explainsWhyASandboxStopped() throws {
        let credit = try JSON.decoder().decode(Sandbox.self, from: Data(#"{"id":"s1","name":"web","state":"stopped","stopReason":"Stopped when your credit ran out; add funds in Settings → Billing"}"#.utf8))
        #expect(credit.stopNote == "Stopped when your credit ran out; add funds in Settings → Billing. Start it to pick up where it left off.")
        let suspended = try JSON.decoder().decode(Sandbox.self, from: Data(#"{"id":"s2","name":"web","state":"stopped","stopReason":"the account was suspended"}"#.utf8))
        #expect(suspended.stopNote?.hasPrefix("The account was suspended.") == true)
        let running = try JSON.decoder().decode(Sandbox.self, from: Data(#"{"id":"s3","name":"web","state":"running","stopReason":"old"}"#.utf8))
        #expect(running.stopNote == nil)
    }

    @Test func dropsLinksThatAreNotWeb() {
        let body = #"{"error":"No.","link":{"label":"Run","href":"javascript:alert(1)"}}"#
        #expect(APIClient.error(status: 403, data: Data(body.utf8)).link == nil)
        #expect(ShownError(APIError(status: 403, message: "This ent account is suspended.")).link == nil)
    }
}

@Suite struct PageDecodingTests {
    @Test func listsOnlySettingsPagesFromStatus() throws {
        let body = #"{"version":"1","pages":[{"extension":"plans","id":"billing","title":"Billing","place":"settings","path":"/settings/x/plans/billing"},{"extension":"plans","id":"customers","title":"Customers","place":"admin"},{"extension":"plans","id":"usage","place":"settings"},{"id":"orphan","place":"settings"}]}"#
        let status = try JSON.decoder().decode(ServerStatus.self, from: Data(body.utf8))
        #expect(status.pages.count == 4)
        let settings = status.pages.filter(\.isSettings)
        #expect(settings.map(\.id) == ["plans/billing", "plans/usage"])
        #expect(settings[1].displayTitle == "usage")
        let plain = try JSON.decoder().decode(ServerStatus.self, from: Data(#"{"version":"1","pages":null}"#.utf8))
        #expect(plain.pages.isEmpty)
    }

    @Test func decodesAFullPage() throws {
        let body = #"""
        {"extension":"plans","id":"billing","title":"Billing","sections":[
        {"title":"Credit","note":"Updated hourly","tone":"warning","text":"Use **credit**.\n\n- one\n- two","stats":[{"label":"Left","value":"$4","note":"low","tone":"error"}],"footnote":"Taxes included."},
        {"table":{"columns":[{"label":"Sandbox"},{"label":"Size"},{"label":"Hours","numeric":true}],"rows":[{"cells":["web","medium","12"],"href":"https://ent.example.com/sandboxes/web"},{"cells":["Total","","12"],"strong":true}],"empty":"No usage yet."}},
        {"choices":[{"title":"Pro","detail":"$30","points":["8 sandboxes"],"current":false,"action":{"id":"upgrade","label":"Upgrade","primary":true,"values":{"plan":"pro"}}},{"title":"Hobby","current":true}]},
        {"fields":[{"name":"email","label":"Email","kind":"email","value":"a@b.c","required":true},{"name":"seats","label":"Seats","kind":"number"},{"name":"note","label":"Note","kind":"rich"}],"actions":[{"id":"save","label":"Save","primary":true},{"id":"leave","label":"Leave","danger":true,"disabled":true,"confirm":"Sure?"}]}
        ]}
        """#
        let page = try JSON.decoder().decode(Page.self, from: Data(body.utf8))
        #expect(page.extensionName == "plans" && page.page == "billing" && page.title == "Billing")
        #expect(page.sections.count == 4)
        let credit = page.sections[0]
        #expect(credit.tone == .warning && credit.note == "Updated hourly" && credit.footnote == "Taxes included.")
        #expect(credit.stats == [PageStat(label: "Left", value: "$4", note: "low", tone: .error)])
        #expect(credit.table == nil && credit.choices.isEmpty && credit.fields.isEmpty && credit.actions.isEmpty)
        let table = try #require(page.sections[1].table)
        #expect(table.empty == "No usage yet.")
        #expect(table.title(table.rows[0]) == "web")
        #expect(table.details(table.rows[0]) == [PageTable.Cell(label: "Size", value: "medium")])
        #expect(table.figures(table.rows[0]) == [PageTable.Cell(label: "Hours", value: "12")])
        #expect(table.details(table.rows[1]).isEmpty)
        #expect(table.spoken(table.rows[0]) == "web, Size: medium, Hours: 12")
        #expect(table.rows[0].url?.host == "ent.example.com")
        #expect(table.rows[1].strong && table.rows[1].url == nil)
        let choices = page.sections[2].choices
        #expect(choices[0].action?.values == ["plan": "pro"])
        #expect(choices[1].current && choices[1].action == nil && choices[1].points.isEmpty)
        let fields = page.sections[3].fields
        #expect(fields.map(\.kind) == [.email, .number, .text])
        #expect(fields[0].required && fields[0].value == "a@b.c")
        let actions = page.sections[3].actions
        #expect(actions[1] == PageAction(id: "leave", label: "Leave", danger: true, disabled: true, confirm: "Sure?"))
    }

    @Test func toleratesMissingAndBrokenParts() throws {
        let body = #"{"sections":[{"tone":"loud","stats":[{"value":"3"}],"fields":[{"label":"No name"},{"name":"ok"}],"actions":[{"label":"No id"},{"id":"go"}],"choices":[{"title":"Bad action","action":{"label":"x"}}],"table":{"rows":[{"href":"javascript:alert(1)"}]}},{}]}"#
        let page = try JSON.decoder().decode(Page.self, from: Data(body.utf8))
        #expect(page.title.isEmpty && page.sections.count == 2)
        let section = page.sections[0]
        #expect(section.tone == PageTone.none)
        #expect(section.stats == [PageStat(label: "", value: "3")])
        #expect(section.fields.map(\.name) == ["ok"])
        #expect(section.fields[0].title == "ok" && section.fields[0].kind == .text)
        #expect(section.actions.map(\.id) == ["go"])
        #expect(section.actions[0].title == "go")
        #expect(section.choices.count == 1 && section.choices[0].action == nil)
        #expect(section.table?.columns.isEmpty == true)
        #expect(section.table?.rows.first?.cells.isEmpty == true)
        #expect(section.table?.rows.first?.url == nil)
        #expect(page.sections[1] == PageSection())
        let empty = try JSON.decoder().decode(Page.self, from: Data(#"{"sections":null}"#.utf8))
        #expect(empty.sections.isEmpty)
    }

    @Test func checksFieldValuesLikeTheDesktopApp() {
        let email = PageField(name: "email", label: "Email", kind: .email, required: true)
        #expect(email.problem("  ") == "Email is required.")
        #expect(email.problem("a@b.c") == nil)
        #expect(email.problem("@b.c") == "Email needs an email address.")
        #expect(email.problem("a b@c") == "Email needs an email address.")
        let seats = PageField(name: "seats", label: "", kind: .number)
        #expect(seats.problem("") == nil)
        #expect(seats.problem("2.5") == nil)
        #expect(seats.problem("two") == "This field needs a number.")
        #expect(PageField(name: "note", label: "Note").problem("anything") == nil)
    }

    @Test func readsActionResults() throws {
        let open = try JSON.decoder().decode(PageActionResult.self, from: Data(#"{"open":"https://pay.example.com/c/1"}"#.utf8))
        #expect(open.openURL?.host == "pay.example.com" && open.message.isEmpty && open.tone == PageTone.none)
        let message = try JSON.decoder().decode(PageActionResult.self, from: Data(#"{"message":"Saved.","tone":"success","open":"ftp://x"}"#.utf8))
        #expect(message.message == "Saved." && message.tone == .success && message.openURL == nil)
        let refused = APIClient.error(status: 422, data: Data(#"{"error":"Not today.","link":{"label":"Open Portal","href":"https://ent.example.com/portal"}}"#.utf8))
        #expect(refused.message == "Not today.")
        #expect(refused.link?.title == "Open Portal")
    }

    @Test func marksAClaudeSignInThatClaudeRejectsAsSignedOut() throws {
        let json = #"[{"id":"a","label":"Work","active":true,"usage":{"status":"unauthorized","error":"Claude no longer accepts this sign-in."}},{"id":"b","label":"Home","usage":{"status":"ok","windows":[]}}]"#
        let accounts = try JSON.decoder().decode([ClaudeAccount].self, from: Data(json.utf8))
        #expect(accounts.map(\.signedOut) == [true, false])
    }

    @Test func explainsAnOfflineMachineWithoutNamingIt() throws {
        let running = try JSON.decoder().decode(Sandbox.self, from: Data(#"{"id":"a","name":"box","state":"running","workerOffline":true,"nodeName":"gcp-n2"}"#.utf8))
        let stopped = try JSON.decoder().decode(Sandbox.self, from: Data(#"{"id":"b","name":"box","state":"stopped","workerOffline":true}"#.utf8))
        let fine = try JSON.decoder().decode(Sandbox.self, from: Data(#"{"id":"c","name":"box","state":"running"}"#.utf8))
        #expect(running.offlineNote?.hasSuffix("cannot be reached. It comes back when the machine reconnects.") == true)
        #expect(running.offlineNote?.contains("gcp-n2") == false)
        #expect(stopped.offlineNote?.contains("cannot start, move or be copied") == true)
        #expect(fine.offlineNote == nil)
        #expect(running.statusLabel == "Worker offline")
        #expect(stopped.statusLabel == "Worker offline")
        #expect(fine.statusLabel == "Running")
    }

    @Test func showsAQuestionOnTheTerminalAsTheQuestionCard() throws {
        let ask = try JSON.decoder().decode(SessionPrompt.self, from: Data(#"{"title":"Ask · Database","question":"Which database?","options":[{"key":"1","label":"Postgres","detail":"Relational"},{"key":"2","label":"SQLite"},{"key":"3","label":"Type something."},{"label":"Cancel","keys":["Escape"]}]}"#.utf8))
        #expect(ask.showsAsQuestionCard)
        #expect(ask.questionHeader == "Database")
        #expect(ask.questionChoices.map(\.label) == ["Postgres", "SQLite"])
        #expect(ask.typedOption?.label == "Type something.")
        let many = try JSON.decoder().decode(SessionPrompt.self, from: Data(#"{"title":"Ask · Tools","question":"Which ones?","options":[{"key":"1","label":"[ ] Lint"},{"key":"2","label":"[ ] Test"}]}"#.utf8))
        #expect(!many.showsAsQuestionCard)
        let bash = try JSON.decoder().decode(SessionPrompt.self, from: Data(#"{"title":"Bash command","question":"Do you want to proceed?","options":[{"key":"1","label":"Yes"}]}"#.utf8))
        #expect(!bash.showsAsQuestionCard)
        #expect(bash.questionHeader == "")
    }
}
