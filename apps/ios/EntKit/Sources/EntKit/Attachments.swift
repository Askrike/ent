import Foundation
import Observation

@MainActor
@Observable
public final class AttachmentTray {
    public enum State: Equatable, Sendable {
        case uploading
        case ready(String)
        case failed(String)
    }

    public struct Item: Identifiable, Equatable, Sendable {
        public let id: Int
        public var name: String
        public var state: State
    }

    public static let limit = 6

    public private(set) var items: [Item] = []
    @ObservationIgnored private let client: APIClient
    @ObservationIgnored private let sandboxId: String
    @ObservationIgnored private var nextId = 0
    @ObservationIgnored private var payloads: [Int: (Data, String)] = [:]

    public init(client: APIClient, sandboxId: String) {
        self.client = client
        self.sandboxId = sandboxId
    }

    public var isFull: Bool { items.count >= AttachmentTray.limit }
    public var isUploading: Bool { items.contains { $0.state == .uploading } }
    public var paths: [String] {
        items.compactMap { item in
            if case .ready(let path) = item.state { return path }
            return nil
        }
    }

    public func add(name: String, data: Data, contentType: String) async {
        guard !isFull else { return }
        nextId += 1
        let id = nextId
        items.append(Item(id: id, name: name, state: .uploading))
        payloads[id] = (data, contentType)
        await upload(id)
    }

    public func retry(_ id: Int) async {
        guard let index = items.firstIndex(where: { $0.id == id }), case .failed = items[index].state else { return }
        items[index].state = .uploading
        await upload(id)
    }

    public func remove(_ id: Int) {
        items.removeAll { $0.id == id }
        payloads[id] = nil
    }

    public func clear() {
        items = []
        payloads = [:]
    }

    public func message(_ text: String) -> String {
        AttachmentTray.message(text, paths: paths)
    }

    public nonisolated static func message(_ text: String, paths: [String]) -> String {
        [text.trimmingCharacters(in: .whitespacesAndNewlines), paths.joined(separator: "\n")].filter { !$0.isEmpty }.joined(separator: "\n\n")
    }

    public nonisolated static func photoName(index: Int, now: Date = Date()) -> String {
        let formatter = DateFormatter()
        formatter.locale = Locale(identifier: "en_US_POSIX")
        formatter.timeZone = TimeZone(identifier: "UTC")
        formatter.dateFormat = "yyyyMMdd-HHmmss"
        return "photo-\(formatter.string(from: now))\(index > 0 ? "-\(index + 1)" : "").jpg"
    }

    private func upload(_ id: Int) async {
        guard let (data, contentType) = payloads[id], let name = items.first(where: { $0.id == id })?.name else { return }
        let state: State
        do {
            state = .ready(try await client.upload(sandboxId: sandboxId, name: name, data: data, contentType: contentType))
        } catch {
            state = .failed(Account.failure("Upload failed", error))
        }
        guard let index = items.firstIndex(where: { $0.id == id }) else { return }
        items[index].state = state
        if case .ready = state { payloads[id] = nil }
    }
}
