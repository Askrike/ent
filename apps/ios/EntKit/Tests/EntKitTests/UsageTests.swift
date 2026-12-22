import Foundation
import Testing
@testable import EntKit

@MainActor
@Suite struct UsageTests {
    let server = URL(string: "https://ent.example.com")!
    let now = Date(timeIntervalSince1970: 1_800_000_000)

    func account(_ transport: MockTransport) -> Account {
        Account(credentials: Credentials(server: server, token: "ent_test", login: "octo"), transport: transport, cache: temporaryCache())
    }

    func sandbox(_ id: String, _ state: SandboxState, cpus: Int = 0, memoryMB: Int = 0) -> Sandbox {
        var sandbox = Sandbox(id: id, name: id, state: state)
        sandbox.cpus = cpus
        sandbox.memoryMB = memoryMB
        return sandbox
    }

    @Test func mergesNewSamplesAndDropsOldOnes() {
        let t = now.timeIntervalSince1970
        let existing = [UsageSample(t: t - 4000, cpu: 1, memUsedMB: 1), UsageSample(t: t - 20, cpu: 2, memUsedMB: 2)]
        let incoming = [UsageSample(t: t - 20, cpu: 9, memUsedMB: 9), UsageSample(t: t - 10, cpu: 3, memUsedMB: 3)]
        #expect(Usage.merge(existing, incoming, now: now).map(\.cpu) == [2, 3])
        #expect(Usage.from([], now: now) == now.addingTimeInterval(-3600))
        #expect(Usage.from(existing, now: now) == Date(timeIntervalSince1970: t - 20))
    }

    @Test func formatsLikeTheDashboard() {
        #expect(Usage.memory(megabytes: 512) == "512 MB")
        #expect(Usage.memory(megabytes: 8192) == "8 GB")
        #expect(Usage.memory(megabytes: 3900) == "3.8 GB")
        #expect(Usage.memory(megabytes: Usage.planned(16384, or: 15974)) == "16 GB")
        #expect(Usage.planned(0, or: 15974) == 15974)
        #expect(Usage.disk(gigabytes: 96.4) == "96 GB")
        #expect(Usage.disk(gigabytes: 2000) == "2 TB")
        #expect(Usage.disk(gigabytes: 1500) == "1.5 TB")
        #expect(Usage.uptime(since: now.addingTimeInterval(-20), now: now) == "<1m")
        #expect(Usage.uptime(since: now.addingTimeInterval(-60), now: now) == "1m")
        #expect(Usage.uptime(since: now.addingTimeInterval(-720), now: now) == "12m")
        #expect(Usage.uptime(since: now.addingTimeInterval(-4440), now: now) == "1h 14m")
        #expect(Usage.uptime(since: now.addingTimeInterval(-212400), now: now) == "2d 11h")
        var medium = sandbox("a", .running, cpus: 4, memoryMB: 8192)
        medium.size = "medium"
        medium.diskGB = 50
        #expect(medium.sizeLabel == "Medium")
        #expect(medium.specs == "4 vCPU · 8 GB · 50 GB")
        #expect(Usage.summary(of: []) == nil)
        #expect(Usage.summary(of: [sandbox("a", .stopped)]) == "0 of 1 running")
        #expect(Usage.summary(of: [medium, sandbox("b", .running, cpus: 2, memoryMB: 4096), sandbox("c", .stopped, cpus: 8, memoryMB: 16384)]) == "2 of 3 running · 6 vCPU and 12 GB memory in use")
    }

    @Test func asksOnlyForSamplesItHasNotSeen() async {
        let transport = MockTransport()
        let t = Int(now.timeIntervalSince1970)
        transport.on("GET", "/api/v1/sandboxes/sb1/stats", json: #"{"memTotalMB":4096,"memUsedMB":1024,"diskTotalGB":30,"diskUsedGB":3,"cpu":25,"usage":[{"t":\#(t - 20),"cpu":10,"memUsedMB":900},{"t":\#(t - 10),"cpu":20,"memUsedMB":1000}]}"#)
        transport.on("GET", "/api/v1/sandboxes/sb1/stats", json: #"{"memTotalMB":4096,"memUsedMB":1024,"diskTotalGB":30,"diskUsedGB":3,"cpu":30,"usage":[{"t":\#(t),"cpu":30,"memUsedMB":1024}]}"#)
        let account = account(transport)
        account.upsert(sandbox("sb1", .running))
        let model = SandboxStatsModel(account: account, sandboxId: "sb1")
        await model.poll(now: now)
        await model.poll(now: now)
        #expect(model.usage.map(\.cpu) == [10, 20, 30])
        let queries = transport.requests("GET", "/api/v1/sandboxes/sb1/stats").map { $0.url?.query ?? "" }
        #expect(queries == ["usageFrom=\(t - 3600)", "usageFrom=\(t - 10)"])
    }

    @Test func pollsEveryRunningSandboxForTheList() async {
        let transport = MockTransport()
        let t = Int(now.timeIntervalSince1970)
        transport.on("GET", "/api/v1/sandboxes/sb1/stats", json: #"{"memTotalMB":4096,"memUsedMB":1024,"diskTotalGB":30,"diskUsedGB":3,"cpu":25,"usage":[{"t":\#(t),"cpu":25,"memUsedMB":1024}]}"#)
        let account = account(transport)
        account.upsert(sandbox("sb1", .running))
        account.upsert(sandbox("sb2", .stopped))
        let fleet = FleetStatsModel(account: account)
        await fleet.poll(now: now)
        #expect(fleet.live["sb1"]?.latest.cpu == 25)
        #expect(fleet.live["sb1"]?.usage.count == 1)
        #expect(fleet.live["sb2"] == nil)
        #expect(transport.requests("GET", "/api/v1/sandboxes/sb2/stats").isEmpty)
        account.upsert(sandbox("sb1", .stopped))
        await fleet.poll(now: now)
        #expect(fleet.live.isEmpty)
    }

    @Test func showsTheListsCPUAndMemoryOnlyFromTheCurrentBoot() async {
        let transport = MockTransport()
        let t = Int(now.timeIntervalSince1970)
        transport.on("GET", "/api/v1/sandboxes/sb1/stats", json: #"{"memTotalMB":4096,"memUsedMB":1024,"diskTotalGB":30,"diskUsedGB":3,"cpu":25,"usage":[{"t":\#(t),"cpu":25,"memUsedMB":1024}]}"#)
        let account = account(transport)
        var first = sandbox("sb1", .running)
        first.startedAt = now.addingTimeInterval(-600)
        account.upsert(first)
        let fleet = FleetStatsModel(account: account)
        await fleet.poll(now: now)
        #expect(fleet.live(for: first)?.latest.cpu == 25)
        var again = first
        again.startedAt = now.addingTimeInterval(-5)
        account.upsert(again)
        #expect(fleet.live(for: again) == nil)
        await fleet.poll(now: now)
        #expect(fleet.live(for: again)?.startedAt == again.startedAt)
    }

    @Test func sendsAQueuedMessageNow() async throws {
        let transport = MockTransport()
        transport.on("POST", "/api/v1/sandboxes/sb1/sessions/c1/messages/m1/now", json: #"{"message":{"id":"m1","status":"delivering"}}"#)
        try await account(transport).client.sendMessageNow(SessionKey(sandboxId: "sb1", sessionId: "c1"), messageId: "m1")
        #expect(transport.requests("POST", "/api/v1/sandboxes/sb1/sessions/c1/messages/m1/now").count == 1)
    }

    @Test func demoServerReturnsAnHourOfSamples() throws {
        let json = DemoTransport.demoUsage(seed: "sb-web", now: now)
        let samples = try JSONDecoder().decode([UsageSample].self, from: Data(json.utf8))
        #expect(samples.count == 360)
        #expect(samples.allSatisfy { $0.cpu > 0 && $0.cpu <= 100 })
    }
}

@Suite struct RoutineGroupTests {
    func routine(_ id: String, reminder: Bool = false, status: RoutineStatus = .active, updated: Double = 0) -> Routine {
        var routine = try! JSONDecoder().decode(Routine.self, from: Data(#"{"id":"\#(id)","name":"\#(id)"}"#.utf8))
        routine.reminder = reminder
        routine.status = status
        routine.updatedAt = Date(timeIntervalSince1970: updated)
        if updated > 0 { routine.nextFireAt = Date(timeIntervalSince1970: updated) }
        return routine
    }

    @Test func splitsRemindersFromRoutinesLikeTheDesktop() {
        let list = [
            routine("daily"),
            routine("done-routine", status: .done),
            routine("paused", status: .paused),
            routine("soon", reminder: true),
            routine("old1", reminder: true, status: .done, updated: 1),
            routine("old2", reminder: true, status: .done, updated: 2),
            routine("old3", reminder: true, status: .expired, updated: 3),
            routine("old4", reminder: true, status: .done, updated: 4)
        ]
        let groups = RoutineGroups.group(list)
        #expect(groups.map(\.title) == ["Routines", "Reminders", "4 finished reminders"])
        #expect(groups.map(\.folded) == [false, false, true])
        #expect(groups[0].routines.map(\.id) == ["daily", "paused", "done-routine"])
        #expect(groups[1].routines.map(\.id) == ["soon"])
        #expect(groups[2].routines.map(\.id) == ["old4", "old3", "old2", "old1"])
        #expect(RoutineGroups.group([routine("old1", reminder: true, status: .done)]).map(\.title) == ["1 finished reminder"])
        #expect(RoutineGroups.group([routine("daily")]).map(\.title) == ["Routines"])
    }

    @Test func suggestsTheForkNameTheServerGivesAndDashesTypedNames() {
        #expect(SandboxName.fork(of: "alpha") == "alpha-fork")
        #expect(SandboxName.fork(of: "us-sandboxes-c-with-a-very-long-name-xyz") == "us-sandboxes-c-with-a-very-long-nam-fork")
        #expect(SandboxName.fork(of: "abcdefghij-abcdefghij-abcdefghij-a-bcdef") == "abcdefghij-abcdefghij-abcdefghij-a-fork")
        #expect(SandboxName.typed("My App_two") == "my-app-two")
    }
}
