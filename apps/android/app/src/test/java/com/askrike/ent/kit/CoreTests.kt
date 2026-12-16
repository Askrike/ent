package com.askrike.ent.kit

import com.askrike.ent.SessionAlert
import com.askrike.ent.SessionWatch
import kotlinx.coroutines.runBlocking
import kotlinx.serialization.builtins.ListSerializer
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import java.time.Instant
import java.time.ZoneOffset
import java.util.Locale

/** The iOS app's EntKit tests (ParsingTests, InboxTests), ported so both apps read the server the same way. */
object Fixture {
    fun text(name: String): String = Fixture::class.java.classLoader!!.getResource(name)!!.readText()
    fun sessions() = EntJson.decodeFromString(ListSerializer(ClaudeSession.serializer()), text("sessions.json"))
    fun sandboxes() = EntJson.decodeFromString(ListSerializer(Sandbox.serializer()), text("sandboxes.json"))
}

class SSEParserTests {
    @Test
    fun parsesEventsSplitAcrossChunks() {
        val parser = SSEParser()
        val text = ": connected\n\nevent: hello\ndata: {\"a\":1}\n\ndata: line one\ndata: line two\n\n"
        val messages = text.toByteArray().flatMap { parser.feed(byteArrayOf(it)) }
        assertEquals(listOf(SSEMessage("hello", "{\"a\":1}"), SSEMessage("message", "line one\nline two")), messages)
    }

    @Test
    fun handlesCarriageReturnsAndIds() {
        val messages = SSEParser().feed("id: 7\r\nevent: ping\r\ndata: {}\r\n\r\ndata:no-space\n\n".toByteArray())
        assertEquals(listOf(SSEMessage("ping", "{}", "7"), SSEMessage("message", "no-space", "7")), messages)
    }

    @Test
    fun ignoresBlocksWithoutData() {
        assertTrue(SSEParser().feed("event: earlier\n\n: comment\n\n".toByteArray()).isEmpty())
    }

    @Test
    fun keepsMultibyteCharactersSplitAcrossChunks() {
        val parser = SSEParser()
        val messages = "data: héllo ✓\n\n".toByteArray().flatMap { parser.feed(byteArrayOf(it)) }
        assertEquals("héllo ✓", messages.first().data)
    }
}

class DecodingTests {
    @Test
    fun decodesSandboxesLeniently() {
        val sandboxes = Fixture.sandboxes()
        assertEquals(3, sandboxes.size)
        assertEquals(SandboxState.Running, sandboxes[0].state)
        assertEquals(listOf(Port(3000, false, "https://sb1-3000.example.com")), sandboxes[0].ports)
        assertNotNull(sandboxes[0].updatedAt)
        assertTrue(sandboxes[1].repos.isEmpty())
        assertEquals(SandboxState.Unknown, sandboxes[2].state)
        assertNull(sandboxes[2].updatedAt)
    }

    @Test
    fun decodesSessions() {
        val sessions = Fixture.sessions()
        assertEquals(6, sessions.size)
        val first = sessions[0]
        assertTrue(first.working && first.running)
        assertEquals("claude-opus-5-5", first.model)
        assertEquals(1_797_224_404L, first.startedAt?.epochSecond)
        assertEquals("nightly", sessions[2].origin?.name)
    }

    @Test
    fun parsesGoNanosecondTimestamps() {
        assertNotNull(Dates.parse("2026-12-14T04:12:55.123456789Z"))
        assertNotNull(Dates.parse("2026-12-14T04:12:55+01:00"))
        assertNull(Dates.parse("yesterday"))
    }

    @Test
    fun roundTripsThroughTheCacheEncoding() {
        val sessions = Fixture.sessions()
        val serializer = ListSerializer(ClaudeSession.serializer())
        val again = EntJson.decodeFromString(serializer, EntJson.encodeToString(serializer, sessions))
        assertEquals(sessions, again)
    }

    @Test
    fun decodesPromptsAndUnknownKinds() {
        val prompt = EntJson.decodeFromString<SessionPrompt>("""{"title":"Bash command","question":"Do you want to proceed?","options":[{"label":"Yes","keys":["1"],"selected":true},{"label":"No","keys":["Escape"]}],"links":["https://claude.ai/oauth?redirect_uri=http%3A%2F%2Flocalhost%3A54545%2Fcallback"]}""")
        assertEquals(listOf("Yes", "No"), prompt.options.map { it.label })
        assertEquals(PromptOnScreen("Bash command", "Do you want to proceed?", listOf("Yes", "No")), prompt.onScreen)
        assertNotNull(prompt.signInLink)
        val event = EntJson.decodeFromString<SessionEvent>("""{"id":"x","time":"2026-12-14T05:00:04Z","kind":"thinking"}""")
        assertEquals(SessionEventKind.Unknown, event.kind)
    }

    @Test
    fun readsServerErrors() {
        assertEquals("sandbox is not running", APIClient.error(409, """{"error":"sandbox is not running"}""".toByteArray()).message)
        assertEquals("The server is unreachable right now.", APIClient.error(502, "<html>".toByteArray()).message)
    }

    @Test
    fun keepsTheBillingLinkOfAStartRefusal() {
        val error = APIClient.error(403, """{"error":"Your credit is used up.","code":"start_refused","link":{"label":"Add credit","href":"https://billing.example.com/credit"}}""".toByteArray())
        assertEquals("Your credit is used up.", error.message)
        assertEquals("start_refused", error.code)
        assertEquals("https://billing.example.com/credit", error.link?.url)
        assertEquals("Add credit", ShownError(error).link?.title)
    }

    @Test
    fun explainsAFullServerWithoutNamingMachines() {
        val error = APIClient.error(503, """{"error":"no worker can take this sandbox: gcp-n2 has 0 MB memory free"}""".toByteArray())
        assertTrue(error.message.startsWith("There's no room for a sandbox this size right now."))
        assertFalse(error.message.contains("gcp-n2"))
    }

    @Test
    fun readsTheServersSettingsLinks() {
        val status = EntJson.decodeFromString<ServerStatus>("""{"version":"1","setupRequired":false,"authenticated":true,"baseUrl":"https://ent.example.com","settingsLinks":[{"label":"Billing","href":"https://ent.example.com/x/billing/portal","description":"Plan, credit and invoices"}]}""")
        assertEquals("Billing", status.settingsLinks.first().title)
        assertEquals("Plan, credit and invoices", status.settingsLinks.first().detail)
        assertTrue(EntJson.decodeFromString<ServerStatus>("""{"version":"1"}""").settingsLinks.isEmpty())
    }

    @Test
    fun decodesRoutines() {
        val routines = EntJson.decodeFromString(ListSerializer(Routine.serializer()), Fixture.text("routines.json"))
        assertTrue(routines.isNotEmpty())
        assertTrue(routines.all { it.id.isNotEmpty() })
    }
}

class ServerURLTests {
    @Test
    fun normalizesWhatPeopleType() {
        assertEquals("https://ent.example.com", ServerURL.normalize("ent.example.com"))
        assertEquals("https://ent.example.com", ServerURL.normalize(" https://ent.example.com/ "))
        assertEquals("http://localhost:8080", ServerURL.normalize("localhost:8080"))
        assertEquals("https://ent.example.com/sessions", ServerURL.normalize("https://ent.example.com/sessions?x=1"))
        assertNull(ServerURL.normalize(""))
        assertNull(ServerURL.normalize("ftp://x.y"))
        assertEquals("https://ent.example.com", ServerURL.origin("https://ent.example.com/sessions"))
    }

    @Test
    fun buildsEscapedPaths() {
        val client = APIClient("https://ent.example.com", "ent_x", DemoTransport())
        val request = client.sessionEventsRequest(SessionKey("sb 1", "a/b"), 120)
        assertEquals("https://ent.example.com/api/v1/sandboxes/sb%201/sessions/a%2Fb/events?tail=120", request.url)
        assertEquals("Bearer ent_x", request.headers["Authorization"])
    }
}

class InboxTests {
    @Test
    fun sortsSessionsIntoSections() {
        val sessions = Fixture.sessions()
        val sections = Inbox.sections(sessions)
        assertEquals(listOf(InboxSection.Kind.NeedsYou, InboxSection.Kind.Working, InboxSection.Kind.Recent), sections.map { it.kind })
        assertEquals(listOf("s-waiting", "s-signin"), sections[0].sessions.map { it.id })
        assertEquals(listOf("s-working"), sections[1].sessions.map { it.id })
        assertEquals(listOf("s-idle"), sections[2].sessions.map { it.id })
        assertEquals(listOf("s-child"), Inbox.children(sessions[0], sessions).map { it.id })
        assertEquals(2, Inbox.badgeCount(sessions))
    }

    @Test
    fun searchesAcrossChildrenAndFields() {
        val sessions = Fixture.sessions()
        assertEquals(listOf("s-child"), Inbox.sections(sessions, query = "child").flatMap { it.sessions }.map { it.id })
        assertEquals(listOf("s-working"), Inbox.sections(sessions, query = "AUTH.GO").flatMap { it.sessions }.map { it.id })
        assertEquals(InboxSection.Kind.Archived, Inbox.sections(sessions, includeArchived = true).last().kind)
    }

    @Test
    fun describesSessions() {
        val sessions = Fixture.sessions()
        assertEquals("Write a README with sections", sessions[2].displayTitle)
        assertEquals("Allow Bash: rm -rf build?", sessions[1].preview)
        assertEquals("Sign in to example.com", sessions[5].preview)
        assertEquals("Looking at auth.go now", sessions[0].preview)
        assertEquals("~/web", sessions[0].folderName)
        assertEquals("Needs you", sessions[1].activity.label)
    }

    @Test
    fun ordersWorkingSessionsByStart() {
        val older = ClaudeSession("a", "s", "s", running = true, working = true, updatedAt = Instant.ofEpochSecond(500), startedAt = Instant.ofEpochSecond(100))
        val newer = ClaudeSession("b", "s", "s", running = true, working = true, updatedAt = Instant.ofEpochSecond(200), startedAt = Instant.ofEpochSecond(150))
        assertEquals(listOf("b", "a"), Inbox.sections(listOf(older, newer)).first().sessions.map { it.id })
    }

    @Test
    fun raisesAlertsOnTransitions() {
        val sessions = Fixture.sessions()
        val watch = SessionWatch.of(sessions)
        val before = watch.copy(activities = watch.activities + mapOf("sb1/s-waiting" to SessionActivity.Working.name, "sb1/s-idle" to SessionActivity.Working.name))
        val alerts = before.alerts(sessions)
        assertEquals(listOf(SessionAlert.Reason.NeedsYou, SessionAlert.Reason.Finished), alerts.map { it.reason })
        assertEquals("Claude needs you · alpha\nAllow Bash: rm -rf build?", alerts[0].body)
        assertTrue(SessionWatch.of(sessions).alerts(sessions).isEmpty())
    }

    @Test
    fun makesPlainPreviews() {
        assertEquals("Done\nSee the docs and code now", MarkdownText.plainText("## Done\nSee [the docs](https://x.y) and `code` **now**"))
    }
}

class RelativeTimeTests {
    private val now = Instant.ofEpochSecond(1_800_000_000)

    @Test
    fun formatsLikeMail() {
        fun short(seconds: Long) = RelativeTime.short(now.minusSeconds(seconds), now, ZoneOffset.UTC, Locale.US)
        assertEquals("now", short(20))
        assertEquals("5m", short(300))
        assertEquals("3h", short(3 * 3600))
        assertEquals("Yesterday", short(86400))
        assertEquals(3, short(3 * 86400).length)
        assertEquals("", RelativeTime.short(null, now))
    }

    @Test
    fun formatsElapsedTime() {
        assertEquals("42s", RelativeTime.elapsed(now.minusSeconds(42), now))
        assertEquals("2m 05s", RelativeTime.elapsed(now.minusSeconds(125), now))
        assertEquals("1h 02m", RelativeTime.elapsed(now.minusSeconds(3725), now))
    }
}

class DemoTests {
    @Test
    fun servesTheDemoAccount() = runBlocking {
        val client = APIClient(DemoTransport.SERVER, "ent_demo", DemoTransport())
        assertEquals(3, client.sandboxes().size)
        assertEquals(6, client.allSessions().size)
        assertEquals("Demo User", client.me().name)
        assertEquals(4, client.routines().size)
        assertEquals(1, client.status().pages.size)
    }
}
