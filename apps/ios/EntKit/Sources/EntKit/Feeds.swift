import Foundation
#if canImport(FoundationNetworking)
import FoundationNetworking
#endif

public struct Backoff: Sendable {
    public var attempt = 0
    public var base: Double = 0.5
    public var cap: Double = 15

    public init() {}

    public mutating func next() -> Duration {
        let delay = min(cap, base * pow(2, Double(attempt)))
        attempt += 1
        let jitter = Double.random(in: 0.85...1.15)
        return .milliseconds(Int(delay * jitter * 1000))
    }

    public mutating func reset() {
        attempt = 0
    }
}

public struct NetworkEdge: Sendable {
    public private(set) var online = true

    public init() {}

    public mutating func update(online now: Bool) -> Bool {
        defer { online = now }
        return now && !online
    }
}

enum SSEConnection {
    static func open(_ request: URLRequest, transport: any HTTPTransport) -> AsyncThrowingStream<[SSEMessage], any Error> {
        AsyncThrowingStream { continuation in
            let task = Task {
                var parser = SSEParser()
                var status = 0
                var errorBody = Data()
                do {
                    for try await chunk in transport.stream(request) {
                        switch chunk {
                        case .response(let response):
                            status = response.statusCode
                        case .data(let data):
                            if !(200..<300).contains(status) {
                                errorBody.append(data)
                                continue
                            }
                            let messages = parser.feed(data)
                            if !messages.isEmpty { continuation.yield(messages) }
                        }
                    }
                    if status != 0, !(200..<300).contains(status) {
                        continuation.finish(throwing: APIClient.error(status: status, data: errorBody))
                    } else {
                        continuation.finish()
                    }
                } catch {
                    continuation.finish(throwing: error)
                }
            }
            continuation.onTermination = { _ in task.cancel() }
        }
    }
}

public enum FeedFailure: Sendable, Equatable {
    case unauthorized
    case gone(String)
    case offline(String)
}

public enum SessionFeedEvent: Sendable {
    case connecting
    case backlog([SessionEvent], earlier: Bool)
    case live([SessionEvent])
    case failed(FeedFailure, retryIn: Duration?)
}

public enum SessionFeed {
    public static func events(client: APIClient, key: SessionKey, tail: @escaping @Sendable () async -> Int) -> AsyncStream<SessionFeedEvent> {
        AsyncStream(bufferingPolicy: .unbounded) { continuation in
            let task = Task.detached(priority: .userInitiated) {
                var backoff = Backoff()
                let decoder = JSON.decoder()
                while !Task.isCancelled {
                    continuation.yield(.connecting)
                    var backlog: [SessionEvent] = []
                    var earlier = false
                    var ready = false
                    var failure: FeedFailure?
                    do {
                        let request = try client.sessionEventsRequest(key, tail: await tail())
                        for try await batch in SSEConnection.open(request, transport: client.transport) {
                            var fresh: [SessionEvent] = []
                            for message in batch {
                                switch message.event {
                                case "earlier":
                                    earlier = true
                                case "ready":
                                    ready = true
                                    backoff.reset()
                                    continuation.yield(.backlog(backlog, earlier: earlier))
                                    backlog = []
                                case "error":
                                    failure = .offline(SessionFeed.errorText(message.data))
                                case "message":
                                    guard let event = try? decoder.decode(SessionEvent.self, from: Data(message.data.utf8)) else { continue }
                                    if ready { fresh.append(event) } else { backlog.append(event) }
                                default:
                                    continue
                                }
                            }
                            if !fresh.isEmpty { continuation.yield(.live(fresh)) }
                        }
                        if failure == nil { failure = .offline("The live connection closed.") }
                    } catch let error as APIError {
                        if error.isUnauthorized {
                            continuation.yield(.failed(.unauthorized, retryIn: nil))
                            break
                        }
                        if [400, 403, 404, 410].contains(error.status) {
                            continuation.yield(.failed(.gone(error.message), retryIn: nil))
                            break
                        }
                        failure = .offline(error.message)
                    } catch {
                        if Task.isCancelled { break }
                        failure = .offline(error.localizedDescription)
                    }
                    if Task.isCancelled { break }
                    let wait = backoff.next()
                    continuation.yield(.failed(failure ?? .offline(""), retryIn: wait))
                    try? await Task.sleep(for: wait)
                }
                continuation.finish()
            }
            continuation.onTermination = { _ in task.cancel() }
        }
    }

    static func errorText(_ data: String) -> String {
        struct Body: Decodable { var error: String? }
        return (try? JSONDecoder().decode(Body.self, from: Data(data.utf8)).error) ?? data
    }
}

public enum ServerFeedEvent: Sendable {
    case connected
    case event(ServerEvent)
    case failed(FeedFailure, retryIn: Duration?)
}

public enum ServerFeed {
    public static func events(client: APIClient) -> AsyncStream<ServerFeedEvent> {
        AsyncStream(bufferingPolicy: .bufferingNewest(512)) { continuation in
            let task = Task.detached(priority: .utility) {
                var backoff = Backoff()
                let decoder = JSON.decoder()
                while !Task.isCancelled {
                    var reason = "The live connection closed."
                    do {
                        let request = try client.eventsRequest()
                        for try await batch in SSEConnection.open(request, transport: client.transport) {
                            for message in batch {
                                switch message.event {
                                case "hello":
                                    backoff.reset()
                                    continuation.yield(.connected)
                                case "ping":
                                    continue
                                default:
                                    guard let event = try? decoder.decode(ServerEvent.self, from: Data(message.data.utf8)) else { continue }
                                    continuation.yield(.event(event))
                                }
                            }
                        }
                    } catch let error as APIError {
                        if error.isUnauthorized {
                            continuation.yield(.failed(.unauthorized, retryIn: nil))
                            break
                        }
                        reason = error.message
                    } catch {
                        if Task.isCancelled { break }
                        reason = error.localizedDescription
                    }
                    if Task.isCancelled { break }
                    let wait = backoff.next()
                    continuation.yield(.failed(.offline(reason), retryIn: wait))
                    try? await Task.sleep(for: wait)
                }
                continuation.finish()
            }
            continuation.onTermination = { _ in task.cancel() }
        }
    }
}
