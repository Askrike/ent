import Foundation
import Synchronization
@testable import EntKit
#if canImport(FoundationNetworking)
import FoundationNetworking
#endif

enum Fixture {
    static func data(_ name: String) throws -> Data {
        guard let url = Bundle.module.url(forResource: name, withExtension: nil, subdirectory: "Fixtures") else {
            throw APIError(status: 0, message: "missing fixture \(name)")
        }
        return try Data(contentsOf: url)
    }

    static func decode<T: Decodable>(_ type: T.Type, _ name: String) throws -> T {
        try JSON.decoder().decode(T.self, from: data(name))
    }
}

final class MockTransport: HTTPTransport, @unchecked Sendable {
    struct Reply {
        var status: Int
        var body: Data
    }

    private let routes = Mutex<[String: [Reply]]>([:])
    private let streams = Mutex<[String: [[Data]]]>([:])
    private let log = Mutex<[URLRequest]>([])

    func on(_ method: String, _ path: String, status: Int = 200, json: String) {
        routes.withLock { $0["\(method) \(path)", default: []].append(Reply(status: status, body: Data(json.utf8))) }
    }

    func onStream(_ path: String, chunks: [String]) {
        streams.withLock { $0[path, default: []].append(chunks.map { Data($0.utf8) }) }
    }

    var requests: [URLRequest] { log.withLock { $0 } }

    func requests(_ method: String, _ path: String) -> [URLRequest] {
        requests.filter { $0.httpMethod == method && $0.url?.path == path }
    }

    func send(_ request: URLRequest) async throws -> (Data, HTTPURLResponse) {
        log.withLock { $0.append(request) }
        let plainKey = "\(request.httpMethod ?? "GET") \(request.url?.path ?? "")"
        let queryKey = request.url?.query.map { "\(plainKey)?\($0)" } ?? plainKey
        let key = routes.withLock { $0[queryKey] != nil } ? queryKey : plainKey
        let reply = routes.withLock { table -> Reply? in
            guard var queue = table[key], !queue.isEmpty else { return nil }
            let first = queue.count > 1 ? queue.removeFirst() : queue[0]
            table[key] = queue
            return first
        }
        let found = reply ?? Reply(status: 404, body: Data("{\"error\":\"no route \(key)\"}".utf8))
        return (found.body, HTTPURLResponse(url: request.url!, statusCode: found.status, httpVersion: "HTTP/1.1", headerFields: nil)!)
    }

    func stream(_ request: URLRequest) -> AsyncThrowingStream<StreamChunk, any Error> {
        log.withLock { $0.append(request) }
        let path = request.url?.path ?? ""
        let chunks = streams.withLock { table -> [Data]? in
            guard var queue = table[path], !queue.isEmpty else { return nil }
            let first = queue.removeFirst()
            table[path] = queue
            return first
        }
        return AsyncThrowingStream { continuation in
            guard let chunks else {
                continuation.yield(.response(HTTPURLResponse(url: request.url!, statusCode: 404, httpVersion: nil, headerFields: nil)!))
                continuation.yield(.data(Data("{\"error\":\"not found\"}".utf8)))
                continuation.finish()
                return
            }
            continuation.yield(.response(HTTPURLResponse(url: request.url!, statusCode: 200, httpVersion: nil, headerFields: nil)!))
            for chunk in chunks { continuation.yield(.data(chunk)) }
            continuation.finish()
        }
    }
}

func event(_ id: String, _ kind: SessionEventKind, text: String = "", tool: String = "", input: String = "", toolUseId: String = "", isError: Bool = false, removed: [String] = [], at seconds: Double = 0) -> SessionEvent {
    SessionEvent(id: id, time: Date(timeIntervalSince1970: 1_800_000_000 + seconds), kind: kind, text: text, tool: tool, input: input, toolUseId: toolUseId, isError: isError, removed: removed)
}

func temporaryCache() -> DiskCache {
    DiskCache(directory: FileManager.default.temporaryDirectory.appendingPathComponent("entkit-tests-\(UUID().uuidString)", isDirectory: true))
}
