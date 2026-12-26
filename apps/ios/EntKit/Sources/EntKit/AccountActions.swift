import Foundation

extension Account {
    public func upsert(_ routine: Routine) {
        if let index = routines.firstIndex(where: { $0.id == routine.id }) {
            if routines[index] != routine { routines[index] = routine }
        } else {
            routines.append(routine)
        }
    }

    public func apply(_ run: RoutineRun) {
        noticeRunUpdate(run)
        guard let index = routines.firstIndex(where: { $0.id == run.routineId }) else { return }
        if let last = routines[index].lastRun, last.id != run.id, let lastCreated = last.createdAt, let created = run.createdAt, created < lastCreated { return }
        routines[index].lastRun = run
    }

    public func upsert(_ template: SandboxTemplate) {
        if let index = templates.firstIndex(where: { $0.id == template.id }) {
            if templates[index] != template { templates[index] = template }
        } else {
            templates.append(template)
        }
    }

    public func routine(_ id: String) -> Routine? {
        routines.first { $0.id == id }
    }

    public var sortedRoutines: [Routine] {
        routines.sorted { lhs, rhs in
            if lhs.isPaused != rhs.isPaused { return !lhs.isPaused }
            switch (lhs.nextFireAt, rhs.nextFireAt) {
            case let (l?, r?): return l < r
            case (.some, nil): return true
            case (nil, .some): return false
            default: return lhs.displayName.localizedStandardCompare(rhs.displayName) == .orderedAscending
            }
        }
    }

    public func reloadRoutines() async {
        do {
            let fresh = try await client.routines()
            if fresh != routines { routines = fresh }
            routinesLoaded = true
            routinesError = nil
        } catch {
            routinesError = Account.describe(error)
        }
    }

    public func runNow(_ routine: Routine) async throws {
        busyRoutines.insert(routine.id)
        defer { busyRoutines.remove(routine.id) }
        let run = try await client.runRoutine(routine.id)
        var applied = run
        if applied.routineId.isEmpty { applied.routineId = routine.id }
        let seen = self.routine(applied.routineId)?.lastRun.flatMap { $0.id == applied.id ? $0 : nil }
        if seen == nil { apply(applied) }
        guard applied.status != .skipped else { return }
        let current = seen ?? applied
        if current.failedToStart { throw RunNotStarted(routine: routine.displayName, reason: current.reason) }
        if current.status.stillStarting { startingRuns[applied.id] = StartingRun(routine: routine.displayName, at: Date()) }
    }

    func noticeRunUpdate(_ run: RoutineRun, now: Date = Date()) {
        guard let entry = startingRuns[run.id] else { return }
        if now.timeIntervalSince(entry.at) > StartingRun.window {
            startingRuns[run.id] = nil
            return
        }
        if run.status.stillStarting { return }
        startingRuns[run.id] = nil
        if run.failedToStart { runStartFailure = ShownError(RunNotStarted(routine: entry.routine, reason: run.reason)) }
    }

    public func setPaused(_ routine: Routine, _ paused: Bool) async throws {
        busyRoutines.insert(routine.id)
        defer { busyRoutines.remove(routine.id) }
        let updated = try await client.setRoutineStatus(routine.id, paused ? .paused : .active)
        upsert(updated)
    }

    public func delete(_ routine: Routine) async throws {
        let previous = routines
        routines.removeAll { $0.id == routine.id }
        do {
            try await client.deleteRoutine(routine.id)
        } catch {
            routines = previous
            throw error
        }
    }

    public func create(_ draft: RoutineDraft) async throws -> Routine {
        let routine = try await client.createRoutine(draft, timezone: TimeZone.current.identifier)
        upsert(routine)
        return routine
    }

    public func createSandbox(name: String, size: String, template: String?, clean: Bool = false) async throws -> Sandbox {
        let trimmed = name.trimmingCharacters(in: .whitespacesAndNewlines)
        let sandbox = try await client.createSandbox(name: trimmed.isEmpty ? nil : trimmed, size: template == nil ? size : nil, template: template, clean: clean)
        upsert(sandbox)
        return sandbox
    }

    public func restart(_ sandbox: Sandbox) async throws {
        try await perform(on: sandbox, showing: .starting) { try await $0.restartSandbox(sandbox.id) }
    }

    public func leave(_ sandbox: Sandbox) async throws {
        try await client.leaveSandbox(sandbox.id)
        removeSandbox(sandbox.id)
    }

    public func rename(_ sandbox: Sandbox, to name: String) async throws {
        let updated = try await client.renameSandbox(sandbox.id, to: name.trimmingCharacters(in: .whitespacesAndNewlines))
        upsert(updated)
        renameSessions(in: updated.id, to: updated.name)
    }

    public func setAutoStop(_ sandbox: Sandbox, to value: String) async throws {
        upsert(try await client.setAutoStop(sandbox.id, to: value))
    }

    public func setTool(_ tool: SandboxTool, on: Bool, in sandbox: Sandbox) async throws {
        upsert(try await client.setSandboxTool(sandbox.id, tool: tool.key, on: on))
    }

    public func fork(_ sandbox: Sandbox, name: String) async throws -> Sandbox {
        let trimmed = name.trimmingCharacters(in: .whitespacesAndNewlines)
        let created = try await client.forkSandbox(sandbox.id, name: trimmed.isEmpty ? nil : trimmed)
        upsert(created)
        return created
    }

    public func delete(_ sandbox: Sandbox) async throws {
        try await perform(on: sandbox, showing: .deleting) { client in
            try await client.deleteSandbox(sandbox.id)
            return nil
        }
        removeSandbox(sandbox.id)
    }

    public func saveTemplate(from sandbox: Sandbox, name: String) async throws -> SandboxTemplate {
        let template = try await client.saveTemplate(name: name.trimmingCharacters(in: .whitespacesAndNewlines), sandboxId: sandbox.id)
        upsert(template)
        return template
    }

    public func deleteTemplate(_ template: SandboxTemplate) async throws {
        try await client.deleteTemplate(template.id)
        templates.removeAll { $0.id == template.id }
    }

    public func setPortPublic(sandbox: Sandbox, port: Int, isPublic: Bool) async throws {
        _ = try await client.hostPort(sandboxId: sandbox.id, port: port, public: isPublic)
        if let fresh = try? await client.sandbox(sandbox.id) { upsert(fresh) }
    }

    public func addTCPAddress(sandbox: Sandbox, port: Int, isPublic: Bool) async throws -> Port {
        let hosted = try await client.hostPort(sandboxId: sandbox.id, port: port, public: isPublic, tcp: true)
        if let fresh = try? await client.sandbox(sandbox.id) { upsert(fresh) }
        return hosted
    }

    public func unhost(sandbox: Sandbox, port: Int) async throws {
        try await client.unhostPort(sandboxId: sandbox.id, port: port)
        if let fresh = try? await client.sandbox(sandbox.id) { upsert(fresh) }
    }

    public func delete(_ session: ClaudeSession) async throws {
        try await client.deleteSession(session.key)
        removeSession(session.key)
    }

    public func terminalURL(sandboxName: String) -> URL {
        var components = URLComponents(url: client.dashboardURL("/sandboxes/\(APIClient.segment(sandboxName))"), resolvingAgainstBaseURL: false)!
        components.queryItems = [URLQueryItem(name: "tab", value: "terminal")]
        return components.url!
    }
}

public struct RoutineGroup: Sendable, Equatable, Identifiable {
    public var id: String
    public var title: String
    public var routines: [Routine]
    public var folded = false
}

extension Routine {
    public var isFinished: Bool { status == .done || status == .expired || status == .unknown }

    public var reminderTime: Date {
        nextFireAt ?? triggers.first(where: { $0.at != nil })?.at ?? lastRun?.createdAt ?? .distantPast
    }
}

public enum RoutineGroups {
    public static func group(_ sorted: [Routine]) -> [RoutineGroup] {
        let recurring = sorted.filter { !$0.reminder }
        let reminders = sorted.filter(\.reminder)
        let upcoming = reminders.filter { !$0.isFinished }.sorted { lhs, rhs in
            if lhs.isPaused != rhs.isPaused { return !lhs.isPaused }
            return lhs.reminderTime < rhs.reminderTime
        }
        let finished = reminders.filter(\.isFinished).sorted { $0.reminderTime > $1.reminderTime }
        return [
            RoutineGroup(id: "routines", title: "Routines", routines: recurring.filter { !$0.isFinished } + recurring.filter(\.isFinished)),
            RoutineGroup(id: "reminders", title: "Reminders", routines: upcoming),
            RoutineGroup(id: "finished", title: finished.count == 1 ? "1 finished reminder" : "\(finished.count) finished reminders", routines: finished, folded: true)
        ].filter { !$0.routines.isEmpty }
    }
}

struct StartingRun {
    static let window: TimeInterval = 30
    var routine: String
    var at: Date
}

/// Run now's answer arrived after the live feed already reported the run as failed, so it never started.
public struct RunNotStarted: Error, LocalizedError, Equatable {
    public var routine: String
    public var reason: String

    public var errorDescription: String? {
        let detail = reason.trimmingCharacters(in: .whitespaces)
        guard !detail.isEmpty else { return "Couldn’t run \(routine)." }
        return "Couldn’t run \(routine). \(detail.prefix(1).uppercased() + detail.dropFirst())"
    }
}
