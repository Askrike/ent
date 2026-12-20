import Foundation
#if canImport(FoundationNetworking)
import FoundationNetworking
#endif

public struct ServerLink: Codable, Sendable, Equatable, Hashable {
    public var label: String
    public var href: String
    public var detail: String

    enum CodingKeys: String, CodingKey {
        case label, href
        case detail = "description"
    }

    public init(label: String, href: String, detail: String = "") {
        self.label = label
        self.href = href
        self.detail = detail
    }

    public init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        label = c.value(.label, or: "")
        href = c.value(.href, or: "")
        detail = c.value(.detail, or: "")
    }

    public var url: URL? {
        guard let url = URL(string: href), url.scheme == "https" || url.scheme == "http" else { return nil }
        return url
    }

    public var title: String { label.isEmpty ? "Open" : label }
}

public struct APIError: Error, Sendable, Equatable, LocalizedError {
    public var status: Int
    public var message: String
    public var code: String
    public var link: ServerLink?

    public init(status: Int, message: String, code: String = "", link: ServerLink? = nil) {
        self.status = status
        self.message = message
        self.code = code
        self.link = link
    }

    public var errorDescription: String? { message }

    public var isUnauthorized: Bool { status == 401 }
}

public enum ServerURL {
    public static func normalize(_ raw: String) -> URL? {
        var text = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !text.isEmpty else { return nil }
        if !text.contains("://") {
            let local = text.hasPrefix("localhost") || text.hasPrefix("127.0.0.1")
            text = (local ? "http://" : "https://") + text
        }
        while text.hasSuffix("/") { text.removeLast() }
        guard var components = URLComponents(string: text), let host = components.host, !host.isEmpty else { return nil }
        guard components.scheme == "https" || components.scheme == "http" else { return nil }
        components.query = nil
        components.fragment = nil
        if components.path == "/" { components.path = "" }
        return components.url
    }

    public static func origin(_ url: URL) -> URL {
        var components = URLComponents()
        components.scheme = url.scheme
        components.host = url.host
        components.port = url.port
        return components.url ?? url
    }
}

public final class APIClient: Sendable {
    public let baseURL: URL
    public let token: String?
    let transport: any HTTPTransport

    public init(baseURL: URL, token: String?, transport: any HTTPTransport) {
        self.baseURL = baseURL
        self.token = token
        self.transport = transport
    }

    public func withToken(_ token: String?) -> APIClient {
        APIClient(baseURL: baseURL, token: token, transport: transport)
    }

    func url(_ path: String, query: [URLQueryItem] = []) -> URL {
        var components = URLComponents(url: baseURL, resolvingAgainstBaseURL: false)!
        components.percentEncodedPath = components.percentEncodedPath + path
        if !query.isEmpty { components.queryItems = query }
        return components.url!
    }

    func request(_ method: String, _ path: String, query: [URLQueryItem] = [], body: (any Encodable)? = nil) throws -> URLRequest {
        var request = URLRequest(url: url(path, query: query))
        request.httpMethod = method
        request.setValue("application/json", forHTTPHeaderField: "Accept")
        if let token { request.setValue("Bearer \(token)", forHTTPHeaderField: "Authorization") }
        if let body {
            request.httpBody = try JSON.encoder().encode(body)
            request.setValue("application/json", forHTTPHeaderField: "Content-Type")
        }
        return request
    }

    func call(_ method: String, _ path: String, query: [URLQueryItem] = [], body: (any Encodable)? = nil) async throws -> Data {
        let request = try request(method, path, query: query, body: body)
        let (data, response) = try await transport.send(request)
        guard (200..<300).contains(response.statusCode) else {
            throw APIClient.error(status: response.statusCode, data: data)
        }
        return data
    }

    public func upload(sandboxId: String, name: String, data: Data, contentType: String) async throws -> String {
        struct Uploaded: Decodable { var path: String? }
        var request = try request("POST", "/api/v1/sandboxes/\(APIClient.segment(sandboxId))/uploads", query: [URLQueryItem(name: "name", value: name)])
        request.httpBody = data
        request.setValue(contentType, forHTTPHeaderField: "Content-Type")
        let (body, response) = try await transport.send(request)
        guard (200..<300).contains(response.statusCode) else {
            throw APIClient.error(status: response.statusCode, data: body)
        }
        guard let path = try JSON.decoder().decode(Uploaded.self, from: body).path, !path.isEmpty else {
            throw APIError(status: response.statusCode, message: "The upload finished without a file path.")
        }
        return path
    }

    func get<T: Decodable>(_ path: String, query: [URLQueryItem] = [], as type: T.Type = T.self) async throws -> T {
        let data = try await call("GET", path, query: query)
        return try JSON.decoder().decode(T.self, from: data)
    }

    func send<T: Decodable>(_ method: String, _ path: String, body: (any Encodable)? = nil, as type: T.Type = T.self) async throws -> T {
        let data = try await call(method, path, body: body)
        return try JSON.decoder().decode(T.self, from: data)
    }

    static func plain(_ message: String) -> String {
        if message.hasPrefix("no worker can take this sandbox") || message.hasPrefix("no other worker can take ") {
            return "There's no room for a sandbox this size right now. Stop a sandbox you aren't using, pick a smaller size, or try again in a few minutes."
        }
        return message
    }

    static func error(status: Int, data: Data) -> APIError {
        struct Body: Decodable {
            var error: String?
            var code: String?
            var link: ServerLink?
        }
        if let body = try? JSONDecoder().decode(Body.self, from: data), let message = body.error, !message.isEmpty {
            let link = body.link.flatMap { $0.url == nil ? nil : $0 }
            return APIError(status: status, message: plain(message), code: body.code ?? "", link: link)
        }
        let text = String(decoding: data, as: UTF8.self).trimmingCharacters(in: .whitespacesAndNewlines)
        if !text.isEmpty, text.count <= 300, !text.hasPrefix("<"), !text.hasPrefix("{"), status != 401, !(502...504).contains(status) {
            return APIError(status: status, message: plain(text))
        }
        switch status {
        case 401: return APIError(status: status, message: "Your sign-in has expired.")
        case 403: return APIError(status: status, message: "You don't have access to this.")
        case 404: return APIError(status: status, message: "Not found.")
        case 502, 503, 504: return APIError(status: status, message: "The server is unreachable right now.")
        case 500...: return APIError(status: status, message: "The ent server had a problem (\(status)). Try again in a moment.")
        default: return APIError(status: status, message: "The server answered with status \(status).")
        }
    }

    public static func segment(_ value: String) -> String {
        value.addingPercentEncoding(withAllowedCharacters: .urlPathAllowed.subtracting(CharacterSet(charactersIn: "/"))) ?? value
    }

    static func sessionPath(_ key: SessionKey) -> String {
        "/api/v1/sandboxes/\(segment(key.sandboxId))/sessions/\(segment(key.sessionId))"
    }
}

private struct Empty: Encodable {}

extension APIClient {
    public func status() async throws -> ServerStatus {
        try await get("/api/v1/status")
    }

    public func me() async throws -> User {
        try await get("/api/v1/me")
    }

    public func startDeviceSignIn(name: String) async throws -> DeviceCode {
        try await send("POST", "/api/v1/auth/device", body: ["name": name])
    }

    public func pollDeviceSignIn(code: String) async throws -> DevicePoll {
        try await send("POST", "/api/v1/auth/device/poll", body: ["code": code])
    }

    public func revokeCurrentToken() async throws {
        guard let token else { return }
        let tokens: [APIToken] = try await get("/api/v1/tokens")
        let prefix = String(token.prefix(10))
        for match in tokens where match.prefix == prefix {
            _ = try await call("DELETE", "/api/v1/tokens/\(APIClient.segment(match.id))")
        }
    }

    public func sandboxes() async throws -> [Sandbox] {
        async let fetchedShared: [Sandbox] = get("/api/v1/sandboxes", query: [URLQueryItem(name: "scope", value: "shared")])
        var mine: [Sandbox] = try await get("/api/v1/sandboxes", query: [URLQueryItem(name: "scope", value: "mine")])
        let listed = Set(mine.map(\.id))
        let shared = (try? await fetchedShared) ?? []
        mine.append(contentsOf: shared.filter { !listed.contains($0.id) && $0.isShared })
        return mine
    }

    public func sandbox(_ id: String) async throws -> Sandbox {
        try await get("/api/v1/sandboxes/\(APIClient.segment(id))")
    }

    public func startSandbox(_ id: String) async throws -> Sandbox {
        try await send("POST", "/api/v1/sandboxes/\(APIClient.segment(id))/start", body: Empty())
    }

    public func stopSandbox(_ id: String) async throws -> Sandbox {
        try await send("POST", "/api/v1/sandboxes/\(APIClient.segment(id))/stop", body: Empty())
    }

    public func listeningPorts(_ sandboxId: String) async throws -> [ListeningPort] {
        try await get("/api/v1/sandboxes/\(APIClient.segment(sandboxId))/listening")
    }

    public func previewURL(sandboxId: String, port: Int) async throws -> AccessURL {
        try await send("POST", "/api/v1/sandboxes/\(APIClient.segment(sandboxId))/ports/\(port)/url", body: Empty())
    }

    public func allSessions() async throws -> [ClaudeSession] {
        try await get("/api/v1/sessions", query: [URLQueryItem(name: "scope", value: "mine")])
    }

    public func leaveSandbox(_ id: String) async throws {
        _ = try await call("DELETE", "/api/v1/sandboxes/\(APIClient.segment(id))/membership")
    }

    public func sessions(sandboxId: String) async throws -> [ClaudeSession] {
        try await get("/api/v1/sandboxes/\(APIClient.segment(sandboxId))/sessions")
    }

    public func folders(sandboxId: String) async throws -> SessionFolders {
        try await get("/api/v1/sandboxes/\(APIClient.segment(sandboxId))/folders")
    }

    public func startSession(sandboxId: String, prompt: String, cwd: String?, model: String?) async throws -> ClaudeSession {
        struct Body: Encodable {
            var prompt: String
            var cwd: String?
            var model: String?
        }
        return try await send("POST", "/api/v1/sandboxes/\(APIClient.segment(sandboxId))/sessions", body: Body(prompt: prompt, cwd: cwd, model: model))
    }

    public func sendMessage(_ key: SessionKey, text: String, mode: MessageMode, idempotencyKey: String) async throws -> Message? {
        struct Body: Encodable {
            var text: String
            var mode: MessageMode
            var idempotencyKey: String
        }
        let result: SendResult = try await send("POST", APIClient.sessionPath(key) + "/messages", body: Body(text: text, mode: mode, idempotencyKey: idempotencyKey))
        return result.message
    }

    public func messages(_ key: SessionKey) async throws -> [Message] {
        let data = try await call("GET", APIClient.sessionPath(key) + "/messages")
        if data.isEmpty || data == Data("null".utf8) { return [] }
        return try JSON.decoder().decode([Message].self, from: data)
    }

    public func cancelMessage(_ key: SessionKey, messageId: String) async throws {
        _ = try await call("DELETE", APIClient.sessionPath(key) + "/messages/\(APIClient.segment(messageId))")
    }

    public func sendMessageNow(_ key: SessionKey, messageId: String) async throws {
        _ = try await call("POST", APIClient.sessionPath(key) + "/messages/\(APIClient.segment(messageId))/now")
    }

    public func sendText(_ key: SessionKey, text: String, expect: PromptOnScreen? = nil) async throws {
        struct Body: Encodable {
            var text: String
            var expect: PromptOnScreen?
        }
        _ = try await call("POST", APIClient.sessionPath(key) + "/input", body: Body(text: text, expect: expect))
    }

    public func sendKeys(_ key: SessionKey, keys: [String], expect: PromptOnScreen? = nil) async throws {
        struct Body: Encodable {
            var keys: [String]
            var expect: PromptOnScreen?
        }
        _ = try await call("POST", APIClient.sessionPath(key) + "/keys", body: Body(keys: keys, expect: expect))
    }

    public func run(_ steps: [InputStep], in key: SessionKey) async throws {
        for step in steps {
            switch step {
            case .keys(let keys): try await sendKeys(key, keys: keys)
            case .text(let text): try await sendText(key, text: text)
            }
        }
    }

    public func prompt(_ key: SessionKey) async throws -> SessionPrompt {
        let data = try await call("GET", APIClient.sessionPath(key) + "/prompt")
        if data.isEmpty || data == Data("null".utf8) { return SessionPrompt() }
        return try JSON.decoder().decode(SessionPrompt.self, from: data)
    }

    public func interrupt(_ key: SessionKey) async throws {
        _ = try await call("POST", APIClient.sessionPath(key) + "/interrupt", body: Empty())
    }

    public func markRead(_ key: SessionKey, through: Date?) async throws {
        struct Body: Encodable { var through: String? }
        _ = try await call("POST", APIClient.sessionPath(key) + "/read", body: Body(through: through.map(JSON.formatDate)))
    }

    public func archive(_ key: SessionKey) async throws {
        _ = try await call("POST", APIClient.sessionPath(key) + "/archive", body: Empty())
    }

    public func restore(_ key: SessionKey) async throws {
        _ = try await call("POST", APIClient.sessionPath(key) + "/restore", body: Empty())
    }

    public func deleteSession(_ key: SessionKey) async throws {
        do {
            _ = try await call("DELETE", APIClient.sessionPath(key))
        } catch let error as APIError where error.status == 404 {
            return
        }
    }

    public func imageURL(_ key: SessionKey, ref: String) -> URL {
        url(APIClient.sessionPath(key) + "/images/\(APIClient.segment(ref))")
    }

    public func image(_ key: SessionKey, ref: String) async throws -> Data {
        try await call("GET", APIClient.sessionPath(key) + "/images/\(APIClient.segment(ref))")
    }

    public func loginRequests(sandboxId: String) async throws -> [SiteLoginRequest] {
        let data = try await call("GET", "/api/v1/sandboxes/\(APIClient.segment(sandboxId))/login-requests")
        if data.isEmpty || data == Data("null".utf8) { return [] }
        return try JSON.decoder().decode([SiteLoginRequest].self, from: data)
    }

    public func answerLogin(_ request: SiteLoginRequest, _ answer: SiteLoginAnswer) async throws -> SiteLoginRequest {
        try await send("POST", "/api/v1/sandboxes/\(APIClient.segment(request.sandboxId))/login-requests/\(APIClient.segment(request.id))/answer", body: answer)
    }

    public func savedLogins() async throws -> [SavedLogin] {
        let data = try await call("GET", "/api/v1/logins")
        if data.isEmpty || data == Data("null".utf8) { return [] }
        return try JSON.decoder().decode([SavedLogin].self, from: data)
    }

    public func eventsRequest() throws -> URLRequest {
        var request = try request("GET", "/api/v1/events")
        request.setValue("text/event-stream", forHTTPHeaderField: "Accept")
        return request
    }

    public func sessionEventsRequest(_ key: SessionKey, tail: Int) throws -> URLRequest {
        var request = try request("GET", APIClient.sessionPath(key) + "/events", query: [URLQueryItem(name: "tail", value: String(tail))])
        request.setValue("text/event-stream", forHTTPHeaderField: "Accept")
        return request
    }

    public func loginLink(next: String) async throws -> LoginLink {
        try await send("POST", "/api/v1/auth/login-link", body: ["next": next])
    }

    public func dashboardURL(_ path: String) -> URL {
        url(path)
    }
}
