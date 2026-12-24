import Foundation
import Synchronization
#if canImport(FoundationNetworking)
import FoundationNetworking
#endif

public final class DemoTransport: HTTPTransport {
    public static let server = URL(string: "https://demo.ent.invalid")!
    public static let credentials = Credentials(server: server, token: "ent_demo", login: "demo")

    private struct State {
        var sent: [String] = []
        var sandboxStates: [String: String] = ["sb-web": "running", "sb-data": "running", "sb-old": "stopped"]
        var answered = false
        var pausedRoutines: Set<String> = []
        var deletedRoutines: Set<String> = []
        var createdRoutines: [String] = []
        var activeAccount = "acct-work"
        var billingEmail = "demo@example.com"
    }

    private let state = Mutex(State())
    private let start: Date

    public init(now: Date = Date()) {
        start = now
    }

    static func demoUsage(seed: String, now: Date = Date()) -> String {
        let phase = Double(seed.unicodeScalars.reduce(0) { $0 + Int($1.value) } % 17)
        let end = (now.timeIntervalSince1970 / 10).rounded(.down) * 10
        let samples = stride(from: end - Usage.window + 10, through: end, by: 10).map { t -> String in
            let wave = sin(t / 420 + phase) * 0.5 + 0.5
            let burst = sin(t / 97 + phase * 2) > 0.92 ? 38.0 : 0
            let cpu = 6 + wave * 22 + burst
            let memory = 2900 + wave * 600
            return String(format: #"{"t":%.0f,"cpu":%.1f,"memUsedMB":%.0f}"#, t, cpu, memory)
        }
        return "[" + samples.joined(separator: ",") + "]"
    }

    static func billingPage(saved email: String) -> String {
        #"""
        {"extension":"plans","id":"billing","title":"Billing","sections":[
        {"title":"Credit","stats":[{"label":"Credit left","value":"$12.40","note":"About 31 hours on medium"},{"label":"Used this month","value":"$7.60"},{"label":"Renews","value":"Jan 1","tone":"warning","note":"Card ending 4242"}],"text":"Sandboxes use credit **while they run**. Stopped sandboxes are free.\n\n- Medium costs $0.40 an hour\n- Large costs $0.80 an hour"},
        {"title":"Plan","choices":[{"title":"Hobby","detail":"$10 a month","points":["2 sandboxes at once","Medium size"],"current":true},{"title":"Pro","detail":"$30 a month","points":["8 sandboxes at once","Every size","Priority support"],"action":{"id":"upgrade","label":"Upgrade to Pro","primary":true,"values":{"plan":"pro"}}}]},
        {"title":"Usage","note":"This month","table":{"columns":[{"label":"Sandbox"},{"label":"Size"},{"label":"Hours","numeric":true},{"label":"Cost","numeric":true}],"rows":[{"cells":["web-app","medium","12.5","$5.00"]},{"cells":["data-pipeline","large","3.0","$2.40"]},{"cells":["Total","","15.5","$7.60"],"strong":true}]}},
        {"title":"Receipts","fields":[{"name":"email","label":"Email","kind":"email","value":"\#(email)","placeholder":"you@example.com","required":true},{"name":"company","label":"Company","placeholder":"Optional"}],"actions":[{"id":"save","label":"Save","primary":true}],"footnote":"Receipts are sent when a payment goes through."},
        {"title":"Cancel","tone":"error","text":"Your sandboxes keep running until your credit is used up.","actions":[{"id":"cancel","label":"Cancel Plan","danger":true,"confirm":"Cancel your plan at the end of this month?"}]}
        ]}
        """#
    }

    private func stamp(_ minutesAgo: Double) -> String {
        JSON.formatDate(start.addingTimeInterval(-minutesAgo * 60))
    }

    public func send(_ request: URLRequest) async throws -> (Data, HTTPURLResponse) {
        try await Task.sleep(for: .milliseconds(120))
        let method = request.httpMethod ?? "GET"
        let path = request.url?.path ?? ""
        let (status, body) = route(method, path, request.httpBody)
        return (Data(body.utf8), HTTPURLResponse(url: request.url!, statusCode: status, httpVersion: "HTTP/1.1", headerFields: ["Content-Type": "application/json"])!)
    }

    public func stream(_ request: URLRequest) -> AsyncThrowingStream<StreamChunk, any Error> {
        let path = request.url?.path ?? ""
        let response = HTTPURLResponse(url: request.url!, statusCode: 200, httpVersion: nil, headerFields: nil)!
        let lines: [String]
        if path == "/api/v1/events" {
            lines = [": connected\n\nevent: hello\ndata: {\"version\":\"demo\"}\n\n"]
        } else if let session = path.split(separator: "/").dropLast().last.map(String.init) {
            lines = [transcript(session).map { "data: \($0)\n\n" }.joined() + "event: ready\ndata: {}\n\n"]
        } else {
            lines = []
        }
        return AsyncThrowingStream { continuation in
            continuation.yield(.response(response))
            for line in lines { continuation.yield(.data(Data(line.utf8))) }
            let task = Task {
                try? await Task.sleep(for: .seconds(3600))
                continuation.finish()
            }
            continuation.onTermination = { _ in task.cancel() }
        }
    }

    private func route(_ method: String, _ path: String, _ body: Data?) -> (Int, String) {
        switch (method, path) {
        case ("GET", "/api/v1/status"):
            return (200, #"{"version":"demo","setupRequired":false,"baseUrl":"https://demo.ent.invalid","previewDomain":"demo.ent.invalid","pages":[{"extension":"plans","id":"billing","title":"Billing","place":"settings","path":"/settings/x/plans/billing"}]}"#)
        case ("GET", "/api/v1/pages/plans/billing"):
            return (200, DemoTransport.billingPage(saved: state.withLock { $0.billingEmail }))
        case ("POST", "/api/v1/pages/plans/billing/actions/upgrade"):
            return (200, #"{"open":"https://demo.ent.invalid/checkout/pro"}"#)
        case ("POST", "/api/v1/pages/plans/billing/actions/save"):
            let values = body.flatMap { try? JSONSerialization.jsonObject(with: $0) as? [String: Any] }?["values"] as? [String: String] ?? [:]
            state.withLock { $0.billingEmail = values["email"] ?? "" }
            return (200, #"{"message":"Saved. Receipts go to \#(values["email"] ?? "you") from now on.","tone":"success"}"#)
        case ("POST", "/api/v1/pages/plans/billing/actions/cancel"):
            return (422, #"{"error":"Your plan renews tomorrow, so it can only be cancelled from the billing portal today.","link":{"label":"Open Billing Portal","href":"https://demo.ent.invalid/portal"}}"#)
        case ("GET", "/api/v1/me"):
            return (200, #"{"id":"u-demo","login":"demo","name":"Demo User","admin":false}"#)
        case ("GET", "/api/v1/sandboxes"):
            return (200, "[" + ["sb-web", "sb-data", "sb-old"].map(sandbox).joined(separator: ",") + "]")
        case ("GET", "/api/v1/sessions"):
            return (200, "[" + sessions().joined(separator: ",") + "]")
        case ("POST", "/api/v1/auth/device"):
            return (200, #"{"code":"demo","userCode":"BCDF-GHJK-LMNP","verifyUrl":"https://demo.ent.invalid/device","expiresAt":"2099-01-01T00:00:00Z","intervalMs":1500}"#)
        case ("POST", "/api/v1/auth/device/poll"):
            return (200, #"{"status":"pending"}"#)
        case ("GET", "/api/v1/tokens"):
            return (200, "[]")
        case ("GET", "/api/v1/logins"):
            return (200, #"[{"id":"login-github","site":"github.com","username":"demo","hasTotp":true,"sandboxes":["sb-web"]}]"#)
        case ("GET", "/api/v1/routines"):
            return (200, "[" + routines().joined(separator: ",") + "]")
        case ("POST", "/api/v1/routines"):
            let title = body.flatMap { try? JSONSerialization.jsonObject(with: $0) as? [String: Any] }?["title"] as? String ?? "New routine"
            let id = "rt-new-\(state.withLock { $0.createdRoutines.count })"
            let created = routine(id: id, title: title, describe: "Every day at 09:00", minutesAhead: 600, last: nil)
            state.withLock { $0.createdRoutines.append(created) }
            return (201, created)
        case ("GET", "/api/v1/templates"):
            return (200, #"[{"id":"tp-web","name":"web-stack","version":3,"state":"ready","sourceName":"web-app","size":"medium","cpus":4,"memoryMB":8192,"diskGB":50,"updatedAt":"\#(stamp(2000))"}]"#)
        case ("POST", "/api/v1/templates"):
            return (201, #"{"id":"tp-saving","name":"saved","version":1,"state":"saving"}"#)
        case ("GET", "/api/v1/sizes"):
            return (200, #"[{"name":"small","cpus":2,"memoryMB":4096,"diskGB":30},{"name":"medium","cpus":4,"memoryMB":8192,"diskGB":50},{"name":"large","cpus":8,"memoryMB":16384,"diskGB":100}]"#)
        case ("POST", "/api/v1/sandboxes"):
            return (201, #"{"id":"sb-new","name":"fresh-sandbox","state":"creating","size":"medium","ports":[]}"#)
        case ("GET", "/api/v1/integrations/claude/accounts"):
            let active = state.withLock { $0.activeAccount }
            return (200, #"[{"id":"acct-work","label":"Work","account":"demo@example.com","kind":"oauth","active":\#(active == "acct-work"),"usage":{"status":"allowed","windows":[{"name":"five_hour","label":"5-hour limit","utilization":34,"resetsAt":"\#(stamp(-140))"},{"name":"seven_day","label":"Weekly limit","utilization":71,"resetsAt":"\#(stamp(-4000))"}]}},{"id":"acct-personal","label":"Personal","kind":"oauth","active":\#(active == "acct-personal"),"usage":{"status":"allowed","windows":[{"name":"five_hour","label":"5-hour limit","utilization":5}]}}]"#)
        case ("GET", "/api/v1/env"):
            return (200, #"[{"key":"OPENAI_API_KEY","secret":true},{"key":"STRIPE_TEST_KEY","secret":true}]"#)
        case ("PUT", "/api/v1/env"), ("PUT", "/api/v1/integrations/git"):
            return (204, "")
        case ("PUT", "/api/v1/integrations/session-model"):
            return (200, #"{"model":"opus"}"#)
        case ("GET", "/api/v1/integrations"):
            return (200, #"{"github":{"configured":true,"installed":true,"account":"demo","accounts":["demo","acme"],"installUrl":"https://github.com/apps/ent/installations/new"},"sessionModel":{"model":"opus"},"git":{"name":"Demo User","email":"demo@example.com"},"autoStop":{"autoStop":"4h","serverDefault":"never"}}"#)
        case ("PUT", "/api/v1/integrations/auto-stop"):
            return (200, #"{"autoStop":"4h","serverDefault":"never"}"#)
        case ("GET", "/api/v1/apps"):
            return (200, #"{"admin":false,"apps":[{"id":"linear","name":"Linear","auth":{"kind":"oauth"},"enabled":true,"ready":true,"connection":{"identity":"demo@example.com","status":"connected","tools":12}},{"id":"notion","name":"Notion","auth":{"kind":"oauth"},"enabled":true,"ready":true,"connection":{"status":"needs_reauth","tools":0}},{"id":"sentry","name":"Sentry","auth":{"kind":"oauth"},"enabled":true,"ready":true}]}"#)
        default:
            break
        }
        if parts(path).count >= 4, parts(path)[2] == "routines" {
            let id = parts(path)[3]
            switch (method, parts(path).count > 4 ? parts(path)[4] : "") {
            case ("GET", "runs"):
                return (200, "[" + runs(id).joined(separator: ",") + "]")
            case ("POST", "run"):
                return (201, #"{"id":"run-now","routineId":"\#(id)","status":"queued","manual":true,"createdAt":"\#(stamp(0))"}"#)
            case ("PATCH", ""):
                let status = body.flatMap { try? JSONSerialization.jsonObject(with: $0) as? [String: Any] }?["status"] as? String ?? "active"
                state.withLock { if status == "paused" { $0.pausedRoutines.insert(id) } else { $0.pausedRoutines.remove(id) } }
                return (200, routines().first { $0.contains("\"id\":\"\(id)\"") } ?? "{}")
            case ("DELETE", ""):
                state.withLock { _ = $0.deletedRoutines.insert(id) }
                return (204, "")
            case ("GET", ""):
                return (200, routines().first { $0.contains("\"id\":\"\(id)\"") } ?? "{}")
            default:
                break
            }
        }
        if path.hasPrefix("/api/v1/integrations/claude/accounts/"), path.hasSuffix("/activate") {
            let id = parts(path)[5]
            state.withLock { $0.activeAccount = id }
            return (204, "")
        }
        let parts = path.split(separator: "/").map(String.init)
        if parts.count >= 4, parts[2] == "sandboxes" {
            let id = parts[3]
            if parts.count == 4, method == "GET" { return (200, sandbox(id)) }
            if parts.count == 5 {
                switch (method, parts[4]) {
                case ("POST", "start"):
                    state.withLock { $0.sandboxStates[id] = "running" }
                    return (200, sandbox(id))
                case ("POST", "stop"):
                    state.withLock { $0.sandboxStates[id] = "stopped" }
                    return (200, sandbox(id))
                case ("GET", "sessions"):
                    return (200, "[" + sessions().filter { $0.contains("\"sandboxId\":\"\(id)\"") }.joined(separator: ",") + "]")
                case ("GET", "folders"):
                    return (200, #"{"home":"/home/user","folders":["/home/user/web","/home/user/api"]}"#)
                case ("GET", "listening"):
                    return (200, #"[{"port":3000,"address":"0.0.0.0","process":"node"},{"port":5432,"address":"127.0.0.1","process":"postgres"}]"#)
                case ("GET", "login-requests"):
                    return (200, "[]")
                case ("GET", "stats"):
                    let cpu = Double.random(in: 8...42)
                    return (200, #"{"uptime":86400,"load1":0.4,"memTotalMB":8192,"memUsedMB":3120,"diskTotalGB":50,"diskUsedGB":18.4,"cpu":\#(cpu),"usage":\#(Self.demoUsage(seed: id))}"#)
                case ("POST", "restart"), ("POST", "fork"), ("PATCH", _):
                    return (200, sandbox(id))
                case ("POST", "ports"):
                    return (200, #"{"port":3000,"public":true,"url":"https://sb-web-3000.demo.ent.invalid"}"#)
                case ("POST", "sessions"):
                    return (201, session(id: "demo-new", sandbox: id, title: "New session", minutes: 0, extra: #""running":false,"starting":true"#))
                default:
                    break
                }
            }
            if parts.count == 7, parts[4] == "ports", parts[6] == "url" {
                return (200, #"{"url":"https://example.com/","expiresAt":"2099-01-01T00:00:00Z"}"#)
            }
            if parts.count >= 7, parts[4] == "sessions" {
                switch (method, parts.count > 6 ? parts[6] : "") {
                case ("GET", "messages"):
                    return (200, "[]")
                case ("POST", "messages"):
                    let text = body.flatMap { try? JSONSerialization.jsonObject(with: $0) as? [String: Any] }?["text"] as? String ?? ""
                    state.withLock { $0.sent.append(text) }
                    return (201, #"{"message":{"id":"m-\#(UUID().uuidString)","claudeId":"\#(parts[5])","sandboxId":"\#(id)","text":"\#(text)","status":"pending","mode":"queue"}}"#)
                case ("GET", "prompt"):
                    if parts[5] == "demo-approve", !state.withLock({ $0.answered }) {
                        return (200, #"{"title":"Bash command","body":["rm -rf build && npm run build","Clean and rebuild the web app"],"question":"Do you want to proceed?","options":[{"label":"Yes","keys":["1"]},{"label":"Yes, and don't ask again for rm commands","keys":["2"]},{"label":"No, and tell Claude what to do differently","keys":["Escape"]}]}"#)
                    }
                    return (200, #"{"options":[]}"#)
                case ("POST", "keys"), ("POST", "input"):
                    if parts[5] == "demo-approve" { state.withLock { $0.answered = true } }
                    return (204, "")
                case ("POST", _), ("DELETE", _):
                    return (204, "")
                default:
                    break
                }
            }
        }
        return (404, #"{"error":"not found"}"#)
    }

    private func parts(_ path: String) -> [String] {
        path.split(separator: "/").map(String.init)
    }

    private func routine(id: String, title: String, describe: String, minutesAhead: Double, last: String?, status: String = "active", place: String = "web-app") -> String {
        let paused = state.withLock { $0.pausedRoutines.contains(id) }
        let shown = paused ? "paused" : status
        let next = shown == "active" ? #""nextFireAt":"\#(stamp(-minutesAhead))","# : ""
        let lastRun = last.map { #""lastRun":\#($0),"# } ?? ""
        return #"{"id":"\#(id)","name":"\#(id)","title":"\#(title)","prompt":"\#(title). Report anything unusual.","status":"\#(shown)","action":"start","placeName":"\#(place)","timezone":"Europe/Stockholm","triggers":[{"id":"tg-\#(id)","kind":"cron","describe":"\#(describe)",\#(next)"enabled":true}],"describe":"\#(describe)","target":"→ in \#(place)",\#(next)\#(lastRun)"runsToday":1,"createdBy":"user","updatedAt":"\#(stamp(60))"}"#
    }

    private func run(_ id: String, routine: String, status: String, outcome: String, summary: String, minutes: Double, session: String?) -> String {
        let ref = session.map { #","session":{"sandboxId":"sb-web","sandboxName":"web-app","claudeId":"\#($0)","title":"\#(summary)"}"# } ?? ""
        return #"{"id":"\#(id)","routineId":"\#(routine)","status":"\#(status)","outcome":"\#(outcome)","summary":"\#(summary)","createdAt":"\#(stamp(minutes))","startedAt":"\#(stamp(minutes))","finishedAt":"\#(stamp(minutes - 3))"\#(ref)}"#
    }

    private func runs(_ routine: String) -> [String] {
        [
            run("run-3", routine: routine, status: "succeeded", outcome: "pass", summary: "All 214 tests passed", minutes: 70, session: "demo-done"),
            run("run-2", routine: routine, status: "failed", outcome: "fail", summary: "Checkout test timed out twice", minutes: 1510, session: "demo-working"),
            run("run-1", routine: routine, status: "succeeded", outcome: "pass", summary: "All 212 tests passed", minutes: 2950, session: nil)
        ]
    }

    private func routines() -> [String] {
        let deleted = state.withLock { $0.deletedRoutines }
        let created = state.withLock { $0.createdRoutines }
        let list = [
            routine(id: "rt-tests", title: "Run the test suite", describe: "Every day at 06:00", minutesAhead: 420, last: run("run-3", routine: "rt-tests", status: "succeeded", outcome: "pass", summary: "All 214 tests passed", minutes: 70, session: "demo-done")),
            routine(id: "rt-deps", title: "Update dependencies", describe: "Mondays at 08:00", minutesAhead: 3000, last: run("run-d", routine: "rt-deps", status: "failed", outcome: "fail", summary: "npm audit found 2 high issues", minutes: 9000, session: nil)),
            routine(id: "rt-digest", title: "Summarize failed runs", describe: "Every 6 hours", minutesAhead: 95, last: nil, status: "active", place: "data-pipeline"),
            routine(id: "rt-old", title: "Migrate the billing tables", describe: "Once · Dec 2", minutesAhead: 0, last: run("run-o", routine: "rt-old", status: "succeeded", outcome: "pass", summary: "Migration done", minutes: 17000, session: nil), status: "done")
        ]
        return (list + created).filter { item in !deleted.contains { item.contains("\"id\":\"\($0)\"") } }
    }

    private func sandbox(_ id: String) -> String {
        let names = ["sb-web": ("web-app", "medium", 4, 8192), "sb-data": ("data-pipeline", "large", 8, 16384), "sb-old": ("prototype", "small", 2, 4096)]
        let (name, size, cpus, memory) = names[id] ?? (id, "small", 2, 4096)
        let current = state.withLock { $0.sandboxStates[id] } ?? "stopped"
        let ports = id == "sb-web" ? #"[{"port":3000,"public":false,"url":"https://example.com/"}]"# : "[]"
        return #"{"id":"\#(id)","name":"\#(name)","state":"\#(current)","size":"\#(size)","cpus":\#(cpus),"memoryMB":\#(memory),"diskGB":50,"repos":["acme/\#(name)"],"ports":\#(ports),"autoStopSeconds":14400,"autoStopFrom":"user","createdAt":"\#(stamp(6000))","updatedAt":"\#(stamp(30))","admin":false}"#
    }

    private func session(id: String, sandbox: String, title: String, minutes: Double, extra: String) -> String {
        let name = sandbox == "sb-web" ? "web-app" : sandbox == "sb-data" ? "data-pipeline" : "prototype"
        return #"{"id":"\#(id)","sandboxId":"\#(sandbox)","sandboxName":"\#(name)","title":"\#(title)","cwd":"/home/user/\#(name)","firstPrompt":"\#(title)","model":"claude-opus-5-5","startedAt":"\#(stamp(minutes + 20))","updatedAt":"\#(stamp(minutes))","lastReplyAt":"\#(stamp(minutes))","size":2048,\#(extra)}"#
    }

    private func sessions() -> [String] {
        let answered = state.withLock { $0.answered }
        return [
            session(id: "demo-approve", sandbox: "sb-web", title: "Clean rebuild before the release", minutes: 1, extra: answered ? #""running":true,"working":true"# : #""running":true,"waiting":true,"waitingFor":"Bash: rm -rf build && npm run build","unread":true"#),
            session(id: "demo-question", sandbox: "sb-data", title: "Choose a database for the ingest job", minutes: 4, extra: #""running":true,"working":true,"lastMessage":"Which database should I use?""#),
            session(id: "demo-working", sandbox: "sb-web", title: "Fix the flaky checkout test", minutes: 0.2, extra: #""running":true,"working":true,"lastMessage":"Running the test suite again with the retry removed.""#),
            session(id: "demo-done", sandbox: "sb-web", title: "Add dark mode to the settings page", minutes: 95, extra: #""running":false,"lastMessage":"Dark mode is in. The settings page follows the system appearance and the toggle overrides it.""#),
            session(id: "demo-long", sandbox: "sb-web", title: "Refactor the billing module", minutes: 300, extra: #""running":false,"lastMessage":"The billing module now has one entry point and every path is covered by tests.""#),
            session(id: "demo-old", sandbox: "sb-data", title: "Summarize last week's failed runs", minutes: 1500, extra: #""running":false,"lastMessage":"Three runs failed, all on the same malformed CSV.""#)
        ]
    }

    private func transcript(_ session: String) -> [String] {
        var lines: [String] = []
        func add(_ id: String, _ minutes: Double, _ body: String) {
            lines.append(#"{"id":"\#(id)","time":"\#(stamp(minutes))",\#(body)}"#)
        }
        switch session {
        case "demo-long":
            return DemoTransport.longTranscript(start: start)
        case "demo-question":
            add("q1", 6, #""kind":"user","text":"Set up the ingest job for the new events feed.""#)
            add("q2", 5.8, #""kind":"assistant","text":"I'll look at the current pipeline first.""#)
            add("q3", 5.6, #""kind":"tool_use","tool":"Glob","input":"{\"pattern\":\"pipeline/**/*.py\"}","toolUseId":"g1""#)
            add("q4", 5.5, #""kind":"tool_result","text":"pipeline/ingest.py\npipeline/schema.py","toolUseId":"g1""#)
            add("q5", 5.4, #""kind":"tool_use","tool":"Read","input":"{\"file_path\":\"/home/user/data-pipeline/pipeline/ingest.py\"}","toolUseId":"r1""#)
            add("q6", 5.3, #""kind":"tool_result","text":"import csv\n...","toolUseId":"r1""#)
            add("q7", 4.2, #""kind":"tool_use","tool":"AskUserQuestion","input":"{\"questions\":[{\"question\":\"Which database should the ingest job write to?\",\"header\":\"Database\",\"multiSelect\":false,\"options\":[{\"label\":\"Postgres\",\"description\":\"Already used by the API, easy joins\"},{\"label\":\"ClickHouse\",\"description\":\"Faster for wide event analytics\"},{\"label\":\"SQLite\",\"description\":\"Simplest, single file\"}]}]}","toolUseId":"ask1""#)
        case "demo-approve":
            add("p1", 12, #""kind":"user","text":"Do a clean rebuild of the web app before we tag the release.""#)
            add("p2", 11, #""kind":"assistant","text":"I'll clear the old build output and rebuild from scratch.""#)
            add("p3", 2, #""kind":"tool_use","tool":"Bash","input":"{\"command\":\"rm -rf build && npm run build\",\"description\":\"Clean and rebuild the web app\"}","toolUseId":"b1""#)
        default:
            add("w1", 30, #""kind":"user","text":"The checkout test fails about one run in five. Find out why and fix it.""#)
            add("w2", 29.5, #""kind":"assistant","text":"I'll run it a few times to reproduce the failure, then read the test.""#)
            add("w3", 29, #""kind":"tool_use","tool":"Bash","input":"{\"command\":\"for i in 1 2 3 4 5; do npm test -- checkout; done\",\"description\":\"Run the checkout test five times\"}","toolUseId":"t1""#)
            add("w4", 27, #""kind":"tool_result","text":"PASS\nPASS\nFAIL checkout.spec.ts › applies coupon\n  Timeout waiting for #total\nPASS\nPASS","toolUseId":"t1""#)
            add("w5", 26.5, #""kind":"tool_use","tool":"Read","input":"{\"file_path\":\"/home/user/web-app/tests/checkout.spec.ts\"}","toolUseId":"t2""#)
            add("w6", 26.4, #""kind":"tool_result","text":"test('applies coupon', async () => { ... })","toolUseId":"t2""#)
            add("w7", 25, #""kind":"assistant","text":"Found it. The test reads **#total** before the coupon request settles:\n\n```ts\nawait page.click('#apply')\nexpect(await page.textContent('#total')).toBe('$90')\n```\n\nThe fix is to wait for the response instead of a fixed delay:\n\n- wait for `/api/coupon` to answer\n- then assert on the total\n- remove the `retry: 2` workaround""#)
            add("w8", 24, #""kind":"tool_use","tool":"Edit","input":"{\"file_path\":\"/home/user/web-app/tests/checkout.spec.ts\",\"old_string\":\"retry: 2\",\"new_string\":\"\"}","toolUseId":"t3""#)
            add("w9", 23.9, #""kind":"tool_result","text":"The file was updated.","toolUseId":"t3""#)
            add("w10", 1, #""kind":"user","text":"Run it 20 times to be sure.""#)
            add("w11", 0.5, #""kind":"tool_use","tool":"Bash","input":"{\"command\":\"for i in $(seq 20); do npm test -- checkout || exit 1; done\",\"description\":\"Run the checkout test 20 times\"}","toolUseId":"t4""#)
        }
        return lines
    }

    static func longTranscript(start: Date, turns: Int = 250) -> [String] {
        var lines: [String] = []
        var minute = Double(turns) * 2 + 300
        func stamp() -> String {
            minute -= 0.3
            return JSON.formatDate(start.addingTimeInterval(-minute * 60))
        }
        let files = ["billing/invoice.go", "billing/tax.go", "billing/refund.go", "api/handlers.go", "web/src/Checkout.tsx"]
        for turn in 0..<turns {
            let file = files[turn % files.count]
            lines.append(#"{"id":"L\#(turn)u","time":"\#(stamp())","kind":"user","text":"Step \#(turn + 1): tidy up \#(file) and keep the tests green."}"#)
            lines.append(#"{"id":"L\#(turn)a","time":"\#(stamp())","kind":"assistant","text":"Working on **\#(file)**. I'll read it, make the change and run `go test ./...`."}"#)
            lines.append(#"{"id":"L\#(turn)t1","time":"\#(stamp())","kind":"tool_use","tool":"Read","input":"{\"file_path\":\"/home/user/web-app/\#(file)\"}","toolUseId":"L\#(turn)r"}"#)
            lines.append(#"{"id":"L\#(turn)r1","time":"\#(stamp())","kind":"tool_result","text":"package billing","toolUseId":"L\#(turn)r"}"#)
            lines.append(#"{"id":"L\#(turn)t2","time":"\#(stamp())","kind":"tool_use","tool":"Bash","input":"{\"command\":\"go test ./...\",\"description\":\"Run the tests\"}","toolUseId":"L\#(turn)b"}"#)
            lines.append(#"{"id":"L\#(turn)r2","time":"\#(stamp())","kind":"tool_result","text":"ok  billing 0.41s","toolUseId":"L\#(turn)b"}"#)
            lines.append(#"{"id":"L\#(turn)d","time":"\#(stamp())","kind":"assistant","text":"Done with step \#(turn + 1).\n\n- moved the rounding into one helper\n- removed a duplicate branch\n\n```go\nfunc round(c int64) int64 { return (c + 50) / 100 * 100 }\n```"}"#)
        }
        return lines
    }

    public var sentMessages: [String] {
        state.withLock { $0.sent }
    }
}
