package com.askrike.ent.kit

import kotlinx.coroutines.awaitCancellation
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.flow
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.jsonObject
import java.time.Instant
import java.util.Locale
import java.util.UUID
import kotlin.math.floor
import kotlin.math.sin
import kotlin.random.Random

/**
 * A canned server inside the app, the same one the iOS app uses: sessions that need answers, a working session,
 * sandboxes, routines, a Billing extension page and a 1,750-event transcript. Launch with the `demo` extra
 * (or `demo-signed-out`) to use it; no server or credentials are needed.
 */
class DemoTransport(private val start: Instant = Instant.now()) : HttpTransport {
    private val lock = Any()
    private val sent = mutableListOf<String>()
    private val sandboxStates = mutableMapOf("sb-web" to "running", "sb-data" to "running", "sb-old" to "stopped")
    private var answered = false
    private val pausedRoutines = mutableSetOf<String>()
    private val deletedRoutines = mutableSetOf<String>()
    private val createdRoutines = mutableListOf<String>()
    private var activeAccount = "acct-work"
    private var billingEmail = "demo@example.com"

    val sentMessages: List<String> get() = synchronized(lock) { sent.toList() }

    private fun stamp(minutesAgo: Double): String = Dates.format(start.minusMillis((minutesAgo * 60_000).toLong()))

    override suspend fun send(request: HttpRequest): HttpResponse {
        delay(120)
        val (status, body) = synchronized(lock) { route(request.method, request.path, request.body) }
        return HttpResponse(status, body.toByteArray())
    }

    override fun stream(request: HttpRequest): Flow<StreamChunk> = flow {
        val path = request.path
        emit(StreamChunk.Head(200))
        val text = if (path == "/api/v1/events") {
            ": connected\n\nevent: hello\ndata: {\"version\":\"demo\"}\n\n"
        } else {
            val session = path.split("/").filter { it.isNotEmpty() }.dropLast(1).lastOrNull()
            if (session != null) transcript(session).joinToString("") { "data: $it\n\n" } + "event: ready\ndata: {}\n\n" else ""
        }
        if (text.isNotEmpty()) emit(StreamChunk.Data(text.toByteArray()))
        awaitCancellation()
    }

    private fun json(body: ByteArray?): JsonObject? = try {
        body?.let { EntJson.parseToJsonElement(it.toString(Charsets.UTF_8)).jsonObject }
    } catch (_: Exception) {
        null
    }

    private fun JsonObject?.str(key: String): String? = (this?.get(key) as? JsonPrimitive)?.content

    private fun parts(path: String) = path.split("/").filter { it.isNotEmpty() }

    private fun route(method: String, path: String, body: ByteArray?): Pair<Int, String> {
        when (method to path) {
            "GET" to "/api/v1/status" ->
                return 200 to """{"version":"demo","setupRequired":false,"baseUrl":"https://demo.ent.invalid","previewDomain":"demo.ent.invalid","pages":[{"extension":"plans","id":"billing","title":"Billing","place":"settings","path":"/settings/x/plans/billing"}]}"""
            "GET" to "/api/v1/pages/plans/billing" -> return 200 to billingPage(billingEmail)
            "POST" to "/api/v1/pages/plans/billing/actions/upgrade" -> return 200 to """{"open":"https://demo.ent.invalid/checkout/pro"}"""
            "POST" to "/api/v1/pages/plans/billing/actions/save" -> {
                val values = json(body)?.get("values") as? JsonObject
                billingEmail = values.str("email") ?: ""
                return 200 to """{"message":"Saved. Receipts go to ${values.str("email") ?: "you"} from now on.","tone":"success"}"""
            }
            "POST" to "/api/v1/pages/plans/billing/actions/cancel" ->
                return 422 to """{"error":"Your plan renews tomorrow, so it can only be cancelled from the billing portal today.","link":{"label":"Open Billing Portal","href":"https://demo.ent.invalid/portal"}}"""
            "GET" to "/api/v1/me" -> return 200 to """{"id":"u-demo","login":"demo","name":"Demo User","admin":false}"""
            "GET" to "/api/v1/sandboxes" -> return 200 to "[" + listOf("sb-web", "sb-data", "sb-old").joinToString(",") { sandbox(it) } + "]"
            "GET" to "/api/v1/sessions" -> return 200 to "[" + sessions().joinToString(",") + "]"
            "POST" to "/api/v1/auth/device" ->
                return 200 to """{"code":"demo","userCode":"BCDF-GHJK-LMNP","verifyUrl":"https://demo.ent.invalid/device","expiresAt":"2099-01-01T00:00:00Z","intervalMs":1500}"""
            "POST" to "/api/v1/auth/device/poll" -> return 200 to """{"status":"pending"}"""
            "GET" to "/api/v1/tokens" -> return 200 to "[]"
            "GET" to "/api/v1/logins" -> return 200 to "[]"
            "GET" to "/api/v1/routines" -> return 200 to "[" + routines().joinToString(",") + "]"
            "POST" to "/api/v1/routines" -> {
                val title = json(body).str("title") ?: "New routine"
                val id = "rt-new-${createdRoutines.size}"
                val created = routine(id, title, "Every day at 09:00", 600.0, null)
                createdRoutines.add(created)
                return 201 to created
            }
            "GET" to "/api/v1/templates" ->
                return 200 to """[{"id":"tp-web","name":"web-stack","version":3,"state":"ready","sourceName":"web-app","size":"medium","cpus":4,"memoryMB":8192,"diskGB":50,"updatedAt":"${stamp(2000.0)}"}]"""
            "POST" to "/api/v1/templates" -> return 201 to """{"id":"tp-saving","name":"saved","version":1,"state":"saving"}"""
            "GET" to "/api/v1/sizes" ->
                return 200 to """[{"name":"small","cpus":2,"memoryMB":4096,"diskGB":30},{"name":"medium","cpus":4,"memoryMB":8192,"diskGB":50},{"name":"large","cpus":8,"memoryMB":16384,"diskGB":100}]"""
            "POST" to "/api/v1/sandboxes" -> return 201 to """{"id":"sb-new","name":"fresh-sandbox","state":"creating","size":"medium","ports":[]}"""
            "GET" to "/api/v1/integrations/claude/accounts" -> {
                val work = activeAccount == "acct-work"
                val personal = activeAccount == "acct-personal"
                return 200 to """[{"id":"acct-work","label":"Work","account":"demo@example.com","kind":"oauth","active":$work,"usage":{"status":"allowed","windows":[{"name":"five_hour","label":"5-hour limit","utilization":34,"resetsAt":"${stamp(-140.0)}"},{"name":"seven_day","label":"Weekly limit","utilization":71,"resetsAt":"${stamp(-4000.0)}"}]}},{"id":"acct-personal","label":"Personal","kind":"oauth","active":$personal,"usage":{"status":"allowed","windows":[{"name":"five_hour","label":"5-hour limit","utilization":5}]}}]"""
            }
            "GET" to "/api/v1/env" -> return 200 to """[{"key":"OPENAI_API_KEY","secret":true},{"key":"STRIPE_TEST_KEY","secret":true}]"""
            "PUT" to "/api/v1/env", "PUT" to "/api/v1/integrations/git" -> return 204 to ""
            "PUT" to "/api/v1/integrations/session-model" -> return 200 to """{"model":"opus"}"""
            "GET" to "/api/v1/integrations" ->
                return 200 to """{"github":{"configured":true,"installed":true,"account":"demo","accounts":["demo","acme"],"installUrl":"https://github.com/apps/ent/installations/new"},"sessionModel":{"model":"opus"},"git":{"name":"Demo User","email":"demo@example.com"}}"""
        }
        val p = parts(path)
        if (p.size >= 4 && p[2] == "routines") {
            val id = p[3]
            when (method to (if (p.size > 4) p[4] else "")) {
                "GET" to "runs" -> return 200 to "[" + runs(id).joinToString(",") + "]"
                "POST" to "run" -> return 201 to """{"id":"run-now","routineId":"$id","status":"queued","manual":true,"createdAt":"${stamp(0.0)}"}"""
                "PATCH" to "" -> {
                    val status = json(body).str("status") ?: "active"
                    if (status == "paused") pausedRoutines.add(id) else pausedRoutines.remove(id)
                    return 200 to (routines().firstOrNull { it.contains("\"id\":\"$id\"") } ?: "{}")
                }
                "DELETE" to "" -> {
                    deletedRoutines.add(id)
                    return 204 to ""
                }
                "GET" to "" -> return 200 to (routines().firstOrNull { it.contains("\"id\":\"$id\"") } ?: "{}")
            }
        }
        if (path.startsWith("/api/v1/integrations/claude/accounts/") && path.endsWith("/activate")) {
            activeAccount = p[5]
            return 204 to ""
        }
        if (p.size >= 4 && p[2] == "sandboxes") {
            val id = p[3]
            if (p.size == 4 && method == "GET") return 200 to sandbox(id)
            if (p.size == 5) {
                when {
                    method == "POST" && p[4] == "start" -> {
                        sandboxStates[id] = "running"
                        return 200 to sandbox(id)
                    }
                    method == "POST" && p[4] == "stop" -> {
                        sandboxStates[id] = "stopped"
                        return 200 to sandbox(id)
                    }
                    method == "GET" && p[4] == "sessions" -> return 200 to "[" + sessions().filter { it.contains("\"sandboxId\":\"$id\"") }.joinToString(",") + "]"
                    method == "GET" && p[4] == "folders" -> return 200 to """{"home":"/home/user","folders":["/home/user/web","/home/user/api"]}"""
                    method == "GET" && p[4] == "listening" -> return 200 to """[{"port":3000,"address":"0.0.0.0","process":"node"},{"port":5432,"address":"127.0.0.1","process":"postgres"}]"""
                    method == "GET" && p[4] == "login-requests" -> return 200 to "[]"
                    method == "GET" && p[4] == "stats" -> {
                        val cpu = Random.nextDouble(8.0, 42.0)
                        return 200 to """{"uptime":86400,"load1":0.4,"memTotalMB":8192,"memUsedMB":3120,"diskTotalGB":50,"diskUsedGB":18.4,"cpu":$cpu,"usage":${demoUsage(id)}}"""
                    }
                    (method == "POST" && (p[4] == "restart" || p[4] == "fork")) || method == "PATCH" -> return 200 to sandbox(id)
                    method == "POST" && p[4] == "ports" -> return 200 to """{"port":3000,"public":true,"url":"https://sb-web-3000.demo.ent.invalid"}"""
                    method == "POST" && p[4] == "sessions" -> return 201 to session("demo-new", id, "New session", 0.0, """"running":false,"starting":true""")
                }
            }
            if (p.size == 7 && p[4] == "ports" && p[6] == "url") return 200 to """{"url":"https://example.com/","expiresAt":"2099-01-01T00:00:00Z"}"""
            if (p.size >= 7 && p[4] == "sessions") {
                val action = if (p.size > 6) p[6] else ""
                when {
                    method == "GET" && action == "messages" -> return 200 to "[]"
                    method == "POST" && action == "messages" -> {
                        val text = json(body).str("text") ?: ""
                        sent.add(text)
                        val escaped = EntJson.encodeToString(kotlinx.serialization.json.JsonElement.serializer(), JsonPrimitive(text))
                        return 201 to """{"message":{"id":"m-${UUID.randomUUID()}","claudeId":"${p[5]}","sandboxId":"$id","text":$escaped,"status":"pending","mode":"queue"}}"""
                    }
                    method == "GET" && action == "prompt" -> {
                        if (p[5] == "demo-approve" && !answered) {
                            return 200 to """{"title":"Bash command","body":["rm -rf build && npm run build","Clean and rebuild the web app"],"question":"Do you want to proceed?","options":[{"label":"Yes","keys":["1"]},{"label":"Yes, and don't ask again for rm commands","keys":["2"]},{"label":"No, and tell Claude what to do differently","keys":["Escape"]}]}"""
                        }
                        return 200 to """{"options":[]}"""
                    }
                    method == "POST" && (action == "keys" || action == "input") -> {
                        if (p[5] == "demo-approve") answered = true
                        return 204 to ""
                    }
                    method == "POST" || method == "DELETE" -> return 204 to ""
                }
            }
        }
        return 404 to """{"error":"not found"}"""
    }

    private fun routine(id: String, title: String, describe: String, minutesAhead: Double, last: String?, status: String = "active", place: String = "web-app"): String {
        val shown = if (id in pausedRoutines) "paused" else status
        val next = if (shown == "active") """"nextFireAt":"${stamp(-minutesAhead)}",""" else ""
        val lastRun = last?.let { """"lastRun":$it,""" } ?: ""
        return """{"id":"$id","name":"$id","title":"$title","prompt":"$title. Report anything unusual.","status":"$shown","action":"start","placeName":"$place","timezone":"Europe/Stockholm","triggers":[{"id":"tg-$id","kind":"cron","describe":"$describe",$next"enabled":true}],"describe":"$describe","target":"→ in $place",$next$lastRun"runsToday":1,"createdBy":"user","updatedAt":"${stamp(60.0)}"}"""
    }

    private fun run(id: String, routine: String, status: String, outcome: String, summary: String, minutes: Double, session: String?): String {
        val ref = session?.let { ""","session":{"sandboxId":"sb-web","sandboxName":"web-app","claudeId":"$it","title":"$summary"}""" } ?: ""
        return """{"id":"$id","routineId":"$routine","status":"$status","outcome":"$outcome","summary":"$summary","createdAt":"${stamp(minutes)}","startedAt":"${stamp(minutes)}","finishedAt":"${stamp(minutes - 3)}"$ref}"""
    }

    private fun runs(routine: String) = listOf(
        run("run-3", routine, "succeeded", "pass", "All 214 tests passed", 70.0, "demo-done"),
        run("run-2", routine, "failed", "fail", "Checkout test timed out twice", 1510.0, "demo-working"),
        run("run-1", routine, "succeeded", "pass", "All 212 tests passed", 2950.0, null),
    )

    private fun routines(): List<String> {
        val list = listOf(
            routine("rt-tests", "Run the test suite", "Every day at 06:00", 420.0, run("run-3", "rt-tests", "succeeded", "pass", "All 214 tests passed", 70.0, "demo-done")),
            routine("rt-deps", "Update dependencies", "Mondays at 08:00", 3000.0, run("run-d", "rt-deps", "failed", "fail", "npm audit found 2 high issues", 9000.0, null)),
            routine("rt-digest", "Summarize failed runs", "Every 6 hours", 95.0, null, "active", "data-pipeline"),
            routine("rt-old", "Migrate the billing tables", "Once · Dec 2", 0.0, run("run-o", "rt-old", "succeeded", "pass", "Migration done", 17000.0, null), "done"),
        )
        return (list + createdRoutines).filter { item -> deletedRoutines.none { item.contains("\"id\":\"$it\"") } }
    }

    private fun sandbox(id: String): String {
        data class Spec(val name: String, val size: String, val cpus: Int, val memory: Int)
        val names = mapOf("sb-web" to Spec("web-app", "medium", 4, 8192), "sb-data" to Spec("data-pipeline", "large", 8, 16384), "sb-old" to Spec("prototype", "small", 2, 4096))
        val spec = names[id] ?: Spec(id, "small", 2, 4096)
        val current = sandboxStates[id] ?: "stopped"
        val ports = if (id == "sb-web") """[{"port":3000,"public":false,"url":"https://example.com/"}]""" else "[]"
        return """{"id":"$id","name":"${spec.name}","state":"$current","size":"${spec.size}","cpus":${spec.cpus},"memoryMB":${spec.memory},"diskGB":50,"repos":["acme/${spec.name}"],"ports":$ports,"createdAt":"${stamp(6000.0)}","updatedAt":"${stamp(30.0)}","admin":false}"""
    }

    private fun session(id: String, sandbox: String, title: String, minutes: Double, extra: String): String {
        val name = when (sandbox) { "sb-web" -> "web-app"; "sb-data" -> "data-pipeline"; else -> "prototype" }
        return """{"id":"$id","sandboxId":"$sandbox","sandboxName":"$name","title":"$title","cwd":"/home/user/$name","firstPrompt":"$title","model":"claude-opus-5-5","startedAt":"${stamp(minutes + 20)}","updatedAt":"${stamp(minutes)}","lastReplyAt":"${stamp(minutes)}","size":2048,$extra}"""
    }

    private fun sessions(): List<String> = listOf(
        session("demo-approve", "sb-web", "Clean rebuild before the release", 1.0,
            if (answered) """"running":true,"working":true""" else """"running":true,"waiting":true,"waitingFor":"Bash: rm -rf build && npm run build","unread":true"""),
        session("demo-question", "sb-data", "Choose a database for the ingest job", 4.0, """"running":true,"working":true,"lastMessage":"Which database should I use?""""),
        session("demo-working", "sb-web", "Fix the flaky checkout test", 0.2, """"running":true,"working":true,"lastMessage":"Running the test suite again with the retry removed.""""),
        session("demo-done", "sb-web", "Add dark mode to the settings page", 95.0, """"running":false,"lastMessage":"Dark mode is in. The settings page follows the system appearance and the toggle overrides it.""""),
        session("demo-long", "sb-web", "Refactor the billing module", 300.0, """"running":false,"lastMessage":"The billing module now has one entry point and every path is covered by tests.""""),
        session("demo-old", "sb-data", "Summarize last week's failed runs", 1500.0, """"running":false,"lastMessage":"Three runs failed, all on the same malformed CSV.""""),
    )

    private fun transcript(session: String): List<String> {
        val lines = mutableListOf<String>()
        fun add(id: String, minutes: Double, body: String) = lines.add("""{"id":"$id","time":"${stamp(minutes)}",$body}""")
        when (session) {
            "demo-long" -> return longTranscript(start)
            "demo-question" -> {
                add("q1", 6.0, """"kind":"user","text":"Set up the ingest job for the new events feed."""")
                add("q2", 5.8, """"kind":"assistant","text":"I'll look at the current pipeline first."""")
                add("q3", 5.6, """"kind":"tool_use","tool":"Glob","input":"{\"pattern\":\"pipeline/**/*.py\"}","toolUseId":"g1"""")
                add("q4", 5.5, """"kind":"tool_result","text":"pipeline/ingest.py\npipeline/schema.py","toolUseId":"g1"""")
                add("q5", 5.4, """"kind":"tool_use","tool":"Read","input":"{\"file_path\":\"/home/user/data-pipeline/pipeline/ingest.py\"}","toolUseId":"r1"""")
                add("q6", 5.3, """"kind":"tool_result","text":"import csv\n...","toolUseId":"r1"""")
                add("q7", 4.2, """"kind":"tool_use","tool":"AskUserQuestion","input":"{\"questions\":[{\"question\":\"Which database should the ingest job write to?\",\"header\":\"Database\",\"multiSelect\":false,\"options\":[{\"label\":\"Postgres\",\"description\":\"Already used by the API, easy joins\"},{\"label\":\"ClickHouse\",\"description\":\"Faster for wide event analytics\"},{\"label\":\"SQLite\",\"description\":\"Simplest, single file\"}]}]}","toolUseId":"ask1"""")
            }
            "demo-approve" -> {
                add("p1", 12.0, """"kind":"user","text":"Do a clean rebuild of the web app before we tag the release."""")
                add("p2", 11.0, """"kind":"assistant","text":"I'll clear the old build output and rebuild from scratch."""")
                add("p3", 2.0, """"kind":"tool_use","tool":"Bash","input":"{\"command\":\"rm -rf build && npm run build\",\"description\":\"Clean and rebuild the web app\"}","toolUseId":"b1"""")
            }
            else -> {
                add("w1", 30.0, """"kind":"user","text":"The checkout test fails about one run in five. Find out why and fix it."""")
                add("w2", 29.5, """"kind":"assistant","text":"I'll run it a few times to reproduce the failure, then read the test."""")
                add("w3", 29.0, """"kind":"tool_use","tool":"Bash","input":"{\"command\":\"for i in 1 2 3 4 5; do npm test -- checkout; done\",\"description\":\"Run the checkout test five times\"}","toolUseId":"t1"""")
                add("w4", 27.0, """"kind":"tool_result","text":"PASS\nPASS\nFAIL checkout.spec.ts › applies coupon\n  Timeout waiting for #total\nPASS\nPASS","toolUseId":"t1"""")
                add("w5", 26.5, """"kind":"tool_use","tool":"Read","input":"{\"file_path\":\"/home/user/web-app/tests/checkout.spec.ts\"}","toolUseId":"t2"""")
                add("w6", 26.4, """"kind":"tool_result","text":"test('applies coupon', async () => { ... })","toolUseId":"t2"""")
                add("w7", 25.0, """"kind":"assistant","text":"Found it. The test reads **#total** before the coupon request settles:\n\n```ts\nawait page.click('#apply')\nexpect(await page.textContent('#total')).toBe('$90')\n```\n\nThe fix is to wait for the response instead of a fixed delay:\n\n- wait for `/api/coupon` to answer\n- then assert on the total\n- remove the `retry: 2` workaround"""")
                add("w8", 24.0, """"kind":"tool_use","tool":"Edit","input":"{\"file_path\":\"/home/user/web-app/tests/checkout.spec.ts\",\"old_string\":\"retry: 2\",\"new_string\":\"\"}","toolUseId":"t3"""")
                add("w9", 23.9, """"kind":"tool_result","text":"The file was updated.","toolUseId":"t3"""")
                add("w10", 1.0, """"kind":"user","text":"Run it 20 times to be sure."""")
                add("w11", 0.5, """"kind":"tool_use","tool":"Bash","input":"{\"command\":\"for i in ${'$'}(seq 20); do npm test -- checkout || exit 1; done\",\"description\":\"Run the checkout test 20 times\"}","toolUseId":"t4"""")
            }
        }
        return lines
    }

    companion object {
        const val SERVER = "https://demo.ent.invalid"
        val credentials = Credentials(SERVER, "ent_demo", "demo")
        private const val USAGE_WINDOW = 3600.0

        fun demoUsage(seed: String, now: Instant = Instant.now()): String {
            val phase = (seed.sumOf { it.code } % 17).toDouble()
            val end = floor(now.epochSecond / 10.0) * 10
            val samples = mutableListOf<String>()
            var t = end - USAGE_WINDOW + 10
            while (t <= end) {
                val wave = sin(t / 420 + phase) * 0.5 + 0.5
                val burst = if (sin(t / 97 + phase * 2) > 0.92) 38.0 else 0.0
                val cpu = 6 + wave * 22 + burst
                val memory = 2900 + wave * 600
                samples.add(String.format(Locale.US, """{"t":%.0f,"cpu":%.1f,"memUsedMB":%.0f}""", t, cpu, memory))
                t += 10
            }
            return "[" + samples.joinToString(",") + "]"
        }

        fun billingPage(email: String): String = """
        {"extension":"plans","id":"billing","title":"Billing","sections":[
        {"title":"Credit","stats":[{"label":"Credit left","value":"$12.40","note":"About 31 hours on medium"},{"label":"Used this month","value":"$7.60"},{"label":"Renews","value":"Jan 1","tone":"warning","note":"Card ending 4242"}],"text":"Sandboxes use credit **while they run**. Stopped sandboxes are free.\n\n- Medium costs $0.40 an hour\n- Large costs $0.80 an hour"},
        {"title":"Plan","choices":[{"title":"Hobby","detail":"$10 a month","points":["2 sandboxes at once","Medium size"],"current":true},{"title":"Pro","detail":"$30 a month","points":["8 sandboxes at once","Every size","Priority support"],"action":{"id":"upgrade","label":"Upgrade to Pro","primary":true,"values":{"plan":"pro"}}}]},
        {"title":"Usage","note":"This month","table":{"columns":[{"label":"Sandbox"},{"label":"Size"},{"label":"Hours","numeric":true},{"label":"Cost","numeric":true}],"rows":[{"cells":["web-app","medium","12.5","$5.00"]},{"cells":["data-pipeline","large","3.0","$2.40"]},{"cells":["Total","","15.5","$7.60"],"strong":true}]}},
        {"title":"Receipts","fields":[{"name":"email","label":"Email","kind":"email","value":"$email","placeholder":"you@example.com","required":true},{"name":"company","label":"Company","placeholder":"Optional"}],"actions":[{"id":"save","label":"Save","primary":true}],"footnote":"Receipts are sent when a payment goes through."},
        {"title":"Cancel","tone":"error","text":"Your sandboxes keep running until your credit is used up.","actions":[{"id":"cancel","label":"Cancel Plan","danger":true,"confirm":"Cancel your plan at the end of this month?"}]}
        ]}
        """.trimIndent()

        fun longTranscript(start: Instant, turns: Int = 250): List<String> {
            val lines = mutableListOf<String>()
            var minute = turns * 2.0 + 300
            fun stamp(): String {
                minute -= 0.3
                return Dates.format(start.minusMillis((minute * 60_000).toLong()))
            }
            val files = listOf("billing/invoice.go", "billing/tax.go", "billing/refund.go", "api/handlers.go", "web/src/Checkout.tsx")
            for (turn in 0 until turns) {
                val file = files[turn % files.size]
                lines.add("""{"id":"L${turn}u","time":"${stamp()}","kind":"user","text":"Step ${turn + 1}: tidy up $file and keep the tests green."}""")
                lines.add("""{"id":"L${turn}a","time":"${stamp()}","kind":"assistant","text":"Working on **$file**. I'll read it, make the change and run `go test ./...`."}""")
                lines.add("""{"id":"L${turn}t1","time":"${stamp()}","kind":"tool_use","tool":"Read","input":"{\"file_path\":\"/home/user/web-app/$file\"}","toolUseId":"L${turn}r"}""")
                lines.add("""{"id":"L${turn}r1","time":"${stamp()}","kind":"tool_result","text":"package billing","toolUseId":"L${turn}r"}""")
                lines.add("""{"id":"L${turn}t2","time":"${stamp()}","kind":"tool_use","tool":"Bash","input":"{\"command\":\"go test ./...\",\"description\":\"Run the tests\"}","toolUseId":"L${turn}b"}""")
                lines.add("""{"id":"L${turn}r2","time":"${stamp()}","kind":"tool_result","text":"ok  billing 0.41s","toolUseId":"L${turn}b"}""")
                lines.add("""{"id":"L${turn}d","time":"${stamp()}","kind":"assistant","text":"Done with step ${turn + 1}.\n\n- moved the rounding into one helper\n- removed a duplicate branch\n\n```go\nfunc round(c int64) int64 { return (c + 50) / 100 * 100 }\n```"}""")
            }
            return lines
        }
    }
}
