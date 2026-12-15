import Foundation
import Testing
@testable import EntKit

@Suite struct SSEParserTests {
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
        #expect(error.message.hasPrefix("There's no room for a sandbox this size right now."))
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
