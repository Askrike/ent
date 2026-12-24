import Foundation
#if canImport(FoundationNetworking)
import FoundationNetworking
#endif

private struct NoBody: Encodable {}

extension APIClient {
    func list<T: Decodable>(_ path: String, query: [URLQueryItem] = [], as type: T.Type = T.self) async throws -> [T] {
        let data = try await call("GET", path, query: query)
        if data.isEmpty || data == Data("null".utf8) { return [] }
        return try JSON.decoder().decode([T].self, from: data)
    }

    static func routinePath(_ id: String) -> String {
        "/api/v1/routines/\(segment(id))"
    }

    public func routines() async throws -> [Routine] {
        try await list("/api/v1/routines")
    }

    public func routine(_ id: String) async throws -> Routine {
        try await get(APIClient.routinePath(id))
    }

    public func runs(routineId: String, limit: Int = 30) async throws -> [RoutineRun] {
        try await list(APIClient.routinePath(routineId) + "/runs", query: [URLQueryItem(name: "limit", value: String(limit))])
    }

    public func runRoutine(_ id: String) async throws -> RoutineRun {
        try await send("POST", APIClient.routinePath(id) + "/run", body: NoBody())
    }

    public func setRoutineStatus(_ id: String, _ status: RoutineStatus) async throws -> Routine {
        try await send("PATCH", APIClient.routinePath(id), body: ["status": status.rawValue])
    }

    public func deleteRoutine(_ id: String) async throws {
        _ = try await call("DELETE", APIClient.routinePath(id))
    }

    public func createRoutine(_ draft: RoutineDraft, timezone: String) async throws -> Routine {
        try await send("POST", "/api/v1/routines", body: draft.input(timezone: timezone))
    }

    public func cancelRun(_ id: String) async throws {
        _ = try await call("POST", "/api/v1/runs/\(APIClient.segment(id))/cancel", body: NoBody())
    }

    public func templates() async throws -> [SandboxTemplate] {
        try await list("/api/v1/templates")
    }

    public func deleteTemplate(_ id: String) async throws {
        _ = try await call("DELETE", "/api/v1/templates/\(APIClient.segment(id))")
    }

    public func saveTemplate(name: String, sandboxId: String) async throws -> SandboxTemplate {
        struct Body: Encodable {
            var name: String
            var sandbox: String
        }
        return try await send("POST", "/api/v1/templates", body: Body(name: name, sandbox: sandboxId))
    }

    public func sizes() async throws -> [SandboxSize] {
        try await list("/api/v1/sizes")
    }

    public func createSandbox(name: String?, size: String?, template: String?, clean: Bool = false) async throws -> Sandbox {
        struct Body: Encodable {
            var name: String?
            var size: String?
            var from: String?
            var clean: Bool?
        }
        return try await send("POST", "/api/v1/sandboxes", body: Body(name: name, size: size, from: template, clean: clean ? true : nil))
    }

    public func restartSandbox(_ id: String) async throws -> Sandbox {
        try await send("POST", "/api/v1/sandboxes/\(APIClient.segment(id))/restart", body: NoBody())
    }

    public func renameSandbox(_ id: String, to name: String) async throws -> Sandbox {
        try await send("PATCH", "/api/v1/sandboxes/\(APIClient.segment(id))", body: ["name": name])
    }

    public func setAutoStop(_ id: String, to value: String) async throws -> Sandbox {
        try await send("PATCH", "/api/v1/sandboxes/\(APIClient.segment(id))", body: ["autoStop": value])
    }

    public func setSandboxTool(_ id: String, tool: String, on: Bool) async throws -> Sandbox {
        try await send("PATCH", "/api/v1/sandboxes/\(APIClient.segment(id))", body: ["tools": [tool: on]])
    }

    public func forkSandbox(_ id: String, name: String?) async throws -> Sandbox {
        struct Body: Encodable { var name: String? }
        return try await send("POST", "/api/v1/sandboxes/\(APIClient.segment(id))/fork", body: Body(name: name))
    }

    public func deleteSandbox(_ id: String) async throws {
        _ = try await call("DELETE", "/api/v1/sandboxes/\(APIClient.segment(id))")
    }

    public func stats(_ sandboxId: String, usageFrom: Date? = nil) async throws -> SandboxStats {
        let query = usageFrom.map { [URLQueryItem(name: "usageFrom", value: String(Int($0.timeIntervalSince1970)))] } ?? []
        return try await get("/api/v1/sandboxes/\(APIClient.segment(sandboxId))/stats", query: query)
    }

    public func hostPort(sandboxId: String, port: Int, public isPublic: Bool, tcp: Bool = false) async throws -> Port {
        struct Body: Encodable {
            var port: Int
            var `public`: Bool
            var tcp: Bool?
        }
        return try await send("POST", "/api/v1/sandboxes/\(APIClient.segment(sandboxId))/ports", body: Body(port: port, public: isPublic, tcp: tcp ? true : nil))
    }

    public func unhostPort(sandboxId: String, port: Int) async throws {
        _ = try await call("DELETE", "/api/v1/sandboxes/\(APIClient.segment(sandboxId))/ports/\(port)")
    }

    public func claudeAccounts(refresh: Bool = false) async throws -> [ClaudeAccount] {
        try await list("/api/v1/integrations/claude/accounts", query: refresh ? [URLQueryItem(name: "refresh", value: "1")] : [])
    }

    public func activateClaudeAccount(_ id: String) async throws {
        _ = try await call("POST", "/api/v1/integrations/claude/accounts/\(APIClient.segment(id))/activate", body: NoBody())
    }

    public func moveClaudeAccount(_ id: String, toPosition position: Int) async throws -> [ClaudeAccount] {
        try await send("PATCH", "/api/v1/integrations/claude/accounts/\(APIClient.segment(id))", body: ["position": position])
    }

    public func setClaudeAutoSwitch(_ enabled: Bool) async throws -> ClaudeAutoSwitch {
        try await send("PUT", "/api/v1/integrations/claude/auto-switch", body: ["enabled": enabled])
    }

    public func setDefaultAutoStop(_ value: String) async throws -> AutoStopSettings {
        try await send("PUT", "/api/v1/integrations/auto-stop", body: ["autoStop": value])
    }

    public func integrations() async throws -> Integrations {
        try await get("/api/v1/integrations")
    }

    public func setDefaultModel(_ model: String) async throws {
        _ = try await call("PUT", "/api/v1/integrations/session-model", body: ["model": model, "subagentModel": ""])
    }

    public func setGitIdentity(_ identity: GitIdentity) async throws {
        _ = try await call("PUT", "/api/v1/integrations/git", body: identity)
    }

    public func environment() async throws -> [EnvVar] {
        try await list("/api/v1/env")
    }

    public func setEnvironment(_ vars: [String: String], secret: Bool = true) async throws {
        struct Body: Encodable { var vars: [String: String]; var secret: Bool }
        _ = try await call("PUT", "/api/v1/env", body: Body(vars: vars, secret: secret))
    }

    public func deleteEnvironment(_ key: String) async throws {
        _ = try await call("DELETE", "/api/v1/env/\(APIClient.segment(key))")
    }

    public func setSessionModel(_ key: SessionKey, model: String) async throws -> SessionModelChange {
        let data = try await call("POST", APIClient.sessionPath(key) + "/model", body: ["model": model])
        guard !data.isEmpty, let change = try? JSON.decoder().decode(SessionModelChange.self, from: data) else {
            return SessionModelChange(model: model, confirm: false)
        }
        return change
    }

    public func share(_ key: SessionKey) async throws -> SessionShare? {
        let data = try await call("GET", APIClient.sessionPath(key) + "/share")
        let trimmed = String(decoding: data, as: UTF8.self).trimmingCharacters(in: .whitespacesAndNewlines)
        if trimmed.isEmpty || trimmed == "null" { return nil }
        return try JSON.decoder().decode(SessionShare.self, from: data)
    }

    public func createShare(_ key: SessionKey, publicLink: Bool) async throws -> SessionShare {
        try await send("PUT", APIClient.sessionPath(key) + "/share", body: ["access": publicLink ? "public" : "members"])
    }

    public func deleteShare(_ key: SessionKey) async throws {
        _ = try await call("DELETE", APIClient.sessionPath(key) + "/share")
    }
}

extension APIClient {
    public func appRequests() async throws -> [AppRequest] {
        try await list("/api/v1/apps/requests")
    }

    public func declineAppRequest(_ id: String) async throws -> AppRequest {
        try await send("POST", "/api/v1/apps/requests/\(APIClient.segment(id))/decline")
    }

    public func markAppRequestPaid(_ id: String) async throws -> AppRequest {
        try await send("POST", "/api/v1/apps/requests/\(APIClient.segment(id))/paid")
    }

    public func secretRequests() async throws -> [SecretRequest] {
        try await list("/api/v1/secret-requests")
    }

    public func answerSecret(_ id: String, name: String, value: String) async throws -> SecretRequest {
        struct Body: Encodable {
            var name: String
            var value: String
        }
        return try await send("POST", "/api/v1/secret-requests/\(APIClient.segment(id))", body: Body(name: name, value: value))
    }

    public func declineSecret(_ id: String) async throws -> SecretRequest {
        try await send("POST", "/api/v1/secret-requests/\(APIClient.segment(id))/decline")
    }

    public func deleteSavedLogin(_ id: String) async throws {
        do {
            _ = try await call("DELETE", "/api/v1/logins/\(APIClient.segment(id))")
        } catch let error as APIError where error.status == 404 {
            return
        }
    }

    public func appCatalog() async throws -> [AppEntry] {
        struct List: Decodable {
            var apps: [AppEntry]?
        }
        let data = try await call("GET", "/api/v1/apps")
        return try JSON.decoder().decode(List.self, from: data).apps ?? []
    }

    public func disconnectApp(_ id: String, account: String) async throws {
        let query = account.isEmpty ? [] : [URLQueryItem(name: "account", value: account)]
        _ = try await call("DELETE", "/api/v1/apps/\(APIClient.segment(id))/connection", query: query)
    }

    public func appAuthorizeURL(_ id: String, account: String) -> URL {
        var query: [URLQueryItem] = []
        if !account.isEmpty { query.append(URLQueryItem(name: "account", value: account)) }
        query.append(URLQueryItem(name: "return", value: "/settings/apps?connect=\(id)"))
        return url("/api/v1/apps/\(APIClient.segment(id))/authorize", query: query)
    }

    public func appToolNames() async throws -> [AppToolName] {
        struct List: Decodable {
            var apps: [AppToolName]?
        }
        let data = try await call("GET", "/api/v1/apps")
        return try JSON.decoder().decode(List.self, from: data).apps ?? []
    }
}
