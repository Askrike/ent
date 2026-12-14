import Foundation
import Synchronization
#if canImport(FoundationNetworking)
import FoundationNetworking
#endif

public enum StreamChunk: Sendable {
    case response(HTTPURLResponse)
    case data(Data)
}

public protocol HTTPTransport: Sendable {
    func send(_ request: URLRequest) async throws -> (Data, HTTPURLResponse)
    func stream(_ request: URLRequest) -> AsyncThrowingStream<StreamChunk, any Error>
}

public enum TransportError: Error, Sendable, Equatable {
    case notHTTP
}

public final class URLSessionTransport: NSObject, HTTPTransport, URLSessionDataDelegate, @unchecked Sendable {
    private let requestSession: URLSession
    private let queue: OperationQueue
    private let continuations = Mutex<[Int: AsyncThrowingStream<StreamChunk, any Error>.Continuation]>([:])
    private var streamingSession: URLSession!

    public init(requestTimeout: TimeInterval = 20, streamIdleTimeout: TimeInterval = 45) {
        let requests = URLSessionConfiguration.default
        requests.timeoutIntervalForRequest = requestTimeout
        requests.httpMaximumConnectionsPerHost = 6
        requests.requestCachePolicy = .reloadIgnoringLocalCacheData
        requestSession = URLSession(configuration: requests)
        queue = OperationQueue()
        queue.maxConcurrentOperationCount = 1
        queue.qualityOfService = .userInitiated
        super.init()
        let streams = URLSessionConfiguration.default
        streams.timeoutIntervalForRequest = streamIdleTimeout
        streams.timeoutIntervalForResource = 60 * 60 * 24
        streams.requestCachePolicy = .reloadIgnoringLocalCacheData
        streams.httpMaximumConnectionsPerHost = 8
        streamingSession = URLSession(configuration: streams, delegate: self, delegateQueue: queue)
    }

    public func send(_ request: URLRequest) async throws -> (Data, HTTPURLResponse) {
        let (data, response) = try await requestSession.data(for: request)
        guard let http = response as? HTTPURLResponse else { throw TransportError.notHTTP }
        return (data, http)
    }

    public func stream(_ request: URLRequest) -> AsyncThrowingStream<StreamChunk, any Error> {
        AsyncThrowingStream(bufferingPolicy: .unbounded) { continuation in
            let task = streamingSession.dataTask(with: request)
            let id = task.taskIdentifier
            continuations.withLock { $0[id] = continuation }
            continuation.onTermination = { [weak self] _ in
                task.cancel()
                _ = self?.continuations.withLock { $0.removeValue(forKey: id) }
            }
            task.resume()
        }
    }

    private func continuation(for task: URLSessionTask) -> AsyncThrowingStream<StreamChunk, any Error>.Continuation? {
        continuations.withLock { $0[task.taskIdentifier] }
    }

    public func urlSession(_ session: URLSession, dataTask: URLSessionDataTask, didReceive response: URLResponse, completionHandler: @escaping @Sendable (URLSession.ResponseDisposition) -> Void) {
        if let http = response as? HTTPURLResponse {
            continuation(for: dataTask)?.yield(.response(http))
        }
        completionHandler(.allow)
    }

    public func urlSession(_ session: URLSession, dataTask: URLSessionDataTask, didReceive data: Data) {
        continuation(for: dataTask)?.yield(.data(data))
    }

    public func urlSession(_ session: URLSession, task: URLSessionTask, didCompleteWithError error: (any Error)?) {
        let continuation = continuations.withLock { $0.removeValue(forKey: task.taskIdentifier) }
        if let error {
            continuation?.finish(throwing: error)
        } else {
            continuation?.finish()
        }
    }
}
